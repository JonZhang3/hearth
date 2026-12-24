//go:build darwin || linux

package runtime

import (
	"errors"
	"os/exec"
	"syscall"
)

// A configured CLI can be a script that runs the real one as its child. Its own
// process group lets both be stopped, as signaling the script alone would leave
// the CLI working.
func ownProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func signalProcessGroup(cmd *exec.Cmd, signal syscall.Signal) {
	_ = syscall.Kill(-cmd.Process.Pid, signal)
}

func processGroupGone(cmd *exec.Cmd) bool {
	return errors.Is(syscall.Kill(-cmd.Process.Pid, 0), syscall.ESRCH)
}

// The process group needs no owner besides its leader.
func startCommandTree(cmd *exec.Cmd) error { return cmd.Start() }

func releaseCommandTree(*exec.Cmd) {}
