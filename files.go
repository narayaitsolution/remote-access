package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

type FileEntry struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime int64  `json:"modTime"` // unix seconds
	IsDir   bool   `json:"isDir"`
	IsLink  bool   `json:"isLink"`
}

type DirListing struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

func (s *Session) listDir(p string) (DirListing, error) {
	if s.ID == "local" && isLocalUNCPath(p) {
		f, err := os.Open(nativePath(p))
		if err != nil {
			return DirListing{}, err
		}
		defer f.Close()
		infos, err := f.Readdir(-1)
		if err != nil {
			return DirListing{}, err
		}
		return makeDirListing(p, infos, func(name string) (os.FileInfo, error) {
			return os.Stat(nativePath(name))
		}), nil
	}
	c, err := s.getSFTP()
	if err != nil {
		return DirListing{}, err
	}
	if p == "" || p == "~" {
		if p, err = c.Getwd(); err != nil {
			return DirListing{}, err
		}
	} else if strings.HasPrefix(p, "~/") {
		home, _ := c.Getwd()
		p = path.Join(home, p[2:])
	}
	// The Windows SFTP root is virtual and has no native real path.
	if p != "/" {
		if rp, err := c.RealPath(p); err == nil {
			p = rp
		}
	}
	infos, err := c.ReadDir(p)
	if err != nil {
		return DirListing{}, err
	}
	return makeDirListing(p, infos, c.Stat), nil
}

func makeDirListing(p string, infos []os.FileInfo, stat func(string) (os.FileInfo, error)) DirListing {
	entries := make([]FileEntry, 0, len(infos))
	for _, fi := range infos {
		e := FileEntry{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode().String(),
			ModTime: fi.ModTime().Unix(), IsDir: fi.IsDir(), IsLink: fi.Mode()&fs.ModeSymlink != 0}
		if e.IsLink {
			if st, err := stat(path.Join(p, fi.Name())); err == nil {
				e.IsDir = st.IsDir()
			}
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return DirListing{Path: p, Entries: entries}
}

func (s *Session) mkdir(p string) error {
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	return c.Mkdir(p)
}

func (s *Session) createFile(p string) error {
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	f, err := c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	return f.Close()
}

func (s *Session) rename(from, to string) error {
	if s.ID == "local" && (isLocalUNCPath(from) || isLocalUNCPath(to)) {
		if _, err := os.Lstat(nativePath(to)); err == nil {
			return fmt.Errorf(L("%s sudah ada", "%s already exists"), path.Base(to))
		}
		return os.Rename(nativePath(from), nativePath(to))
	}
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	if _, err := c.Lstat(to); err == nil {
		return fmt.Errorf(L("%s sudah ada", "%s already exists"), path.Base(to))
	}
	return c.Rename(from, to)
}

func (s *Session) remove(paths []string) error {
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	for _, p := range paths {
		if p == "" || p == "/" {
			continue
		}
		if isDriveRoot(p) {
			return errors.New(L("drive tidak bisa dihapus", "a drive cannot be deleted"))
		}
		if s.ID == "local" {
			native := nativePath(p)
			if !filepath.IsAbs(native) || filepath.Dir(native) == native {
				return errors.New(L("drive tidak bisa dihapus", "a drive cannot be deleted"))
			}
			if err := os.RemoveAll(native); err != nil {
				return fmt.Errorf("%s: %w", path.Base(p), err)
			}
			continue
		}
		st, err := c.Lstat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			err = c.RemoveAll(p)
		} else {
			err = c.Remove(p)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path.Base(p), err)
		}
	}
	return nil
}

// isDriveRoot matches "/C:" and "/C:/" (a remote desktop host running Windows).
func isDriveRoot(p string) bool {
	p = strings.Trim(p, "/")
	return len(p) == 2 && p[1] == ':'
}

func (s *Session) chmod(p, mode string) error {
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	m, err := strconv.ParseUint(strings.TrimSpace(mode), 8, 32)
	if err != nil || m > 0o7777 {
		return errors.New(L("mode harus angka oktal, contoh 755", "mode must be an octal number, e.g. 755"))
	}
	return c.Chmod(p, os.FileMode(m))
}

// ---------- transfers ----------

type TransferInfo struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // "upload" | "download"
	Name  string `json:"name"` // the file being transferred
	Total int64  `json:"total"`
	Done  int64  `json:"done"`
	State string `json:"state"` // running | done | error | cancelled
	Error string `json:"error"`
	Dir   string `json:"dir"` // remote dir (upload) or local dir (download)
	Sess  string `json:"sessId"`
	Index int    `json:"index"` // 1-based position of this file in its batch
	Count int    `json:"count"` // number of files in the batch
	Batch string `json:"batch"` // files dropped/selected together share a batch
}

// Transfer is one file. Files picked together form a batch that runs one file
// after another and shares one cancel: cancelling any file stops the batch.
type Transfer struct {
	TransferInfo
	cancel context.CancelFunc
	mu     sync.Mutex
	last   time.Time
}

type xferBatch struct {
	ctx    context.Context
	cancel context.CancelFunc
	id     string
	count  int
}

func newBatch(count int) *xferBatch {
	ctx, cancel := context.WithCancel(context.Background())
	return &xferBatch{ctx: ctx, cancel: cancel, id: newID(), count: count}
}

func (a *App) newTransfer(b *xferBatch, sess, kind, name, dir string, index int, size int64) *Transfer {
	t := &Transfer{TransferInfo: TransferInfo{ID: newID(), Kind: kind, Name: name, Dir: dir, Sess: sess, State: "running",
		Total: size, Index: index, Count: b.count, Batch: b.id}, cancel: b.cancel}
	a.xferMu.Lock()
	a.xfers[t.ID] = t
	a.xferMu.Unlock()
	a.emitTransfer(t, true)
	return t
}

func (a *App) emitTransfer(t *Transfer, force bool) {
	t.mu.Lock()
	if !force && time.Since(t.last) < 200*time.Millisecond {
		t.mu.Unlock()
		return
	}
	t.last = time.Now()
	snap := t.TransferInfo
	t.mu.Unlock()
	a.emit("xfer", snap)
}

func (a *App) finishTransfer(t *Transfer, ctx context.Context, err error) {
	t.mu.Lock()
	switch {
	case ctx.Err() != nil:
		t.State = "cancelled"
	case err != nil:
		t.State, t.Error = "error", err.Error()
	default:
		t.State = "done"
		t.Done = t.Total
	}
	t.mu.Unlock()
	a.emitTransfer(t, true)
	a.xferMu.Lock()
	delete(a.xfers, t.ID)
	a.xferMu.Unlock()
}

func (t *Transfer) add(n int64) {
	t.mu.Lock()
	t.Done += n
	t.mu.Unlock()
}

type progressReader struct {
	ctx context.Context
	r   io.Reader
	fn  func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	p.fn(int64(n))
	return n, err
}

type progressWriter struct {
	ctx context.Context
	w   io.Writer
	fn  func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.w.Write(b)
	p.fn(int64(n))
	return n, err
}

// xferItem is one file (or a folder to create) in a batch.
type xferItem struct {
	src, dst string
	size     int64
	dir      bool
}

func (a *App) upload(s *Session, locals []string, remoteDir string) {
	if len(locals) == 0 {
		return
	}
	a.busyXf.Add(1)
	go func() {
		defer a.busyXf.Done()
		var items []xferItem
		for _, l := range locals {
			if s.ID == "local" {
				l = nativePath(l)
			}
			base := filepath.Dir(l)
			filepath.WalkDir(l, func(lp string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if s.ID == "local" && !d.IsDir() && !d.Type().IsRegular() {
					return nil
				}
				rel, _ := filepath.Rel(base, lp)
				it := xferItem{src: lp, dst: path.Join(remoteDir, filepath.ToSlash(rel)), dir: d.IsDir()}
				if fi, err := d.Info(); err == nil && !d.IsDir() {
					it.size = fi.Size()
				}
				items = append(items, it)
				return nil
			})
		}
		a.runBatch(s, "upload", remoteDir, items, func(ctx context.Context, it xferItem, prog func(int64)) error {
			if s.ID == "local" {
				if err := checkLocalCopy(it.src, nativePath(it.dst), nativePath(remoteDir)); err != nil {
					return err
				}
			}
			c, err := s.getSFTP()
			if err != nil {
				return err
			}
			if it.dir {
				return c.MkdirAll(it.dst)
			}
			return uploadFile(ctx, c, it.src, it.dst, prog)
		})
	}()
}

// runBatch transfers the items one by one, each file with its own progress.
// It stops at the first error or when the batch is cancelled.
func (a *App) runBatch(s *Session, kind, dir string, items []xferItem, do func(context.Context, xferItem, func(int64)) error) {
	files := 0
	for _, it := range items {
		if !it.dir {
			files++
		}
	}
	b := newBatch(files)
	defer b.cancel()
	n := 0
	for _, it := range items {
		if b.ctx.Err() != nil {
			return
		}
		if it.dir {
			if err := do(b.ctx, it, nil); err != nil {
				n++
				t := a.newTransfer(b, s.ID, kind, path.Base(filepath.ToSlash(it.src)), dir, n, 0)
				a.finishTransfer(t, b.ctx, err)
				return
			}
			continue
		}
		n++
		t := a.newTransfer(b, s.ID, kind, path.Base(filepath.ToSlash(it.src)), dir, n, it.size)
		err := do(b.ctx, it, func(k int64) { t.add(k); a.emitTransfer(t, false) })
		a.finishTransfer(t, b.ctx, err)
		if err != nil {
			return
		}
	}
}

func uploadFile(ctx context.Context, c *sftp.Client, local, remote string, prog func(int64)) error {
	src, err := os.Open(local)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := c.OpenFile(remote, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("%s: %w", path.Base(remote), err)
	}
	_, err = dst.ReadFromWithConcurrency(&progressReader{ctx, src, prog}, 0)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	return err
}

func (a *App) download(s *Session, remotes []string, localDir string) {
	if len(remotes) == 0 {
		return
	}
	a.busyXf.Add(1)
	go func() {
		defer a.busyXf.Done()
		c, err := s.getSFTP()
		if err != nil {
			b := newBatch(1)
			a.finishTransfer(a.newTransfer(b, s.ID, "download", path.Base(remotes[0]), localDir, 1, 0), b.ctx, err)
			return
		}
		var items []xferItem
		for _, r := range remotes {
			if s.ID == "local" {
				st, err := c.Lstat(r)
				if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
					continue
				}
			}
			base := path.Dir(r)
			w := c.Walk(r)
			for w.Step() {
				if w.Err() != nil {
					continue
				}
				if s.ID == "local" && !w.Stat().IsDir() && !w.Stat().Mode().IsRegular() {
					continue
				}
				rel := strings.TrimPrefix(strings.TrimPrefix(w.Path(), base), "/")
				items = append(items, xferItem{src: w.Path(), dst: filepath.Join(localDir, filepath.FromSlash(sanitizeLocal(rel))),
					dir: w.Stat().IsDir(), size: w.Stat().Size()})
			}
		}
		a.runBatch(s, "download", localDir, items, func(ctx context.Context, it xferItem, prog func(int64)) error {
			if s.ID == "local" {
				if err := checkLocalCopy(nativePath(it.src), it.dst, filepath.Clean(localDir)); err != nil {
					return err
				}
			}
			if it.dir {
				return os.MkdirAll(it.dst, 0o755)
			}
			return downloadFile(ctx, c, it.src, it.dst, prog)
		})
	}()
}

func checkLocalCopy(src, dst, root string) error {
	for p := dst; p != root; p = filepath.Dir(p) {
		if p == filepath.Dir(p) {
			return errors.New(L("tujuan di luar folder", "destination is outside the folder"))
		}
		st, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && !st.IsDir() && !st.Mode().IsRegular() {
			return fmt.Errorf(L("tujuan bukan file atau folder biasa: %s", "destination is not a regular file or folder: %s"), p)
		}
	}
	from, err := os.Stat(src)
	if err != nil {
		return err
	}
	to, err := os.Stat(dst)
	if err == nil && os.SameFile(from, to) {
		return errors.New(L("sumber dan tujuan sama", "source and destination are the same"))
	}
	if from.IsDir() {
		source, sourceErr := filepath.EvalSymlinks(src)
		dest, destErr := filepath.EvalSymlinks(filepath.Dir(dst))
		if sourceErr == nil && destErr == nil {
			rel, err := filepath.Rel(source, filepath.Join(dest, filepath.Base(dst)))
			if err == nil && filepath.IsLocal(rel) {
				return errors.New(L("tujuan ada di dalam folder sumber", "destination is inside the source folder"))
			}
		}
	}
	return nil
}

// sanitizeLocal replaces characters Windows does not allow in file names.
func sanitizeLocal(p string) string {
	r := strings.NewReplacer(":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "\\", "_")
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = r.Replace(s)
	}
	return strings.Join(parts, "/")
}

func downloadFile(ctx context.Context, c *sftp.Client, remote, local string, prog func(int64)) error {
	src, err := c.Open(remote)
	if err != nil {
		return fmt.Errorf("%s: %w", path.Base(remote), err)
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return err
	}
	dst, err := os.Create(local)
	if err != nil {
		return err
	}
	_, err = src.WriteTo(&progressWriter{ctx, dst, prog})
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(local)
	}
	return err
}

// ---------- editor ----------

const maxEditBytes = 5 << 20

type EditFile struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Stamp    string `json:"stamp"` // modification time + size, used to detect outside changes
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	Encoding string `json:"encoding"`
	EOL      string `json:"eol"`
}

// fileStamp fingerprints a file version. SFTP reports times in whole seconds,
// so the size is included to catch changes within the same second.
func fileStamp(fi os.FileInfo) string {
	return fmt.Sprintf("%d:%d", fi.ModTime().Unix(), fi.Size())
}

func (s *Session) editStamp(p string, fi os.FileInfo) string {
	if s.ID == "local" {
		if st, err := os.Stat(nativePath(p)); err == nil {
			return fmt.Sprintf("%d:%d", st.ModTime().UnixNano(), st.Size())
		}
	}
	return fileStamp(fi)
}

func (s *Session) readForEdit(p string) (EditFile, error) {
	return s.readWithEncoding(p, "")
}

func (s *Session) fileAccess(p string) (stat func() (os.FileInfo, error), open func(int) (io.ReadWriteCloser, error), err error) {
	if s.ID == "local" && isLocalUNCPath(p) {
		// The SFTP server rewrites UNC paths to a device form that Windows rejects.
		native := nativePath(p)
		return func() (os.FileInfo, error) { return os.Stat(native) },
			func(flags int) (io.ReadWriteCloser, error) { return os.OpenFile(native, flags, 0o666) }, nil
	}
	c, err := s.getSFTP()
	if err != nil {
		return nil, nil, err
	}
	return func() (os.FileInfo, error) { return c.Stat(p) },
		func(flags int) (io.ReadWriteCloser, error) { return c.OpenFile(p, flags) }, nil
}

func (s *Session) readWithEncoding(p, encoding string) (EditFile, error) {
	stat, open, err := s.fileAccess(p)
	if err != nil {
		return EditFile{}, err
	}
	st, err := stat()
	if err != nil {
		return EditFile{}, err
	}
	if st.IsDir() {
		return EditFile{}, errors.New(L("ini folder, bukan file", "this is a folder, not a file"))
	}
	if !st.Mode().IsRegular() {
		return EditFile{}, errors.New(L("bukan file biasa", "not a regular file"))
	}
	limit := int64(maxEditBytes)
	if s.ID == "local" {
		limit = maxLocalEditBytes
	}
	if st.Size() > limit {
		return EditFile{}, fmt.Errorf(L("file terlalu besar untuk editor (%d MB, maks %d MB). Gunakan Download", "file too large for the editor (%d MB, max %d MB). Use Download"), st.Size()>>20, limit>>20)
	}
	stamp := s.editStamp(p, st)
	f, err := open(os.O_RDONLY)
	if err != nil {
		return EditFile{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return EditFile{}, err
	}
	if int64(len(data)) > limit {
		return EditFile{}, fmt.Errorf(L("file terlalu besar untuk editor (maks %d MB)", "file too large for the editor (max %d MB)"), limit>>20)
	}
	content, name, err := decodeText(data, encoding)
	if err != nil {
		return EditFile{}, err
	}
	return EditFile{
		Path: p, Content: content, Stamp: stamp, Size: st.Size(),
		Mode: st.Mode().String(), Encoding: name, EOL: detectLineEnding(content),
	}, nil
}

func detectLineEnding(content string) string {
	first := strings.IndexAny(content, "\r\n")
	if first < 0 || content[first] == '\n' {
		return "\n"
	}
	if strings.HasPrefix(content[first:], "\r\n") {
		return "\r\n"
	}
	return "\r"
}

// saveFromEdit writes content and returns the new stamp. If expect is set and
// the file changed on the server since it was opened, it fails with "conflict:"
// unless force is set.
func (s *Session) saveFromEdit(p, content, expect string, force bool) (string, error) {
	return s.saveEncoded(p, content, "", expect, force)
}

func (s *Session) saveEncoded(p, content, encoding, expect string, force bool) (string, error) {
	data, err := encodeText(content, encoding)
	if err != nil {
		return "", err
	}
	stat, open, err := s.fileAccess(p)
	if err != nil {
		return "", err
	}
	if st, err := stat(); err == nil && expect != "" && !force && s.editStamp(p, st) != expect {
		return "", fmt.Errorf(L("conflict:File di server sudah berubah sejak dibuka (terakhir diubah %s)", "conflict:The file on the server has changed since it was opened (last modified %s)"), st.ModTime().Format("2006-01-02 15:04:05"))
	}
	f, err := open(os.O_WRONLY | os.O_CREATE | os.O_TRUNC)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	st, err := stat()
	if err != nil {
		return "", nil
	}
	return s.editStamp(p, st), nil
}

const maxViewBytes = 64 << 20

// readBinary returns a remote file's bytes (for PDF / image viewers).
func (s *Session) readBinary(p string) ([]byte, error) {
	stat, open, err := s.fileAccess(p)
	if err != nil {
		return nil, err
	}
	st, err := stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > maxViewBytes {
		return nil, fmt.Errorf(L("file terlalu besar untuk ditampilkan (%d MB, maks 64 MB). Gunakan Download", "file too large to display (%d MB, max 64 MB). Use Download"), st.Size()>>20)
	}
	f, err := open(os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxViewBytes))
}
