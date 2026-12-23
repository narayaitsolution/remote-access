package rdesk

import (
	"errors"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pEnumDisplayMonitors             = user32.NewProc("EnumDisplayMonitors")
	pGetSystemMetrics                = user32.NewProc("GetSystemMetrics")
	pSendInput                       = user32.NewProc("SendInput")
	pGetCursorInfo                   = user32.NewProc("GetCursorInfo")
	pLoadCursor                      = user32.NewProc("LoadCursorW")
	pGetDC                           = user32.NewProc("GetDC")
	pReleaseDC                       = user32.NewProc("ReleaseDC")
	pSetThreadDpiAware               = user32.NewProc("SetThreadDpiAwarenessContext")
	pGetClipboardSeq                 = user32.NewProc("GetClipboardSequenceNumber")
	pCreateCompatibleDC              = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection                = gdi32.NewProc("CreateDIBSection")
	pSelectObject                    = gdi32.NewProc("SelectObject")
	pDeleteObject                    = gdi32.NewProc("DeleteObject")
	pDeleteDC                        = gdi32.NewProc("DeleteDC")
	pBitBlt                          = gdi32.NewProc("BitBlt")
	pGdiFlush                        = gdi32.NewProc("GdiFlush")
	pSetThreadExecutionState         = kernel32.NewProc("SetThreadExecutionState")
	errScreen                        = errors.New(NoticeBlocked)
	cursorNames                      = map[uintptr]string{}
	perMonitorAwareV2        uintptr = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
)

type rect struct{ L, T, R, B int32 }

type winPlatform struct{}

// NewPlatform returns the screen, mouse and keyboard of this computer.
func NewPlatform() Platform {
	for id, name := range map[uintptr]string{32512: "default", 32513: "text", 32514: "wait", 32515: "crosshair",
		32642: "nwse-resize", 32643: "nesw-resize", 32644: "ew-resize", 32645: "ns-resize", 32646: "move",
		32648: "not-allowed", 32649: "pointer", 32650: "progress", 32651: "help"} {
		if c, _, _ := pLoadCursor.Call(0, id); c != 0 {
			cursorNames[c] = name
		}
	}
	return winPlatform{}
}

// ClipboardSeq is the system's clipboard counter.
func ClipboardSeq() uint32 {
	n, _, _ := pGetClipboardSeq.Call()
	return uint32(n)
}

var enumMonitors = syscall.NewCallback(func(_, _ uintptr, r *rect, out *[]Display) uintptr {
	*out = append(*out, Display{int(r.L), int(r.T), int(r.R - r.L), int(r.B - r.T)})
	return 1
})

func (winPlatform) Displays() ([]Display, error) {
	var ds []Display
	pEnumDisplayMonitors.Call(0, 0, enumMonitors, uintptr(unsafe.Pointer(&ds)))
	if len(ds) == 0 {
		return nil, errScreen
	}
	return ds, nil
}

// Attach keeps the computer awake while someone is watching, and works in real
// pixels even when the process is not DPI aware.
func (winPlatform) Attach() func() {
	const continuous, system, display = 0x80000000, 1, 2
	if pSetThreadDpiAware.Find() == nil {
		pSetThreadDpiAware.Call(perMonitorAwareV2)
	}
	pSetThreadExecutionState.Call(continuous | system | display)
	return func() { pSetThreadExecutionState.Call(continuous) }
}

func (p winPlatform) Open(i int) (Capturer, error) {
	ds, err := p.Displays()
	if err != nil {
		return nil, err
	}
	if i < 0 || i >= len(ds) {
		i = 0
	}
	g, err := newGDI(ds[i])
	if err != nil {
		return nil, err
	}
	if d, err := newDXGI(ds[i]); err == nil {
		d.first = g // desktop duplication reports changes only; start with a snapshot
		return d, nil
	}
	return g, nil
}

// ---------- GDI: works everywhere, but has to copy the screen every time ----------

type gdiGrab struct {
	d            Display
	dc, bmp, old uintptr
	frame        Frame
}

type bitmapInfo struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Compression   uint32
	rest          [6]uint32
}

func newGDI(d Display) (*gdiGrab, error) {
	dc, _, _ := pCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil, errScreen
	}
	bi := bitmapInfo{Width: int32(d.W), Height: -int32(d.H), Planes: 1, Bits: 32}
	bi.Size = 40
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		pDeleteDC.Call(dc)
		return nil, errScreen
	}
	old, _, _ := pSelectObject.Call(dc, bmp)
	return &gdiGrab{d: d, dc: dc, bmp: bmp, old: old,
		frame: Frame{W: d.W, H: d.H, Stride: d.W * 4, Pix: unsafe.Slice((*byte)(bits), d.W*d.H*4)}}, nil
}

func (g *gdiGrab) Waits() bool { return false }

func (g *gdiGrab) Grab(time.Duration) (*Frame, error) {
	// The monitor may have moved or changed its resolution.
	ds, err := winPlatform{}.Displays()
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
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return nil, errScreen
	}
	defer pReleaseDC.Call(0, screen)
	const srcCopy = 0x00CC0020
	if ok, _, _ := pBitBlt.Call(g.dc, 0, 0, uintptr(g.d.W), uintptr(g.d.H), screen, uintptr(g.d.X), uintptr(g.d.Y), srcCopy); ok == 0 {
		return nil, errScreen
	}
	pGdiFlush.Call()
	return &g.frame, nil
}

func (g *gdiGrab) Close() {
	pSelectObject.Call(g.dc, g.old)
	pDeleteObject.Call(g.bmp)
	pDeleteDC.Call(g.dc)
}

// ---------- mouse and keyboard ----------

type mouseInput struct {
	typ         uint32
	_           uint32
	dx, dy      int32
	data        int32
	flags, time uint32
	extra       uintptr
}

type keyInput struct {
	typ         uint32
	_           uint32
	vk, scan    uint16
	flags, time uint32
	extra       uintptr
	_           [8]byte
}

func sendMouse(in mouseInput) {
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (winPlatform) Move(d Display, x, y float64) {
	metric := func(i uintptr) float64 { v, _, _ := pGetSystemMetrics.Call(i); return float64(int32(v)) }
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79) // virtual screen
	if vw < 2 || vh < 2 {
		return
	}
	px, py := float64(d.X)+x*float64(d.W-1), float64(d.Y)+y*float64(d.H-1)
	const move, virtual, absolute = 0x1, 0x4000, 0x8000
	sendMouse(mouseInput{dx: int32((px-vx)*65535/(vw-1) + 0.5), dy: int32((py-vy)*65535/(vh-1) + 0.5), flags: move | virtual | absolute})
}

func (winPlatform) Button(b int, down bool) {
	in := mouseInput{flags: []uint32{0x2, 0x20, 0x8, 0x80, 0x80}[b]}
	if b >= 3 {
		in.data = int32(b - 2)
	}
	if !down {
		in.flags <<= 1
	}
	sendMouse(in)
}

func (winPlatform) Wheel(dx, dy float64) {
	if dy != 0 {
		sendMouse(mouseInput{data: int32(-dy), flags: 0x800})
	}
	if dx != 0 {
		sendMouse(mouseInput{data: int32(dx), flags: 0x1000})
	}
}

func (winPlatform) Key(code string, down bool) {
	sc := keyTable[code].win
	in := keyInput{typ: 1, scan: sc & 0xff, flags: 0x8} // KEYEVENTF_SCANCODE
	if sc&0xff00 == 0xe000 {
		in.flags |= 0x1
	}
	if !down {
		in.flags |= 0x2
	}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (winPlatform) Cursor() string {
	ci := struct {
		size, flags uint32
		cursor      uintptr
		x, y        int32
	}{}
	ci.size = uint32(unsafe.Sizeof(ci))
	pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci)))
	if n, ok := cursorNames[ci.cursor]; ok {
		return n
	}
	return "default"
}
