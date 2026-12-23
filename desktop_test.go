package main

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-terminal/rdesk"

	"github.com/gorilla/websocket"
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
	if host.SetDesktopHost(true, "", port) == nil {
		t.Fatal("enabled without a password")
	}
	if host.SetDesktopHost(true, "pendek", port) == nil {
		t.Fatal("short password accepted")
	}
	if err := host.SetDesktopHost(true, "rahasia-123", port); err != nil {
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

	if err := host.SetDesktopHost(false, "", port); err != nil {
		t.Fatal(err)
	}
	if i := host.DesktopHostInfo(); i.Running || i.Enabled || !i.HasPassword {
		t.Errorf("still on: %+v", i)
	}
}
