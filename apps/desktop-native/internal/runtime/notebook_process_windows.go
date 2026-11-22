package runtime

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Kill the interpreter's descendants before the parent exits and loses its tree.
func configureNotebookProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		dir, err := windows.GetSystemDirectory()
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			kill := exec.CommandContext(ctx, filepath.Join(dir, "taskkill.exe"), "/pid", strconv.Itoa(cmd.Process.Pid), "/t", "/f")
			kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err = kill.Run(); err == nil {
				return nil
			}
		}
		return cmd.Process.Kill()
	}
}
