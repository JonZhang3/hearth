package app_test

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

func TestRuntimeProjectCreationCloneAndActivation(t *testing.T) {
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
	build := exec.Command("go", "build", "-o", executable, "./apps/runtime/cmd/runtime")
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
	client, err := runtimeclient.Connect(runtimeclient.Options{Executable: executable, DataRoot: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created := addTestFolder(t, client, filepath.Join(t.TempDir(), "original"), true)
	progress := make(chan c.ProjectCloneProgressEvent, 64)
	stop := client.Subscribe(func(e c.RuntimeEventEnvelope) {
		if p := e.Event.CloneProgress; p != nil {
			progress <- *p
		}
	})
	defer stop()
	id := uuid.NewString()
	remote := (&url.URL{Scheme: "file", Path: created.Project.RootPath}).String()
	folder, err := client.CloneProjectFolder(ctx, c.ProjectFolderCloneInput{OperationID: id, RemoteURL: remote, ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cloned := addTestFolder(t, client, folder.Path, false)
	select {
	case p := <-progress:
		if p.OperationID != id {
			t.Fatal("progress lost operation ownership", p)
		}
	default:
		t.Fatal("the clone reported no progress")
	}
	owner := app.NewProjectActivation(client)
	result, err := owner.ActivateProjectWhileCurrent(ctx, cloned.Project.ID, func() bool { return true })
	if err != nil || result == nil || result.Session == nil {
		t.Fatal("activation unavailable", err)
	}
	selected := result.Session.WorktreeID
	escape := t.TempDir() + string(filepath.Separator) + ".."
	if _, err = client.AddProjectFolders(ctx, c.ProjectFoldersInput{Paths: []string{escape}, Create: []string{escape}}); err == nil {
		t.Fatal("unsafe create name crossed production boundary")
	}
	var linked c.WorktreeCreateResult
	err = client.Request(ctx, "worktree.create", c.WorktreeCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "review", BaseRef: "HEAD", BranchName: "review",
	}, &linked)
	if err != nil {
		t.Fatal("create linked Worktree", err)
	}
	t.Run("discover and save from the linked Worktree", func(t *testing.T) {
		directory := filepath.Join(linked.Worktree.Path, "command-fixture")
		if err := os.Mkdir(directory, 0755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(directory); err != nil {
				t.Error(err)
			}
		})
		if err := os.WriteFile(filepath.Join(directory, "package.json"), []byte(`{"scripts":{"check":"touch MUST_NOT_RUN"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := client.DiscoverScripts(ctx, linked.Worktree.ID)
		if err != nil || len(result.Candidates) != 1 {
			t.Fatal("linked Worktree command was not discovered", result, err)
		}
		candidate := result.Candidates[0]
		if candidate.WorkingDirectory != "command-fixture" || candidate.Command != "npm run check" {
			t.Fatal("discovery returned the wrong launcher or Worktree-relative directory", candidate)
		}
		input := c.ScriptCreateManyInput{ProjectID: cloned.Project.ID, Items: []c.ScriptCreateInput{{
			Name: candidate.Name, Command: candidate.Command, WorkingDirectory: candidate.WorkingDirectory,
		}}}
		saved, err := client.CreateScripts(ctx, input)
		if err != nil || len(saved.Created) != 1 || saved.Created[0].WorkingDirectory != candidate.WorkingDirectory {
			t.Fatal("selection lost its execution directory during persistence", saved, err)
		}
		repeated, err := client.CreateScripts(ctx, input)
		if err != nil || repeated.Skipped != 1 || len(repeated.Created) != 0 {
			t.Fatal("re-adding the same discovery candidate created a duplicate", repeated, err)
		}
		if _, err := os.Stat(filepath.Join(directory, "MUST_NOT_RUN")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("discovery or save executed project code", err)
		}
	})
	verifyNavigationRetainsResources(t, ctx, client, owner, created.Project.ID, selected, linked.Worktree.ID)
	linkedSelection, err := owner.Select(ctx, linked.Worktree.ID)
	if err != nil {
		t.Fatal("select linked Worktree", err)
	}
	tabID := uuid.NewString()
	draftChat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{
		WorktreeID: linked.Worktree.ID, TabID: tabID, TargetGroupID: linkedSelection.Session.FocusedGroupID, OpenMode: "preview",
	})
	if err != nil {
		t.Fatal("create unsent Chat", err)
	}
	threadID := draftChat.Snapshot.Thread.ID
	const draftText = "待验证的 Worktree 草稿"
	if _, err := client.SaveChatDraft(ctx, c.ChatDraftUpdateInput{ThreadID: threadID, Draft: draftText, ExpectedDraftRevision: draftChat.Snapshot.Thread.DraftRevision}); err != nil {
		t.Fatal("save unsent draft", err)
	}
	move := c.ChatEmptyTabMoveInput{ThreadID: threadID, TabID: tabID, TargetWorktreeID: uuid.NewString(), TargetGroupID: result.Session.FocusedGroupID}
	if rejected, err := client.MoveEmptyChat(ctx, move); err == nil || rejected != nil {
		t.Fatal("move to a missing Worktree returned a result the UI could adopt", err)
	}
	unchanged, err := client.ReadChat(ctx, threadID)
	if err != nil || unchanged.Thread.WorktreeID != linked.Worktree.ID || unchanged.Thread.Draft != draftText {
		t.Fatal("rejected move lost source ownership or draft", err)
	}
	move.TargetWorktreeID = selected
	moved, err := client.MoveEmptyChat(ctx, move)
	if err != nil || moved.Snapshot.Thread.WorktreeID != selected || moved.Snapshot.Thread.Draft != draftText {
		t.Fatal("moving the preview lost source or draft state", err)
	}
	input := c.WorktreeRemoveInput{WorktreeID: linked.Worktree.ID, DeleteWorktree: true, DeleteBranch: true}
	dirtyPath := filepath.Join(linked.Worktree.Path, "unsaved.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep until inspection is clean"), 0600); err != nil {
		t.Fatal(err)
	}
	var inspection c.WorktreeRemoveInspection
	if err := client.Request(ctx, "worktree.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) == 0 {
		t.Fatal("inspection did not report dirty checkout", err)
	}
	var removed c.WorktreeRemoveResult
	if err := client.Request(ctx, "worktree.remove", input, &removed); err == nil {
		t.Fatal("dirty checkout was removed after inspection")
	}
	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}
	if err := client.Request(ctx, "worktree.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) != 0 || inspection.Branch == nil {
		t.Fatal("refreshed inspection did not clear the blocker", err)
	}
	input.ExpectedBranch = inspection.Branch
	if err := client.Request(ctx, "worktree.remove", input, &removed); err != nil || removed.DeletedBranch == nil || *removed.DeletedBranch != "review" {
		t.Fatal("confirmed worktree and branch removal did not complete", err)
	}
	projects, err := client.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range projects {
		if slices.ContainsFunc(project.Worktrees, func(w c.Worktree) bool { return w.ID == linked.Worktree.ID && w.Availability == "available" }) {
			t.Fatal("the removed Worktree is still available")
		}
	}
	if _, err := os.Stat(linked.Worktree.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed checkout still exists", err)
	}
	var kept c.WorktreeCreateResult
	if err := client.Request(ctx, "worktree.create", c.WorktreeCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "keep", BaseRef: "HEAD", BranchName: "keep",
	}, &kept); err != nil {
		t.Fatal("create Worktree to remove from the sidebar only", err)
	}
	removeOnly := c.WorktreeRemoveInput{WorktreeID: kept.Worktree.ID}
	if err := client.Request(ctx, "worktree.remove", removeOnly, &removed); err != nil {
		t.Fatal("remove inactive Worktree and keep its checkout", err)
	}
	if _, err := os.Stat(kept.Worktree.Path); err != nil {
		t.Fatal("removing from the sidebar deleted the checkout", err)
	}
	client.Close()
	restarted, err := runtimeclient.Connect(runtimeclient.Options{Executable: executable, DataRoot: data})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restored, err := app.NewProjectActivation(restarted).Load(ctx)
	if err != nil || restored == nil || !slices.ContainsFunc(restored.Projects, func(p c.ProjectWithWorktrees) bool { return p.Project.ID == cloned.Project.ID }) {
		t.Fatal("restart lost registered Project", err)
	}
	restoredChat, err := restarted.ReadChat(ctx, threadID)
	if err != nil || restoredChat.Thread.WorktreeID != selected || restoredChat.Thread.Draft != draftText {
		t.Fatal("restart lost the relocated Chat or its unsent draft", err)
	}
	for _, project := range restored.Projects {
		for _, worktree := range project.Worktrees {
			if worktree.Availability == "available" && (worktree.ID == linked.Worktree.ID || worktree.ID == kept.Worktree.ID) {
				t.Fatal("restart brought a removed Worktree back into the sidebar")
			}
		}
	}
}

// A switch must never replace the originating Worktree's live PTY.
func verifyNavigationRetainsResources(t *testing.T, ctx context.Context, client *runtimeclient.Client, owner *app.ProjectActivation, firstProject, middle, last string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	first, err := owner.ActivateProjectWhileCurrent(ctx, firstProject, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	start := first.Session.WorktreeID
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pty := c.TerminalRequest{WorktreeID: start, TabID: uuid.NewString(), PaneID: uuid.NewString(), StreamID: uuid.NewString()}
	terminal := &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: pty.TabID, Kind: "terminal", Title: "Worktree verification", Status: "ready", CreatedAt: now},
		ActivePaneID: pty.PaneID, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: pty.PaneID},
		Panes: []c.TerminalPaneConfig{{ID: pty.PaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	next, err := core.InsertViewSidebarTab(first.Session, terminal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.UpdateChatView(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err = client.Request(ctx, "terminal.attach", pty, nil); err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pty.ConfirmedRunningProcess = true
		_ = client.Request(closeCtx, "terminal.close", pty, nil)
	}()
	output := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var frame c.TerminalFrame
			if err := client.Request(ctx, "terminal.frame", pty, &frame); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(frame.Data, []byte(want)) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("the Terminal did not show %q", want)
	}
	pty.Data = []byte("HEARTH_TEST_STATE='hearth-pty-previous-'\"shell\"\n")
	if err = client.Request(ctx, "terminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{middle, last} {
		if _, err := owner.Select(ctx, want); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = owner.Select(ctx, "missing-worktree"); err == nil {
		t.Fatal("invalid target was accepted")
	}
	if _, err := owner.Select(ctx, start); err != nil {
		t.Fatal(err)
	}
	// Ctrl-C ends the program that runs in the Shell, and only that.
	pty.Data = []byte("echo running-$((40+2)); sleep 60\n")
	if err = client.Request(ctx, "terminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	output("running-42")
	pty.Data = []byte("\x03")
	if err = client.Request(ctx, "terminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	pty.Data = []byte("printf '%s\\n' \"$HEARTH_TEST_STATE\"\n")
	if err = client.Request(ctx, "terminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	output("hearth-pty-previous-shell")
}

// addTestFolder makes a Project of the folder at path, which is created if asked.
func addTestFolder(t *testing.T, client *runtimeclient.Client, path string, create bool) *c.ProjectWithWorktrees {
	t.Helper()
	input := c.ProjectFoldersInput{Paths: []string{path}}
	if create {
		input.Create = input.Paths
	}
	project, err := client.AddProjectFolders(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return project
}
