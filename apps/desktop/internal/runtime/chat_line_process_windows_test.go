package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/sys/windows"
)

// Run as a Provider, the test binary starts a command and ignores its input
// closing, as Claude does while a command runs.
func init() {
	switch os.Getenv("HEARTH_LINE_PROCESS_FIXTURE") {
	case "provider":
		command := exec.Command(os.Args[0])
		command.Env = append(os.Environ(), "HEARTH_LINE_PROCESS_FIXTURE=command")
		if command.Start() != nil {
			os.Exit(2)
		}
		fmt.Println(command.Process.Pid)
		time.Sleep(time.Minute)
		os.Exit(0)
	case "command":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// Stopping a Chat or closing Hearth must also stop the commands its Provider
// runs, which could otherwise go on changing the Worktree.
func TestStoppedLineProcessEndsItsCommands(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := environmentMap()
	env["HEARTH_LINE_PROCESS_FIXTURE"] = "provider"
	service := &ChatService{resources: NewWorktreeResources()}
	p, err := service.startLineProcess(c.ChatThread{ID: "thread"}, c.ProviderInstanceConfig{Kind: "claude", BinaryPath: binary}, t.TempDir(), env, nil, mcpLaunch{cleanup: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	var pid int
	select {
	case line := <-p.lines:
		if pid, err = strconv.Atoi(string(line)); err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not start")
	}
	command, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(command) }()
	p.end()
	if ended, _ := windows.WaitForSingleObject(command, 0); ended != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(command, 1)
		t.Fatal("the command kept running after its Chat stopped")
	}
	if _, kept := commandTrees.Load(p.cmd); kept {
		t.Fatal("the ended process is still owned")
	}
}
