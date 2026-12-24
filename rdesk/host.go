package rdesk

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"
)

// Client is a connected viewer.
type Client struct {
	ID    string `json:"id"`
	Addr  string `json:"addr"`
	Since int64  `json:"since"` // unix seconds
}

// Config of the host.
type Config struct {
	Name         string
	Port         int
	KeyPath      string // host key; created when missing
	PasswordHash []byte // bcrypt
	Clipboard    Clipboard
	Platform     Platform
	OnChange     func() // viewers came or went
	// Files prepares a file connection and returns what serves it. Default:
	// ServeFiles in this process.
	Files func() (func(io.ReadWriteCloser), error)
}

// Host lets other computers on the local network see and control this one.
type Host struct {
	cfg    Config
	signer ssh.Signer
	ln     net.Listener
	disco  net.PacketConn
	guard  guard
	slots  chan struct{} // connections that have not logged in yet
	res    *resolution

	mu      sync.Mutex
	closed  bool
	conns   map[*ssh.ServerConn]bool
	viewers map[string]*viewer
	nextID  int
}

type viewer struct {
	Client
	conn *ssh.ServerConn
	s    *session
}

// HashPassword prepares the access password for Config.
func HashPassword(pw string) ([]byte, error) {
	if len(pw) < 8 {
		return nil, errors.New("password too short")
	}
	return bcrypt.GenerateFromPassword([]byte(pw), 11) // fails above 72 bytes
}

// StartHost begins listening on all interfaces.
func StartHost(cfg Config) (*Host, error) {
	if len(cfg.PasswordHash) == 0 {
		return nil, errors.New("no password set")
	}
	signer, err := LoadHostKey(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		return nil, err
	}
	h := &Host{cfg: cfg, signer: signer, ln: ln, slots: make(chan struct{}, 16), res: newResolution(cfg.Platform),
		conns: map[*ssh.ServerConn]bool{}, viewers: map[string]*viewer{}}
	go h.serve()
	h.answerDiscovery() // optional: a busy UDP port only hides this computer
	return h, nil
}

// LoadHostKey reads the key that identifies this computer, or creates it.
func LoadHostKey(path string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return ssh.ParsePrivateKey(data)
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "Remote Terminal desktop host")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

func (h *Host) Port() int           { return h.ln.Addr().(*net.TCPAddr).Port }
func (h *Host) Fingerprint() string { return ssh.FingerprintSHA256(h.signer.PublicKey()) }

func (h *Host) Clients() []Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Client, 0, len(h.viewers))
	for _, v := range h.viewers {
		out = append(out, v.Client)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Kick ends a viewer's session, including its file connections: everything
// from the same address is closed.
func (h *Host) Kick(id string) {
	h.mu.Lock()
	v := h.viewers[id]
	var conns []*ssh.ServerConn
	if v != nil {
		for c := range h.conns {
			if ipOf(c.RemoteAddr()).Equal(ipOf(v.conn.RemoteAddr())) {
				conns = append(conns, c)
			}
		}
	}
	h.mu.Unlock()
	if v != nil {
		v.s.bye()
	}
	for _, c := range conns {
		c.Close()
	}
}

// bye tells the viewer not to reconnect. A viewer that does not read must not
// hold this up.
func (s *session) bye() {
	sent := make(chan struct{})
	go func() { s.conn.Write(MsgBye); close(sent) }()
	select {
	case <-sent:
		time.Sleep(100 * time.Millisecond)
	case <-time.After(500 * time.Millisecond):
	}
}

func (h *Host) Close() error {
	h.mu.Lock()
	h.closed = true
	var conns []*ssh.ServerConn
	var vs []*viewer
	for c := range h.conns {
		conns = append(conns, c)
	}
	for _, v := range h.viewers {
		vs = append(vs, v)
	}
	h.mu.Unlock()
	h.ln.Close()
	if h.disco != nil {
		h.disco.Close()
	}
	var wg sync.WaitGroup
	for _, v := range vs {
		wg.Add(1)
		go func() { defer wg.Done(); v.s.bye() }()
	}
	wg.Wait()
	for _, c := range conns {
		c.Close()
	}
	h.res.close()
	return nil
}

func (h *Host) serve() {
	for {
		nc, err := h.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if !isLAN(ipOf(nc.RemoteAddr())) {
			nc.Close()
			continue
		}
		select {
		case h.slots <- struct{}{}:
			go h.handle(nc)
		default:
			nc.Close()
		}
	}
}

func (h *Host) handle(nc net.Conn) {
	ip := ipOf(nc.RemoteAddr()).String()
	cfg := &ssh.ServerConfig{MaxAuthTries: 3, ServerVersion: "SSH-2.0-RemoteTerminalDesktop",
		// The user name does not matter: there is one access password.
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if !h.guard.allowed(ip) {
				return nil, errors.New("too many attempts")
			}
			err := bcrypt.CompareHashAndPassword(h.cfg.PasswordHash, pw)
			h.guard.result(ip, err == nil)
			return nil, err
		}}
	cfg.AddHostKey(h.signer)
	nc.SetDeadline(time.Now().Add(30 * time.Second))
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	<-h.slots
	if err != nil {
		nc.Close()
		return
	}
	nc.SetDeadline(time.Time{})
	defer conn.Close()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.conns[conn] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.conns, conn)
		h.mu.Unlock()
	}()
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		switch nch.ChannelType() {
		case ChannelType:
			if ch, rq, err := nch.Accept(); err == nil {
				go ssh.DiscardRequests(rq)
				go h.desktop(conn, ch)
			}
		case "session":
			if ch, rq, err := nch.Accept(); err == nil {
				go h.serveFiles(ch, rq)
			}
		default:
			nch.Reject(ssh.UnknownChannelType, "not supported")
		}
	}
}

func (h *Host) desktop(conn *ssh.ServerConn, ch ssh.Channel) {
	defer ch.Close()
	s := newSession(h.cfg.Name, h.cfg.Platform, NewConn(ch), h.cfg.Clipboard, h.res)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.nextID++
	id := fmt.Sprintf("v%04d", h.nextID)
	h.viewers[id] = &viewer{Client: Client{ID: id, Addr: ipOf(conn.RemoteAddr()).String(), Since: time.Now().Unix()}, conn: conn, s: s}
	h.mu.Unlock()
	h.changed()
	go func() { <-s.done; ch.Close() }() // unblocks run when the stream gave up
	s.run()
	h.res.leave(s)
	h.mu.Lock()
	delete(h.viewers, id)
	h.mu.Unlock()
	h.changed()
}

func (h *Host) changed() {
	if h.cfg.OnChange != nil {
		h.cfg.OnChange()
	}
}

// serveFiles answers the sftp subsystem. There is no shell or exec.
func (h *Host) serveFiles(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for r := range reqs {
		ok := r.Type == "subsystem" && len(r.Payload) > 4 && string(r.Payload[4:]) == "sftp"
		serve := ServeFiles
		if ok && h.cfg.Files != nil {
			var err error
			serve, err = h.cfg.Files()
			ok = err == nil
		}
		r.Reply(ok, nil)
		if !ok {
			continue
		}
		go ssh.DiscardRequests(reqs)
		serve(ch)
		return
	}
}

// ServeFiles gives access to this computer's files over SFTP, starting in the
// home folder, until rw is closed.
func ServeFiles(rw io.ReadWriteCloser) {
	opts := []sftp.ServerOption{sftp.WindowsRootEnumeratesDrives()}
	if home, err := os.UserHomeDir(); err == nil {
		opts = append(opts, sftp.WithServerWorkingDirectory(slashPath(home)))
	}
	if srv, err := sftp.NewServer(rw, opts...); err == nil {
		srv.Serve()
		srv.Close()
	}
}

func ipOf(a net.Addr) net.IP {
	switch v := a.(type) {
	case *net.TCPAddr:
		return v.IP
	case *net.UDPAddr:
		return v.IP
	}
	return nil
}

var cgnat = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)} // Tailscale, NetBird

// isLAN keeps the host closed to the internet, even with a forwarded port or a
// public address.
func isLAN(ip net.IP) bool {
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip))
}

// guard slows down password guessing: five wrong passwords block an address
// for a minute.
type guard struct {
	mu sync.Mutex
	m  map[string]*tries
}

type tries struct {
	n    int
	last time.Time
}

const (
	guardTries = 5
	guardBlock = time.Minute
)

func (g *guard) allowed(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.m[ip]
	return t == nil || t.n < guardTries || time.Since(t.last) > guardBlock
}

func (g *guard) result(ip string, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ok {
		delete(g.m, ip)
		return
	}
	if g.m == nil {
		g.m = map[string]*tries{}
	}
	for k, t := range g.m {
		if time.Since(t.last) > guardBlock {
			delete(g.m, k)
		}
	}
	if g.m[ip] == nil {
		g.m[ip] = &tries{}
	}
	g.m[ip].n++
	g.m[ip].last = time.Now()
}
