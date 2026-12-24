package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sync"

	"remote-terminal/rdesk"
)

// buildID identifies the running program file: two builds can have the same
// version.
var buildID = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
})

// Remote desktop of the sign-in screen (Windows). An ordinary program cannot
// see that screen, so an optional Windows service takes over the hosting from
// the app. The app only shows its state and, with the user's administrator
// approval, installs or removes it.

// serviceInfo is what the service tells the app over a named pipe.
type serviceInfo struct {
	Version     string         `json:"version"`
	Build       string         `json:"build"` // see buildID
	Running     bool           `json:"running"`
	Error       string         `json:"error"`
	Port        int            `json:"port"`
	Fingerprint string         `json:"fingerprint"`
	Clients     []rdesk.Client `json:"clients"`
	Desktop     string         `json:"desktop"` // "Default", or "Winlogon" (sign-in screen)
}

// serviceSetup is handed to the elevated copy of the app that installs.
type serviceSetup struct {
	Port    int    `json:"port"`
	Hash    string `json:"hash"`    // bcrypt
	KeyPath string `json:"keyPath"` // the app's host key: viewers keep trusting this computer
}

// loginService is replaced in tests.
type loginService interface {
	Installed() bool
	Info() (serviceInfo, error)
	Kick(id string) error
	Install(serviceSetup) error // asks for administrator approval
	Uninstall() error
	PublicNetwork() bool // the firewall rule does not apply to the current network
}
