package rdesk

import (
	"math"
	"testing"
	"time"
	"unsafe"
)

// Puts the mouse where it already is and taps Shift, which disturbs nothing.
// Skipped unless RDESK_INPUT_TEST is set.
func TestWindowsInput(t *testing.T) {
	if !inputTestAllowed() {
		t.Skip("RDESK_INPUT_TEST not set")
	}
	if unsafe.Sizeof(mouseInput{}) != 40 || unsafe.Sizeof(keyInput{}) != 40 {
		t.Fatalf("INPUT is %d/%d bytes", unsafe.Sizeof(mouseInput{}), unsafe.Sizeof(keyInput{}))
	}
	p := NewPlatform()
	defer p.Attach()()
	ds, err := p.Displays()
	if err != nil {
		t.Skip(err)
	}
	pos := func() (pt struct{ x, y int32 }) {
		user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
		return
	}
	d, was := ds[0], pos()
	p.Move(d, (float64(was.x)-float64(d.X))/float64(d.W-1), (float64(was.y)-float64(d.Y))/float64(d.H-1))
	time.Sleep(50 * time.Millisecond)
	if now := pos(); math.Abs(float64(now.x-was.x)) > 1 || math.Abs(float64(now.y-was.y)) > 1 {
		t.Errorf("mouse went from %v to %v", was, now)
	}
	shift := func() bool {
		time.Sleep(50 * time.Millisecond)
		v, _, _ := user32.NewProc("GetAsyncKeyState").Call(0x10)
		return v&0x8000 != 0
	}
	p.Key("ShiftLeft", true)
	down := shift()
	p.Key("ShiftLeft", false)
	if !down || shift() {
		t.Errorf("shift down=%v", down)
	}
}
