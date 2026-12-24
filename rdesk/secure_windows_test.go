package rdesk

import (
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// The clipboard belongs to the window station: a new one keeps the test away
// from the clipboard of whoever sits at this computer. It changes the whole
// process, so the original is put back.
func TestNativeClipboard(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	get, set := user32.NewProc("GetProcessWindowStation"), user32.NewProc("SetProcessWindowStation")
	old, _, _ := get.Call()
	ws, _, err := user32.NewProc("CreateWindowStationW").Call(0, 0, 0x37F, 0)
	if ws == 0 {
		t.Skip("no window station: ", err)
	}
	if ok, _, err := set.Call(ws); ok == 0 {
		t.Skip("window station: ", err)
	}
	defer set.Call(old)
	c := NewClipboard()
	for _, s := range []string{"satu\ndua", "é 漢字 😀", "x"} {
		before := c.Seq()
		if err := c.Set(s); err != nil {
			t.Fatal(err)
		}
		if got, err := c.Get(); err != nil || lf(got) != s {
			t.Errorf("%q became %q, %v", s, got, err)
		}
		if c.Seq() == before {
			t.Error("the counter did not change")
		}
	}
}

// follow moves a thread to the desktop in front and Attach's result back.
func TestFollowDesktop(t *testing.T) {
	front := InputDesktop()
	if front == "" {
		t.Skip("no access to the desktop in front")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // not unlocked: the thread ends with this goroutine
		name, _ := windows.UTF16PtrFromString("rdesk-test")
		h, _, err := user32.NewProc("CreateDesktopW").Call(ptr(name), 0, 0, 0, 0x10000000, 0)
		if h == 0 {
			t.Logf("no second desktop: %v", err)
			return
		}
		if err := moveTo(h, true); err != nil {
			t.Error(err)
			return
		}
		before := threadDesktop()
		if desktopName(before) != "rdesk-test" {
			t.Error("not on the second desktop")
		}
		p := servicePlatform{winPlatform{}}
		if ds, err := p.Displays(); err != nil || len(ds) == 0 || desktopName(threadDesktop()) != front {
			t.Errorf("displays %v %v on %s", ds, err, desktopName(threadDesktop()))
		}
		g, err2 := p.Open(0)
		if err2 != nil {
			t.Error(err2)
			return
		}
		if f, err := g.Grab(0); err != nil || f == nil {
			t.Errorf("picture: %v", err)
		}
		g.Close()
		if err := moveTo(before, false); err == nil {
			t.Log("moved back to a closed desktop")
		}
	}()
	<-done
}
