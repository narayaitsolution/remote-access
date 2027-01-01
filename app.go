package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"remote-terminal/rdesk"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App holds global state. Its exported methods are callable from the UI.
type App struct {
	ctx     context.Context
	dir     string
	cfgPath string

	cfgMu  sync.Mutex
	cfg    Config
	cfgErr string
	backup editorBackupLock

	sessMu       sync.Mutex
	sessions     map[string]*Session
	sessStopping bool
	startupFiles []string
	findMu       sync.Mutex
	finds        map[string]*findRequest

	hostMu   sync.Mutex
	hostWait map[string]chan bool

	xferMu sync.Mutex
	xfers  map[string]*Transfer
	busyXf sync.WaitGroup // running upload/download batches (tests wait on it)

	localEdits localEditManager

	ai  aiState
	tex texOperations

	host  hostState // remote desktop to this computer
	uiSrv uiServer  // remote desktop views

	emitHook func(name string, data any) // replaces UI events in tests
	clipHook rdesk.Clipboard             // replaces the clipboard in tests
	unsaved  int                         // unsaved editor files
}

func NewApp() *App {
	return &App{sessions: map[string]*Session{}, hostWait: map[string]chan bool{}, xfers: map[string]*Transfer{},
		startupFiles: startupPaths(os.Args[1:]),
		ai:           aiState{chats: map[string]*aiChat{}, pending: map[string]chan aiToolResult{}}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.dir = configDir()
	a.cfgPath = filepath.Join(a.dir, configFileName)
	setUILang("") // for messages while loading the config
	cfg, err := loadConfig(a.cfgPath)
	a.cfg = cfg
	setUILang(cfg.Settings.Language)
	if err != nil {
		a.cfgErr = err.Error()
	}
	if a.host.svc = newLoginService(); a.host.svc != nil {
		go a.watchService()
	}
	go a.startHostAtLaunch()
	go refreshAutostart()
}

func (a *App) shutdown(ctx context.Context) {
	a.backup.stop()
	a.tex.stop()
	a.findMu.Lock()
	for _, req := range a.finds {
		req.cancel()
	}
	a.findMu.Unlock()
	a.shutdownAI()
	a.host.mu.Lock()
	a.stopHostLocked()
	a.host.mu.Unlock()
	a.sessMu.Lock()
	a.sessStopping = true
	sessions := make([]*Session, 0, len(a.sessions))
	for _, s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.sessMu.Unlock()
	for _, s := range sessions {
		s.close()
	}
	a.stopLocalEdits()
}

func (a *App) emit(name string, data any) {
	if a.emitHook != nil { // tests
		a.emitHook(name, data)
		return
	}
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, name, data)
	}
}

func (a *App) settings() Settings {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	return a.cfg.Settings
}

func (a *App) session(id string) (*Session, error) {
	a.sessMu.Lock()
	defer a.sessMu.Unlock()
	if a.sessStopping {
		return nil, errors.New(L("aplikasi sedang ditutup", "application is shutting down"))
	}
	s, ok := a.sessions[id]
	if !ok && id == "local" {
		s = &Session{app: a, ID: id, state: stateConnected, closeCh: make(chan struct{})}
		if a.sessions == nil {
			a.sessions = map[string]*Session{}
		}
		a.sessions[id] = s
		return s, nil
	}
	if !ok {
		return nil, errors.New(L("sesi tidak ditemukan", "session not found"))
	}
	return s, nil
}

// ---------- configuration ----------

type AppState struct {
	Settings   Settings      `json:"settings"`
	Profiles   []ProfileView `json:"profiles"`
	ConfigPath string        `json:"configPath"`
	ConfigErr  string        `json:"configError"`
	Lang       string        `json:"lang"` // language in use: "id" or "en"
	OS         string        `json:"os"`   // "windows", "linux" or "darwin"
}

func (a *App) GetState() AppState {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	views := make([]ProfileView, 0, len(a.cfg.Profiles))
	for _, p := range a.cfg.Profiles {
		views = append(views, p.view())
	}
	return AppState{Settings: a.cfg.Settings, Profiles: views, ConfigPath: a.cfgPath, ConfigErr: a.cfgErr, Lang: curLang(), OS: goruntime.GOOS}
}

func (a *App) SaveProfile(in ProfileInput) (ProfileView, error) {
	in.Name, in.Host, in.User = strings.TrimSpace(in.Name), strings.TrimSpace(in.Host), strings.TrimSpace(in.User)
	desk := in.Type == typeDesktop
	if desk && in.User == "" {
		in.User = "remote" // the host only checks the password
	}
	if in.Host == "" || in.User == "" {
		return ProfileView{}, errors.New(L("host dan user wajib diisi", "host and user are required"))
	}
	if in.Port <= 0 || in.Port > 65535 {
		in.Port = 22
		if desk {
			in.Port = rdesk.DefaultPort
		}
	}
	if in.Name == "" {
		in.Name = in.User + "@" + in.Host
		if desk {
			in.Name = in.Host
		}
	}
	if desk {
		in.Type, in.AuthType, in.TmuxSession, in.MAC = typeDesktop, "", "", ""
	} else {
		in.Type = ""
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	idx := -1
	for i, p := range a.cfg.Profiles {
		if in.ID != "" && p.ID == in.ID {
			idx = i
		}
	}
	p := Profile{ID: in.ID, Type: in.Type, Name: in.Name, Host: in.Host, Port: in.Port, User: in.User, TmuxSession: strings.TrimSpace(in.TmuxSession), MAC: strings.TrimSpace(in.MAC)}
	if p.MAC != "" && !slices.Contains(libraryMACs(), p.MAC) {
		return ProfileView{}, fmt.Errorf(L("MAC %s tidak didukung", "MAC %s is not supported"), p.MAC)
	}
	if in.AuthType == "key" {
		p.AuthType, p.KeyPath = "key", strings.TrimSpace(in.KeyPath)
		if p.KeyPath == "" {
			return ProfileView{}, errors.New(L("pilih file private key", "choose a private key file"))
		}
		// Reject unreadable / wrong-format files now; an encrypted key is fine.
		if _, err := loadKey(p.KeyPath, ""); err != nil && !isAuthError(err) {
			return ProfileView{}, err
		}
	}
	if idx >= 0 && in.KeepPassword {
		p.Password = a.cfg.Profiles[idx].Password
	} else if in.SavePassword && in.Password != "" {
		enc, err := encryptSecret(in.Password)
		if err != nil {
			return ProfileView{}, err
		}
		p.Password = enc
	}
	if idx >= 0 {
		a.cfg.Profiles[idx] = p
	} else {
		p.ID = newID()
		a.cfg.Profiles = append(a.cfg.Profiles, p)
	}
	return p.view(), saveConfig(a.cfgPath, a.cfg)
}

func (a *App) DeleteProfile(id string) error {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	out := a.cfg.Profiles[:0]
	for _, p := range a.cfg.Profiles {
		if p.ID != id {
			out = append(out, p)
		}
	}
	a.cfg.Profiles = out
	return saveConfig(a.cfgPath, a.cfg)
}

// MoveProfile reorders the server list.
func (a *App) MoveProfile(id string, delta int) error {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	ps := a.cfg.Profiles
	for i := range ps {
		if ps[i].ID == id {
			j := i + delta
			if j < 0 || j >= len(ps) {
				return nil
			}
			ps[i], ps[j] = ps[j], ps[i]
			return saveConfig(a.cfgPath, a.cfg)
		}
	}
	return nil
}

// GetDefaultKeys returns the built-in shortcuts, for the Keymap dialog.
func (a *App) GetDefaultKeys() map[string]string { return defaultKeys() }

func (a *App) SaveSettings(s Settings) error {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if s.Keys == nil {
		s.Keys = a.cfg.Settings.Keys
	}
	if s.LatexEngine == "" {
		s.LatexEngine = "auto"
	}
	trimRecentFiles(&s)
	a.cfg.Settings = s
	return saveConfig(a.cfgPath, a.cfg)
}

func (a *App) profile(id string) (Profile, error) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	for _, p := range a.cfg.Profiles {
		if p.ID == id {
			return p, nil
		}
	}
	return Profile{}, errors.New(L("profil tidak ditemukan", "profile not found"))
}

// PickKeyFile lets the user choose a private key file (starts in ~/.ssh).
func (a *App) PickKeyFile() (string, error) {
	dir := ""
	if home, err := os.UserHomeDir(); err == nil {
		dir = filepath.Join(home, ".ssh")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: L("Pilih private key SSH", "Choose SSH private key"), DefaultDirectory: dir})
}

// ---------- terminal sessions ----------

// Connect opens a new terminal session. An empty password uses the stored one.
// Errors starting with "auth:" mean the password was wrong.
func (a *App) Connect(profileID, password string, savePassword bool, cols, rows int) (string, error) {
	p, err := a.profile(profileID)
	if err != nil {
		return "", err
	}
	pw := password
	if pw == "" && p.Password != "" {
		if pw, err = decryptSecret(p.Password); err != nil {
			return "", errors.New("auth:" + err.Error())
		}
	}
	s := newSession(a, p, pw, cols, rows)
	if p.Type == typeDesktop {
		s.desk = newDesktop(a.clipboard())
		err = s.connectDesktop()
	} else {
		err = s.connect(startScript("", p.TmuxSession))
	}
	if err != nil {
		if isAuthError(err) {
			return "", errors.New("auth:" + authMessage(p, err))
		}
		return "", err
	}
	if password != "" && savePassword {
		if enc, err := encryptSecret(password); err == nil {
			a.cfgMu.Lock()
			for i := range a.cfg.Profiles {
				if a.cfg.Profiles[i].ID == p.ID {
					a.cfg.Profiles[i].Password = enc
				}
			}
			saveConfig(a.cfgPath, a.cfg)
			a.cfgMu.Unlock()
		}
	}
	a.sessMu.Lock()
	a.sessions[s.ID] = s
	a.sessMu.Unlock()
	s.setState(stateConnected, "")
	s.start()
	return s.ID, nil
}

// ConnectSibling opens an extra terminal to the same server as session srcID,
// reusing its login, as a plain shell (not the profile's tmux session, so it
// does not mirror the original screen) starting in dir. Used by the AI agent
// when the user's terminal is busy.
func (a *App) ConnectSibling(srcID, dir string, cols, rows int) (string, error) {
	if srcID == "local" {
		return "", localShellError()
	}
	src, err := a.session(srcID)
	if err != nil {
		return "", err
	}
	prof := src.prof
	prof.TmuxSession = ""
	s := newSession(a, prof, src.pw, cols, rows)
	if err := s.connect(siblingScript(dir)); err != nil {
		return "", err
	}
	a.sessMu.Lock()
	a.sessions[s.ID] = s
	a.sessMu.Unlock()
	s.setState(stateConnected, "")
	go s.run()
	return s.ID, nil
}

// siblingScript is startScript without tmux, starting in dir when it exists.
func siblingScript(dir string) string {
	script := startScript("", "")
	if dir == "" {
		return script
	}
	return strings.Replace(script, `exec "${SHELL:-/bin/sh}" -l`, `cd -- `+shellQuote(dir)+` 2>/dev/null; exec "${SHELL:-/bin/sh}" -l`, 1)
}

// Reconnect restarts a session that ended or failed. Empty password = reuse.
func (a *App) Reconnect(id, password string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	err = s.restart(password)
	if isAuthError(err) {
		return errors.New("auth:" + authMessage(s.prof, err))
	}
	return err
}

func (a *App) Write(id, data string) {
	if s, err := a.session(id); err == nil {
		s.write([]byte(data))
	}
}

// WriteBinary is for raw bytes (e.g. legacy mouse reports) sent base64-encoded.
func (a *App) WriteBinary(id, b64 string) {
	if s, err := a.session(id); err == nil {
		if b, err := base64.StdEncoding.DecodeString(b64); err == nil {
			s.write(b)
		}
	}
}

func (a *App) Resize(id string, cols, rows int) {
	if s, err := a.session(id); err == nil {
		s.resize(cols, rows)
	}
}

func (a *App) Close(id string) {
	if id == "local" {
		return
	}
	a.sessMu.Lock()
	s := a.sessions[id]
	delete(a.sessions, id)
	a.sessMu.Unlock()
	if s != nil {
		go s.close()
	}
}

func (a *App) Info(id string) (SessionInfo, error) {
	s, err := a.session(id)
	if err != nil {
		return SessionInfo{}, err
	}
	return s.info()
}

func (a *App) HostKeyAnswer(reqID string, accept bool) {
	a.hostMu.Lock()
	ch := a.hostWait[reqID]
	a.hostMu.Unlock()
	if ch != nil {
		select {
		case ch <- accept:
		default:
		}
	}
}

// ---------- files (SFTP) ----------

func (a *App) ListDir(id, path string) (DirListing, error) {
	s, err := a.session(id)
	if err != nil {
		return DirListing{}, err
	}
	return s.listDir(path)
}

func (a *App) Mkdir(id, path string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	return s.mkdir(path)
}

func (a *App) CreateFile(id, path string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	return s.createFile(path)
}

func (a *App) Rename(id, from, to string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	return s.rename(from, to)
}

func (a *App) Remove(id string, paths []string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	return s.remove(paths)
}

func (a *App) Chmod(id, path, mode string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	return s.chmod(path, mode)
}

// Upload sends local files/folders (e.g. dropped from Explorer) to remoteDir.
func (a *App) Upload(id string, localPaths []string, remoteDir string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	a.upload(s, localPaths, remoteDir)
	return nil
}

// UploadDialog lets the user pick files (or one folder) to upload.
func (a *App) UploadDialog(id, remoteDir string, folder bool) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	var paths []string
	if folder {
		p, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: L("Pilih folder untuk di-upload", "Choose a folder to upload")})
		if err != nil || p == "" {
			return err
		}
		paths = []string{p}
	} else {
		paths, err = runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: L("Pilih file untuk di-upload", "Choose files to upload")})
		if err != nil {
			return err
		}
	}
	a.upload(s, paths, remoteDir)
	return nil
}

// DownloadDialog asks for a local folder and downloads the remote paths into it.
func (a *App) DownloadDialog(id string, remotePaths []string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: L("Simpan ke folder", "Save to folder"), DefaultDirectory: a.settings().DownloadDir})
	if err != nil || dir == "" {
		return err
	}
	a.cfgMu.Lock()
	a.cfg.Settings.DownloadDir = dir
	saveConfig(a.cfgPath, a.cfg)
	a.cfgMu.Unlock()
	a.download(s, remotePaths, dir)
	return nil
}

func (a *App) CancelTransfer(id string) {
	a.xferMu.Lock()
	t := a.xfers[id]
	a.xferMu.Unlock()
	if t != nil {
		t.cancel()
	}
}

// OpenLocalFolder shows a downloaded folder in Explorer (or the system's file manager).
func (a *App) OpenLocalFolder(dir string) {
	dir = nativePath(dir)
	if goruntime.GOOS != "windows" {
		shellOpen(filepath.Clean(dir))
		return
	}
	exec.Command("explorer", filepath.Clean(dir)).Start()
}

// ---------- helpers for AI tools ----------

// CaptureTmux returns the history of the tmux pane this terminal shows
// (wrapped lines joined), or an error when the terminal is not in tmux.
func (a *App) CaptureTmux(id string, lines int) (string, error) {
	s, err := a.session(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	tty := s.tty
	s.mu.Unlock()
	if tty == "" {
		return "", errors.New(L("tty belum diketahui", "tty not known yet"))
	}
	if lines <= 0 || lines > 5000 {
		lines = 2000
	}
	cmd := fmt.Sprintf(`p=$(tmux display-message -p -c %s '#{pane_id}' 2>/dev/null) && [ -n "$p" ] && tmux capture-pane -p -J -S -%d -t "$p"`, shellQuote(tty), lines)
	out, err := s.runCmd(cmd, 10*time.Second)
	if err != nil {
		return "", errors.New(L("bukan di dalam tmux", "not inside tmux"))
	}
	return out, nil
}

// ReadFileText reads up to maxBytes of a remote file.
func (a *App) ReadFileText(id, path string, maxBytes int) (string, error) {
	s, err := a.session(id)
	if err != nil {
		return "", err
	}
	c, err := s.getSFTP()
	if err != nil {
		return "", err
	}
	if maxBytes <= 0 || maxBytes > 2<<20 {
		maxBytes = 200000
	}
	f, err := c.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return "", err
	}
	truncated := len(buf) > maxBytes
	if truncated {
		buf = buf[:maxBytes]
	}
	if bytes.IndexByte(buf, 0) >= 0 {
		return "", errors.New(L("file biner, tidak bisa dibaca sebagai teks", "binary file, cannot be read as text"))
	}
	text := string(buf)
	if truncated {
		text += fmt.Sprintf("\n[... dipotong setelah %d byte]", maxBytes)
	}
	return text, nil
}

// WriteFileText creates or overwrites a remote text file.
func (a *App) WriteFileText(id, path, content string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	c, err := s.getSFTP()
	if err != nil {
		return err
	}
	f, err := c.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RunHidden runs a command on a separate SSH channel (not on the user's
// screen), starting in the terminal's current directory.
func (a *App) RunHidden(id, command string, timeoutSec int) (string, error) {
	s, err := a.session(id)
	if err != nil {
		return "", err
	}
	if timeoutSec < 5 || timeoutSec > 600 {
		timeoutSec = 60
	}
	script := command
	if info, err := s.info(); err == nil && info.Cwd != "" {
		script = "cd " + shellQuote(info.Cwd) + " 2>/dev/null; " + command
	}
	out, code, err := s.runCombined(script, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		return "", err
	}
	if len(out) > 30000 {
		out = "[... output awal dipotong]\n" + out[len(out)-30000:]
	}
	return fmt.Sprintf("exit code: %d\n%s", code, strings.TrimRight(out, "\n")), nil
}

// ---------- editor ----------

// OpenFileForEdit reads a remote text file for the built-in editor.
func (a *App) OpenFileForEdit(id, path string) (EditFile, error) {
	return a.OpenFileWithEncoding(id, path, "")
}

func (a *App) OpenFileWithEncoding(id, path, encoding string) (EditFile, error) {
	s, err := a.session(id)
	if err != nil {
		return EditFile{}, err
	}
	return s.readWithEncoding(path, encoding)
}

// SaveEditedFile writes the editor content and returns the new version stamp.
// Errors starting with "conflict:" mean the file changed on the server meanwhile.
func (a *App) SaveEditedFile(id, path, content, encoding, expectStamp string, force bool) (string, error) {
	s, err := a.session(id)
	if err != nil {
		return "", errors.New(L("terminal untuk file ini sudah ditutup; buka lagi koneksinya", "the terminal for this file was closed; open the connection again"))
	}
	return s.saveEncoded(path, content, encoding, expectStamp, force)
}

// SetUnsavedCount is updated by the UI so closing the window can warn.
func (a *App) SetUnsavedCount(n int) {
	a.cfgMu.Lock()
	a.unsaved = n
	a.cfgMu.Unlock()
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.cfgMu.Lock()
	n := a.unsaved
	a.cfgMu.Unlock()
	external := a.countLocalEditsAtExit()
	if n == 0 && external == 0 {
		return false
	}
	discard, cancel := L("Tutup tanpa menyimpan", "Close without saving"), L("Batal", "Cancel")
	message := fmt.Sprintf(L("Ada %d file yang belum disimpan. Tutup aplikasi dan buang perubahannya?", "%d file(s) have unsaved changes. Close the app and discard them?"), n)
	if external > 0 {
		externalMessage := fmt.Sprintf(L("Ada %d file edit eksternal yang masih terbuka atau belum di-upload. Salinan lokal akan tersedia saat aplikasi dibuka lagi.", "%d external edits are still open or awaiting upload. The local copies will be available when the app opens again."), external)
		if n == 0 {
			discard = L("Tutup aplikasi", "Close app")
			message = externalMessage
		} else {
			message += "\n\n" + externalMessage
		}
	}
	res, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         L("Perubahan belum disimpan", "Unsaved changes"),
		Message:       message,
		Buttons:       []string{discard, cancel},
		DefaultButton: cancel,
		CancelButton:  cancel,
	})
	if err != nil {
		return false
	}
	return res != discard && res != "Yes" && res != "Ok"
}

// RestartApp starts a new instance of the app and closes this one (used to
// apply a new UI language). The UI checks for unsaved files first.
func (a *App) RestartApp() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := slices.DeleteFunc(slices.Clone(os.Args[1:]), func(s string) bool {
		return s == argAutostart || !strings.HasPrefix(s, "-")
	})
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	if err := a.restartWithEditorBackupReleased(cmd.Start); err != nil {
		return err
	}
	a.SetUnsavedCount(0)
	runtime.Quit(a.ctx)
	return nil
}

// ReadFileBase64 returns a remote file base64-encoded, for the PDF and image viewers.
func (a *App) ReadFileBase64(id, path string) (string, error) {
	s, err := a.session(id)
	if err != nil {
		return "", err
	}
	b, err := s.readBinary(path)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}
