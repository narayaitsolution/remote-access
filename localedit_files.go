package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	localEditManifestName  = "manifest.json"
	localEditLockName      = ".edit.lock"
	localEditManifestLimit = 32 << 10
)

func validLocalEditPath(remote string) bool {
	name := path.Base(remote)
	return len(remote) <= 4096 && name != "." && name != ".." && name != "/" &&
		!strings.HasSuffix(remote, "/") && !strings.ContainsRune(remote, 0)
}

func localEditName(name string) string {
	name = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return '_'
		}
		return character
	}, sanitizeLocal(name))
	name = strings.TrimRight(name, ". ")
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch strings.TrimRight(stem, " ") {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "COM¹", "COM²", "COM³",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³":
		return "_" + name
	}
	if strings.EqualFold(name, localEditManifestName) || strings.EqualFold(name, localEditLockName) {
		return "_" + name
	}
	return name
}

func unsafeLocalEditExtension(ext string) bool {
	switch ext {
	case "", ".exe", ".com", ".scr", ".msi", ".msp", ".mst", ".bat", ".cmd", ".ps1", ".ps1xml", ".ps2", ".ps2xml",
		".psc1", ".psc2", ".psd1", ".psm1", ".vbs", ".vb", ".vbe", ".js", ".jse", ".mjs", ".cjs", ".ws", ".wsf", ".wsc", ".wsh",
		".ahk", ".ahk2", ".au3", ".a3x", ".pssc", ".msh", ".msh1", ".msh2", ".mshxml", ".msh1xml", ".msh2xml", ".job", ".xll", ".vsto",
		".hta", ".reg", ".lnk", ".url", ".website", ".webloc", ".scf", ".jar", ".jnlp", ".cpl", ".msc", ".pif",
		".appx", ".appxbundle", ".msix", ".msixbundle", ".appinstaller", ".application", ".chm", ".hlp",
		".dll", ".ocx", ".sys", ".drv", ".inf", ".ins", ".isp", ".gadget", ".shb", ".shs", ".sct", ".settingcontent-ms",
		".library-ms", ".search-ms", ".searchconnector-ms", ".xbap", ".app", ".action", ".workflow", ".command",
		".dmg", ".pkg", ".mpkg", ".desktop", ".service", ".run", ".bin", ".sh", ".bash", ".zsh", ".fish", ".ksh",
		".csh", ".py", ".pyw", ".pyc", ".pyz", ".pyzw", ".pl", ".pm", ".rb", ".tcl", ".lua", ".php", ".awk", ".deb", ".rpm", ".appimage":
		return true
	}
	return false
}

func localEditRegularFile(file string) (os.FileInfo, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, fmt.Errorf("inspect local edit file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(L("salinan edit bukan file biasa", "edit copy is not a regular file"))
	}
	return info, nil
}

func editVersion(info os.FileInfo) LocalEditVersion {
	return LocalEditVersion{Size: info.Size(), Time: info.ModTime().Unix()}
}

func hashLocalEdit(file string) ([sha256.Size]byte, LocalEditVersion, error) {
	before, err := localEditRegularFile(file)
	if err != nil {
		return [sha256.Size]byte{}, LocalEditVersion{}, err
	}
	source, err := os.Open(file)
	if err != nil {
		return [sha256.Size]byte{}, LocalEditVersion{}, fmt.Errorf("open local edit file: %w", err)
	}
	defer source.Close()
	hasher := sha256.New()
	size, err := io.CopyN(hasher, source, before.Size())
	if err != nil {
		return [sha256.Size]byte{}, LocalEditVersion{}, fmt.Errorf("hash local edit file: %w", err)
	}
	after, err := localEditRegularFile(file)
	if err != nil {
		return [sha256.Size]byte{}, LocalEditVersion{}, err
	}
	if !os.SameFile(before, after) || size != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return [sha256.Size]byte{}, LocalEditVersion{}, errors.New(L("salinan edit berubah saat dibaca", "edit copy changed while being read"))
	}
	return [sha256.Size]byte(hasher.Sum(nil)), editVersion(after), nil
}

func (manager *localEditManager) download(entry *localEditEntry, session *Session, name string) error {
	data, version, err := downloadLocalEdit(session, entry.view.Remote)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(manager.root, 0o700); err != nil {
		return fmt.Errorf("create local edit root: %w", err)
	}
	root, err := os.Lstat(manager.root)
	if err != nil {
		return fmt.Errorf("inspect local edit root: %w", err)
	}
	if !root.IsDir() || root.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid local edit root")
	}
	entry.dir = filepath.Join(manager.root, entry.view.ID)
	if err := os.Mkdir(entry.dir, 0o700); err != nil {
		return fmt.Errorf("create local edit directory: %w", err)
	}
	entry.lock = lockEditorBackup(filepath.Join(entry.dir, localEditLockName))
	if entry.lock == nil {
		manager.cleanFailedDownload(entry)
		return errors.New("lock local edit directory")
	}
	entry.file = filepath.Join(entry.dir, name)
	if err := os.WriteFile(entry.file, data, 0o600); err != nil {
		manager.cleanFailedDownload(entry)
		return fmt.Errorf("write local edit copy: %w", err)
	}
	entry.manifest.Hash, entry.manifest.Original = sha256.Sum256(data), version
	if err := writeLocalEditManifest(entry); err != nil {
		manager.cleanFailedDownload(entry)
		return fmt.Errorf("save local edit manifest: %w", err)
	}
	return nil
}

func writeLocalEditManifest(entry *localEditEntry) error {
	temp, err := os.CreateTemp(entry.dir, ".manifest-*")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(temp.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remove temporary local edit manifest: %v", err)
		}
	}()
	writeErr := json.NewEncoder(temp).Encode(entry.manifest)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(entry.dir, localEditManifestName))
}

func (manager *localEditManager) cleanFailedDownload(entry *localEditEntry) {
	entry.releaseResources()
	if err := os.RemoveAll(entry.dir); err != nil {
		log.Printf("clean incomplete local edit %s: %v", entry.view.ID, err)
	}
}

func (entry *localEditEntry) releaseResources() {
	for _, process := range entry.processes {
		process.close()
	}
	entry.processes = nil
	if entry.lock != nil {
		if err := entry.lock.Close(); err != nil {
			log.Printf("release local edit lock %s: %v", entry.view.ID, err)
		}
		entry.lock = nil
	}
}

func (entry *localEditEntry) trackProcess(process localEditProcess) {
	entry.pruneProcesses()
	if process.running == nil {
		return
	}
	entry.processes = append(entry.processes, process)
	if process.identity.PID == 0 {
		return
	}
	entry.manifest.Processes = nil
	for _, process := range entry.processes {
		if process.identity.PID != 0 {
			entry.manifest.Processes = append(entry.manifest.Processes, process.identity)
		}
	}
	if err := writeLocalEditManifest(entry); err != nil {
		log.Printf("record local edit process %s: %v", entry.view.ID, err)
	}
}

func (a *App) removeLocalEdit(entry *localEditEntry, uploaded string) error {
	if err := deleteLocalEditFiles(entry); err != nil {
		a.updateLocalEdit(entry, "error", err)
		return err
	}
	a.localEdits.mu.Lock()
	entry.view.Uploaded = uploaded
	a.localEdits.mu.Unlock()
	a.updateLocalEdit(entry, "closed", nil)
	return nil
}

func deleteLocalEditFiles(entry *localEditEntry) error {
	if err := os.Remove(entry.file); err != nil {
		return fmt.Errorf("delete local edit copy: %w", err)
	}
	if err := os.Remove(filepath.Join(entry.dir, localEditManifestName)); err != nil {
		log.Printf("remove local edit manifest %s: %v", entry.view.ID, err)
	}
	entry.releaseResources()
	if err := os.RemoveAll(entry.dir); err != nil {
		log.Printf("remove local edit directory %s: %v", entry.view.ID, err)
	}
	return nil
}

func (manager *localEditManager) restore() {
	manager.mu.Lock()
	if manager.stopping || manager.restoring {
		manager.mu.Unlock()
		return
	}
	manager.restoring = true
	manager.work.Add(1)
	manager.mu.Unlock()
	defer func() {
		manager.mu.Lock()
		manager.restoring = false
		manager.mu.Unlock()
		manager.work.Done()
	}()
	root, err := os.Lstat(manager.root)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("inspect local edit directory: %v", err)
		return
	}
	if !root.IsDir() || root.Mode()&os.ModeSymlink != 0 {
		return
	}
	dirs, err := os.ReadDir(manager.root)
	if err != nil {
		log.Printf("read local edit directory: %v", err)
		return
	}
	for _, dir := range dirs {
		id := dir.Name()
		if !dir.IsDir() || len(id) != 12 {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil {
			continue
		}
		manager.mu.Lock()
		known := manager.entries[id] != nil
		manager.mu.Unlock()
		if known {
			continue
		}
		if entry := manager.restoreEntry(id); entry != nil {
			manager.mu.Lock()
			manager.entries[id] = entry
			manager.mu.Unlock()
		}
	}
}

func (manager *localEditManager) restoreEntry(id string) *localEditEntry {
	dir := filepath.Join(manager.root, id)
	manifestPath := filepath.Join(dir, localEditManifestName)
	if _, err := localEditRegularFile(manifestPath); err != nil {
		return nil
	}
	lockPath := filepath.Join(dir, localEditLockName)
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	lock := lockEditorBackup(lockPath)
	if lock == nil {
		return nil
	}
	entry := &localEditEntry{dir: dir, lock: lock}
	if err := entry.readManifest(manifestPath, id); err != nil {
		entry.releaseResources()
		log.Printf("restore local edit %s: %v", id, err)
		return nil
	}
	return entry
}

func (entry *localEditEntry) readManifest(manifestPath, id string) error {
	info, err := localEditRegularFile(manifestPath)
	if err != nil {
		return err
	}
	if info.Size() > localEditManifestLimit {
		return errors.New("local edit manifest is too large")
	}
	file, err := os.Open(manifestPath)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := json.NewDecoder(io.LimitReader(file, localEditManifestLimit)).Decode(&entry.manifest); err != nil {
		return err
	}
	manifest := entry.manifest
	name := path.Base(manifest.Remote)
	localName := localEditName(name)
	ext := strings.ToLower(filepath.Ext(localName))
	if manifest.Profile == "" || !validLocalEditPath(manifest.Remote) || unsafeLocalEditExtension(ext) {
		return errors.New("invalid local edit manifest")
	}
	entry.file = filepath.Join(entry.dir, localName)
	info, err = localEditRegularFile(entry.file)
	if err != nil {
		return err
	}
	entry.view = LocalEdit{ID: id, Remote: manifest.Remote, Name: name, Server: manifest.Server,
		State: "leftover", Local: editVersion(info), Revision: 1}
	for _, identity := range manifest.Processes {
		if process := restoreLocalEditProcess(identity); process.running != nil {
			entry.processes = append(entry.processes, process)
		}
	}
	return nil
}

func (entry *localEditEntry) pruneProcesses() {
	running := entry.processes[:0]
	for _, process := range entry.processes {
		if process.running() {
			running = append(running, process)
		} else {
			process.close()
		}
	}
	entry.processes = running
}

// Programs such as Word keep running for other documents, so a file that was
// seen locked is closed once its lock is gone.
func (manager *localEditManager) isOpen(entry *localEditEntry) (bool, error) {
	entry.pruneProcesses()
	locked, err := manager.isLocked(entry)
	if err != nil {
		return false, err
	}
	if locked {
		entry.seenLocked = true
		return true, nil
	}
	return len(entry.processes) != 0 && !entry.seenLocked, nil
}

func (manager *localEditManager) isLocked(entry *localEditEntry) (bool, error) {
	base := filepath.Base(entry.file)
	names := []string{"~$" + base, ".~lock." + base + "#"}
	runes := []rune(base)
	if len(runes) > 2 {
		names = append(names, "~$"+string(runes[2:]))
	}
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(entry.dir, name)); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("inspect edit owner file: %w", err)
		}
	}
	return manager.probe(entry.file)
}

func (a *App) countLocalEditsAtExit() int {
	count := 0
	for _, snapshot := range a.ListLocalEdits() {
		entry, err := a.localEdits.claim(snapshot.ID)
		if err != nil {
			count++
			continue
		}
		if a.localEdits.keepAtExit(entry) {
			count++
		}
		a.localEdits.release(entry)
	}
	return count
}

func (manager *localEditManager) keepAtExit(entry *localEditEntry) bool {
	open, err := manager.isOpen(entry)
	if open || err != nil {
		return true
	}
	if entry.view.State == "editing" {
		if !entry.seenOpen && manager.now().Sub(entry.opened) < localEditStartLimit {
			return true
		}
		if entry.seenOpen && (entry.closedAt.IsZero() || manager.now().Sub(entry.closedAt) < localEditCloseDelay) {
			return true
		}
	}
	hash, _, err := hashLocalEdit(entry.file)
	return err != nil || hash != entry.manifest.Hash
}

func (a *App) stopLocalEdits() {
	a.initLocalEdits()
	manager := &a.localEdits
	manager.mu.Lock()
	if manager.stopping {
		manager.mu.Unlock()
		return
	}
	manager.stopping = true
	close(manager.stop)
	manager.mu.Unlock()
	manager.work.Wait()
	for id, entry := range manager.entries {
		if !manager.keepAtExit(entry) {
			if err := deleteLocalEditFiles(entry); err != nil {
				log.Printf("clean unchanged local edit %s: %v", id, err)
			}
		}
		entry.releaseResources()
	}
	manager.mu.Lock()
	clear(manager.entries)
	manager.mu.Unlock()
}
