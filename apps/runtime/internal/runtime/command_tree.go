package runtime

import "os/exec"

// runCommandTree runs cmd to its end. On Windows, cancelling its context also
// ends what it started, such as the CLI that a script of npm runs as its child.
func runCommandTree(cmd *exec.Cmd) error {
	if err := startCommandTree(cmd); err != nil {
		return err
	}
	defer releaseCommandTree(cmd)
	return cmd.Wait()
}
