package app

import (
	"errors"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

func projectListFixture(id, name string) c.ProjectWithWorktrees {
	return c.ProjectWithWorktrees{Project: c.Project{ID: id, Name: name, RootPath: "/" + id, VCS: "git", IconPreference: c.ProjectIconPreference{Kind: "automatic"}, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}, Worktrees: []c.Worktree{}}
}

// A stale background list must not revert accepted edits, resurrect a removed
// project, or discard a project created after that refresh began.
func TestProjectRefreshRetainsAcceptedMutationsAndDeletion(t *testing.T) {
	state := NewProjectListState()
	a, b := projectListFixture("a", "original"), projectListFixture("b", "to remove")
	if err := state.SetInitial([]c.ProjectWithWorktrees{a, b}); err != nil {
		t.Fatal(err)
	}
	request, accepted := state.BeginRefresh()
	if !accepted {
		t.Fatal("initial refresh rejected")
	}
	if joined, accepted := state.BeginRefresh(); accepted || joined != request {
		t.Fatal("overlapping refresh not coalesced")
	}
	changed := projectListFixture("a", "renamed")
	if err := state.ApplyProjectMutation(changed); err != nil {
		t.Fatal(err)
	}
	if err := state.ApplyProjectListMutation([]c.ProjectWithWorktrees{changed}, "b"); err != nil {
		t.Fatal(err)
	}
	added := projectListFixture("c", "created")
	if err := state.ApplyProjectListMutation([]c.ProjectWithWorktrees{changed, added}, "c"); err != nil {
		t.Fatal(err)
	}
	state.CompleteRefresh(request, []c.ProjectWithWorktrees{a, b}, nil)
	projects, busy := state.Snapshot()
	if busy || len(projects) != 2 || projects[0].Project.Name != "renamed" || projects[1].Project.ID != "c" {
		t.Fatal("stale refresh overwrote mutations", projects)
	}
	projects[0].Project.Name = "consumer mutation"
	newer, _ := state.BeginRefresh()
	state.CompleteRefresh(request, []c.ProjectWithWorktrees{b}, nil)
	if _, busy := state.Snapshot(); !busy {
		t.Fatal("stale completion released newer refresh")
	}
	state.CompleteRefresh(newer, nil, errors.New("offline"))
	projects, busy = state.Snapshot()
	if busy || projects[0].Project.Name != "renamed" {
		t.Fatal("failed refresh or consumer mutation damaged accepted data")
	}
	// A later refresh without intervening mutations remains authoritative.
	final, _ := state.BeginRefresh()
	state.CompleteRefresh(final, []c.ProjectWithWorktrees{b}, nil)
	projects, _ = state.Snapshot()
	if len(projects) != 1 || projects[0].Project.ID != "b" {
		t.Fatal("new authoritative list was suppressed")
	}
}

// Offline is not deletion. Only a missing selected identity clears navigation;
// missing projects/worktrees must both clear so subsequent actions cannot route
// to a removed owner through a surviving stale selection field.
func TestProjectReconciliationPreservesOfflineWorktree(t *testing.T) {
	projectID, worktreeID := "p", "w"
	app := &c.ApplicationSession{CurrentProjectID: &projectID, CurrentWorktreeID: &worktreeID, CurrentView: "worktree", UpdatedAt: "before"}
	project := projectListFixture("p", "Project")
	project.Worktrees = []c.Worktree{{ID: "w", Availability: "unavailable"}}
	if got := ReconcileApplicationProjects(app, []c.ProjectWithWorktrees{project}, "after"); got != app {
		t.Fatal("offline worktree was treated as removed")
	}
	project.Worktrees = nil
	got := ReconcileApplicationProjects(app, []c.ProjectWithWorktrees{project}, "after")
	if got == app || got.CurrentProjectID != nil || got.CurrentWorktreeID != nil || got.CurrentView != "standalone-chat" || got.UpdatedAt != "after" {
		t.Fatal("removed worktree navigation retained", got)
	}
	if app.CurrentWorktreeID == nil || app.UpdatedAt != "before" {
		t.Fatal("reconciliation mutated caller-owned navigation")
	}
}

// Removing a selected or pending Worktree must invalidate its asynchronous
// restore, while unrelated removal and offline status preserve surviving drafts.
func TestProjectListMutationReconcilesSelectionAndSessionOwnership(t *testing.T) {
	for _, scenario := range []string{"active", "pending", "other", "offline"} {
		t.Run(scenario, func(t *testing.T) {
			state := NewProjectListState()
			project := projectListFixture("p", "Project")
			sessions := map[string]*c.WorktreeSession{}
			for _, id := range []string{"active", "pending", "other"} {
				project.Worktrees = append(project.Worktrees, c.Worktree{ID: id, ProjectID: "p", Path: "/p/" + id, Availability: "available"})
				session, err := core.CreateWorktreeSession(id)
				if err != nil {
					t.Fatal(err)
				}
				draft := "unsaved " + id
				session, err = core.InsertWorktreeTab(session, &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file-" + id, Kind: "file", Title: "draft", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: id, RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &draft}, session.FocusedGroupID)
				if err != nil {
					t.Fatal(err)
				}
				sessions[id] = session
			}
			projectID, active, pending := "p", "active", "pending"
			application := core.CreateApplicationSession()
			application.CurrentProjectID = &projectID
			application.CurrentWorktreeID = &active
			navigation := ProjectNavigationState{Application: application, SelectingWorktreeID: &pending, SelectedWorktreeSessionID: &active, WorktreeSessions: sessions, WorktreeMutationGeneration: 10}
			if err := state.SetInitial([]c.ProjectWithWorktrees{project}); err != nil {
				t.Fatal(err)
			}
			if err := state.SetNavigation(navigation); err != nil {
				t.Fatal(err)
			}
			surviving := []c.Worktree{}
			for _, worktree := range project.Worktrees {
				if scenario == "offline" {
					worktree.Availability = "unavailable"
				}
				if worktree.ID != scenario {
					surviving = append(surviving, worktree)
				}
			}
			project.Worktrees = surviving
			if err := state.ApplyProjectListMutation([]c.ProjectWithWorktrees{project}, "p"); err != nil {
				t.Fatal(err)
			}
			snapshot := state.SnapshotWithNavigation()
			nav := snapshot.Navigation
			invalidated := scenario == "active" || scenario == "pending"
			if state.IsWorktreeGeneration(10) == invalidated {
				t.Fatal("wrong restore invalidation")
			}
			if invalidated && nav.WorktreeMutationGeneration != 11 {
				t.Fatal("generation did not advance once")
			}
			if scenario == "active" {
				if nav.Application.CurrentProjectID != nil || nav.Application.CurrentWorktreeID != nil || nav.Application.CurrentView != "standalone-chat" || nav.SelectedWorktreeSessionID != nil {
					t.Fatal("removed active selection retained")
				}
			} else if nav.Application.CurrentWorktreeID == nil || *nav.Application.CurrentWorktreeID != "active" || nav.SelectedWorktreeSessionID == nil {
				t.Fatal("surviving active selection lost")
			}
			if (nav.SelectingWorktreeID == nil) != (scenario == "pending") {
				t.Fatal("wrong pending-selection cleanup")
			}
			if scenario != "offline" && nav.WorktreeSessions[scenario] != nil {
				t.Fatal("removed worktree session survived")
			}
			for id, session := range nav.WorktreeSessions {
				file := session.Tabs[0].(*c.FileTab)
				if file.DirtyDraftContent == nil || *file.DirtyDraftContent != "unsaved "+id {
					t.Fatal("surviving draft changed")
				}
				*file.DirtyDraftContent = "consumer edit"
			}
			if invalidated {
				accepted, err := state.CommitWorktreeRestore(10, sessions["active"])
				if err != nil || accepted {
					t.Fatal("late restoration resurrected stale selection", err)
				}
			}
			again := state.SnapshotWithNavigation()
			for id, session := range again.Navigation.WorktreeSessions {
				if *session.Tabs[0].(*c.FileTab).DirtyDraftContent != "unsaved "+id {
					t.Fatal("snapshot mutated stored draft")
				}
			}
			if len(snapshot.Projects[0].Worktrees) != len(again.Navigation.WorktreeSessions) {
				t.Fatal("list and session cleanup were inconsistent")
			}
		})
	}
}
