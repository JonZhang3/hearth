package runtime

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/plugins/terminal"
)

// Windows names no foreground process, so a shell is busy when it has a child.
// Closing a Terminal must ask before it ends a running command, must end the
// command with it, and must not ask at an idle prompt.
func TestWindowsShellAsksBeforeEndingItsCommand(t *testing.T) {
	t.Setenv("USERPROFILE", t.TempDir())
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store)
	dir := t.TempDir()
	sqliteExec(t, store, "UPDATE project_host_bindings SET root_path = ? WHERE id = 'binding'", dir)
	sqliteExec(t, store, "INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('shell-test','project','binding',?,1,'available')", dir)
	session, err := core.CreateBlankChatView("shell-test")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"idle", "busy"} {
		session, err = core.InsertViewSidebarTab(session, &c.TerminalTab{
			ViewTabBase:  c.ViewTabBase{ID: id, Kind: "terminal", Title: id, Status: "ready", CreatedAt: chatNow()},
			ActivePaneID: id,
			Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: id},
			Panes:        []c.TerminalPaneConfig{{ID: id, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: chatNow()}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveChatViewSnapshots([]*c.ChatView{session}); err != nil {
		t.Fatal(err)
	}
	snapshots, err := NewChatViewStore(store, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = snapshots.Close() })
	service := NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
	t.Cleanup(service.Close)
	call := func(method, id, input string, confirmed bool) any {
		t.Helper()
		params, err := json.Marshal(c.TerminalRequest{WorktreeID: "shell-test", TabID: id, PaneID: id, StreamID: "view", Data: []byte(input), ConfirmedRunningProcess: confirmed})
		if err != nil {
			t.Fatal(err)
		}
		result, err := service.Handle(t.Context(), c.Request{Method: "terminal." + method, Params: params})
		if err != nil {
			t.Fatal(method, err)
		}
		return result
	}
	// open starts a shell and returns its pane once the shell takes input.
	open := func(id string) *terminalPane {
		t.Helper()
		call("attach", id, "", false)
		pane := service.panes[terminalKey{"shell-test", id, id}]
		waitUntil(t, "the shell shows its prompt", func() bool {
			call("frame", id, "", false)
			_, active := inspectTerminalProcess(t.Context(), pane.term.ProcessID())
			return len(pane.term.Text()) > 0 && !active
		})
		return pane
	}

	idle := open("idle")
	if asked := call("close", "idle", "", false).(c.TerminalCloseResult); len(asked.Processes) != 0 {
		t.Fatal("closing an idle shell asked for confirmation", asked)
	}
	select {
	case <-idle.term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the idle shell kept running")
	}

	busy := open("busy")
	call("input", "busy", "ping -n 120 127.0.0.1\r", false)
	command := 0
	waitUntil(t, "the command runs", func() bool {
		rows, _ := processTable()
		for _, row := range rows {
			if row.ppid == busy.term.ProcessID() {
				command = row.pid
			}
		}
		return command != 0
	})
	if asked := call("close", "busy", "", false).(c.TerminalCloseResult); len(asked.Processes) != 1 {
		t.Fatal("closing a shell with a running command did not ask", asked)
	}
	select {
	case <-busy.term.Done():
		t.Fatal("the shell ended before the user confirmed")
	default:
	}
	call("close", "busy", "", true)
	waitUntil(t, "the command ends with its Terminal", func() bool {
		rows, _ := processTable()
		return !slices.ContainsFunc(rows, func(row processRow) bool { return row.pid == command })
	})
}

// A program that is just starting can miss the close of its console, and would
// run on with no window to end it from.
func TestWindowsClosedTerminalEndsAStartingProgram(t *testing.T) {
	program := fakeProgram(t, filepath.Join(t.TempDir(), "program"), "#!/bin/sh\nprintf ready\nexec /bin/sleep 120\n")
	// sleeping lists the running sleep programs. Earlier tests may have some.
	sleeping := func() map[int]bool {
		rows, _ := processTable()
		found := map[int]bool{}
		for _, row := range rows {
			if strings.EqualFold(filepath.Base(row.exe), "sleep.exe") {
				found[row.pid] = true
			}
		}
		return found
	}
	before := sleeping()
	for range 4 {
		term, err := terminal.New(terminal.Options{Command: []string{program}, Dir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		pane := &terminalPane{term: term}
		// Close at once: some milliseconds later the program is not missed.
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(string(term.Snapshot()), "ready"); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the program did not start")
			}
		}
		select {
		case <-pane.close():
		case <-time.After(10 * time.Second):
			t.Fatal("the closed Terminal did not end")
		}
		for pid := range sleeping() {
			if !before[pid] {
				t.Fatal("a program outlived its Terminal", pid)
			}
		}
	}
}
