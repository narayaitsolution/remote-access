package rdesk

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// CoreGraphics through purego, so this compiles on any system without cgo.
// macOS asks for two permissions: Screen Recording (to capture) and
// Accessibility (to send mouse and keyboard).

type cgPoint struct{ X, Y float64 }
type cgRect struct{ X, Y, W, H float64 }

var (
	cgActiveDisplays   func(max uint32, ids *uint32, n *uint32) int32
	cgDisplayBounds    func(id uint32) cgRect
	cgDisplayImage     func(id uint32) uintptr
	cgImageWidth       func(img uintptr) uintptr
	cgImageHeight      func(img uintptr) uintptr
	cgImageRow         func(img uintptr) uintptr
	cgImageBits        func(img uintptr) uintptr
	cgImageProvider    func(img uintptr) uintptr
	cgProviderCopy     func(p uintptr) uintptr
	cgMouseEvent       func(src uintptr, typ uint32, p cgPoint, button uint32) uintptr
	cgKeyEvent         func(src uintptr, key uint16, down bool) uintptr
	cgWheelEvent       func(src uintptr, units, wheels uint32, dy, dx, dz int32) uintptr
	cgSetField         func(ev uintptr, field uint32, v int64)
	cgGetFlags         func(ev uintptr) uint64
	cgSetFlags         func(ev uintptr, flags uint64)
	cgPost             func(tap uint32, ev uintptr)
	cgEventSource      func(state int32) uintptr
	cgCanCapture       func() bool
	cgAskCapture       func() bool
	cgCanPost          func() bool
	cgAskPost          func() bool
	cfDataPtr          func(d uintptr) unsafe.Pointer
	cfDataLen          func(d uintptr) int
	cfRelease          func(o uintptr)
	darwinErr          error
	loadDarwin, askMac sync.Once
)

func loadCG() error {
	loadDarwin.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinErr = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinErr = err
			return
		}
		reg := func(lib uintptr, f any, name string) {
			if darwinErr != nil {
				return
			}
			if _, err := purego.Dlsym(lib, name); err != nil {
				darwinErr = err
				return
			}
			purego.RegisterLibFunc(f, lib, name)
		}
		reg(cg, &cgActiveDisplays, "CGGetActiveDisplayList")
		reg(cg, &cgDisplayBounds, "CGDisplayBounds")
		reg(cg, &cgDisplayImage, "CGDisplayCreateImage")
		reg(cg, &cgImageWidth, "CGImageGetWidth")
		reg(cg, &cgImageHeight, "CGImageGetHeight")
		reg(cg, &cgImageRow, "CGImageGetBytesPerRow")
		reg(cg, &cgImageBits, "CGImageGetBitsPerPixel")
		reg(cg, &cgImageProvider, "CGImageGetDataProvider")
		reg(cg, &cgProviderCopy, "CGDataProviderCopyData")
		reg(cg, &cgMouseEvent, "CGEventCreateMouseEvent")
		reg(cg, &cgKeyEvent, "CGEventCreateKeyboardEvent")
		reg(cg, &cgWheelEvent, "CGEventCreateScrollWheelEvent2")
		reg(cg, &cgSetField, "CGEventSetIntegerValueField")
		reg(cg, &cgGetFlags, "CGEventGetFlags")
		reg(cg, &cgSetFlags, "CGEventSetFlags")
		reg(cg, &cgPost, "CGEventPost")
		reg(cg, &cgEventSource, "CGEventSourceCreate")
		reg(cg, &cgCanCapture, "CGPreflightScreenCaptureAccess")
		reg(cg, &cgAskCapture, "CGRequestScreenCaptureAccess")
		reg(cg, &cgCanPost, "CGPreflightPostEventAccess")
		reg(cg, &cgAskPost, "CGRequestPostEventAccess")
		reg(cf, &cfDataPtr, "CFDataGetBytePtr")
		reg(cf, &cfDataLen, "CFDataGetLength")
		reg(cf, &cfRelease, "CFRelease")
	})
	return darwinErr
}

type macPlatform struct {
	mu        sync.Mutex
	src       uintptr
	pos       cgPoint
	held      map[int]bool
	mods      uint64
	lastDown  time.Time
	lastBtn   int
	lastPos   cgPoint
	clicks    int64
	wx, wy    float64
	available bool
}

// NewPlatform also makes macOS ask for the permissions the first time.
func NewPlatform() Platform {
	p := &macPlatform{held: map[int]bool{}}
	if loadCG() == nil {
		p.available = true
		p.src = cgEventSource(1) // HID system state
		askMac.Do(func() {
			if !cgCanCapture() {
				cgAskCapture()
			}
			if !cgCanPost() {
				cgAskPost()
			}
		})
	}
	return p
}

func (p *macPlatform) Displays() ([]Display, error) {
	if !p.available {
		return nil, darwinErr
	}
	ids := macDisplays()
	if len(ids) == 0 {
		return nil, errors.New(NoticeBlocked)
	}
	var ds []Display
	for _, id := range ids {
		b := cgDisplayBounds(id)
		ds = append(ds, Display{int(b.X), int(b.Y), int(b.W), int(b.H)})
	}
	return ds, nil
}

func macDisplays() []uint32 {
	var ids [16]uint32
	var n uint32
	if cgActiveDisplays(16, &ids[0], &n) != 0 {
		return nil
	}
	return ids[:min(n, 16)]
}

func (p *macPlatform) Attach() func() { return func() {} }

func (p *macPlatform) Open(i int) (Capturer, error) {
	if !p.available {
		return nil, darwinErr
	}
	if !cgCanCapture() {
		return nil, errors.New(NoticePermission)
	}
	ids := macDisplays()
	if len(ids) == 0 {
		return nil, errors.New(NoticeBlocked)
	}
	if i < 0 || i >= len(ids) {
		i = 0
	}
	return &macGrab{id: ids[i]}, nil
}

type macGrab struct {
	id   uint32
	data uintptr // CFData behind the last frame
}

func (g *macGrab) Waits() bool { return false }

func (g *macGrab) free() {
	if g.data != 0 {
		cfRelease(g.data)
		g.data = 0
	}
}

// Grab returns the image in pixels (twice the display size on Retina).
func (g *macGrab) Grab(time.Duration) (*Frame, error) {
	g.free()
	img := cgDisplayImage(g.id)
	if img == 0 {
		return nil, errors.New(NoticeBlocked)
	}
	defer cfRelease(img)
	f := &Frame{W: int(cgImageWidth(img)), H: int(cgImageHeight(img)), Stride: int(cgImageRow(img))}
	if cgImageBits(img) != 32 || f.W == 0 || f.H == 0 {
		return nil, errors.New(NoticeBlocked)
	}
	g.data = cgProviderCopy(cgImageProvider(img))
	if g.data == 0 {
		return nil, errors.New(NoticeBlocked)
	}
	n := cfDataLen(g.data)
	if n < f.Stride*(f.H-1)+f.W*4 {
		return nil, errors.New(NoticeBlocked)
	}
	f.Pix = unsafe.Slice((*byte)(cfDataPtr(g.data)), n)
	return f, nil
}

func (g *macGrab) Close() { g.free() }

// ---------- input ----------

func (p *macPlatform) post(ev uintptr) {
	if ev != 0 {
		cgPost(0, ev) // kCGHIDEventTap
		cfRelease(ev)
	}
}

func (p *macPlatform) Move(d Display, x, y float64) {
	if !p.available {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pos = cgPoint{float64(d.X) + x*float64(d.W-1), float64(d.Y) + y*float64(d.H-1)}
	typ, btn := uint32(5), uint32(0) // moved
	switch {
	case p.held[0]:
		typ = 6 // left dragged
	case p.held[2]:
		typ, btn = 7, 1
	case p.held[1]:
		typ, btn = 27, 2
	}
	ev := cgMouseEvent(p.src, typ, p.pos, btn)
	if ev != 0 {
		cgSetFlags(ev, p.mods)
	}
	p.post(ev)
}

func (p *macPlatform) Button(b int, down bool) {
	if !p.available {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if down {
		near := (p.pos.X-p.lastPos.X)*(p.pos.X-p.lastPos.X)+(p.pos.Y-p.lastPos.Y)*(p.pos.Y-p.lastPos.Y) < 25
		if b == p.lastBtn && near && time.Since(p.lastDown) < 500*time.Millisecond {
			p.clicks++
		} else {
			p.clicks = 1
		}
		p.lastDown, p.lastBtn, p.lastPos = time.Now(), b, p.pos
	}
	p.held[b] = down
	typ := []uint32{1, 25, 3, 25, 25}[b] // down; up is one higher
	if !down {
		typ++
	}
	ev := cgMouseEvent(p.src, typ, p.pos, []uint32{0, 2, 1, 3, 4}[b])
	if ev != 0 {
		cgSetField(ev, 1, p.clicks) // kCGMouseEventClickState
		cgSetFlags(ev, p.mods)
	}
	p.post(ev)
}

func (p *macPlatform) Wheel(dx, dy float64) {
	if !p.available {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wx += dx * 0.5 // 120 = one notch = 60 pixels
	p.wy += dy * 0.5
	ix, iy := int32(p.wx), int32(p.wy)
	p.wx -= float64(ix)
	p.wy -= float64(iy)
	if ix != 0 || iy != 0 {
		p.post(cgWheelEvent(p.src, 0, 2, -iy, -ix, 0))
	}
}

var macMods = map[string]uint64{"ShiftLeft": 0x20000, "ShiftRight": 0x20000, "ControlLeft": 0x40000, "ControlRight": 0x40000,
	"AltLeft": 0x80000, "AltRight": 0x80000, "MetaLeft": 0x100000, "MetaRight": 0x100000}

func (p *macPlatform) Key(code string, down bool) {
	k := keyTable[code].mac
	if !p.available || k == noKey {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if m, ok := macMods[code]; ok {
		if down {
			p.mods |= m
		} else {
			p.mods &^= m
		}
	}
	ev := cgKeyEvent(p.src, k, down)
	if ev != 0 {
		const all = 0x20000 | 0x40000 | 0x80000 | 0x100000
		cgSetFlags(ev, cgGetFlags(ev)&^all|p.mods)
	}
	p.post(ev)
}

// Cursor: macOS has no public way to ask for the cursor of another program.
func (p *macPlatform) Cursor() string { return "default" }
