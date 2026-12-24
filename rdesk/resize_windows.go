package rdesk

import (
	"time"
	"unsafe"
)

var (
	pEnumDisplayDevices   = user32.NewProc("EnumDisplayDevicesW")
	pEnumDisplaySettings  = user32.NewProc("EnumDisplaySettingsW")
	pChangeDisplaySetting = user32.NewProc("ChangeDisplaySettingsExW")
)

type displayDevice struct {
	size   uint32
	name   [32]uint16
	text   [128]uint16
	flags  uint32
	id     [128]uint16
	regKey [128]uint16
}

// devMode is DEVMODEW as used for displays.
type devMode struct {
	deviceName                              [32]uint16
	specVersion, driverVersion, size, extra uint16
	fields                                  uint32
	x, y                                    int32
	orientation, fixedOutput                uint32
	_                                       [5]int16
	formName                                [32]uint16
	logPixels                               uint16
	bits, w, h, flags, hz                   uint32
	_                                       [8]uint32
}

func displaySettings(dev *uint16, n uint32) (m devMode, ok bool) {
	m.size = uint16(unsafe.Sizeof(m))
	r, _, _ := pEnumDisplaySettings.Call(uintptr(unsafe.Pointer(dev)), uintptr(n), uintptr(unsafe.Pointer(&m)))
	return m, r != 0
}

// findMode looks up the device showing d and its mode of the wanted size,
// preferably with the present refresh rate.
func findMode(d Display, w, h int) (dev [32]uint16, mode devMode, err error) {
	for i := uintptr(0); ; i++ {
		dd := displayDevice{}
		dd.size = uint32(unsafe.Sizeof(dd))
		if ok, _, _ := pEnumDisplayDevices.Call(0, i, uintptr(unsafe.Pointer(&dd)), 0); ok == 0 {
			return dev, mode, errNoMode
		}
		const attached, current = 1, 0xFFFFFFFF
		if dd.flags&attached == 0 {
			continue
		}
		now, ok := displaySettings(&dd.name[0], current)
		if !ok || int(now.x) != d.X || int(now.y) != d.Y || int(now.w) != d.W || int(now.h) != d.H {
			continue
		}
		for n := uint32(0); ; n++ {
			m, ok := displaySettings(&dd.name[0], n)
			if !ok {
				break
			}
			if m.bits != now.bits || !closeTo(int(m.w), w) || !closeTo(int(m.h), h) {
				continue
			}
			if mode.w == 0 || m.hz == now.hz || (mode.hz != now.hz && m.hz > mode.hz) {
				mode = m
			}
		}
		if mode.w == 0 {
			return dev, mode, errNoMode
		}
		return dd.name, mode, nil
	}
}

// changeMode changes a display for now only: nothing is stored, and Windows
// itself goes back when this process ends. nil = back to the stored mode.
func changeMode(dev *uint16, m *devMode, test bool) error {
	const cdsTest, cdsFullscreen = 2, 4
	flags := uintptr(cdsFullscreen)
	if test {
		flags = cdsTest
	}
	if m == nil {
		flags = 0
	} else {
		const bits, width, height, hz = 0x40000, 0x80000, 0x100000, 0x400000
		m.fields = bits | width | height | hz
	}
	if r, _, _ := pChangeDisplaySetting.Call(uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(m)), 0, flags, 0); r != 0 {
		return errNoMode
	}
	return nil
}

func (winPlatform) Resize(d Display, w, h int) (func(), error) {
	dev, mode, err := findMode(d, w, h)
	if err != nil {
		return nil, err
	}
	if err := changeMode(&dev[0], &mode, true); err != nil {
		return nil, err
	}
	if err := changeMode(&dev[0], &mode, false); err != nil {
		return nil, err
	}
	return func() { changeMode(&dev[0], nil, false) }, nil
}

// Resize runs on the thread that is on the desktop in front.
func (p servicePlatform) Resize(d Display, w, h int) (restore func(), err error) {
	err = errNoMode
	p.onInput(func() { restore, err = p.winPlatform.Resize(d, w, h) })
	if err != nil {
		return nil, err
	}
	back := restore
	return func() { p.onInput(back) }, nil
}

// onInput runs f on the input thread and waits for it.
func (servicePlatform) onInput(f func()) {
	done := make(chan struct{})
	servicePlatformInput <- func() { defer close(done); f() }
	select {
	case <-done:
	case <-time.After(5 * time.Second): // no access to the desktop in front
	}
}
