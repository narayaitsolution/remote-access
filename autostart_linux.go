package main

import (
	"os"
	"path/filepath"
	"strings"
)

const autostartSupported = true

// autostartFile is read by every common desktop (XDG autostart).
func autostartFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "autostart", "remote-terminal.desktop"), err
}

func autostartEnabled() bool {
	f, err := autostartFile()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return false
	}
	// The desktop's own settings switch an entry off with one of these.
	for _, l := range strings.Split(string(b), "\n") {
		switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(l), " ", "")) {
		case "hidden=true", "x-gnome-autostart-enabled=false":
			return false
		}
	}
	return true
}

func autostartOn(exe string) error {
	f, err := autostartFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(autostartEntry(exe)), 0o644)
}

func autostartEntry(exe string) string {
	// Quoted for Exec, then escaped again as a string value of the file.
	q := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(exe)
	q = strings.ReplaceAll(q, `\`, `\\`)
	return "[Desktop Entry]\nType=Application\nName=Remote Terminal\nExec=\"" + q + "\" " + argAutostart +
		"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
}

func autostartOff() error {
	f, err := autostartFile()
	if err != nil {
		return err
	}
	if err := os.Remove(f); !os.IsNotExist(err) {
		return err
	}
	return nil
}
