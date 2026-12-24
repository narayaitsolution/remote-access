package main

import (
	"os"
	"slices"
)

// argAutostart marks a start by the system at sign-in: the window stays
// minimized.
const argAutostart = "--autostart"

func autostarted() bool { return slices.Contains(os.Args[1:], argAutostart) }

// Autostart is "on", "off", or empty where the app cannot set it.
func (a *App) Autostart() string {
	switch {
	case !autostartSupported:
		return ""
	case autostartEnabled():
		return "on"
	}
	return "off"
}

// SetAutostart makes the system open the app when the user signs in, so this
// computer can be controlled again after a restart. It opens no connections.
func (a *App) SetAutostart(on bool) error {
	if !autostartSupported || on == autostartEnabled() {
		return nil
	}
	if !on {
		return autostartOff()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return autostartOn(exe)
}

// refreshAutostart follows an app that was moved to another folder.
func refreshAutostart() {
	if exe, err := os.Executable(); err == nil && autostartSupported && autostartEnabled() {
		autostartOn(exe)
	}
}
