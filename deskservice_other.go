//go:build !windows

package main

import "remote-terminal/rdesk"

func runDeskMode([]string) bool { return false }

func newLoginService() loginService { return nil }

func nativeClipboard() rdesk.Clipboard { return nil }
