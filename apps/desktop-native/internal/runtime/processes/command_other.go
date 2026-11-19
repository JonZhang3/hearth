//go:build !windows

package processes

import "os/exec"

func configureCommand(*exec.Cmd) {}
