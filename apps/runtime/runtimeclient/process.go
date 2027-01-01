package runtimeclient

import (
	"os"
	"os/exec"
	"sync"
)

// runtimeProcess is the process of a Runtime. This program started it, or found
// it running.
type runtimeProcess struct {
	pid    int
	exited chan struct{} // Closes when the process has ended.
	mu     sync.Mutex
	code   int // The exit status, or -1 while unknown.
}

// startProcess starts cmd and waits for its end in the background.
func startProcess(cmd *exec.Cmd) (*runtimeProcess, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	process := &runtimeProcess{pid: cmd.Process.Pid, exited: make(chan struct{}), code: -1}
	go func() {
		_ = cmd.Wait()
		process.mu.Lock()
		process.code = cmd.ProcessState.ExitCode()
		process.mu.Unlock()
		close(process.exited)
	}()
	return process, nil
}

// findProcess watches a Runtime another program started.
func findProcess(pid int) *runtimeProcess {
	process := &runtimeProcess{pid: pid, exited: make(chan struct{}), code: -1}
	go func() {
		defer close(process.exited)
		if found, err := os.FindProcess(pid); err == nil {
			waitForeignProcess(found)
			_ = found.Release()
		}
	}()
	return process
}

// exitCode returns the exit status, or -1 if it is not known.
func (p *runtimeProcess) exitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

func (p *runtimeProcess) kill() error {
	process, err := os.FindProcess(p.pid)
	if err != nil {
		return err
	}
	defer func() { _ = process.Release() }()
	return process.Kill()
}
