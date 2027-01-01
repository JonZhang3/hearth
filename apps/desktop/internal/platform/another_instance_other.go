//go:build !darwin && !windows

package platform

import (
	"os"
	"os/exec"
)

// RunAnotherInstance starts this program once more, beside this process, and
// returns when the new one has ended.
func RunAnotherInstance(arguments []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, arguments...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	return command.Run()
}
