//go:build !windows

package processes

import "os/exec"

// ConfigureCommand keeps a background command from showing a console window.
func ConfigureCommand(*exec.Cmd) {}
