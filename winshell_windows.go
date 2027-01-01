//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	shlwapi             = syscall.NewLazyDLL("shlwapi.dll")
	procAssocQueryStr   = shlwapi.NewProc("AssocQueryStringW")
	assocStrFriendlyApp = uintptr(4)
	assocStrExecutable  = uintptr(2)
)

func assocQuery(ext string, what uintptr) string {
	if ext == "" {
		return ""
	}
	pExt, _ := syscall.UTF16PtrFromString(ext)
	pVerb, _ := syscall.UTF16PtrFromString("open")
	var n uint32 = 1024
	buf := make([]uint16, n)
	r, _, _ := procAssocQueryStr.Call(0, what, uintptr(unsafe.Pointer(pExt)), uintptr(unsafe.Pointer(pVerb)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// associatedApp returns the friendly name of the program that opens ext, or "".
func associatedApp(ext string) string {
	exe := assocQuery(ext, assocStrExecutable)
	if exe == "" || strings.Contains(strings.ToLower(exe), "openwith.exe") {
		return ""
	}
	if _, err := os.Stat(exe); err != nil && filepath.IsAbs(exe) {
		return ""
	}
	if name := assocQuery(ext, assocStrFriendlyApp); name != "" {
		return name
	}
	return filepath.Base(exe)
}

// shellOpen opens a file with its associated program, like double-clicking it.
func shellOpen(file string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	f, _ := syscall.UTF16PtrFromString(file)
	return windows.ShellExecute(0, verb, f, nil, nil, windows.SW_SHOWNORMAL)
}

func validLocalOpenPath(file string) bool {
	if strings.HasPrefix(file, `\\?\`) || strings.HasPrefix(file, `\\.\`) {
		return false
	}
	if len(file) >= 2 && file[1] == ':' {
		file = file[2:]
	}
	return !strings.ContainsAny(file, `:*?"<>|`)
}

func localOpenExtension(file string) string {
	name := strings.TrimRight(filepath.Base(file), " .")
	return strings.ToLower(filepath.Ext(name))
}

func platformLocalProgram(extension string) bool {
	if extension == "" {
		return false
	}
	for candidate := range strings.SplitSeq(os.Getenv("PATHEXT"), ";") {
		if strings.EqualFold(strings.TrimSpace(candidate), extension) {
			return true
		}
	}
	return false
}

func localOpenExecutableBit(os.FileMode) bool { return false }

func platformOpenLocalFile(file string, office bool) error {
	filename, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err == nil {
		defer ole.CoUninitialize()
	}
	const noUI, noAsync = 0x400, 0x100
	info := shellExecuteInfo{mask: noUI | noAsync, file: filename, show: windows.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	proc := shell32.NewProc("ShellExecuteExW")
	if ok, _, callErr := proc.Call(uintptr(unsafe.Pointer(&info))); ok != 0 {
		return nil
	} else if !errors.Is(callErr, windows.ERROR_NO_ASSOCIATION) {
		return callErr
	}
	if office {
		return fmt.Errorf(L("noapp:Tidak ada aplikasi di Windows untuk membuka file %s", "noapp:No Windows application can open %s files"), localOpenExtension(file))
	}
	verb, err := windows.UTF16PtrFromString("openas")
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, filename, nil, nil, windows.SW_SHOWNORMAL)
}

// refreshPath reloads PATH from the registry so programs installed while the
// app runs (winget, npm) are found without restarting it.
func refreshPath() {
	read := func(root registry.Key, key string) string {
		k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
		if err != nil {
			return ""
		}
		defer k.Close()
		v, _, err := k.GetStringValue("Path")
		if err != nil {
			return ""
		}
		if exp, err := registry.ExpandString(v); err == nil {
			return exp
		}
		return v
	}
	parts := []string{
		read(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`),
		read(registry.CURRENT_USER, `Environment`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links"),
		os.Getenv("PATH"),
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		for _, d := range strings.Split(p, ";") {
			key := strings.ToLower(strings.TrimRight(d, `\`))
			if d != "" && !seen[key] {
				seen[key] = true
				out = append(out, d)
			}
		}
	}
	os.Setenv("PATH", strings.Join(out, ";"))
}
