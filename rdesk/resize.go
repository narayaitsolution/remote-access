package rdesk

import (
	"errors"
	"sync"
	"time"
)

// Resizer is an optional part of a Platform: it changes the resolution of a
// display until restore is called. An error means the display stays as it is.
type Resizer interface {
	Resize(d Display, w, h int) (restore func(), err error)
}

var errNoMode = errors.New("resolution not supported")

// closeTo allows for rounding: the viewer computes its size from a scale factor.
func closeTo(a, b int) bool { return a-b <= 2 && b-a <= 2 }

// restoreAfter leaves time to reconnect, so a short interruption does not
// change the resolution twice.
var restoreAfter = 10 * time.Second

// resolution gives the screen the size of the viewer's own screen while that
// viewer watches. With several viewers the first one decides.
type resolution struct {
	r Resizer // nil: not possible on this system

	mu     sync.Mutex
	owner  *session
	undo   []func()
	timer  *time.Timer
	closed bool
}

func newResolution(p Platform) *resolution {
	r, _ := p.(Resizer)
	return &resolution{r: r}
}

// request reports whether the screen may have changed.
func (x *resolution) request(s *session, d Display, w, h int) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.r == nil || x.closed || w < 640 || h < 400 || (x.owner != nil && x.owner != s) {
		return false
	}
	x.owner = s
	if x.timer != nil {
		x.timer.Stop()
		x.timer = nil
	}
	if closeTo(d.W, w) && closeTo(d.H, h) {
		return false
	}
	restore, err := x.r.Resize(d, w, h)
	if err != nil {
		// Not the size chosen for an earlier viewer either: the computer's own.
		return x.restoreLocked()
	}
	x.undo = append(x.undo, restore)
	return true
}

func (x *resolution) restoreLocked() bool {
	n := len(x.undo)
	for i := n - 1; i >= 0; i-- {
		x.undo[i]()
	}
	x.undo = nil
	return n > 0
}

// leave is called when a viewer is gone.
func (x *resolution) leave(s *session) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.owner != s {
		return
	}
	x.owner = nil
	if x.closed || len(x.undo) == 0 {
		return
	}
	x.timer = time.AfterFunc(restoreAfter, func() {
		x.mu.Lock()
		defer x.mu.Unlock()
		if x.owner == nil {
			x.restoreLocked()
		}
	})
}

func (x *resolution) close() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.closed = true
	x.restoreLocked()
}
