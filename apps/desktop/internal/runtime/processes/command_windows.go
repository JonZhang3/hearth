package processes

import (
	"os/exec"
	"syscall"
)

// ConfigureCommand keeps a background command from showing a console window.
func ConfigureCommand(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
