//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func startTexProcess(cmd *exec.Cmd) (func(), error) {
	hideWindow(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, nil
}
