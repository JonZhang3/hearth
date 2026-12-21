package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type terminalLaunchFixture struct {
	pid  atomic.Int64
	done chan struct{}
}

func (f *terminalLaunchFixture) ProcessID() int        { return int(f.pid.Load()) }
func (f *terminalLaunchFixture) Done() <-chan struct{} { return f.done }

func TestTerminalRetirementWaitsForLaunchOutcome(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		term := &terminalLaunchFixture{done: make(chan struct{})}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if pid, err := awaitTerminalLaunch(ctx, term); pid != 0 || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unresolved launch was treated as no process: pid=%d err=%v", pid, err)
		}
		go func() {
			time.Sleep(50 * time.Millisecond)
			term.pid.Store(123)
			close(term.done)
		}()
		if pid, err := awaitTerminalLaunch(t.Context(), term); pid != 123 || err != nil {
			t.Fatalf("retirement lost a process recorded during launch: pid=%d err=%v", pid, err)
		}
		failed := &terminalLaunchFixture{done: make(chan struct{})}
		close(failed.done)
		if pid, err := awaitTerminalLaunch(t.Context(), failed); pid != 0 || err != nil {
			t.Fatalf("failed launch was not confirmed: pid=%d err=%v", pid, err)
		}
	})
}

func TestTerminalLinkDoesNotOpenUnsafeTargets(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "run.command"), []byte("#!/bin/sh"), 0700); err != nil {
		t.Fatal(err)
	}
	target, err := parseTerminalLink("./run.command", dir)
	if err != nil || target.Kind != "reveal" {
		t.Fatalf("terminal link could execute a script: %#v, %v", target, err)
	}
	for _, value := range []string{"file://server/etc/passwd", "javascript:alert(1)", "https://user:secret@example.com"} {
		if target, err = parseTerminalLink(value, dir); err == nil {
			t.Fatalf("unsafe target resolved: %#v", target)
		}
	}
}

func TestTerminalExternalFileGrantStaysWithTheExactFileAndTab(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, sibling := filepath.Join(dir, "LICENSE"), filepath.Join(dir, "other")
	for _, file := range []string{path, sibling} {
		if err := os.WriteFile(file, []byte(filepath.Base(file)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &TerminalService{}
	input := c.TerminalRequest{WorktreeID: "worktree", FileTabID: "file-tab", ExpectedPath: path}
	if _, err := s.handleTerminalLinkFile("terminal.link.read", input); err == nil {
		t.Fatal("file tab could read a restored path without an explicit Terminal open")
	}
	if target, err := parseTerminalLink("LICENSE", dir); err != nil || target.Path != path {
		t.Fatalf("the extensionless file did not resolve under the current directory: %v, %v", target, err)
	}
	if err := s.grantTerminalLinkFile(input.WorktreeID, input.FileTabID, path); err != nil {
		t.Fatal(err)
	}
	result, err := s.handleTerminalLinkFile("terminal.link.read", input)
	if err != nil || result.(*c.FileReadResult).Content != "LICENSE" {
		t.Fatalf("the authorized tab could not display the file: %v", err)
	}
	other := input
	other.ExpectedPath = sibling
	if _, err := s.handleTerminalLinkFile("terminal.link.read", other); err == nil {
		t.Fatal("a file grant allowed reading a sibling file")
	}
	if _, err := s.handleTerminalLinkFile("terminal.link.close", input); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handleTerminalLinkFile("terminal.link.read", input); err == nil {
		t.Fatal("closing the tab retained file access")
	}
	if err := s.grantTerminalLinkFile(input.WorktreeID, input.FileTabID, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sibling, path); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	if _, err := s.handleTerminalLinkFile("terminal.link.read", input); err == nil {
		t.Fatal("a retargeted symlink redirected the existing file grant")
	}
}

func TestTerminalFrameDeliversFinalBytesBeforeExit(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("0123456789\x1b[31m"), 55000)
	state := TerminalFrameState{pending: c.TerminalFrame{Data: data, Rows: 31, Cols: 90, Exited: true, ExitCode: 7}}
	var received []byte
	for len(state.pending.Data) > 0 {
		next := state.next()
		received = append(received, next.Data...)
		if len(received) < len(data) && next.Exited {
			t.Fatal("desktop would stop reading before final PTY output")
		}
		if len(received) == len(data) && (!next.Exited || next.ExitCode != 7) {
			t.Fatal("the final frame lost the process exit status")
		}
	}
	if !bytes.Equal(received, data) {
		t.Fatal("framing lost or reordered bytes")
	}
}

// A person can turn the agent status hooks off, as when they clash with the
// Provider's own. A Terminal started then must carry none of them, and Browser
// feedback must say why it cannot reach that agent. Turning them on again
// gives the next Terminal its hooks.
func TestTerminalLaunchHonorsTheStatusHooksSetting(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires a Unix PTY and MYGO_GHOSTTY_VT pointing to the bundled library")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", "/bin/sh")
	binary := filepath.Join(dir, "provider")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
trap '' HUP
printf '%s\n' "$@" > "$HOME/args-$HEARTH_TERMINAL_TAB"
printf 'provider-ready\n'
exec /bin/sleep 60
`), 0700); err != nil {
		t.Fatal(err)
	}
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store)
	sqliteExec(t, store, "DELETE FROM project_host_bindings WHERE id = 'binding'")
	const created = "2026-01-01T00:00:00.000Z"
	if _, err := store.SaveProjectHostBinding(c.ProjectHostBinding{
		ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"},
		RootPath: dir, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: created, UpdatedAt: created,
	}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, store, "INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('terminal-test','project','binding',?,1,'available')", dir)
	providerID := "pi"
	if err := store.UpsertProvider(c.ProviderInstanceConfig{
		InstanceID: providerID, Kind: "pi", Enabled: true, BinaryPath: binary, DisplayName: "Pi",
		LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	session, err := core.CreateBlankChatView("terminal-test")
	if err != nil {
		t.Fatal(err)
	}
	tabs := []string{"off", "on"}
	for _, id := range tabs {
		tab := &c.TerminalTab{
			ViewTabBase:  c.ViewTabBase{ID: id, Kind: "terminal", Title: id, Status: "ready", CreatedAt: created},
			ActivePaneID: id,
			Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: id},
			Panes:        []c.TerminalPaneConfig{{ID: id, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, ProviderInstanceID: &providerID, CreatedAt: created}},
		}
		if session, err = core.InsertViewSidebarTab(session, tab); err != nil {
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
	t.Cleanup(func() {
		if err := snapshots.Close(); err != nil {
			t.Error(err)
		}
	})
	service := NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
	hooks, err := NewAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	service.AttachAgentHooks(hooks)
	service.AttachWorktreeResources(NewWorktreeResources(), &KeyedOperationQueue{})
	t.Cleanup(service.Close)
	call := func(method string, request c.TerminalRequest) (any, error) {
		t.Helper()
		params, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		return service.Handle(t.Context(), c.Request{Method: "terminal." + method, Params: params})
	}
	setHooks := func(enabled bool) {
		t.Helper()
		settings, err := store.GetProviderApplicationSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.AgentStatusHooksEnabled = enabled
		if _, err := store.SaveProviderApplicationSettings(*settings); err != nil {
			t.Fatal(err)
		}
	}
	launched := func(id string) string {
		t.Helper()
		req := c.TerminalRequest{WorktreeID: session.WorktreeID, TabID: id, PaneID: id, StreamID: "stream"}
		if _, err := call("attach", req); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if args, err := os.ReadFile(filepath.Join(dir, "args-"+id)); err == nil {
				return string(args)
			}
			if time.Now().After(deadline) {
				t.Fatalf("the %s Provider never started", id)
			}
		}
	}
	setHooks(false)
	if args := launched("off"); strings.Contains(args, hookMarker) {
		t.Fatalf("a Terminal started with status hooks off carries them: %q", args)
	}
	annotation := c.TerminalRequest{WorktreeID: session.WorktreeID, TabID: "off", PaneID: "off", StreamID: "stream", Annotation: &c.TerminalAnnotation{
		Contexts: []c.ChatFileContext{{ID: "note", Kind: "browser", BrowserAnnotation: &c.ChatBrowserAnnotation{Version: 2, TargetLabel: "button", Comment: "note", PageURL: "https://example.com/"}}}}}
	var refusal *c.RuntimeError
	if _, err := call("stageAnnotation", annotation); !errors.As(err, &refusal) || refusal.Code != "TERMINAL_AGENT_HOOKS_DISABLED" {
		t.Fatalf("Browser feedback to an agent without hooks did not say why: %v", err)
	}
	setHooks(true)
	if args := launched("on"); !strings.Contains(args, hookMarker) {
		t.Fatalf("a Terminal started with status hooks on carries none: %q", args)
	}
}

// Closing or changing the view must preserve running Provider work until
// confirmed. Application shutdown must wait for both original PTYs to exit.
func TestTerminalReattachAndShutdownRetainProcessOwnership(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires a Unix PTY and MYGO_GHOSTTY_VT pointing to the bundled library")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TEST_PROVIDER_ENV_SOURCE", "isolated-provider-value")
	binary := filepath.Join(dir, "provider")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
trap '' HUP
[ "$1" != --session ] || printf 'resumed:%s\n' "${2##*/}"
printf '\033[?2004hprovider-ready\n'
if [ "${2##*/}" = second.jsonl ]; then
  [ "$TEST_PROVIDER_ONLY" = isolated-provider-value ] || exit 3
  IFS= read -r line
  [ "$line" = leave-agent ] || exit 4
  exit 7
fi
exec /bin/sleep 60
`), 0700); err != nil {
		t.Fatal(err)
	}
	store, dbPath := sqliteFixture(t)
	seedSQLiteWorktrees(t, store)
	sqliteExec(t, store, "DELETE FROM project_host_bindings WHERE id = 'binding'")
	const created = "2026-01-01T00:00:00.000Z"
	if _, err := store.SaveProjectHostBinding(c.ProjectHostBinding{
		ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"},
		RootPath: dir, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: created, UpdatedAt: created,
	}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, store, "INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('terminal-test','project','binding',?,1,'available')", dir)
	providerID := "pi"
	if err := store.UpsertProvider(c.ProviderInstanceConfig{
		InstanceID: providerID, Kind: "pi", Enabled: true, BinaryPath: binary, DisplayName: "Pi",
		LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{"TEST_PROVIDER_ONLY":"TEST_PROVIDER_ENV_SOURCE"}`),
	}); err != nil {
		t.Fatal(err)
	}
	session, err := core.CreateBlankChatView("terminal-test")
	if err != nil {
		t.Fatal(err)
	}
	tabs := []string{"first", "second"}
	for _, id := range tabs {
		tab := &c.TerminalTab{
			ViewTabBase:  c.ViewTabBase{ID: id, Kind: "terminal", Title: id, Status: "ready", CreatedAt: created},
			ActivePaneID: id,
			Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: id},
			Panes:        []c.TerminalPaneConfig{{ID: id, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, ProviderInstanceID: &providerID, CreatedAt: created}},
		}
		session, err = core.InsertViewSidebarTab(session, tab)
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
	t.Cleanup(func() {
		if err := snapshots.Close(); err != nil {
			t.Error(err)
		}
	})
	service := NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
	hooks, err := NewAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	service.AttachAgentHooks(hooks)
	resources := NewWorktreeResources()
	queue := &KeyedOperationQueue{}
	service.AttachWorktreeResources(resources, queue)
	removal := NewProjectRemoval(store, snapshots, resources, queue)
	t.Cleanup(service.Close)
	ctx := t.Context()
	call := func(ctx context.Context, method string, request c.TerminalRequest) (any, error) {
		t.Helper()
		params, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		return service.Handle(ctx, c.Request{Method: "terminal." + method, Params: params})
	}
	waitForOutput := func(pane *terminalPane, output string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !bytes.Contains(pane.term.Snapshot(), []byte(output)) {
			if time.Now().After(deadline) {
				t.Fatalf("PTY never displayed %q", output)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var panes []*terminalPane
	for _, id := range tabs {
		req := c.TerminalRequest{WorktreeID: session.WorktreeID, TabID: id, PaneID: id, StreamID: "old"}
		if _, err = call(ctx, "attach", req); err != nil {
			t.Fatal(err)
		}
		inspection, err := removal.Handle(ctx, c.Request{Method: "project.remove.inspect", Params: json.RawMessage(`{"projectId":"project"}`)})
		if err != nil || !slices.Contains(inspection.(*c.ProjectRemoveInspection).Blockers, "running-terminal") {
			t.Fatalf("Project removal did not see the attached PTY: %v %v", inspection, err)
		}
		if _, err := removal.Handle(ctx, c.Request{Method: "project.remove", Params: json.RawMessage(`{"projectId":"project"}`)}); err == nil {
			t.Fatal("Project removal proceeded with a live PTY")
		}
		pane := service.panes[terminalKey{session.WorktreeID, id, id}]
		panes = append(panes, pane)
		waitForOutput(pane, "provider-ready")
		pid := pane.term.ProcessID()
		if owner := resources.processRoots()[pid]; owner == nil || owner.worktree != session.WorktreeID {
			t.Fatalf("PTY started after attach without a Worktree owner for resource usage: pid %d, owner %+v", pid, owner)
		}
		title := "Conversation in " + id
		sessionFile := filepath.Join(dir, ".pi", "agent", "sessions", id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(sessionFile), 0700); err != nil {
			t.Fatal(err)
		}
		transcript, err := json.Marshal(map[string]string{"type": "session", "id": id})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sessionFile, transcript, 0600); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(map[string]string{"eventName": "session_start", "session_id": id, "session_title": title, "session_file": sessionFile})
		if err != nil {
			t.Fatal(err)
		}
		event, err := http.NewRequestWithContext(ctx, http.MethodPost, hooks.endpoint+"/hook/pi", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		event.Header.Set("X-Hearth-Agent-Session-Token", pane.activityHookToken())
		response, err := http.DefaultClient.Do(event)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("Provider title hook returned %d", response.StatusCode)
		}
		if id == tabs[0] {
			var screenshot bytes.Buffer
			if err := jpeg.Encode(&screenshot, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
				t.Fatal(err)
			}
			annotation := req
			feedback := func(comment, image string) c.ChatFileContext {
				return c.ChatFileContext{ID: comment, Kind: "browser", BrowserAnnotation: &c.ChatBrowserAnnotation{
					Version: 2, TargetLabel: "button", Comment: comment, PageURL: "https://example.com/", ImageID: image}}
			}
			annotation.Annotation = &c.TerminalAnnotation{
				Contexts: []c.ChatFileContext{feedback("selection-only", ""), feedback("with-drawing", "image")},
				Images:   []c.TerminalAnnotationImage{{ID: "image", Data: screenshot.Bytes()}},
			}
			if accepted, err := call(ctx, "stageAnnotation", annotation); err != nil || accepted != true {
				t.Fatalf("ready Provider rejected Browser feedback: %v, %v", accepted, err)
			}
			staged, err := filepath.Glob(filepath.Join(pane.pasteDirectory, "*.jpg"))
			if err != nil || len(staged) != 1 {
				t.Fatalf("Browser feedback screenshot was not readable by the agent: %v, %v", staged, err)
			}
			// Feedback must not reach an agent that is asking for permission.
			hooks.mu.Lock()
			activity := &hooks.bindings[pane.activityHookToken()].activity
			ready := activity.parent
			activity.parent = "waiting-permission"
			hooks.mu.Unlock()
			before := pane.pasteBytes
			accepted, err := call(ctx, "stageAnnotation", annotation)
			var refusal *c.RuntimeError
			if accepted == true || !errors.As(err, &refusal) || refusal.Code != "TERMINAL_AGENT_NOT_READY" || pane.pasteBytes != before {
				t.Fatalf("agent awaiting permission received Browser feedback: %v, %v", accepted, err)
			}
			hooks.mu.Lock()
			activity.parent = ready
			hooks.mu.Unlock()
			// A long session keeps taking feedback once its images fill the pane.
			pane.pasted[0].size, pane.pasteBytes = terminalPasteStorage, terminalPasteStorage
			if accepted, err := call(ctx, "stageAnnotation", annotation); err != nil || accepted != true {
				t.Fatalf("full image storage refused Browser feedback: %v, %v", accepted, err)
			}
			if kept, err := filepath.Glob(filepath.Join(pane.pasteDirectory, "*.jpg")); err != nil || len(kept) != 1 || kept[0] == staged[0] {
				t.Fatalf("newest Browser feedback screenshot was not kept: %v, %v", kept, err)
			}
		}
		closeResult, err := call(ctx, "close", req)
		if err != nil {
			t.Fatal(err)
		}
		if guard := closeResult.(c.TerminalCloseResult); len(guard.Processes) != 1 {
			t.Fatal("closing a directly launched Provider skipped confirmation")
		} else if name := guard.Processes[0].ProcessName; name != "" {
			t.Fatalf("closing a Provider claimed to stop Hearth's own process %q", name)
		}
		req.StreamID = "new"
		if _, err = call(ctx, "attach", req); err != nil {
			t.Fatal(err)
		}
		result, err := call(ctx, "frame", req)
		if err != nil {
			t.Fatal(err)
		}
		current := service.panes[terminalKey{session.WorktreeID, id, id}]
		frame := result.(c.TerminalFrame)
		if pid == 0 || current.term.ProcessID() != pid || current.provider != providerID || frame.Exited || frame.ReturnedToShell || !bytes.Contains(frame.Data, []byte("provider-ready")) {
			t.Fatal("reattachment lost the original Provider process or its screen")
		}
		req.StreamID = "old"
		req.Data = []byte("stale input")
		if _, err = call(ctx, "input", req); err == nil {
			t.Fatal("superseded view can still write to the Provider")
		}
	}
	short, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if _, err = call(short, "shutdown", c.TerminalRequest{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown returned before the running processes exited: %v", err)
	}
	retry, cancelRetry := context.WithTimeout(ctx, 10*time.Second)
	defer cancelRetry()
	if _, err = call(retry, "shutdown", c.TerminalRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, pane := range panes {
		select {
		case <-pane.term.Done():
		default:
			t.Fatal("shutdown retry returned with a Provider PTY still running")
		}
	}
	req := c.TerminalRequest{WorktreeID: session.WorktreeID, TabID: tabs[0], PaneID: tabs[0], StreamID: "late"}
	if _, err = call(ctx, "attach", req); err == nil {
		t.Fatal("a late view can restart a PTY during shutdown")
	}
	restored, err := snapshots.GetWorktree(session.WorktreeID)
	if err != nil || len(restored.Tabs) != len(tabs) {
		t.Fatalf("application shutdown removed restorable tabs: %v, %v", restored, err)
	}
	if err := snapshots.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	newSnapshots, err := NewChatViewStore(reopened, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = newSnapshots.Close() })
	service = NewTerminalService(reopened, newSnapshots, &RetiredTerminalTabs{})
	t.Cleanup(service.Close)
	if _, err := call(ctx, "attach", req); err != nil {
		t.Fatal(err)
	}
	external, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	external = filepath.Join(external, "LICENSE")
	if err := os.WriteFile(external, []byte("external license"), 0600); err != nil {
		t.Fatal(err)
	}
	externalRequest := req
	externalRequest.Link, externalRequest.ExpectedPath, externalRequest.FileTabID = external, external, "external-file-tab"
	if resolved, err := call(ctx, "link", externalRequest); err != nil || resolved.(c.TerminalLink).WorktreeID != "" {
		t.Fatalf("the Terminal did not resolve the external target: %v, %v", resolved, err)
	}
	if _, err := call(ctx, "link.open", externalRequest); err != nil {
		t.Fatal(err)
	}
	key := terminalKey{session.WorktreeID, tabs[0], tabs[0]}
	pane := service.panes[key]
	waitForOutput(pane, "resumed:"+tabs[0]+".jsonl")
	req.ConfirmedRunningProcess = true
	if _, err := call(ctx, "close", req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pane.term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("closing the restored terminal left its PTY running")
	}
	if record, err := reopened.terminalRecovery(ctx, key); err != nil || record != nil {
		t.Fatalf("closed Terminal retained recovery: %v %v", record != nil, err)
	}
	if result, err := call(ctx, "link.read", externalRequest); err != nil || result.(*c.FileReadResult).Content != "external license" {
		t.Fatalf("closing the source Terminal invalidated the open file tab: %v", err)
	}
	if record, err := reopened.terminalRecovery(ctx, terminalKey{session.WorktreeID, tabs[1], tabs[1]}); err != nil || record == nil || record.session != tabs[1] {
		t.Fatalf("closing one Terminal lost another pane's recovery: %v", err)
	}

	req = c.TerminalRequest{WorktreeID: session.WorktreeID, TabID: tabs[1], PaneID: tabs[1], StreamID: "fallback"}
	if _, err := call(ctx, "attach", req); err != nil {
		t.Fatal(err)
	}
	key = terminalKey{session.WorktreeID, tabs[1], tabs[1]}
	pane = service.panes[key]
	waitForOutput(pane, "resumed:second.jsonl")
	staleWorktree, err := newSnapshots.GetWorktree(session.WorktreeID)
	if err != nil {
		t.Fatal(err)
	}
	pid := pane.term.ProcessID()
	req.Data = []byte("leave-agent\n")
	if _, err := call(ctx, "input", req); err != nil {
		t.Fatal(err)
	}
	waitForOutput(pane, "agent process ended (7)")
	req.Data = []byte("printf '%s:%s\\n' shell-ok \"${TEST_PROVIDER_ONLY-unset}\"\n")
	if _, err := call(ctx, "input", req); err != nil {
		t.Fatal(err)
	}
	waitForOutput(pane, "shell-ok:unset")
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, err := reopened.terminalRecovery(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if record == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("an exited Provider still had a session to resume")
		}
		time.Sleep(10 * time.Millisecond)
	}
	result, err := call(ctx, "frame", req)
	if err != nil {
		t.Fatal(err)
	}
	frame := result.(c.TerminalFrame)
	if pane.term.ProcessID() != pid || frame.Exited || !frame.ReturnedToShell {
		t.Fatal("falling back to the login shell replaced or disconnected the PTY")
	}
	if _, err := newSnapshots.UpdateWorktree(staleWorktree); err != nil {
		t.Fatal(err)
	}
	if err := newSnapshots.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := reopened.GetChatView(session.WorktreeID)
	if err != nil || saved == nil {
		t.Fatalf("could not reload the saved Shell tab: %v", err)
	}
	shellPersisted := false
	for _, item := range saved.Tabs {
		if tab, ok := item.(*c.TerminalTab); ok && tab.ID == req.TabID {
			shellPersisted = tab.Panes[0].ProviderInstanceID == nil
		}
	}
	if !shellPersisted {
		t.Fatal("reloading the saved tab would relaunch the Provider after Shell handoff")
	}
	result, err = call(ctx, "close", req)
	if err != nil || len(result.(c.TerminalCloseResult).Processes) != 0 {
		t.Fatalf("closing the idle login shell required Provider confirmation: %v, %v", result, err)
	}
}

func TestTerminalResumeUsesExactProviderSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ kind, flag string }{
		{"codex", "resume"}, {"claude", "--resume"}, {"opencode", "--session"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			record := terminalRecovery{kind: tc.kind, session: "chosen-session"}
			args, err := record.resumeArgs("", "")
			if err != nil || len(args) != 2 || args[0] != tc.flag || args[1] != record.session {
				t.Fatalf("resume did not target the saved session: %q %v", args, err)
			}
			record.session = "--different-session"
			if _, err := record.resumeArgs("", ""); err == nil {
				t.Fatal("an option was accepted as a saved session ID")
			}
		})
	}
	t.Run("pi", func(t *testing.T) {
		root := t.TempDir()
		file := filepath.Join(root, "chosen.jsonl")
		if err := os.WriteFile(file, []byte("{\"type\":\"session\",\"id\":\"chosen-session\"}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		record := terminalRecovery{kind: "pi", session: "chosen-session", file: file}
		args, err := record.resumeArgs(root, "")
		if err != nil || len(args) != 2 || args[0] != "--session" || args[1] != file {
			t.Fatalf("resume did not open the chosen Pi transcript: %q %v", args, err)
		}
		if _, err := record.resumeArgs(t.TempDir(), ""); err == nil {
			t.Fatal("Pi recovery accepted a file outside the configured root")
		}
		record.session = "another-session"
		if _, err := record.resumeArgs(root, ""); err == nil {
			t.Fatal("Pi recovery accepted a transcript from another session")
		}
	})
}

func TestTerminalBatchPersistsOnlyConfirmedRetirements(t *testing.T) {
	t.Parallel()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "batch-worktree")
	const created = "2026-01-01T00:00:00.000Z"
	project := t.TempDir()
	binding, err := json.Marshal(c.ProjectHostBinding{
		ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"},
		RootPath: project, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: created, UpdatedAt: created,
	})
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, store, "UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'", string(binding), project)
	session, err := core.CreateBlankChatView("batch-worktree")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"local", "wsl", "stopping"} {
		kind := "local"
		if id == "wsl" {
			kind = "wsl"
		}
		tab := &c.TerminalTab{
			ViewTabBase:  c.ViewTabBase{ID: id, Kind: "terminal", Title: id, Status: "ready", CreatedAt: created},
			ActivePaneID: id, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: id},
			Panes: []c.TerminalPaneConfig{{ID: id, Target: c.TerminalExecutionTarget{Kind: kind, Distro: "Fixture"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: created}},
		}
		session, err = core.InsertViewTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
	}
	file := &c.FileTab{
		ViewTabBase: c.ViewTabBase{ID: "file", Kind: "file", Title: "File", Status: "ready", CreatedAt: created},
		WorktreeID:  session.WorktreeID, RelativePath: "notes.md", ViewMode: "source",
	}
	session, err = core.InsertViewTab(session, file, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChatViewSnapshots([]*c.ChatView{session}); err != nil {
		t.Fatal(err)
	}
	snapshots, err := NewChatViewStore(store, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := snapshots.Close(); err != nil {
			t.Error(err)
		}
	})
	service := NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
	defer service.Close()
	exit := make(chan struct{})
	defer func() {
		select {
		case <-exit:
		default:
			close(exit)
		}
	}()
	waiting := terminalKey{worktree: session.WorktreeID, tab: "stopping"}
	service.stopping = map[terminalKey]*terminalRetirement{waiting: {exits: []terminalExit{{
		done: exit, live: true, provider: "codex", account: "managed",
	}}}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	result, err := service.closeTerminalInventory(ctx)
	cancel()
	if err != nil || result.PersistencePending || result.RemainingTabs != 2 || result.ExitedSessions != 0 ||
		len(result.ClosedTabs) != 1 || result.ClosedTabs[0].TabID != "local" {
		t.Fatalf("batch reported an unsupported, inactive, or unconfirmed terminal as exited: %+v %v", result, err)
	}
	saved, err := store.GetChatView(session.WorktreeID)
	if err != nil || len(saved.Tabs) != 3 {
		t.Fatalf("batch did not preserve the other tab owners: %+v %v", saved, err)
	}
	for _, id := range []string{"wsl", "stopping", "file"} {
		if !slices.ContainsFunc(saved.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == id }) {
			t.Fatalf("batch removed the %s tab", id)
		}
	}
	if err := service.attach(t.Context(), terminalKey{worktree: session.WorktreeID, tab: "stopping", pane: "stopping"}, "retry", nil, false); err == nil {
		t.Fatal("reattach launched another PTY before the previous process stopped")
	}
	var blocked *c.RuntimeError
	if err := service.CheckRestart(); !errors.As(err, &blocked) || blocked.Code != "TERMINAL_RESTART_BLOCKED" {
		t.Fatalf("restart could discard a live terminal's retirement record: %v", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := service.closeAccountTerminals(ctx, "other-provider", "managed"); err != nil {
		t.Fatal("a pending terminal blocked removal of a different Provider's account", err)
	}
	if err := service.closeAccountTerminals(ctx, "codex", "other-account"); err != nil {
		t.Fatal("a pending terminal blocked removal of another account", err)
	}
	if err := service.closeAccountTerminals(ctx, "codex", "managed"); err == nil {
		t.Fatal("Provider cleanup could proceed while its PTY was still stopping")
	}
	close(exit)
	retry, err := service.terminateAllTerminals(t.Context())
	if err != nil || retry.RemainingTabs != 1 || retry.ExitedSessions != 1 || len(retry.ClosedTabs) != 1 || retry.ClosedTabs[0].TabID != "stopping" {
		t.Fatalf("retry lost the pending terminal or attributed the wrong closed tab: %+v %v", retry, err)
	}
	if err := service.CheckRestart(); err != nil {
		t.Fatalf("confirmed retirement should allow restart: %v", err)
	}
	retry, err = service.terminateAllTerminals(t.Context())
	if err != nil || retry.RemainingTabs != 1 || len(retry.ClosedTabs) != 0 {
		t.Fatalf("retry treated a retired tab as live: %+v %v", retry, err)
	}
}

// A confirmed Chat link authorizes the inspected file, never a replacement
// installed under the same name while the user is deciding.
func TestChatExternalFileGrantRequiresUnchangedFile(t *testing.T) {
	t.Parallel()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store)
	sqliteExec(t, store, "DELETE FROM project_host_bindings WHERE id='binding'")
	if _, err := store.SaveProjectHostBinding(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}

	sqliteExec(t, store, "INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('worktree','project','binding','/project',1,'available')")
	service := &TerminalService{storage: store}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	in := c.ExternalChatFileRequest{WorktreeID: "worktree", Path: path, FileTabID: "file"}
	request := func(method string) (any, error) {
		params, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return service.HandleExternalChatFile(c.Request{Method: "files.external." + method, Params: params})
	}
	prepare := func() {
		result, err := request("prepare")
		if err != nil {
			t.Fatal(err)
		}
		in.Ticket = result.(c.ExternalChatFileCandidate).Ticket
	}
	prepare()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := request("confirm"); err == nil {
		t.Fatal("replacement inherited the original file's approval")
	}
	read := c.TerminalRequest{WorktreeID: in.WorktreeID, FileTabID: in.FileTabID, ExpectedPath: path}
	if _, err := service.handleTerminalLinkFile("terminal.link.read", read); err == nil {
		t.Fatal("unconfirmed replacement was readable")
	}
	prepare()
	if _, err := request("cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := request("confirm"); err == nil {
		t.Fatal("canceled approval could be replayed")
	}
	prepare()
	if _, err := request("confirm"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.handleTerminalLinkFile("terminal.link.read", read); err != nil {
		t.Fatal(err)
	}
	chunk, err := service.handleTerminalLinkFile("terminal.link.downloadChunk", read)
	if err != nil || string(chunk.([]byte)) != "second" {
		t.Fatal("export lost approved bytes", err)
	}
	read.FileOffset = int64(len("second"))
	if end, e := service.handleTerminalLinkFile("terminal.link.downloadChunk", read); e != nil || len(end.([]byte)) != 0 {
		t.Fatal("export did not finish", e)
	}
	current, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	size, mtime := current.Size(), fileMtime(current)
	video := read
	video.FileOffset, video.FileLength, video.FileBaseline = 2, 3, &c.FileDiskBaseline{Kind: "existing", Size: &size, Mtime: &mtime}
	if part, err := service.handleTerminalLinkFile("terminal.link.previewChunk", video); err != nil || string(part.([]byte)) != "con" {
		t.Fatal("playback lost approved bytes", err)
	}
	if err := os.WriteFile(path, []byte("third version"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := service.handleTerminalLinkFile("terminal.link.downloadChunk", read); e == nil {
		t.Fatal("export mixed two versions of a file")
	}
	if _, err := service.handleTerminalLinkFile("terminal.link.previewChunk", video); err == nil {
		t.Fatal("playback mixed two versions of a file")
	}

}

// Reconnecting must retain shell state and revoke the old stream's write access.
func TestRelayShellReconnectRetainsWorkingShell(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires a Unix PTY and bundled Ghostty library")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", "/bin/sh")
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "ssh-shell")
	sqliteExec(t, store, "UPDATE worktrees SET path=? WHERE id='ssh-shell'", dir)
	service := NewTerminalService(store, nil, &RetiredTerminalTabs{})
	service.AttachWorktreeResources(NewWorktreeResources(), &KeyedOperationQueue{})
	in := c.TerminalRequest{WorktreeID: "ssh-shell", TabID: "shell-tab", PaneID: "shell-pane", StreamID: "original"}
	call := func(method string, in c.TerminalRequest) (any, error) {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return service.HandleRelayShell(t.Context(), c.Request{Method: "terminal." + method, Params: raw})
	}
	if _, err := call("reattach", in); err == nil {
		t.Fatal("recovery started an unowned shell")
	}
	if _, err := call("attach", in); err != nil {
		t.Fatal(err)
	}
	defer func() { in.ConfirmedRunningProcess = true; _, _ = call("close", in) }()
	in.Data = []byte("HEARTH_MARKER=owned; echo $$ > before\r")
	if _, err := call("input", in); err != nil {
		t.Fatal(err)
	}
	waitOutput := func(file string) string {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			data, err := os.ReadFile(filepath.Join(dir, file))
			if err == nil && len(data) > 0 {
				return string(bytes.TrimSpace(data))
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("shell did not write %s in the remote Worktree", file)
		return ""
	}
	pid := waitOutput("before")
	old := in
	in.StreamID = "reconnected"
	in.Data = nil
	if _, err := call("reattach", in); err != nil {
		t.Fatal(err)
	}
	old.Data = []byte("exit\r")
	if _, err := call("input", old); err == nil {
		t.Fatal("old attachment could terminate the recovered shell")
	}
	in.Data = []byte("echo \"$$:$HEARTH_MARKER\" > after\r")
	if _, err := call("input", in); err != nil {
		t.Fatal(err)
	}
	if got := waitOutput("after"); got != pid+":owned" {
		t.Fatalf("reconnect replaced the shell: %q", got)
	}
}

// Page markup can carry more than the person meant to share, so it needs
// their choice; and their own comments must survive when it does not fit.
func TestBrowserFeedbackPageDetails(t *testing.T) {
	selection, err := json.Marshal([]c.BrowserAnnotationTarget{{
		Kind: "element", Tag: "a", Selector: "#logo", Class: "logo", Components: []string{"Header", "Logo"},
		Details: &c.BrowserAnnotationTargetDetails{Styles: []string{"display: block"}, HTML: "<a>" + strings.Repeat("x", 1500) + "</a>"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	render := func(include bool, limit int) string {
		t.Helper()
		var refs []c.ChatFileContext
		for _, comment := range []string{"first request", "second request"} {
			refs = append(refs, c.ChatFileContext{ID: comment, Kind: "browser", BrowserAnnotation: &c.ChatBrowserAnnotation{
				Version: 2, TargetLabel: "a", Comment: comment, PageURL: "https://example.com/", Selection: selection, IncludeDetails: include}})
		}
		prompt, err := renderBrowserFeedback(refs, func(c.ChatFileContext) string { return "" }, limit)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, "first request") || !strings.Contains(prompt, "second request") {
			t.Fatalf("Browser feedback lost a comment:\n%s", prompt)
		}
		return prompt
	}
	if prompt := render(false, 64<<10); strings.Contains(prompt, "xxx") || strings.Contains(prompt, "display: block") {
		t.Fatalf("page details were sent without being asked for:\n%s", prompt)
	}
	if prompt := render(true, 64<<10); !strings.Contains(prompt, "xxx") || strings.Contains(prompt, "Omitted") {
		t.Fatalf("requested page details were not sent:\n%s", prompt)
	}
	if prompt := render(true, 2000); len(prompt) > 2000 || strings.Contains(prompt, "xxx") || !strings.Contains(prompt, "Omitted to fit the size limit: HTML.") {
		t.Fatalf("oversized page details were not dropped openly:\n%s", prompt)
	}
}
