//go:build !darwin && !linux

package runtime

import (
	"os/exec"
	"syscall"
)

func ownProcessGroup(*exec.Cmd) {}

func signalProcessGroup(cmd *exec.Cmd, signal syscall.Signal) { _ = cmd.Process.Signal(signal) }

func processGroupGone(*exec.Cmd) bool { return true }
