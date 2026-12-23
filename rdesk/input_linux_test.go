package rdesk

import (
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

// Mouse, keys and buttons as the X server sees them. Needs a display that may
// be controlled, such as Xvfb: skipped unless RDESK_INPUT_TEST is set.
func TestLinuxInput(t *testing.T) {
	if !inputTestAllowed() {
		t.Skip("RDESK_INPUT_TEST not set")
	}
	p := NewPlatform().(*x11)
	ds, err := p.Displays()
	if err != nil {
		t.Fatal(err)
	}
	pointer := func() *xproto.QueryPointerReply {
		r, err := xproto.QueryPointer(p.c, p.root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	p.Move(ds[0], 1, 1)
	if r := pointer(); int(r.RootX) != ds[0].W-1 || int(r.RootY) != ds[0].H-1 {
		t.Errorf("pointer at %d,%d", r.RootX, r.RootY)
	}
	p.Move(ds[0], 0.5, 0.25)
	p.Button(0, true)
	p.Key("ShiftLeft", true)
	time.Sleep(50 * time.Millisecond)
	r := pointer()
	if r.Mask&xproto.ButtonMask1 == 0 || r.Mask&xproto.ModMaskShift == 0 {
		t.Errorf("mask %b", r.Mask)
	}
	p.Button(0, false)
	p.Key("ShiftLeft", false)
	p.Wheel(0, -240)
	time.Sleep(50 * time.Millisecond)
	if r := pointer(); r.Mask&(xproto.ButtonMask1|xproto.ModMaskShift) != 0 {
		t.Errorf("still held: %b", r.Mask)
	}
}
