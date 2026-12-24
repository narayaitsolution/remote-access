package rdesk

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"runtime"
	"slices"
	"sync"
	"time"
)

const (
	maxInFlight  = 2 // frames sent but not yet drawn by the viewer
	fastInterval = 16 * time.Millisecond
	slowInterval = 33 * time.Millisecond
	idleInterval = 100 * time.Millisecond
	stillAfter   = 150 * time.Millisecond // sharpen when nothing changed for this long
	ackTimeout   = 60 * time.Second
	clipInterval = 300 * time.Millisecond
)

type event struct {
	kind byte
	n    uint32
}

type sentFrame struct {
	at    time.Time
	bytes int
}

// session streams the desktop to one viewer.
type session struct {
	name   string
	p      Platform
	conn   *Conn
	clip   *ClipSync
	events chan event
	wake   chan struct{} // the viewer used mouse or keyboard
	done   chan struct{}
	once   sync.Once

	inMu    sync.Mutex
	disp    Display
	keys    map[string]bool // held down by this viewer
	buttons map[int]bool

	// Used by the stream goroutine only.
	displays []Display
	current  int
	paused   bool
	res      *resolution
	want     uint32 // size of the viewer's screen, width<<16 | height
	resize   bool   // not applied yet
	flight   map[uint32]sentFrame
	seq      uint32
	rate     *rate
	tiles    *tiler
}

func newSession(name string, p Platform, conn *Conn, cb Clipboard, res *resolution) *session {
	return &session{name: name, p: p, res: res, conn: conn, clip: NewClipSync(cb, true),
		events: make(chan event, 64), wake: make(chan struct{}, 1), done: make(chan struct{}),
		keys: map[string]bool{}, buttons: map[int]bool{}, flight: map[uint32]sentFrame{}, rate: newRate(time.Now())}
}

func (s *session) stop() { s.once.Do(func() { close(s.done) }) }

// run serves the viewer until the connection ends.
func (s *session) run() {
	defer s.releaseAll()
	defer s.stop()
	go s.clipboardLoop()
	go func() {
		defer s.stop()
		s.stream()
	}()
	for {
		msg, err := s.conn.Read()
		if err != nil {
			return
		}
		s.handle(msg)
	}
}

func (s *session) handle(msg []byte) {
	typ, body := msg[0], msg[1:]
	switch typ {
	case MsgInput:
		var in Input
		if json.Unmarshal(body, &in) == nil {
			s.input(in)
		}
	case MsgClipboard:
		s.clip.Apply(string(body))
	case MsgAck, MsgScreen:
		if len(body) == 4 {
			s.event(event{typ, binary.BigEndian.Uint32(body)})
		}
	case MsgDisplay, MsgPause:
		if len(body) == 1 {
			s.event(event{typ, uint32(body[0])})
		}
	}
}

func (s *session) event(e event) {
	select {
	case s.events <- e:
	case <-s.done:
	}
}

// input is handled right here, not in the stream loop, so it never waits for
// a capture or a slow network.
func (s *session) input(in Input) {
	s.inMu.Lock()
	defer s.inMu.Unlock()
	switch in.T {
	case "m":
		s.p.Move(s.disp, min(max(in.X, 0), 1), min(max(in.Y, 0), 1))
	case "b":
		if in.B < 0 || in.B > 4 || (!in.Down && !s.buttons[in.B]) {
			return
		}
		s.p.Button(in.B, in.Down)
		if s.buttons[in.B] = in.Down; !in.Down {
			delete(s.buttons, in.B)
		}
	case "w":
		s.p.Wheel(min(max(in.X, -2400), 2400), min(max(in.Y, -2400), 2400))
	case "k":
		if _, ok := keyTable[in.Code]; !ok || (!in.Down && !s.keys[in.Code]) {
			return
		}
		s.p.Key(in.Code, in.Down)
		if s.keys[in.Code] = in.Down; !in.Down {
			delete(s.keys, in.Code)
		}
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// releaseAll lets go of keys and buttons still held when the viewer leaves.
func (s *session) releaseAll() {
	s.inMu.Lock()
	defer s.inMu.Unlock()
	for k := range s.keys {
		s.p.Key(k, false)
	}
	for b := range s.buttons {
		s.p.Button(b, false)
	}
	clear(s.keys)
	clear(s.buttons)
}

func (s *session) clipboardLoop() {
	t := time.NewTicker(clipInterval)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if text, ok := s.clip.Poll(); ok {
				s.conn.Write(MsgClipboard, []byte(text))
			}
		}
	}
}

// loadDisplays reads the monitors and tells the viewer when they changed.
func (s *session) loadDisplays() error {
	ds, err := s.p.Displays()
	if err != nil {
		return err
	}
	if s.current >= len(ds) {
		s.current = 0
	}
	if slices.Equal(ds, s.displays) && s.disp == ds[s.current] {
		return nil
	}
	s.displays = ds
	s.inMu.Lock()
	s.disp = ds[s.current]
	s.inMu.Unlock()
	b, _ := json.Marshal(Hello{Name: s.name, OS: runtime.GOOS, Displays: ds, Current: s.current})
	return s.conn.Write(MsgHello, b)
}

// waitEvents handles waiting events until the deadline; it returns early when the
// viewer sent input (woken) or the session ended (ok = false).
func (s *session) waitEvents(wait time.Duration) (woken, ok, reopen bool) {
	timer := time.NewTimer(max(wait, 0))
	defer timer.Stop()
	for {
		select {
		case e := <-s.events:
			switch e.kind {
			case MsgAck:
				if f, found := s.flight[e.n]; found {
					delete(s.flight, e.n)
					now := time.Now()
					s.rate.ack(now.Sub(f.at), f.bytes, now)
					if wait > idleInterval { // was waiting for exactly this
						return woken, true, reopen
					}
				}
			case MsgPause:
				s.paused = e.n != 0
				return woken, true, reopen
			case MsgDisplay: // start over with this display
				s.current, s.displays = int(e.n), nil
				s.resize = s.want != 0
				clear(s.flight)
				return woken, true, true
			case MsgScreen:
				if e.n != s.want {
					s.want, s.resize = e.n, true
					return woken, true, true
				}
			}
		case <-s.wake:
			return true, true, reopen
		case <-timer.C:
			return woken, true, reopen
		case <-s.done:
			return woken, false, reopen
		}
	}
}

// stream captures and sends the screen until the session ends.
func (s *session) stream() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer s.p.Attach()()

	var grab Capturer
	closeGrab := func() {
		if grab != nil {
			grab.Close()
			grab = nil
		}
	}
	defer closeGrab()
	// Not known at first: after a reconnect the viewer may still show an old one.
	notice, cursor := "?", ""
	setNotice := func(t string) {
		if t != notice {
			notice = t
			s.conn.Write(MsgNotice, []byte(t))
		}
	}
	var lastGrab, lastChange, lastInput time.Time
	for {
		// 1. What the viewer said. Wait for it to catch up, or for the next turn.
		wait := time.Until(lastGrab.Add(s.interval(grab, lastChange, lastInput)))
		if s.paused || len(s.flight) >= maxInFlight {
			wait = 250 * time.Millisecond
		}
		woken, ok, reopen := s.waitEvents(wait)
		if !ok {
			return
		}
		if woken {
			lastInput = time.Now()
		}
		if reopen {
			closeGrab()
		}
		for _, f := range s.flight {
			d := time.Since(f.at)
			s.rate.stalled(d, time.Now())
			if d > ackTimeout && !s.paused {
				s.stop() // the viewer is gone
				return
			}
		}
		if s.paused || len(s.flight) >= maxInFlight {
			continue
		}
		if time.Since(lastGrab) < fastInterval/2 { // woken early: give the program a moment to draw
			time.Sleep(fastInterval / 2)
		}

		// 2. Capture. Errors pass by themselves (UAC prompt, lock screen, mode change).
		if grab == nil {
			err := s.loadDisplays()
			if err == nil && s.resize {
				s.resize = false
				if s.res.request(s, s.displays[s.current], int(s.want>>16), int(s.want&0xffff)) {
					continue // look at the displays again
				}
			}
			if err == nil {
				grab, err = s.p.Open(s.current)
			}
			if err != nil {
				setNotice(err.Error())
				if _, ok, _ := s.waitEvents(500 * time.Millisecond); !ok {
					return
				}
				continue
			}
			if s.tiles != nil {
				s.tiles.invalidate()
			}
		}
		f, err := grab.Grab(idleInterval / 2)
		lastGrab = time.Now()
		if err != nil {
			closeGrab()
			setNotice(err.Error())
			if _, ok, _ := s.waitEvents(300 * time.Millisecond); !ok {
				return
			}
			continue
		}
		if f != nil {
			setNotice("")
			if s.tiles == nil || s.tiles.w != f.W || s.tiles.h != f.H {
				s.tiles = newTiler(f.W, f.H)
				if s.loadDisplays() != nil {
					closeGrab()
					continue
				}
			}
			if s.tiles.update(f) {
				lastChange = lastGrab
			}
		}
		if c := s.p.Cursor(); c != cursor {
			cursor = c
			s.conn.Write(MsgCursor, []byte(c))
		}
		if s.tiles == nil {
			continue
		}

		// 3. Send what changed, or sharpen a picture that stands still.
		if dirty := s.tiles.below(0, 0); len(dirty) > 0 {
			if s.send(dirty, s.rate.forUpdate(len(dirty)), lastGrab) != nil {
				return
			}
		} else if len(s.flight) == 0 && time.Since(lastChange) > stillAfter {
			if s.refine() != nil {
				return
			}
		}
	}
}

func (s *session) interval(g Capturer, lastChange, lastInput time.Time) time.Duration {
	switch {
	case g != nil && g.Waits():
		if s.rate.level >= 3 {
			return fastInterval
		}
		return slowInterval
	case time.Since(lastChange) < time.Second || time.Since(lastInput) < time.Second:
		return slowInterval
	}
	return idleInterval
}

// refine sends some still tiles again one quality step up. The answers to
// these frames also tell whether the connection can take more.
func (s *session) refine() error {
	now := time.Now()
	target := s.rate.level
	if s.rate.level == maxLevel {
		target = lossless
	} else if s.rate.mayRise(now) && s.rate.last <= s.rate.base*3/2+45*time.Millisecond {
		target++
	}
	tiles := s.tiles.below(target, s.rate.refineTiles(target))
	if len(tiles) == 0 {
		if target > s.rate.level && target <= maxLevel {
			s.rate.up(now)
		}
		return nil
	}
	return s.send(tiles, target, now)
}

// send transmits one frame: uint32 sequence, uint16 width and height, byte
// quality level, uint16 response time in ms, then the rectangles (tiler.encode).
func (s *session) send(tiles []int, level int, at time.Time) error {
	body, err := s.tiles.encode(tiles, level)
	if err != nil {
		return err
	}
	s.seq++
	hd := binary.BigEndian.AppendUint32(nil, s.seq)
	hd = binary.BigEndian.AppendUint16(hd, uint16(s.tiles.w))
	hd = binary.BigEndian.AppendUint16(hd, uint16(s.tiles.h))
	shown := level
	if s.tiles.complete() {
		shown = lossless
	}
	hd = append(hd, byte(shown))
	hd = binary.BigEndian.AppendUint16(hd, uint16(min(s.rate.last.Milliseconds(), 65535)))
	s.flight[s.seq] = sentFrame{at, len(body)}
	s.rate.learn(level, len(tiles), len(body))
	return s.conn.Write(MsgFrame, hd, body)
}

var _ io.Closer = (*Host)(nil)
