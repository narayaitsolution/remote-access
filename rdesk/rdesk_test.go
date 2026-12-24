package rdesk

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// fakeScreen is a platform whose screen the test paints.
type fakeScreen struct {
	mu   sync.Mutex
	w, h int
	pix  []byte
	log  []string
	err  error
}

func newFakeScreen(w, h int) *fakeScreen { return &fakeScreen{w: w, h: h, pix: make([]byte, w*h*4)} }

func (f *fakeScreen) fill(r image.Rectangle, b, g, rr byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			copy(f.pix[(y*f.w+x)*4:], []byte{b, g, rr, 0})
		}
	}
}
func (f *fakeScreen) add(s string)   { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }
func (f *fakeScreen) setErr(e error) { f.mu.Lock(); f.err = e; f.mu.Unlock() }
func (f *fakeScreen) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}
func (f *fakeScreen) Open(int) (Capturer, error) { return f, nil }
func (f *fakeScreen) Displays() ([]Display, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []Display{{0, 0, f.w, f.h}}, nil
}
func (f *fakeScreen) Grab(time.Duration) (*Frame, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return &Frame{W: f.w, H: f.h, Stride: f.w * 4, Pix: bytes.Clone(f.pix)}, nil
}
func (f *fakeScreen) Waits() bool                  { return false }
func (f *fakeScreen) Close()                       {}
func (f *fakeScreen) Attach() func()               { return func() {} }
func (f *fakeScreen) Move(_ Display, x, y float64) { f.add(fmt.Sprintf("move %.2f %.2f", x, y)) }
func (f *fakeScreen) Button(b int, d bool)         { f.add(fmt.Sprintf("button %d %v", b, d)) }
func (f *fakeScreen) Wheel(x, y float64)           { f.add(fmt.Sprintf("wheel %v %v", x, y)) }
func (f *fakeScreen) Key(c string, d bool)         { f.add(fmt.Sprintf("key %s %v", c, d)) }
func (f *fakeScreen) Cursor() string               { return "text" }

type fakeClip struct {
	mu  sync.Mutex
	s   string
	seq uint32
}

func (c *fakeClip) Get() (string, error) { c.mu.Lock(); defer c.mu.Unlock(); return c.s, nil }
func (c *fakeClip) Set(s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.s = s
	c.seq++
	return nil
}
func (c *fakeClip) Seq() uint32 { c.mu.Lock(); defer c.mu.Unlock(); return c.seq }

func startTestHost(t *testing.T, p Platform, cb Clipboard) *Host {
	t.Helper()
	hash, err := HashPassword("rahasia-123")
	if err != nil {
		t.Fatal(err)
	}
	h, err := StartHost(Config{Name: "test", Port: 0, KeyPath: filepath.Join(t.TempDir(), "key"), PasswordHash: hash, Platform: p, Clipboard: cb})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func dialHost(h *Host, pw string) (*ssh.Client, error) {
	return ssh.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.Port()), &ssh.ClientConfig{User: "x", Auth: []ssh.AuthMethod{ssh.Password(pw)},
		HostKeyCallback: ssh.FixedHostKey(h.signer.PublicKey()), Timeout: 5 * time.Second})
}

// viewer draws frames like the UI does.
type testViewer struct {
	conn *Conn
	mu   sync.Mutex
	img  *image.RGBA
	lvl  int
	msgs map[byte][]byte
	n    int
}

func connectViewer(t *testing.T, h *Host, ackDelay time.Duration) *testViewer {
	t.Helper()
	c, err := dialHost(h, "rahasia-123")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ch, rq, err := c.OpenChannel(ChannelType, nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(rq)
	v := &testViewer{conn: NewConn(ch), msgs: map[byte][]byte{}}
	go func() {
		for {
			m, err := v.conn.Read()
			if err != nil {
				return
			}
			if m[0] != MsgFrame {
				v.mu.Lock()
				v.msgs[m[0]] = m[1:]
				v.mu.Unlock()
				continue
			}
			v.draw(t, m[1:])
			time.Sleep(ackDelay)
			v.conn.Write(MsgAck, m[1:5])
		}
	}()
	return v
}

func (v *testViewer) draw(t *testing.T, b []byte) {
	u16 := func(i int) int { return int(binary.BigEndian.Uint16(b[i:])) }
	v.mu.Lock()
	defer v.mu.Unlock()
	w, h := u16(4), u16(6)
	if v.img == nil || v.img.Rect.Dx() != w || v.img.Rect.Dy() != h {
		v.img = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	v.lvl, v.n = int(b[8]), v.n+1
	p := 13
	for i := 0; i < u16(11); i++ {
		r := image.Rect(u16(p), u16(p+2), u16(p)+u16(p+4), u16(p+2)+u16(p+6))
		size := int(binary.BigEndian.Uint32(b[p+8:]))
		img, _, err := image.Decode(bytes.NewReader(b[p+12 : p+12+size]))
		if err != nil {
			t.Error(err)
			return
		}
		if v.lvl > 0 {
			if img.Bounds().Size() != r.Size() {
				t.Errorf("rect %v holds an image of %v", r, img.Bounds())
			}
			draw.Draw(v.img, r, img, image.Point{}, draw.Src)
		}
		p += 12 + size
	}
	if p != len(b) {
		t.Errorf("frame has %d bytes, used %d", len(b), p)
	}
}

func (v *testViewer) msg(typ byte) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return string(v.msgs[typ])
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timeout: %s", what)
}

// The picture starts at a low quality and becomes pixel-exact on a good link.
func TestDesktopStream(t *testing.T) {
	t.Parallel()
	scr := newFakeScreen(301, 203)
	scr.fill(image.Rect(0, 0, 301, 203), 200, 100, 50)
	scr.fill(image.Rect(40, 40, 90, 70), 0, 0, 255)
	hostClip, viewClip := &fakeClip{s: "old", seq: 1}, &fakeClip{}
	h := startTestHost(t, scr, hostClip)
	v := connectViewer(t, h, 0)

	same := func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.img == nil || v.lvl != lossless {
			return false
		}
		scr.mu.Lock()
		defer scr.mu.Unlock()
		for i := 0; i < len(scr.pix); i += 4 {
			if v.img.Pix[i] != scr.pix[i+2] || v.img.Pix[i+1] != scr.pix[i+1] || v.img.Pix[i+2] != scr.pix[i] {
				return false
			}
		}
		return true
	}
	eventually(t, "first frame", func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.n > 0 })
	v.mu.Lock()
	if v.lvl != startLevel && v.lvl != lossless { // plain areas are sent without loss
		t.Errorf("first frame at level %d", v.lvl)
	}
	v.mu.Unlock()
	eventually(t, "lossless picture", same)
	scr.fill(image.Rect(250, 150, 301, 203), 9, 8, 7)
	eventually(t, "lossless picture after a change", same)

	var hello Hello
	json.Unmarshal([]byte(v.msg(MsgHello)), &hello)
	if len(hello.Displays) != 1 || hello.Displays[0].W != 301 || v.msg(MsgCursor) != "text" {
		t.Errorf("hello %+v, cursor %q", hello, v.msg(MsgCursor))
	}

	// Resolution change on the host.
	scr.mu.Lock()
	scr.w, scr.h, scr.pix = 128, 64, make([]byte, 128*64*4)
	scr.mu.Unlock()
	eventually(t, "new size", same)
	eventually(t, "new hello", func() bool { json.Unmarshal([]byte(v.msg(MsgHello)), &hello); return hello.Displays[0].W == 128 })

	// A screen that cannot be captured for a while.
	scr.setErr(fmt.Errorf(NoticeBlocked))
	eventually(t, "notice", func() bool { return v.msg(MsgNotice) == NoticeBlocked })
	scr.setErr(nil)
	eventually(t, "notice cleared", func() bool { return v.msg(MsgNotice) == "" })

	// Input arrives in order; keys still down are released on disconnect.
	send := func(in Input) { b, _ := json.Marshal(in); v.conn.Write(MsgInput, b) }
	send(Input{T: "m", X: 0.5, Y: 7})
	send(Input{T: "b", B: 0, Down: true})
	send(Input{T: "b", B: 0})
	send(Input{T: "b", B: 9, Down: true})
	send(Input{T: "k", Code: "ShiftLeft", Down: true})
	send(Input{T: "k", Code: "Bogus", Down: true})
	send(Input{T: "w", Y: 120})
	want := []string{"move 0.50 1.00", "button 0 true", "button 0 false", "key ShiftLeft true", "wheel 0 120"}
	eventually(t, "input", func() bool { return len(scr.events()) == len(want) })
	if got := scr.events(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("input %q, want %q", got, want)
	}

	// Clipboard, both ways; the text the host already had is not sent.
	if v.msg(MsgClipboard) != "" {
		t.Error("old clipboard was sent")
	}
	vs := NewClipSync(viewClip, false)
	viewClip.Set("satu\r\ndua")
	if s, ok := vs.Poll(); !ok || s != "satu\ndua" {
		t.Errorf("poll %q %v", s, ok)
	} else {
		v.conn.Write(MsgClipboard, []byte(s))
	}
	eventually(t, "clipboard to host", func() bool { s, _ := hostClip.Get(); return s == "satu\ndua" })
	hostClip.Set("dari host")
	eventually(t, "clipboard to viewer", func() bool { return v.msg(MsgClipboard) == "dari host" })
	vs.Apply("dari host")
	if _, ok := vs.Poll(); ok {
		t.Error("text from the other side was sent back")
	}

	cs := h.Clients()
	if len(cs) != 1 || cs[0].Addr != "127.0.0.1" {
		t.Fatalf("clients %+v", cs)
	}
	h.Kick(cs[0].ID)
	eventually(t, "client gone", func() bool { return len(h.Clients()) == 0 })
	eventually(t, "key released", func() bool { e := scr.events(); return e[len(e)-1] == "key ShiftLeft false" })
	v.mu.Lock()
	if _, ok := v.msgs[MsgBye]; !ok {
		t.Error("no bye")
	}
	v.mu.Unlock()
}

func TestHostFilesAndLogin(t *testing.T) {
	t.Parallel()
	h := startTestHost(t, newFakeScreen(64, 64), nil)
	c, err := dialHost(h, "rahasia-123")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if s, err := c.NewSession(); err != nil {
		t.Fatal(err)
	} else if s.Run("whoami") == nil {
		t.Error("the host ran a command")
	}
	if _, err := c.Dial("tcp", "127.0.0.1:1"); err == nil {
		t.Error("the host forwarded a connection")
	}
	fc, err := sftp.NewClient(c)
	if err != nil {
		t.Fatal(err)
	}
	defer fc.Close()
	home, _ := os.UserHomeDir()
	if wd, err := fc.Getwd(); err != nil || filepath.Clean(filepath.FromSlash(wd[btoi(wd[2] == ':'):])) != filepath.Clean(home) {
		t.Errorf("working directory %q (%v), want %q", wd, err, home)
	}
	if l, err := fc.ReadDir("/"); err != nil || len(l) == 0 {
		t.Errorf("root: %v %v", l, err)
	}
	dir := slashPath(t.TempDir())
	f, err := fc.Create(dir + "/halo.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("isi"))
	f.Close()
	if b, err := os.ReadFile(filepath.FromSlash(dir[btoi(len(dir) > 2 && dir[2] == ':'):]) + "/halo.txt"); string(b) != "isi" {
		t.Errorf("uploaded file: %q %v", b, err)
	}

	// Guessing is stopped after a few attempts, even with the right password then.
	for i := 0; i < guardTries; i++ {
		if _, err := dialHost(h, "salah-salah"); err == nil {
			t.Fatal("wrong password accepted")
		}
	}
	if _, err := dialHost(h, "rahasia-123"); err == nil {
		t.Error("address not blocked after wrong passwords")
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestIsLAN(t *testing.T) {
	for ip, want := range map[string]bool{"192.168.1.5": true, "10.0.0.1": true, "172.20.1.1": true, "100.90.1.1": true, "127.0.0.1": true,
		"::1": true, "fe80::1": true, "fd00::1": true, "8.8.8.8": false, "100.128.0.1": false, "2001:db8::1": false} {
		if isLAN(net.ParseIP(ip)) != want {
			t.Errorf("isLAN(%s) != %v", ip, want)
		}
	}
}

// The quality follows the connection: up in steps, down at once.
func TestRate(t *testing.T) {
	now := time.Now()
	r := newRate(now)
	feed := func(n int, took time.Duration, bytes int) {
		for i := 0; i < n; i++ {
			now = now.Add(50 * time.Millisecond)
			r.ack(took, bytes, now)
		}
	}
	feed(5, 10*time.Millisecond, 100<<10)
	if r.level != startLevel {
		t.Fatalf("rose too early: %d", r.level)
	}
	last := r.level
	for i := 0; i < 200; i++ {
		feed(1, 10*time.Millisecond, 100<<10)
		if r.level > last+1 {
			t.Fatal("skipped a step")
		}
		last = r.level
	}
	if r.level != maxLevel {
		t.Fatalf("level %d on a good link", r.level)
	}
	feed(1, 200*time.Millisecond, 100<<10)
	if r.level >= maxLevel {
		t.Fatal("did not go down on a slow frame")
	}
	feed(5, 900*time.Millisecond, 100<<10)
	if r.level != 0 {
		t.Fatalf("level %d on a bad link", r.level)
	}
	// 100 KB/s: a full-screen change must be sent at the lowest quality.
	r = newRate(now)
	r.level, r.bytesPerS = maxLevel, 100e3
	if l := r.forUpdate(510); l != 0 {
		t.Errorf("full-screen update at level %d on a slow link", l)
	}
	if l := r.forUpdate(1); l != maxLevel {
		t.Errorf("small update at level %d", l)
	}
}

func TestSlowViewerGetsLowQuality(t *testing.T) {
	t.Parallel()
	scr := newFakeScreen(320, 200)
	rand.New(rand.NewSource(1)).Read(scr.pix) // like a photo: not sent without loss at once
	h := startTestHost(t, scr, nil)
	v := connectViewer(t, h, 0)
	eventually(t, "good quality first", func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.lvl >= 3 })
	v2 := connectViewer(t, h, 400*time.Millisecond) // base latency is learned as 400 ms: may rise, slowly
	time.Sleep(time.Second)
	v2.mu.Lock()
	defer v2.mu.Unlock()
	if v2.lvl > startLevel+1 {
		t.Errorf("slow viewer already at level %d", v2.lvl)
	}
}

func TestDiscover(t *testing.T) {
	h := startTestHost(t, newFakeScreen(64, 64), nil)
	if h.disco == nil {
		t.Skip("UDP port in use")
	}
	c, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", DefaultPort))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte(discoverQuery))
	c.SetDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1024)
	n, err := c.Read(buf)
	var f Found
	if err != nil || json.Unmarshal(buf[:n], &f) != nil || f.Name != "test" || f.Port != h.Port() {
		t.Errorf("answer %q %v", buf[:n], err)
	}
	if _, err := Discover(100 * time.Millisecond); err != nil {
		t.Error(err)
	}
}

// Captures the real screen, where there is one.
func TestRealCapture(t *testing.T) {
	p := NewPlatform()
	done := p.Attach()
	defer done()
	ds, err := p.Displays()
	if err != nil {
		t.Skip("no screen: ", err)
	}
	g, err := p.Open(0)
	if err != nil {
		t.Skip("cannot capture: ", err)
	}
	defer g.Close()
	f, err := g.Grab(time.Second)
	if err != nil {
		t.Skip("cannot capture now: ", err)
	}
	if f == nil || f.W < ds[0].W || f.H < ds[0].H || len(f.Pix) < f.Stride*(f.H-1)+f.W*4 {
		t.Fatalf("bad frame %+v for %+v", f, ds[0])
	}
	tl := newTiler(f.W, f.H)
	start := time.Now()
	tl.update(f)
	diff := time.Since(start)
	t.Logf("displays %v, waits=%v, cursor %q, diff %v", ds, g.Waits(), p.Cursor(), diff)
	all := tl.below(0, 0)
	for l := 0; l <= lossless; l++ {
		start = time.Now()
		b, err := tl.encode(all, l)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("level %d: %d KB in %v", l, len(b)>>10, time.Since(start))
	}
	start = time.Now()
	n := 0
	for time.Since(start) < time.Second {
		if f, err := g.Grab(50 * time.Millisecond); err != nil {
			t.Fatal("second grab: ", err)
		} else if f != nil {
			n++
			tl.update(f)
		}
	}
	t.Logf("%d frames in 1 s", n)
}

func inputTestAllowed() bool { return os.Getenv("RDESK_INPUT_TEST") != "" }

// slowLink forwards a connection at a limited speed (bytes per second, shared
// setting that may change) towards the client, plus a fixed delay.
func slowLink(t *testing.T, target string, speed *atomic.Int64, delay time.Duration) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s, err := net.Dial("tcp", target)
		if err != nil {
			c.Close()
			return
		}
		go func() { io.Copy(s, c); s.Close() }()
		type chunk struct {
			b  []byte
			at time.Time
		}
		q := make(chan chunk, 4096)
		go func() {
			for k := range q {
				time.Sleep(time.Until(k.at.Add(delay)))
				c.Write(k.b)
			}
			c.Close()
		}()
		for {
			b := make([]byte, 16<<10)
			n, err := s.Read(b)
			if err != nil {
				close(q)
				return
			}
			time.Sleep(time.Duration(float64(n) / float64(speed.Load()) * float64(time.Second)))
			q <- chunk{b[:n], time.Now()}
		}
	}()
	return ln.Addr().String()
}

// On a slow link the picture gets coarser instead of late; when the link
// recovers, the quality returns step by step.
func TestAdaptsToSlowLink(t *testing.T) {
	scr := newFakeScreen(1280, 720)
	h := startTestHost(t, scr, nil)
	var speed atomic.Int64
	speed.Store(40e6)
	addr := slowLink(t, fmt.Sprintf("127.0.0.1:%d", h.Port()), &speed, 5*time.Millisecond)
	c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{User: "x", Auth: []ssh.AuthMethod{ssh.Password("rahasia-123")}, HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ch, rq, err := c.OpenChannel(ChannelType, nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(rq)
	var mu sync.Mutex
	level, ms := 0, 0
	conn := NewConn(ch)
	go func() {
		for {
			m, err := conn.Read()
			if err != nil {
				return
			}
			if m[0] == MsgFrame {
				mu.Lock()
				level, ms = int(m[9]), int(binary.BigEndian.Uint16(m[10:]))
				mu.Unlock()
				conn.Write(MsgAck, m[1:5])
			}
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go func() { // video-like noise on a quarter of the screen
		rnd := rand.New(rand.NewSource(1))
		for {
			select {
			case <-stop:
				return
			case <-time.After(33 * time.Millisecond):
			}
			scr.mu.Lock()
			for y := 0; y < 360; y += 2 {
				for x := 0; x < 640; x += 2 {
					v := byte(rnd.Intn(128) + 64)
					for i := 0; i < 4; i++ {
						p := ((y+i/2)*1280 + x + i%2) * 4
						scr.pix[p], scr.pix[p+1], scr.pix[p+2] = v, v, v
					}
				}
			}
			scr.mu.Unlock()
		}
	}()
	// Average quality and median response over a period.
	measure := func(d time.Duration) (float64, int) {
		var ls, n int
		var all []int
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			mu.Lock()
			ls, n, all = ls+level, n+1, append(all, ms)
			mu.Unlock()
		}
		slices.Sort(all)
		return float64(ls) / float64(n), all[len(all)/2]
	}
	time.Sleep(4 * time.Second)
	fast, fastMs := measure(time.Second)
	speed.Store(700e3) // about 6 Mbit/s
	time.Sleep(3 * time.Second)
	slow, slowMs := measure(2 * time.Second)
	speed.Store(40e6)
	time.Sleep(8 * time.Second)
	again, againMs := measure(time.Second)
	t.Logf("fast: level %.1f, %d ms; slow: level %.1f, %d ms; fast again: level %.1f, %d ms", fast, fastMs, slow, slowMs, again, againMs)
	if fast < 3 || slow > fast-2 || again <= slow+1 {
		t.Error("the quality does not follow the connection")
	}
	if slowMs > 700 {
		t.Errorf("response of %d ms on the slow link", slowMs)
	}
}

// sizeScreen can change its resolution to a few sizes.
type sizeScreen struct {
	*fakeScreen
	restored atomic.Int32
}

func (s *sizeScreen) set(w, h int) {
	s.mu.Lock()
	s.w, s.h, s.pix = w, h, make([]byte, w*h*4)
	s.mu.Unlock()
}

func (s *sizeScreen) Resize(d Display, w, h int) (func(), error) {
	if w != 1280 && w != 800 {
		return nil, errNoMode
	}
	s.set(w, h)
	return func() { s.restored.Add(1); s.set(d.W, d.H) }, nil
}

// The host takes over the size of the viewer's screen and gives it back.
func TestResolutionFollowsViewer(t *testing.T) {
	old := restoreAfter
	restoreAfter = 700 * time.Millisecond
	defer func() { restoreAfter = old }()
	scr := &sizeScreen{fakeScreen: newFakeScreen(1024, 768)}
	h := startTestHost(t, scr, nil)
	size := func(v *testViewer, w int) func() bool {
		return func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.img != nil && v.img.Rect.Dx() == w }
	}
	ask := func(v *testViewer, w, h int) {
		v.conn.Write(MsgScreen, []byte{byte(w >> 8), byte(w), byte(h >> 8), byte(h)})
	}
	v := connectViewer(t, h, 0)
	eventually(t, "own size", size(v, 1024))
	ask(v, 1280, 720)
	eventually(t, "viewer's size", size(v, 1280))
	v2 := connectViewer(t, h, 0)
	ask(v2, 800, 600)
	eventually(t, "second viewer", size(v2, 1280))
	time.Sleep(200 * time.Millisecond)
	if !size(v2, 1280)() {
		t.Error("the second viewer changed the resolution")
	}
	// Unsupported: back to the computer's own size.
	ask(v, 3000, 2000)
	eventually(t, "fallback", size(v, 1024))
	ask(v, 1280, 720)
	eventually(t, "again", size(v, 1280))

	// A short interruption keeps the size, a longer absence restores it.
	n := scr.restored.Load()
	drop := func() {
		h.mu.Lock()
		for c := range h.conns {
			c.Close()
		}
		h.mu.Unlock()
		eventually(t, "gone", func() bool { return len(h.Clients()) == 0 })
	}
	drop()
	v = connectViewer(t, h, 0)
	ask(v, 1280, 720)
	time.Sleep(restoreAfter + 300*time.Millisecond)
	if scr.restored.Load() != n || !size(v, 1280)() {
		t.Error("restored although the viewer came back")
	}
	drop()
	eventually(t, "restored", func() bool { ds, _ := scr.Displays(); return ds[0].W == 1024 })
	v = connectViewer(t, h, 0)
	ask(v, 800, 600)
	eventually(t, "third size", size(v, 800))
	h.Close()
	if ds, _ := scr.Displays(); ds[0].W != 1024 {
		t.Error("not restored when hosting stopped")
	}
}

// A viewer that reconnects may still show the notice of its previous session.
func TestNoticeClearedAfterReconnect(t *testing.T) {
	t.Parallel()
	scr := newFakeScreen(200, 100)
	scr.setErr(errors.New(NoticeBlocked))
	h := startTestHost(t, scr, nil)
	v := connectViewer(t, h, 0)
	eventually(t, "notice", func() bool { return v.msg(MsgNotice) == NoticeBlocked })
	h.mu.Lock()
	for c := range h.conns {
		c.Close()
	}
	h.mu.Unlock()
	scr.setErr(nil)
	v = connectViewer(t, h, 0)
	eventually(t, "picture and an empty notice", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		n, sent := v.msgs[MsgNotice]
		return v.n > 0 && sent && len(n) == 0
	})
}

// lockedClip refuses everything while the screen is locked.
type lockedClip struct {
	fakeClip
	locked atomic.Bool
}

func (c *lockedClip) Get() (string, error) {
	if c.locked.Load() {
		return "", errors.New("locked")
	}
	return c.fakeClip.Get()
}

func (c *lockedClip) Set(s string) error {
	if c.locked.Load() {
		return errors.New("locked")
	}
	return c.fakeClip.Set(s)
}

// Text copied before signing in must be there afterwards.
func TestClipboardWaitsForUnlock(t *testing.T) {
	host := &lockedClip{}
	host.locked.Store(true)
	h := startTestHost(t, newFakeScreen(200, 100), host)
	v := connectViewer(t, h, 0)
	v.conn.Write(MsgClipboard, []byte("disalin saat terkunci"))
	time.Sleep(500 * time.Millisecond)
	host.locked.Store(false)
	eventually(t, "text after unlocking", func() bool { s, _ := host.Get(); return s == "disalin saat terkunci" })
	time.Sleep(700 * time.Millisecond)
	if got := v.msg(MsgClipboard); got != "" {
		t.Errorf("sent back: %q", got)
	}
	host.Set("dari host")
	eventually(t, "copy on the host", func() bool { return v.msg(MsgClipboard) == "dari host" })
}

// busyClip is in use by another program for a while.
type busyClip struct {
	fakeClip
	busy atomic.Int32 // reads that still fail
}

func (c *busyClip) Get() (string, error) {
	if c.busy.Add(-1) >= 0 {
		return "", ErrClipboardBusy
	}
	return c.fakeClip.Get()
}

// A copy must not be lost because another program holds the clipboard.
func TestClipboardBusy(t *testing.T) {
	cb := &busyClip{}
	c := NewClipSync(cb, true)
	cb.Set("penting")
	cb.busy.Store(12)
	for range 12 {
		if _, ok := c.Poll(); ok {
			t.Fatal("read although busy")
		}
	}
	if s, ok := c.Poll(); !ok || s != "penting" {
		t.Fatalf("lost: %q %v", s, ok)
	}
}

// After a reconnect the other side may have lost the text.
func TestClipboardSentAgainAfterReconnect(t *testing.T) {
	cb := &fakeClip{}
	cb.Set("teks")
	c := NewClipSync(cb, false)
	if s, ok := c.Poll(); !ok || s != "teks" {
		t.Fatal("not sent")
	}
	if _, ok := c.Poll(); ok {
		t.Fatal("sent twice")
	}
	c.Reset()
	if s, ok := c.Poll(); !ok || s != "teks" {
		t.Fatal("not sent again")
	}
}

// Text goes out sharp at once, a photo at the asked level.
func TestTextWithoutLoss(t *testing.T) {
	tl := newTiler(256, 128)
	f := &Frame{W: 256, H: 128, Stride: 1024, Pix: make([]byte, 1024*128)}
	rnd := rand.New(rand.NewSource(1))
	for y := range 128 {
		for x := range 256 {
			c := byte(250)
			if x >= 128 {
				c = byte(rnd.Intn(256)) // photo
			} else if y%16 < 10 && rnd.Intn(8) == 0 {
				c = 20 // letters
			}
			p := y*1024 + x*4
			f.Pix[p], f.Pix[p+1], f.Pix[p+2] = c, c, c
		}
	}
	tl.update(f)
	if _, err := tl.encode(tl.below(0, 0), 2); err != nil {
		t.Fatal(err)
	}
	if want := []int8{6, 6, 2, 2, 6, 6, 2, 2}; !slices.Equal(tl.sent, want) || tl.complete() {
		t.Errorf("sent %v, want %v", tl.sent, want)
	}
	if n := len(tl.below(3, 0)); n != 4 {
		t.Errorf("%d tiles to sharpen", n)
	}
}
