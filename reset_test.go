package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResetSettings(t *testing.T) {
	a := NewApp()
	a.cfgPath = filepath.Join(t.TempDir(), configFileName)
	a.cfg = defaultConfig()
	a.cfg.Profiles = []Profile{{ID: "p1", Name: "srv", Host: "h", Port: 2222, User: "u",
		Password: "dpapi:x", AuthType: "key", KeyPath: "k", TmuxSession: "t", MAC: "hmac-sha1"}}
	a.cfg.AIProviders = []AIProviderConfig{{ID: "ai", Name: "n", BaseURL: "https://example.test/v1"}}
	a.cfg.Settings.FontSize = 30
	a.cfg.Settings.Language = "en"
	a.cfg.Settings.SetupDone = true
	a.cfg.Settings.Keys["new_tab"] = "Ctrl+Y"
	a.cfg.Desktop = DesktopConfig{Enabled: true, Port: 5000, PasswordHash: "h"}
	desk := a.cfg.Desktop
	servers, providers := a.cfg.Profiles, a.cfg.AIProviders

	if err := a.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(a.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	want := defaultConfig().Settings
	want.SetupDone = true
	s := cfg.Settings
	if s.FontSize != want.FontSize || s.Language != "" || !s.SetupDone || !reflect.DeepEqual(s.Keys, want.Keys) {
		t.Fatalf("settings not reset: %+v", s)
	}
	if !reflect.DeepEqual(cfg.Profiles, servers) || !reflect.DeepEqual(cfg.AIProviders, providers) || cfg.Desktop != desk {
		t.Fatalf("servers or providers changed: %+v %+v", cfg.Profiles, cfg.AIProviders)
	}

	// A config.toml that could not be read must not be overwritten.
	os.WriteFile(a.cfgPath, []byte("broken ["), 0o600)
	a.cfgErr = "invalid"
	if err := a.ResetSettings(); err == nil {
		t.Fatal("reset over an unreadable config")
	}
	if b, _ := os.ReadFile(a.cfgPath); string(b) != "broken [" {
		t.Fatalf("file was rewritten: %s", b)
	}
}
