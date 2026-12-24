package providers

import (
	"context"
	"debug/pe"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
	"golang.org/x/sys/windows"
)

// RunAccountCommand finds name in the owned environment and signs in with it.
// Credential observation permits successful completion even if the CLI lingers
// or subsequently exits nonzero.
func RunAccountCommand(name string, args []string, options AccountCommandOptions) (string, error) {
	if name == "" || !filepath.IsAbs(options.Cwd) {
		return "", errors.New("command and absolute working directory required")
	}
	if options.Timeout < 0 {
		return "", errors.New("invalid Provider command limits")
	}
	program, err := resolveProgram(name, options.Cwd, options.Env)
	if err != nil {
		return "", err
	}
	if err := checkScriptArguments(program, args); err != nil {
		return "", err
	}
	command := program.Command(context.Background(), args...)
	// A process the command left behind can hold its output open.
	command.WaitDelay = time.Second
	return runAccountProcess(command, options, startAccountProcess)
}

// startAccountProcess starts a sign-in. The browser it opens can be the person's
// own, started by it, so neither ending the sign-in nor the Runtime closes that.
func startAccountProcess(command *exec.Cmd) (terminate, release func(), err error) {
	tree, err := processes.StartTree(command)
	if err != nil {
		return nil, nil, err
	}
	tree.Keep()
	return func() { endSignIn(tree, command.Process.Pid) }, tree.Release, nil
}

// endSignIn ends the CLI root and what it runs, but no program with windows nor
// what such a program started. It returns once they are gone, so that the files
// they had open can be deleted, or after a few seconds.
func endSignIn(tree *processes.Tree, root int) {
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		// Listed before the table, which then has each of them and its parent.
		running := tree.Processes()
		table, err := processes.Read(context.Background())
		if err != nil {
			tree.KillProcess(root)
			continue
		}
		parents := make(map[int]int, len(table))
		for _, row := range table {
			parents[row.PID] = row.ParentPID
		}
		windowed := map[int]bool{}
		for _, pid := range running {
			windowed[pid] = pid != root && windowedProgram(pid)
		}
		ended := true
		for _, pid := range running {
			kept, at := false, pid
			for range running { // A parent's PID may be in use again.
				if kept = windowed[at]; kept || at == root || !slices.Contains(running, at) {
					break
				}
				at = parents[at]
			}
			if !kept {
				tree.KillProcess(pid)
				ended = false
			}
		}
		if ended {
			return
		}
	}
}

// windowedProgram reports a process whose program has windows, not a console.
func windowedProgram(pid int) bool {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(process) }()
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if windows.QueryFullProcessImageName(process, 0, &buffer[0], &size) != nil {
		return false
	}
	file, err := pe.Open(windows.UTF16ToString(buffer[:size]))
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	switch header := file.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return header.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	case *pe.OptionalHeader32:
		return header.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	}
	return false
}
