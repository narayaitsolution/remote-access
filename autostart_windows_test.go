package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestAutostart(t *testing.T) {
	oldRun, oldApproved := runKey, approvedKey
	runKey, approvedKey = `Software\RemoteTerminalTest\Run`, `Software\RemoteTerminalTest\Approved`
	t.Cleanup(func() {
		for _, k := range []string{runKey, approvedKey, `Software\RemoteTerminalTest`} {
			registry.DeleteKey(registry.CURRENT_USER, k)
		}
		runKey, approvedKey = oldRun, oldApproved
	})
	a := &App{}
	set := func(on bool) {
		t.Helper()
		if err := a.SetAutostart(on); err != nil || autostartEnabled() != on {
			t.Fatalf("set %v: %v, enabled %v", on, err, autostartEnabled())
		}
	}
	set(false) // nothing there yet
	set(true)
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	exe, _ := os.Executable()
	want := `"` + exe + `" --autostart`
	k.SetStringValue(autostartName, "old folder")
	refreshAutostart()
	if s, _, _ := k.GetStringValue(autostartName); s != want {
		t.Errorf("command %q, want %q", s, want)
	}
	// Switched off in Task Manager.
	p, _, err := registry.CreateKey(registry.CURRENT_USER, approvedKey, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetBinaryValue(autostartName, []byte{3, 0, 0, 0})
	if autostartEnabled() {
		t.Error("on although switched off in Task Manager")
	}
	set(true)
	set(false)
}
