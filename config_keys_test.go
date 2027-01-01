package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateKeys(t *testing.T) {
	s := Settings{Keys: map[string]string{
		"split_vertical":   "Ctrl+Shift+E", // old default -> moves
		"split_horizontal": "Ctrl+Alt+H",   // user's own -> kept
		"close_pane":       "Ctrl+Shift+W", // old default -> moves
	}}
	migrateKeys(&s)
	if s.Keys["split_vertical"] != "Ctrl+Shift+W" || s.Keys["close_pane"] != "Ctrl+Shift+Q" || s.Keys["split_horizontal"] != "Ctrl+Alt+H" {
		t.Fatalf("migrated keys = %v", s.Keys)
	}
	if s.KeysVersion != keysVersion {
		t.Fatalf("KeysVersion = %d", s.KeysVersion)
	}
	// Runs once: a later deliberate Ctrl+Shift+E for split_vertical stays.
	s.Keys["split_vertical"] = "Ctrl+Shift+E"
	migrateKeys(&s)
	if s.Keys["split_vertical"] != "Ctrl+Shift+E" {
		t.Fatalf("second migration changed a user key: %v", s.Keys)
	}
}

func TestMigrateEditorKeys(t *testing.T) {
	s := Settings{KeysVersion: 1, Keys: map[string]string{
		"fullscreen":     "Ctrl+O",
		"editor_save_as": "Alt+S",
	}}
	migrateKeys(&s)
	for _, k := range editorKeys {
		want := defaultKeys()[k]
		switch k {
		case "editor_open":
			want = ""
		case "editor_save_as":
			want = "Alt+S"
		}
		if s.Keys[k] != want {
			t.Errorf("%s = %q, want %q", k, s.Keys[k], want)
		}
	}
	if s.Keys["fullscreen"] != "Ctrl+O" {
		t.Fatal("custom key lost")
	}
}

func TestLoadEditorSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.toml")
	data := "[settings]\nkeys_version = 1\nrecent_files = [" + strings.Repeat(`"file",`, 20) + "]\n" +
		"[settings.keys]\nfullscreen = 'Ctrl+Shift+F'\neditor_save_as = 'Alt+S'\n"
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	keys := cfg.Settings.Keys
	if keys["fullscreen"] != "Ctrl+Shift+F" || keys["find_in_files"] != "" || keys["editor_save_as"] != "Alt+S" || keys["editor_open"] != "Ctrl+O" {
		t.Fatalf("loaded keys = %v", keys)
	}
	if len(cfg.Settings.RecentFiles) != 15 {
		t.Fatalf("recent files = %d", len(cfg.Settings.RecentFiles))
	}
}

func TestLatexSettingsAndKeys(t *testing.T) {
	settings := defaultConfig().Settings
	if settings.LatexEngine != "auto" || settings.LatexAutoBuild || settings.LatexPreviewOff {
		t.Fatalf("incorrect default LaTeX settings")
	}
	for _, key := range []string{"latex_build", "latex_sync"} {
		for other, shortcut := range settings.Keys {
			if key != other && strings.EqualFold(settings.Keys[key], shortcut) {
				t.Errorf("%s conflicts with %s", key, other)
			}
		}
	}
	settings = Settings{KeysVersion: 2, Keys: map[string]string{"fullscreen": "Ctrl+Alt+B", "latex_sync": "Alt+J"}}
	migrateKeys(&settings)
	if settings.Keys["latex_build"] != "" || settings.Keys["latex_sync"] != "Alt+J" {
		t.Fatalf("shortcut migration changed existing assignments: %v", settings.Keys)
	}
}
