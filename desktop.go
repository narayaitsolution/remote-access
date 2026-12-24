package main

// Remote desktop: the viewer side (a Session without a shell) and the switch
// that lets other computers control this one. The protocol, screen capture and
// input live in the rdesk package.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"remote-terminal/rdesk"

	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
)

const desktopKeyFile = "desktop_host_key"

// DesktopConfig is the [desktop] section of config.toml.
type DesktopConfig struct {
	Enabled      bool   `toml:"enabled"`
	Port         int    `toml:"port"`
	PasswordHash string `toml:"password_hash,omitempty"` // bcrypt
	LoginScreen  bool   `toml:"login_screen,omitempty"`  // hosted by the Windows service
}

// clipboard is the clipboard of this computer, through Wails on every system.
type clipboard struct{ a *App }

func (c clipboard) Get() (string, error) { return runtime.ClipboardGetText(c.a.ctx) }
func (c clipboard) Set(s string) error {
	if goruntime.GOOS == "windows" {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return runtime.ClipboardSetText(c.a.ctx, s)
}
func (c clipboard) Seq() uint32 { return rdesk.ClipboardSeq() }

func (a *App) clipboard() rdesk.Clipboard {
	if a.ctx == nil { // tests
		return a.clipHook
	}
	return clipboard{a}
}

// ---------- viewer ----------

// desktop is the remote desktop part of a Session.
type desktop struct {
	token string // secret part of the UI's WebSocket address
	clip  *rdesk.ClipSync

	mu    sync.Mutex
	conn  *rdesk.Conn
	ui    func([]byte) error
	ready chan struct{} // closed once the UI listens
	files *ssh.Client   // separate connection for SFTP
}

func newDesktop(cb rdesk.Clipboard) *desktop {
	return &desktop{token: newID() + newID() + newID(), clip: rdesk.NewClipSync(cb, false), ready: make(chan struct{})}
}

func (d *desktop) attach(ui func([]byte) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ui == nil {
		close(d.ready)
	}
	d.ui = ui
}

func (d *desktop) current() (*rdesk.Conn, func([]byte) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.conn, d.ui
}

// connectDesktop dials the host and opens the desktop channel.
func (s *Session) connectDesktop() error {
	client, err := s.app.dial(s.prof, s.pw)
	if err != nil {
		return err
	}
	ch, reqs, err := client.OpenChannel(rdesk.ChannelType, nil)
	if err != nil {
		client.Close()
		return errors.New(L("komputer itu bukan host Remote Desktop dari Remote Terminal", "that computer is not a Remote Terminal remote desktop host"))
	}
	go ssh.DiscardRequests(reqs)
	s.closeSFTP()
	stop := make(chan struct{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		client.Close()
		return errors.New("session closed")
	}
	s.client, s.stopKA = client, stop
	s.mu.Unlock()
	s.desk.mu.Lock()
	s.desk.conn = rdesk.NewConn(ch)
	s.desk.clip.Reset()
	s.desk.mu.Unlock()
	go s.keepalive(client, stop)
	return nil
}

// runDesktop passes messages between host and UI, and reconnects when needed.
func (s *Session) runDesktop() {
	go s.desktopClipboard()
	for {
		bye := s.pumpDesktop()
		s.mu.Lock()
		client, stop := s.client, s.stopKA
		s.mu.Unlock()
		close(stop)
		client.Close()
		if s.isClosed() {
			return
		}
		if bye {
			s.setState(stateExited, "")
			return
		}
		if !s.reconnectLoop() {
			return
		}
	}
}

func (s *Session) pumpDesktop() (bye bool) {
	select {
	case <-s.desk.ready:
	case <-s.closeCh:
		return false
	}
	conn, _ := s.desk.current()
	for {
		msg, err := conn.Read()
		if err != nil {
			return false
		}
		switch msg[0] {
		case rdesk.MsgBye:
			return true
		case rdesk.MsgClipboard:
			s.desk.clip.Apply(string(msg[1:]))
		default:
			if _, ui := s.desk.current(); ui != nil {
				ui(msg)
			}
		}
	}
}

// fromUI forwards a message of the desktop view to the host.
func (s *Session) fromUI(msg []byte) {
	if len(msg) == 0 || msg[0] < rdesk.MsgAck || msg[0] > rdesk.MsgScreen {
		return
	}
	// Before a paste, make sure the host has what was copied here just now.
	if msg[0] == rdesk.MsgInput && (bytes.Contains(msg, []byte(`"KeyV"`)) || bytes.Contains(msg, []byte(`"Insert"`))) {
		s.sendClipboard()
	}
	if conn, _ := s.desk.current(); conn != nil {
		conn.Write(msg[0], msg[1:])
	}
}

func (s *Session) sendClipboard() {
	if text, ok := s.desk.clip.Poll(); ok {
		if conn, _ := s.desk.current(); conn != nil {
			conn.Write(rdesk.MsgClipboard, []byte(text))
		}
	}
}

func (s *Session) desktopClipboard() {
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		on := s.state == stateConnected
		s.mu.Unlock()
		if on {
			s.sendClipboard()
		}
		select {
		case <-s.closeCh:
			return
		case <-t.C:
		}
	}
}

// filesClient opens the separate connection used for file transfers.
func (s *Session) filesClient() (*ssh.Client, error) {
	c, err := s.app.dial(s.prof, s.pw)
	if err != nil {
		return nil, err
	}
	s.desk.mu.Lock()
	s.desk.files = c
	s.desk.mu.Unlock()
	go func() { // forget it when it drops, so the next use dials again
		c.Wait()
		s.desk.mu.Lock()
		same := s.desk.files == c
		s.desk.mu.Unlock()
		if same {
			s.closeSFTP()
		}
	}()
	return c, nil
}

// uiServer is a WebSocket server on 127.0.0.1 for the desktop views: frames
// reach the UI as binary data instead of as text events.
type uiServer struct {
	once sync.Once
	addr string
	err  error
}

func (a *App) startUIServer() (string, error) {
	u := &a.uiSrv
	u.once.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			u.err = err
			return
		}
		u.addr = ln.Addr().String()
		// The random token in the path is the access check.
		up := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 256 << 10, CheckOrigin: func(*http.Request) bool { return true }}
		srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s := a.desktopByToken(strings.TrimPrefix(r.URL.Path, "/desktop/"))
			if s == nil {
				http.NotFound(w, r)
				return
			}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			ws.SetReadLimit(1 << 20)
			var mu sync.Mutex
			s.desk.attach(func(b []byte) error {
				mu.Lock()
				defer mu.Unlock()
				return ws.WriteMessage(websocket.BinaryMessage, b)
			})
			for {
				_, msg, err := ws.ReadMessage()
				if err != nil {
					return
				}
				s.fromUI(msg)
			}
		})}
		go srv.Serve(ln)
	})
	return u.addr, u.err
}

func (a *App) desktopByToken(token string) *Session {
	a.sessMu.Lock()
	defer a.sessMu.Unlock()
	for _, s := range a.sessions {
		if s.desk != nil && s.desk.token == token {
			return s
		}
	}
	return nil
}

func (a *App) desktopSession(id string) (*Session, error) {
	s, err := a.session(id)
	if err == nil && s.desk == nil {
		err = errors.New("not a desktop session")
	}
	return s, err
}

// DesktopEndpoint returns the WebSocket address for a desktop view.
func (a *App) DesktopEndpoint(id string) (string, error) {
	s, err := a.desktopSession(id)
	if err != nil {
		return "", err
	}
	addr, err := a.startUIServer()
	return "ws://" + addr + "/desktop/" + s.desk.token, err
}

// DesktopEvents is the fallback when the WebSocket cannot be used: messages
// arrive base64-encoded as "k:<id>" events, answers go through DesktopSend.
func (a *App) DesktopEvents(id string) error {
	s, err := a.desktopSession(id)
	if err != nil {
		return err
	}
	s.desk.attach(func(b []byte) error {
		a.emit("k:"+s.ID, base64.StdEncoding.EncodeToString(b))
		return nil
	})
	return nil
}

func (a *App) DesktopSend(id, b64 string) {
	if s, err := a.desktopSession(id); err == nil {
		if b, err := base64.StdEncoding.DecodeString(b64); err == nil {
			s.fromUI(b)
		}
	}
}

// FindDesktops searches the local network for computers that can be controlled.
func (a *App) FindDesktops() ([]rdesk.Found, error) { return rdesk.Discover(1200 * time.Millisecond) }

// ---------- host ----------

// DesktopHost is the state of "allow remote desktop to this computer".
type DesktopHost struct {
	Enabled     bool           `json:"enabled"`
	Running     bool           `json:"running"`
	Error       string         `json:"error"`
	Name        string         `json:"name"`
	Port        int            `json:"port"`
	HasPassword bool           `json:"hasPassword"`
	Addrs       []string       `json:"addrs"`
	Fingerprint string         `json:"fingerprint"`
	Clients     []rdesk.Client `json:"clients"`
	OS          string         `json:"os"`
	// Windows: the service that also shows the sign-in screen.
	LoginSupported bool   `json:"loginSupported"`
	LoginScreen    bool   `json:"loginScreen"`   // installed
	ServiceOld     string `json:"serviceOld"`    // its version, when not this app's
	PublicNetwork  bool   `json:"publicNetwork"` // blocked by the firewall there
}

type hostState struct {
	mu   sync.Mutex // held while starting or stopping
	h    *rdesk.Host
	err  string
	plat rdesk.Platform
	svc  loginService // nil = not available on this system
	seen string       // last state of the service, to notice changes
}

func (a *App) DesktopHostInfo() DesktopHost {
	a.cfgMu.Lock()
	c := a.cfg.Desktop
	a.cfgMu.Unlock()
	a.host.mu.Lock()
	defer a.host.mu.Unlock()
	name, _ := os.Hostname()
	out := DesktopHost{Enabled: c.Enabled, Running: a.host.h != nil, Error: a.host.err, Name: name, Port: c.port(),
		HasPassword: c.PasswordHash != "", Addrs: rdesk.LocalAddrs(), Clients: []rdesk.Client{}, OS: goruntime.GOOS}
	if a.host.h != nil {
		out.Fingerprint, out.Clients = a.host.h.Fingerprint(), a.host.h.Clients()
	}
	if s := a.host.svc; s != nil {
		out.LoginSupported = true
		if a.host.h == nil && s.Installed() {
			out.LoginScreen, out.Enabled, out.PublicNetwork = true, true, s.PublicNetwork()
			i, err := s.Info()
			if err != nil {
				out.Error = L("Service Remote Desktop di komputer ini tidak menjawab. Klik Terapkan untuk memasangnya ulang.",
					"The Remote Desktop service on this computer does not answer. Press Apply to install it again.")
				out.ServiceOld = "?"
				return out
			}
			out.Running, out.Error, out.Port, out.Fingerprint = i.Running, i.Error, i.Port, i.Fingerprint
			if i.Clients != nil {
				out.Clients = i.Clients
			}
			if i.Build != buildID() {
				out.ServiceOld = i.Version
			}
		}
	}
	return out
}

func (c DesktopConfig) port() int {
	if c.Port <= 0 || c.Port > 65535 {
		return rdesk.DefaultPort
	}
	return c.Port
}

// SetDesktopHost turns access to this computer on or off. An empty password
// keeps the current one. A change disconnects whoever is connected. With
// loginScreen the Windows service does the hosting; installing, changing and
// removing it asks for administrator approval.
func (a *App) SetDesktopHost(enabled bool, password string, port int, loginScreen bool) error {
	a.cfgMu.Lock()
	c := a.cfg.Desktop
	a.cfgMu.Unlock()
	old := c
	c.Enabled, c.Port, c.LoginScreen = enabled, port, enabled && loginScreen
	c.Port = c.port()
	if password != "" {
		if len(password) < 8 || len(password) > 72 {
			return errors.New(L("password harus 8 sampai 72 karakter", "the password must be 8 to 72 characters"))
		}
		h, err := rdesk.HashPassword(password)
		if err != nil {
			return err
		}
		c.PasswordHash = string(h)
	}
	if enabled && c.PasswordHash == "" {
		return errors.New(L("isi password akses dulu", "enter an access password first"))
	}
	a.host.mu.Lock()
	defer a.host.mu.Unlock()
	if err := a.applyHostLocked(old, c); err != nil {
		return err
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	a.cfg.Desktop = c
	return saveConfig(a.cfgPath, a.cfg)
}

// applyHostLocked starts or stops hosting, in the app or in the service.
func (a *App) applyHostLocked(old, c DesktopConfig) error {
	s := a.host.svc
	installed := s != nil && s.Installed()
	if !c.LoginScreen {
		if installed {
			if err := s.Uninstall(); err != nil {
				return err
			}
		}
		a.stopHostLocked()
		if c.Enabled {
			return a.startHostLocked(c)
		}
		return nil
	}
	if s == nil {
		return errors.New(L("layar login hanya bisa di-remote di Windows", "the sign-in screen can only be shared on Windows"))
	}
	if installed && old == c {
		if i, err := s.Info(); err == nil && i.Running && i.Build == buildID() && i.Port == c.port() {
			return nil
		}
	}
	was := a.host.h != nil
	a.stopHostLocked() // the service needs the port
	// Create the key now, so the service gets the same one as the app.
	key := filepath.Join(a.dir, desktopKeyFile)
	_, err := rdesk.LoadHostKey(key)
	if err == nil {
		err = s.Install(serviceSetup{Port: c.port(), Hash: c.PasswordHash, KeyPath: key})
	}
	if err != nil {
		if was && !s.Installed() {
			a.startHostLocked(old)
		}
		return err
	}
	var i serviceInfo
	for try := 0; try < 50; try++ {
		if i, err = s.Info(); err == nil && i.Running {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err == nil && i.Error != "" {
		err = errors.New(i.Error)
	}
	return fmt.Errorf(L("service terpasang tetapi belum berjalan: %v", "the service is installed but not running yet: %v"), err)
}

// watchService reports changes in the service (viewers came or went) to the UI.
func (a *App) watchService() {
	for range time.Tick(2 * time.Second) {
		a.host.mu.Lock()
		now := ""
		if a.host.svc.Installed() {
			i, err := a.host.svc.Info()
			i.Desktop = ""
			b, _ := json.Marshal(i)
			now = fmt.Sprint(string(b), err)
		}
		changed := now != a.host.seen
		a.host.seen = now
		a.host.mu.Unlock()
		if changed {
			a.emit("deskhost", nil)
		}
	}
}

func (a *App) KickDesktopClient(id string) {
	a.host.mu.Lock()
	h := a.host.h
	if s := a.host.svc; h == nil && s != nil && s.Installed() {
		s.Kick(id)
	}
	a.host.mu.Unlock()
	if h != nil {
		h.Kick(id)
	}
}

func (a *App) startHostLocked(c DesktopConfig) error {
	if a.host.plat == nil {
		a.host.plat = rdesk.NewPlatform()
	}
	name, _ := os.Hostname()
	h, err := rdesk.StartHost(rdesk.Config{Name: name, Port: c.port(), KeyPath: filepath.Join(a.dir, desktopKeyFile),
		PasswordHash: []byte(c.PasswordHash), Clipboard: a.clipboard(), Platform: a.host.plat,
		OnChange: func() { a.emit("deskhost", nil) }})
	if err != nil {
		a.host.err = fmt.Sprintf(L("Remote Desktop tidak bisa dimulai di port %d: %v", "Remote Desktop could not start on port %d: %v"), c.port(), err)
		return errors.New(a.host.err)
	}
	a.host.h, a.host.err = h, ""
	return nil
}

func (a *App) stopHostLocked() {
	if a.host.h != nil {
		a.host.h.Close()
		a.host.h = nil
	}
	a.host.err = ""
}

// startHostAtLaunch retries for a while: after "reopen the app" the previous
// instance may still hold the port.
func (a *App) startHostAtLaunch() {
	for try := 0; try < 10; try++ {
		a.cfgMu.Lock()
		c := a.cfg.Desktop
		a.cfgMu.Unlock()
		if !c.Enabled || c.PasswordHash == "" {
			return
		}
		a.host.mu.Lock()
		if a.host.h != nil || a.host.svc != nil && a.host.svc.Installed() { // the service hosts
			a.host.mu.Unlock()
			return
		}
		err := a.startHostLocked(c)
		a.host.mu.Unlock()
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	a.emit("deskhost", nil)
}
