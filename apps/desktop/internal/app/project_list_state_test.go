package app

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"reflect"
	"testing"
	"time"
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

// Opening a window reconstructs only Browser placeholders. Existing Browser
// navigation, File recovery content and placement must not be recreated.
func TestWorktreeOpenOnlyReconstructsBrowserPlaceholders(t *testing.T) {
	session, err := core.CreateWorktreeSession("w")
	if err != nil {
		t.Fatal(err)
	}
	placeholder := &c.PlaceholderTab{WorktreeTabBase: c.WorktreeTabBase{ID: "browser", Kind: "browser", Title: "Browser", Status: "placeholder", CreatedAt: "2026-01-01T00:00:00Z"}, Extra: map[string]json.RawMessage{"url": json.RawMessage(`"https://stale.invalid"`)}}
	session, err = core.InsertWorktreeTab(session, placeholder, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	text := "unsaved"
	session, err = core.InsertWorktreeTab(session, &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file", Kind: "file", Title: "draft", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: "w", RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &text}, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	restored := PrepareWorktreeForWindowOpen(session, "2026-01-02T00:00:00Z")
	browser, ok := restored.Tabs[0].(*c.BrowserTab)
	if restored == session || !ok || browser.URL != "about:blank" || browser.WorktreeID != "w" || browser.ID != "browser" {
		t.Fatal("wrong reconstructable resource")
	}
	if session.Tabs[0].TabIdentity().Status != "placeholder" || restored.Tabs[1] != session.Tabs[1] || !reflect.DeepEqual(restored.TabGroups, session.TabGroups) {
		t.Fatal("recovery changed existing resources or placement")
	}
	if PrepareWorktreeForWindowOpen(restored, "2026-01-03T00:00:00Z") != restored {
		t.Fatal("ready Browser caused unnecessary snapshot rewrite")
	}
}

type worktreeReadAnswer struct {
	session *c.WorktreeSession
	err     error
}
type worktreeWriteCall struct {
	session *c.WorktreeSession
	reply   chan worktreeReadAnswer
}
type controlledWorktreeAPI struct {
	reads  chan chan worktreeReadAnswer
	writes chan worktreeWriteCall
}

func (a *controlledWorktreeAPI) GetWorktreeSession(ctx context.Context, id string) (*c.WorktreeSession, error) {
	reply := make(chan worktreeReadAnswer, 1)
	a.reads <- reply
	select {
	case value := <-reply:
		return value.session, value.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (a *controlledWorktreeAPI) UpdateWorktreeSession(ctx context.Context, session *c.WorktreeSession) (*c.WorktreeSession, error) {
	reply := make(chan worktreeReadAnswer, 1)
	a.writes <- worktreeWriteCall{session: session, reply: reply}
	select {
	case value := <-reply:
		return value.session, value.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Every await in restore belongs to the originating worktree generation. A
// switch during discovery/read/write cannot select or hydrate the old session;
// a reconstructable resource must be persisted before it is exposed as ready.
func TestWorktreeRestoreChecksOwnershipAtEveryAsyncBoundary(t *testing.T) {
	for _, phase := range []string{"provider", "provider-error", "read", "write", "success", "ready", "read-error", "write-error"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			state := NewProjectListState()
			generation := state.BeginWorktreeRestore()
			api := &controlledWorktreeAPI{reads: make(chan chan worktreeReadAnswer, 2), writes: make(chan worktreeWriteCall, 2)}
			queue := make(chan func(), 4)
			providerStarted := make(chan struct{})
			providerResult := make(chan error, 1)
			completed := make(chan struct {
				accepted bool
				err      error
			}, 1)
			var hydrated *c.WorktreeSession
			renders := 0
			restorer := NewWorktreeRestorer(state, api, func(f func()) { queue <- f }, func(ctx context.Context, w c.Worktree) error {
				close(providerStarted)
				select {
				case err := <-providerResult:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			}, func(s *c.WorktreeSession) { hydrated = s }, func() { renders++ })
			step := func() {
				t.Helper()
				select {
				case f := <-queue:
					f()
				case <-ctx.Done():
					t.Fatal("missing UI completion")
				}
			}
			restorer.Restore(ctx, &c.Worktree{ID: "w", ProjectID: "p", Path: "/p/w", Availability: "available"}, "w", generation, func(accepted bool, err error) {
				completed <- struct {
					accepted bool
					err      error
				}{accepted, err}
			})
			select {
			case <-providerStarted:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if phase == "provider" {
				state.BeginWorktreeRestore()
			}
			if phase == "provider-error" {
				providerResult <- errors.New("Provider discovery failed")
			} else {
				providerResult <- nil
			}
			step()
			if phase != "provider" && phase != "provider-error" {
				var read chan worktreeReadAnswer
				select {
				case read = <-api.reads:
				case <-ctx.Done():
					t.Fatal("missing session read")
				}
				session, err := core.CreateWorktreeSession("w")
				if err != nil {
					t.Fatal(err)
				}
				session, err = core.InsertWorktreeTab(session, &c.PlaceholderTab{WorktreeTabBase: c.WorktreeTabBase{ID: "browser", Kind: "browser", Title: "Browser", Status: "placeholder", CreatedAt: "2026-01-01T00:00:00Z"}}, session.FocusedGroupID)
				if err != nil {
					t.Fatal(err)
				}
				if phase == "ready" {
					session = PrepareWorktreeForWindowOpen(session, "2026-01-02T00:00:00Z")
				}
				if phase == "read" {
					state.BeginWorktreeRestore()
				}
				if phase == "read-error" {
					read <- worktreeReadAnswer{err: errors.New("read failed")}
				} else {
					read <- worktreeReadAnswer{session: session}
				}
				step()
				if phase != "read" && phase != "read-error" && phase != "ready" {
					var write worktreeWriteCall
					select {
					case write = <-api.writes:
					case <-ctx.Done():
						t.Fatal("missing reconstruction persistence")
					}
					if state.SnapshotWithNavigation().Navigation.SelectedWorktreeSessionID != nil || hydrated != nil {
						t.Fatal("unpersisted Browser reconstruction exposed")
					}
					if phase == "write" {
						state.BeginWorktreeRestore()
					}
					if phase == "write-error" {
						write.reply <- worktreeReadAnswer{err: errors.New("write failed")}
					} else {
						write.reply <- worktreeReadAnswer{session: write.session}
					}
					step()
				}
			}
			select {
			case result := <-completed:
				success := phase == "success" || phase == "ready"
				if result.accepted != success || (result.err != nil) != (phase == "provider-error" || phase == "read-error" || phase == "write-error") {
					t.Fatal("wrong restoration result", result)
				}
				if success {
					if hydrated == nil || renders != 1 || state.SnapshotWithNavigation().Navigation.SelectedWorktreeSessionID == nil {
						t.Fatal("accepted restore missing state/hydration")
					}
				} else if hydrated != nil || renders != 0 || state.SnapshotWithNavigation().Navigation.SelectedWorktreeSessionID != nil {
					t.Fatal("stale or failed restoration published")
				}
			case <-ctx.Done():
				t.Fatal("restoration never completed")
			}
			select {
			case <-api.reads:
				t.Fatal("unexpected extra read")
			case <-api.writes:
				t.Fatal("unexpected snapshot rewrite")
			default:
			}
		})
	}
}

type activationRuntime struct {
	projects     []c.ProjectWithWorktrees
	application  *c.ApplicationSession
	session      *c.WorktreeSession
	readError    error
	confirmation bool
}

func (r *activationRuntime) ListProjects(context.Context) ([]c.ProjectWithWorktrees, error) {
	return r.projects, nil
}
func (r *activationRuntime) AddProject(context.Context, c.ProjectAddInput) (*c.ProjectAddResult, error) {
	if r.confirmation {
		return &c.ProjectAddResult{Status: "confirmation-required", Path: "/project"}, nil
	}
	return &c.ProjectAddResult{Status: "added", Project: &r.projects[0]}, nil
}
func (r *activationRuntime) GetApplicationSession(context.Context) (*c.ApplicationSession, error) {
	return r.application, nil
}
func (r *activationRuntime) UpdateApplicationSession(_ context.Context, value *c.ApplicationSession) (*c.ApplicationSession, error) {
	r.application = value
	return value, nil
}
func (r *activationRuntime) GetWorktreeSession(context.Context, string) (*c.WorktreeSession, error) {
	return r.session, r.readError
}

// A cancelled confirmation or failed session load must never persist selection
// of the new project; an accepted add activates its main worktree, not list order.
func TestAddedProjectActivationPreservesSelectionUntilSessionReady(t *testing.T) {
	p := projectListFixture("project", "Project")
	p.Worktrees = []c.Worktree{{ID: "secondary", ProjectID: "project"}, {ID: "main", ProjectID: "project", IsMainWorktree: true}}
	previous := "previous"
	application := &c.ApplicationSession{CurrentWorktreeID: &previous}
	runtime := &activationRuntime{projects: []c.ProjectWithWorktrees{p}, application: application, confirmation: true}
	owner := NewProjectActivation(runtime)
	_, data, err := owner.Add(context.Background(), c.ProjectAddInput{Path: "/project", Mode: "detect"})
	if err != nil || data != nil || runtime.application != application {
		t.Fatal("confirmation changed navigation")
	}
	runtime.confirmation = false
	runtime.readError = errors.New("snapshot unreadable")
	_, _, err = owner.Add(context.Background(), c.ProjectAddInput{Path: "/project", Mode: "folder"})
	if err == nil || runtime.application != application {
		t.Fatal("failed read claimed worktree activation")
	}
	runtime.readError = nil
	runtime.session = &c.WorktreeSession{WorktreeID: "main"}
	_, data, err = owner.Add(context.Background(), c.ProjectAddInput{Path: "/project", Mode: "folder"})
	if err != nil || data == nil || *runtime.application.CurrentWorktreeID != "main" || *runtime.application.CurrentProjectID != "project" || data.Session.WorktreeID != "main" {
		t.Fatal("activation did not retain main worktree ownership", err)
	}
	restored, err := owner.Load(context.Background())
	if err != nil || restored.Session.WorktreeID != "main" {
		t.Fatal("restored navigation lost activated worktree", err)
	}
}

func TestSelectedWorktreeRemovalUsesAvailableFallback(t *testing.T) {
	project := projectListFixture("project", "Project")
	other := projectListFixture("other", "Other")
	other.Worktrees = []c.Worktree{{ID: "other-main", ProjectID: other.Project.ID, Availability: "available", IsMainWorktree: true}}
	removed := "removed"
	before := c.ApplicationSession{CurrentView: "worktree", CurrentProjectID: &project.Project.ID, CurrentWorktreeID: &removed}
	for _, tc := range []struct {
		name         string
		worktrees    []c.Worktree
		otherProject bool
		want         string
	}{
		{"main", []c.Worktree{{ID: "linked", Availability: "available"}, {ID: "main", Availability: "available", IsMainWorktree: true}}, true, "main"},
		{"linked", []c.Worktree{{ID: "main", Availability: "unavailable", IsMainWorktree: true}, {ID: "linked", Availability: "available"}}, true, "linked"},
		{"other project", nil, true, "other-main"},
		{"standalone", nil, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := project
			current.Worktrees = tc.worktrees
			for i := range current.Worktrees {
				current.Worktrees[i].ProjectID = current.Project.ID
			}
			projects := []c.ProjectWithWorktrees{current}
			if tc.otherProject {
				projects = append(projects, other)
			}
			runtime := &activationRuntime{projects: projects, application: &c.ApplicationSession{CurrentView: "standalone-chat"}, session: &c.WorktreeSession{WorktreeID: tc.want}}
			data, err := NewProjectActivation(runtime).AfterWorktreeRemoval(t.Context(), removed, before)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if data.Application.CurrentView != "standalone-chat" || data.Application.CurrentWorktreeID != nil {
					t.Fatal("removed selection survived standalone fallback")
				}
			} else if data.Application.CurrentWorktreeID == nil || *data.Application.CurrentWorktreeID != tc.want {
				t.Fatalf("selected %v, expected %s", data.Application.CurrentWorktreeID, tc.want)
			}
		})
	}
}

// A removal that started on the old Worktree must not replace a selection
// committed while that removal was in flight.
func TestWorktreeRemovalPreservesConcurrentSelection(t *testing.T) {
	project := projectListFixture("project", "Project")
	fallback, selected, removed := "fallback", "selected", "removed"
	project.Worktrees = []c.Worktree{
		{ID: fallback, ProjectID: project.Project.ID, Availability: "available", IsMainWorktree: true},
		{ID: selected, ProjectID: project.Project.ID, Availability: "available"},
	}
	runtime := &activationRuntime{
		projects:    []c.ProjectWithWorktrees{project},
		application: &c.ApplicationSession{CurrentView: "worktree", CurrentProjectID: &project.Project.ID, CurrentWorktreeID: &selected},
		session:     &c.WorktreeSession{WorktreeID: selected},
	}
	before := c.ApplicationSession{CurrentView: "worktree", CurrentProjectID: &project.Project.ID, CurrentWorktreeID: &removed}
	data, err := NewProjectActivation(runtime).AfterWorktreeRemoval(t.Context(), removed, before)
	if err != nil {
		t.Fatal(err)
	}
	if *data.Application.CurrentWorktreeID != selected || data.Session.WorktreeID != selected ||
		*runtime.application.CurrentWorktreeID != selected {
		t.Fatal("removal replaced a newer visible or durable Worktree choice")
	}
}

func TestSupersededNavigationDoesNotPersistItsDestination(t *testing.T) {
	project := projectListFixture("project", "Project")
	selected, stale := "selected", "stale"
	project.Worktrees = []c.Worktree{{ID: stale, ProjectID: project.Project.ID}}
	runtime := &activationRuntime{
		projects:    []c.ProjectWithWorktrees{project},
		application: &c.ApplicationSession{CurrentView: "worktree", CurrentWorktreeID: &selected},
		session:     &c.WorktreeSession{WorktreeID: stale},
	}
	checks := 0
	data, err := NewProjectActivation(runtime).SelectWhileCurrent(t.Context(), stale, func() bool {
		checks++
		return checks == 1
	})
	if err != nil || data != nil || *runtime.application.CurrentWorktreeID != selected {
		t.Fatalf("superseded navigation replaced an existing selection: data=%v err=%v", data, err)
	}
}

func TestRecoveryFallbackPersistsOnlyWhileCurrent(t *testing.T) {
	project := projectListFixture("project", "Project")
	removed, fallback := "removed", "fallback"
	project.Worktrees = []c.Worktree{{ID: fallback, ProjectID: project.Project.ID, Availability: "available"}}
	runtime := &activationRuntime{
		projects:    []c.ProjectWithWorktrees{project},
		application: &c.ApplicationSession{CurrentWorktreeID: &removed},
		session:     &c.WorktreeSession{WorktreeID: fallback},
	}
	owner := NewProjectActivation(runtime)
	checks := 0
	data, err := owner.RecoverMissingWorktree(t.Context(), &project.Project.ID, func() bool {
		checks++
		return checks < 3
	})
	if err != nil || data != nil || *runtime.application.CurrentWorktreeID != removed {
		t.Fatalf("superseded recovery persisted its fallback: data=%v err=%v", data, err)
	}
	data, err = owner.RecoverMissingWorktree(t.Context(), &project.Project.ID, func() bool { return true })
	if err != nil || data == nil || data.Session.WorktreeID != fallback || *runtime.application.CurrentWorktreeID != fallback {
		t.Fatalf("current recovery did not persist its fallback: data=%v err=%v", data, err)
	}
}

func TestSupersededProjectAddKeepsProjectWithoutOverridingSelection(t *testing.T) {
	project := projectListFixture("created", "Created")
	project.Worktrees = []c.Worktree{{ID: "created-main", ProjectID: project.Project.ID, IsMainWorktree: true}}
	other := "selected-later"
	rt := &activationRuntime{
		projects:    []c.ProjectWithWorktrees{project},
		application: &c.ApplicationSession{CurrentWorktreeID: &other},
		session:     &c.WorktreeSession{WorktreeID: "created-main"},
	}
	owner := NewProjectActivation(rt)
	checks := 0
	added, data, err := owner.AddWhileCurrent(t.Context(), c.ProjectAddInput{Path: "/created", Mode: "folder"}, func() bool {
		checks++
		return checks == 1
	})
	if err != nil || added == nil || added.Status != "added" || data != nil || *rt.application.CurrentWorktreeID != other {
		t.Fatalf("superseded add lost its project or changed the durable selection: %v", err)
	}
}
