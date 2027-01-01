package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

const localEditVerifyLimit = 20 << 20

func downloadLocalEdit(session *Session, remote string) ([]byte, LocalEditVersion, error) {
	client, err := session.getSFTP()
	if err != nil {
		return nil, LocalEditVersion{}, err
	}
	info, err := client.Stat(remote)
	if err != nil {
		return nil, LocalEditVersion{}, fmt.Errorf("stat remote edit file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, LocalEditVersion{}, errors.New(L("bukan file biasa", "not a regular file"))
	}
	tooLarge := errors.New(L("File terlalu besar untuk dibuka (maks 64 MB). Gunakan Download.", "File is too large to open (64 MB max). Use Download."))
	if info.Size() > maxViewBytes {
		return nil, LocalEditVersion{}, tooLarge
	}
	source, err := client.Open(remote)
	if err != nil {
		return nil, LocalEditVersion{}, fmt.Errorf("open remote edit file: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(source, maxViewBytes+1))
	if err := errors.Join(readErr, source.Close()); err != nil {
		return nil, LocalEditVersion{}, fmt.Errorf("download remote edit file: %w", err)
	}
	if len(data) > maxViewBytes {
		return nil, LocalEditVersion{}, tooLarge
	}
	after, err := client.Stat(remote)
	if err != nil {
		return nil, LocalEditVersion{}, fmt.Errorf("recheck downloaded remote file: %w", err)
	}
	version := editVersion(info)
	if int64(len(data)) != version.Size || version != editVersion(after) {
		return nil, LocalEditVersion{}, errors.New(L("file server berubah saat diunduh", "server file changed during download"))
	}
	return data, version, nil
}

func (a *App) localEditClient(entry *localEditEntry) (*sftp.Client, error) {
	a.sessMu.Lock()
	preferred := a.sessions[entry.view.Session]
	sessions := make([]*Session, 0, len(a.sessions))
	if !a.sessStopping {
		if preferred != nil && preferred.prof.ID == entry.manifest.Profile {
			sessions = append(sessions, preferred)
		}
		for _, session := range a.sessions {
			if session != preferred && session.ID != "local" && session.prof.ID == entry.manifest.Profile {
				sessions = append(sessions, session)
			}
		}
	}
	a.sessMu.Unlock()
	var problem error
	for _, session := range sessions {
		session.mu.Lock()
		live := session.state == stateConnected && !session.closed
		session.mu.Unlock()
		if live {
			client, err := session.getSFTP()
			if err == nil {
				return client, nil
			}
			problem = err
		}
	}
	if problem != nil {
		return nil, fmt.Errorf(L("Akses file di %s gagal: %w", "File access on %s failed: %w"), entry.view.Server, problem)
	}
	return nil, fmt.Errorf(L("Sambungkan ke %s lalu coba lagi.", "Connect to %s and try again."), entry.view.Server)
}

func (a *App) checkLocalEditServer(entry *localEditEntry) (*LocalEditVersion, bool, error) {
	client, err := a.localEditClient(entry)
	if err != nil {
		return nil, false, err
	}
	_, version, conflict, err := localEditRemoteVersion(client, entry.manifest)
	return version, conflict, err
}

func localEditRemoteVersion(client *sftp.Client, manifest localEditManifest) (os.FileInfo, *LocalEditVersion, bool, error) {
	info, err := client.Stat(manifest.Remote)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, true, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("stat server version: %w", err)
	}
	version := editVersion(info)
	if !info.Mode().IsRegular() || version != manifest.Original {
		return info, &version, true, nil
	}
	hash, size, err := hashLocalEditRemote(client, manifest.Remote, version.Size)
	if err != nil {
		return info, &version, false, err
	}
	return info, &version, size != version.Size || hash != manifest.Hash, nil
}

func hashLocalEditRemote(client *sftp.Client, target string, expectedSize int64) ([sha256.Size]byte, int64, error) {
	file, err := client.Open(target)
	if err != nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("open server file for verification: %w", err)
	}
	hash := sha256.New()
	size, readErr := io.Copy(hash, io.LimitReader(file, expectedSize+1))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("hash server file: %w", err)
	}
	return [sha256.Size]byte(hash.Sum(nil)), size, nil
}

func localEditConflict() error {
	return errors.New(L("conflict:File di server sudah berubah sejak diunduh.", "conflict:The server file has changed since download."))
}

func (a *App) uploadLocalEdit(entry *localEditEntry, action string) (string, error) {
	client, err := a.localEditClient(entry)
	if err != nil {
		return "", err
	}
	hash, local, err := hashLocalEdit(entry.file)
	if err != nil {
		return "", err
	}
	info, current, conflict, err := localEditRemoteVersion(client, entry.manifest)
	a.setLocalEditVersions(entry, local, current, conflict)
	if err != nil {
		return "", err
	}
	if conflict && action == "upload" {
		return "", localEditConflict()
	}
	target := entry.manifest.Remote
	if action == "copy" {
		target, err = uploadLocalEditCopy(client, entry.file, target, info)
	} else {
		err = uploadLocalEditReplace(client, entry, info, action)
	}
	if err != nil {
		if strings.HasPrefix(err.Error(), "conflict:") {
			_, current, _, statErr := localEditRemoteVersion(client, entry.manifest)
			if statErr == nil {
				a.setLocalEditVersions(entry, local, current, true)
			}
		}
		return "", err
	}
	if err := verifyLocalEditUpload(client, target, local, hash); err != nil {
		return "", err
	}
	if err := a.requireLocalEditClosed(entry); err != nil {
		return "", err
	}
	after, _, err := hashLocalEdit(entry.file)
	if err != nil {
		return "", err
	}
	if after != hash {
		return "", errors.New(L("Salinan lokal berubah selama upload. Coba lagi.", "The local copy changed during upload. Try again."))
	}
	return target, nil
}

func uploadLocalEditReplace(client *sftp.Client, entry *localEditEntry, info os.FileInfo, action string) error {
	target := entry.manifest.Remote
	link, err := client.Lstat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect upload target: %w", err)
	}
	if link != nil && link.Mode()&os.ModeSymlink != 0 {
		if err := checkLocalEditReplace(client, entry, info, action); err != nil {
			return err
		}
		flags := os.O_WRONLY | os.O_TRUNC
		if info == nil {
			flags |= os.O_CREATE
		}
		return writeLocalEditRemote(client, entry.file, target, flags)
	}
	temp := path.Join(path.Dir(target), ".remote-terminal-edit-"+newID())
	file, err := client.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err == nil {
		defer removeLocalEditRemoteTemp(client, temp)
		if err := fillLocalEditRemote(entry.file, file); err != nil {
			return err
		}
		if info != nil {
			err = copyLocalEditAttributes(client, temp, info)
		}
		if err == nil {
			if err := checkLocalEditReplace(client, entry, info, action); err != nil {
				return err
			}
			if _, supported := client.HasExtension("posix-rename@openssh.com"); supported {
				err = client.PosixRename(temp, target)
			} else {
				err = client.Rename(temp, target)
			}
			if err == nil {
				return nil
			}
		}
	}
	if checkErr := checkLocalEditReplace(client, entry, info, action); checkErr != nil {
		return checkErr
	}
	flags := os.O_WRONLY | os.O_TRUNC
	if info == nil {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	if writeErr := writeLocalEditRemote(client, entry.file, target, flags); writeErr != nil {
		return fmt.Errorf("replace server file: %w", errors.Join(err, writeErr))
	}
	return nil
}

// An error makes the caller write into the existing file, which keeps its owner.
func copyLocalEditAttributes(client *sftp.Client, temp string, original os.FileInfo) error {
	created, err := client.Stat(temp)
	if err != nil {
		return err
	}
	want, wantOK := original.Sys().(*sftp.FileStat)
	have, haveOK := created.Sys().(*sftp.FileStat)
	if wantOK && haveOK && (want.UID != have.UID || want.GID != have.GID) {
		if err := client.Chown(temp, int(want.UID), int(want.GID)); err != nil {
			return err
		}
	}
	return client.Chmod(temp, original.Mode().Perm())
}

func checkLocalEditReplace(client *sftp.Client, entry *localEditEntry, previous os.FileInfo, action string) error {
	info, _, conflict, err := localEditRemoteVersion(client, entry.manifest)
	if err != nil {
		return err
	}
	if action == "upload" && conflict || (info == nil) != (previous == nil) {
		return localEditConflict()
	}
	if info != nil {
		if !info.Mode().IsRegular() {
			return errors.New(L("tujuan upload bukan file biasa", "upload target is not a regular file"))
		}
		if editVersion(info) != editVersion(previous) {
			return localEditConflict()
		}
	}
	return nil
}

func localEditCopyName(remote string, number int) string {
	ext := path.Ext(remote)
	if ext == path.Base(remote) {
		ext = ""
	}
	suffix := " (salinan)"
	if number > 1 {
		suffix = fmt.Sprintf(" (salinan %d)", number)
	}
	return strings.TrimSuffix(remote, ext) + suffix + ext
}

func uploadLocalEditCopy(client *sftp.Client, source, remote string, info os.FileInfo) (string, error) {
	var temp string
	if _, supported := client.HasExtension("hardlink@openssh.com"); supported {
		candidate := path.Join(path.Dir(remote), ".remote-terminal-edit-"+newID())
		staged, err := client.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			defer removeLocalEditRemoteTemp(client, candidate)
			if err := fillLocalEditRemote(source, staged); err != nil {
				return "", err
			}
			if info == nil || client.Chmod(candidate, info.Mode().Perm()) == nil {
				temp = candidate
			}
		}
	}
	for number := 1; number <= 1000; number++ {
		target := localEditCopyName(remote, number)
		// SFTP v3 may return a generic failure for an existing destination.
		if _, err := client.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect server copy name: %w", err)
		}
		if temp != "" {
			if err := client.Link(temp, target); err == nil {
				return target, nil
			}
		}
		file, err := client.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			if _, statErr := client.Lstat(target); statErr == nil {
				continue
			}
			return "", fmt.Errorf("create server copy: %w", err)
		}
		if err := fillLocalEditRemote(source, file); err != nil {
			removeLocalEditRemoteTemp(client, target)
			return "", err
		}
		if info != nil {
			if err := client.Chmod(target, info.Mode().Perm()); err != nil {
				removeLocalEditRemoteTemp(client, target)
				return "", fmt.Errorf("apply server copy permissions: %w", err)
			}
		}
		return target, nil
	}
	return "", errors.New(L("tidak ada nama salinan yang tersedia", "no unused server copy name is available"))
}

func writeLocalEditRemote(client *sftp.Client, source, target string, flags int) error {
	local, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open edit copy for upload: %w", err)
	}
	defer local.Close()
	file, err := client.OpenFile(target, flags)
	if err != nil {
		return fmt.Errorf("open server upload target: %w", err)
	}
	return streamLocalEditRemote(local, file)
}

func fillLocalEditRemote(source string, target *sftp.File) error {
	local, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open edit copy for upload: %w", errors.Join(err, target.Close()))
	}
	defer local.Close()
	return streamLocalEditRemote(local, target)
}

func streamLocalEditRemote(local *os.File, target *sftp.File) error {
	_, writeErr := io.Copy(target, local)
	if err := errors.Join(writeErr, target.Close()); err != nil {
		return fmt.Errorf("write server file: %w", err)
	}
	return nil
}

func removeLocalEditRemoteTemp(client *sftp.Client, temp string) {
	if err := client.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("remove remote edit temporary file: %v", err)
	}
}

func verifyLocalEditUpload(client *sftp.Client, target string, local LocalEditVersion, hash [sha256.Size]byte) error {
	info, err := client.Stat(target)
	if err != nil {
		return fmt.Errorf("verify uploaded file: %w", err)
	}
	mismatch := errors.New(L("verifikasi upload gagal: isi file server berbeda", "upload verification failed: server file contents differ"))
	if !info.Mode().IsRegular() || info.Size() != local.Size {
		return mismatch
	}
	if local.Size <= localEditVerifyLimit {
		actual, size, err := hashLocalEditRemote(client, target, local.Size)
		if err != nil {
			return err
		}
		if actual != hash || size != local.Size {
			return mismatch
		}
	}
	return nil
}
