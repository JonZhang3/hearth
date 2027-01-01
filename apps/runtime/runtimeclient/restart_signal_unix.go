//go:build darwin || linux

package runtimeclient

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// leaveTerminal gives the Runtime its own session, as when the desktop starts
// from its icon. In the session of a terminal the desktop was started from,
// Ctrl-C there would end the programs the Runtime runs before it can.
func leaveTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func signalRuntimeTermination(process *os.Process) error {
	err := process.Signal(syscall.SIGTERM)
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
