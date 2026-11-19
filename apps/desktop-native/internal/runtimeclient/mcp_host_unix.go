//go:build !windows

package runtimeclient

import (
	"os"
	"os/exec"
)

func attachMcpHost(cmd *exec.Cmd, read, write *os.File) error {
	cmd.ExtraFiles = []*os.File{read, write}
	cmd.Args = append(cmd.Args, "--mcp-host=3,4")
	return nil
}
