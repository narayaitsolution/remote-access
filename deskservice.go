package main

import "remote-terminal/rdesk"

// Remote desktop of the sign-in screen (Windows). An ordinary program cannot
// see that screen, so an optional Windows service takes over the hosting from
// the app. The app only shows its state and, with the user's administrator
// approval, installs or removes it.

// serviceInfo is what the service tells the app over a named pipe.
type serviceInfo struct {
	Version     string         `json:"version"`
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
