package runtime

import (
	"os/exec"
	"sync"
	"syscall"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// commandTrees holds the process tree of each command startCommandTree
// started, until releaseCommandTree.
var commandTrees sync.Map // *exec.Cmd to *processes.Tree

func startCommandTree(cmd *exec.Cmd) error {
	tree, err := processes.StartTree(cmd)
	if err == nil {
		commandTrees.Store(cmd, tree)
	}
	return err
}

// releaseCommandTree gives up a command that ended. What it left running when
// it exited by itself stays.
func releaseCommandTree(cmd *exec.Cmd) {
	if tree, ok := commandTrees.LoadAndDelete(cmd); ok {
		tree.(*processes.Tree).Release()
	}
}

// Every command gets its own tree when it starts.
func ownProcessGroup(*exec.Cmd) {}

// Windows cannot ask a process without a window to stop, so any signal ends
// the tree.
func signalProcessGroup(cmd *exec.Cmd, _ syscall.Signal) {
	if tree, ok := commandTrees.Load(cmd); ok {
		tree.(*processes.Tree).Kill()
	}
}

func processGroupGone(cmd *exec.Cmd) bool {
	tree, ok := commandTrees.Load(cmd)
	return !ok || tree.(*processes.Tree).Gone()
}
