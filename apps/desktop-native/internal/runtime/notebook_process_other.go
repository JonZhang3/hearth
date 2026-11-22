//go:build !windows

package runtime

import "os/exec"

func configureNotebookProcess(cmd *exec.Cmd) { configureProjectGit(cmd) }
