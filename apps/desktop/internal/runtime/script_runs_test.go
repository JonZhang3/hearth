package runtime

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Worktree runs each command once at a time, with no view open: running it
// again returns the live run instead of a second process. Deleting the saved command leaves that run going until it
// is stopped, and a finished run keeps its exit code.
func TestScriptRunIsSharedPerWorktreeAndStops(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "commands")
	root := t.TempDir()
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='commands'", root)
	sessions, err := NewOwnedChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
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

// One saved command is shared by every Worktree of its Project, but only a
// Worktree that has its working directory can run it. The menu marks a
// command unavailable exactly when starting it there would be refused, so it
// never offers a command that cannot run, nor hides one that can.
func TestScriptAvailabilityMatchesStartPerWorktree(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "with", "without")
	with, without := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(with, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='with'", with)
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='without'", without)
	sessions, err := NewOwnedChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
	defer terminals.Close()
	scripts := NewScriptService(storage)
	scripts.AttachRuns(terminals, nil)
	web, err := storage.CreateScript(c.ScriptCreateInput{ProjectID: "project", Name: "web", Command: "sleep 30", WorkingDirectory: "web"})
	if err != nil {
		t.Fatal(err)
	}
	missing := func(worktree string) bool {
		t.Helper()
		params, _ := json.Marshal(map[string]string{"worktreeId": worktree})
		value, err := scripts.Handle(context.Background(), c.Request{Method: "script.availability", Params: params})
		list, _ := value.([]c.ScriptAvailability)
		if err != nil || len(list) != 1 || list[0].ScriptID != web.ID {
			t.Fatal("availability did not cover the Project's command", list, err)
		}
		return list[0].DirectoryMissing
	}
	// The command editor warns about a directory exactly when starting there
	// would fail: one reached through a link outside the checkout works.
	if err := createAccountLink(t.TempDir(), filepath.Join(with, "linked")); err != nil {
		t.Fatal(err)
	}
	for directory, want := range map[string]bool{"web": false, "linked": false, "absent": true, "../": true} {
		params, _ := json.Marshal(c.ScriptDirectoryInput{WorktreeID: "with", Directory: directory})
		value, err := scripts.Handle(context.Background(), c.Request{Method: "script.directory.check", Params: params})
		if result, _ := value.(c.ScriptDirectoryResult); err != nil || result.Missing != want {
			t.Fatalf("directory %q was reported missing: %v, want %v (%v)", directory, result.Missing, want, err)
		}
	}
	call := func(method, worktree string) (*c.ScriptRun, error) {
		params, _ := json.Marshal(c.ScriptRunInput{WorktreeID: worktree, ScriptID: web.ID})
		value, err := scripts.Handle(context.Background(), c.Request{Method: method, Params: params})
		run, _ := value.(*c.ScriptRun)
		return run, err
	}
	if !missing("without") {
		t.Fatal("a Worktree without the working directory offered the command")
	}
	if _, err := call("script.run.start", "without"); err == nil {
		t.Fatal("a command started in a Worktree without its working directory")
	}
	if missing("with") {
		t.Fatal("a Worktree with the working directory hid the command")
	}
	if run, err := call("script.run.start", "with"); err != nil || run == nil || run.State != "running" {
		t.Fatal("an available command did not start", run, err)
	}
	if _, err := call("script.run.stop", "with"); err != nil {
		t.Fatal(err)
	}
}

// sshHostFixture is a desktop with one Worktree on an SSH host, each with its
// own storage, joined by the Relay's protocol.
type sshHostFixture struct {
	ctx                     context.Context
	desktopStore, hostStore *SQLiteStorage
	hostRoot                string
	target                  *c.SSHTarget
}

func newSSHHostFixture(t *testing.T) *sshHostFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	desktopStore, _ := sqliteFixture(t)
	hostStore, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, desktopStore, "worktree")
	seedSQLiteWorktrees(t, hostStore, "worktree")
	hostRoot := t.TempDir()
	sqliteExec(t, desktopStore, `UPDATE worktrees SET path='/only/on/the/host' WHERE id='worktree'`)
	sqliteExec(t, hostStore, `UPDATE worktrees SET path=? WHERE id='worktree'`, hostRoot)
	target, err := NewSSHTargetManager(desktopStore).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "host.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: hostRoot, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, desktopStore, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(binding.Host), target.ID)
	return &sshHostFixture{ctx, desktopStore, hostStore, hostRoot, target}
}

// connect serves the host's requests with handle and returns the desktop's end.
func (f *sshHostFixture) connect(t *testing.T, capability string, handle func(context.Context, c.Request) (any, error), more ...string) *RemoteRPCClient {
	t.Helper()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = receipts.Close() })
	hello := relayTestHello()
	hello.Capabilities = append(append(hello.Capabilities, "shell", capability), more...)
	server, err := NewRemoteRelayServer(hello, receipts, handle)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Events.Close)
	local, peer := net.Pipe()
	go func() { _ = server.Serve(peer); _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	t.Cleanup(client.Close)
	if _, err := client.Ready(f.ctx); err != nil {
		t.Fatal(err)
	}
	return client
}

// A command of a Project on an SSH host runs there, in that host's checkout,
// though the command itself is saved on the desktop. The desktop follows and
// stops the host's run, and never starts one of its own.
func TestCommandRunsOnTheHostThatOwnsTheWorktree(t *testing.T) {
	t.Parallel()
	f := newSSHHostFixture(t)
	desktopStore, hostRoot, target, ctx := f.desktopStore, f.hostRoot, f.target, f.ctx
	if err := os.Mkdir(filepath.Join(hostRoot, "app"), 0755); err != nil {
		t.Fatal(err)
	}
	service := func(storage *SQLiteStorage) *ScriptService {
		sessions, err := NewOwnedChatViewStore(storage, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
		t.Cleanup(func() { terminals.Close(); _ = sessions.Close() })
		scripts := NewScriptService(storage)
		scripts.AttachRuns(terminals, nil)
		return scripts
	}
	host, desktop := service(f.hostStore), service(desktopStore)
	client := f.connect(t, RemoteScriptRunsCapability, host.HandleHosted)
	desktop.AttachRelay(func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			t.Fatal("wrong host selected")
		}
		return client, nil
	})
	desktop.AttachConnected(func(string) *RemoteRPCClient { return client })
	script, err := desktopStore.CreateScript(c.ScriptCreateInput{ProjectID: "project", Name: "server", Command: "pwd > ran; exec sleep 30", WorkingDirectory: "app"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method string) any {
		t.Helper()
		params, _ := json.Marshal(c.ScriptRunInput{WorktreeID: "worktree", ScriptID: script.ID})
		value, err := desktop.Handle(ctx, c.Request{Method: method, Params: params})
		if err != nil {
			t.Fatal(method, err)
		}
		return value
	}
	if list := call("script.availability").([]c.ScriptAvailability); len(list) != 1 || list[0].DirectoryMissing {
		t.Fatal("the working directory was not looked for on the host", list)
	}
	if run := call("script.run.start").(*c.ScriptRun); run.State != "running" {
		t.Fatal("the command did not start", run)
	}
	for !fileExists(filepath.Join(hostRoot, "app", "ran")) {
		if ctx.Err() != nil {
			t.Fatal("the command did not run in the host's checkout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(desktop.runs.list("worktree")) != 0 || len(host.runs.list("worktree")) != 1 {
		t.Fatal("the run is not the host's alone")
	}
	// Removing the Project asks about the host's runs and ends them.
	if live, err := desktop.running(ctx, "worktree"); err != nil || len(live) != 1 {
		t.Fatal("the host's live run is not listed", live, err)
	}
	if err := desktop.stopAll(ctx, "worktree"); err != nil {
		t.Fatal(err)
	}
	if runs := call("script.run.list").([]c.ScriptRun); len(runs) != 1 || runs[0].State != "exited" || !runs[0].Stopped {
		t.Fatal("the host's command did not stop", runs)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
