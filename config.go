package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

const configFileName = "config.toml"

// Settings are global application settings stored in [settings].
type Settings struct {
	EditorMinimap    bool              `toml:"editor_minimap" json:"editorMinimap"`
	EditorWhitespace bool              `toml:"editor_whitespace" json:"editorWhitespace"`
	RecentFiles      []string          `toml:"recent_files" json:"recentFiles"`
	FontFamily       string            `toml:"font_family" json:"fontFamily"`
	FontSize         int               `toml:"font_size" json:"fontSize"`
	Scrollback       int               `toml:"scrollback" json:"scrollback"`
	CopyOnSelect     bool              `toml:"copy_on_select" json:"copyOnSelect"`
	SidebarVisible   bool              `toml:"sidebar_visible" json:"sidebarVisible"`
	SidebarWidth     int               `toml:"sidebar_width" json:"sidebarWidth"`
	SidebarFollow    bool              `toml:"sidebar_follow" json:"sidebarFollow"`
	KeepaliveSeconds int               `toml:"keepalive_seconds" json:"keepaliveSeconds"`
	TmuxMouse        bool              `toml:"tmux_mouse" json:"tmuxMouse"`
	DownloadDir      string            `toml:"download_dir" json:"downloadDir"`
	AIVisible        bool              `toml:"ai_visible" json:"aiVisible"`
	AIWidth          int               `toml:"ai_width" json:"aiWidth"`
	AIProvider       string            `toml:"ai_provider" json:"aiProvider"`          // "claude" or "codex"
	AIModels         map[string]string `toml:"ai_models" json:"aiModels"`              // provider -> chosen model
	Language         string            `toml:"language" json:"language"`               // "" = Windows language, "id", "en"; applied at start-up
	SkipUpdate       string            `toml:"skip_update_version" json:"skipUpdate"`  // update the user chose to skip at start-up
	SetupDone        bool              `toml:"setup_done" json:"setupDone"`            // first-run environment check shown
	EditorWordWrap   bool              `toml:"editor_word_wrap" json:"editorWordWrap"` // code editor: wrap long lines (Alt+Z)
	EditorTabSize    int               `toml:"editor_tab_size" json:"editorTabSize"`   // code editor: tab width when the file gives no hint
	LatexEngine      string            `toml:"latex_engine" json:"latexEngine"`
	LatexAutoBuild   bool              `toml:"latex_auto_build" json:"latexAutoBuild"`
	LatexPreviewOff  bool              `toml:"latex_preview_off" json:"latexPreviewOff"`
	AIAgentMode      bool              `toml:"ai_agent_mode" json:"aiAgentMode"`               // AI Sidebar works visibly on the screen (agent mode)
	Companion        bool              `toml:"ai_companion" json:"companion"`                  // AI Companion: inline code suggestions in the editor
	CompanionProv    string            `toml:"ai_companion_provider" json:"companionProvider"` // "" = first usable provider
	CompanionModel   string            `toml:"ai_companion_model" json:"companionModel"`       // "" = provider default (Claude: haiku)
	Keys             map[string]string `toml:"keys" json:"keys"`
	KeysVersion      int               `toml:"keys_version" json:"keysVersion"` // bumped when default shortcuts change
}

// Profile is one saved server ([[profile]] in config.toml).
type Profile struct {
	ID          string `toml:"id"`
	Type        string `toml:"type,omitempty"` // empty = SSH terminal, "desktop" = remote desktop
	Name        string `toml:"name"`
	Host        string `toml:"host"`
	Port        int    `toml:"port"`
	User        string `toml:"user"`
	Password    string `toml:"password,omitempty"` // "dpapi:<base64>" — encrypted for the current Windows user
	AuthType    string `toml:"auth,omitempty"`     // "password" (default) or "key"; for "key", Password holds the key passphrase
	KeyPath     string `toml:"key_path,omitempty"` // private key file, e.g. C:/Users/me/.ssh/id_ed25519
	TmuxSession string `toml:"tmux_session,omitempty"`
	MAC         string `toml:"mac,omitempty"` // SSH MAC algorithm; empty = negotiated automatically
}

// typeDesktop is the Type of a remote desktop profile.
const typeDesktop = "desktop"

func (p Profile) authType() string {
	if p.AuthType == "key" {
		return "key"
	}
	return "password"
}

// ProfileView is what the UI sees: never the password itself.
type ProfileView struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	HasPassword bool   `json:"hasPassword"`
	AuthType    string `json:"authType"`
	KeyPath     string `json:"keyPath"`
	TmuxSession string `json:"tmuxSession"`
	MAC         string `json:"mac"`
}

// ProfileInput is sent by the UI when creating or editing a profile.
type ProfileInput struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Password     string `json:"password"`
	SavePassword bool   `json:"savePassword"`
	KeepPassword bool   `json:"keepPassword"` // editing: leave the stored password unchanged
	AuthType     string `json:"authType"`
	KeyPath      string `json:"keyPath"`
	TmuxSession  string `json:"tmuxSession"`
	MAC          string `json:"mac"`
}

type Config struct {
	Settings Settings  `toml:"settings"`
	Profiles []Profile `toml:"profile"`
	// Extra AI providers speaking the OpenAI chat-completions API.
	AIProviders []AIProviderConfig `toml:"ai_provider"`
	Desktop     DesktopConfig      `toml:"desktop"` // remote desktop to this computer
}

func defaultKeys() map[string]string {
	return map[string]string{
		"new_tab":              "Ctrl+Shift+T",
		"split_vertical":       "Ctrl+Shift+W",
		"split_horizontal":     "Ctrl+Shift+E",
		"close_pane":           "Ctrl+Shift+Q",
		"next_tab":             "Ctrl+Tab",
		"prev_tab":             "Ctrl+Shift+Tab",
		"focus_left":           "Alt+Left",
		"focus_right":          "Alt+Right",
		"focus_up":             "Alt+Up",
		"focus_down":           "Alt+Down",
		"toggle_sidebar":       "Ctrl+Shift+B",
		"copy":                 "Ctrl+Shift+C",
		"paste":                "Ctrl+Shift+V",
		"fullscreen":           "F11",
		"toggle_ai":            "Ctrl+Shift+A",
		"tab_1":                "Ctrl+1",
		"tab_2":                "Ctrl+2",
		"tab_3":                "Ctrl+3",
		"tab_4":                "Ctrl+4",
		"tab_5":                "Ctrl+5",
		"tab_6":                "Ctrl+6",
		"tab_7":                "Ctrl+7",
		"tab_8":                "Ctrl+8",
		"tab_9":                "Ctrl+9",
		"zoom_reset":           "Ctrl+0",
		"paste_alt":            "Shift+Insert",
		"editor_save":          "Ctrl+S",
		"editor_new":           "Ctrl+N",
		"editor_open":          "Ctrl+O",
		"editor_save_as":       "Ctrl+Alt+S",
		"editor_save_all":      "Ctrl+Shift+S",
		"find_in_files":        "Ctrl+Shift+F",
		"editor_bookmark":      "Ctrl+F2",
		"editor_bookmark_next": "F2",
		"editor_bookmark_prev": "Shift+F2",
		"editor_wrap":          "Alt+Z",
		"editor_language":      "Ctrl+K M",
		"editor_suggest":       "Alt+\\",
		"latex_build":          "Ctrl+Alt+B",
		"latex_sync":           "Ctrl+Alt+J",
		"server_new":           "Ctrl+N",
		"server_edit":          "Ctrl+E",
		"server_delete":        "Delete",
		"file_up":              "Backspace",
		"file_rename":          "F2",
		"file_delete":          "Delete",
		"file_refresh":         "F5",
		"file_select_all":      "Ctrl+A",
	}
}

const keysVersion = 3

var editorKeys = []string{"editor_new", "editor_open", "editor_save_as", "editor_save_all",
	"find_in_files", "editor_bookmark", "editor_bookmark_next", "editor_bookmark_prev", "latex_build", "latex_sync"}

// migrateKeys moves shortcuts still on an older default to the new one, once;
// shortcuts the user changed themselves are left alone.
func migrateKeys(s *Settings) {
	old := map[string]string{
		"split_vertical":   "Ctrl+Shift+E",
		"split_horizontal": "Ctrl+Shift+O",
		"close_pane":       "Ctrl+Shift+W",
	}
	def := defaultKeys()
	for k, v := range old {
		if s.KeysVersion < 1 && strings.EqualFold(s.Keys[k], v) {
			s.Keys[k] = def[k]
		}
	}
	if s.Keys == nil {
		s.Keys = map[string]string{}
	}
	for _, k := range editorKeys {
		if _, ok := s.Keys[k]; ok {
			continue
		}
		v := def[k]
		for _, existing := range s.Keys {
			if strings.EqualFold(existing, v) {
				v = ""
				break
			}
		}
		s.Keys[k] = v
	}
	s.KeysVersion = keysVersion
}

func trimRecentFiles(s *Settings) {
	const maxRecentFiles = 15
	if s.RecentFiles == nil {
		s.RecentFiles = []string{}
	}
	if len(s.RecentFiles) > maxRecentFiles {
		s.RecentFiles = s.RecentFiles[:maxRecentFiles]
	}
}

func defaultConfig() Config {
	return Config{Settings: Settings{
		FontFamily:       "'Cascadia Mono', Consolas, 'Courier New', monospace",
		FontSize:         14,
		Scrollback:       10000,
		CopyOnSelect:     true,
		SidebarVisible:   true,
		SidebarWidth:     300,
		SidebarFollow:    true,
		KeepaliveSeconds: 15,
		TmuxMouse:        true,
		AIWidth:          400,
		AIProvider:       "claude",
		AIModels:         map[string]string{},
		EditorTabSize:    4,
		LatexEngine:      "auto",
		RecentFiles:      []string{},
		Keys:             defaultKeys(),
		KeysVersion:      keysVersion,
	}}
}

// configDir returns the folder next to the .exe if writable (portable mode),
// otherwise %APPDATA%\RemoteTerminal.
func configDir() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if strings.HasSuffix(dir, ".app/Contents/MacOS") {
			return userConfigDir() // files inside a macOS app bundle would break its signature
		}
		probe := filepath.Join(dir, ".write-test")
		if f, err := os.Create(probe); err == nil {
			f.Close()
			os.Remove(probe)
			return dir
		}
	}
	return userConfigDir()
}

func userConfigDir() string {
	if app, err := os.UserConfigDir(); err == nil {
		dir := filepath.Join(app, "RemoteTerminal")
		os.MkdirAll(dir, 0o700)
		return dir
	}
	return "."
}

func loadConfig(path string) (Config, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, saveConfig(path, cfg)
	}
	if err != nil {
		return cfg, err
	}
	cfg.Settings.Keys = nil
	cfg.Settings.KeysVersion = 0
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return defaultConfig(), fmt.Errorf(L("config.toml tidak valid: %w", "config.toml is invalid: %w"), err)
	}
	if cfg.Settings.EditorTabSize < 1 || cfg.Settings.EditorTabSize > 16 {
		cfg.Settings.EditorTabSize = 4
	}
	if cfg.Settings.LatexEngine == "" {
		cfg.Settings.LatexEngine = "auto"
	}
	// Fill in any shortcut missing from the file.
	if cfg.Settings.Keys == nil {
		cfg.Settings.Keys = map[string]string{}
	}
	migrateKeys(&cfg.Settings)
	for k, v := range defaultKeys() {
		if _, ok := cfg.Settings.Keys[k]; !ok {
			cfg.Settings.Keys[k] = v
		}
	}
	trimRecentFiles(&cfg.Settings)
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == "" {
			cfg.Profiles[i].ID = newID()
		}
		if cfg.Profiles[i].Port == 0 {
			cfg.Profiles[i].Port = 22
		}
	}
	return cfg, nil
}

func saveConfig(path string, cfg Config) error {
	var buf bytes.Buffer
	buf.WriteString("# Remote Terminal configuration.\n")
	buf.WriteString("# Passwords are encrypted with Windows DPAPI and only readable by the same Windows user.\n\n")
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (p Profile) view() ProfileView {
	return ProfileView{ID: p.ID, Type: p.Type, Name: p.Name, Host: p.Host, Port: p.Port, User: p.User,
		HasPassword: p.Password != "", AuthType: p.authType(), KeyPath: p.KeyPath, TmuxSession: p.TmuxSession, MAC: p.MAC}
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// AIProviderConfig is an OpenAI-compatible endpoint ([[ai_provider]] in config.toml),
// e.g. OpenRouter, Groq, Together, DeepSeek, a local Ollama/LM Studio, or OpenAI itself.
type AIProviderConfig struct {
	ID      string   `toml:"id"`
	Name    string   `toml:"name"`
	BaseURL string   `toml:"base_url"`          // e.g. https://openrouter.ai/api/v1
	APIKey  string   `toml:"api_key,omitempty"` // "dpapi:..." encrypted
	Models  []string `toml:"models,omitempty"`  // optional; otherwise fetched from /models
}
