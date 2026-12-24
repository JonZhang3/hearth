//go:build darwin || linux

package codex

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// A separate group keeps ordinary CLI tool descendants owned by this session.
// Processes that deliberately create another session require separate tracking.
func startProcess(cmd *exec.Cmd) (func(exited <-chan struct{}), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func(<-chan struct{}) { stopProcess(cmd) }, nil
}

func stopProcess(cmd *exec.Cmd) {
	group := -cmd.Process.Pid
	if err := syscall.Kill(group, syscall.SIGTERM); errors.Is(err, syscall.ESRCH) {
		return
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if errors.Is(syscall.Kill(group, 0), syscall.ESRCH) {
				return
			}
		case <-deadline.C:
			_ = syscall.Kill(group, syscall.SIGKILL)
			return
		}
	}
}
