package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestResourceRestartWaitsForFileOperations(t *testing.T) {
	var d desktop
	d.explorer.files = map[string]*fileView{"editor": {saving: true}}
	if !d.resourceActionsPending(resourceRestart) || d.resourceActionsPending(resourceTerminate) {
		t.Fatal("a single-file save must prevent restart without preventing terminal termination")
	}
	d.explorer.files["editor"].saving = false
	d.explorer.autoSave.busy = true
	if !d.resourceActionsPending(resourceRestart) {
		t.Fatal("restart admitted while Save All was still running")
	}
	d.explorer.autoSave.busy = false
	release := d.reserveExplorerMutation("work", "draft.md")
	if release == nil || !d.resourceActionsPending(resourceRestart) {
		t.Fatal("restart admitted while a path mutation was still reconciling")
	}
	release()
	if d.resourceActionsPending(resourceRestart) {
		t.Fatal("settled file operations should allow restart")
	}
	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	if d.reserveExplorerMutation("work", "draft.md") != nil {
		t.Fatal("a file mutation was admitted while restarting")
	}
	file := &c.FileTab{WorktreeID: "work", RelativePath: "draft.md"}
	view := &fileView{result: &c.FileReadResult{Kind: "text"}}
	if d.writeFile(file, view, c.FileDiskBaseline{}) {
		t.Fatal("a new file save was admitted while restarting")
	}
	d.saveAllFiles()
	if d.explorer.autoSave.busy {
		t.Fatal("Save All was admitted while restarting")
	}
}

func TestResourceRestartWaitsForGitResultsAndFollowupWrites(t *testing.T) {
	var d desktop
	worktree := &sourceWorktree{id: "work"}
	finishCommit := d.beginSourceWrite(worktree)
	if finishCommit == nil || !d.resourceActionsPending(resourceRestart) || d.resourceActionsPending(resourceTerminate) {
		t.Fatal("a pending commit should block the restart and leave terminal termination available")
	}
	// The commit result clears per-Worktree busy state before its push
	// follow-up, while the overall operation still owns its completion.
	worktree.busy = false
	if !d.runtimeRestartWritesPending() {
		t.Fatal("the restart preflight passed before the commit result was delivered")
	}
	finishPush := d.beginSourceWrite(worktree)
	if finishPush == nil {
		t.Fatal("a completed commit could not start its follow-up push")
	}
	finishCommit()
	if !d.resourceActionsPending(resourceRestart) {
		t.Fatal("the restart could interrupt the follow-up push")
	}
	finishPush()
	if d.resourceActionsPending(resourceRestart) {
		t.Fatal("settled Git operations should allow restart")
	}

	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	if d.runSourceAction(&sourceWorktree{id: "other"}, "git.change", c.SourceControlRequest{Action: "stage-all"}, false, nil) {
		t.Fatal("a new Git write was admitted while restarting")
	}
}

func TestResourceRestartWaitsForProviderMaintenance(t *testing.T) {
	var d desktop
	d.sidebarProviders.updating = true
	if !d.resourceActionsPending(resourceRestart) || !d.runtimeRestartWritesPending() {
		t.Fatal("provider maintenance must prevent restart at confirmation and before stopping")
	}
	d.sidebarProviders.updating = false
	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	d.maintainProvider(c.ProviderSettingsEntry{}, "install", "")
	if d.sidebarProviders.updating {
		t.Fatal("provider installation was admitted during restart")
	}
}
