//go:build !darwin && !windows && !linux

package platform

import "os/exec"

func prepareExternalDiscoveryCommand(*exec.Cmd)       {}
func discoverExternalApplications() map[string]string { return map[string]string{} }
