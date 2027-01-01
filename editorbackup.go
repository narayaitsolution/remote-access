package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const (
	maxLocalEditBytes    = 50 << 20
	editorBackupName     = "editor-session.json"
	editorBackupLockName = "editor-session.lock"
)

type editorBackupLock struct {
	once    sync.Once
	gate    chan struct{}
	file    *os.File
	stopped bool
}

func (b *editorBackupLock) enter() func() {
	b.once.Do(func() { b.gate = make(chan struct{}, 1) })
	b.gate <- struct{}{}
	return func() { <-b.gate }
}

func (b *editorBackupLock) release() {
	if b.file != nil {
		b.file.Close()
		b.file = nil
	}
}

func (b *editorBackupLock) stop() {
	defer b.enter()()
	b.stopped = true
	b.release()
}

func (a *App) ownsEditorBackup() bool {
	b := &a.backup
	if b.stopped || a.cfgPath == "" {
		return false
	}
	if b.file == nil {
		b.file = lockEditorBackup(filepath.Join(filepath.Dir(a.cfgPath), editorBackupLockName))
	}
	return b.file != nil
}

func (a *App) OwnsEditorBackup() bool {
	defer a.backup.enter()()
	return a.ownsEditorBackup()
}

func (a *App) restartWithEditorBackupReleased(start func() error) error {
	b := &a.backup
	defer b.enter()()
	owned := b.file != nil
	b.release()
	if err := start(); err != nil {
		if owned {
			a.ownsEditorBackup()
		}
		return err
	}
	b.stopped = true
	return nil
}

func (a *App) SaveEditorBackup(data string) error {
	if len(data) > maxLocalEditBytes {
		return backupTooLarge()
	}
	defer a.backup.enter()()
	if !a.ownsEditorBackup() {
		return errors.New(L("cadangan editor tidak dapat dikunci", "cannot lock editor backup"))
	}
	dst := filepath.Join(filepath.Dir(a.cfgPath), editorBackupName)
	if data == "" {
		err := os.Remove(dst)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeEditorBackup(dst, data)
}

func writeEditorBackup(dst, data string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".editor-session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := io.WriteString(f, data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return fmt.Errorf("%s: %w", L("gagal menulis cadangan editor", "cannot write editor backup"), err)
	}
	return os.Rename(f.Name(), dst)
}

func (a *App) LoadEditorBackup() (string, error) {
	defer a.backup.enter()()
	if !a.ownsEditorBackup() {
		return "", nil
	}
	root, err := os.OpenRoot(filepath.Dir(a.cfgPath))
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(editorBackupName)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New(L("cadangan editor bukan file biasa", "editor backup is not a regular file"))
	}
	if info.Size() > maxLocalEditBytes {
		return "", backupTooLarge()
	}
	b, err := io.ReadAll(io.LimitReader(f, maxLocalEditBytes+1))
	if err == nil && len(b) > maxLocalEditBytes {
		err = backupTooLarge()
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func backupTooLarge() error {
	return errors.New(L("cadangan editor melebihi 50 MB", "editor backup exceeds 50 MB"))
}
