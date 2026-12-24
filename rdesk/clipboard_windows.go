package rdesk

import (
	"errors"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pOpenClipboard    = user32.NewProc("OpenClipboard")
	pCloseClipboard   = user32.NewProc("CloseClipboard")
	pEmptyClipboard   = user32.NewProc("EmptyClipboard")
	pGetClipboardData = user32.NewProc("GetClipboardData")
	pFormatAvailable  = user32.NewProc("IsClipboardFormatAvailable")
	pClipboardWindow  = user32.NewProc("GetOpenClipboardWindow")
	pWindowProcess    = user32.NewProc("GetWindowThreadProcessId")
	pSetClipboardData = user32.NewProc("SetClipboardData")
	pGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	pGlobalFree       = kernel32.NewProc("GlobalFree")
	pGlobalLock       = kernel32.NewProc("GlobalLock")
	pGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	pGlobalSize       = kernel32.NewProc("GlobalSize")
	pMoveMemory       = kernel32.NewProc("RtlMoveMemory")

	errClipboard = errors.New("clipboard not available")
)

const cfUnicodeText = 13

// winClipboard works without a window, for the service.
type winClipboard struct{}

// NewClipboard is the clipboard of the session this process runs in.
func NewClipboard() Clipboard { return winClipboard{} }

func (winClipboard) Seq() uint32 { return ClipboardSeq() }

func withClipboard(f func() error) error {
	runtime.LockOSThread() // the clipboard belongs to the thread that opened it
	defer runtime.UnlockOSThread()
	for i := 0; ; i++ {
		if ok, _, _ := pOpenClipboard.Call(0); ok != 0 {
			break
		}
		if i == 9 {
			return ErrClipboardBusy
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer pCloseClipboard.Call()
	return f()
}

// ClipboardUser names the program that has the clipboard open, if known.
func ClipboardUser() string {
	w, _, _ := pClipboardWindow.Call()
	if w == 0 {
		return "unknown"
	}
	var pid uint32
	pWindowProcess.Call(w, uintptr(unsafe.Pointer(&pid)))
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "unknown"
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return "unknown"
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}

func (winClipboard) Get() (s string, err error) {
	if ok, _, _ := pFormatAvailable.Call(cfUnicodeText); ok == 0 {
		return "", errClipboard // a picture or files
	}
	err = withClipboard(func() error {
		h, _, _ := pGetClipboardData.Call(cfUnicodeText)
		if h == 0 {
			return ErrClipboardBusy // it is there, but not readable at the moment
		}
		size, _, _ := pGlobalSize.Call(h)
		p, _, _ := pGlobalLock.Call(h)
		if p == 0 || size < 2 || size > 4*MaxClipboard {
			return errClipboard
		}
		defer pGlobalUnlock.Call(h)
		buf := make([]uint16, size/2)
		pMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), p, uintptr(len(buf)*2))
		s = windows.UTF16ToString(buf)
		return nil
	})
	return s, err
}

func (winClipboard) Set(s string) error {
	u, err := windows.UTF16FromString(crlf(s))
	if err != nil {
		return err
	}
	return withClipboard(func() error {
		const moveable = 2
		h, _, _ := pGlobalAlloc.Call(moveable, uintptr(len(u)*2))
		if h == 0 {
			return errClipboard
		}
		p, _, _ := pGlobalLock.Call(h)
		if p == 0 {
			pGlobalFree.Call(h)
			return errClipboard
		}
		pMoveMemory.Call(p, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
		pGlobalUnlock.Call(h)
		pEmptyClipboard.Call()
		if ok, _, _ := pSetClipboardData.Call(cfUnicodeText, h); ok == 0 {
			pGlobalFree.Call(h) // on success the system owns it
			return errClipboard
		}
		return nil
	})
}
