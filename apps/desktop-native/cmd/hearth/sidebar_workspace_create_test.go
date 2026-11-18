package main

import (
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestNotificationSupersedesWorkspaceCreationActivation(t *testing.T) {
	project := c.ProjectWithWorkspaces{Project: c.Project{ID: "project"}, Workspaces: []c.Workspace{{ID: "chat-owner"}}}
	d := &desktop{
		data:              &app.ActivatedProjects{Projects: []c.ProjectWithWorkspaces{project}},
		workspaceInFlight: map[string]bool{"chat-owner": true, "created": true},
	}
	create := d.beginWorkspaceCreationNavigation()
	notification := chatNotificationTarget{workspaceID: "chat-owner", threadID: "chat"}
	d.openNotificationChat(notification)
	if create() || len(d.workspaceWrites) != 1 || d.workspaceWrites[0].workspaceID != notification.workspaceID {
		t.Fatal("a later notification could not navigate while creation was pending")
	}
	d.data.Session = &c.WorkspaceSession{WorkspaceID: "chat-owner"}
	created := c.Workspace{ID: "created", ProjectID: project.Project.ID}
	project.Workspaces = append(project.Workspaces, created)
	dialog := &sidebarWorkspaceCreate{busy: true, open: true, project: project.Project.ID}
	d.finishWorkspaceCreate(dialog, create, c.WorkspaceCreateResult{Project: project, Workspace: created}, nil)
	if dialog.open || len(d.data.Projects[0].Workspaces) != 2 || len(d.workspaceWrites) != 1 || d.data.Session.WorkspaceID != notification.workspaceID {
		t.Fatal("creation lost the worktree or replaced the notification selection")
	}
}

// Filtering must still let the user opt out of checking out the chosen branch.
func TestWorkspaceCreateRetainsSelectedBranchAcrossSearch(t *testing.T) {
	local := c.WorkspaceCreateReference{Name: "release", FullName: "refs/heads/release", Kind: "local"}
	remote := c.WorkspaceCreateReference{Name: "origin/main", FullName: "refs/remotes/origin/main", Kind: "remote"}
	state := &sidebarWorkspaceCreate{
		open: true, projectName: "Fixture", base: remote.FullName,
		options: &c.WorkspaceCreateOptions{SuggestedName: "Badger"},
		refs:    []c.WorkspaceCreateReference{local, remote},
	}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, workspaceCreate: state}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.workspaceCreateDialog(ctx)
	}, 900, 650, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	branch, ok := view.AccessByRole(n.RoleButton, local.Name)
	if !ok {
		t.Fatal("local branch missing")
	}
	view.ClickAt(branch.Bounds.X+branch.Bounds.W/2, branch.Bounds.Y+branch.Bounds.H/2)
	if state.base != local.FullName || state.reuse != n.CheckOn {
		t.Fatal("selecting the local branch did not make it the reusable base")
	}

	state.query, state.refs = "origin", []c.WorkspaceCreateReference{remote}
	view.Frame()
	reuse, ok := view.AccessByRole(n.RoleCheckBox, d.tr.NavigationReuseExistingBranch())
	if !ok {
		t.Fatal("reuse checkbox missing")
	}
	view.ClickAt(reuse.Bounds.X+reuse.Bounds.W/2, reuse.Bounds.Y+reuse.Bounds.H/2)
	if state.base != local.FullName || state.reuse != n.CheckOff {
		t.Fatal("filtering out the selected branch prevented creating a new branch from it")
	}
}

// Cancel can dismiss an unsubmitted form, but cannot hide a creation in progress.
func TestWorkspaceCreateCancelRespectsSubmission(t *testing.T) {
	options := &c.WorkspaceCreateOptions{SuggestedName: "Badger"}
	for _, scenario := range []struct {
		name    string
		options *c.WorkspaceCreateOptions
		busy    bool
	}{
		{name: "ready", options: options},
		{name: "loading options", busy: true},
		{name: "creating", options: options, busy: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			state := &sidebarWorkspaceCreate{
				open: true, projectName: "Fixture", base: "refs/heads/main",
				options: scenario.options, busy: scenario.busy,
			}
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, workspaceCreate: state}
			view := n.NewTesterWith(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				d.workspaceCreateDialog(ctx)
			}, 900, 650, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})

			cancel, ok := view.AccessByRole(n.RoleButton, d.tr.CommonCancel())
			if !ok {
				t.Fatal("cancel button missing")
			}
			view.ClickAt(cancel.Bounds.X+cancel.Bounds.W/2, cancel.Bounds.Y+cancel.Bounds.H/2)
			if state.open != (scenario.options != nil && scenario.busy) {
				t.Fatal("cancel did not respect creation state")
			}
		})
	}
}

func TestWorkspaceRemovalClearsBranchConsentWhenKeepingTheCheckout(t *testing.T) {
	branch := "unmerged"
	s := &sidebarWorkspaceRemoval{
		open: true, workspace: c.Workspace{ID: "workspace", Path: "/checkout", Branch: &branch},
		inspection: &c.WorkspaceRemoveInspection{Branch: &branch, MergeStatus: "unmerged", Blockers: []string{"dirty-files"}},
	}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, workspaceRemoval: s}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.workspaceRemovalDialog(ctx)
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
		action, ok := view.AccessByRole(n.RoleButton, d.tr.NavigationRemoveWorkspace())
		if !ok {
			t.Fatal("remove action is missing")
		}
		return !action.Disabled
	}
	if !removeEnabled() {
		t.Fatal("dirty files prevented unlinking the Workspace while retaining its checkout")
	}
	if _, found := view.AccessByRole(n.RoleCheckBox, d.tr.NavigationDeleteLocalBranch()); found {
		t.Fatal("branch deletion was exposed while retaining the worktree")
	}
	click(d.tr.NavigationDeleteWorktreeDirectory())
	if removeEnabled() {
		t.Fatal("dirty checkout was eligible for deletion")
	}
	s.inspection = &c.WorkspaceRemoveInspection{Branch: &branch, MergeStatus: "unmerged"}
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

func TestWorkspaceRemovalReleasesChatEvenBeforeItsSnapshotArrives(t *testing.T) {
	d := &desktop{}
	d.chat.views = map[string]*chatView{
		"removed-thread": {workspaceID: "removed", loading: true},
		"other-thread":   {workspaceID: "other"},
	}
	d.releaseRemovedWorkspaceViews("removed")
	if d.chat.views["removed-thread"] != nil || d.chat.views["other-thread"] == nil {
		t.Fatal("removal retained a pending view or dropped another Workspace's Chat")
	}
}
