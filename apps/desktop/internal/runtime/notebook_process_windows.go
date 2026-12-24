package runtime

import (
	"os/exec"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// runNotebookProcess runs cmd to its end, and ends it with everything it started
// when cmd's context does. What it leaves running when it exits by itself stays.
func runNotebookProcess(cmd *exec.Cmd) error {
	tree, err := processes.StartTree(cmd)
	if err != nil {
		return err
	}
	defer tree.Release()
	return cmd.Wait()
}
