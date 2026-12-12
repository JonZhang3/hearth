package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/plugins/terminal"
)

// memorySessionStorage keeps views by view ID. worktrees indexes them; the
// legacy helpers read and write each Worktree's blank view.
type memorySessionStorage struct {
	worktrees                     map[string]*c.ChatView
	files                         map[fileRef]*c.FileTab
	order                         []string
	active                        map[string]string
	application                   *c.ApplicationSession
	failWorktree, failApplication bool
}

func (m *memorySessionStorage) GetChatView(id string) (*c.ChatView, error) {
	if value := m.worktrees[id]; value != nil {
		session, err := cloneSession(value)
		if err != nil {
			return nil, err
		}
		files, _ := m.ListWorktreeFiles(session.WorktreeID)
		withSharedFiles(session, files)
		return session, nil
	}
	return nil, nil
}
func (m *memorySessionStorage) ListChatViews(worktree string) ([]*c.ChatView, string, error) {
	result := []*c.ChatView{}
	for _, id := range m.order {
		if value := m.worktrees[id]; value != nil && value.WorktreeID == worktree {
			copy, err := cloneSession(value)
			if err != nil {
				return nil, "", err
			}
			result = append(result, copy)
		}
	}
	return result, m.active[worktree], nil
}
func (m *memorySessionStorage) ListAllChatViews() ([]*c.ChatView, error) {
	result := []*c.ChatView{}
	for _, id := range m.order {
		value, err := m.GetChatView(id)
		if err != nil {
			return nil, err
		}
		if value != nil {
			result = append(result, value)
		}
	}
	return result, nil
}
func (m *memorySessionStorage) ListWorktreeFiles(worktree string) ([]*c.FileTab, error) {
	result := []*c.FileTab{}
	for ref, file := range m.files {
		if ref.worktree == worktree {
			result = append(result, cloneFileTab(file))
		}
	}
	return result, nil
}

// SaveChatViewSnapshots saves views as a Runtime transaction would: each
// File Tab's draft goes to the Worktree's shared File Tabs.
func (m *memorySessionStorage) SaveChatViewSnapshots(values []*c.ChatView) error {
	files := []worktreeFileWrite{}
	for _, value := range values {
		for _, tab := range value.Tabs {
			if file, ok := tab.(*c.FileTab); ok {
				files = append(files, worktreeFileWrite{value.WorktreeID, file.ID, cloneFileTab(file)})
			}
		}
	}
	return m.SaveChatViews(values, nil, nil, files)
}
func (m *memorySessionStorage) CreateTerminalChat(string, *c.TerminalTab) error { return nil }
func (m *memorySessionStorage) TerminalViewWorktree(tabID string) (string, error) {
	for _, id := range m.order {
		if value := m.worktrees[id]; value != nil && slices.ContainsFunc(value.Tabs, func(tab c.ViewTab) bool {
			_, terminal := tab.(*c.TerminalTab)
			return terminal && tab.TabIdentity().ID == tabID
		}) {
			return value.WorktreeID, nil
		}
	}
	return "", nil
}
func (m *memorySessionStorage) SaveChatViews(values []*c.ChatView, removed []string, active map[string]string, files []worktreeFileWrite) error {
	if m.failWorktree {
		return errors.New("injected worktree write failure")
	}
	if m.files == nil {
		m.files = map[fileRef]*c.FileTab{}
	}
	for _, file := range files {
		if file.tab == nil {
			delete(m.files, fileRef{file.worktree, file.id})
		} else {
			m.files[fileRef{file.worktree, file.id}] = cloneFileTab(file.tab)
		}
	}
	for _, value := range values {
		copy, err := cloneSession(withoutFileDrafts(value))
		if err != nil {
			return err
		}
		if _, exists := m.worktrees[copy.ViewID]; !exists {
			m.order = append(m.order, copy.ViewID)
		}
		m.worktrees[copy.ViewID] = copy
	}
	for _, id := range removed {
		delete(m.worktrees, id)
	}
	for worktree, view := range active {
		if m.active == nil {
			m.active = map[string]string{}
		}
		m.active[worktree] = view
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
func newSessionFixture(t *testing.T) (*ChatViewStore, *memorySessionStorage, *manualSessionClock) {
	t.Helper()
	storage := &memorySessionStorage{worktrees: map[string]*c.ChatView{}}
	clock := &manualSessionClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	store := newChatViewStore(storage, func(err error) { t.Errorf("unexpected timed persistence failure: %v", err) }, clock)
	t.Cleanup(func() {
		storage.failWorktree = false
		storage.failApplication = false
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, storage, clock
}
func sessionDraft(t *testing.T, id, content string) *c.ChatView {
	t.Helper()
	s, err := core.CreateBlankChatView(id)
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: "file", Kind: "file", Title: "draft.ts", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: id, RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &content}
	s, err = core.InsertViewTab(s, tab, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func sessionChat(t *testing.T, id, thread string) *c.ChatView {
	t.Helper()
	s, err := core.CreateBlankChatView(id)
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: "chat", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: id, ThreadID: thread}
	s, err = core.InsertViewTab(s, tab, "")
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
	if !ok {
		t.Fatal("draft owner missing")
	}
	shared := storage.files[fileRef{s.WorktreeID, file.ID}]
	if shared == nil || shared.DirtyDraftContent == nil {
		t.Fatal("draft owner missing")
	}
	return *shared.DirtyDraftContent
}

// A Chat view's durable binding cannot be changed by a delayed or stale update;
// failed requests must leave the session-cleanup index and durable owner intact.
func TestSessionStoreRejectsChatRebinding(t *testing.T) {
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	initial := sessionChat(t, "worktree", "original")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{initial}); err != nil {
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
// window. Callers cannot mutate the cached draft behind the store.
func TestSessionStoreBoundsDraftDurabilityAndSnapshotOwnership(t *testing.T) {
	t.Parallel()
	store, storage, clock := newSessionFixture(t)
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
	t.Parallel()
	store, storage, clock := newSessionFixture(t)
	if _, err := store.UpdateWorktree(sessionDraft(t, "worktree", "old pending")); err != nil {
		t.Fatal(err)
	}
	adopted := sessionDraft(t, "worktree", "committed transaction")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{adopted}); err != nil {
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
	t.Parallel()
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
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "worktree", "old")}); err != nil {
		t.Fatal(err)
	}
	input := sessionDraft(t, "worktree", "")
	external := *input.Tabs[0].(*c.FileTab)
	external.ID = "external"
	path := "/outside/file"
	external.ExternalPath = &path
	var err error
	input, err = core.InsertViewTab(input, &external, "")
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

// Remote ref changes update selectors without discarding unrelated editor
// recovery; deleting the last custom history ref returns to automatic selection.
func TestSessionStoreRemoteRemapPreservesDraft(t *testing.T) {
	t.Parallel()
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

// A stale Renderer write cannot resurrect a Terminal retired by resource
// management; another Terminal and unsaved File drafts survive. A Terminal
// Tab's ID names it in every Worktree.
func TestSessionServiceReconcilesRetiredTerminalBeforeAcceptingSnapshot(t *testing.T) {
	t.Parallel()
	store, _, _ := newSessionFixture(t)
	retired := &RetiredTerminalTabs{}
	service := NewSessionService(store, retired)
	retired.Record("terminal")
	for worktreeID, terminalID := range map[string]string{"worktree": "terminal", "other": "other-terminal"} {
		session := sessionDraft(t, worktreeID, "unsaved")
		var err error
		session, err = core.InsertViewTab(session, &c.PlaceholderTab{ViewTabBase: c.ViewTabBase{ID: terminalID, Kind: "terminal", Title: "Terminal", Status: "placeholder", CreatedAt: "2026-01-01T00:00:00Z"}}, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{"session": session})
		if err != nil {
			t.Fatal(err)
		}
		value, err := service.Handle(c.Request{Method: "chatView.update", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		saved := value.(*c.ChatView)
		hasTerminal := false
		for _, tab := range saved.Tabs {
			if tab.TabIdentity().Kind == "terminal" {
				hasTerminal = true
			}
		}
		if hasTerminal != (worktreeID == "other") {
			t.Fatal("Terminal retirement removed the wrong Terminal", worktreeID)
		}
		if len(session.Tabs) != 2 || *saved.Tabs[0].(*c.FileTab).DirtyDraftContent != "unsaved" {
			t.Fatal("reconciliation damaged caller state or draft")
		}
	}
	drafts, err := service.Handle(c.Request{Method: "fileDraft.listDirty", Params: json.RawMessage(`{}`)})
	if err != nil || len(drafts.([]c.FileDraftRef)) != 2 {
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

// A view a Runtime transaction saved before the app stopped may hold a file
// whose shared state was never flushed. After a restart its editor must
// still save drafts for it, or unsaved edits could not be recovered.
func TestFileDraftRecoversAViewWrittenWithoutItsSharedFile(t *testing.T) {
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	if err := storage.SaveChatViews([]*c.ChatView{sessionDraft(t, "worktree", "")}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	content := "typed after restart"
	if _, err := store.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor", Revision: 1, DirtyDraftContent: &content}); err != nil {
		t.Fatal("a restored view's file could not take a draft", err)
	}
	if savedDraft(t, storage, "worktree") != content {
		t.Fatal("the draft was not saved")
	}
}

// Background recovery writes cannot replace navigation, accept another editor's
// content, roll back newer text, resurrect a closed Tab, or ACK failed durability.
func TestFileDraftOwnershipSurvivesMetadataWritesAndClose(t *testing.T) {
	t.Parallel()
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
	if savedDraft(t, storage, "worktree") != newer {
		t.Fatal("retry did not persist accepted recovery data")
	}
	current, _ = store.GetWorktree("worktree")
	closed, err := core.RemoveViewTab(current, "file")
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

// Two Chats in one Worktree each keep their own Tabs and Sidebar, while a
// file both show has one unsaved draft: closing it in one Chat keeps it in the
// other, and quitting lists it once. Views and the presented Chat survive a
// restart.
func TestChatViewsShareFilesButKeepTheirOwnLayout(t *testing.T) {
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	now := "2026-01-01T00:00:00Z"
	file := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: core.FileTabID("worktree", "a.go"), Kind: "file", Title: "a.go", Status: "ready", CreatedAt: now}, WorktreeID: "worktree", RelativePath: "a.go", ViewMode: "source"}
	open := func(thread string, width int) *c.ChatView {
		t.Helper()
		store.mu.Lock()
		view, err := store.newViewLocked("worktree", thread)
		if err == nil {
			chat := &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: thread + "-tab", Kind: "chat", Title: thread, Status: "ready", CreatedAt: now}, WorktreeID: "worktree", ThreadID: thread}
			if view, err = insertChatTabFirst(view, chat); err == nil {
				view, err = core.InsertViewTab(view, file, "")
			}
		}
		if err == nil {
			view.Sidebar.Width = width
			store.putViewLocked(view)
			view, err = store.activateLocked(view)
		}
		store.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first, second := open("first", 300), open("second", 480)
	if !slices.Contains(second.SharedTabIDs, file.ID) {
		t.Fatal("a file two Chats show was not reported as shared, so closing it could ask to discard the other Chat's edits")
	}
	unsaved := "shared edit"
	if _, err := store.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: file.ID, OwnerID: "editor", Revision: 1, DirtyDraftContent: &unsaved, DiskBaseline: &c.FileDiskBaseline{Kind: "missing"}}); err != nil {
		t.Fatal(err)
	}
	closed, err := core.RemoveViewTab(second, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateWorktree(closed); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActivateView("worktree", first.ViewID); err != nil || active.Sidebar.Width != 300 {
		t.Fatal("a Chat's view took another Chat's Sidebar", active, err)
	} else if !slices.ContainsFunc(active.Tabs, func(tab c.ViewTab) bool {
		saved, ok := tab.(*c.FileTab)
		return ok && saved.DirtyDraftContent != nil && *saved.DirtyDraftContent == unsaved
	}) {
		t.Fatal("closing a file in one Chat lost its draft in another")
	}
	drafts, err := store.ListDirtyDrafts()
	if err != nil || len(drafts) != 1 || drafts[0].TabID != file.ID {
		t.Fatal("a shared draft was not listed exactly once before quitting", drafts, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := newChatViewStore(storage, func(err error) { t.Error(err) }, realSessionClock{})
	active, err := reopened.GetActiveView("worktree")
	if err != nil || active.ViewID != first.ViewID || active.Sidebar.Width != 300 {
		t.Fatal("the presented Chat or its Sidebar was lost on restart", active, err)
	}
	other, err := reopened.ActivateView("worktree", second.ViewID)
	if err != nil || other.Sidebar.Width != 480 || slices.ContainsFunc(other.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == file.ID }) {
		t.Fatal("another Chat's view did not keep its own layout on restart", other, err)
	}
	// After a restart, opening the file in another Chat must not erase the
	// unsaved edits the first Chat still holds.
	reopenedFile, err := core.InsertViewTab(other, file, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.UpdateWorktree(reopenedFile); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ViewID, second.ViewID} {
		view, err := reopened.ActivateView("worktree", id)
		if err != nil || !slices.ContainsFunc(view.Tabs, func(tab c.ViewTab) bool {
			saved, ok := tab.(*c.FileTab)
			return ok && saved.DirtyDraftContent != nil && *saved.DirtyDraftContent == unsaved
		}) {
			t.Fatal("opening a file in another Chat after a restart erased its unsaved edits", id, err)
		}
	}
}

// testTerminalTab is a local shell Terminal Tab with one pane.
func testTerminalTab(id string) *c.TerminalTab {
	const created = "2026-01-01T00:00:00Z"
	return &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: id, Kind: "terminal", Title: id, Status: "ready", CreatedAt: created}, ActivePaneID: "pane", Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: "pane"}, Panes: []c.TerminalPaneConfig{{ID: "pane", Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: created}}}
}

// A Terminal belongs to the Chat that opened it. No other Chat's view can
// take it; opening it from the Sidebar returns to its Chat; and deleting the
// Chat's view ends its process while another Chat's Terminal keeps running.
// A new-chat page's Terminal stays with the Chat its first message starts.
func TestTerminalBelongsToItsChat(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	root := t.TempDir()
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='worktree'", root)
	sessions, err := NewOwnedChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
	defer terminals.Close()
	put := func(viewID string, tab *c.TerminalTab) {
		t.Helper()
		sessions.mu.Lock()
		view, err := sessions.newViewLocked("worktree", viewID)
		if err == nil {
			view, err = core.InsertViewTab(view, tab, "")
		}
		if err == nil {
			sessions.putViewLocked(view)
		}
		sessions.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(tab string) *terminal.Terminal {
		t.Helper()
		term, err := terminal.New(terminal.Options{Command: commandShell("sleep 30"), Dir: root, Env: terminalShellEnvironment(), CleanEnv: true})
		if err != nil {
			t.Fatal(err)
		}
		terminals.mu.Lock()
		terminals.panes[terminalKey{"worktree", tab, "pane"}] = &terminalPane{term: term, title: tab}
		terminals.mu.Unlock()
		return term
	}
	put("a", testTerminalTab("shell"))
	put("b", testTerminalTab("other"))
	put("worktree", testTerminalTab("landing"))
	shell, other, landing := run("shell"), run("other"), run("landing")

	sessions.mu.Lock()
	b, err := sessions.hydrateLocked(sessions.views["b"])
	sessions.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if b, err = core.InsertViewTab(b, testTerminalTab("shell"), ""); err != nil {
		t.Fatal(err)
	}
	var owned *c.RuntimeError
	if _, err := sessions.UpdateWorktree(b); !errors.As(err, &owned) || owned.Code != "TERMINAL_TAB_OWNED" {
		t.Fatal("another Chat's view took a Terminal it does not own", err)
	}
	view, err := sessions.OpenTerminalView("worktree", "shell", nil)
	if err != nil || view.ViewID != "a" || view.ActiveTabID == nil || *view.ActiveTabID != "shell" {
		t.Fatal("opening a Chat's Terminal did not return to that Chat", view, err)
	}

	// The new-chat page becomes its first Chat's view, as chat_open does.
	sessions.mu.Lock()
	next, err := cloneSession(sessions.views["worktree"])
	if err == nil {
		next.ViewID = "thread"
		sessions.forgetViewsLocked([]string{"worktree"}, false)
		sessions.putViewLocked(next)
	}
	sessions.forgetViewsLocked([]string{"a"}, false)
	sessions.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	sessions.drainNotifications()
	select {
	case <-shell.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("deleting a Chat's view left its Terminal running")
	}
	for name, term := range map[string]*terminal.Terminal{"another Chat's": other, "the new Chat's": landing} {
		select {
		case <-term.Done():
			t.Fatalf("%s Terminal ended with a different view", name)
		default:
		}
	}

	// Closing an agent Terminal session ends it at once: the Chat list read
	// right after the close no longer offers a session that cannot open.
	if _, err := sessions.OpenTerminalView("worktree", "agent", testTerminalTab("agent")); err != nil {
		t.Fatal(err)
	}
	run("agent")
	terminals.mu.Lock()
	err = terminals.retireLocalTerminal(terminalKey{worktree: "worktree", tab: "agent"})
	terminals.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if listed, err := storage.readTerminalChat(context.Background(), "agent"); err != nil || listed != nil {
		t.Fatal("a closed agent Terminal session stayed listed", listed, err)
	}
	// A restart right after the close reopens the Worktree on its new-chat
	// page, not on another Chat's view.
	if _, opened, err := storage.ListChatViews("worktree"); err != nil || opened != "worktree" {
		t.Fatal("the Worktree reopens on another view after closing its Terminal session", opened, err)
	}
}

func TestBrowserAgentTabBelongsToTheRequestingView(t *testing.T) {
	t.Parallel()
	store, _, _ := newSessionFixture(t)
	before, err := store.GetActiveView("worktree")
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	origin, err := store.newViewLocked("worktree", "background-chat")
	if err == nil {
		store.putViewLocked(origin)
	}
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	input := c.BrowserAgentTabInput{WorktreeID: "worktree", ViewID: origin.ViewID, TabID: "agent-browser", Create: true}
	tab, err := store.browserAgentTab(input)
	if err != nil || tab.ProfileID != "private" {
		t.Fatalf("the Agent page must open in private storage: %v, %v", tab, err)
	}
	after, err := store.GetActiveView("worktree")
	if err != nil || after.ViewID != before.ViewID {
		t.Fatalf("a background Agent displaced the user's view: %v, %v", after, err)
	}
	// The Chat's own view shows the page, so the user finds it open on
	// returning to that Chat.
	view := func() *c.ChatView {
		store.mu.Lock()
		defer store.mu.Unlock()
		current, err := store.hydrateLocked(store.views[origin.ViewID])
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	shown := view()
	if !shown.Sidebar.Visible || shown.Sidebar.ActiveTabID == nil || *shown.Sidebar.ActiveTabID != tab.ID {
		t.Fatalf("the background Chat's view does not show its Agent page: %+v", shown.Sidebar)
	}
	hidden := view()
	hidden.Sidebar.Visible = false
	if _, err := store.UpdateWorktree(hidden); err != nil {
		t.Fatal(err)
	}
	reveal := input
	reveal.Create, reveal.Reveal = false, true
	if _, err := store.browserAgentTab(reveal); err != nil {
		t.Fatal(err)
	}
	if !view().Sidebar.Visible {
		t.Fatal("an Agent action did not show its page in the Chat's view")
	}
	if after, err := store.GetActiveView("worktree"); err != nil || after.ViewID != before.ViewID {
		t.Fatalf("showing the Agent page displaced the user's view: %v, %v", after, err)
	}
	input.Create = false
	input.ViewID = before.ViewID
	if _, err := store.browserAgentTab(input); err == nil {
		t.Fatal("a different Chat gained access to the Agent page")
	}
	input.ViewID = origin.ViewID
	if saved, err := store.browserAgentTab(input); err != nil || saved.ID != tab.ID {
		t.Fatalf("the Agent could not recover its own page: %v, %v", saved, err)
	}
}

// Only the device a user connected in a Chat's Simulator is reconnected
// without asking. A choice made while that Chat is in the background must be
// saved with its own tab: saved with the presented Chat, or not at all, it
// would reconnect a device the user disconnected, or one never chosen there.
func TestSimulatorDeviceIsSavedWithTheChatThatChoseIt(t *testing.T) {
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	const worktree = "worktree"
	for _, thread := range []string{"first", "second"} {
		view := sessionChat(t, worktree, thread)
		view.ViewID = thread
		simulator := &c.SimulatorTab{ViewTabBase: c.ViewTabBase{ID: thread + "-simulator", Kind: "simulator", Title: "iOS Simulator", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: worktree, ThreadID: &thread}
		view, err := core.InsertViewSidebarTab(view, simulator)
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.SaveChatViewSnapshots([]*c.ChatView{view}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ActivateView(worktree, "second"); err != nil {
		t.Fatal(err)
	}
	service := NewSessionService(store, &RetiredTerminalTabs{})
	device := func(view *c.ChatView, tab string) string {
		for _, item := range view.Tabs {
			if simulator, ok := item.(*c.SimulatorTab); ok && simulator.ID == tab {
				return simulator.DeviceID
			}
		}
		t.Fatalf("view %s lost its Simulator tab", view.ViewID)
		return ""
	}
	choose := func(id string) *c.ChatView {
		raw, err := json.Marshal(c.ChatViewSimulatorDeviceInput{WorktreeID: worktree, TabID: "first-simulator", DeviceID: id})
		if err != nil {
			t.Fatal(err)
		}
		presented, err := service.Handle(c.Request{Method: "chatView.simulatorDevice", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		return presented.(*c.ChatView)
	}
	presented := choose("device")
	if presented.ViewID != "second" || device(presented, "second-simulator") != "" {
		t.Fatal("a background Chat's device choice changed the presented Chat")
	}
	first, err := store.ActivateView(worktree, "first")
	if err != nil || device(first, "first-simulator") != "device" {
		t.Fatalf("the background Chat did not keep its device: %v", err)
	}
	if _, err := store.ActivateView(worktree, "second"); err != nil {
		t.Fatal(err)
	}
	choose("")
	if first, err = store.ActivateView(worktree, "first"); err != nil || device(first, "first-simulator") != "" {
		t.Fatalf("a device the background Chat forgot would reconnect: %v", err)
	}
}

func TestLocalChatBrowserUsesItsSelectedTabWithoutAGrant(t *testing.T) {
	t.Parallel()
	store, storage, _ := newSessionFixture(t)
	const worktree = "worktree"
	for _, thread := range []string{"first", "second"} {
		view := sessionChat(t, worktree, thread)
		view.ViewID = thread
		tab := &c.BrowserTab{
			ViewTabBase: c.ViewTabBase{ID: thread + "-browser", Kind: "browser", Title: "Existing page", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"},
			WorktreeID:  worktree, URL: "https://example.com", ProfileID: "default", Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
		}
		view, err := core.InsertViewSidebarTab(view, tab)
		if err != nil {
			t.Fatal(err)
		}
		view, err = core.ActivateViewTab(view, "chat")
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.SaveChatViewSnapshots([]*c.ChatView{view}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ActivateView(worktree, "second"); err != nil {
		t.Fatal(err)
	}
	chats := &ChatService{sessions: store}
	for _, tool := range []string{"browser_tabs", "browser_snapshot", "browser_click"} {
		chats.AttachBrowserHost(func(_ context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
			if req.ViewID != "first" || req.SelectedTabID != "first-browser" || req.Tool != tool {
				t.Fatalf("a local browser request left its Chat view: %+v", req)
			}
			if tool == "browser_tabs" && (len(req.Tabs) != 1 || req.Tabs[0].ID != "first-browser" || !req.Tabs[0].Selected) {
				t.Fatalf("browser_tabs did not return only the requesting Chat's tab: %+v", req.Tabs)
			}
			return c.BrowserAgentResult{Text: "dispatched"}
		})
		result := chats.localChatBrowser(t.Context(), c.BrowserAgentRequest{Owner: "first", WorktreeID: worktree, Tool: tool})
		if result.Text != "dispatched" {
			t.Fatalf("browser request did not reach the host: %+v", result)
		}
	}
}

func TestBrowserNavigationRequiresAnExplicitAction(t *testing.T) {
	legacy := c.BrowserAgentRequest{Tool: "browser_open", Arguments: json.RawMessage(`{"url":"https://example.com"}`)}
	result := dispatchBrowserTool(t.Context(), func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult {
		t.Fatal("a legacy open call could replace the selected page without an explicit action")
		return c.BrowserAgentResult{}
	}, legacy)
	if !result.IsError {
		t.Fatal("browser_open silently accepted a URL without an action")
	}
}

func TestBrowserDialogObservationRejectsUnsupportedWait(t *testing.T) {
	request := c.BrowserAgentRequest{Tool: "browser_observe", Arguments: json.RawMessage(
		`{"format":"dialog","tab_id":"target","wait":{"condition":"text_appears","text":"finished"}}`)}
	result := dispatchBrowserTool(t.Context(), func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult {
		t.Fatal("a dialog observation could succeed while its wait condition was unsatisfied")
		return c.BrowserAgentResult{}
	}, request)
	if !result.IsError {
		t.Fatal("browser_observe accepted wait with dialog format")
	}
}

func TestBrowserSelectRequiresAnExplicitValue(t *testing.T) {
	for _, args := range []string{
		`{"action":"select","ref":"fixture"}`,
		`{"action":"select","ref":"fixture","value":null}`,
	} {
		result := dispatchBrowserTool(t.Context(), func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult {
			t.Fatal("select could clear the existing option without an explicit value")
			return c.BrowserAgentResult{}
		}, c.BrowserAgentRequest{Tool: "browser_act", Arguments: json.RawMessage(args)})
		if !result.IsError {
			t.Fatalf("ambiguous option selection was accepted: %s", args)
		}
	}
	called := false
	result := dispatchBrowserTool(t.Context(), func(_ context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
		var arguments struct{ Value *string }
		if err := json.Unmarshal(req.Arguments, &arguments); err != nil || arguments.Value == nil || *arguments.Value != "" {
			t.Fatalf("explicit empty option was not preserved: %s", req.Arguments)
		}
		called = true
		return c.BrowserAgentResult{Text: "selected"}
	}, c.BrowserAgentRequest{Tool: "browser_act", Arguments: json.RawMessage(`{"action":"select","ref":"fixture","value":""}`)})
	if result.IsError || !called {
		t.Fatal("an explicit empty option did not reach the host")
	}
}
