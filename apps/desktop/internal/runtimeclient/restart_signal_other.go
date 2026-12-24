//go:build !darwin && !linux

package runtimeclient

import (
	"errors"
	"os"
	"os/exec"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// leaveTerminal hides the console Windows opens for the Runtime, which the desktop
// has none to share with. Closing that window would end the Runtime.
func leaveTerminal(cmd *exec.Cmd) { processes.ConfigureCommand(cmd) }

func signalRuntimeTermination(*os.Process) error {
	return errors.New("native graceful Runtime termination is not yet implemented on this platform")
}
