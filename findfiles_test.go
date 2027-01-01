package main

import (
	"context"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestFindInFiles(t *testing.T) {
	for _, id := range []string{"local", "remote"} {
		t.Run(id, func(t *testing.T) {
			a := NewApp()
			root := localPath(t.TempDir())
			if id == "remote" {
				server := newFakeServer(t)
				var p Profile
				a, p = testApp(t, server)
				s := newSession(a, p, "secret", 80, 24)
				if err := s.connect(startScript("", "")); err != nil {
					t.Fatal(err)
				}
				s.setState(stateConnected, "")
				a.sessions[id] = s
				root = "/work"
				if err := a.Mkdir(id, root); err != nil {
					t.Fatal(err)
				}
			}
			defer a.shutdown(context.Background())
			for _, sub := range []string{".git", "node_modules", "sub"} {
				if err := a.Mkdir(id, path.Join(root, sub)); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range []struct{ name, text, encoding string }{
				{"z.txt", "😀 needle\r\nno needlework", "utf-8"},
				{"a.md", "NEEDLE\nneedle", "utf-16be"},
				{"sub/b.TXT", "needle", "windows-1252"},
				{"node_modules/b.txt", "needle", ""},
				{".git/b.txt", "needle", ""},
				{"bin.txt", "\x00needle", ""},
				{"other.py", "needle", ""},
			} {
				if _, err := a.SaveEditedFile(id, path.Join(root, f.name), f.text, f.encoding, "", false); err != nil {
					t.Fatal(err)
				}
			}
			q := FindQuery{ReqID: "search", Dir: root, Pattern: "needle", Glob: "*.txt;*.md", WholeWord: true, Recursive: true}
			got, err := a.FindInFiles(id, q)
			if err != nil || got.Truncated || len(got.Matches) != 4 {
				t.Fatalf("search = %+v, %v", got, err)
			}
			first, last := got.Matches[0], got.Matches[3]
			if first.Path != path.Join(root, "a.md") || last.Path != path.Join(root, "z.txt") || last.Col != 4 || last.Length != 6 {
				t.Fatalf("positions = %+v", got.Matches)
			}
			q.Recursive = false
			q.MatchCase = true
			got, err = a.FindInFiles(id, q)
			if err != nil || len(got.Matches) != 2 {
				t.Fatalf("nonrecursive = %+v, %v", got, err)
			}
			q.Glob = "*.txt;["
			if _, err := a.FindInFiles(id, q); err == nil || !strings.Contains(err.Error(), "glob") {
				t.Fatalf("invalid glob error = %v", err)
			}
			q.Glob, q.Regex, q.Pattern = "", true, "["
			if _, err := a.FindInFiles(id, q); err == nil {
				t.Fatal("invalid regex accepted")
			}
		})
	}
}

func TestFindLimit(t *testing.T) {
	a := NewApp()
	dir := t.TempDir()
	if err := os.WriteFile(nativePath(path.Join(localPath(dir), "many.txt")), []byte(strings.Repeat("x\n", 2100)), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := a.FindInFiles("local", FindQuery{Dir: localPath(dir), Pattern: "x"})
	if err != nil || !got.Truncated || len(got.Matches) != 2000 {
		t.Fatalf("limit = %d %v %v", len(got.Matches), got.Truncated, err)
	}
}

type stalledFindReader struct {
	started chan struct{}
	release chan struct{}
}

func (r stalledFindReader) Fileread(*sftp.Request) (io.ReaderAt, error) {
	close(r.started)
	<-r.release
	return nil, io.EOF
}

func TestCancelRemoteFind(t *testing.T) {
	server := newFakeServer(t)
	reader := stalledFindReader{make(chan struct{}), make(chan struct{})}
	server.sftpRoot.FileGet = reader
	a, p := testApp(t, server)
	s := newSession(a, p, "secret", 80, 24)
	if err := s.connect(startScript("", "")); err != nil {
		t.Fatal(err)
	}
	s.setState(stateConnected, "")
	a.sessions[s.ID] = s
	defer a.shutdown(context.Background())
	defer close(reader.release)
	if _, err := a.SaveEditedFile(s.ID, "/busy.txt", "text", "", "", false); err != nil {
		t.Fatal(err)
	}
	type searchResult struct {
		result FindResult
		err    error
	}
	done := make(chan searchResult, 1)
	go func() {
		result, err := a.FindInFiles(s.ID, FindQuery{ReqID: "cancel", Dir: "/", Pattern: "text"})
		done <- searchResult{result, err}
	}()
	select {
	case <-reader.started:
	case <-time.After(5 * time.Second):
		t.Fatal("find did not start reading")
	}
	a.CancelFind("cancel")
	select {
	case got := <-done:
		if got.err != nil || !got.result.Truncated {
			t.Fatalf("cancelled search = %+v, %v", got.result, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("find did not stop on cancellation")
	}
	if exists, err := a.FileExists(s.ID, "/busy.txt"); err != nil || !exists {
		t.Fatalf("cancel disconnected the session: exists=%v, err=%v", exists, err)
	}
}
