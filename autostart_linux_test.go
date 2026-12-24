package main

import (
	"os"
	"strings"
	"testing"
)

func TestAutostart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := &App{}
	set := func(on bool) {
		t.Helper()
		if err := a.SetAutostart(on); err != nil || autostartEnabled() != on {
			t.Fatalf("set %v: %v, enabled %v", on, err, autostartEnabled())
		}
	}
	set(false)
	set(true)
	f, _ := autostartFile()
	exe, _ := os.Executable()
	if b, _ := os.ReadFile(f); !strings.Contains(string(b), "\nExec=\""+exe+"\" --autostart\n") {
		t.Errorf("entry:\n%s", b)
	}
	b, _ := os.ReadFile(f)
	os.WriteFile(f, append(b, "Hidden=true\n"...), 0o644) // switched off in the desktop's settings
	if autostartEnabled() {
		t.Error("on although hidden")
	}
	set(true)
	set(false)
	if s := autostartEntry(`/home/a b/50%/$x`); !strings.Contains(s, `Exec="/home/a b/50%%/\\$x" --autostart`) {
		t.Error(s)
	}
}
