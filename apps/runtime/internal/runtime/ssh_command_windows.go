package runtime

import (
	"os/exec"
	"syscall"
)

func configureSSHCommand(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
