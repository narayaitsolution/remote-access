//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func associatedApp(ext string) string {
	if ext == "" {
		return ""
	}
	return "default application"
}

func shellOpen(file string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", file).Start()
	}
	return exec.Command("xdg-open", file).Start()
}

func validLocalOpenPath(string) bool { return true }

func localOpenExtension(file string) string {
	return strings.ToLower(filepath.Ext(file))
}

func platformLocalProgram(string) bool { return false }

func localOpenExecutableBit(mode os.FileMode) bool { return mode.Perm()&0o111 != 0 }

func platformOpenLocalFile(file string, _ bool) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", file).Run()
	}
	return exec.Command("xdg-open", file).Run()
}

func refreshPath() {}
