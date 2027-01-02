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
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handleTerminalLinkFile("terminal.link.read", input); err == nil {
		t.Fatal("a file grant allowed reading a replacement of the file")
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

// Closing or changing the view must preserve running Provider work until
// confirmed. Application shutdown must wait for both original PTYs to exit.
func TestTerminalReattachAndShutdownRetainProcessOwnership(t *testing.T) {
	// On Windows the library is found without this variable.
	if runtime.GOOS != "windows" && os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires MYGO_GHOSTTY_VT pointing to the bundled library")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("SHELL", "/bin/sh")
	binary := fakeProgram(t, filepath.Join(dir, "provider"), `#!/bin/sh
trap '' HUP
[ "$1" != --session ] || printf 'resumed:%s\n' "${2##*[/\\]}"
printf '\033[?2004hprovider-ready\n'
if [ "${2##*[/\\]}" = second.jsonl ]; then
  [ "$TEST_PROVIDER_ONLY" = isolated-provider-value ] || exit 3
  IFS= read -r line
  [ "$line" = leave-agent ] || exit 4
  exit 7
fi
exec /bin/sleep 60
`)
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
		LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{{Name: "TEST_PROVIDER_ONLY", Value: "isolated-provider-value"}},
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
	// Windows ends both within that time, elsewhere they ignore the hangup.
	if _, err = call(short, "shutdown", c.TerminalRequest{}); !errors.Is(err, context.DeadlineExceeded) && (err != nil || runtime.GOOS != "windows") {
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
	if runtime.GOOS == "windows" {
		return // A Provider that ends there ends its Terminal; no shell follows.
	}
	staleWorktree, err := newSnapshots.GetWorktree(session.WorktreeID)
	if err != nil {
		t.Fatal(err)
	}
	pid := pane.term.ProcessID()
	// A view types what it was shown.
	if _, err := call(ctx, "frame", req); err != nil {
		t.Fatal(err)
	}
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
		{"codex", "resume"}, {"claude", "--resume"}, {"opencode", "--session"}, {"antigravity", "--conversation"}, {"grok", "--resume"},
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
	if err := service.attach(t.Context(), terminalKey{worktree: session.WorktreeID, tab: "stopping", pane: "stopping"}, c.TerminalRequest{StreamID: "retry"}, false); err == nil {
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
	// A folder is only named, never granted, and a bundle is not launched.
	for name, kind := range map[string]string{"run.FAva4V": "directory", "Tool.app": "reveal"} {
		folder := in
		folder.Path = filepath.Join(dir, name)
		if err := os.Mkdir(folder.Path, 0700); err != nil {
			t.Fatal(err)
		}
		params, err := json.Marshal(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"inspect", "prepare"} {
			result, err := service.HandleExternalChatFile(c.Request{Method: "files.external." + method, Params: params})
			if err != nil || result != (c.ExternalChatFileCandidate{Path: folder.Path, Kind: kind}) {
				t.Fatal(method, name, result, err)
			}
		}
		if _, err := service.HandleExternalChatFile(c.Request{Method: "files.external.confirm", Params: params}); err == nil {
			t.Fatal("a folder was granted as a file")
		}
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
	// A view types what it was shown.
	if _, err := call("frame", in); err != nil {
		t.Fatal(err)
	}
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
	if _, err := call("frame", in); err != nil {
		t.Fatal(err)
	}
	in.Data = []byte("echo \"$$:$HEARTH_MARKER\" > after\r")
	if _, err := call("input", in); err != nil {
		t.Fatal(err)
	}
	if got := waitOutput("after"); got != pid+":owned" {
		t.Fatalf("reconnect replaced the shell: %q", got)
	}
}

// An agent Terminal of an SSH Worktree runs the host's own Provider there. The
// desktop keeps its Tab, so once the agent ends the Tab must stop naming it:
// opening it again would otherwise start the agent anew.
func TestAgentTerminalRunsOnTheHostThatOwnsTheWorktree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a Unix PTY")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	f := newSSHHostFixture(t)
	agent := filepath.Join(home, "agent")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\npwd >> ran\nwhile [ ! -e finish ]; do sleep .02; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	instance := "claude"
	if err := f.hostStore.UpsertProvider(c.ProviderInstanceConfig{InstanceID: instance, Kind: "claude", DisplayName: "Claude", Enabled: true, BinaryPath: agent, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}); err != nil {
		t.Fatal(err)
	}
	service := func(storage *SQLiteStorage) (*TerminalService, *ChatViewStore) {
		sessions, err := NewOwnedChatViewStore(storage, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
		terminals.AttachWorktreeResources(NewWorktreeResources(), &KeyedOperationQueue{})
		t.Cleanup(func() { terminals.Close(); _ = sessions.Close() })
		return terminals, sessions
	}
	host, _ := service(f.hostStore)
	desktop, views := service(f.desktopStore)
	client := f.connect(t, RemoteAgentTerminalCapability, host.HandleRelayShell, RemoteTerminalLinkCapability)
	tab := &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: "agent-tab", Kind: "terminal", Title: "Claude", CreatedAt: chatNow()}, ActivePaneID: "pane", Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: "pane"},
		Panes: []c.TerminalPaneConfig{{ID: "pane", ProviderInstanceID: &instance, Target: c.TerminalExecutionTarget{Kind: "ssh", ConnectionProfileID: f.target.ID}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: chatNow()}}}
	if _, err := views.OpenTerminalView("worktree", tab.ID, tab); err != nil {
		t.Fatal(err)
	}
	if rows, err := f.desktopStore.listChatHistory(f.ctx, c.ChatListRead{ProjectID: "project"}, 10); err != nil || len(rows) != 1 || rows[0].id != tab.ID {
		t.Fatal("the session cannot be found again after a restart", rows, err)
	}
	call := func(method string) any {
		t.Helper()
		raw, _ := json.Marshal(c.TerminalRequest{ConnectionProfileID: f.target.ID, WorktreeID: "worktree", TabID: tab.ID, PaneID: "pane", StreamID: "stream", ConfirmedRunningProcess: method == "close"})
		value, err := desktop.HandleHost(f.ctx, c.Request{Method: "terminal." + method, Params: raw}, func(context.Context, string) (*RemoteRPCClient, error) { return client, nil })
		if err != nil {
			t.Fatal(method, err)
		}
		return value
	}
	call("attach")
	defer call("close")
	ran := filepath.Join(f.hostRoot, "ran")
	for !fileExists(ran) {
		if f.ctx.Err() != nil {
			t.Fatal("the agent did not start in the host's checkout")
		}
		call("frame")
		time.Sleep(20 * time.Millisecond)
	}
	named := func() bool {
		saved, _, err := views.TerminalTab(tab.ID)
		if err != nil || saved == nil {
			t.Fatal("the desktop lost the Tab", err)
		}
		return saved.Panes[0].ProviderInstanceID != nil
	}
	if !named() {
		t.Fatal("the Tab forgot its running agent")
	}
	// A link it prints names a file of the host: it must open that Worktree's
	// file, even a script, and never a path the desktop would find on itself.
	link := func(value string) (c.TerminalLink, error) {
		raw, _ := json.Marshal(c.TerminalRequest{ConnectionProfileID: f.target.ID, WorktreeID: "worktree", TabID: tab.ID, PaneID: "pane", StreamID: "stream", Link: value})
		target, err := desktop.HandleHost(f.ctx, c.Request{Method: "terminal.link", Params: raw}, nil)
		if err != nil {
			return c.TerminalLink{}, err
		}
		return target.(c.TerminalLink), nil
	}
	if err := os.WriteFile(filepath.Join(f.hostRoot, "run.sh"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	if target, err := link("run.sh:3"); err != nil || target.Kind != "file" || target.WorktreeID != "worktree" || target.RelativePath != "run.sh" || target.Line != 3 {
		t.Fatal("a script of the host did not open in its Worktree", target, err)
	}
	if target, err := link(agent); err == nil {
		t.Fatal("a path outside the host's Worktrees resolved", target)
	}
	if err := os.WriteFile(filepath.Join(f.hostRoot, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for named() {
		if f.ctx.Err() != nil {
			t.Fatal("the Tab would start the finished agent again")
		}
		call("frame")
		time.Sleep(20 * time.Millisecond)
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

// An agent Terminal moves to another account by restarting its agent there.
// Accounts of an instance share its sessions, so the agent must resume the
// session the pane recorded, signed in as the new account, in the view's
// stream; restarting it in the middle of a Turn would cut that Turn.
func TestTerminalAgentContinuesItsSessionOnAnotherAccount(t *testing.T) {
	// On Windows the library is found without this variable.
	if runtime.GOOS != "windows" && os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("requires MYGO_GHOSTTY_VT pointing to the bundled library")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("SHELL", "/bin/sh")
	binary := fakeProgram(t, filepath.Join(dir, "provider"), `#!/bin/sh
[ "$1" != --session ] || printf 'resumed:%s\n' "${2##*[/\\]}"
account=${PI_CODING_AGENT_DIR%?auth}
printf 'account:%s\n' "${account##*[/\\]}"
[ ! -e "${0%/*}/stubborn" ] || { trap '' HUP; printf 'provider-ready\n'; exec /bin/sleep 60; }
printf 'provider-ready\n'
while IFS= read -r line; do :; done # Windows shows typed text only to a program that reads it.
`)
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store)
	sqliteExec(t, store, "UPDATE project_host_bindings SET root_path = ? WHERE id = 'binding'", dir)
	sqliteExec(t, store, "INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('terminal-test','project','binding',?,1,'available')", dir)
	instance := "pi"
	if err := store.UpsertProvider(c.ProviderInstanceConfig{InstanceID: instance, Kind: "pi", Enabled: true, BinaryPath: binary, DisplayName: "Pi", LaunchArgs: []string{}}); err != nil {
		t.Fatal(err)
	}
	const created = "2026-01-01T00:00:00.000Z"
	session, err := core.CreateBlankChatView("terminal-test")
	if err != nil {
		t.Fatal(err)
	}
	session, err = core.InsertViewSidebarTab(session, &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: "agent", Kind: "terminal", Title: "agent", Status: "ready", CreatedAt: created},
		ActivePaneID: "agent",
		Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: "agent"},
		Panes:        []c.TerminalPaneConfig{{ID: "agent", Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, ProviderInstanceID: &instance, CreatedAt: created}},
	})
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
	t.Cleanup(func() { _ = snapshots.Close() })
	shared := filepath.Join(dir, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(shared, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	accounts := filepath.Join(dir, "accounts")
	owner, err := NewProviderAccountRuntime(store, accounts, dir, dir, func() map[string]string { return map[string]string{"HOME": dir} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	other := "12345678-1234-4234-8234-1234567890b2"
	auth := filepath.Join(accounts, "pi", instance, other, "auth")
	if err := os.MkdirAll(auth, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(auth, managedProviderAccountMarker), []byte("pi\n"+other+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(auth, "auth.json"), []byte(`{"anthropic":{"type":"api_key","key":"fixture"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProviderAccount(StoredProviderAccount{AuthPath: auth, Summary: c.ProviderManagedAccountSummary{
		AccountID: other, ProviderInstanceID: instance, Provider: "pi", Backends: []string{"anthropic"}, AuthStatus: "authenticated", CreatedAt: created, UpdatedAt: created, LastAuthenticatedAt: created,
	}}); err != nil {
		t.Fatal(err)
	}
	service := NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
	hooks, err := NewAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	service.AttachAgentHooks(hooks)
	service.AttachAccounts(owner.Executions())
	t.Cleanup(service.Close)
	ctx := t.Context()
	call := func(method string, request c.TerminalRequest) error {
		t.Helper()
		params, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Handle(ctx, c.Request{Method: "terminal." + method, Params: params})
		return err
	}
	waitForOutput := func(pane *terminalPane, output string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !bytes.Contains(pane.term.Snapshot(), []byte(output)) {
			if time.Now().After(deadline) {
				t.Fatalf("PTY never displayed %q: %q", output, pane.term.Snapshot())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	key := terminalKey{"terminal-test", "agent", "agent"}
	request := c.TerminalRequest{WorktreeID: key.worktree, TabID: key.tab, PaneID: key.pane, StreamID: "view"}
	if err := call("attach", request); err != nil {
		t.Fatal(err)
	}
	first := service.panes[key]
	waitForOutput(first, "provider-ready")
	if first.account != nil {
		t.Fatalf("the agent started on account %q instead of the Provider's own sign-in", *first.account)
	}
	sessionFile := filepath.Join(shared, "sessions", "conversation.jsonl")
	if err := os.WriteFile(sessionFile, []byte(`{"type":"session","id":"conversation"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"eventName": "session_start", "session_id": "conversation", "session_file": sessionFile})
	event, err := http.NewRequestWithContext(ctx, http.MethodPost, hooks.endpoint+"/hook/pi", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	event.Header.Set("X-Hearth-Agent-Session-Token", first.activityHookToken())
	response, err := http.DefaultClient.Do(event)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()

	move := request
	move.ProviderAccountID = &other
	move.Colors = &c.TerminalColors{}
	hooks.mu.Lock()
	hooks.bindings[first.activityHookToken()].activity.parent = "working"
	hooks.mu.Unlock()
	var refusal *c.RuntimeError
	if err := call("agent.continueOnAccount", move); !errors.As(err, &refusal) || refusal.Code != "TERMINAL_AGENT_BUSY" || service.panes[key] != first {
		t.Fatalf("a working agent was restarted on another account: %v", err)
	}
	hooks.mu.Lock()
	hooks.bindings[first.activityHookToken()].activity.parent = "idle"
	hooks.mu.Unlock()

	if err := call("agent.continueOnAccount", move); err != nil {
		t.Fatal(err)
	}
	moved := service.panes[key]
	if moved == first || moved.account == nil || *moved.account != other {
		t.Fatal("the agent did not move to the account")
	}
	select {
	case <-first.term.Done():
	default:
		t.Fatal("the agent kept running on its old account")
	}
	waitForOutput(moved, "resumed:conversation.jsonl")
	waitForOutput(moved, "account:"+other)
	// The view sent this for the old agent's screen, as the mouse reports of
	// the modes that agent set, before it had a frame of the new one.
	stale := request
	stale.Data = []byte("stale-mouse-report")
	if err := call("input", stale); err != nil {
		t.Fatal(err)
	}
	if err := call("frame", request); err != nil {
		t.Fatalf("the view lost its stream: %v", err)
	}
	fresh := request
	fresh.Data = []byte("typed-after-frame")
	if err := call("input", fresh); err != nil {
		t.Fatal(err)
	}
	waitForOutput(moved, "typed-after-frame")
	if bytes.Contains(moved.term.Snapshot(), []byte("stale-mouse-report")) {
		t.Fatal("input meant for the old agent reached the new one")
	}
	// A view that comes back to a running agent sends to that agent at once.
	returned := request
	returned.StreamID, returned.Colors = "returned", move.Colors
	if err := call("attach", returned); err != nil {
		t.Fatal(err)
	}
	returned.Data = []byte("typed-on-return")
	if err := call("input", returned); err != nil {
		t.Fatal(err)
	}
	waitForOutput(moved, "typed-on-return")
	if err := call("attach", request); err != nil {
		t.Fatal(err)
	}

	// An account that cannot start leaves the agent running where it is.
	missing := "12345678-1234-4234-8234-1234567890c3"
	gone := move
	gone.ProviderAccountID = &missing
	hooks.mu.Lock()
	hooks.bindings[moved.activityHookToken()].activity.parent = "idle"
	hooks.mu.Unlock()
	if err := call("agent.continueOnAccount", gone); err == nil || service.panes[key] != moved {
		t.Fatalf("a removed account ended the running agent: %v", err)
	}

	if runtime.GOOS != "windows" {
		// An agent slow to end holds up only its own Terminal, and one that was
		// ended is replaced even when the request is given up.
		idle := func() {
			hooks.mu.Lock()
			defer hooks.mu.Unlock()
			hooks.bindings[service.panes[key].activityHookToken()].activity.parent = "idle"
		}
		stubborn := filepath.Join(filepath.Dir(binary), "stubborn")
		if err := os.WriteFile(stubborn, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		back := move
		back.ProviderAccountID = nil
		idle()
		if err := call("agent.continueOnAccount", back); err != nil {
			t.Fatal(err)
		}
		slow := service.panes[key]
		waitForOutput(slow, "provider-ready")
		if err := os.Remove(stubborn); err != nil {
			t.Fatal(err)
		}
		idle()
		params, _ := json.Marshal(move)
		abandoned, abandon := context.WithCancel(ctx)
		finished := make(chan error, 1)
		go func() {
			_, err := service.Handle(abandoned, c.Request{Method: "terminal.agent.continueOnAccount", Params: params})
			finished <- err
		}()
		for restarting := false; !restarting; time.Sleep(time.Millisecond) {
			service.mu.Lock()
			restarting = slow.restarting != nil
			service.mu.Unlock()
		}
		abandon()
		if _, err := service.Handle(ctx, c.Request{Method: "terminal.inventory", Params: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-finished:
			t.Fatal("other Terminals waited for this one's agent to end", err)
		default:
		}
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
		if now := service.panes[key]; now == slow || now.account == nil || *now.account != other {
			t.Fatal("the ended agent was not replaced")
		}
		waitForOutput(service.panes[key], "resumed:conversation.jsonl")
	}

	// A restored Terminal goes on with the account it ran on, not the
	// default one, until that account is removed.
	restart := func() *terminalPane {
		t.Helper()
		service.Close()
		service = NewTerminalService(store, snapshots, &RetiredTerminalTabs{})
		service.AttachAgentHooks(hooks)
		service.AttachAccounts(owner.Executions())
		t.Cleanup(service.Close)
		if err := call("attach", request); err != nil {
			t.Fatal(err)
		}
		waitForOutput(service.panes[key], "resumed:conversation.jsonl")
		return service.panes[key]
	}
	if restored := restart(); restored.account == nil || *restored.account != other {
		t.Fatal("the restored agent left its account", restored.account)
	}
	if _, err := store.DeleteProviderAccount(other); err != nil {
		t.Fatal(err)
	}
	if restored := restart(); restored.account != nil {
		t.Fatal("the agent did not fall back to the default account", *restored.account)
	}
}
