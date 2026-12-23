package rdesk

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shm"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xinerama"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
	"golang.org/x/sys/unix"
)

// x11 talks to the X server directly (no cgo). Under Wayland only X programs
// would be visible, so that is reported instead of showing a black screen.
type x11 struct {
	mu     sync.Mutex
	c      *xgb.Conn
	root   xproto.Window
	w, h   int
	depth  byte
	xinera bool
	fixes  bool
	dead   bool
	wx, wy float64 // wheel movement not yet sent as a notch
}

func NewPlatform() Platform { return &x11{} }

// conn connects on first use, and again after the X server went away.
func (x *x11) conn() (*xgb.Conn, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.c != nil && !x.dead {
		return x.c, nil
	}
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" || (os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("XDG_SESSION_TYPE") != "x11") {
		return nil, errors.New(NoticeWayland)
	}
	c, err := xgb.NewConn()
	if err != nil {
		return nil, errors.New(NoticeNoDisplay)
	}
	if xtest.Init(c) != nil {
		c.Close()
		return nil, errors.New(NoticeNoDisplay)
	}
	x.c, x.dead = c, false
	s := xproto.Setup(c).DefaultScreen(c)
	x.root, x.depth, x.w, x.h = s.Root, s.RootDepth, int(s.WidthInPixels), int(s.HeightInPixels)
	x.xinera = xinerama.Init(c) == nil
	if x.fixes = xfixes.Init(c) == nil; x.fixes {
		_, err := xfixes.QueryVersion(c, 5, 0).Reply()
		x.fixes = err == nil
	}
	return c, nil
}

func (x *x11) lost() {
	x.mu.Lock()
	if x.c != nil && !x.dead {
		x.dead = true
		x.c.Close()
	}
	x.mu.Unlock()
}

func (x *x11) Displays() ([]Display, error) {
	c, err := x.conn()
	if err != nil {
		return nil, err
	}
	if x.xinera {
		if r, err := xinerama.QueryScreens(c).Reply(); err == nil && len(r.ScreenInfo) > 0 {
			var ds []Display
			for _, s := range r.ScreenInfo {
				ds = append(ds, Display{int(s.XOrg), int(s.YOrg), int(s.Width), int(s.Height)})
			}
			return ds, nil
		}
	}
	g, err := xproto.GetGeometry(c, xproto.Drawable(x.root)).Reply()
	if err != nil {
		x.lost()
		return nil, errors.New(NoticeNoDisplay)
	}
	return []Display{{0, 0, int(g.Width), int(g.Height)}}, nil
}

func (x *x11) Attach() func() { return func() {} }

func (x *x11) Open(i int) (Capturer, error) {
	ds, err := x.Displays()
	if err != nil {
		return nil, err
	}
	if x.depth != 24 && x.depth != 32 {
		return nil, errors.New(NoticeNoDisplay)
	}
	if i < 0 || i >= len(ds) {
		i = 0
	}
	g := &xGrab{x: x, c: x.c, d: ds[i], checked: time.Now()}
	g.openShm()
	return g, nil
}

type xGrab struct {
	x       *x11
	c       *xgb.Conn
	d       Display
	mem     []byte
	seg     shm.Seg
	checked time.Time
}

// openShm shares memory with the X server; without it images go over the socket.
func (g *xGrab) openShm() {
	if shm.Init(g.c) != nil {
		return
	}
	id, err := unix.SysvShmGet(unix.IPC_PRIVATE, g.d.W*g.d.H*4, unix.IPC_CREAT|0o600)
	if err != nil {
		return
	}
	defer unix.SysvShmCtl(id, unix.IPC_RMID, nil) // freed when both sides detach
	mem, err := unix.SysvShmAttach(id, 0, 0)
	if err != nil {
		return
	}
	seg, err := shm.NewSegId(g.c)
	if err == nil {
		err = shm.AttachChecked(g.c, seg, uint32(id), false).Check()
	}
	if err != nil {
		unix.SysvShmDetach(mem)
		return
	}
	g.mem, g.seg = mem, seg
}

func (g *xGrab) Waits() bool { return false }

func (g *xGrab) Grab(time.Duration) (*Frame, error) {
	if time.Since(g.checked) > time.Second { // monitor moved or resized?
		g.checked = time.Now()
		ds, err := g.x.Displays()
		if err != nil {
			return nil, err
		}
		found := false
		for _, d := range ds {
			found = found || d == g.d
		}
		if !found {
			return nil, errors.New("")
		}
	}
	f := &Frame{W: g.d.W, H: g.d.H, Stride: g.d.W * 4}
	const zPixmap, all = xproto.ImageFormatZPixmap, 0xffffffff
	x, y, w, h := int16(g.d.X), int16(g.d.Y), uint16(g.d.W), uint16(g.d.H)
	if g.mem != nil {
		if _, err := shm.GetImage(g.c, xproto.Drawable(g.x.root), x, y, w, h, all, zPixmap, g.seg, 0).Reply(); err != nil {
			return nil, g.fail(err)
		}
		f.Pix = g.mem[:f.Stride*f.H]
		return f, nil
	}
	r, err := xproto.GetImage(g.c, zPixmap, xproto.Drawable(g.x.root), x, y, w, h, all).Reply()
	if err != nil {
		return nil, g.fail(err)
	}
	if len(r.Data) < f.Stride*f.H {
		return nil, errors.New(NoticeNoDisplay)
	}
	f.Pix = r.Data
	return f, nil
}

func (g *xGrab) fail(err error) error {
	if _, ok := err.(xgb.Error); ok {
		return errors.New("") // e.g. the screen just got smaller
	}
	g.x.lost()
	return errors.New(NoticeNoDisplay)
}

func (g *xGrab) Close() {
	if g.mem != nil {
		shm.Detach(g.c, g.seg)
		unix.SysvShmDetach(g.mem)
		g.mem = nil
	}
}

// ---------- input (XTEST) ----------

func (x *x11) fake(typ, detail byte, px, py int) {
	if c, err := x.conn(); err == nil {
		xtest.FakeInput(c, typ, detail, 0, x.root, int16(px), int16(py), 0)
	}
}

func (x *x11) Move(d Display, fx, fy float64) {
	x.fake(xproto.MotionNotify, 0, d.X+int(fx*float64(d.W-1)+0.5), d.Y+int(fy*float64(d.H-1)+0.5))
}

func (x *x11) press(b byte, down bool) {
	if down {
		x.fake(xproto.ButtonPress, b, 0, 0)
	} else {
		x.fake(xproto.ButtonRelease, b, 0, 0)
	}
}

func (x *x11) Button(b int, down bool) { x.press([]byte{1, 2, 3, 8, 9}[b], down) }

// Wheel: X has only whole notches, as buttons 4 (up), 5, 6 (left) and 7.
func (x *x11) Wheel(dx, dy float64) {
	notch := func(acc *float64, d float64, neg, pos byte) {
		for *acc += d; *acc >= 120; *acc -= 120 {
			x.press(pos, true)
			x.press(pos, false)
		}
		for ; *acc <= -120; *acc += 120 {
			x.press(neg, true)
			x.press(neg, false)
		}
	}
	notch(&x.wy, dy, 4, 5)
	notch(&x.wx, dx, 6, 7)
}

func (x *x11) Key(code string, down bool) {
	typ := byte(xproto.KeyRelease)
	if down {
		typ = xproto.KeyPress
	}
	x.fake(typ, byte(keyTable[code].linux+8), 0, 0)
}

func (x *x11) Cursor() string {
	c, err := x.conn()
	if err != nil || !x.fixes {
		return "default"
	}
	r, err := xfixes.GetCursorImageAndName(c).Reply()
	if err != nil {
		return "default"
	}
	return cursorFromName(r.Name)
}

// cursorFromName maps X cursor names (old and CSS style) to CSS.
func cursorFromName(n string) string {
	switch n {
	case "text", "pointer", "wait", "progress", "crosshair", "move", "help", "not-allowed", "grab", "grabbing",
		"col-resize", "row-resize", "ew-resize", "ns-resize", "nwse-resize", "nesw-resize",
		"n-resize", "s-resize", "e-resize", "w-resize", "ne-resize", "nw-resize", "se-resize", "sw-resize":
		return n
	case "xterm", "ibeam":
		return "text"
	case "hand", "hand1", "hand2", "pointing_hand":
		return "pointer"
	case "watch":
		return "wait"
	case "left_ptr_watch":
		return "progress"
	case "fleur":
		return "move"
	case "sb_h_double_arrow", "left_side", "right_side":
		return "ew-resize"
	case "sb_v_double_arrow", "top_side", "bottom_side":
		return "ns-resize"
	}
	switch {
	case strings.HasSuffix(n, "top_left_corner"), strings.HasSuffix(n, "bottom_right_corner"):
		return "nwse-resize"
	case strings.HasSuffix(n, "top_right_corner"), strings.HasSuffix(n, "bottom_left_corner"):
		return "nesw-resize"
	}
	return "default"
}
