//go:build !darwin && !linux

package runtime

import "os/exec"

// Other platforms retain CommandContext cancellation; process-tree ownership
// needs platform validation before the corresponding lifecycle parity is accepted.
func configureProjectGit(command *exec.Cmd) {}
