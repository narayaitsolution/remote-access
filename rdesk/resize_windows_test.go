package rdesk

import (
	"testing"
	"unsafe"
)

// Only looks up and validates modes; the screen of this computer is not changed.
func TestFindMode(t *testing.T) {
	if n := unsafe.Sizeof(devMode{}); n != 220 {
		t.Fatalf("DEVMODEW is %d bytes", n)
	}
	if n := unsafe.Sizeof(displayDevice{}); n != 840 {
		t.Fatalf("DISPLAY_DEVICEW is %d bytes", n)
	}
	ds, err := NewPlatform().Displays()
	if err != nil {
		t.Skip("no screen")
	}
	for _, d := range ds {
		dev, m, err := findMode(d, d.W, d.H)
		if err != nil {
			t.Errorf("%v: present mode not found", d)
			continue
		}
		if err := changeMode(&dev[0], &m, true); err != nil {
			t.Errorf("%v: present mode refused", d)
		}
		if _, _, err := findMode(d, 1234, 567); err == nil {
			t.Error("impossible size accepted")
		}
		for _, s := range [][2]int{{1920, 1080}, {1366, 768}, {1280, 720}, {2560, 1440}} {
			_, m, err := findMode(d, s[0], s[1])
			t.Logf("%v to %v: %dx%d %d Hz, %v", d, s, m.w, m.h, m.hz, err)
		}
	}
}
