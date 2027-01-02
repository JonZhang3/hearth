package runtime

import (
	"os"
	"os/exec"
)

// runMcpCommand runs the server until it ends. The server and all it starts end with
// this process, which the agent may simply kill.
func runMcpCommand(command string, args []string) error {
	cmd := exec.Command(command, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := startCommandTree(cmd); err != nil {
		return err
	}
	defer signalProcessGroup(cmd, 0)
	return cmd.Wait()
}
