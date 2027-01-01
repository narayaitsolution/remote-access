package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type localEditShellInfo struct {
	size       uint32
	mask       uint32
	window     windows.Handle
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instance   windows.Handle
	idList     uintptr
	class      *uint16
	classKey   windows.Handle
	hotKey     uint32
	icon       windows.Handle
	process    windows.Handle
}

var localEditShellExecute = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

func openLocalEditProgram(file string) (localEditProcess, error) {
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return localEditProcess{}, err
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return localEditProcess{}, err
	}
	const (
		keepProcess   = 0x40
		synchronous   = 0x100
		noErrorDialog = 0x400
	)
	info := localEditShellInfo{mask: keepProcess | synchronous | noErrorDialog, verb: verb, file: name, show: windows.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	result, _, err := localEditShellExecute.Call(uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return localEditProcess{}, err
	}
	handle := info.process
	if handle == 0 {
		return localEditProcess{}, nil
	}
	return watchLocalEditProcess(handle, localEditWindowsIdentity(handle)), nil
}

func localEditWindowsIdentity(handle windows.Handle) localEditProcessIdentity {
	pid, err := windows.GetProcessId(handle)
	if err != nil {
		return localEditProcessIdentity{}
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return localEditProcessIdentity{}
	}
	return localEditProcessIdentity{PID: pid, Started: created.Nanoseconds()}
}

func restoreLocalEditProcess(identity localEditProcessIdentity) localEditProcess {
	if identity.PID == 0 || identity.Started == 0 {
		return localEditProcess{}
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, identity.PID)
	if err != nil {
		return localEditProcess{}
	}
	if localEditWindowsIdentity(handle) != identity {
		windows.CloseHandle(handle)
		return localEditProcess{}
	}
	return watchLocalEditProcess(handle, identity)
}

func watchLocalEditProcess(handle windows.Handle, identity localEditProcessIdentity) localEditProcess {
	return localEditProcess{
		identity: identity,
		running: func() bool {
			result, err := windows.WaitForSingleObject(handle, 0)
			return err != nil || result != windows.WAIT_OBJECT_0
		},
		close: func() { windows.CloseHandle(handle) },
	}
}

func probeLocalEditFile(file string) (bool, error) {
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return false, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("probe local edit file: %w", err)
	}
	return false, windows.CloseHandle(handle)
}
