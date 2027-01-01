//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

func openLocalEditProgram(file string) (localEditProcess, error) {
	command := exec.Command("xdg-open", file)
	if runtime.GOOS == "darwin" {
		command = exec.Command("open", "-W", file)
	}
	if err := command.Start(); err != nil {
		return localEditProcess{}, err
	}
	return localEditProcess{
		running: func() bool {
			pid, err := unix.Wait4(command.Process.Pid, nil, unix.WNOHANG, nil)
			return pid == 0 || err != nil && !errors.Is(err, unix.ECHILD)
		},
		close: func() { command.Process.Release() },
	}, nil
}

func probeLocalEditFile(file string) (bool, error) {
	_, err := localEditRegularFile(file)
	return false, err
}

func restoreLocalEditProcess(localEditProcessIdentity) localEditProcess {
	return localEditProcess{}
}
