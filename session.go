package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Session states sent to the UI.
const (
	stateConnecting   = "connecting"
	stateConnected    = "connected"
	stateReconnecting = "reconnecting"
	stateExited       = "exited" // shell ended normally (user typed exit)
	stateError        = "error"  // gave up; user must reconnect manually
)

// The remote start-up script prints this marker (tty + shell pid) so we can
// later find which tmux client / process belongs to this terminal.
var (
	markerStart = []byte("\x1b]6973;")
	markerRe    = regexp.MustCompile(`^(/dev/[A-Za-z0-9/]+);([0-9]+)$`)
)

type SessionInfo struct {
	Cwd  string `json:"cwd"`
	Tmux string `json:"tmux"`
	// Cmd is the program in the foreground of this terminal: the shell itself
	// (bash, zsh, …) when idle, or e.g. "opencode", "vim", "htop".
	Cmd string `json:"cmd"`
}

type Session struct {
	app  *App
	ID   string
	prof Profile
	pw   string

	mu        sync.Mutex
	client    *ssh.Client
	shell     *ssh.Session
	stdin     io.WriteCloser
	writeMu   sync.Mutex // one stdin.Write at a time (see write)
	stopKA    chan struct{}
	cols      int
	rows      int
	state     string
	tty       string
	pid       string
	tmux      string // tmux session this terminal was last attached to
	mouseDone bool
	closed    bool
	closeCh   chan struct{}

	desk *desktop // remote desktop instead of a shell

	sftpMu    sync.Mutex
	sftpc     *sftp.Client
	localDone <-chan struct{}
}

func newSession(app *App, prof Profile, pw string, cols, rows int) *Session {
	return &Session{app: app, ID: newID(), prof: prof, pw: pw, cols: cols, rows: rows,
		state: stateConnecting, closeCh: make(chan struct{})}
}

func (s *Session) setState(state, msg string) {
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
	s.app.emit("s:"+s.ID, map[string]string{"state": state, "msg": msg})
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// startScript builds the command run on the server instead of a plain shell.
// attach: re-attach to this tmux session if it still exists (reconnect).
// create: attach-or-create this tmux session (profile setting, first connect).
// Either way the user ends in a normal login shell when tmux is gone or detached.
func startScript(attach, create string) string {
	var b strings.Builder
	b.WriteString(`printf '\033]6973;%s;%s\007' "$(tty)" "$$"; `)
	if attach != "" {
		t := shellQuote("=" + attach)
		fmt.Fprintf(&b, `if command -v tmux >/dev/null 2>&1 && tmux has-session -t %s 2>/dev/null; then tmux attach-session -t %s; fi; `, t, t)
	} else if create != "" {
		fmt.Fprintf(&b, `if command -v tmux >/dev/null 2>&1; then tmux new-session -A -s %s; fi; `, shellQuote(create))
	}
	b.WriteString(`exec "${SHELL:-/bin/sh}" -l`)
	return b.String()
}

// connect dials, opens a PTY and starts the shell. It replaces any previous connection.
func (s *Session) connect(script string) error {
	client, err := s.app.dial(s.prof, s.pw)
	if err != nil {
		return err
	}
	shell, err := client.NewSession()
	if err != nil {
		client.Close()
		return err
	}
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	s.mu.Unlock()
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 115200, ssh.TTY_OP_OSPEED: 115200}
	if err := shell.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		client.Close()
		return err
	}
	shell.Setenv("COLORTERM", "truecolor") // usually refused by sshd; harmless
	stdin, err := shell.StdinPipe()
	if err != nil {
		client.Close()
		return err
	}
	stdout, err := shell.StdoutPipe()
	if err != nil {
		client.Close()
		return err
	}
	stderr, _ := shell.StderrPipe()
	if err := shell.Start(script); err != nil {
		client.Close()
		return err
	}

	s.closeSFTP()
	stop := make(chan struct{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		client.Close()
		return errors.New("session closed")
	}
	s.client, s.shell, s.stdin, s.stopKA = client, shell, stdin, stop
	s.tty, s.pid, s.mouseDone = "", "", false
	s.mu.Unlock()

	go s.keepalive(client, stop)
	go s.pump(stdout, true)
	if stderr != nil {
		go s.pump(stderr, false)
	}
	return nil
}

// keepalive pings the server; if it stops answering, the connection is closed
// so the reconnect logic kicks in instead of hanging forever.
func (s *Session) keepalive(client *ssh.Client, stop chan struct{}) {
	iv := time.Duration(s.app.settings().KeepaliveSeconds) * time.Second
	if iv <= 0 {
		iv = 15 * time.Second
	}
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		res := make(chan error, 1)
		go func() {
			_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
			res <- err
		}()
		select {
		case err := <-res:
			if err != nil {
				client.Close()
				return
			}
		case <-time.After(2 * iv):
			client.Close()
			return
		case <-stop:
			return
		}
	}
}

// pump forwards terminal output to the UI. The first bytes are scanned for
// the tty/pid marker printed by startScript, which is removed from the stream.
func (s *Session) pump(r io.Reader, scan bool) {
	buf := make([]byte, 64*1024)
	var pending []byte
	started := time.Now()
	for {
		n, err := r.Read(buf)
		if n > 0 {
			data := buf[:n]
			if scan {
				pending = append(pending, data...)
				data = nil
				if i := bytes.Index(pending, markerStart); i >= 0 {
					if j := bytes.IndexByte(pending[i:], 0x07); j >= 0 {
						s.setMarker(string(pending[i+len(markerStart) : i+j]))
						data = append(pending[:i:i], pending[i+j+1:]...)
						pending, scan = nil, false
					}
				}
				if scan && (len(pending) > 8192 || time.Since(started) > 3*time.Second) {
					data, pending, scan = pending, nil, false
				}
			}
			if len(data) > 0 {
				s.app.emit("d:"+s.ID, base64.StdEncoding.EncodeToString(data))
			}
		}
		if err != nil {
			if len(pending) > 0 {
				s.app.emit("d:"+s.ID, base64.StdEncoding.EncodeToString(pending))
			}
			return
		}
	}
}

func (s *Session) setMarker(m string) {
	g := markerRe.FindStringSubmatch(strings.TrimSpace(m))
	if g == nil {
		return
	}
	s.mu.Lock()
	s.tty, s.pid = g[1], g[2]
	s.mu.Unlock()
	go func() { // learn tmux state soon after start
		time.Sleep(1500 * time.Millisecond)
		s.info()
	}()
}

// run waits for the shell to end and reconnects when the connection dropped.
func (s *Session) run() {
	go s.tracker()
	for {
		s.mu.Lock()
		shell, client, stop := s.shell, s.client, s.stopKA
		s.mu.Unlock()
		err := shell.Wait()
		close(stop)
		client.Close()
		if s.isClosed() {
			return
		}
		var exitErr *ssh.ExitError
		if err == nil || errors.As(err, &exitErr) {
			s.setState(stateExited, "")
			return
		}
		if !s.reconnectLoop() {
			return
		}
	}
}

func (s *Session) reconnectLoop() bool {
	delay := time.Second
	for attempt := 1; ; attempt++ {
		if s.isClosed() {
			return false
		}
		s.mu.Lock()
		tmux := s.tmux
		s.mu.Unlock()
		s.setState(stateReconnecting, fmt.Sprintf(L("Menyambung ulang… (percobaan %d)", "Reconnecting… (attempt %d)"), attempt))
		var err error
		if s.desk != nil {
			err = s.connectDesktop()
		} else {
			err = s.connect(startScript(tmux, ""))
		}
		if err == nil {
			s.setState(stateConnected, "")
			return true
		}
		if isAuthError(err) {
			s.setState(stateError, L("Autentikasi gagal: ", "Authentication failed: ")+err.Error())
			return false
		}
		select {
		case <-s.closeCh:
			return false
		case <-time.After(delay):
		}
		if delay < 10*time.Second {
			delay *= 2
		}
	}
}

// restart is used for a manual reconnect after the session ended or failed.
func (s *Session) restart(pw string) error {
	if s.ID == "local" {
		return localShellError()
	}
	s.setState(stateConnecting, "")
	s.mu.Lock()
	if pw != "" {
		s.pw = pw
	}
	tmux := s.tmux
	s.mu.Unlock()
	script := startScript(tmux, "")
	if tmux == "" {
		script = startScript("", s.prof.TmuxSession)
	}
	var err error
	if s.desk != nil {
		err = s.connectDesktop()
	} else {
		err = s.connect(script)
	}
	if err != nil {
		s.setState(stateError, err.Error())
		return err
	}
	s.setState(stateConnected, "")
	s.start()
	return nil
}

// start begins serving a connected session in the background.
func (s *Session) start() {
	if s.desk != nil {
		go s.runDesktop()
	} else {
		go s.run()
	}
}

// tracker refreshes tmux/cwd info periodically so a reconnect knows where to return.
func (s *Session) tracker() {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.closeCh:
			return
		case <-t.C:
			s.info()
		}
	}
}

func (s *Session) write(data []byte) {
	s.mu.Lock()
	stdin, state := s.stdin, s.state
	s.mu.Unlock()
	if stdin == nil || state != stateConnected {
		return // typing while disconnected is dropped on purpose
	}
	// Wails runs every frontend call in its own goroutine, and x/crypto/ssh
	// channel writes share one packet buffer, so concurrent writes (a fast
	// mouse-motion flood) overwrote each other's bytes and leaked mouse
	// reports as text ("35;96;40M…"). Serialize them.
	s.writeMu.Lock()
	stdin.Write(data)
	s.writeMu.Unlock()
}

func (s *Session) resize(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s.mu.Lock()
	s.cols, s.rows = cols, rows
	shell, state := s.shell, s.state
	s.mu.Unlock()
	if shell != nil && state == stateConnected {
		go shell.WindowChange(rows, cols)
	}
}

func (s *Session) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.closeCh != nil {
		close(s.closeCh)
	}
	client := s.client
	s.mu.Unlock()
	s.closeSFTP()
	if client != nil {
		client.Close()
	}
}

// runCmd executes a short command on a separate channel with a timeout.
func (s *Session) runCmd(cmd string, timeout time.Duration) (string, error) {
	s.mu.Lock()
	client, state := s.client, s.state
	s.mu.Unlock()
	if client == nil || state != stateConnected {
		return "", errors.New(L("tidak terhubung", "not connected"))
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	type result struct {
		out []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := sess.Output(cmd)
		ch <- result{out, err}
	}()
	select {
	case r := <-ch:
		return string(r.out), r.err
	case <-time.After(timeout):
		return "", errors.New("timeout")
	}
}

// info finds the current directory and tmux session of this terminal.
func (s *Session) info() (SessionInfo, error) {
	s.mu.Lock()
	tty, pid := s.tty, s.pid
	s.mu.Unlock()
	if pid == "" {
		return SessionInfo{}, errors.New(L("info belum tersedia", "info not available yet"))
	}
	cmd := `tmux list-clients -F '#{client_tty}|#{session_name}|#{pane_current_command}|#{pane_current_path}' 2>/dev/null; echo '@@'; readlink /proc/` + pid + `/cwd 2>/dev/null; echo '@@'; ps -o comm= --ppid ` + pid + ` 2>/dev/null | tail -n 1; ps -o comm= -p ` + pid + ` 2>/dev/null`
	out, err := s.runCmd(cmd, 8*time.Second)
	if err != nil && out == "" {
		return SessionInfo{}, err
	}
	var info SessionInfo
	parts := strings.SplitN(out, "@@", 3)
	for _, line := range strings.Split(parts[0], "\n") {
		f := strings.SplitN(strings.TrimSpace(line), "|", 4)
		if len(f) == 4 && f[0] == tty {
			info.Tmux, info.Cmd, info.Cwd = f[1], f[2], f[3]
		}
	}
	if info.Tmux == "" && len(parts) >= 2 {
		info.Cwd = strings.TrimSpace(parts[1])
		if len(parts) == 3 {
			// First word: foreground child of the shell if any, otherwise the shell itself.
			if f := strings.Fields(parts[2]); len(f) > 0 {
				info.Cmd = f[0]
			}
		}
	}
	s.mu.Lock()
	s.tmux = info.Tmux
	needMouse := info.Tmux != "" && !s.mouseDone && s.app.settings().TmuxMouse
	if needMouse {
		s.mouseDone = true
	}
	s.mu.Unlock()
	if needMouse {
		// Mouse mode lets the wheel scroll tmux history without holding Shift.
		s.runCmd(`tmux set -g mouse on`, 5*time.Second)
	}
	return info, nil
}

func (s *Session) getSFTP() (*sftp.Client, error) {
	if s.ID == "local" {
		return s.localSFTP()
	}
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.sftpc != nil {
		return s.sftpc, nil
	}
	s.mu.Lock()
	client, state := s.client, s.state
	s.mu.Unlock()
	if client == nil || state != stateConnected {
		return nil, errors.New(L("tidak terhubung", "not connected"))
	}
	if s.desk != nil {
		var err error
		if client, err = s.filesClient(); err != nil {
			return nil, err
		}
	}
	c, err := sftp.NewClient(client,
		sftp.UseConcurrentWrites(true),
		sftp.UseConcurrentReads(true),
		sftp.MaxConcurrentRequestsPerFile(64))
	if err != nil && s.desk != nil {
		client.Close()
		return nil, errors.New(L("File baru bisa dibuka setelah ada yang login di komputer itu.", "Files are available once someone has signed in on that computer."))
	}
	if err != nil {
		return nil, fmt.Errorf(L("SFTP tidak tersedia: %w", "SFTP not available: %w"), err)
	}
	s.sftpc = c
	return c, nil
}

func (s *Session) closeSFTP() {
	s.sftpMu.Lock()
	if s.ID == "local" {
		c := s.sftpc
		s.sftpc = nil
		s.sftpMu.Unlock()
		if c != nil {
			c.Close()
		}
		return
	}
	if s.sftpc != nil {
		s.sftpc.Close()
		s.sftpc = nil
	}
	if s.desk != nil {
		s.desk.mu.Lock()
		if s.desk.files != nil {
			s.desk.files.Close()
			s.desk.files = nil
		}
		s.desk.mu.Unlock()
	}
	s.sftpMu.Unlock()
}

// authError marks failures the user can fix by entering a (different) password or passphrase.
type authError struct{ msg string }

func (e *authError) Error() string { return e.msg }

func isAuthError(err error) bool {
	var ae *authError
	return err != nil && (errors.As(err, &ae) || strings.Contains(err.Error(), "unable to authenticate"))
}

// authMessage turns an auth failure into a message for the password prompt.
func authMessage(p Profile, err error) string {
	var ae *authError
	if errors.As(err, &ae) {
		return ae.msg
	}
	if p.Type == typeDesktop {
		return L("Password akses salah, atau terlalu banyak percobaan (tunggu 1 menit)", "Wrong access password, or too many attempts (wait 1 minute)")
	}
	if p.authType() == "key" {
		return L("Key ditolak server. Pastikan public key sudah ada di ~/.ssh/authorized_keys di server.", "The server rejected the key. Make sure the public key is in ~/.ssh/authorized_keys on the server.")
	}
	return L("Password salah atau ditolak server", "Wrong password or rejected by the server")
}

// dial opens an authenticated SSH connection.
func (a *App) dial(p Profile, pw string) (*ssh.Client, error) {
	return a.dialContext(context.Background(), p, pw)
}

func (a *App) dialContext(ctx context.Context, p Profile, pw string) (*ssh.Client, error) {
	addr := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	auths, err := authMethods(p, pw)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:              p.User,
		Auth:              auths,
		HostKeyCallback:   a.hostKeyCallback(ctx),
		HostKeyAlgorithms: a.knownHostAlgorithms(addr),
		Timeout:           15 * time.Second,
	}
	applyMAC(cfg, p.MAC)
	d := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// The handshake may wait on the user to accept a host key, so allow time for that.
	conn.SetDeadline(time.Now().Add(5 * time.Minute))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		stop()
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// runCombined runs a command on its own channel and returns stdout+stderr and the exit code.
func (s *Session) runCombined(cmd string, timeout time.Duration) (string, int, error) {
	s.mu.Lock()
	client, state := s.client, s.state
	s.mu.Unlock()
	if client == nil || state != stateConnected {
		return "", 0, errors.New(L("tidak terhubung", "not connected"))
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", 0, err
	}
	defer sess.Close()
	type result struct {
		out  []byte
		code int
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := sess.CombinedOutput(cmd)
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			ch <- result{out, ee.ExitStatus(), nil}
			return
		}
		ch <- result{out, 0, err}
	}()
	select {
	case r := <-ch:
		return string(r.out), r.code, r.err
	case <-time.After(timeout):
		sess.Signal(ssh.SIGTERM)
		return "", 0, fmt.Errorf(L("perintah masih berjalan setelah %s dan dihentikan", "command still running after %s and was stopped"), timeout)
	}
}
