package runtime

import (
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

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

// endStrayCommands ends what cmd started since, once cmd has stopped it, and
// lost track of. A CLI ends a command by following parents, but Git Bash leaves
// what it runs without one. What cmd still has as a descendant is its own.
func endStrayCommands(cmd *exec.Cmd, since time.Time) {
	value, ok := commandTrees.Load(cmd)
	if !ok {
		return
	}
	tree, root := value.(*processes.Tree), cmd.Process.Pid
	// The CLI may still be ending the shell. Ending what the shell waits for
	// first would let it go on to its next command.
	settled, deadline := time.Now().Add(500*time.Millisecond), time.Now().Add(2*time.Second)
	for ; time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		// Listed before the table, which then has each of them and its parent.
		running := tree.Processes()
		table, ok := processTable()
		if !ok {
			return
		}
		parents := make(map[int]int, len(table))
		for _, row := range table {
			parents[row.pid] = row.ppid
		}
		started, owned := map[int]int64{}, 0
		var strays []int
		for _, pid := range running {
			start := processStartMicros(pid)
			if pid == root || start < since.UnixMicro() {
				continue
			}
			ancestor := parents[pid]
			for ancestor != 0 && ancestor != root {
				ancestor = parents[ancestor]
			}
			if ancestor == root {
				owned++
				continue
			}
			started[pid] = start
			strays = append(strays, pid)
		}
		if owned > 0 && time.Now().Before(settled) {
			continue
		}
		if len(strays) == 0 {
			return
		}
		slices.SortFunc(strays, func(a, b int) int { return int(started[a] - started[b]) })
		for _, pid := range strays {
			tree.KillProcess(pid)
		}
	}
}

// letSave gives the CLI time to save its conversation, as Windows has no request
// to stop. It exits once its input closes, unless a command still runs.
func (p *lineProcess) letSave() {
	_ = p.in.Close()
	p.gone(500 * time.Millisecond)
}
