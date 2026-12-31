//go:build !windows

package runtime

import "os/exec"

func runNotebookProcess(cmd *exec.Cmd) error {
	configureProjectGit(cmd)
	return cmd.Run()
}
