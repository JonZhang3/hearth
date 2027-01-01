package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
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
	// A command from a reply runs there as well, for the same Chat.
	reply := c.ReplyCommand{ThreadID: "chat", MessageID: "message", Command: "pwd > replied"}
	params, _ := json.Marshal(c.ScriptRunInput{WorktreeID: "worktree", ScriptID: c.ReplyCommandID("chat", "message", 0, reply.Command), Reply: &reply})
	if _, err := desktop.Handle(ctx, c.Request{Method: "script.run.start", Params: params}); err != nil {
		t.Fatal(err)
	}
	for !fileExists(filepath.Join(hostRoot, "replied")) {
		if ctx.Err() != nil {
			t.Fatal("the reply's command did not run in the host's checkout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runs := host.runs.list("worktree"); len(desktop.runs.list("worktree")) != 0 || !slices.ContainsFunc(runs, func(run c.ScriptRun) bool { return run.ThreadID == "chat" }) {
		t.Fatal("the host does not know the Chat its command belongs to", runs)
	}
	// The desktop knows when nobody looks at the output, which the host keeps.
	key := scriptRunKey{"worktree", c.ReplyCommandID("chat", "message", 0, reply.Command)}
	waitUntil(t, "the host's command ended", func() bool { return host.runs.get(key).State == "exited" })
	// This desktop was not there when the command ended, so it learns that from
	// the host's list.
	events, err := NewRuntimeEventBus("test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(desktop.releaseOutputAfter(10*time.Millisecond, events, desktop.runs.terminals.sessions))
	call("script.run.list")
	waitUntil(t, "the host released the output", func() bool { return host.runs.get(key).OutputReleased })
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A command run from a reply gives its result to that Chat's agent once, when
// it succeeds and when it fails, and after the current Turn when the agent is
// busy. The agent gets nothing of a command the person stopped or interrupted, and
// output with a suspected secret only when the person agrees, and then masked. A
// result the agent could not take can be handed over again. One that comes while
// the agent carries out a plan waits for its end, and one for a reply that was
// taken back is not sent by itself.
func TestReplyCommandHandsItsResultToTheAgent(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("the commands are written for a POSIX shell")
	}
	agent := switchStandIns[0]
	f := newSwitchFixture(t, agent)
	seedReply(t, f.storage, c.ChatMessage{ID: "message"})
	terminals := NewTerminalService(f.storage, sqliteChatViews(t, f.storage), &RetiredTerminalTabs{})
	t.Cleanup(terminals.Close)
	scripts := NewScriptService(f.storage)
	scripts.AttachRuns(terminals, nil)
	scripts.AttachChats(f.service)

	call := func(method string, input c.ScriptRunInput) *c.ScriptRun {
		t.Helper()
		params, _ := json.Marshal(input)
		value, err := scripts.Handle(t.Context(), c.Request{Method: method, Params: params})
		if err != nil {
			t.Fatal(method, err)
		}
		run, _ := value.(*c.ScriptRun)
		return run
	}
	position, reply := 0, "message"
	start := func(command string) c.ScriptRunInput {
		t.Helper()
		position++
		input := c.ScriptRunInput{WorktreeID: "ws", ScriptID: c.ReplyCommandID("chat", "message", position, command), Reply: &c.ReplyCommand{ThreadID: "chat", MessageID: reply, Command: command}}
		if run := call("script.run.start", input); run.State != "running" || run.ThreadID != "chat" {
			t.Fatal("the reply's command did not start for its Chat", run)
		}
		return c.ScriptRunInput{WorktreeID: input.WorktreeID, ScriptID: input.ScriptID}
	}
	settled := func(input c.ScriptRunInput, want c.ScriptHandover) *c.ScriptRun {
		t.Helper()
		key := scriptRunKey{input.WorktreeID, input.ScriptID}
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			run := scripts.runs.get(key)
			if run.State == "exited" && run.Handover == want {
				return run
			}
			if time.Now().After(deadline) {
				t.Fatalf("the result's handover is %+v, want %q", run, want)
			}
		}
	}
	// received waits until the agent took count messages, and reads the last.
	received := func(count int) c.CommandResult {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); len(f.prompts(agent)) < count; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("the agent took %d messages, want %d", len(f.prompts(agent)), count)
			}
		}
		prompts := f.prompts(agent)
		result, ok := c.ReadCommandResult(prompts[count-1].Text)
		if !ok || len(prompts) != count {
			t.Fatalf("the agent did not get one command result: %+v", prompts)
		}
		return result
	}

	settled(start("echo built"), c.ScriptHandoverSent)
	if result := received(1); result.Command != "echo built" || result.ExitCode != 0 || result.Output != "built" {
		t.Fatalf("the agent got another result: %+v", result)
	}

	// The agent still works on the failure when the next command ends.
	release := f.mark(agent, "hold")
	settled(start("echo broken >&2; exit 3"), c.ScriptHandoverSent)
	if result := received(2); result.ExitCode != 3 || result.Output != "broken" {
		t.Fatalf("the agent did not learn of the failure: %+v", result)
	}
	settled(start("echo later"), c.ScriptHandoverSent)
	if count := len(f.prompts(agent)); count != 2 {
		t.Fatal("a result interrupted the running Turn", count)
	}
	release()
	if result := received(3); result.Output != "later" {
		t.Fatalf("the waiting result was lost: %+v", result)
	}

	stopped := start("echo started; sleep 30")
	// Closing the Chat first asks about the command that still runs for it.
	resources := NewChatResources(f.storage, sqliteChatViews(t, f.storage), terminals, scripts, NewWebServerMonitor(nil, f.storage, NewWorktreeResources()), nil)
	ending, err := resources.inspectEnding(t.Context(), c.ChatResourcesRequest{WorktreeID: "ws", ThreadID: "chat"})
	if err != nil || len(ending.Commands) != 1 || ending.Commands[0].ScriptID != stopped.ScriptID {
		t.Fatal("closing the Chat would leave its command running", ending, err)
	}
	if run := call("script.run.stop", stopped); !run.Stopped || run.Handover != "" {
		t.Fatal("a stopped command's result was handed over", run)
	}
	settled(start("exit 130"), c.ScriptHandoverHeld)

	const token = "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	secret := start("echo login " + token + " ok")
	if run := settled(secret, c.ScriptHandoverHeld); !run.SecretsMasked {
		t.Fatal("the person is not told of the suspected secret", run)
	}
	if count := len(f.prompts(agent)); count != 3 {
		t.Fatal("a result was sent without the person's agreement", count)
	}
	for range 2 { // A second click must not send it twice.
		if run := call("script.run.handOver", secret); run.Handover != c.ScriptHandoverSent {
			t.Fatal("the agreed result was not handed over", run)
		}
	}
	if result := received(4); result.Output != "login "+maskedSecret+" ok" || !result.SecretsMasked {
		t.Fatalf("the agent got the secret: %+v", result)
	}

	// The Chat accepts the message, but the agent cannot take it.
	accept := f.mark(agent, "refuse")
	lost := start("echo again")
	settled(lost, c.ScriptHandoverFailed)
	accept()
	call("script.run.handOver", lost)
	if result := received(5); result.Output != "again" {
		t.Fatalf("the lost result was not handed over again: %+v", result)
	}
	settled(lost, c.ScriptHandoverSent)
	waitUntil(t, "the agent is done with it", func() bool { return !f.service.working("chat") })

	// The agent carries out an accepted plan when the command ends.
	plan := chatPlanSource{ThreadID: "chat", MessageID: "plan", RequestID: "decision"}
	seedReply(t, f.storage, c.ChatMessage{ID: plan.MessageID, ProposedPlan: true})
	if err := f.storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: plan.RequestID, MessageID: plan.MessageID, TurnID: "planning"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release = f.mark(agent, "hold")
	document, _ := json.Marshal(map[string]chatPlanSource{"sourcePlan": plan})
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "implement", MessageID: "implement", Content: "Implement the plan", CreatedAt: chatNow(), Document: document}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the agent carried out the plan", func() bool { return len(f.prompts(agent)) == 6 })
	settled(start("echo meanwhile"), c.ScriptHandoverSent)
	release()
	if result := received(7); result.Output != "meanwhile" {
		t.Fatalf("the result did not reach the agent after the plan: %+v", result)
	}

	// A reply that was taken back is nothing the agent still knows of.
	reply = "taken back"
	settled(start("echo late"), c.ScriptHandoverHeld)
}

// seedReply adds a finished reply of the agent to Chat "chat".
func seedReply(t *testing.T, storage *SQLiteStorage, message c.ChatMessage) {
	t.Helper()
	message.ThreadID, message.LogicalTurnID, message.Role, message.Status, message.Stream = "chat", "planning", "assistant", "done", "assistant"
	message.Content, message.CreatedAt, message.UpdatedAt = "a reply", chatNow(), chatNow()
	if err := storage.mutateChat("chat", func(_ *c.ChatThread, write *chatWrite) error {
		write.Messages = append(write.Messages, message)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The output of a reply's command can be long, so it must not stay in memory
// for good, nor go while the person still looks at it.
func TestReplyCommandOutputGoesOnceNobodyLooks(t *testing.T) {
	t.Parallel()
	if goruntime.GOOS == "windows" {
		t.Skip("the commands are written for a POSIX shell")
	}
	f := newSwitchFixture(t, switchStandIns[0])
	seedReply(t, f.storage, c.ChatMessage{ID: "message"})
	views := sqliteChatViews(t, f.storage)
	terminals := NewTerminalService(f.storage, views, &RetiredTerminalTabs{})
	t.Cleanup(terminals.Close)
	events, err := NewRuntimeEventBus("test")
	if err != nil {
		t.Fatal(err)
	}
	scripts := NewScriptService(f.storage)
	scripts.AttachRuns(terminals, events)
	scripts.AttachChats(f.service)

	position := 0
	// finish runs a command to its end, with its Terminal open or not.
	finish := func(open bool) scriptRunKey {
		t.Helper()
		position++
		command := fmt.Sprintf("echo %d", position)
		key := scriptRunKey{"ws", c.ReplyCommandID("chat", "message", position, command)}
		if open {
			changeView(t, views, func(view *c.ChatView) (*c.ChatView, error) {
				tab := &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: c.ScriptRunTabID(key.script), Kind: "terminal", Title: command, CreatedAt: chatNow()},
					ActivePaneID: c.ScriptRunPaneID, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: c.ScriptRunPaneID},
					Panes: []c.TerminalPaneConfig{{ID: c.ScriptRunPaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: chatNow()}}}
				return core.InsertViewTab(view, tab, "")
			})
		}
		params, _ := json.Marshal(c.ScriptRunInput{WorktreeID: key.worktree, ScriptID: key.script, Reply: &c.ReplyCommand{ThreadID: "chat", MessageID: "message", Command: command}})
		if _, err := scripts.Handle(t.Context(), c.Request{Method: "script.run.start", Params: params}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "the command ended", func() bool { return scripts.runs.get(key).Handover == c.ScriptHandoverSent })
		if run := scripts.runs.get(key); run.ResultMessageID == "" {
			t.Fatal("the reply cannot be traced to its command", run)
		}
		return key
	}
	// kept reports whether the output is there, as the run tells it.
	kept := func(key scriptRunKey) bool {
		t.Helper()
		_, there := terminals.commandText(key)
		return there && !scripts.runs.get(key).OutputReleased
	}

	stop := scripts.releaseOutputAfter(time.Hour, events, views)
	unopened, opened := finish(false), finish(true)
	changeView(t, views, func(view *c.ChatView) (*c.ChatView, error) {
		return core.RemoveViewTab(view, c.ScriptRunTabID(opened.script))
	})
	waitUntil(t, "a closed Terminal's output was gone", func() bool { return !kept(opened) })
	if !kept(unopened) {
		t.Fatal("output nobody opened went before its time")
	}
	stop()

	const keep = 200 * time.Millisecond
	t.Cleanup(scripts.releaseOutputAfter(keep, events, views))
	unopened, opened = finish(false), finish(true)
	waitUntil(t, "output nobody opened was gone", func() bool { return !kept(unopened) })
	time.Sleep(2 * keep)
	if !kept(opened) {
		t.Fatal("output went while its Terminal was open")
	}
}

// changeView changes the view that Worktree "ws" presents.
func changeView(t *testing.T, views *ChatViewStore, change func(*c.ChatView) (*c.ChatView, error)) {
	t.Helper()
	view, err := views.GetActiveView("ws")
	if err == nil {
		view, err = change(view)
	}
	if err == nil {
		_, err = views.UpdateWorktree(view)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Masking is the last guard before a command's output leaves the computer. It
// must catch the known formats of secrets, and leave ordinary output as it is,
// or every result would wait for the person.
func TestSecretsInCommandOutputAreMasked(t *testing.T) {
	t.Parallel()
	environment := []string{"DEPLOY_TOKEN=hunter-two-plain", "PATH=/usr/bin:/bin", "SSH_KEY_FILE=/home/me/.ssh/id", "AWS_SECRET_ACCESS_KEY=/bPxRfiCYEXAMPLEKEY"}
	for text, want := range map[string]string{
		"using hunter-two-plain now":                                  "using [REDACTED] now",
		"Authorization: Bearer abcdefghijklmnop1234":                  "Authorization: Bearer [REDACTED]",
		"postgres://app:s3cret@db.example.com/app":                    "postgres://app:[REDACTED]@db.example.com/app",
		"key AKIAIOSFODNN7EXAMPLE":                                    "key [REDACTED]",
		"DB_PASSWORD=correct horse":                                   "DB_PASSWORD=[REDACTED]",
		"starts like a path: /bPxRfiCYEXAMPLEKEY":                     "starts like a path: [REDACTED]",
		`"SecretAccessKey": "wJalrXUtnFEMI/K7MDENG",`:                 `"SecretAccessKey": "[REDACTED]",`,
		"//registry.example.com/:_authToken=a1b2c3d4e5":               "//registry.example.com/:_authToken=[REDACTED]",
		`{"client_secret": "a1b2c3d4e5"}`:                             `{"client_secret": "[REDACTED]"}`,
		"-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----": "[REDACTED]",
	} {
		if got, masked := maskSecrets(text, environment); got != want || !masked {
			t.Errorf("%q became %q", text, got)
		}
	}
	for _, text := range []string{
		"PATH is /usr/bin:/bin", "read /home/me/.ssh/id", "https://example.com:8080/a@b", "MAX_TOKENS=4096",
		"token := parser.next(1)", "ok  	example.com/pkg	0.012s", "commit 3f2a1c9e8b7d6f5a4c3b2a1908f7e6d5c4b3a291", "password: required",
	} {
		if got, masked := maskSecrets(text, environment); masked {
			t.Errorf("ordinary output %q became %q", text, got)
		}
	}
}
