package rdesk

import (
	"errors"
	"strings"
	"sync"
)

// ErrClipboardBusy: another program is using the clipboard, or the screen is
// locked. Unlike other errors this one passes, so the text is read later.
var ErrClipboardBusy = errors.New("clipboard busy")

// MaxClipboard is the longest text that is shared.
const MaxClipboard = 8 << 20

// Clipboard is the clipboard of this computer (text only).
type Clipboard interface {
	Get() (string, error)
	Set(string) error
	// Seq changes with every copy, so an unchanged clipboard need not be read.
	// 0 = unknown.
	Seq() uint32
}

// ClipSync finds out when the local clipboard changed, without sending back
// what just came from the other side.
type ClipSync struct {
	cb      Clipboard
	mu      sync.Mutex
	last    string
	pending string // from the other side; could not be put on the clipboard yet
	seq     uint32
	errs    int
}

// NewClipSync starts with the current text as already known when known is set.
func NewClipSync(cb Clipboard, known bool) *ClipSync {
	c := &ClipSync{cb: cb}
	if known {
		c.Poll()
	}
	return c
}

func crlf(s string) string { return strings.ReplaceAll(lf(s), "\n", "\r\n") }

func lf(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// Reset is for a new connection: the present text is sent again, as the other
// side may have lost it (it was restarted, or someone signed in there).
func (c *ClipSync) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.pending, c.seq, c.errs = "", "", 0, 0
}

// Poll returns the text when it was changed on this computer.
func (c *ClipSync) Poll() (string, bool) {
	if c.cb == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != "" {
		c.setLocked(c.pending)
		return "", false
	}
	seq := c.cb.Seq()
	if seq != 0 && seq == c.seq {
		return "", false
	}
	s, err := c.cb.Get()
	if errors.Is(err, ErrClipboardBusy) {
		return "", false // again at the next Poll
	}
	if err != nil {
		// Probably no text on it: try a few times, then wait for the next copy.
		if c.errs++; c.errs >= 3 {
			c.seq, c.errs = seq, 0
		}
		return "", false
	}
	c.seq, c.errs = seq, 0
	if s = lf(s); s == "" || s == c.last || len(s) > MaxClipboard {
		return "", false
	}
	c.last = s
	return s, true
}

// Apply puts text from the other side on the clipboard.
func (c *ClipSync) Apply(s string) {
	s = lf(s)
	if c.cb == nil || s == "" || len(s) > MaxClipboard {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if s == c.last {
		c.pending = ""
		return
	}
	c.setLocked(s)
}

// setLocked keeps the text for the next Poll when the clipboard is not
// available, e.g. while the screen is locked.
func (c *ClipSync) setLocked(s string) {
	c.pending = s
	if c.cb.Set(s) == nil {
		c.last, c.pending, c.errs = s, "", 0
		c.seq = c.cb.Seq()
	}
}
