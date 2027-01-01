package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

type localEditFixture struct {
	app       *App
	session   *Session
	now       time.Time
	open      bool
	opens     int
	denyWrite *atomic.Bool
}

const testEditRemote = "/report.txt"

type localEditTestWriter struct {
	next sftp.FileWriter
	deny *atomic.Bool
}

func (writer localEditTestWriter) Filewrite(request *sftp.Request) (io.WriterAt, error) {
	if writer.deny.Load() {
		return nil, os.ErrPermission
	}
	return writer.next.Filewrite(request)
}

func newLocalEditFixture(t *testing.T) *localEditFixture {
	t.Helper()
	server := newFakeServer(t)
	denyWrite := new(atomic.Bool)
	server.sftpRoot.FilePut = localEditTestWriter{next: server.sftpRoot.FilePut, deny: denyWrite}
	app, profile := testApp(t, server)
	session := newSession(app, profile, "secret", 80, 24)
	if err := session.connect(startScript("", "")); err != nil {
		t.Fatal(err)
	}
	session.setState(stateConnected, "")
	app.sessions[session.ID] = session
	t.Cleanup(session.close)
	fixture := &localEditFixture{app: app, session: session, now: time.Unix(100, 0), denyWrite: denyWrite}
	app.localEdits.root = filepath.Join(t.TempDir(), "edits")
	app.localEdits.open = func(string) (localEditProcess, error) {
		fixture.opens++
		return localEditProcess{}, nil
	}
	app.localEdits.association = func(string) string { return "Test application" }
	app.localEdits.probe = func(string) (bool, error) { return fixture.open, nil }
	app.localEdits.now = func() time.Time { return fixture.now }
	app.localEdits.interval = time.Hour
	t.Cleanup(app.stopLocalEdits)
	fixture.writeRemote(t, testEditRemote, "original")
	return fixture
}

func (fixture *localEditFixture) writeRemote(t *testing.T, remote, content string) {
	t.Helper()
	if _, err := fixture.session.saveFromEdit(remote, content, "", false); err != nil {
		t.Fatal(err)
	}
}

func (fixture *localEditFixture) requireRemote(t *testing.T, remote, content string) {
	t.Helper()
	actual, err := fixture.session.readBinary(remote)
	if err != nil || string(actual) != content {
		t.Fatalf("remote %s = %q, %v, want %q", remote, actual, err, content)
	}
}

func (fixture *localEditFixture) begin(t *testing.T) *localEditEntry {
	t.Helper()
	edit, err := fixture.app.EditLocally(fixture.session.ID, testEditRemote)
	if err != nil {
		t.Fatal(err)
	}
	entry := fixture.app.localEdits.entries[edit.ID]
	if edit.State != "editing" || entry == nil {
		t.Fatalf("opening returned %+v", edit)
	}
	return entry
}

func writeEditedCopy(t *testing.T, entry *localEditEntry, content string) {
	t.Helper()
	if err := os.WriteFile(entry.file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (fixture *localEditFixture) poll(t *testing.T, entry *localEditEntry) bool {
	t.Helper()
	claimed, err := fixture.app.localEdits.claim(entry.view.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.app.localEdits.release(claimed)
	return fixture.app.pollLocalEdit(claimed)
}

func (fixture *localEditFixture) closeFile(t *testing.T, entry *localEditEntry) {
	t.Helper()
	fixture.open = true
	fixture.poll(t, entry)
	fixture.open = false
	fixture.poll(t, entry)
	fixture.now = fixture.now.Add(localEditCloseDelay)
	fixture.poll(t, entry)
}

func requireLocalEditRemoved(t *testing.T, app *App, entry *localEditEntry) {
	t.Helper()
	if edits := app.ListLocalEdits(); len(edits) != 0 {
		t.Fatalf("edit card remained: %+v", edits)
	}
	if _, err := os.Stat(entry.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("edit directory remained: %v", err)
	}
}

func TestLocalEditDoesNotUploadWhileOpen(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	fixture.open = true
	writeEditedCopy(t, entry, "edited")
	fixture.poll(t, entry)
	fixture.now = fixture.now.Add(10 * time.Second)
	fixture.poll(t, entry)
	if err := fixture.app.FinishLocalEdit(entry.view.ID); err == nil {
		t.Fatal("finished a file that is still open")
	}
	if err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload"); err == nil {
		t.Fatal("allowed upload while editing")
	}
	fixture.requireRemote(t, testEditRemote, "original")
}

func TestLocalEditUnchangedAndDebounced(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "original")
	fixture.open = true
	fixture.poll(t, entry)
	fixture.open = false
	fixture.poll(t, entry)
	fixture.now = fixture.now.Add(2 * time.Second)
	fixture.open = true
	fixture.poll(t, entry)
	fixture.open = false
	fixture.poll(t, entry)
	fixture.now = fixture.now.Add(2 * time.Second)
	fixture.poll(t, entry)
	if entry.view.State != "editing" {
		t.Fatal("a transient close was treated as final")
	}
	fixture.now = fixture.now.Add(time.Second)
	fixture.poll(t, entry)
	requireLocalEditRemoved(t, fixture.app, entry)
}

func TestLocalEditOfficeOwnerFiles(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	for _, name := range []string{"~$report.txt", "~$port.txt", ".~lock.report.txt#"} {
		owner := filepath.Join(entry.dir, name)
		if err := os.WriteFile(owner, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := fixture.app.FinishLocalEdit(entry.view.ID); err == nil {
			t.Errorf("finished while owner file %s existed", name)
		}
		if err := os.Remove(owner); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalEditUnchangedClosedAtExit(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	fixture.open = true
	fixture.poll(t, entry)
	fixture.open = false
	fixture.poll(t, entry)
	fixture.now = fixture.now.Add(localEditCloseDelay)
	if count := fixture.app.countLocalEditsAtExit(); count != 0 {
		t.Fatalf("counted %d unchanged files as unresolved", count)
	}
	fixture.app.stopLocalEdits()
	requireLocalEditRemoved(t, fixture.app, entry)
}

func TestLocalEditResolutions(t *testing.T) {
	for _, action := range []string{"upload", "discard", "overwrite", "copy"} {
		t.Run(action, func(t *testing.T) {
			fixture := newLocalEditFixture(t)
			entry := fixture.begin(t)
			writeEditedCopy(t, entry, "edited")
			conflict := action == "overwrite" || action == "copy"
			if conflict {
				fixture.writeRemote(t, testEditRemote, "external")
				client, err := fixture.session.getSFTP()
				if err != nil {
					t.Fatal(err)
				}
				originalTime := time.Unix(entry.manifest.Original.Time, 0)
				if err := client.Chtimes(testEditRemote, originalTime, originalTime); err != nil {
					t.Fatal(err)
				}
			}
			fixture.closeFile(t, entry)
			if entry.view.State != "asking" || entry.view.Conflict != conflict || entry.view.Current == nil {
				t.Fatalf("unexpected decision state %+v", entry.view)
			}
			if conflict {
				err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload")
				if err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
					t.Fatalf("upload conflict = %v", err)
				}
				fixture.requireRemote(t, testEditRemote, "external")
			}
			if action == "copy" {
				fixture.writeRemote(t, "/report (salinan).txt", "existing copy")
			}
			if err := fixture.app.ResolveLocalEdit(entry.view.ID, action); err != nil {
				t.Fatal(err)
			}
			requireLocalEditRemoved(t, fixture.app, entry)
			switch action {
			case "copy":
				fixture.requireRemote(t, "/report (salinan).txt", "existing copy")
				fixture.requireRemote(t, "/report (salinan 2).txt", "edited")
				fixture.requireRemote(t, testEditRemote, "external")
			case "discard":
				fixture.requireRemote(t, testEditRemote, "original")
			default:
				fixture.requireRemote(t, testEditRemote, "edited")
			}
		})
	}
}

func TestLocalEditFailedUploadAndReconnect(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "edited")
	fixture.closeFile(t, entry)
	fixture.denyWrite.Store(true)
	if err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload"); err == nil {
		t.Fatal("uploaded without write permission")
	}
	fixture.denyWrite.Store(false)
	fixture.app.sessMu.Lock()
	delete(fixture.app.sessions, fixture.session.ID)
	fixture.app.sessMu.Unlock()
	if err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload"); err == nil {
		t.Fatal("uploaded without a session")
	}
	data, err := os.ReadFile(entry.file)
	if err != nil || string(data) != "edited" || entry.view.State != "error" {
		t.Fatalf("failed upload lost edits: %q, %v, %+v", data, err, entry.view)
	}
	fixture.requireRemote(t, testEditRemote, "original")
	reconnected := newSession(fixture.app, fixture.session.prof, "secret", 80, 24)
	if err := reconnected.connect(startScript("", "")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reconnected.close)
	reconnected.setState(stateConnected, "")
	fixture.app.sessMu.Lock()
	fixture.app.sessions[reconnected.ID] = reconnected
	fixture.app.sessMu.Unlock()
	if err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload"); err != nil {
		t.Fatal(err)
	}
	requireLocalEditRemoved(t, fixture.app, entry)
	fixture.requireRemote(t, testEditRemote, "edited")
}

func TestLocalEditNeverSeenOpen(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "edited")
	fixture.now = fixture.now.Add(localEditStartLimit)
	if fixture.poll(t, entry) || entry.view.State != "editing" {
		t.Fatalf("unexpected transition without open evidence: %+v", entry.view)
	}
	if err := fixture.app.FinishLocalEdit(entry.view.ID); err != nil {
		t.Fatal(err)
	}
	fixture.now = fixture.now.Add(localEditCloseDelay)
	fixture.poll(t, entry)
	if entry.view.State != "asking" {
		t.Fatalf("manual finish left state %s", entry.view.State)
	}
}

func TestLocalEditLeftoverAndInstanceLock(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "edited")
	fixture.closeFile(t, entry)
	second := NewApp()
	second.localEdits.root = fixture.app.localEdits.root
	t.Cleanup(second.stopLocalEdits)
	if edits := second.ListLocalEdits(); len(edits) != 0 {
		t.Fatalf("second instance acquired a live edit: %+v", edits)
	}
	if count := fixture.app.countLocalEditsAtExit(); count != 1 {
		t.Fatalf("app counted %d unresolved edits", count)
	}
	fixture.app.stopLocalEdits()
	if edits := second.ListLocalEdits(); len(edits) != 1 || edits[0].State != "leftover" {
		t.Fatalf("released edit was not available to the second instance: %+v", edits)
	}
	second.stopLocalEdits()
	restarted := NewApp()
	restarted.localEdits.root = fixture.app.localEdits.root
	t.Cleanup(restarted.stopLocalEdits)
	edits := restarted.ListLocalEdits()
	if len(edits) != 1 || edits[0].State != "leftover" || edits[0].ID != entry.view.ID {
		t.Fatalf("restored cards = %+v", edits)
	}
	if err := restarted.ResolveLocalEdit(edits[0].ID, "upload"); err == nil {
		t.Fatal("leftover uploaded without a connection")
	}
	if err := restarted.ResolveLocalEdit(edits[0].ID, "discard"); err != nil {
		t.Fatal(err)
	}
	requireLocalEditRemoved(t, restarted, entry)
}

func TestLocalEditReopenUsesExistingCopy(t *testing.T) {
	fixture := newLocalEditFixture(t)
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "edited")
	again, err := fixture.app.EditLocally(fixture.session.ID, testEditRemote)
	if err != nil || again.ID != entry.view.ID || fixture.opens != 2 {
		t.Fatalf("reopen = %+v, %v, %d opens", again, err, fixture.opens)
	}
	actual, err := os.ReadFile(entry.file)
	if err != nil || string(actual) != "edited" {
		t.Fatalf("reopen changed the copy: %q, %v", actual, err)
	}
}

func TestLocalEditUploadsThroughSymlink(t *testing.T) {
	fixture := newLocalEditFixture(t)
	client, err := fixture.session.getSFTP()
	if err != nil {
		t.Fatal(err)
	}
	const destination = "/destination.txt"
	if err := client.Rename(testEditRemote, destination); err != nil {
		t.Fatal(err)
	}
	if err := client.Symlink(destination, testEditRemote); err != nil {
		t.Fatal(err)
	}
	entry := fixture.begin(t)
	writeEditedCopy(t, entry, "edited")
	fixture.closeFile(t, entry)
	if err := fixture.app.ResolveLocalEdit(entry.view.ID, "upload"); err != nil {
		t.Fatal(err)
	}
	target, err := client.ReadLink(testEditRemote)
	if err != nil || target != destination {
		t.Fatalf("symlink = %q, %v", target, err)
	}
	fixture.requireRemote(t, destination, "edited")
}

func TestLocalEditRefusesExecutables(t *testing.T) {
	fixture := newLocalEditFixture(t)
	for _, name := range []string{"run.exe", "run.EXE.  ", "report.docx.PS1 ", "link.url", "tool.desktop", "package.appxbundle"} {
		_, err := fixture.app.EditLocally(fixture.session.ID, "/"+name)
		if err == nil || !strings.HasPrefix(err.Error(), "confirm:") {
			t.Errorf("%s: expected confirm:, got %v", name, err)
		}
	}
	if fixture.opens != 0 {
		t.Fatal("called the opener for an executable file")
	}
}
