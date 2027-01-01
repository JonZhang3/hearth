//go:build !windows

package runtime

import "syscall"

func terminateProcess(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
