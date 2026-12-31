//go:build darwin || linux

package runtime

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// Git transports and hooks share their operation's process group. Cancelling
// only Git can otherwise leave a credential/HTTP/SSH child alive after timeout.
func configureProjectGit(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		group := -command.Process.Pid
		if err := syscall.Kill(group, syscall.SIGTERM); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				if errors.Is(syscall.Kill(group, 0), syscall.ESRCH) {
					return nil
				}
			case <-deadline.C:
				_ = syscall.Kill(group, syscall.SIGKILL)
				return nil
			}
		}
	}
}
