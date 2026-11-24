package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type memorySessionStorage struct {
	worktrees                     map[string]*c.WorktreeSession
	order                         []string
	application                   *c.ApplicationSession
	failWorktree, failApplication bool
}

func (m *memorySessionStorage) GetWorktreeSession(id string) (*c.WorktreeSession, error) {
	if value := m.worktrees[id]; value != nil {
		return cloneSession(value)
	}
	return nil, nil
}
func (m *memorySessionStorage) ListWorktreeSessions() ([]*c.WorktreeSession, error) {
	result := []*c.WorktreeSession{}
	for _, id := range m.order {
		value, err := m.GetWorktreeSession(id)
		if err != nil {
			return nil, err
		}
		if value != nil {
			result = append(result, value)
		}
	}
	return result, nil
}
func (m *memorySessionStorage) SaveWorktreeSessions(values []*c.WorktreeSession) error {
	if m.failWorktree {
		return errors.New("injected worktree write failure")
	}
	for _, value := range values {
		copy, err := cloneSession(value)
		if err != nil {
			return err
		}
		if _, exists := m.worktrees[copy.WorktreeID]; !exists {
			m.order = append(m.order, copy.WorktreeID)
		}
		m.worktrees[copy.WorktreeID] = copy
	}
	return nil
}
func (m *memorySessionStorage) GetApplicationSession() (*c.ApplicationSession, error) {
	if m.application == nil {
		return nil, nil
	}
	return cloneApplication(m.application)
}
func (m *memorySessionStorage) SaveApplicationSession(value *c.ApplicationSession) error {
	if m.failApplication {
		return errors.New("injected application write failure")
	}
	copy, err := cloneApplication(value)
	m.application = copy
	return err
}

type manualSessionTimer struct {
	at      time.Time
	fn      func()
	stopped bool
}

func (t *manualSessionTimer) Stop() bool { was := !t.stopped; t.stopped = true; return was }

type manualSessionClock struct {
	now    time.Time
	timers []*manualSessionTimer
}

func (c *manualSessionClock) Now() time.Time { return c.now }
func (c *manualSessionClock) AfterFunc(d time.Duration, fn func()) sessionTimer {
	timer := &manualSessionTimer{at: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, timer)
	return timer
}
func (c *manualSessionClock) advance(d time.Duration) {
	end := c.now.Add(d)
	for {
		var next *manualSessionTimer
		for _, timer := range c.timers {
			if !timer.stopped && !timer.at.After(end) && (next == nil || timer.at.Before(next.at)) {
				next = timer
			}
		}
		if next == nil {
			break
		}
		c.now = next.at
		next.stopped = true
		next.fn()
	}
	c.now = end
}
func newSessionFixture(t *testing.T) (*SessionSnapshotStore, *memorySessionStorage, *manualSessionClock) {
	t.Helper()
	storage := &memorySessionStorage{worktrees: map[string]*c.WorktreeSession{}}
	clock := &manualSessionClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	store := newSessionSnapshotStore(storage, func(err error) { t.Errorf("unexpected timed persistence failure: %v", err) }, clock)
	t.Cleanup(func() {
		storage.failWorktree = false
		storage.failApplication = false
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, storage, clock
}
func sessionDraft(t *testing.T, id, content string) *c.WorktreeSession {
	t.Helper()
	s, err := core.CreateWorktreeSession(id)
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file", Kind: "file", Title: "draft.ts", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: id, RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &content}
	s, err = core.InsertWorktreeTab(s, tab, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func sessionChat(t *testing.T, id, thread string) *c.WorktreeSession {
	t.Helper()
	s, err := core.CreateWorktreeSession(id)
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "chat", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: id, ThreadID: thread}
	s, err = core.InsertWorktreeTab(s, tab, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func savedDraft(t *testing.T, storage *memorySessionStorage, id string) string {
	t.Helper()
	s := storage.worktrees[id]
	if s == nil || len(s.Tabs) == 0 {
		t.Fatal("recoverable draft not persisted")
	}
	file, ok := s.Tabs[0].(*c.FileTab)
	if !ok || file.DirtyDraftContent == nil {
		t.Fatal("draft owner missing")
	}
	return *file.DirtyDraftContent
}

// A Chat view's durable binding cannot be changed by a delayed or stale update;
// failed requests must leave the session-cleanup index and durable owner intact.
func TestSessionStoreRejectsChatRebinding(t *testing.T) {
	store, storage, _ := newSessionFixture(t)
	initial := sessionChat(t, "worktree", "original")
	if err := storage.SaveWorktreeSessions([]*c.WorktreeSession{initial}); err != nil {
		t.Fatal(err)
	}
	ids, err := store.ListOpenChatThreadIDs()
	if err != nil || !slices.Equal(ids, []string{"original"}) {
		t.Fatalf("missing original owner: %v %v", ids, err)
	}
	for _, mutate := range []func(*c.ChatTab){func(tab *c.ChatTab) { tab.ThreadID = "other" }, func(tab *c.ChatTab) { tab.WorktreeID = "other" }} {
		next, err := store.GetWorktree("worktree")
		if err != nil {
			t.Fatal(err)
		}
		mutate(next.Tabs[0].(*c.ChatTab))
		_, err = store.UpdateWorktree(next)
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != "CHAT_TAB_BINDING_IMMUTABLE" {
			t.Fatalf("binding change not rejected: %v", err)
		}
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	ids, err = store.ListOpenChatThreadIDs()
	if err != nil || !slices.Equal(ids, []string{"original"}) || storage.worktrees["worktree"].Tabs[0].(*c.ChatTab).ThreadID != "original" {
		t.Fatal("failed update changed cleanup or persistence ownership")
	}
}

// Continuous UI churn must still become recoverable within the bounded flush
// window. Callers/listeners cannot mutate the cached draft behind the store.
func TestSessionStoreBoundsDraftDurabilityAndSnapshotOwnership(t *testing.T) {
	store, storage, clock := newSessionFixture(t)
	store.OnWorktreeChanged(func(value *c.WorktreeSession) { value.Tabs[0].(*c.FileTab).DirtyDraftContent = nil })
	for i := 0; i < 6; i++ {
		snapshot, err := store.UpdateWorktree(sessionDraft(t, "worktree", fmt.Sprint(i)))
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Tabs[0].(*c.FileTab).RelativePath = "wrong.ts"
		clock.advance(900 * time.Millisecond)
	}
	if got := savedDraft(t, storage, "worktree"); got != "5" {
		t.Fatalf("sustained edits failed bounded durability: %q", got)
	}
	current, err := store.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if current.Tabs[0].(*c.FileTab).RelativePath != "draft.ts" || current.Tabs[0].(*c.FileTab).DirtyDraftContent == nil {
		t.Fatal("caller or listener changed cached draft ownership")
	}
}

// A committed archive/adoption supersedes queued state. Removing a worktree
// clears pending writes and selected navigation without recreating deleted data.
func TestSessionStoreAdoptionAndRemovalCannotResurrectState(t *testing.T) {
	store, storage, clock := newSessionFixture(t)
	if _, err := store.UpdateWorktree(sessionDraft(t, "worktree", "old pending")); err != nil {
		t.Fatal(err)
	}
	adopted := sessionDraft(t, "worktree", "committed transaction")
	if err := storage.SaveWorktreeSessions([]*c.WorktreeSession{adopted}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdoptPersistedWorktree(adopted); err != nil {
		t.Fatal(err)
	}
	clock.advance(6 * time.Second)
	if savedDraft(t, storage, "worktree") != "committed transaction" {
		t.Fatal("old queued state overwrote committed transaction")
	}
	if _, err := store.UpdateWorktree(sessionDraft(t, "worktree", "removed pending")); err != nil {
		t.Fatal(err)
	}
	app := core.CreateApplicationSession()
	worktree, project := "worktree", "project"
	app.CurrentWorktreeID = &worktree
	app.CurrentProjectID = &project
	if _, err := store.UpdateApplication(app); err != nil {
		t.Fatal(err)
	}
	if err := store.ForgetWorktrees([]string{"unrelated"}, nil); err != nil {
		t.Fatal(err)
	}
	current, err := store.GetApplication()
	if err != nil || current.CurrentWorktreeID == nil {
		t.Fatal("unrelated removal lost navigation")
	}
	delete(storage.worktrees, "worktree")
	if err := store.ForgetWorktrees([]string{"worktree"}, &project); err != nil {
		t.Fatal(err)
	}
	clock.advance(6 * time.Second)
	if storage.worktrees["worktree"] != nil {
		t.Fatal("debounced flush recreated a removed worktree")
	}
	if storage.application == nil || storage.application.CurrentProjectID != nil || storage.application.CurrentWorktreeID != nil || storage.application.CurrentView != "standalone-chat" {
		t.Fatal("removed navigation was not durably cleared")
	}
}

// Failed persistence must not report successful shutdown or forget dirty state;
// retry must save the newest accepted draft, including after a timed failure.
func TestSessionStoreFailedWritesRemainRetryable(t *testing.T) {
	store, storage, clock := newSessionFixture(t)
	reported := []error{}
	store.onError = func(err error) { reported = append(reported, err) }
	storage.failWorktree = true
	if _, err := store.UpdateWorktree(sessionDraft(t, "worktree", "first")); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Second)
	if len(reported) == 0 || storage.worktrees["worktree"] != nil {
		t.Fatal("timed failure was hidden or reported durable")
	}
	if err := store.Close(); err == nil {
		t.Fatal("shutdown succeeded despite unsaved draft")
	}
	if _, err := store.UpdateWorktree(sessionDraft(t, "worktree", "latest")); err != nil {
		t.Fatal(err)
	}
	storage.failWorktree = false
	storage.failApplication = true
	if _, err := store.UpdateApplication(core.CreateApplicationSession()); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(); err == nil {
		t.Fatal("partial application persistence failure was hidden")
	}
	storage.failApplication = false
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if savedDraft(t, storage, "worktree") != "latest" || storage.application == nil {
		t.Fatal("retry discarded pending durable state")
	}
}

// Draft inventory must prefer unsaved memory, include an explicit empty draft,
// and exclude external read-only files even when their payload has recovery text.
func TestSessionStoreDirtyInventoryUsesCurrentWritableOwners(t *testing.T) {
	store, storage, _ := newSessionFixture(t)
	if err := storage.SaveWorktreeSessions([]*c.WorktreeSession{sessionDraft(t, "worktree", "old")}); err != nil {
		t.Fatal(err)
	}
	input := sessionDraft(t, "worktree", "")
	external := *input.Tabs[0].(*c.FileTab)
	external.ID = "external"
	path := "/outside/file"
	external.ExternalPath = &path
	var err error
	input, err = core.InsertWorktreeTab(input, &external, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateWorktree(input); err != nil {
		t.Fatal(err)
	}
	refs, err := store.ListDirtyDrafts()
	if err != nil || len(refs) != 1 || refs[0].TabID != "file" || refs[0].Owner != "file" {
		t.Fatalf("wrong writable draft inventory: %+v %v", refs, err)
	}
	values, err := store.ListWorktrees()
	if err != nil || len(values) != 1 || *values[0].Tabs[0].(*c.FileTab).DirtyDraftContent != "" {
		t.Fatal("durable snapshot replaced the current empty draft")
	}
}

// Visiting a previously unseen Worktree must not invent a durable resource.
func TestSessionStoreDoesNotPersistUnseenWorktree(t *testing.T) {
	store, storage, clock := newSessionFixture(t)
	if _, err := store.GetWorktree("unseen"); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Second)
	if storage.worktrees["unseen"] != nil {
		t.Fatal("reading an unseen worktree invented durable state")
	}
}

// Remote ref changes update selectors without discarding unrelated editor
// recovery; deleting the last custom history ref returns to automatic selection.
func TestSessionStoreRemoteRemapPreservesDraft(t *testing.T) {
	store, storage, _ := newSessionFixture(t)
	input := sessionDraft(t, "worktree", "unsaved")
	old, next := "origin/main", "renamed/main"
	input.Sidebar.SourceControl.TargetBranch = &old
	input.Sidebar.SourceControl.HistoryRefFilter = c.SourceControlHistoryRefFilter{Mode: "custom", Refs: []string{old}}
	if _, err := store.UpdateWorktree(input); err != nil {
		t.Fatal(err)
	}
	if err := store.RemapGitRemote([]string{"worktree"}, []c.GitRefChange{{From: old, To: &next}}); err != nil {
		t.Fatal(err)
	}
	current, err := store.GetWorktree("worktree")
	if err != nil || current.Sidebar.SourceControl.TargetBranch == nil || *current.Sidebar.SourceControl.TargetBranch != next {
		t.Fatal("comparison owner did not follow renamed remote")
	}
	if err := store.RemapGitRemote([]string{"worktree"}, []c.GitRefChange{{From: next, To: nil}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	current = storage.worktrees["worktree"]
	if savedDraft(t, storage, "worktree") != "unsaved" || current.Sidebar.SourceControl.TargetBranch != nil || current.Sidebar.SourceControl.HistoryRefFilter.Mode != "auto" {
		t.Fatal("ref removal lost recovery or left stale history ownership")
	}
}

// Concurrent callers must publish ordered snapshots, and listeners can reenter
// without deadlocking or mutating another listener's accepted event payload.
func TestSessionStoreConcurrentAndReentrantNotifications(t *testing.T) {
	storage := &memorySessionStorage{worktrees: map[string]*c.WorktreeSession{}}
	store, err := NewSessionSnapshotStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var eventMu sync.Mutex
	seen := []string{}
	store.OnWorktreeChanged(func(value *c.WorktreeSession) {
		if _, err := store.GetWorktree(value.WorktreeID); err != nil {
			t.Error(err)
		}
		eventMu.Lock()
		seen = append(seen, value.WorktreeID)
		eventMu.Unlock()
		value.WorktreeID = "changed by listener"
	})
	store.OnWorktreeChanged(func(value *c.WorktreeSession) {
		if value.WorktreeID == "changed by listener" {
			t.Error("listener payload leaked between subscribers")
		}
	})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		value := sessionDraft(t, fmt.Sprint(i), fmt.Sprint(i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.UpdateWorktree(value); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	eventMu.Lock()
	defer eventMu.Unlock()
	if len(seen) != 12 || len(storage.worktrees) != 12 {
		t.Fatal("concurrent updates lost accepted recovery state")
	}
	for i, id := range storage.order {
		if seen[i] != id {
			t.Fatal("notifications were reordered relative to accepted persistence ownership")
		}
	}
}

// A stale Renderer write cannot resurrect a Terminal retired by resource
// management; same-ID tabs in another Worktree and unsaved File drafts survive.
func TestSessionServiceReconcilesRetiredTerminalBeforeAcceptingSnapshot(t *testing.T) {
	store, _, _ := newSessionFixture(t)
	retired := &RetiredTerminalTabs{}
	service := NewSessionService(store, retired)
	for _, worktreeID := range []string{"worktree", "other"} {
		session := sessionDraft(t, worktreeID, "unsaved")
		var err error
		session, err = core.InsertWorktreeTab(session, &c.PlaceholderTab{WorktreeTabBase: c.WorktreeTabBase{ID: "terminal", Kind: "terminal", Title: "Terminal", Status: "placeholder", CreatedAt: "2026-01-01T00:00:00Z"}}, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
		retired.Record("worktree", "terminal")
		raw, err := json.Marshal(map[string]any{"session": session})
		if err != nil {
			t.Fatal(err)
		}
		value, err := service.Handle(c.Request{Method: "worktreeSession.update", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		saved := value.(*c.WorktreeSession)
		hasTerminal := false
		for _, tab := range saved.Tabs {
			if tab.TabIdentity().Kind == "terminal" {
				hasTerminal = true
			}
		}
		if hasTerminal != (worktreeID == "other") {
			t.Fatal("Terminal retirement crossed worktree ownership", worktreeID)
		}
		if len(session.Tabs) != 2 || *saved.Tabs[0].(*c.FileTab).DirtyDraftContent != "unsaved" {
			t.Fatal("reconciliation damaged caller state or draft")
		}
	}
	drafts, err := service.Handle(c.Request{Method: "worktreeSession.listDirtyDrafts", Params: json.RawMessage(`{}`)})
	if err != nil || len(drafts.([]c.WorktreeDirtyDraftRef)) != 2 {
		t.Fatal("dirty inventory lost surviving drafts", err)
	}
	original, err := store.GetApplication()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Handle(c.Request{Method: "applicationSession.update", Params: json.RawMessage(`{"session":null}`)}); err == nil {
		t.Fatal("invalid application snapshot accepted")
	}
	current, err := store.GetApplication()
	if err != nil || !reflect.DeepEqual(original, current) {
		t.Fatal("failed session request changed navigation", err)
	}
}

// Background recovery writes cannot replace navigation, accept another editor's
// content, roll back newer text, resurrect a closed Tab, or ACK failed durability.
func TestFileDraftOwnershipSurvivesMetadataWritesAndClose(t *testing.T) {
	store, storage, _ := newSessionFixture(t)
	initial := sessionDraft(t, "worktree", "original")
	if _, err := store.UpdateWorktree(initial); err != nil {
		t.Fatal(err)
	}
	first := c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor-a", Revision: 2}
	content := "latest text"
	first.DirtyDraftContent = &content
	if _, err := store.UpdateFileDraft(&first); err != nil {
		t.Fatal(err)
	}
	content = "caller mutation"
	stale := "older text"
	if _, err := store.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor-a", Revision: 1, DirtyDraftContent: &stale}); err != nil {
		t.Fatal(err)
	}
	metadata := *initial
	metadata.Sidebar.Width = 410
	if _, err := store.UpdateWorktree(&metadata); err != nil {
		t.Fatal(err)
	}
	current, err := store.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if current.Sidebar.Width != 410 || *current.Tabs[0].(*c.FileTab).DirtyDraftContent != "latest text" {
		t.Fatal("metadata or stale caller rolled back the live draft", current.Sidebar.Width, *current.Tabs[0].(*c.FileTab).DirtyDraftContent)
	}
	if _, err = store.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor-b", Revision: 100, DirtyDraftContent: &stale}); err == nil {
		t.Fatal("another editor took ownership of recovery data")
	}
	newer := "must survive failed flush"
	input := &c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor-a", Revision: 3, DirtyDraftContent: &newer}
	storage.failWorktree = true
	if _, err = store.UpdateFileDraft(input); err == nil {
		t.Fatal("failed recovery write was acknowledged as durable")
	}
	storage.failWorktree = false
	if _, err = store.UpdateFileDraft(input); err != nil {
		t.Fatal("same revision could not retry durability", err)
	}
	persisted, err := storage.GetWorktreeSession("worktree")
	if err != nil || *persisted.Tabs[0].(*c.FileTab).DirtyDraftContent != newer {
		t.Fatal("retry did not persist accepted recovery data", err)
	}
	current, _ = store.GetWorktree("worktree")
	closed, err := core.RemoveWorktreeTabFromSession(current, "file")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateWorktree(closed); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor-a", Revision: 4, DirtyDraftContent: &newer}); err == nil {
		t.Fatal("late editor recreated a closed Tab")
	}
	current, _ = store.GetWorktree("worktree")
	if len(current.Tabs) != 0 {
		t.Fatal("closed file reappeared")
	}
}
