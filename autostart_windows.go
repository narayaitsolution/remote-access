package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const autostartSupported = true

const autostartName = "RemoteTerminal"

// Variables for the tests.
var (
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// Task Manager keeps its on/off switch here; an odd first byte means off.
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	if s, _, err := k.GetStringValue(autostartName); err != nil || s == "" {
		return false
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if b, _, err := k.GetBinaryValue(autostartName); err == nil && len(b) > 0 && b[0]&1 == 1 {
			return false
		}
	}
	return true
}

func autostartOn(exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(autostartName, `"`+exe+`" `+argAutostart); err != nil {
		return err
	}
	return deleteValue(approvedKey)
}

func autostartOff() error {
	if err := deleteValue(runKey); err != nil {
		return err
	}
	return deleteValue(approvedKey)
}

func deleteValue(key string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		err = k.DeleteValue(autostartName)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
