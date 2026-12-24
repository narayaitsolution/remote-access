package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"remote-terminal/rdesk"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// How the parts fit together:
//
//	service (SYSTEM, session 0)   keeps one helper running in the session on the screen
//	└ helper (SYSTEM, that session)   the remote desktop host: network, screen, input
//	  └ files (the signed-in user)    SFTP, one per file connection
//
// Everything runs from a copy in Program Files, which ordinary users cannot
// change; the settings next to it can only be read by administrators.

const (
	svcName  = "RemoteTerminalDesktop"
	svcTitle = "Remote Terminal - Remote Desktop"
	svcRule  = "Remote Terminal Remote Desktop"
	svcPipe  = `\\.\pipe\RemoteTerminalDesktop`

	modeService   = "--desk-service"
	modeHelper    = "--desk-helper"
	modeFiles     = "--desk-files"
	modeInstall   = "--desk-install"
	modeUninstall = "--desk-uninstall"
)

// runDeskMode handles the command lines above; false = start the app.
func runDeskMode(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case modeService:
		if err := svc.Run(svcName, deskService{}); err != nil {
			svcLog("service: %v", err)
		}
	case modeHelper:
		runHelper()
	case modeFiles:
		rdesk.ServeFiles(stdio{})
	case modeInstall:
		var s serviceSetup
		b, err := base64.StdEncoding.DecodeString(strings.Join(args[1:], ""))
		if err == nil {
			err = json.Unmarshal(b, &s)
		}
		if err == nil {
			err = installHere(s)
		}
		os.Exit(exitCode(err))
	case modeUninstall:
		os.Exit(exitCode(uninstallHere()))
	default:
		return false
	}
	return true
}

type stdio struct{}

func (stdio) Read(b []byte) (int, error)  { return os.Stdin.Read(b) }
func (stdio) Write(b []byte) (int, error) { return os.Stdout.Write(b) }
func (stdio) Close() error                { return os.Stdin.Close() }

// ---------- places ----------

// svcDir asks Windows instead of the environment, which the user controls.
func svcDir() (string, error) {
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return filepath.Join(pf, "Remote Terminal Service"), err
}

func svcFile(name ...string) string {
	dir, _ := svcDir()
	return filepath.Join(append([]string{dir}, name...)...)
}

func svcExe() string     { return svcFile("RemoteTerminal.exe") }
func svcConfig() string  { return svcFile("data", "config.json") }
func svcKey() string     { return svcFile("data", "host_key") }
func svcLogPath() string { return svcFile("data", "service.log") }

func svcLog(format string, args ...any) {
	if st, err := os.Stat(svcLogPath()); err == nil && st.Size() > 1<<20 {
		os.Remove(svcLogPath())
	}
	f, err := os.OpenFile(svcLogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\r\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// ---------- service ----------

type deskService struct{}

func (deskService) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	quit, done := make(chan bool, 1), make(chan struct{})
	go func() {
		defer close(done)
		supervise(windows.WTSGetActiveConsoleSessionId, startHelper, quit)
	}()
	svcLog("service %s started", appVersion)
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for r := range req {
		switch r.Cmd {
		case svc.Interrogate:
			status <- r.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending, WaitHint: 8000}
			quit <- r.Cmd == svc.Stop // after a restart of the computer, viewers may return
			<-done
			svcLog("service stopped")
			return false, 0
		}
	}
	return false, 0
}

const noSession = 0xFFFFFFFF

// helperProc is the running host.
type helperProc interface {
	Done() <-chan struct{}
	Stop(bye bool) // bye tells the viewers not to reconnect; returns when it ended
}

// supervise keeps one helper in the session that is on the screen. Signing out
// and switching users change that session.
func supervise(console func() uint32, start func(uint32) (helperProc, error), quit <-chan bool) {
	var h helperProc
	var in uint32
	last := ""
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		now := console()
		if h != nil {
			select {
			case <-h.Done():
				svcLog("helper in session %d ended", in)
				h = nil
			default:
				if now != in {
					h.Stop(false)
					h = nil
				}
			}
		}
		if h == nil && now != noSession {
			p, err := start(now)
			if err == nil {
				h, in, last = p, now, ""
				svcLog("helper started in session %d", now)
			} else if err.Error() != last {
				last = err.Error()
				svcLog("helper in session %d: %v", now, err)
			}
		}
		select {
		case bye := <-quit:
			if h != nil {
				h.Stop(bye)
			}
			return
		case <-tick.C:
		}
	}
}

type helper struct {
	proc  windows.Handle
	stdin *os.File
	done  chan struct{}
}

func (h *helper) Done() <-chan struct{} { return h.done }

func (h *helper) Stop(bye bool) {
	if bye {
		h.stdin.Write([]byte("q"))
	}
	h.stdin.Close()
	select {
	case <-h.done:
	case <-time.After(4 * time.Second):
		windows.TerminateProcess(h.proc, 1)
		<-h.done
	}
}

// startHelper runs the host as SYSTEM in the given session. The pipe to its
// standard input is also its lifeline: it ends when the service does.
func startHelper(session uint32) (helperProc, error) {
	var own, tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &own); err != nil {
		return nil, err
	}
	defer own.Close()
	const maximumAllowed = 0x02000000
	if err := windows.DuplicateTokenEx(own, maximumAllowed, nil, windows.SecurityImpersonation, windows.TokenPrimary, &tok); err != nil {
		return nil, err
	}
	defer tok.Close()
	if err := windows.SetTokenInformation(tok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&session)), 4); err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	exe := svcExe()
	exe16, _ := windows.UTF16PtrFromString(exe)
	cmd16, _ := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, modeHelper}))
	dir16, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	desk16, _ := windows.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfo{Desktop: desk16, Flags: windows.STARTF_USESTDHANDLES, StdInput: windows.Handle(r.Fd())}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	// Only the reading end may be inherited.
	syscall.ForkLock.Lock()
	windows.SetHandleInformation(si.StdInput, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	err = windows.CreateProcessAsUser(tok, exe16, cmd16, nil, nil, true, createNoWindow, nil, dir16, &si, &pi)
	windows.SetHandleInformation(si.StdInput, windows.HANDLE_FLAG_INHERIT, 0)
	syscall.ForkLock.Unlock()
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("start: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	h := &helper{proc: pi.Process, stdin: w, done: make(chan struct{})}
	go func() {
		windows.WaitForSingleObject(h.proc, windows.INFINITE)
		close(h.done)
	}()
	return h, nil
}

// ---------- helper ----------

type hostStatus struct {
	mu   sync.Mutex
	h    *rdesk.Host
	port int
	err  string
}

func (s *hostStatus) info() serviceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := serviceInfo{Version: appVersion, Build: buildID(), Running: s.h != nil, Error: s.err, Port: s.port, Clients: []rdesk.Client{}, Desktop: rdesk.InputDesktop()}
	if s.h != nil {
		i.Fingerprint, i.Clients = s.h.Fingerprint(), s.h.Clients()
	}
	return i
}

func runHelper() {
	buildID()
	var st hostStatus
	go func() {
		b := make([]byte, 1)
		if n, _ := os.Stdin.Read(b); n == 1 && b[0] == 'q' {
			st.mu.Lock()
			if st.h != nil {
				st.h.Close()
			}
		}
		os.Exit(0)
	}()
	go servePipe(svcPipe, st.info, func(id string) {
		st.mu.Lock()
		h := st.h
		st.mu.Unlock()
		if h != nil {
			h.Kick(id)
		}
	})
	name, _ := os.Hostname()
	last := ""
	for {
		var c serviceSetup
		b, err := os.ReadFile(svcConfig())
		if err == nil {
			err = json.Unmarshal(b, &c)
		}
		if err == nil {
			var h *rdesk.Host
			h, err = rdesk.StartHost(rdesk.Config{Name: name, Port: c.Port, KeyPath: svcKey(), PasswordHash: []byte(c.Hash),
				Clipboard: &svcClipboard{Clipboard: rdesk.NewClipboard()}, Platform: rdesk.NewServicePlatform(), Files: userFiles})
			st.mu.Lock()
			st.h, st.port, st.err = h, c.Port, ""
			if err != nil {
				st.h, st.err = nil, err.Error()
			}
			st.mu.Unlock()
			if err == nil {
				select {} // until the service closes the pipe
			}
		}
		if err.Error() != last {
			last = err.Error()
			svcLog("host: %v", err)
		}
		time.Sleep(2 * time.Second) // e.g. the port is still in use
	}
}

// svcClipboard leaves the clipboard alone while the sign-in screen or an
// administrator prompt is in front; what arrives then waits. Problems are
// logged, never the text.
type svcClipboard struct {
	rdesk.Clipboard
	mu   sync.Mutex
	last string
}

func (c *svcClipboard) Get() (string, error) {
	if rdesk.InputDesktop() != "Default" {
		return "", rdesk.ErrClipboardBusy
	}
	s, err := c.Clipboard.Get()
	if errors.Is(err, rdesk.ErrClipboardBusy) {
		c.log("read: %v, used by %s", err, rdesk.ClipboardUser())
	} else if err == nil {
		c.log("read: ok")
	}
	return s, err // other errors are normal: pictures and files are not text
}

func (c *svcClipboard) Set(s string) error {
	if rdesk.InputDesktop() != "Default" {
		return rdesk.ErrClipboardBusy
	}
	err := c.Clipboard.Set(s)
	if err != nil {
		c.log("write: %v, used by %s", err, rdesk.ClipboardUser())
	} else {
		c.log("write: ok")
	}
	return err
}

func (c *svcClipboard) log(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := fmt.Sprintf(format, args...); m != c.last {
		c.last = m
		svcLog("clipboard %s", m)
	}
}

// nativeClipboard is used by the app too: it can tell "busy" from "no text".
func nativeClipboard() rdesk.Clipboard { return rdesk.NewClipboard() }

// userFiles serves files as the signed-in user. SYSTEM could read and change
// everything, and on the sign-in screen there is no user yet: no files then.
func userFiles() (func(io.ReadWriteCloser), error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return nil, err
	}
	var tok windows.Token
	if err := windows.WTSQueryUserToken(session, &tok); err != nil {
		return nil, err
	}
	defer tok.Close()
	env, err := tok.Environ(false)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, modeFiles)
	cmd.Env, cmd.Dir = env, filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(tok), HideWindow: true, CreationFlags: createNoWindow}
	return startFiles(cmd)
}

func startFiles(cmd *exec.Cmd) (func(io.ReadWriteCloser), error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		svcLog("files: %v", err)
		return nil, err
	}
	return func(rw io.ReadWriteCloser) {
		go func() {
			io.Copy(in, rw)
			in.Close() // the viewer left: the child ends too
		}()
		io.Copy(rw, out)
		rw.Close()
		cmd.Wait()
	}, nil
}

// ---------- pipe between app and helper ----------

type pipeRequest struct {
	Kick string `json:"kick,omitempty"`
}

const pipeRights = 0x12019b // read and write, without the right to serve the pipe

// servePipe answers with the state. People at this computer may use it; it
// gives no access to settings.
func servePipe(name string, info func() serviceInfo, kick func(string)) {
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;OW)(A;;0x%x;;;IU)", pipeRights))
	if err != nil {
		svcLog("pipe: %v", err)
		return
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name16, _ := windows.UTF16PtrFromString(name)
	first := uint32(windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	for {
		p, err := windows.CreateNamedPipe(name16, windows.PIPE_ACCESS_DUPLEX|first,
			windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 8, 64<<10, 4<<10, 0, &sa)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		first = 0
		if err := windows.ConnectNamedPipe(p, nil); err != nil && err != windows.ERROR_PIPE_CONNECTED {
			windows.CloseHandle(p)
			continue
		}
		go func() {
			f := os.NewFile(uintptr(p), name)
			defer f.Close()
			line, err := bufio.NewReader(io.LimitReader(f, 4<<10)).ReadBytes('\n')
			var q pipeRequest
			if err != nil || json.Unmarshal(line, &q) != nil {
				return
			}
			if q.Kick != "" {
				kick(q.Kick)
			}
			b, _ := json.Marshal(info())
			f.Write(append(b, '\n'))
			windows.FlushFileBuffers(p) // until the app has read it
		}()
	}
}

func askPipe(name string, q pipeRequest) (serviceInfo, error) {
	type answer struct {
		i   serviceInfo
		err error
	}
	c := make(chan answer, 1)
	go func() {
		var a answer
		defer func() { c <- a }()
		name16, _ := windows.UTF16PtrFromString(name)
		var h windows.Handle
		for try := 0; ; try++ {
			// SECURITY_IDENTIFICATION: whoever serves this pipe cannot act as this user.
			const sqos = 0x00100000 | 0x00010000
			h, a.err = windows.CreateFile(name16, windows.FILE_READ_DATA|windows.FILE_WRITE_DATA|windows.SYNCHRONIZE, 0, nil, windows.OPEN_EXISTING, sqos, 0)
			if a.err == nil {
				break
			}
			if a.err != windows.ERROR_PIPE_BUSY && !(a.err == windows.ERROR_FILE_NOT_FOUND && try < 3) || try > 20 {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		f := os.NewFile(uintptr(h), name)
		defer f.Close()
		b, _ := json.Marshal(q)
		if _, a.err = f.Write(append(b, '\n')); a.err != nil {
			return
		}
		var line []byte
		if line, a.err = bufio.NewReader(io.LimitReader(f, 64<<10)).ReadBytes('\n'); a.err == nil {
			a.err = json.Unmarshal(line, &a.i)
		}
	}()
	select {
	case a := <-c:
		return a.i, a.err
	case <-time.After(3 * time.Second):
		return serviceInfo{}, errors.New("timeout")
	}
}

// ---------- the app's side ----------

type winLoginService struct{}

func newLoginService() loginService { return winLoginService{} }

// Installed needs no administrator rights.
func (winLoginService) Installed() bool {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	name, _ := windows.UTF16PtrFromString(svcName)
	s, err := windows.OpenService(m, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	windows.CloseServiceHandle(s)
	return true
}

func (winLoginService) Info() (serviceInfo, error) { return askPipe(svcPipe, pipeRequest{}) }

func (winLoginService) Kick(id string) error {
	_, err := askPipe(svcPipe, pipeRequest{Kick: id})
	return err
}

func (winLoginService) Install(s serviceSetup) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return elevated(modeInstall + " " + base64.StdEncoding.EncodeToString(b))
}

func (winLoginService) Uninstall() error { return elevated(modeUninstall) }

// PublicNetwork: the service's firewall rule covers private and domain networks.
func (winLoginService) PublicNetwork() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err == nil {
		defer ole.CoUninitialize()
	}
	u, err := oleutil.CreateObject("HNetCfg.FwPolicy2")
	if err != nil {
		return false
	}
	defer u.Release()
	d, err := u.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return false
	}
	defer d.Release()
	v, err := oleutil.GetProperty(d, "CurrentProfileTypes")
	if err != nil {
		return false
	}
	defer v.Clear()
	const public = 4
	return v.Val&public != 0
}

type shellExecuteInfo struct {
	size, mask              uint32
	hwnd                    uintptr
	verb, file, params, dir *uint16
	show                    int32
	inst, idList            uintptr
	class                   *uint16
	hkeyClass               uintptr
	hotKey                  uint32
	icon                    uintptr
	process                 windows.Handle
}

// elevated runs this program again as administrator (Windows asks the user)
// and waits for it.
func elevated(params string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err == nil {
		defer ole.CoUninitialize()
	}
	const noCloseProcess, noAsync = 0x40, 0x100
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	args, _ := windows.UTF16PtrFromString(params)
	ei := shellExecuteInfo{mask: noCloseProcess | noAsync, hwnd: uintptr(windows.GetForegroundWindow()), verb: verb, file: file, params: args}
	ei.size = uint32(unsafe.Sizeof(ei))
	if ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&ei))); ok == 0 {
		if err == windows.ERROR_CANCELLED {
			return errors.New(L("izin administrator tidak diberikan, jadi tidak ada yang diubah", "administrator permission was not given, so nothing was changed"))
		}
		return err
	}
	if ei.process == 0 {
		return errors.New("no process")
	}
	defer windows.CloseHandle(ei.process)
	if r, _ := windows.WaitForSingleObject(ei.process, 120_000); r != windows.WAIT_OBJECT_0 {
		return errors.New("timeout")
	}
	var code uint32
	if err := windows.GetExitCodeProcess(ei.process, &code); err != nil {
		return err
	}
	return exitError(code)
}

// ---------- administrator: install and remove ----------

// The elevated process reports through its exit code: the step that failed and
// the Windows error.
type stepError struct {
	step int
	err  error
}

func (e stepError) Error() string { return fmt.Sprintf("%s: %v", stepNames[e.step], e.err) }

func (e stepError) Unwrap() error { return e.err }

var stepNames = []string{"setup", "stop service", "copy program", "save settings", "create service", "firewall", "start service", "remove files"}

const stepSize = 100_000

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	step, no := 0, 1
	var se stepError
	if errors.As(err, &se) {
		step = se.step
	}
	var en syscall.Errno
	if errors.As(err, &en) && en > 0 && en < stepSize {
		no = int(en)
	}
	return step*stepSize + no
}

func exitError(code uint32) error {
	if code == 0 {
		return nil
	}
	step, no := int(code/stepSize), code%stepSize
	if step >= len(stepNames) {
		return fmt.Errorf("exit code %d", code)
	}
	if no <= 1 {
		return fmt.Errorf(L("gagal pada langkah: %s", "failed at: %s"), stepNames[step])
	}
	return stepError{step, syscall.Errno(no)}
}

func installHere(s serviceSetup) error {
	if s.Port < 1 || s.Port > 65535 || s.Hash == "" {
		return stepError{0, windows.ERROR_INVALID_PARAMETER}
	}
	src, err := os.Executable()
	if err != nil {
		return stepError{0, err}
	}
	m, err := mgr.Connect()
	if err != nil {
		return stepError{0, err}
	}
	defer m.Disconnect()
	old, err := m.OpenService(svcName)
	if err == nil {
		defer old.Close()
		if err := stopService(old); err != nil {
			return stepError{1, err}
		}
	} else {
		old = nil
	}

	if err := os.MkdirAll(filepath.Dir(svcExe()), 0o755); err != nil {
		return stepError{2, err}
	}
	if err := retry(func() error { return copyFile(src, svcExe()) }); err != nil {
		return stepError{2, err}
	}

	if err := saveSetup(s); err != nil {
		return stepError{3, err}
	}

	cfg := mgr.Config{ServiceType: windows.SERVICE_WIN32_OWN_PROCESS, StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal,
		DisplayName: svcTitle, Description: "Lets other computers on the local network control this one, including the sign-in screen."}
	if old == nil {
		if old, err = m.CreateService(svcName, svcExe(), cfg, modeService); err != nil {
			return stepError{4, err}
		}
		defer old.Close()
	} else {
		cfg.BinaryPathName = windows.ComposeCommandLine([]string{svcExe(), modeService})
		if err := old.UpdateConfig(cfg); err != nil {
			return stepError{4, err}
		}
	}
	old.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second}, {Type: mgr.ServiceRestart, Delay: 60 * time.Second}}, 86400)

	netsh("delete", "rule", "name="+svcRule)
	if err := netsh("add", "rule", "name="+svcRule, "dir=in", "action=allow", "program="+svcExe(), "profile=private,domain", "enable=yes"); err != nil {
		return stepError{5, err}
	}
	if err := old.Start(); err != nil && err != windows.ERROR_SERVICE_ALREADY_RUNNING {
		return stepError{6, err}
	}
	return nil
}

// saveSetup writes the settings where only SYSTEM and administrators can read.
func saveSetup(s serviceSetup) error {
	dir := filepath.Dir(svcConfig())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return err
	}
	// The same key as the app, when there is one.
	if key, err := os.ReadFile(s.KeyPath); err == nil {
		if _, err := ssh.ParsePrivateKey(key); err == nil {
			if err := os.WriteFile(svcKey(), key, 0o600); err != nil {
				return err
			}
		}
	}
	s.KeyPath = ""
	b, _ := json.Marshal(s)
	return os.WriteFile(svcConfig(), b, 0o600)
}

func uninstallHere() error {
	m, err := mgr.Connect()
	if err != nil {
		return stepError{0, err}
	}
	defer m.Disconnect()
	if s, err := m.OpenService(svcName); err == nil {
		defer s.Close()
		if err := stopService(s); err != nil {
			return stepError{1, err}
		}
		if err := s.Delete(); err != nil && err != windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			return stepError{1, err}
		}
	}
	netsh("delete", "rule", "name="+svcRule)
	// Only the files made by installHere.
	for _, f := range []string{svcConfig(), svcKey(), svcLogPath(), filepath.Dir(svcConfig()), svcExe(), filepath.Dir(svcExe())} {
		err := retry(func() error {
			if err := os.Remove(f); !os.IsNotExist(err) {
				return err
			}
			return nil
		})
		if err != nil && f == svcConfig() {
			return stepError{7, err}
		}
	}
	return nil
}

func stopService(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State != svc.Stopped {
		if _, err := s.Control(svc.Stop); err != nil && err != windows.ERROR_SERVICE_NOT_ACTIVE && err != windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL {
			return err
		}
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if st, err = s.Query(); err != nil {
			return err
		}
		if st.State == svc.Stopped {
			return nil
		}
	}
	return windows.ERROR_SERVICE_REQUEST_TIMEOUT
}

// retry waits for processes that just ended to let go of their files.
func retry(f func() error) (err error) {
	for i := 0; i < 20; i++ {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func netsh(args ...string) error {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(sys, "netsh.exe"), append([]string{"advfirewall", "firewall"}, args...)...)
	hideWindow(cmd)
	return cmd.Run()
}
