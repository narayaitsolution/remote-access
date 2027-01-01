package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"remote-terminal/rdesk"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func localShellError() error {
	return errors.New(L("komputer ini tidak punya terminal", "this computer has no terminal"))
}

type localPipe struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func (p *localPipe) Close() error {
	p.once.Do(func() { close(p.done) })
	return p.Conn.Close()
}

func (p *localPipe) Read(b []byte) (int, error) {
	n, err := p.Conn.Read(b)
	if err != nil {
		p.Close()
	}
	return n, err
}

func (p *localPipe) Write(b []byte) (int, error) {
	n, err := p.Conn.Write(b)
	if err != nil {
		p.Close()
	}
	return n, err
}

func (s *Session) localSFTP() (*sftp.Client, error) {
	s.sftpMu.Lock()
	client := s.liveLocalSFTP()
	s.sftpMu.Unlock()
	if s.isClosed() {
		return nil, localShellError()
	}
	if client != nil {
		return client, nil
	}
	client, pipeDone, err := openLocalSFTP()
	if err != nil {
		return nil, err
	}
	s.sftpMu.Lock()
	existing, closed := s.liveLocalSFTP(), s.isClosed()
	if existing == nil && !closed {
		s.sftpc, s.localDone = client, pipeDone
	}
	s.sftpMu.Unlock()
	if closed {
		client.Close()
		return nil, localShellError()
	}
	if existing != nil {
		client.Close()
		return existing, nil
	}
	return client, nil
}

func openLocalSFTP() (*sftp.Client, <-chan struct{}, error) {
	const maxRequestsPerFile = 64
	clientConn, serverConn := net.Pipe()
	pipe := &localPipe{Conn: clientConn, done: make(chan struct{})}
	go func() {
		defer serverConn.Close()
		rdesk.ServeFiles(serverConn)
	}()
	client, err := sftp.NewClientPipe(pipe, pipe,
		sftp.UseConcurrentWrites(true), sftp.UseConcurrentReads(true),
		sftp.MaxConcurrentRequestsPerFile(maxRequestsPerFile))
	if err != nil {
		pipe.Close()
		return nil, nil, err
	}
	return client, pipe.done, nil
}

func (s *Session) liveLocalSFTP() *sftp.Client {
	select {
	case <-s.localDone:
		return nil
	default:
		return s.sftpc
	}
}

// A single leading slash keeps the UNC path intact across slash-based joins.
const localUNCPrefix = "/UNC/"

func isLocalUNCPath(p string) bool {
	return filepath.Separator == '\\' && strings.HasPrefix(p, localUNCPrefix)
}

func localPath(native string) string {
	if native == "" {
		return ""
	}
	if p, err := filepath.Abs(native); err == nil {
		native = p
	}
	p := filepath.ToSlash(native)
	if filepath.Separator == '\\' {
		lower := strings.ToLower(p)
		switch {
		case strings.HasPrefix(lower, "//?/unc/"), strings.HasPrefix(lower, "//./unc/"):
			return localUNCPrefix + p[len("//?/UNC/"):]
		case strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "//?/") && !strings.HasPrefix(p, "//./"):
			return localUNCPrefix + p[2:]
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func nativePath(p string) string {
	if isLocalUNCPath(p) {
		p = "//" + strings.TrimPrefix(p, localUNCPrefix)
	} else if filepath.Separator == '\\' && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
		if len(p) == 2 {
			p += "/"
		}
	}
	return filepath.Clean(filepath.FromSlash(p))
}

func (a *App) LocalPath(native string) string { return localPath(native) }

func (a *App) PickOpenFiles() ([]string, error) {
	files, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{})
	if files == nil {
		files = []string{}
	}
	for i := range files {
		files[i] = localPath(files[i])
	}
	return files, err
}

func (a *App) PickSaveFile(defaultName string) (string, error) {
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{DefaultFilename: defaultName})
	return localPath(p), err
}

func (a *App) PickFolder() (string, error) {
	p, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{})
	return localPath(p), err
}

func (a *App) FileExists(id, path string) (bool, error) {
	s, err := a.session(id)
	if err != nil {
		return false, err
	}
	if id == "local" && isLocalUNCPath(path) {
		_, err = os.Lstat(nativePath(path))
	} else {
		c, clientErr := s.getSFTP()
		if clientErr != nil {
			return false, clientErr
		}
		_, err = c.Lstat(path)
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func startupPaths(args []string) []string {
	files := []string{}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") || arg == "" {
			continue
		}
		if _, err := os.Stat(arg); err == nil {
			files = append(files, localPath(arg))
		}
	}
	return files
}

func (a *App) StartupFiles() []string {
	a.sessMu.Lock()
	defer a.sessMu.Unlock()
	files := a.startupFiles
	a.startupFiles = nil
	if files == nil {
		return []string{}
	}
	return files
}

type LocalPlace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func (a *App) LocalPlaces() []LocalPlace { return localPlaces() }
