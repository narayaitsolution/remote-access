package rdesk

import "testing"

func TestParseXrandr(t *testing.T) {
	const s = `Screen 0: minimum 320 x 200, current 3286 x 1080, maximum 16384 x 16384
HDMI-1 connected primary 1920x1080+0+0 (normal left inverted right x axis y axis) 527mm x 296mm
   1920x1080     60.00*+  50.00    59.94
   1366x768      59.79
   1280x720      60.00    50.00
DP-1 disconnected (normal left inverted right x axis y axis)
eDP-1 connected 1366x768+1920+0 (normal left inverted right x axis y axis) 309mm x 173mm
   1366x768      60.06*+
   1280x720      59.86
`
	for _, c := range []struct {
		d    Display
		w, h int
		want [4]string
	}{
		{Display{0, 0, 1920, 1080}, 1366, 768, [4]string{"HDMI-1", "1366x768", "1920x1080", "60.00"}},
		{Display{0, 0, 1920, 1080}, 1365, 768, [4]string{"HDMI-1", "1366x768", "1920x1080", "60.00"}},
		{Display{0, 0, 1920, 1080}, 2560, 1440, [4]string{"HDMI-1", "", "1920x1080", "60.00"}},
		{Display{1920, 0, 1366, 768}, 1280, 720, [4]string{"eDP-1", "1280x720", "1366x768", "60.06"}},
		{Display{1920, 0, 1366, 768}, 1920, 1080, [4]string{"eDP-1", "", "1366x768", "60.06"}},
	} {
		var got [4]string
		got[0], got[1], got[2], got[3] = parseXrandr(s, c.d, c.w, c.h)
		if got != c.want {
			t.Errorf("%v %dx%d: %q", c.d, c.w, c.h, got)
		}
	}
}

// Changes the resolution for real, so only on a virtual screen.
func TestLinuxResize(t *testing.T) {
	if !inputTestAllowed() {
		t.Skip("RDESK_INPUT_TEST not set")
	}
	x := NewPlatform().(*x11)
	ds, err := x.Displays()
	if err != nil {
		t.Skip(err)
	}
	s, err := xrandr("--query")
	if err != nil {
		t.Skip("xrandr: ", err)
	}
	out, _, now, _ := parseXrandr(s, ds[0], 0, 0)
	if out == "" || now == "" {
		t.Fatalf("output not recognized:\n%s", s)
	}
	xrandr("--newmode", "1280x720", "74.50", "1280", "1344", "1472", "1664", "720", "723", "728", "748")
	xrandr("--addmode", out, "1280x720")
	restore, err := x.Resize(ds[0], 1280, 720)
	if err != nil {
		s, _ = xrandr("--query")
		t.Skipf("this X server has no second mode: %v\n%s", err, s)
	}
	if d, _ := x.Displays(); d[0].W != 1280 || d[0].H != 720 {
		t.Errorf("now %v", d)
	}
	restore()
	if d, _ := x.Displays(); d[0] != ds[0] {
		t.Errorf("restored to %v, was %v", d, ds[0])
	}
}
