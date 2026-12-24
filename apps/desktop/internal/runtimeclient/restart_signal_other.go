//go:build !darwin && !linux

package runtimeclient

import (
	"errors"
	"os"
	"os/exec"
)

func leaveTerminal(*exec.Cmd) {}

func signalRuntimeTermination(*os.Process) error {
	return errors.New("native graceful Runtime termination is not yet implemented on this platform")
}
