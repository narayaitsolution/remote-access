package main

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalEditor(t *testing.T) {
	a := NewApp()
	t.Cleanup(func() { a.shutdown(context.Background()) })
	dir := t.TempDir()
	root := a.LocalPath(dir)
	p := path.Join(root, "note.txt")
	dst := path.Join(root, "renamed.txt")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.WriteFile(filepath.Join(dir, "note.txt"), []byte("caf\xe9\r\n"), 0o640))
	list, err := a.ListDir("local", root)
	check(err)
	if len(list.Entries) != 1 || list.Entries[0].Name != "note.txt" {
		t.Fatalf("list = %+v", list)
	}
	f, err := a.OpenFileForEdit("local", p)
	check(err)
	if f.Content != "café\r\n" || f.Encoding != "windows-1252" || f.EOL != "\r\n" {
		t.Fatalf("file = %+v", f)
	}
	_, err = a.SaveEditedFile("local", p, "😀", f.Encoding, f.Stamp, false)
	if err == nil || !strings.HasPrefix(err.Error(), "encoding:") {
		t.Fatalf("encoding error = %v", err)
	}
	after, err := a.OpenFileForEdit("local", p)
	check(err)
	if after != f {
		t.Fatalf("file changed after encoding error: %+v", after)
	}
	_, err = a.SaveEditedFile("local", p, "updated", "utf-16le", f.Stamp, false)
	check(err)
	after, err = a.OpenFileForEdit("local", p)
	check(err)
	if after.Content != "updated" || after.Encoding != "utf-16le" || after.Mode != f.Mode {
		t.Fatalf("saved file = %+v", after)
	}
	check(a.Rename("local", p, dst))
	a.Write("local", "ignored")
	a.WriteBinary("local", "YQ==")
	a.Resize("local", 80, 24)
	if _, err := a.Info("local"); err == nil {
		t.Fatal("local session returned terminal info")
	}
	if _, err := a.RunHidden("local", "pwd", 5); err == nil {
		t.Fatal("local session ran a shell command")
	}
	if _, err := a.CaptureTmux("local", 10); err == nil {
		t.Fatal("local session captured tmux")
	}
	if err := a.Reconnect("local", ""); err == nil {
		t.Fatal("local session reconnected a shell")
	}
	if _, err := a.ConnectSibling("local", root, 80, 24); err == nil {
		t.Fatal("local session opened a shell")
	}
	check(a.Remove("local", []string{dst}))
	exists, err := a.FileExists("local", dst)
	check(err)
	if exists {
		t.Fatal("removed file still exists")
	}
	s, err := a.session("local")
	check(err)
	c, err := s.getSFTP()
	check(err)
	a.Close("local")
	same, err := s.getSFTP()
	check(err)
	if same != c {
		t.Fatal("Close replaced the local client")
	}
	check(c.Close())
	fresh, err := s.getSFTP()
	check(err)
	if fresh == c {
		t.Fatal("closed local client was reused")
	}
	a.shutdown(context.Background())
	if _, err := fresh.ReadDir(root); err == nil {
		t.Fatal("shutdown left local client connected")
	}
}

func TestLocalTransfers(t *testing.T) {
	a := NewApp()
	defer a.shutdown(context.Background())
	src, dst := t.TempDir(), t.TempDir()
	p := filepath.Join(src, "test.txt")
	if err := os.WriteFile(p, []byte("contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := a.session("local")
	if err != nil {
		t.Fatal(err)
	}
	a.upload(s, []string{p}, localPath(dst))
	a.busyXf.Wait()
	check := func(p string) {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil || string(b) != "contents" {
			t.Fatalf("copied file = %q, %v", b, err)
		}
	}
	check(filepath.Join(dst, "test.txt"))
	a.upload(s, []string{p}, localPath(src))
	a.busyXf.Wait()
	check(p)
	a.download(s, []string{localPath(p)}, src)
	a.busyXf.Wait()
	check(p)
	a.download(s, []string{localPath(p)}, dst)
	a.busyXf.Wait()
	check(filepath.Join(dst, "test.txt"))
}

func TestLocalRemoveSymlinkAndSaveThroughSymlink(t *testing.T) {
	a := NewApp()
	t.Cleanup(func() { a.shutdown(context.Background()) })
	dir, external := t.TempDir(), t.TempDir()
	file := filepath.Join(external, "keep.txt")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "dir-link")
	if err := os.Symlink(external, entry); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
	link := filepath.Join(dir, "file-link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveEditedFile("local", localPath(link), "new", "", "", false); err != nil {
		t.Fatal(err)
	}
	if err := a.Remove("local", []string{localPath(dir)}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "new" {
		t.Fatalf("target = %q, %v", b, err)
	}
}

func TestEditorEncoding(t *testing.T) {
	for _, tc := range []struct{ name, content, raw string }{
		{"utf-8", "café😀", "café😀"},
		{"utf-8-bom", "café", "\xef\xbb\xbfcafé"},
		{"utf-16le", "ab", "\xff\xfea\x00b\x00"},
		{"utf-16be", "ab", "\xfe\xff\x00a\x00b"},
		{"windows-1252", "café €", "caf\xe9 \x80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := encodeText(tc.content, tc.name)
			if err != nil || string(b) != tc.raw {
				t.Fatalf("encoded = %x, %v", b, err)
			}
			text, name, err := decodeText(b, "")
			if err != nil || text != tc.content || name != tc.name {
				t.Fatalf("decoded = %q (%s), %v", text, name, err)
			}
		})
	}
	for _, raw := range []string{"a\x00b\x00", "\x00a\x00b"} {
		if text, _, err := decodeText([]byte(raw), ""); err != nil || text != "ab" {
			t.Fatalf("UTF-16 without BOM = %q, %v", text, err)
		}
	}
	if !looksBinary([]byte("ab\x00cd")) || !looksBinary([]byte("\x01\x02\x03")) {
		t.Fatal("binary accepted")
	}
	raw := strings.Repeat("a", 8192) + "\xe9"
	if _, name, err := decodeText([]byte(raw), ""); err != nil || name != "windows-1252" {
		t.Fatalf("whole-file encoding = %s, %v", name, err)
	}
}

func TestEditorBackup(t *testing.T) {
	a := NewApp()
	a.cfgPath = filepath.Join(t.TempDir(), configFileName)
	t.Cleanup(func() { a.shutdown(context.Background()) })
	for _, want := range []string{"", `{"tabs":[1]}`, `{"tabs":[2]}`, ""} {
		if err := a.SaveEditorBackup(want); err != nil {
			t.Fatal(err)
		}
		if err := a.ResetSettings(); err != nil {
			t.Fatal(err)
		}
		got, err := a.LoadEditorBackup()
		if err != nil || got != want {
			t.Fatalf("backup = %q, %v, want %q", got, err, want)
		}
	}
	if err := a.SaveEditorBackup(strings.Repeat("x", maxLocalEditBytes+1)); err == nil {
		t.Fatal("oversized backup accepted")
	}
}

func TestEditorBackupExclusive(t *testing.T) {
	first, second := NewApp(), NewApp()
	first.cfgPath = filepath.Join(t.TempDir(), configFileName)
	second.cfgPath = first.cfgPath
	t.Cleanup(func() { first.shutdown(context.Background()) })
	t.Cleanup(func() { second.shutdown(context.Background()) })
	if !first.OwnsEditorBackup() || second.OwnsEditorBackup() {
		t.Fatal("first app must own the backup exclusively")
	}
	if err := first.SaveEditorBackup("first"); err != nil {
		t.Fatal(err)
	}
	if got, err := second.LoadEditorBackup(); got != "" || err != nil {
		t.Fatalf("second app loaded backup: %q, %v", got, err)
	}
	if err := second.SaveEditorBackup(""); err == nil {
		t.Fatal("second app deleted the first app's backup")
	}
	first.shutdown(context.Background())
	if first.OwnsEditorBackup() || !second.OwnsEditorBackup() {
		t.Fatal("second app must take ownership after shutdown")
	}
	if got, err := second.LoadEditorBackup(); got != "first" || err != nil {
		t.Fatalf("second app could not take ownership: %q, %v", got, err)
	}
}

func TestEditorBackupRejectsExternalSymlink(t *testing.T) {
	app := NewApp()
	dir := t.TempDir()
	app.cfgPath = filepath.Join(dir, configFileName)
	t.Cleanup(app.backup.stop)

	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "editor-session.json")); err != nil {
		t.Skipf("file symlink unavailable: %v", err)
	}
	if got, err := app.LoadEditorBackup(); got != "" || err == nil {
		t.Fatal("backup load followed a symlink outside the backup directory")
	}
}

func TestEditorBackupRestartFailure(t *testing.T) {
	first, second := NewApp(), NewApp()
	first.cfgPath = filepath.Join(t.TempDir(), configFileName)
	second.cfgPath = first.cfgPath
	t.Cleanup(first.backup.stop)
	if !first.OwnsEditorBackup() {
		t.Fatal("first app did not acquire the backup lock")
	}
	startErr := errors.New("start failed")
	err := first.restartWithEditorBackupReleased(func() error {
		if !second.OwnsEditorBackup() {
			t.Error("backup lock was held while starting the new process")
		}
		second.backup.stop()
		return startErr
	})
	if !errors.Is(err, startErr) || !first.OwnsEditorBackup() {
		t.Fatalf("failed restart did not restore backup ownership: %v", err)
	}
}

func TestStartupFiles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("note.txt", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.startupFiles = startupPaths([]string{"note.txt", ".", "missing", argAutostart, "--flag"})
	files := a.StartupFiles()
	if len(files) != 2 || files[0] != localPath(filepath.Join(dir, "note.txt")) || files[1] != localPath(dir) {
		t.Fatalf("startup files = %v", files)
	}
	if files := a.StartupFiles(); len(files) != 0 {
		t.Fatalf("second call = %v", files)
	}
}
