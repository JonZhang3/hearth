package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// A Worktree runs each command once at a time, with no view open: running it
// again returns the live run instead of a second process, and every Chat may
// show its output. Deleting the saved command leaves that run going until it
// is stopped, and a finished run keeps its exit code.
func TestScriptRunIsSharedPerWorktreeAndStops(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "commands")
	root := t.TempDir()
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='commands'", root)
	sessions, err := NewOwnedSessionSnapshotStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	terminals := NewNativeTerminalService(storage, sessions, &RetiredTerminalTabs{})
	defer terminals.Close()
	scripts := NewScriptService(storage)
	scripts.AttachRuns(terminals, nil)
	create := func(name, command string) string {
		t.Helper()
		script, err := storage.CreateScript(c.ScriptCreateInput{ProjectID: "project", Name: name, Command: command, WorkingDirectory: "."})
		if err != nil {
			t.Fatal(err)
		}
		return script.ID
	}
	call := func(method, script string) (*c.ScriptRun, error) {
		params, _ := json.Marshal(c.ScriptRunInput{WorktreeID: "commands", ScriptID: script})
		value, err := scripts.Handle(context.Background(), c.Request{Method: method, Params: params})
		run, _ := value.(*c.ScriptRun)
		return run, err
	}
	server := create("server", "sleep 30")
	first, err := call("script.run.start", server)
	if err != nil || first == nil || first.State != "running" {
		t.Fatal("command did not start without a view", first, err)
	}
	again, err := call("script.run.start", server)
	if err != nil || again.StartedAt != first.StartedAt {
		t.Fatal("running a live command started a second process", again, err)
	}
	output := &c.TerminalTab{WorktreeTabBase: c.WorktreeTabBase{ID: first.TabID, Kind: "terminal", Title: "server", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, ActivePaneID: c.ScriptRunPaneID, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: c.ScriptRunPaneID}, Panes: []c.TerminalPaneConfig{{ID: c.ScriptRunPaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: "2026-01-01T00:00:00Z"}}}
	for _, chat := range []string{"first-chat", "second-chat"} {
		sessions.mu.Lock()
		view, err := sessions.newViewLocked("commands", chat)
		if err == nil {
			sessions.putViewLocked(view)
		}
		sessions.mu.Unlock()
		if err == nil {
			view, err = core.InsertWorktreeTab(view, output, "")
		}
		if err == nil {
			_, err = sessions.UpdateWorktree(view)
		}
		if err != nil {
			t.Fatal("a Chat could not show a command's output another Chat shows", err)
		}
	}
	running := func() int {
		terminals.mu.Lock()
		defer terminals.mu.Unlock()
		return len(terminals.commandTargetsLocked())
	}
	if running() != 1 {
		t.Fatal("a running command is missing from the Terminals stopped before quitting")
	}
	// Editing follows the rules for adding: a directory cannot leave the Worktree.
	if _, err := storage.UpdateScript(server, c.ScriptCreateInput{Name: "server", Command: "sleep 30", WorkingDirectory: "../elsewhere"}); err == nil {
		t.Fatal("an edit moved a command outside its Worktree")
	}
	// Deleting the saved command leaves the run it started alone.
	if err := storage.DeleteScript(server); err != nil {
		t.Fatal(err)
	}
	if running() != 1 {
		t.Fatal("deleting a command stopped its run")
	}
	stopped, err := call("script.run.stop", server)
	if err != nil || stopped == nil || stopped.State != "exited" || !stopped.Stopped {
		t.Fatal("stopping did not end the command as one the person stopped", stopped, err)
	}
	if running() != 0 {
		t.Fatal("a stopped command still counts as running")
	}
	if _, err := call("script.run.start", server); err == nil {
		t.Fatal("a deleted command ran again")
	}

	rerun := create("rerun", "sleep 30")
	for range 2 {
		if run, err := call("script.run.start", rerun); err != nil || run.State != "running" {
			t.Fatal("a stopped command could not run again", run, err)
		}
		if _, err := call("script.run.stop", rerun); err != nil {
			t.Fatal(err)
		}
	}

	quick := create("quick", "exit 3")
	if _, err = call("script.run.start", quick); err != nil {
		t.Fatal(err)
	}
	exited := func() *c.ScriptRun {
		for _, run := range scripts.runs.list("commands") {
			if run.ScriptID == quick && run.State == "exited" {
				return &run
			}
		}
		return nil
	}
	deadline := time.Now().Add(5 * time.Second)
	for exited() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if run := exited(); run == nil || run.Stopped || run.ExitCode == nil || *run.ExitCode != 3 {
		t.Fatal("a finished command was not reported with its exit code", run)
	}
}
