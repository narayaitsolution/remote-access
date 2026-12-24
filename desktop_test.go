package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-terminal/rdesk"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// stillScreen is a small, unchanging screen that records input.
type stillScreen struct {
	mu   sync.Mutex
	keys []string
}

func (s *stillScreen) Displays() ([]rdesk.Display, error) {
	return []rdesk.Display{{W: 128, H: 96}}, nil
}
func (s *stillScreen) Open(int) (rdesk.Capturer, error)     { return s, nil }
func (s *stillScreen) Move(rdesk.Display, float64, float64) {}
func (s *stillScreen) Button(int, bool)                     {}
func (s *stillScreen) Wheel(float64, float64)               {}
func (s *stillScreen) Cursor() string                       { return "default" }
func (s *stillScreen) Attach() func()                       { return func() {} }
func (s *stillScreen) Waits() bool                          { return false }
func (s *stillScreen) Close()                               {}
func (s *stillScreen) Grab(time.Duration) (*rdesk.Frame, error) {
	return &rdesk.Frame{W: 128, H: 96, Stride: 512, Pix: make([]byte, 512*96)}, nil
}
func (s *stillScreen) Key(c string, down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if down {
		s.keys = append(s.keys, c)
	}
}

func desktopTestApp(t *testing.T) *App {
	a := NewApp()
	a.dir = t.TempDir()
	a.cfgPath = filepath.Join(a.dir, configFileName)
	a.cfg = defaultConfig()
	return a
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// Only the check itself is tested: never call remove on a drive.
func TestIsDriveRoot(t *testing.T) {
	for p, want := range map[string]bool{"/C:": true, "/c:/": true, "D:": true, "/": false, "/C:/Users": false, "/tmp": false, "/ab": false} {
		if isDriveRoot(p) != want {
			t.Errorf("isDriveRoot(%q) != %v", p, want)
		}
	}
}

// One app controls another: login, picture, input, files, reconnect, kick.
func TestRemoteDesktop(t *testing.T) {
	scr := &stillScreen{}
	host := desktopTestApp(t)
	host.host.plat = scr
	port := freePort(t)
	if host.SetDesktopHost(true, "", port, false) == nil {
		t.Fatal("enabled without a password")
	}
	if host.SetDesktopHost(true, "pendek", port, false) == nil {
		t.Fatal("short password accepted")
	}
	if err := host.SetDesktopHost(true, "rahasia-123", port, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.shutdown(nil) })
	cfg, _ := os.ReadFile(host.cfgPath)
	if !strings.Contains(string(cfg), "$2a$") || strings.Contains(string(cfg), "rahasia-123") {
		t.Fatal("password not stored as a hash")
	}

	view := desktopTestApp(t)
	t.Cleanup(func() { view.shutdown(nil) })
	var mu sync.Mutex
	states := []string{""}
	fingerprint := ""
	view.emitHook = func(name string, data any) {
		if p, ok := data.(hostKeyPrompt); ok {
			mu.Lock()
			fingerprint = p.Fingerprint
			mu.Unlock()
			go view.HostKeyAnswer(p.ReqID, true)
		}
		if m, ok := data.(map[string]string); ok && strings.HasPrefix(name, "s:") {
			mu.Lock()
			states = append(states, m["state"])
			mu.Unlock()
		}
	}
	last := func() string { mu.Lock(); defer mu.Unlock(); return states[len(states)-1] }
	p, err := view.SaveProfile(ProfileInput{Type: "desktop", Host: "127.0.0.1", Port: port})
	if err != nil || p.Type != "desktop" || p.User == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := view.Connect(p.ID, "salah-salah", false, 80, 24); err == nil || !strings.HasPrefix(err.Error(), "auth:") {
		t.Fatalf("wrong password: %v", err)
	}
	id, err := view.Connect(p.ID, "rahasia-123", false, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if fp := host.DesktopHostInfo().Fingerprint; fp != fingerprint {
		t.Errorf("asked about %s, host shows %s", fingerprint, fp)
	}

	url, err := view.DesktopEndpoint(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := websocket.DefaultDialer.Dial(url[:strings.LastIndex(url, "/")]+"/wrong", nil); err == nil {
		t.Error("wrong token accepted")
	}
	ws, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	frames := 0
	var wmu sync.Mutex
	send := func(b []byte) { wmu.Lock(); defer wmu.Unlock(); ws.WriteMessage(websocket.BinaryMessage, b) }
	go func() {
		for {
			_, m, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if m[0] == rdesk.MsgHello {
				var hello rdesk.Hello
				if json.Unmarshal(m[1:], &hello) != nil || len(hello.Displays) != 1 {
					t.Errorf("hello %s", m[1:])
				}
			}
			if m[0] == rdesk.MsgFrame {
				if w := binary.BigEndian.Uint16(m[5:]); w != 128 {
					t.Errorf("frame width %d", w)
				}
				mu.Lock()
				frames++
				mu.Unlock()
				send(append([]byte{rdesk.MsgAck}, m[1:5]...))
			}
		}
	}()
	count := func() int { mu.Lock(); defer mu.Unlock(); return frames }
	waitFor(t, "picture", func() bool { return count() > 0 })
	send(append([]byte{rdesk.MsgInput}, `{"t":"k","c":"KeyA","d":true}`...))
	send([]byte{rdesk.MsgHello, 1}) // not a viewer message: ignored
	waitFor(t, "key", func() bool {
		scr.mu.Lock()
		defer scr.mu.Unlock()
		return len(scr.keys) == 1 && scr.keys[0] == "KeyA"
	})

	// Files, in both directions, with the functions the sidebar uses.
	src := filepath.Join(t.TempDir(), "dokumen kecil.txt")
	os.WriteFile(src, []byte("halo"), 0o600)
	remote, local := t.TempDir(), t.TempDir()
	rdir := filepath.ToSlash(remote)
	if !strings.HasPrefix(rdir, "/") {
		rdir = "/" + rdir
	}
	if err := view.Upload(id, []string{src}, rdir); err != nil {
		t.Fatal(err)
	}
	view.busyXf.Wait()
	l, err := view.ListDir(id, rdir)
	if err != nil || len(l.Entries) != 1 || l.Entries[0].Name != "dokumen kecil.txt" {
		t.Fatalf("listing %+v %v", l, err)
	}
	s, _ := view.session(id)
	view.download(s, []string{l.Path + "/dokumen kecil.txt"}, local)
	view.busyXf.Wait()
	if b, _ := os.ReadFile(filepath.Join(local, "dokumen kecil.txt")); string(b) != "halo" {
		t.Errorf("downloaded %q", b)
	}
	if home, err := view.ListDir(id, ""); err != nil || home.Path == "" {
		t.Errorf("start folder %+v %v", home.Path, err)
	}

	// The network drops: the picture comes back by itself, files too.
	before := count()
	s.mu.Lock()
	s.client.Close()
	s.mu.Unlock()
	waitFor(t, "reconnect", func() bool { return last() == stateConnected && count() > before })
	if _, err := view.ListDir(id, rdir); err != nil {
		t.Errorf("files after reconnect: %v", err)
	}

	// Disconnected by the host: no reconnect by itself, but by hand works.
	waitFor(t, "one client", func() bool { return len(host.DesktopHostInfo().Clients) == 1 })
	host.KickDesktopClient(host.DesktopHostInfo().Clients[0].ID)
	waitFor(t, "end", func() bool { return last() == stateExited })
	if err := view.Reconnect(id, ""); err != nil {
		t.Errorf("reconnect by hand: %v", err)
	}
	waitFor(t, "connected again", func() bool { return last() == stateConnected && len(host.DesktopHostInfo().Clients) == 1 })

	if err := host.SetDesktopHost(false, "", port, false); err != nil {
		t.Fatal(err)
	}
	if i := host.DesktopHostInfo(); i.Running || i.Enabled || !i.HasPassword {
		t.Errorf("still on: %+v", i)
	}
}

// fakeService stands in for the Windows service.
type fakeService struct {
	setup     *serviceSetup
	info      serviceInfo
	installs  int
	fail      error
	kicked    string
	portInUse func() bool // checked while installing
	busy      bool
}

func (f *fakeService) Installed() bool            { return f.setup != nil }
func (f *fakeService) Info() (serviceInfo, error) { return f.info, nil }
func (f *fakeService) Kick(id string) error       { f.kicked = id; return nil }
func (f *fakeService) PublicNetwork() bool        { return false }
func (f *fakeService) Uninstall() error {
	if f.fail == nil {
		f.setup = nil
	}
	return f.fail
}
func (f *fakeService) Install(s serviceSetup) error {
	f.installs++
	f.busy = f.busy || f.portInUse()
	if f.fail == nil {
		f.setup = &s
		f.info = serviceInfo{Version: appVersion, Build: buildID(), Running: true, Port: s.Port, Clients: []rdesk.Client{{ID: "v1"}}}
	}
	return f.fail
}

// Hosting moves between the app and the service, and a refused administrator
// prompt changes nothing.
func TestLoginScreenSwitch(t *testing.T) {
	a := desktopTestApp(t)
	t.Cleanup(func() { a.shutdown(nil) })
	port := freePort(t)
	svc := &fakeService{portInUse: func() bool {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			ln.Close()
		}
		return err != nil
	}}
	a.host.plat, a.host.svc = &stillScreen{}, svc
	check := func(what string, err error, inApp, inService bool) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		i := a.DesktopHostInfo()
		if (a.host.h != nil) != inApp || svc.Installed() != inService || i.LoginScreen != inService || i.Running != (inApp || inService) {
			t.Fatalf("%s: app %v, service %v, %+v", what, a.host.h != nil, svc.Installed(), i)
		}
	}
	check("app", a.SetDesktopHost(true, "rahasia-123", port, false), true, false)
	fp := a.DesktopHostInfo().Fingerprint

	svc.fail = errors.New("refused")
	if a.SetDesktopHost(true, "", port, true) == nil {
		t.Fatal("refused install not reported")
	}
	check("refused", nil, true, false)
	if a.cfg.Desktop.LoginScreen {
		t.Fatal("refused install saved")
	}
	svc.fail = nil
	check("service", a.SetDesktopHost(true, "", port, true), false, true)
	key, err := rdesk.LoadHostKey(svc.setup.KeyPath)
	if err != nil || ssh.FingerprintSHA256(key.PublicKey()) != fp || svc.setup.Hash != a.cfg.Desktop.PasswordHash || svc.busy {
		t.Fatalf("setup %+v, busy %v, %v", svc.setup, svc.busy, err)
	}
	n := svc.installs
	check("unchanged", a.SetDesktopHost(true, "", port, true), false, true)
	if svc.installs != n {
		t.Fatal("asked for administrator rights without a change")
	}
	svc.info.Build = "other" // same version, other program file
	if a.DesktopHostInfo().ServiceOld != appVersion {
		t.Fatal("old service not reported")
	}
	check("update", a.SetDesktopHost(true, "", port, true), false, true)
	if svc.installs != n+1 {
		t.Fatal("old service not replaced")
	}
	a.startHostAtLaunch() // must leave the port to the service
	check("launch", nil, false, true)
	a.KickDesktopClient("v1")
	if svc.kicked != "v1" {
		t.Fatal("not kicked")
	}
	svc.fail = errors.New("refused")
	if a.SetDesktopHost(false, "", port, false) == nil {
		t.Fatal("refused removal not reported")
	}
	check("removal refused", nil, false, true)
	svc.fail = nil
	check("back", a.SetDesktopHost(true, "", port, false), true, false)
	check("off", a.SetDesktopHost(false, "", port, false), false, false)
}

type memClip struct {
	mu  sync.Mutex
	s   string
	seq uint32
}

func (c *memClip) Get() (string, error) { c.mu.Lock(); defer c.mu.Unlock(); return c.s, nil }
func (c *memClip) Seq() uint32          { c.mu.Lock(); defer c.mu.Unlock(); return c.seq }
func (c *memClip) Set(s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.s, c.seq = s, c.seq+1
	return nil
}

// Copy and paste through two whole apps.
func TestRemoteDesktopClipboard(t *testing.T) {
	hc, vc := &memClip{s: "lama di host", seq: 5}, &memClip{s: "sebelum terhubung", seq: 9}
	host, view := desktopTestApp(t), desktopTestApp(t)
	host.host.plat, host.clipHook, view.clipHook = &stillScreen{}, hc, vc
	t.Cleanup(func() { view.shutdown(nil); host.shutdown(nil) })
	port := freePort(t)
	if err := host.SetDesktopHost(true, "rahasia-123", port, false); err != nil {
		t.Fatal(err)
	}
	view.emitHook = func(_ string, data any) {
		if p, ok := data.(hostKeyPrompt); ok {
			go view.HostKeyAnswer(p.ReqID, true)
		}
	}
	p, err := view.SaveProfile(ProfileInput{Type: "desktop", Host: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	id, err := view.Connect(p.ID, "rahasia-123", false, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if err := view.DesktopEvents(id); err != nil {
		t.Fatal(err)
	}
	has := func(c *memClip, want string) func() bool { return func() bool { s, _ := c.Get(); return s == want } }
	waitFor(t, "text copied before connecting", has(hc, "sebelum terhubung"))
	for i := range 3 {
		vc.Set(fmt.Sprint("dari master ", i))
		waitFor(t, "master to remote", has(hc, fmt.Sprint("dari master ", i)))
		hc.Set(fmt.Sprint("dari remote ", i))
		waitFor(t, "remote to master", has(vc, fmt.Sprint("dari remote ", i)))
	}
	// Copied and pasted at once: the text must be there before the key.
	vc.Set("cepat")
	view.DesktopSend(id, base64.StdEncoding.EncodeToString(append([]byte{rdesk.MsgInput}, `{"t":"k","c":"KeyV","d":true}`...)))
	waitFor(t, "quick paste", has(hc, "cepat"))
}
