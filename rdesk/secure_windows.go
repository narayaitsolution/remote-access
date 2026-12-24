package rdesk

import (
	"errors"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows shows the sign-in screen, the lock screen and administrator prompts
// on a separate desktop, which only a process running as SYSTEM can open. The
// service platform moves its threads to whichever desktop gets the input.

var (
	pOpenInputDesktop    = user32.NewProc("OpenInputDesktop")
	pSetThreadDesktop    = user32.NewProc("SetThreadDesktop")
	pGetThreadDesktop    = user32.NewProc("GetThreadDesktop")
	pCloseDesktop        = user32.NewProc("CloseDesktop")
	pGetUserObjectInfo   = user32.NewProc("GetUserObjectInformationW")
	errSwitching         = errors.New("") // passes by itself; nothing to tell the viewer
	servicePlatformInput chan func()
	servicePlatformOnce  sync.Once
)

func desktopName(h uintptr) string {
	var buf [128]uint16
	var n uint32
	const uoiName = 2
	if ok, _, _ := pGetUserObjectInfo.Call(h, uoiName, uintptr(unsafe.Pointer(&buf[0])), unsafe.Sizeof(buf), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

func openInput() uintptr {
	const maximumAllowed = 0x02000000
	h, _, _ := pOpenInputDesktop.Call(0, 0, maximumAllowed)
	return h
}

// InputDesktop names the desktop in front: "Default", or "Winlogon" for the
// sign-in screen, lock screen and administrator prompts. Empty = no access.
func InputDesktop() string {
	h := openInput()
	if h == 0 {
		return ""
	}
	defer pCloseDesktop.Call(h)
	return desktopName(h)
}

func threadDesktop() uintptr {
	h, _, _ := pGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	return h
}

// ownDesktops holds the handles opened by follow, by thread, to close them.
var ownDesktops sync.Map

// follow puts the calling thread on the input desktop. The caller must have
// locked its goroutine to the thread.
func follow() error {
	h := openInput()
	if h == 0 {
		return errScreen
	}
	name := desktopName(h)
	if name != "" && name == desktopName(threadDesktop()) {
		pCloseDesktop.Call(h)
		return nil
	}
	return moveTo(h, true)
}

func moveTo(h uintptr, own bool) error {
	if ok, _, _ := pSetThreadDesktop.Call(h); ok == 0 {
		if own {
			pCloseDesktop.Call(h)
		}
		return errScreen
	}
	id := windows.GetCurrentThreadId()
	if old, ok := ownDesktops.LoadAndDelete(id); ok {
		pCloseDesktop.Call(old.(uintptr))
	}
	if own {
		ownDesktops.Store(id, h)
	}
	return nil
}

type servicePlatform struct{ winPlatform }

// NewServicePlatform is NewPlatform for a process running as SYSTEM in the
// session on the screen.
func NewServicePlatform() Platform {
	servicePlatformOnce.Do(func() {
		servicePlatformInput = make(chan func(), 256)
		go func() {
			runtime.LockOSThread() // for good: this thread changes desktops
			for f := range servicePlatformInput {
				if follow() == nil {
					f()
				}
			}
		}()
	})
	return servicePlatform{NewPlatform().(winPlatform)}
}

func (p servicePlatform) Displays() ([]Display, error) {
	if err := follow(); err != nil {
		return nil, err
	}
	return p.winPlatform.Displays()
}

func (p servicePlatform) Open(i int) (Capturer, error) {
	if err := follow(); err != nil {
		return nil, err
	}
	g, err := p.winPlatform.Open(i)
	if err != nil {
		return nil, err
	}
	return followGrab{g}, nil
}

// Attach also remembers the thread's desktop: the thread is reused afterwards.
func (p servicePlatform) Attach() func() {
	before := threadDesktop()
	undo := p.winPlatform.Attach()
	// Someone came to watch: light up a screen that was switched off.
	servicePlatformInput <- func() {
		sendMouse(mouseInput{dx: 1, flags: 1})
		sendMouse(mouseInput{dx: -1, flags: 1})
	}
	return func() {
		undo()
		moveTo(before, false)
	}
}

func (p servicePlatform) Move(d Display, x, y float64) {
	servicePlatformInput <- func() { p.winPlatform.Move(d, x, y) }
}
func (p servicePlatform) Button(b int, down bool) {
	servicePlatformInput <- func() { p.winPlatform.Button(b, down) }
}
func (p servicePlatform) Wheel(dx, dy float64) {
	servicePlatformInput <- func() { p.winPlatform.Wheel(dx, dy) }
}
func (p servicePlatform) Key(code string, down bool) {
	servicePlatformInput <- func() { p.winPlatform.Key(code, down) }
}

// followGrab starts over when another desktop comes to the front.
type followGrab struct{ Capturer }

func (g followGrab) Grab(wait time.Duration) (*Frame, error) {
	if n := InputDesktop(); n == "" || n != desktopName(threadDesktop()) {
		return nil, errSwitching
	}
	return g.Capturer.Grab(wait)
}
