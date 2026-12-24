package rdesk

import (
	"errors"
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
			return errClipboard
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer pCloseClipboard.Call()
	return f()
}

func (winClipboard) Get() (s string, err error) {
	err = withClipboard(func() error {
		h, _, _ := pGetClipboardData.Call(cfUnicodeText)
		if h == 0 {
			return errClipboard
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
