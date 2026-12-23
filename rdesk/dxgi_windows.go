package rdesk

import (
	"errors"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Desktop duplication (DXGI 1.2, Windows 8+): waits for the screen to change
// and copies it on the graphics card, so an idle desktop costs nothing. Called
// through the COM vtables directly, which keeps the build free of cgo.

var (
	pCreateDXGIFactory1 = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	pD3D11CreateDevice  = windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")

	iidFactory1  = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidOutput1   = windows.GUID{Data1: 0x00cddea8, Data2: 0x939b, Data3: 0x4b83, Data4: [8]byte{0xa3, 0x40, 0xa6, 0x85, 0x22, 0x66, 0x66, 0xcc}}
	iidTexture2D = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}

	errDXGI = errors.New("desktop duplication not available")
)

// com is a COM object; call invokes method n of its vtable.
type com struct{ vtbl *[64]uintptr }

func (c *com) call(n int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(c.vtbl[n], append([]uintptr{uintptr(unsafe.Pointer(c))}, args...)...)
	return uint32(r)
}

func (c *com) release() {
	if c != nil {
		c.call(2)
	}
}

func ptr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

func failed(hr uint32) bool { return int32(hr) < 0 }

type outputDesc struct {
	name     [32]uint16
	r        rect
	attached int32
	rotation uint32
	monitor  uintptr
}

type textureDesc struct {
	width, height, mips, array, format, samples, quality, usage, bind, cpu, misc uint32
}

type frameInfo struct {
	presented, mouse                  int64
	frames, coalesced, protected      uint32
	x, y                              int32
	visible, metaSize, pointerBufSize uint32
}

type mappedRes struct {
	data              unsafe.Pointer
	rowPitch, depthSz uint32
}

type dxgiGrab struct {
	d                       Display
	device, ctx, dup, stage *com
	first                   *gdiGrab
	mapped                  bool
	frame                   Frame
}

func newDXGI(d Display) (*dxgiGrab, error) {
	if pCreateDXGIFactory1.Find() != nil || pD3D11CreateDevice.Find() != nil {
		return nil, errDXGI
	}
	var factory *com
	if hr, _, _ := pCreateDXGIFactory1.Call(ptr(&iidFactory1), ptr(&factory)); failed(uint32(hr)) {
		return nil, errDXGI
	}
	defer factory.release()
	for i := uintptr(0); ; i++ {
		var adapter *com
		if failed(factory.call(12, i, ptr(&adapter))) {
			return nil, errDXGI
		}
		g, err := duplicate(adapter, d)
		adapter.release()
		if err == nil {
			return g, nil
		}
	}
}

func duplicate(adapter *com, d Display) (*dxgiGrab, error) {
	for i := uintptr(0); ; i++ {
		var out *com
		if failed(adapter.call(7, i, ptr(&out))) {
			return nil, errDXGI
		}
		var od outputDesc
		hr := out.call(7, ptr(&od))
		// A rotated monitor is delivered unrotated; leave those to GDI.
		if failed(hr) || int(od.r.L) != d.X || int(od.r.T) != d.Y || int(od.r.R-od.r.L) != d.W || int(od.r.B-od.r.T) != d.H || od.rotation > 1 {
			out.release()
			continue
		}
		defer out.release()
		var out1 *com
		if failed(out.call(0, ptr(&iidOutput1), ptr(&out1))) {
			return nil, errDXGI
		}
		defer out1.release()
		g := &dxgiGrab{d: d}
		if hr, _, _ := pD3D11CreateDevice.Call(ptr(adapter), 0, 0, 0, 0, 0, 7, ptr(&g.device), 0, ptr(&g.ctx)); failed(uint32(hr)) {
			return nil, errDXGI
		}
		const bgra8, stagingUsage, cpuRead = 87, 3, 0x20000
		td := textureDesc{width: uint32(d.W), height: uint32(d.H), mips: 1, array: 1, format: bgra8, samples: 1, usage: stagingUsage, cpu: cpuRead}
		if failed(out1.call(22, ptr(g.device), ptr(&g.dup))) || failed(g.device.call(5, ptr(&td), 0, ptr(&g.stage))) {
			g.Close()
			return nil, errDXGI
		}
		return g, nil
	}
}

func (g *dxgiGrab) Waits() bool { return g.first == nil }

func (g *dxgiGrab) unmap() {
	if g.mapped {
		g.ctx.call(15, ptr(g.stage), 0)
		g.mapped = false
	}
}

func (g *dxgiGrab) Grab(wait time.Duration) (*Frame, error) {
	if g.first != nil {
		f, err := g.first.Grab(0)
		if err != nil {
			return nil, err
		}
		g.frame = Frame{W: f.W, H: f.H, Stride: f.Stride, Pix: append([]byte(nil), f.Pix...)}
		g.first.Close()
		g.first = nil
		return &g.frame, nil
	}
	g.unmap()
	var info frameInfo
	var res *com
	const timeout = 0x887A0027
	hr := g.dup.call(8, uintptr(wait.Milliseconds()), ptr(&info), ptr(&res))
	if hr == timeout {
		return nil, nil
	}
	if failed(hr) {
		return nil, errors.New("") // access lost: resolution change, UAC, full-screen switch
	}
	defer g.dup.call(14)
	defer res.release()
	if info.presented == 0 { // only the mouse moved
		return nil, nil
	}
	var tex *com
	if failed(res.call(0, ptr(&iidTexture2D), ptr(&tex))) {
		return nil, errDXGI
	}
	g.ctx.call(47, ptr(g.stage), ptr(tex))
	tex.release()
	var m mappedRes
	if failed(g.ctx.call(14, ptr(g.stage), 0, 1, 0, ptr(&m))) || m.data == nil {
		return nil, errDXGI
	}
	g.mapped = true
	g.frame = Frame{W: g.d.W, H: g.d.H, Stride: int(m.rowPitch), Pix: unsafe.Slice((*byte)(m.data), int(m.rowPitch)*g.d.H)}
	return &g.frame, nil
}

func (g *dxgiGrab) Close() {
	g.unmap()
	if g.first != nil {
		g.first.Close()
	}
	for _, c := range []*com{g.stage, g.dup, g.ctx, g.device} {
		c.release()
	}
	runtime.KeepAlive(g)
}
