//go:build !darwin && !linux

package runtimeclient

import (
	"os"
	"os/exec"

	"github.com/JonZhang3/hearth/internal/processes"
)

// leaveTerminal hides the console Windows opens for the Runtime, which the desktop
// has none to share with. Closing that window would end the Runtime.
func leaveTerminal(cmd *exec.Cmd) { processes.ConfigureCommand(cmd) }

// waitForeignProcess returns when a process that is no child has ended.
func waitForeignProcess(process *os.Process) { _, _ = process.Wait() }
