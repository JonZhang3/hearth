package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Codex runs its hooks in PowerShell or cmd, whichever the user has, and Hearth
// may be installed under a name with spaces. A command that one of them cannot
// start leaves the Terminal without status. An event the Runtime cannot take,
// as while it restarts, must reach the next one.
func TestCodexHookReportsFromEitherShell(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(root, "Program Files (x) & more", "hearth-runtime.exe")
	if err := os.MkdirAll(filepath.Dir(installed), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(own, installed); err != nil {
		t.Skipf("the test program cannot be linked: %v", err)
	}
	command := codexWindowsCommand(installed)
	for name, shell := range map[string]func() *exec.Cmd{
		"cmd": func() *exec.Cmd {
			cmd := exec.Command(windowsSystemProgram("cmd.exe"))
			cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /C "` + command + `"`}
			return cmd
		},
		"powershell": func() *exec.Cmd {
			return exec.Command(windowsSystemProgram("WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-Command", command)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, key := t.TempDir(), terminalKey{"worktree", "tab", "pane"}
			open := func() (*AgentHooks, string, []string) {
				hooks, err := NewAgentHooks(data)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(hooks.Close)
				token, env, err := hooks.registerPane("codex", key, "instance", nil)
				if err != nil {
					t.Fatal(err)
				}
				return hooks, token, env
			}
			report := func(env []string, event string) {
				t.Helper()
				cmd := shell()
				cmd.Env = append(os.Environ(), env...)
				cmd.Stdin = strings.NewReader(`{"hook_event_name":"` + event + `","session_id":"session"}`)
				if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
					t.Fatalf("%s: %v: %s", event, err, output)
				}
			}
			hooks, token, env := open()
			report(env, "UserPromptSubmit")
			if _, activity, _ := hooks.status(token); activity != "working" {
				t.Fatalf("a delivered event left the Terminal %q", activity)
			}
			hooks.Close()
			report(env, "Stop")
			hooks, token, _ = open()
			hooks.replay(token)
			if _, activity, _ := hooks.status(token); activity != "done" {
				t.Fatalf("an event without a Runtime left the Terminal %q", activity)
			}
		})
	}
}
