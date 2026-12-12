package main

import (
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestWorktreeRemovalClearsBranchConsentWhenKeepingTheCheckout(t *testing.T) {
	branch := "unmerged"
	s := &sidebarWorktreeRemoval{
		open: true, worktree: c.Worktree{ID: "worktree", Path: "/checkout", Branch: &branch},
		inspection: &c.WorktreeRemoveInspection{Branch: &branch, MergeStatus: "unmerged", Blockers: []string{"dirty-files"}},
	}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, worktreeRemoval: s}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.worktreeRemovalDialog(ctx)
	}, 900, 650, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	click := func(label string) {
		t.Helper()
		box, ok := view.AccessByRole(n.RoleCheckBox, label)
		if !ok {
			t.Fatalf("missing checkbox %q", label)
		}
		view.ClickAt(box.Bounds.X+box.Bounds.W/2, box.Bounds.Y+box.Bounds.H/2)
	}
	view.Frame()
	removeEnabled := func() bool {
		t.Helper()
		action, ok := view.AccessByRole(n.RoleButton, d.tr.NavigationRemoveWorktree())
		if !ok {
			t.Fatal("remove action is missing")
		}
		return !action.Disabled
	}
	if !removeEnabled() {
		t.Fatal("dirty files prevented unlinking the Worktree while retaining its checkout")
	}
	if _, found := view.AccessByRole(n.RoleCheckBox, d.tr.NavigationDeleteLocalBranch()); found {
		t.Fatal("branch deletion was exposed while retaining the worktree")
	}
	click(d.tr.NavigationDeleteWorktreeDirectory())
	if removeEnabled() {
		t.Fatal("dirty checkout was eligible for deletion")
	}
	s.inspection = &c.WorktreeRemoveInspection{Branch: &branch, MergeStatus: "unmerged"}
	view.Frame()
	if !removeEnabled() {
		t.Fatal("clean inspection did not make worktree deletion available")
	}
	click(d.tr.NavigationDeleteLocalBranch())
	if s.deleteBranch != n.CheckOn {
		t.Fatal("explicit branch deletion selection was ignored")
	}
	if _, found := view.Find(d.tr.NavigationUnmergedBranchWarning()); !found {
		t.Fatal("branch deletion did not disclose the unmerged-commit risk")
	}
	click(d.tr.NavigationDeleteWorktreeDirectory())
	if _, found := view.AccessByRole(n.RoleCheckBox, d.tr.NavigationDeleteLocalBranch()); found {
		t.Fatal("branch deletion remained visible after opting to retain the worktree")
	}
	click(d.tr.NavigationDeleteWorktreeDirectory())
	branchOption, ok := view.AccessByRole(n.RoleCheckBox, d.tr.NavigationDeleteLocalBranch())
	if !ok || branchOption.Checked || s.deleteBranch != n.CheckOff {
		t.Fatal("branch deletion consent outlived the delete-worktree selection")
	}
	if err := view.Click(d.tr.CommonCancel()); err != nil || s.open {
		t.Fatal("cancel did not dismiss the removal confirmation", err)
	}
}
