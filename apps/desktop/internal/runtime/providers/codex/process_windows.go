package codex

import (
	"os/exec"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// startProcess starts cmd and returns what ends it with the tools it started.
// Windows has no request to stop, but the app-server exits when its input
// closes, so it gets the time for that.
func startProcess(cmd *exec.Cmd) (func(exited <-chan struct{}), error) {
	tree, err := processes.StartTree(cmd)
	if err != nil {
		return nil, err
	}
	return func(exited <-chan struct{}) {
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
		}
		tree.Close()
	}, nil
}
