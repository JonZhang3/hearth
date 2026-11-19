//go:build !unix && !windows

package mcphost

import "os"

func inheritedMcpFile(fd uintptr, name string) *os.File { return os.NewFile(fd, name) }
