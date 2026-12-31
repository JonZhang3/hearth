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
	"github.com/google/uuid"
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
	case "busy provider":
		// It starts one short program after another, as an extension may, and
		// tells when one did not end by itself.
		fmt.Println("ready")
		for {
			if err := exec.Command("cmd.exe", "/d", "/c", "exit 0").Run(); err != nil {
				_ = os.WriteFile("stopped", []byte(err.Error()), 0o600)
				time.Sleep(time.Minute)
			}
		}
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
	if ended, _ := windows.WaitForSingleObject(command, 1000); ended != windows.WAIT_OBJECT_0 {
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

// What a CLI starts while Hearth looks for strays is still the CLI's own.
func TestStoppedReplyKeepsWhatTheProviderStarts(t *testing.T) {
	dir := t.TempDir()
	reply := time.Now()
	p, read := startFixtureProvider(t, "busy provider", dir)
	read()
	for range 6 {
		endStrayCommands(p.cmd, reply)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "stopped")); err == nil {
		t.Fatalf("a program the Provider had just started was ended: %s", raw)
	}
}

// A CLI in an administrator's terminal lets this user read only what Windows
// tells about every process. It writes its session all the same.
func TestProtectedProviderIsAnotherWriter(t *testing.T) {
	account, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	protect := func(cmd *exec.Cmd) {
		t.Helper()
		rules, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;0x%x;;;%s)", windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, account.User.Sid))
		if err != nil {
			t.Fatal(err)
		}
		list, _, err := rules.DACL()
		if err != nil {
			t.Fatal(err)
		}
		process, err := windows.OpenProcess(windows.WRITE_DAC, false, uint32(cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = windows.CloseHandle(process) }()
		if err := windows.SetSecurityInfo(process, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, list, nil); err != nil {
			t.Fatal(err)
		}
		if other, err := windows.OpenProcess(windows.PROCESS_VM_READ, false, uint32(cmd.Process.Pid)); err == nil {
			_ = windows.CloseHandle(other)
			t.Skip("this user reads every process")
		}
	}
	dir, session := t.TempDir(), uuid.NewString()
	protect(startSessionWriter(t, dir, "claude", "--resume", session))
	protect(startSessionWriter(t, dir, filepath.Join("node_modules", "@earendil-works", "pi-coding-agent", "dist", "cli.js")))
	if status := fileSessionAccess(t.Context(), "claude", session, dir, 0); status != "occupied" {
		t.Errorf("Claude's session reads as %s, want occupied", status)
	}
	if status := fileSessionAccess(t.Context(), "claude", uuid.NewString(), dir, 0); status != "available" {
		t.Errorf("another Claude session reads as %s, want available", status)
	}
	if status := fileSessionAccess(t.Context(), "pi", "session.jsonl", dir, 0); status != "unknown" {
		t.Errorf("a session of Pi's directory reads as %s, want unknown", status)
	}
}

// Windows gives an ended parent's PID to a later process, and system processes
// hide when they started. Parents must still never form a loop, which would
// keep a Chat from ever resuming.
func TestReusedParentCannotCloseALoop(t *testing.T) {
	// The desktop's broker took the PID of wininit's ended parent.
	rows := []processRow{{pid: 10, ppid: 30}, {pid: 20, ppid: 10}, {pid: 30, ppid: 20}, {pid: 40, ppid: 30}, {pid: 50, ppid: 40}}
	dropUnconfirmedParents(rows, map[int]int64{30: 300, 40: 400, 50: 500})
	parents := map[int]int{}
	for _, row := range rows {
		parents[row.pid] = row.ppid
	}
	for _, row := range rows {
		pid := row.pid
		for range rows {
			pid = parents[pid]
		}
		if pid != 0 {
			t.Fatalf("the parents of %d never end: %v", row.pid, parents)
		}
	}
	if parents[50] != 40 || parents[40] != 30 {
		t.Fatalf("a parent that started first was lost: %v", parents)
	}
}
