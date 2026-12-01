package main

import (
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestUncommittedDiffShowsOneFileAndAnnouncesNetLineCounts(t *testing.T) {
	collection := "uncommitted"
	tab := &c.GitDiffTab{WorktreeTabBase: c.WorktreeTabBase{ID: "diff"}, Collection: &collection}
	tr := i18n.Translator{Locale: "en"}
	status := c.SourceControlStatus{
		Entries: []c.SourceControlChange{
			{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "staged", Path: "shared.txt", PreviousPath: "old.txt"}, Additions: new(1), Deletions: new(1)},
			{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "unstaged", Path: "shared.txt"}, Additions: new(1), Deletions: new(1)},
			{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "untracked", Path: "new.txt"}, Additions: new(1), Deletions: new(0)},
		},
		WorktreeFileLineStats: map[string]c.SourceControlLineStats{"shared.txt": {Additions: 1, Deletions: 1}},
	}
	view := &sourceDiffView{tab: tab, entries: sourceUncommittedDiffEntries(status), files: make(map[string]*sourceDiffFile)}
	if len(view.entries) != 2 || view.entries[0].Area != c.GitDiffAreaCombined || view.entries[0].PreviousPath == nil || *view.entries[0].PreviousPath != "old.txt" {
		t.Fatalf("the two areas did not become one diff with the committed path: %+v", view.entries)
	}
	for _, entry := range view.entries {
		view.files[view.fileKey(entry.GitDiffSource)] = &sourceDiffFile{}
	}
	d := &desktop{tr: tr, theme: u.NewTheme(false, nil)}
	d.sourceControl.diffs = map[string]*sourceDiffView{tab.ID: view}
	window := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.sourceDiff(ctx, tab)
	}, 900, 400)
	window.Frame()

	node, ok := window.AccessByRole(n.RoleButton, "old.txt → shared.txt")
	if !ok || node.Description != tr.DiffViewerLineStatistics("1", "1") {
		t.Fatalf("merged file button does not expose the net counts: %+v", node)
	}
	if window.HasText(tr.SourceControlAreaStaged()) || window.HasText(tr.SourceControlAreaUnstaged()) {
		t.Fatal("the merged row still has an index-area label")
	}
}

func TestOpenDiffTabTitleFollowsLanguageAcrossPresentations(t *testing.T) {
	oldLanguage := i18n.Translator{Locale: "zh-CN"}
	newLanguage := i18n.Translator{Locale: "en"}
	d := &desktop{tr: oldLanguage}
	for _, tc := range []struct {
		collection string
		label      func(i18n.Translator) string
	}{
		{"uncommitted", i18n.Translator.DiffViewerUncommitted},
		{"commit", func(tr i18n.Translator) string { return tr.SourceControlDiffToolbarCommitSource("01234567") }},
		{"turn", i18n.Translator.DiffViewerTurn},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			savedTitle := tc.label(oldLanguage)
			tab := &c.GitDiffTab{
				WorktreeTabBase: c.WorktreeTabBase{ID: "diff", Title: savedTitle, Status: "ready"},
				Collection:      &tc.collection,
				Source:          c.GitDiffSource{Commit: "0123456789", Path: "src/file.go"},
			}
			d.tr = oldLanguage
			if got := d.worktreeResourceTab("worktree", tab).Label; got != savedTitle {
				t.Fatalf("initial title = %q, want %q", got, savedTitle)
			}
			d.tr = newLanguage
			searchTitle, _, _ := d.tabPresentation(tab)
			for _, title := range []string{d.worktreeResourceTab("worktree", tab).Label, d.sourceDiffTitle(tab), searchTitle} {
				if want := tc.label(newLanguage); title != want {
					t.Errorf("open diff title = %q, want %q after changing language", title, want)
				}
			}
			if tab.Title != savedTitle {
				t.Error("presenting the localized title changed the saved tab")
			}
		})
	}
}

func TestSourceDiffFindIncludesCollapsedContextAndRemovedLines(t *testing.T) {
	unchanged := "before\n1\n2\n3\n4\nNeedle in context\n5\n6\n7\n8\n"
	state := editor.DiffState{
		Old: editor.NewBuffer(unchanged + "needle removed\n"),
		New: editor.NewBuffer(unchanged + "NEEDLE added\n"),
	}
	want := []editor.DiffLineRange{
		{Side: editor.DiffNew, Start: 5, End: 5},
		{Side: editor.DiffNew, Start: 10, End: 10},
		{Side: editor.DiffOld, Start: 10, End: 10},
	}
	if got := sourceDiffMatches(&state, "needle"); !slices.Equal(got, want) {
		t.Fatalf("expected context once and both sides of the change, got %+v", got)
	}
}

func TestSourceTurnDiffRefreshDoesNotCrossWorktreeThreadOrTurn(t *testing.T) {
	turn, otherTurn := "turn", "other-turn"
	views := make(map[string]*sourceDiffView)
	for _, fixture := range []struct {
		key, worktree, thread string
		turn                  *string
	}{
		{"current", "worktree", "thread", &turn},
		{"other-worktree", "other-worktree", "thread", &turn},
		{"other-thread", "worktree", "other-thread", &turn},
		{"other-turn", "worktree", "thread", &otherTurn},
	} {
		views[fixture.key] = &sourceDiffView{
			tab: &c.GitDiffTab{
				WorktreeID: fixture.worktree,
				Source:     c.GitDiffSource{Kind: "chat-activity", ThreadID: fixture.thread, TurnID: fixture.turn},
			},
			loading: true,
		}
	}
	d := &desktop{sourceControl: sourceControlState{diffs: views}}
	event := c.ChatUpdatedEvent{
		WorktreeID: "worktree", ThreadID: "thread",
		Activities: []c.ChatActivity{{ID: "activity", LogicalTurnID: turn, EventType: "codex.diff.updated", UpdatedAt: "1"}},
	}
	d.refreshSourceTurnDiffs(&event)
	for key, view := range views {
		if view.refreshPending != (key == "current") {
			t.Errorf("unexpected refresh state for %s: %t", key, view.refreshPending)
		}
	}
	current := views["current"]
	current.refreshPending = false
	d.refreshSourceTurnDiffs(&event)
	if current.refreshPending {
		t.Fatal("replayed activity replaced the pending revision")
	}
	event.Activities[0].UpdatedAt = "2"
	d.refreshSourceTurnDiffs(&event)
	if !current.refreshPending {
		t.Fatal("newer evidence would leave the open Diff stale")
	}
}

func TestSourceDiffKeepsLateFocusInTheRequestedGitArea(t *testing.T) {
	staged := c.GitDiffSource{Kind: "status", Area: "staged", Path: "same.txt"}
	unstaged := c.GitDiffSource{Kind: "status", Area: "unstaged", Path: "same.txt"}
	v := &sourceDiffView{pendingFocus: sourceDiffKey(unstaged)}
	v.applyPendingFocus()
	v.entries = []c.SourceControlDiffEntry{{GitDiffSource: staged}, {GitDiffSource: unstaged}}
	v.files = map[string]*sourceDiffFile{sourceDiffKey(staged): {}, sourceDiffKey(unstaged): {}}
	v.applyPendingFocus()
	if !v.files[sourceDiffKey(unstaged)].open || v.files[sourceDiffKey(staged)].open || v.pendingFocus != "" {
		t.Fatal("late collection load did not apply the original file and stage selection")
	}
}

func TestSourceChangesKeepMovedFilesVisible(t *testing.T) {
	prefs := c.WorktreeSourceControlState{
		CollapsedChangeAreas: []string{"staged", "untracked"},
		CollapsedBranchPaths: []string{"staged:src", "staged:src/nested", "untracked:other"},
	}
	before := []c.SourceControlChange{
		{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "unstaged", Path: "src/nested/edit.go"}},
		{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "staged", Path: "src/other.go"}},
	}
	after := slices.Clone(before)
	after[0].Area = "staged"
	if !reconcileSourceChangeDisclosure(&prefs, projectSourceChangeRows(prefs, before, false), after) {
		t.Fatal("visible file moved into a folded group but disclosure did not update")
	}
	rows := projectSourceChangeRows(prefs, after, false)
	if !slices.ContainsFunc(rows, func(row sourceChangeRow) bool { return row.key == sourceChangeKey(after[0]) }) {
		t.Fatal("moved file disappeared from the list")
	}
	if !slices.Equal(prefs.CollapsedChangeAreas, []string{"untracked"}) ||
		!slices.Equal(prefs.CollapsedBranchPaths, []string{"untracked:other"}) {
		t.Fatalf("unrelated disclosure changed: %+v", prefs)
	}
}

func TestSourceChangesKeepExpandedParentWhenDirectoryCompacts(t *testing.T) {
	prefs := c.WorktreeSourceControlState{CollapsedBranchPaths: []string{"unstaged:src/nested"}}
	before := []c.SourceControlChange{
		{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "unstaged", Path: "src/nested/edit.go"}},
		{ExplorerGitDecoration: c.ExplorerGitDecoration{Area: "unstaged", Path: "src/other.go"}},
	}
	after := before[:1]
	reconcileSourceChangeDisclosure(&prefs, projectSourceChangeRows(prefs, before, false), after)
	rows := projectSourceChangeRows(prefs, after, false)
	if !slices.ContainsFunc(rows, func(row sourceChangeRow) bool { return row.key == sourceChangeKey(after[0]) }) {
		t.Fatal("compacting the directory caused the previously expanded parent to collapse")
	}
}
