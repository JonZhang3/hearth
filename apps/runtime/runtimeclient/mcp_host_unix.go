//go:build !windows

package runtimeclient

import (
	"fmt"
	"os"
	"os/exec"
)

func attachHostPipe(cmd *exec.Cmd, flag string, read, write *os.File) error {
	first := len(cmd.ExtraFiles) + 3
	cmd.ExtraFiles = append(cmd.ExtraFiles, read, write)
	cmd.Args = append(cmd.Args, fmt.Sprintf("--%s=%d,%d", flag, first, first+1))
	return nil
}
