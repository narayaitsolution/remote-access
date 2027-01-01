package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type LocalEditVersion struct {
	Size int64 `json:"size"`
	Time int64 `json:"time"`
}

type LocalEdit struct {
	ID       string            `json:"id"`
	Session  string            `json:"sessId"`
	Remote   string            `json:"remote"`
	Name     string            `json:"name"`
	Server   string            `json:"server"`
	App      string            `json:"app"`
	State    string            `json:"state"`
	Error    string            `json:"error"`
	Conflict bool              `json:"conflict"`
	Local    LocalEditVersion  `json:"local"`
	Current  *LocalEditVersion `json:"current"`
	Uploaded string            `json:"uploaded"`
	Revision int               `json:"revision"`
}

type localEditManifest struct {
	Remote    string                     `json:"remote"`
	Profile   string                     `json:"profile"`
	Server    string                     `json:"server"`
	Hash      [sha256.Size]byte          `json:"hash"`
	Original  LocalEditVersion           `json:"original"`
	Processes []localEditProcessIdentity `json:"processes,omitempty"`
}

type localEditProcessIdentity struct {
	PID     uint32 `json:"pid"`
	Started int64  `json:"started"`
}

type localEditProcess struct {
	identity localEditProcessIdentity
	running  func() bool
	close    func()
}

type localEditEntry struct {
	view       LocalEdit
	manifest   localEditManifest
	dir        string
	file       string
	lock       *os.File
	processes  []localEditProcess
	busy       bool
	watching   bool
	opened     time.Time
	seenOpen   bool
	seenLocked bool
	closedAt   time.Time
}

type localEditManager struct {
	mu          sync.Mutex
	init        sync.Once
	work        sync.WaitGroup
	entries     map[string]*localEditEntry
	stop        chan struct{}
	stopping    bool
	restoring   bool
	root        string
	open        func(string) (localEditProcess, error)
	association func(string) string
	probe       func(string) (bool, error)
	now         func() time.Time
	interval    time.Duration
}

const (
	localEditCloseDelay = 3 * time.Second
	localEditStartLimit = 2 * time.Minute
)

func (a *App) initLocalEdits() {
	manager := &a.localEdits
	manager.init.Do(func() {
		manager.entries = make(map[string]*localEditEntry)
		manager.stop = make(chan struct{})
		if manager.root == "" {
			manager.root = localEditRoot()
		}
		if manager.open == nil {
			manager.open = openLocalEditProgram
		}
		if manager.association == nil {
			manager.association = associatedApp
		}
		if manager.probe == nil {
			manager.probe = probeLocalEditFile
		}
		if manager.now == nil {
			manager.now = time.Now
		}
		if manager.interval == 0 {
			manager.interval = time.Second
		}
		manager.restore()
	})
}

// The temp folder is shared between users on Linux and macOS, the cache folder is not.
func localEditRoot() string {
	if runtime.GOOS != "windows" {
		if cache, err := os.UserCacheDir(); err == nil {
			return filepath.Join(cache, "RemoteTerminal", "edit")
		}
	}
	return filepath.Join(os.TempDir(), "remote-terminal-edit")
}

func (a *App) EditLocally(id, remote string) (LocalEdit, error) {
	if id == "local" {
		return LocalEdit{}, errors.New("local files are opened with OpenLocalFile")
	}
	name := path.Base(remote)
	localName := localEditName(name)
	ext := strings.ToLower(filepath.Ext(localName))
	if unsafeLocalEditExtension(ext) || platformLocalProgram(ext) {
		return LocalEdit{}, errors.New(L("confirm:File ini hanya dapat diunduh.", "confirm:This file can only be downloaded."))
	}
	if !validLocalEditPath(remote) {
		return LocalEdit{}, errors.New(L("path file tidak valid", "invalid file path"))
	}
	session, err := a.session(id)
	if err != nil {
		return LocalEdit{}, err
	}
	a.initLocalEdits()
	manager := &a.localEdits
	program := manager.association(ext)
	manager.mu.Lock()
	if manager.stopping {
		manager.mu.Unlock()
		return LocalEdit{}, localEditStopping()
	}
	for _, entry := range manager.entries {
		if entry.manifest.Profile == session.prof.ID && entry.view.Remote == remote {
			snapshot := entry.view
			manager.mu.Unlock()
			if snapshot.State == "downloading" {
				return snapshot, nil
			}
			return snapshot, a.ReopenLocalEdit(snapshot.ID)
		}
	}
	if program == "" {
		manager.mu.Unlock()
		return LocalEdit{}, noLocalEditApp(ext)
	}
	editID := newID()
	server := session.prof.Name
	if server == "" {
		server = session.prof.Host
	}
	entry := &localEditEntry{
		view:     LocalEdit{ID: editID, Session: id, Remote: remote, Name: name, Server: server, App: program, State: "downloading", Revision: 1},
		manifest: localEditManifest{Remote: remote, Profile: session.prof.ID, Server: server},
		busy:     true,
	}
	manager.entries[editID] = entry
	manager.work.Add(1)
	snapshot := entry.view
	manager.mu.Unlock()
	defer manager.release(entry)
	a.emit("localEdit", snapshot)

	if err := manager.download(entry, session, localName); err != nil {
		a.updateLocalEdit(entry, "closed", err)
		return LocalEdit{}, err
	}
	if err := a.openLocalEdit(entry); err != nil {
		return LocalEdit{}, err
	}
	manager.mu.Lock()
	snapshot = entry.view
	manager.mu.Unlock()
	return snapshot, nil
}

func noLocalEditApp(ext string) error {
	return fmt.Errorf(L("noapp:Tidak ada aplikasi untuk membuka file %s", "noapp:No application can open %s files"), ext)
}

func (a *App) ListLocalEdits() []LocalEdit {
	a.initLocalEdits()
	manager := &a.localEdits
	manager.restore()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	edits := make([]LocalEdit, 0, len(manager.entries))
	for _, entry := range manager.entries {
		edits = append(edits, entry.view)
	}
	return edits
}

func localEditStopping() error {
	return errors.New(L("aplikasi sedang ditutup", "application is shutting down"))
}

func (manager *localEditManager) claim(id string) (*localEditEntry, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.stopping {
		return nil, localEditStopping()
	}
	entry := manager.entries[id]
	if entry == nil {
		return nil, errors.New(L("file edit tidak ditemukan", "edit file not found"))
	}
	if entry.busy {
		return nil, errors.New(L("file edit sedang diproses", "edit file is being processed"))
	}
	entry.busy = true
	manager.work.Add(1)
	return entry, nil
}

func (manager *localEditManager) release(entry *localEditEntry) {
	manager.mu.Lock()
	entry.busy = false
	manager.mu.Unlock()
	manager.work.Done()
}

func (a *App) updateLocalEdit(entry *localEditEntry, state string, err error) {
	manager := &a.localEdits
	manager.mu.Lock()
	entry.view.State = state
	entry.view.Error = ""
	if err != nil {
		entry.view.Error = err.Error()
	}
	entry.view.Revision++
	snapshot := entry.view
	if state == "closed" {
		delete(manager.entries, snapshot.ID)
	}
	manager.mu.Unlock()
	a.emit("localEdit", snapshot)
}

func (a *App) ReopenLocalEdit(id string) error {
	a.initLocalEdits()
	entry, err := a.localEdits.claim(id)
	if err != nil {
		return err
	}
	defer a.localEdits.release(entry)
	return a.openLocalEdit(entry)
}

func (a *App) openLocalEdit(entry *localEditEntry) error {
	if _, err := localEditRegularFile(entry.file); err != nil {
		a.updateLocalEdit(entry, "error", err)
		return err
	}
	manager := &a.localEdits
	program := entry.view.App
	if program == "" {
		ext := filepath.Ext(entry.file)
		program = manager.association(ext)
		if program == "" {
			return noLocalEditApp(ext)
		}
	}
	process, err := manager.open(entry.file)
	if err != nil {
		err = fmt.Errorf(L("gagal membuka %s: %w", "failed to open %s: %w"), entry.view.Name, err)
		if entry.view.State != "editing" {
			a.updateLocalEdit(entry, "error", err)
		}
		return err
	}
	entry.trackProcess(process)
	entry.opened = manager.now()
	entry.seenOpen, entry.seenLocked, entry.closedAt = false, false, time.Time{}
	manager.mu.Lock()
	entry.view.App = program
	entry.view.Conflict, entry.view.Current = false, nil
	manager.mu.Unlock()
	a.updateLocalEdit(entry, "editing", nil)
	a.startLocalEditWatcher(entry)
	return nil
}

func (a *App) startLocalEditWatcher(entry *localEditEntry) {
	manager := &a.localEdits
	manager.mu.Lock()
	if manager.stopping || entry.watching {
		manager.mu.Unlock()
		return
	}
	entry.watching = true
	manager.work.Add(1)
	manager.mu.Unlock()
	go a.watchLocalEdit(entry)
}

func (a *App) watchLocalEdit(entry *localEditEntry) {
	manager := &a.localEdits
	defer manager.work.Done()
	ticker := time.NewTicker(manager.interval)
	defer ticker.Stop()
	for {
		select {
		case <-manager.stop:
			return
		case <-ticker.C:
			claimed, err := manager.claim(entry.view.ID)
			if err != nil {
				manager.mu.Lock()
				missing := manager.entries[entry.view.ID] == nil
				manager.mu.Unlock()
				if missing {
					return
				}
				continue
			}
			keepWatching := a.pollLocalEdit(claimed)
			if !keepWatching {
				manager.mu.Lock()
				entry.watching = false
				manager.mu.Unlock()
			}
			manager.release(claimed)
			if !keepWatching {
				return
			}
		}
	}
}

func (a *App) pollLocalEdit(entry *localEditEntry) bool {
	if entry.view.State != "editing" {
		return false
	}
	manager := &a.localEdits
	now := manager.now()
	open, err := manager.isOpen(entry)
	if err != nil || open {
		entry.closedAt = time.Time{}
		entry.seenOpen = entry.seenOpen || open
		return true
	}
	if !entry.seenOpen {
		return now.Sub(entry.opened) < localEditStartLimit
	}
	if entry.closedAt.IsZero() {
		entry.closedAt = now
	}
	if now.Sub(entry.closedAt) >= localEditCloseDelay {
		a.assessLocalEdit(entry)
		return entry.view.State == "editing"
	}
	return true
}

func (a *App) FinishLocalEdit(id string) error {
	a.initLocalEdits()
	entry, err := a.localEdits.claim(id)
	if err != nil {
		return err
	}
	defer a.localEdits.release(entry)
	if entry.view.State != "editing" {
		return errors.New(L("file ini sedang menunggu keputusan", "this file is awaiting a decision"))
	}
	if err := a.requireLocalEditClosed(entry); err != nil {
		return err
	}
	entry.seenOpen = true
	if entry.closedAt.IsZero() {
		entry.closedAt = a.localEdits.now()
	}
	a.startLocalEditWatcher(entry)
	return nil
}

func (a *App) requireLocalEditClosed(entry *localEditEntry) error {
	open, err := a.localEdits.isOpen(entry)
	if err != nil {
		return err
	}
	if open {
		return errors.New(L("Tutup file di aplikasinya terlebih dahulu.", "Close the file in its application first."))
	}
	return nil
}

func (a *App) assessLocalEdit(entry *localEditEntry) error {
	if err := a.requireLocalEditClosed(entry); err != nil {
		return err
	}
	hash, version, err := hashLocalEdit(entry.file)
	if err != nil {
		a.updateLocalEdit(entry, "error", err)
		return err
	}
	if hash == entry.manifest.Hash {
		return a.removeLocalEdit(entry, "")
	}
	current, conflict, err := a.checkLocalEditServer(entry)
	a.setLocalEditVersions(entry, version, current, conflict)
	a.updateLocalEdit(entry, "asking", err)
	return nil
}

func (a *App) setLocalEditVersions(entry *localEditEntry, local LocalEditVersion, current *LocalEditVersion, conflict bool) {
	a.localEdits.mu.Lock()
	entry.view.Local, entry.view.Current, entry.view.Conflict = local, current, conflict
	a.localEdits.mu.Unlock()
}

func (a *App) ResolveLocalEdit(id, action string) error {
	switch action {
	case "upload", "overwrite", "copy", "discard":
	default:
		return errors.New(L("tindakan edit tidak valid", "invalid edit action"))
	}
	a.initLocalEdits()
	entry, err := a.localEdits.claim(id)
	if err != nil {
		return err
	}
	defer a.localEdits.release(entry)
	switch entry.view.State {
	case "asking", "error", "leftover":
	default:
		return errors.New(L("Selesaikan pengeditan file terlebih dahulu.", "Finish editing the file first."))
	}
	if err := a.requireLocalEditClosed(entry); err != nil {
		return err
	}
	if action == "discard" {
		return a.removeLocalEdit(entry, "")
	}
	a.updateLocalEdit(entry, "uploading", nil)
	target, err := a.uploadLocalEdit(entry, action)
	if err != nil {
		a.updateLocalEdit(entry, "error", err)
		return err
	}
	return a.removeLocalEdit(entry, target)
}
