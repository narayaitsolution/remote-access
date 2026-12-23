package rdesk

import "time"

// Notices the viewer explains in its own language (MsgNotice).
const (
	NoticeBlocked    = "blocked"    // lock screen or administrator prompt
	NoticeWayland    = "wayland"    // Linux: Wayland does not allow capture this way
	NoticeNoDisplay  = "nodisplay"  // Linux: no X server
	NoticePermission = "permission" // macOS: Screen Recording not allowed
)

// Display is one monitor, in desktop coordinates.
type Display struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Frame is a captured screen: 32-bit BGRX rows. Valid until the next Grab.
type Frame struct {
	W, H, Stride int
	Pix          []byte
}

// Capturer grabs one display. It is used from a single OS thread.
type Capturer interface {
	// Grab returns nil when nothing changed. A capturer that waits for changes
	// returns after at most wait; the others capture at once.
	Grab(wait time.Duration) (*Frame, error)
	// Waits reports whether Grab waits for a change by itself.
	Waits() bool
	Close()
}

// Platform is what the host needs from the operating system.
type Platform interface {
	Displays() ([]Display, error)
	Open(index int) (Capturer, error)
	Move(d Display, x, y float64) // 0..1 of the display
	Button(b int, down bool)
	Wheel(dx, dy float64) // 120 = one notch, positive = right / down
	Key(code string, down bool)
	Cursor() string // CSS cursor name
	// Attach is called on the capture thread; the result undoes it.
	Attach() func()
}
