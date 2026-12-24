package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"remote-terminal/rdesk"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

// The test program can play every role of the service.
func TestMain(m *testing.M) {
	if runDeskMode(os.Args[1:]) {
		return
	}
	os.Exit(m.Run())
}

type fakeHelper struct {
	done chan struct{}
	bye  *bool
	once sync.Once
}

func (f *fakeHelper) Done() <-chan struct{} { return f.done }
func (f *fakeHelper) Stop(bye bool)         { *f.bye = bye; f.end() }
func (f *fakeHelper) end()                  { f.once.Do(func() { close(f.done) }) }

// One helper at a time, in the session on the screen, started again when it
// ends or the session changes.
func TestSupervise(t *testing.T) {
	var mu sync.Mutex
	session, bye := uint32(noSession), true
	starts := make(chan uint32, 10)
	var cur *fakeHelper
	quit, done := make(chan bool, 1), make(chan struct{})
	go func() {
		defer close(done)
		supervise(func() uint32 { mu.Lock(); defer mu.Unlock(); return session },
			func(s uint32) (helperProc, error) {
				mu.Lock()
				defer mu.Unlock()
				if cur != nil {
					select {
					case <-cur.done:
					default:
						t.Error("two helpers")
					}
				}
				cur = &fakeHelper{done: make(chan struct{}), bye: &bye}
				starts <- s
				return cur, nil
			}, quit)
	}()
	expect := func(what string, want uint32) {
		t.Helper()
		select {
		case s := <-starts:
			if s != want {
				t.Fatalf("%s: session %d", what, s)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no helper", what)
		}
	}
	set := func(s uint32) { mu.Lock(); session = s; mu.Unlock() }
	set(1)
	expect("first", 1)
	mu.Lock()
	cur.end()
	mu.Unlock()
	expect("after a crash", 1)
	set(2)
	expect("other user", 2)
	if bye {
		t.Error("viewers told to stay away on a session change")
	}
	quit <- true
	<-done
	if !bye || len(starts) != 0 {
		t.Error("not stopped properly")
	}
}

func TestServicePipe(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\RemoteTerminalTest%d`, os.Getpid())
	if _, err := askPipe(name, pipeRequest{}); err == nil {
		t.Fatal("answer without a service")
	}
	kicked := make(chan string, 1)
	go servePipe(name, func() serviceInfo { return serviceInfo{Version: "x", Running: true, Desktop: rdesk.InputDesktop()} }, func(id string) { kicked <- id })
	waitFor(t, "pipe", func() bool {
		i, err := askPipe(name, pipeRequest{})
		return err == nil && i.Version == "x" && i.Running
	})
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := askPipe(name, pipeRequest{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := askPipe(name, pipeRequest{Kick: "v7"}); err != nil || <-kicked != "v7" {
		t.Fatal("kick", err)
	}
}

func TestInstallErrors(t *testing.T) {
	if exitError(uint32(exitCode(nil))) != nil {
		t.Fatal("success is an error")
	}
	err := exitError(uint32(exitCode(stepError{2, &os.PathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED}})))
	if !errors.Is(err.(stepError).err, windows.ERROR_ACCESS_DENIED) || !strings.HasPrefix(err.Error(), "copy program") {
		t.Fatal(err)
	}
	if exitError(uint32(exitCode(errors.New("other")))) == nil {
		t.Fatal("error lost")
	}
}

type rwPipe struct {
	io.Reader
	io.WriteCloser
}

// Files come from a separate process that ends with the connection.
func TestFilesProcess(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.Command(exe, modeFiles)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	serve, err := startFiles(cmd)
	if err != nil {
		t.Fatal(err)
	}
	r1, w1 := io.Pipe()
	r2, w2 := io.Pipe()
	ended := make(chan struct{})
	go func() { serve(rwPipe{r1, w2}); close(ended) }()
	c, err := sftp.NewClientPipe(r2, w1)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if wd, err := c.Getwd(); err != nil || !strings.EqualFold(strings.TrimPrefix(wd, "/"), filepath.ToSlash(home)) {
		t.Fatalf("%q %v", wd, err)
	}
	w1.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("process still running")
	}
}

// viewer is a bare client that draws what it gets.
type testViewer struct {
	mu      sync.Mutex
	img     *image.RGBA
	frames  int
	notices []string
	clip    string
	conn    *rdesk.Conn
	ssh     *ssh.Client
}

func viewService(t *testing.T, port int, pw string) *testViewer {
	c, err := ssh.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &ssh.ClientConfig{User: "x", Auth: []ssh.AuthMethod{ssh.Password(pw)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ch, rq, err := c.OpenChannel(rdesk.ChannelType, nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(rq)
	v := &testViewer{conn: rdesk.NewConn(ch), ssh: c}
	go func() {
		for {
			m, err := v.conn.Read()
			if err != nil {
				return
			}
			v.mu.Lock()
			switch m[0] {
			case rdesk.MsgClipboard:
				v.clip = string(m[1:])
			case rdesk.MsgNotice:
				v.notices = append(v.notices, string(m[1:]))
			case rdesk.MsgFrame:
				v.draw(m)
				v.conn.Write(rdesk.MsgAck, m[1:5])
			}
			v.mu.Unlock()
		}
	}()
	return v
}

func (v *testViewer) draw(m []byte) {
	u16 := func(p int) int { return int(binary.BigEndian.Uint16(m[p:])) }
	full := image.Rect(0, 0, u16(5), u16(7))
	if v.img == nil || v.img.Rect != full {
		v.img = image.NewRGBA(full)
	}
	v.frames++
	for p, i := 14, u16(12); i > 0; i-- {
		r := image.Rect(u16(p), u16(p+2), u16(p)+u16(p+4), u16(p+2)+u16(p+6))
		n := int(binary.BigEndian.Uint32(m[p+8:]))
		if part, _, err := image.Decode(bytes.NewReader(m[p+12 : p+12+n])); err == nil {
			sx, sy := max(r.Dx()/max(part.Bounds().Dx(), 1), 1), max(r.Dy()/max(part.Bounds().Dy(), 1), 1)
			if sx == 1 && sy == 1 {
				draw.Draw(v.img, r, part, part.Bounds().Min, draw.Src)
			} else {
				for y := 0; y < r.Dy(); y++ {
					for x := 0; x < r.Dx(); x++ {
						v.img.Set(r.Min.X+x, r.Min.Y+y, part.At(min(x/sx, part.Bounds().Dx()-1), min(y/sy, part.Bounds().Dy()-1)))
					}
				}
			}
		}
		p += 12 + n
	}
}

// save writes the picture and returns how many different colours it has.
func (v *testViewer) save(t *testing.T, name string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.img == nil {
		return 0
	}
	colours := map[uint32]bool{}
	for i := 0; i+3 < len(v.img.Pix); i += 4 {
		colours[binary.LittleEndian.Uint32(v.img.Pix[i:])] = true
	}
	if dir := os.Getenv("RDESK_SHOTS"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, name+".png")); err == nil {
			png.Encode(f, v.img)
			f.Close()
		}
	}
	return len(colours)
}

// The real service: installs it on this computer, so only where that is
// wanted (the build server). Needs administrator rights.
func TestLoginScreenService(t *testing.T) {
	if os.Getenv("RDESK_SERVICE_TEST") == "" {
		t.Skip("RDESK_SERVICE_TEST not set")
	}
	const pw = "rahasia-123"
	hash, _ := rdesk.HashPassword(pw)
	port := freePort(t)
	keyPath := filepath.Join(t.TempDir(), "key")
	key, err := rdesk.LoadHostKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	s := winLoginService{}
	setup := serviceSetup{Port: port, Hash: string(hash), KeyPath: keyPath}
	removed := false
	t.Cleanup(func() {
		if b, err := os.ReadFile(svcLogPath()); err == nil {
			t.Logf("service.log:\n%s", b)
		}
		if !removed {
			uninstallHere()
		}
	})
	if err := installHere(setup); err != nil {
		t.Fatal(err)
	}
	running := func() bool { i, err := s.Info(); return err == nil && i.Running }
	slow(t, "service", running)
	i, _ := s.Info()
	t.Logf("%+v, public network %v", i, s.PublicNetwork())
	if !s.Installed() || i.Fingerprint != ssh.FingerprintSHA256(key.PublicKey()) || i.Version != appVersion {
		t.Fatal("wrong state")
	}

	// Files as the signed-in user, not as SYSTEM.
	v := viewService(t, port, pw)
	if fc, err := sftp.NewClient(v.ssh); err != nil {
		t.Errorf("files: %v", err)
	} else {
		wd, _ := fc.Getwd()
		t.Log("files start in", wd)
		if !strings.Contains(wd, "/Users/") || strings.Contains(strings.ToLower(wd), "systemprofile") {
			t.Error("files are not the user's")
		}
		if _, err := fc.ReadDir("/" + filepath.ToSlash(filepath.Dir(svcConfig()))); err == nil {
			t.Log("note: this user is an administrator without UAC and can read the service's settings")
		}
		fc.Close()
	}
	slow(t, "desktop picture", func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.frames > 0 })
	time.Sleep(2 * time.Second)
	t.Log("colours on the desktop:", v.save(t, "1-desktop"))

	// Text between the service (SYSTEM) and a program of the signed-in user.
	user := rdesk.NewClipboard()
	v.conn.Write(rdesk.MsgClipboard, []byte("dari penampil\nbaris dua"))
	slow(t, "clipboard to the user", func() bool { s, _ := user.Get(); return s == "dari penampil\r\nbaris dua" })
	if err := user.Set("dari pengguna é"); err != nil {
		t.Fatal(err)
	}
	slow(t, "clipboard to the viewer", func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.clip == "dari pengguna é" })

	// The resolution of the viewer's screen, where this computer has such a mode.
	size := func() image.Point { v.mu.Lock(); defer v.mu.Unlock(); return v.img.Rect.Max }
	before, changed := size(), false
	for _, r := range []image.Point{{X: 1280, Y: 720}, {X: 1280, Y: 1024}, {X: 1152, Y: 864}, {X: 800, Y: 600}} {
		if r == before {
			continue
		}
		v.conn.Write(rdesk.MsgScreen, []byte{byte(r.X >> 8), byte(r.X), byte(r.Y >> 8), byte(r.Y)})
		time.Sleep(3 * time.Second)
		t.Logf("resolution %v: asked %v, got %v", before, r, size())
		if size() == r {
			changed = true
			break
		}
	}
	if !changed {
		t.Error("no resolution could be set")
	}

	// Lock the screen from inside the session, as Win+L does.
	lockScreen(t)
	slow(t, "lock screen in front", func() bool { i, _ := s.Info(); return i.Desktop == "Winlogon" })
	v.mu.Lock()
	n := v.frames
	v.mu.Unlock()
	press := func(code string) {
		for _, d := range []bool{true, false} {
			b, _ := json.Marshal(rdesk.Input{T: "k", Code: code, Down: d})
			v.conn.Write(rdesk.MsgInput, b)
			time.Sleep(50 * time.Millisecond)
		}
	}
	time.Sleep(3 * time.Second)
	t.Log("colours on the lock screen:", v.save(t, "2-locked"))
	locked := v.picture()
	press("Space") // from the lock picture to the password box
	time.Sleep(3 * time.Second)
	v.save(t, "3-password-box")
	box := v.picture()
	if differs(locked, box) < 1000 {
		t.Error("the lock screen did not react to a key")
	}
	press("KeyA")
	press("KeyB")
	press("KeyC")
	time.Sleep(2 * time.Second)
	got := v.save(t, "4-typed")
	if n := differs(box, v.picture()); n == 0 {
		t.Error("typing changed nothing")
	} else {
		t.Log("pixels changed by typing:", n)
	}
	v.mu.Lock()
	t.Logf("frames after locking: %d, notices %q, colours %d", v.frames-n, v.notices, got)
	if v.frames <= n || got < 10 {
		t.Error("the lock screen is not shown")
	}
	if len(v.notices) > 0 && v.notices[len(v.notices)-1] != "" {
		t.Error("still showing a notice")
	}
	v.mu.Unlock()

	// The resolution goes back after the viewer left.
	v.ssh.Close()
	time.Sleep(12 * time.Second)
	v = viewService(t, port, pw)
	slow(t, "picture again", func() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.img != nil })
	if size() != before {
		t.Errorf("resolution is %v afterwards, was %v", size(), before)
	}

	// Installing over a running service, with another port.
	setup.Port = freePort(t)
	if err := installHere(setup); err != nil {
		t.Fatal("again: ", err)
	}
	slow(t, "service again", func() bool { i, err := s.Info(); return err == nil && i.Running && i.Port == setup.Port })
	if err := uninstallHere(); err != nil {
		t.Fatal(err)
	}
	removed = true
	if _, err := os.Stat(filepath.Dir(svcExe())); s.Installed() || err == nil {
		t.Error("something is left behind")
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", setup.Port), time.Second); err == nil {
		c.Close()
		t.Error("still listening")
	}
}

func (v *testViewer) picture() []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	return bytes.Clone(v.img.Pix)
}

// differs counts clearly different pixels; compression alone changes little.
func differs(a, b []byte) (n int) {
	if len(a) != len(b) {
		return max(len(a), len(b))
	}
	for i := 0; i < len(a); i += 4 {
		if d := int(a[i+1]) - int(b[i+1]); d > 40 || d < -40 {
			n++
		}
	}
	return n
}

func slow(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timeout: ", what)
}

func lockScreen(t *testing.T) {
	if ok, _, err := windows.NewLazySystemDLL("user32.dll").NewProc("LockWorkStation").Call(); ok == 0 {
		t.Fatalf("lock: %v", err)
	}
}
