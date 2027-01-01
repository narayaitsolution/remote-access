package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const localFileSampleBytes = 8 << 10

var openLocalFileWithDefault = platformOpenLocalFile

type localOpenFile struct {
	path, extension, targetExtension string
	info                             os.FileInfo
}

func inspectLocalOpenFile(path string) (localOpenFile, error) {
	native := nativePath(path)
	if !filepath.IsAbs(native) || strings.ContainsRune(native, 0) || !validLocalOpenPath(native) {
		return localOpenFile{}, fmt.Errorf(L("path file lokal tidak valid: %q", "invalid local file path: %q"), path)
	}
	target, err := filepath.EvalSymlinks(native)
	if err != nil {
		return localOpenFile{}, err
	}
	if !validLocalOpenPath(target) {
		return localOpenFile{}, fmt.Errorf(L("path file lokal tidak valid: %q", "invalid local file path: %q"), path)
	}
	info, err := os.Stat(target)
	if err != nil {
		return localOpenFile{}, err
	}
	if !info.Mode().IsRegular() {
		return localOpenFile{}, fmt.Errorf(L("bukan file biasa: %q", "not a regular file: %q"), native)
	}
	return localOpenFile{native, localOpenExtension(native), localOpenExtension(target), info}, nil
}

func (a *App) LocalFileKind(path string) (string, error) {
	file, err := inspectLocalOpenFile(path)
	if err != nil {
		return "", err
	}
	if isLocalProgram(file.extension) || isLocalProgram(file.targetExtension) {
		return "program", nil
	}
	if file.isScript() || localOpenExecutableBit(file.info.Mode()) {
		return file.sampleKind("program")
	}
	if isLocalOffice(file.extension) {
		return "office", nil
	}
	if isLocalViewer(filepath.Ext(file.path)) {
		if file.info.Size() <= maxViewBytes {
			return "viewer", nil
		}
		return "app", nil
	}
	if isLocalMedia(file.extension) {
		return "app", nil
	}
	return file.sampleKind("app")
}

func (file localOpenFile) sampleKind(fallback string) (string, error) {
	if file.info.Size() > maxLocalEditBytes {
		return fallback, nil
	}
	reader, err := os.Open(file.path)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	sample, err := io.ReadAll(io.LimitReader(reader, localFileSampleBytes))
	if err != nil {
		return "", err
	}
	if looksBinary(sample) {
		return fallback, nil
	}
	return "text", nil
}

func (file localOpenFile) isScript() bool {
	return isLocalScript(file.extension) || isLocalScript(file.targetExtension)
}

func (file localOpenFile) needsConfirmation() bool {
	return file.isScript() || isLocalProgram(file.extension) || isLocalProgram(file.targetExtension) ||
		localOpenExecutableBit(file.info.Mode())
}

func (a *App) OpenLocalFile(path string, confirmed bool) error {
	file, err := inspectLocalOpenFile(path)
	if err != nil {
		return err
	}
	if !confirmed && file.needsConfirmation() {
		return errors.New("confirm:" + file.path)
	}
	return openLocalFileWithDefault(file.path, isLocalOffice(file.extension))
}

func isLocalProgram(extension string) bool {
	switch extension {
	case ".exe", ".com", ".scr", ".msi", ".msp", ".vbe", ".jse", ".wsh", ".lnk", ".url", ".jar", ".cpl", ".msc",
		".pif", ".appx", ".appxbundle", ".msix", ".msixbundle", ".application", ".gadget", ".inf", ".scf", ".chm",
		".appref-ms", ".website", ".sct", ".shb", ".shs", ".desktop", ".app":
		return true
	}
	return !isLocalScript(extension) && platformLocalProgram(extension)
}

func isLocalScript(extension string) bool {
	switch extension {
	case ".bat", ".cmd", ".ps1", ".psm1", ".psd1", ".vbs", ".js", ".wsf", ".hta", ".reg", ".ahk", ".ahk2", ".au3",
		".sh", ".bash", ".zsh", ".fish", ".ksh", ".csh", ".py", ".pyw", ".pl", ".rb", ".lua", ".command":
		return true
	}
	return false
}

func isLocalViewer(extension string) bool {
	switch strings.ToLower(extension) {
	case ".pdf", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".ico", ".avif":
		return true
	}
	return false
}

func isLocalOffice(extension string) bool {
	switch extension {
	case ".doc", ".docx", ".docm", ".dot", ".dotx", ".dotm", ".rtf", ".odt", ".ott",
		".xls", ".xlsx", ".xlsm", ".xlsb", ".xlt", ".xltx", ".xltm", ".ods", ".ots",
		".ppt", ".pptx", ".pptm", ".pps", ".ppsx", ".ppsm", ".pot", ".potx", ".potm", ".odp", ".otp",
		".accdb", ".mdb", ".vsd", ".vsdx", ".pub", ".one", ".msg":
		return true
	}
	return false
}

func isLocalMedia(extension string) bool {
	switch extension {
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz", ".bz2", ".tbz", ".tbz2", ".xz", ".txz", ".zst", ".tzst",
		".cab", ".iso", ".img", ".dmg", ".lz", ".lzma", ".lzh", ".arj", ".ace", ".cpio", ".rpm", ".deb",
		".mp3", ".wav", ".flac", ".aac", ".m4a", ".ogg", ".oga", ".opus", ".wma", ".aif", ".aiff", ".mid", ".midi",
		".mp4", ".m4v", ".mkv", ".avi", ".mov", ".wmv", ".webm", ".mpg", ".mpeg", ".ogv", ".flv", ".3gp",
		".heic", ".heif", ".tif", ".tiff", ".raw", ".psd":
		return true
	}
	return false
}
