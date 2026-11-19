//go:build !darwin && !linux

package codex

import "os/exec"

// Windows Job Object ownership is still required before enabling turns there.
func configureProcess(cmd *exec.Cmd) {}
func stopProcess(cmd *exec.Cmd)      { _ = cmd.Process.Kill() }
