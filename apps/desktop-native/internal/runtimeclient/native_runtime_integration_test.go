package runtimeclient

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// The actual production entry must accept the host constraints that gate CLI
// work; testing a fixture dispatcher cannot detect an unmounted policy service.
// This opt-in build/process check opens no windows and isolates Provider homes,
// disables update networking and makes external CLIs unavailable.
func TestNativeRuntimeOwnsHostPolicyProtocol(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 for the production Runtime build/process check")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(cwd, "../../../.."))
	name := "hearth-runtime"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	executable := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", executable, "./apps/desktop-native/cmd/hearth-runtime")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("production Runtime build: %v\n%s", err, output)
	}
	data := t.TempDir()
	storage, err := r.OpenSQLiteStorage(filepath.Join(data, "hearth.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	settings.CheckForUpdates = false
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	client, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err = client.UpdateProviderHostPower(ctx, c.ProviderHostPowerState{Locked: true, ThermalState: "serious"}); err != nil {
		t.Fatal(err)
	}
	if err = client.ReportProviderBackgroundActivity(ctx, c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 45000, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	if err = client.Request(ctx, "provider.hostPower.update", map[string]any{"locked": "invalid"}, nil); err == nil {
		t.Fatal("production host policy accepted an invalid constraint envelope")
	}
	var snapshot c.AgentNavigationSnapshot
	if err = client.Request(ctx, "workspaceSession.agentSnapshot", struct{}{}, &snapshot); err != nil {
		t.Fatal(err)
	}
}

// A real creation/clone must survive the production RPC boundary and restart;
// successful registration must activate the main Workspace rather than a branch-name guess.
func TestNativeRuntimeProjectCreationCloneAndActivation(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in production Runtime build/process check")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(cwd, "../../../.."))
	executable := filepath.Join(t.TempDir(), "hearth-runtime")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	build := exec.Command("go", "build", "-o", executable, "./apps/desktop-native/cmd/hearth-runtime")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Hearth Verification")
	t.Setenv("GIT_AUTHOR_EMAIL", "verification@example.test")
	t.Setenv("GIT_COMMITTER_NAME", "Hearth Verification")
	t.Setenv("GIT_COMMITTER_EMAIL", "verification@example.test")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("SHELL", "/bin/sh")
	data := t.TempDir()
	client, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created, err := client.CreateProject(ctx, c.ProjectCreateInput{Name: "original", ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	progress := make(chan c.ProjectCloneProgressEvent, 64)
	stop := client.Subscribe(func(e c.RuntimeEventEnvelope) {
		if p := e.Event.CloneProgress; p != nil {
			progress <- *p
		}
	})
	defer stop()
	id := uuid.NewString()
	remote := (&url.URL{Scheme: "file", Path: created.Project.RootPath}).String()
	cloned, err := client.CloneProject(ctx, c.ProjectCloneInput{OperationID: id, RemoteURL: remote, ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case p := <-progress:
			if p.OperationID != id {
				t.Fatal("progress lost operation ownership", p)
			}
			if p.Phase == "finalizing" {
				goto activated
			}
		case <-ctx.Done():
			t.Fatal("no completion progress")
		}
	}
activated:
	owner := app.NewProjectActivation(client)
	result, err := owner.ActivateProject(ctx, cloned.Project.ID)
	if err != nil || result == nil || result.Session == nil {
		t.Fatal("activation unavailable", err)
	}
	selected := result.Session.WorkspaceID
	if result.Application.CurrentWorkspaceID == nil || *result.Application.CurrentWorkspaceID != selected || result.Application.CurrentProjectID == nil || *result.Application.CurrentProjectID != cloned.Project.ID {
		t.Fatal("activation selected wrong owner")
	}
	if _, err = client.CreateProject(ctx, c.ProjectCreateInput{Name: "../escape", ParentPath: t.TempDir()}); err == nil {
		t.Fatal("unsafe create name crossed production boundary")
	}
	var linked c.WorkspaceCreateResult
	err = client.Request(ctx, "workspace.create", c.WorkspaceCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "review", BaseRef: "HEAD", BranchName: "review",
	}, &linked)
	if err != nil {
		t.Fatal("create linked Workspace", err)
	}
	verifyNavigationRetainsResources(t, ctx, client, owner, created.Project.ID, selected, linked.Workspace.ID)
	linkedSelection, err := owner.Select(ctx, linked.Workspace.ID)
	if err != nil {
		t.Fatal("select linked Workspace", err)
	}
	tabID := uuid.NewString()
	draftChat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{
		WorkspaceID: linked.Workspace.ID, TabID: tabID, TargetGroupID: linkedSelection.Session.FocusedGroupID, OpenMode: "preview",
	})
	if err != nil {
		t.Fatal("create unsent Chat", err)
	}
	threadID := draftChat.Snapshot.Thread.ID
	const draftText = "待验证的 Workspace 草稿"
	if _, err := client.SaveChatDraft(ctx, c.ChatDraftUpdateInput{ThreadID: threadID, Draft: draftText, ExpectedDraftRevision: draftChat.Snapshot.Thread.DraftRevision}); err != nil {
		t.Fatal("save unsent draft", err)
	}
	move := c.ChatEmptyTabMoveInput{ThreadID: threadID, TabID: tabID, TargetWorkspaceID: selected, TargetGroupID: "missing-group"}
	if rejected, err := client.MoveEmptyChat(ctx, move); err == nil || rejected != nil {
		t.Fatal("move to a missing group returned a result the UI could adopt", err)
	}
	unchanged, err := client.ReadChat(ctx, threadID)
	if err != nil || unchanged.Thread.WorkspaceID != linked.Workspace.ID || unchanged.Thread.Draft != draftText {
		t.Fatal("rejected move lost source ownership or draft", err)
	}
	move.TargetGroupID = result.Session.FocusedGroupID
	moved, err := client.MoveEmptyChat(ctx, move)
	if err != nil || moved.Snapshot.Thread.WorkspaceID != selected || moved.Snapshot.Thread.Draft != draftText || len(moved.SourceWorkspaceSession.Tabs) != 0 {
		t.Fatal("moving the preview lost source or draft state", err)
	}
	input := c.WorkspaceRemoveInput{WorkspaceID: linked.Workspace.ID, DeleteWorktree: true, DeleteBranch: true}
	dirtyPath := filepath.Join(linked.Workspace.Path, "unsaved.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep until inspection is clean"), 0600); err != nil {
		t.Fatal(err)
	}
	var inspection c.WorkspaceRemoveInspection
	if err := client.Request(ctx, "workspace.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) == 0 {
		t.Fatal("inspection did not report dirty checkout", err)
	}
	var removed c.WorkspaceRemoveResult
	if err := client.Request(ctx, "workspace.remove", input, &removed); err == nil {
		t.Fatal("dirty checkout was removed after inspection")
	}
	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}
	if err := client.Request(ctx, "workspace.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) != 0 || inspection.Branch == nil {
		t.Fatal("refreshed inspection did not clear the blocker", err)
	}
	input.ExpectedBranch = inspection.Branch
	if err := client.Request(ctx, "workspace.remove", input, &removed); err != nil || removed.DeletedBranch == nil || *removed.DeletedBranch != "review" {
		t.Fatal("confirmed worktree and branch removal did not complete", err)
	}
	if _, err := client.UpdateWorkspaceSession(ctx, linkedSelection.Session); err == nil {
		t.Fatal("a late desktop write recreated the removed Workspace session")
	}
	fallback, err := owner.AfterWorkspaceRemoval(ctx, linked.Workspace.ID, *linkedSelection.Application)
	if err != nil || fallback.Session == nil || fallback.Session.WorkspaceID != selected {
		t.Fatal("removal did not return to the owning main Workspace", err)
	}
	if _, err := os.Stat(linked.Workspace.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed checkout still exists", err)
	}
	var kept c.WorkspaceCreateResult
	if err := client.Request(ctx, "workspace.create", c.WorkspaceCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "keep", BaseRef: "HEAD", BranchName: "keep",
	}, &kept); err != nil {
		t.Fatal("create Workspace to remove from the sidebar only", err)
	}
	removeOnly := c.WorkspaceRemoveInput{WorkspaceID: kept.Workspace.ID}
	if err := client.Request(ctx, "workspace.remove", removeOnly, &removed); err != nil {
		t.Fatal("remove inactive Workspace and keep its checkout", err)
	}
	if _, err := os.Stat(kept.Workspace.Path); err != nil {
		t.Fatal("removing from the sidebar deleted the checkout", err)
	}
	client.Close()
	restarted, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restored, err := app.NewProjectActivation(restarted).Load(ctx)
	if err != nil || restored == nil || restored.Session == nil || restored.Session.WorkspaceID != selected || len(restored.Projects) != 2 {
		t.Fatal("restart lost registered Project or active Workspace", err)
	}
	restoredChat, err := restarted.ReadChat(ctx, threadID)
	if err != nil || restoredChat.Thread.WorkspaceID != selected || restoredChat.Thread.Draft != draftText {
		t.Fatal("restart lost the relocated Chat or its unsent draft", err)
	}
	group := restored.Session.TabGroups[0]
	if group.PreviewTabID == nil || *group.PreviewTabID != tabID {
		t.Fatal("restart changed the relocated preview into another tab")
	}
	for _, project := range restored.Projects {
		for _, workspace := range project.Workspaces {
			if workspace.ID == linked.Workspace.ID || workspace.ID == kept.Workspace.ID {
				t.Fatal("restart brought a removed Workspace back into the sidebar")
			}
		}
	}
}

// A switch must never replace the originating Workspace's live PTY or tab snapshot.
func verifyNavigationRetainsResources(t *testing.T, ctx context.Context, client *Client, owner *app.ProjectActivation, firstProject, middle, last string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	first, err := owner.ActivateProject(ctx, firstProject)
	if err != nil {
		t.Fatal(err)
	}
	start := first.Session.WorkspaceID
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pty := c.NativeTerminalRequest{WorkspaceID: start, TabID: uuid.NewString(), PaneID: uuid.NewString(), StreamID: uuid.NewString()}
	terminal := &c.TerminalTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: pty.TabID, Kind: "terminal", Title: "Workspace verification", Status: "ready", CreatedAt: now},
		ActivePaneID:     pty.PaneID, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: pty.PaneID},
		Panes: []c.TerminalPaneConfig{{ID: pty.PaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "workspace"}, CreatedAt: now}},
	}
	browser := &c.BrowserTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "browser", Title: "Browser", Status: "ready", CreatedAt: now},
		WorkspaceID:      start, URL: "https://example.test/workspace-a", ProfileID: "default", Viewport: c.BrowserViewport{Mode: "fill"}, ColorScheme: "system", Zoom: 1,
	}
	next, err := core.InsertWorkspaceSidebarTab(first.Session, terminal)
	if err == nil {
		next, err = core.InsertWorkspaceSidebarTab(next, browser)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.UpdateWorkspaceSession(ctx, next); err != nil {
		t.Fatal(err)
	}
	chat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{WorkspaceID: start, TabID: uuid.NewString(), TargetGroupID: next.FocusedGroupID, OpenMode: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Request(ctx, "nativeTerminal.attach", pty, nil); err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pty.ConfirmedRunningProcess = true
		_ = client.Request(closeCtx, "nativeTerminal.close", pty, nil)
	}()
	const proof = "hearth-pty-previous-shell"
	pty.Data = []byte("HEARTH_TEST_STATE='hearth-pty-previous-'\"shell\"\n")
	if err = client.Request(ctx, "nativeTerminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{middle, last} {
		if switched, err := owner.Select(ctx, want); err != nil || switched.Session.WorkspaceID != want {
			t.Fatal("switch activated the wrong Workspace", err)
		}
	}
	if _, err = owner.Select(ctx, "missing-workspace"); err == nil {
		t.Fatal("invalid target was accepted")
	}
	saved, err := owner.Load(ctx)
	if err != nil || saved.Session.WorkspaceID != last {
		t.Fatal("failed switch lost the last committed Workspace", err)
	}
	restored, err := owner.Select(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	foundBrowser, foundChat := false, false
	for _, tab := range restored.Session.Tabs {
		switch tab := tab.(type) {
		case *c.BrowserTab:
			foundBrowser = tab.ID == browser.ID && tab.WorkspaceID == start && tab.URL == browser.URL
		case *c.ChatTab:
			foundChat = tab.ThreadID == chat.Snapshot.Thread.ID && tab.WorkspaceID == start
		}
	}
	if !foundBrowser || !foundChat {
		t.Fatal("switch lost the originating Chat or Browser tab")
	}
	pty.Data = []byte("printf '%s\\n' \"$HEARTH_TEST_STATE\"\n")
	if err = client.Request(ctx, "nativeTerminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var frame c.NativeTerminalFrame
		if err = client.Request(ctx, "nativeTerminal.frame", pty, &frame); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(frame.Data, []byte(proof)) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("returning to the Workspace did not retain the original Shell state")
}
