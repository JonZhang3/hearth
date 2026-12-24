package runtime

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	case "session writer":
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case "saving provider":
		// Like Claude, it writes the last of the conversation late.
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		time.Sleep(100 * time.Millisecond)
		_ = os.WriteFile("saved", nil, 0o600)
		os.Exit(0)
	case "shell provider":
		// For each line it runs a command as Git Bash does, whose own process
		// ends and leaves the command without a parent.
		for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
			shell := exec.Command(os.Args[0])
			shell.Env = append(os.Environ(), "HEARTH_LINE_PROCESS_FIXTURE=shell")
			output, err := shell.Output()
			if err != nil {
				os.Exit(2)
			}
			fmt.Print(string(output))
		}
		os.Exit(0)
	case "shell":
		command := exec.Command(os.Args[0])
		command.Env = append(os.Environ(), "HEARTH_LINE_PROCESS_FIXTURE=command")
		if command.Start() != nil {
			os.Exit(2)
		}
		fmt.Println(command.Process.Pid)
		os.Exit(0)
	case "command":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// Stopping a Chat or closing Hearth must also stop the commands its Provider
// runs, which could otherwise go on changing the Worktree.
func TestStoppedLineProcessEndsItsCommands(t *testing.T) {
	p, read := startFixtureProvider(t, "provider", t.TempDir())
	pid, err := strconv.Atoi(read())
	if err != nil {
		t.Fatal(err)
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

// startFixtureProvider runs the test binary as the Provider fixture in dir.
func startFixtureProvider(t *testing.T, fixture, dir string) (*lineProcess, func() string) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := environmentMap()
	env["HEARTH_LINE_PROCESS_FIXTURE"] = fixture
	service := &ChatService{resources: NewWorktreeResources()}
	p, err := service.startLineProcess(c.ChatThread{ID: "thread"}, c.ProviderInstanceConfig{Kind: "claude", BinaryPath: binary}, dir, env, nil, mcpLaunch{cleanup: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.end)
	return p, func() string {
		t.Helper()
		select {
		case line := <-p.lines:
			return string(line)
		case <-time.After(10 * time.Second):
			t.Fatal("the Provider said nothing")
			return ""
		}
	}
}

// Stopping a reply must end the command it runs, which could otherwise go on
// changing the Worktree. A server that an earlier reply started is still in use.
func TestStoppedReplyEndsOnlyItsOwnCommand(t *testing.T) {
	p, read := startFixtureProvider(t, "shell provider", t.TempDir())
	run := func() int {
		t.Helper()
		if err := p.send(map[string]any{}); err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(read())
		if err != nil || processStartMicros(pid) == 0 {
			t.Fatalf("the command did not start: %v", err)
		}
		return pid
	}
	server := run()
	time.Sleep(20 * time.Millisecond)
	reply := time.Now()
	command := run()
	endStrayCommands(p.cmd, reply)
	time.Sleep(100 * time.Millisecond)
	running := map[int]bool{}
	table, _ := processTable()
	for _, row := range table {
		running[row.pid] = true
	}
	if running[command] || !running[server] || !p.alive() {
		t.Fatalf("after stopping: command %t, earlier server %t, Provider %t; want only the last two running", running[command], running[server], p.alive())
	}
}

// The next message resumes the conversation from what the CLI saved, so ending
// the CLI must not lose what the Chat already shows.
func TestEndedLineProcessSavesItsConversation(t *testing.T) {
	dir := t.TempDir()
	p, read := startFixtureProvider(t, "saving provider", dir)
	read()
	p.end()
	if _, err := os.Stat(filepath.Join(dir, "saved")); err != nil {
		t.Fatalf("the conversation was not saved: %v", err)
	}
}
