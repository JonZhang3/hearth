//go:build darwin || linux

package runtimeclient

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// leaveTerminal gives the Runtime its own session, so it goes on when the
// desktop ends. In the session of a terminal the desktop was started from,
// Ctrl-C there would also end the programs the Runtime runs.
func leaveTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// waitForeignProcess returns when a process that is no child has ended.
func waitForeignProcess(process *os.Process) {
	for {
		err := process.Signal(syscall.Signal(0))
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
