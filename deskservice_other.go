//go:build !windows

package main

func runDeskMode([]string) bool { return false }

func newLoginService() loginService { return nil }
