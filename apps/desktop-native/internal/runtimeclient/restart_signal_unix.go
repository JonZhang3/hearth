//go:build darwin || linux

package runtimeclient

import (
	"errors"
	"os"
	"syscall"
)

func signalRuntimeTermination(process *os.Process) error {
	err := process.Signal(syscall.SIGTERM)
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
