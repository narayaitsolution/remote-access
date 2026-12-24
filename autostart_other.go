//go:build !windows && !linux

package main

const autostartSupported = false

func autostartEnabled() bool   { return false }
func autostartOn(string) error { return nil }
func autostartOff() error      { return nil }
