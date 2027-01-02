//go:build !windows

package runtime

import (
	"os"
	"os/exec"
	"syscall"
)

// runMcpCommand replaces this process with the server.
func runMcpCommand(command string, args []string) error {
	path, err := exec.LookPath(command)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{command}, args...), os.Environ())
}
