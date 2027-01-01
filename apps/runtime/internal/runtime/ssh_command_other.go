//go:build !windows

package runtime

import "os/exec"

func configureSSHCommand(*exec.Cmd) {}
