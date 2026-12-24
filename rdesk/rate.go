package rdesk

import "time"

// rate picks the picture quality. Response time comes first: it starts in the
// middle, goes up one step at a time only while frames arrive quickly, and goes down at
// once when they do not. Frames are timed from capture until the viewer has
// drawn them, so a slow network and a slow computer both count.
type rate struct {
	level      int
	good       int           // quick frames in a row
	base       time.Duration // fastest recent frame, about the round trip
	last       time.Duration // most recent frame
	hold       time.Duration // wait before the next step up
	changed    time.Time
	raised     bool    // the last change was a step up
	bytesPerS  float64 // measured on frames big enough to tell
	perTile    [lossless + 1]float64
	stallNoted bool
}

const (
	minHold = 500 * time.Millisecond
	maxHold = 20 * time.Second
	// frameBudget is how long one update may take to transfer.
	frameBudget = 150 * time.Millisecond
	// refineBudget is the same for sharpening a still picture, kept short so it
	// never stands in the way of a real update.
	refineBudget = 40 * time.Millisecond
)

func newRate(now time.Time) *rate {
	return &rate{level: startLevel, hold: minHold, changed: now,
		bytesPerS: 6e6, // until measured: a full screen at medium quality just fits
		perTile:   [lossless + 1]float64{900, 1050, 1250, 1700, 2600, 4500, 9000}}
}

func (r *rate) slow(d time.Duration) bool { return d > 2*r.base+120*time.Millisecond }

func (r *rate) ack(took time.Duration, bytes int, now time.Time) {
	r.stallNoted = false
	r.last = took
	if r.base == 0 || took < r.base {
		r.base = took
	} else {
		r.base += (took - r.base) / 256
	}
	if bytes > 32<<10 {
		bps := float64(bytes) / max(took-r.base, 2*time.Millisecond).Seconds()
		r.bytesPerS += (bps - r.bytesPerS) * 0.3
	}
	switch {
	case r.slow(took):
		r.down(now, r.slow(took/2))
	case took <= r.base*3/2+45*time.Millisecond:
		r.good++
		if r.good >= 6 && r.mayRise(now) {
			r.up(now)
		}
	default:
		r.good = 0
	}
}

// stalled is called while a frame has been under way for d.
func (r *rate) stalled(d time.Duration, now time.Time) {
	if !r.stallNoted && r.base > 0 && r.slow(d/2) {
		r.stallNoted = true
		r.down(now, true)
	}
}

func (r *rate) mayRise(now time.Time) bool {
	return r.level < maxLevel && now.Sub(r.changed) >= r.hold
}

func (r *rate) up(now time.Time) {
	if r.raised { // the previous step up went well
		r.hold = max(r.hold/2, minHold)
	}
	r.level, r.good, r.changed, r.raised = r.level+1, 0, now, true
}

func (r *rate) down(now time.Time, twice bool) {
	r.good = 0
	if r.raised && now.Sub(r.changed) < 5*time.Second { // that step up was too much
		r.hold = min(r.hold*2, maxHold)
	}
	step := 1
	if twice {
		step = 2
	}
	r.level, r.changed, r.raised = max(r.level-step, 0), now, false
}

// forUpdate is the level for sending n changed tiles: the current one, or lower
// when that would take too long at the measured speed.
func (r *rate) forUpdate(n int) int {
	l := r.level
	for l > 0 && r.perTile[l]*float64(n) > r.bytesPerS*frameBudget.Seconds() {
		l--
	}
	return l
}

// refineTiles is how many still tiles may be sharpened at once.
func (r *rate) refineTiles(level int) int {
	return max(int(r.bytesPerS*refineBudget.Seconds()/r.perTile[level]), 4)
}

func (r *rate) learn(level, tiles, bytes int) {
	r.perTile[level] += (float64(bytes)/float64(tiles) - r.perTile[level]) * 0.2
}
