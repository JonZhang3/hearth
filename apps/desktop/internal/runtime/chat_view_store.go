package runtime

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// SessionStorage persists Chat views of Worktrees. Saving views must be
// transactional, including removals, active-view changes and pruning closed
// empty Chat threads. Implementations return validated snapshots and must not
// call back into the store.
type SessionStorage interface {
	// ListChatViews returns a Worktree's views and its active view ID, or
	// "" when none was chosen.
	ListChatViews(worktreeID string) ([]*c.ChatView, string, error)
	ListAllChatViews() ([]*c.ChatView, error)
	// ListWorktreeFiles returns a Worktree's shared File Tabs, drafts included.
	ListWorktreeFiles(worktreeID string) ([]*c.FileTab, error)
	SaveChatViews(views []*c.ChatView, removed []string, active map[string]string, files []worktreeFileWrite) error
	GetApplicationSession() (*c.ApplicationSession, error)
	SaveApplicationSession(*c.ApplicationSession) error
	// CreateTerminalChat lists a new agent Terminal session in its Project
	// before its view is first saved.
	CreateTerminalChat(worktree string, tab *c.TerminalTab) error
	// TerminalViewWorktree names the Worktree of the saved view that holds a
	// Terminal Tab, or "" when none does.
	TerminalViewWorktree(tabID string) (string, error)
}

type ownedSessionStorage interface {
	SessionStorage
	GetWorktree(string) (*c.Worktree, error)
}

type sessionTimer interface{ Stop() bool }
type sessionClock interface {
	Now() time.Time
	AfterFunc(time.Duration, func()) sessionTimer
}
type realSessionClock struct{}

func (realSessionClock) Now() time.Time { return time.Now() }
func (realSessionClock) AfterFunc(d time.Duration, f func()) sessionTimer {
	return time.AfterFunc(d, f)
}

type sessionListener struct {
	id uint64
	fn func(worktreeID string)
}

// ChatViewStore owns each Chat's view of its Worktree. A Worktree has
// one active view, the Chat it presents; the desktop reads and writes that
// view by Worktree ID. Runtime readers that ask which Chats, Terminals or
// files a Worktree holds get every view's Tabs merged into the active view.
//
// File and Terminal Tabs are shared: views that show one use the same Tab ID,
// and a view presents the copy from whichever view changed most recently.
//
// Operations and synchronous storage commits serialize under mu, so a queued
// flush cannot overwrite a newer accepted snapshot. Callers and listeners
// receive detached copies. Notifications drain in acceptance order outside mu.
type ChatViewStore struct {
	fileDrafts                            map[string]fileDraftState
	mu                                    sync.Mutex
	storage                               SessionStorage
	worktreeOwner                         ownedSessionStorage
	clock                                 sessionClock
	onError                               func(error)
	views                                 map[string]*c.ChatView
	worktreeViews                         map[string][]string
	loaded                                map[string]bool
	active                                map[string]string
	activeDirty                           map[string]bool
	dirty                                 map[string]bool
	dirtyOrder                            []string
	removed                               map[string]bool
	application                           *c.ApplicationSession
	applicationDirty                      bool
	trailing, maximum                     sessionTimer
	trailingGeneration, maximumGeneration uint64
	listeners                             []sessionListener
	nextListener                          uint64
	// notifications are the Worktrees changed since listeners last ran,
	// in order; a Worktree already waiting is not queued twice.
	notifications []string
	notifying     bool
	// sidebarWidth and sidebarContentWidth are the right Sidebar widths last
	// chosen in any view; a new Chat's view starts with them.
	sidebarWidth, sidebarContentWidth chosenWidth
	// released holds Terminal Tabs whose view was deleted. Those no view
	// holds once the change settles are ended through onTerminalsReleased.
	released            []releasedTerminal
	onTerminalsReleased func([]releasedTerminal)
	// files holds each Worktree's File Tabs once, keyed by fileKey, with
	// their drafts. Views keep where a File Tab sits but not its state.
	files      map[fileRef]*c.FileTab
	dirtyFiles map[fileRef]bool
}

// chosenWidth is a width the person chose and when its view was saved. Views
// load one Worktree at a time, so an older view may load after a newer choice.
type chosenWidth struct {
	width *int
	at    string
}

func (w *chosenWidth) offer(width *int, at string) {
	if width != nil && at >= w.at {
		w.width, w.at = width, at
	}
}

// worktreeFileWrite saves a shared File Tab, or deletes it when tab is nil.
type worktreeFileWrite struct {
	worktree, id string
	tab          *c.FileTab
}

// fileRef names a File Tab within its Worktree.
type fileRef struct{ worktree, id string }

// withoutFileDrafts is a view as stored: its File Tabs keep their place but
// not their drafts, which the Worktree's shared File Tabs hold.
func withoutFileDrafts(session *c.ChatView) *c.ChatView {
	copy := *session
	copy.Tabs = slices.Clone(session.Tabs)
	for i, tab := range copy.Tabs {
		if file, ok := tab.(*c.FileTab); ok && (file.DirtyDraftContent != nil || file.DiskBaseline != nil) {
			bare := *file
			bare.DirtyDraftContent, bare.DiskBaseline = nil, nil
			copy.Tabs[i] = &bare
		}
	}
	return &copy
}

// cloneFileTab copies a File Tab with its own draft and baseline.
func cloneFileTab(file *c.FileTab) *c.FileTab {
	copy := *file
	if file.DirtyDraftContent != nil {
		value := *file.DirtyDraftContent
		copy.DirtyDraftContent = &value
	}
	if file.DiskBaseline != nil {
		baseline := *file.DiskBaseline
		if baseline.Mtime != nil {
			value := *baseline.Mtime
			baseline.Mtime = &value
		}
		if baseline.Size != nil {
			value := *baseline.Size
			baseline.Size = &value
		}
		copy.DiskBaseline = &baseline
	}
	return &copy
}

// releasedTerminal is a Terminal Tab whose view was deleted.
type releasedTerminal struct {
	worktree string
	tab      *c.TerminalTab
}

// OnTerminalsReleased sets what ends the Terminals a deleted view held: a
// Terminal belongs to its Chat, so it ends with the Chat's view.
func (s *ChatViewStore) OnTerminalsReleased(fn func([]releasedTerminal)) {
	s.mu.Lock()
	s.onTerminalsReleased = fn
	s.mu.Unlock()
}

// releaseTerminals ends the released Terminals that no view took over, as
// when a blank view becomes its first Chat's view.
func (s *ChatViewStore) releaseTerminals() {
	s.mu.Lock()
	var ended []releasedTerminal
	for _, item := range s.released {
		if view, _, err := s.terminalViewLocked(item.tab.ID, ""); err == nil && view == nil {
			ended = append(ended, item)
		}
	}
	s.released = nil
	release := s.onTerminalsReleased
	s.mu.Unlock()
	if len(ended) > 0 && release != nil {
		release(ended)
	}
}

// NewChatViewStore requires a supervisor error sink so a failed timed
// flush cannot be mistaken for durability. Explicit Flush and Close return errors;
// failed writes remain dirty for retry in both paths.
func NewChatViewStore(storage SessionStorage, onError func(error)) (*ChatViewStore, error) {
	if storage == nil || onError == nil {
		return nil, fmt.Errorf("session storage and persistence error handler are required")
	}
	return newChatViewStore(storage, onError, realSessionClock{}), nil
}

// NewOwnedChatViewStore binds production snapshots to registered Worktrees.
// A late desktop write cannot recreate a session after its Worktree was removed.
func NewOwnedChatViewStore(storage ownedSessionStorage, onError func(error)) (*ChatViewStore, error) {
	store, err := NewChatViewStore(storage, onError)
	if err != nil {
		return nil, err
	}
	store.worktreeOwner = storage
	return store, nil
}
func newChatViewStore(storage SessionStorage, onError func(error), clock sessionClock) *ChatViewStore {
	return &ChatViewStore{storage: storage, onError: onError, clock: clock, views: map[string]*c.ChatView{}, worktreeViews: map[string][]string{}, loaded: map[string]bool{}, active: map[string]string{}, activeDirty: map[string]bool{}, dirty: map[string]bool{}, removed: map[string]bool{}, files: map[fileRef]*c.FileTab{}, dirtyFiles: map[fileRef]bool{}}
}
func cloneSession(s *c.ChatView) (*c.ChatView, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}
func normalizeSession(s *c.ChatView) (*c.ChatView, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return core.NormalizeChatView(raw)
}
func cloneApplication(s *c.ApplicationSession) (*c.ApplicationSession, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseApplicationSession(raw)
}
func sameSessionJSON(a, b any) bool {
	left, e1 := json.Marshal(a)
	right, e2 := json.Marshal(b)
	return e1 == nil && e2 == nil && string(left) == string(right)
}
func removeSessionID(ids []string, id string) []string {
	return slices.DeleteFunc(ids, func(value string) bool { return value == id })
}
func (s *ChatViewStore) timestamp() string {
	return s.clock.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// cacheLocked keeps an accepted view without scheduling a write.
func (s *ChatViewStore) cacheLocked(session *c.ChatView) {
	session.SharedTabIDs = nil
	if !slices.Contains(s.worktreeViews[session.WorktreeID], session.ViewID) {
		s.worktreeViews[session.WorktreeID] = append(s.worktreeViews[session.WorktreeID], session.ViewID)
	}
	session = withoutFileDrafts(session)
	// Saving a view for another reason does not choose its widths again.
	if previous := s.views[session.ViewID]; previous != nil {
		if width := session.Sidebar.Width; width != previous.Sidebar.Width {
			s.sidebarWidth.offer(&width, session.UpdatedAt)
		}
		if width, before := session.Sidebar.ContentWidth, previous.Sidebar.ContentWidth; width != nil && (before == nil || *width != *before) {
			s.sidebarContentWidth.offer(width, session.UpdatedAt)
		}
	}
	s.views[session.ViewID] = session
}

// markDirtyLocked queues a view's write, which supersedes a queued removal.
func (s *ChatViewStore) markDirtyLocked(id string) {
	delete(s.removed, id)
	if !s.dirty[id] {
		s.dirtyOrder = append(s.dirtyOrder, id)
	}
	s.dirty[id] = true
}

// commitPersistedLocked adopts a view that a Runtime transaction already
// wrote, so the queued snapshot cannot overwrite it, and notifies observers.
func (s *ChatViewStore) commitPersistedLocked(session *c.ChatView) {
	s.acceptFilesLocked(session)
	s.cacheLocked(session)
	s.clearDirtyLocked(session.ViewID)
	s.notifyLocked(session.WorktreeID)
}

func (s *ChatViewStore) clearDirtyLocked(id string) {
	delete(s.dirty, id)
	s.dirtyOrder = removeSessionID(s.dirtyOrder, id)
}

// checkOwnerLocked rejects Worktrees that are no longer registered.
func (s *ChatViewStore) checkOwnerLocked(id string) error {
	if s.worktreeOwner == nil {
		return nil
	}
	worktree, err := s.worktreeOwner.GetWorktree(id)
	if err != nil {
		return err
	}
	if worktree == nil {
		return &c.RuntimeError{Code: "WORKTREE_NOT_FOUND", Message: "The Worktree does not exist."}
	}
	return nil
}

// loadWorktreeLocked restores a Worktree's views once, scheduling a write
// only when recovery changed data.
func (s *ChatViewStore) loadWorktreeLocked(id string) error {
	if s.loaded[id] {
		return nil
	}
	persisted, active, err := s.storage.ListChatViews(id)
	if err != nil {
		return err
	}
	for _, value := range persisted {
		if s.removed[value.ViewID] || s.views[value.ViewID] != nil {
			continue
		}
		session, err := normalizeSession(value)
		if err != nil {
			return err
		}
		s.cacheLocked(session)
		s.sidebarWidth.offer(&session.Sidebar.Width, value.UpdatedAt)
		s.sidebarContentWidth.offer(session.Sidebar.ContentWidth, value.UpdatedAt)
		if !sameSessionJSON(value, session) {
			s.markDirtyLocked(session.ViewID)
			s.scheduleLocked()
		}
	}
	if _, chosen := s.active[id]; !chosen && active != "" {
		s.active[id] = active
	}
	files, err := s.storage.ListWorktreeFiles(id)
	if err != nil {
		return err
	}
	for _, file := range files {
		if key := (fileRef{id, file.ID}); s.files[key] == nil {
			s.files[key] = file
		}
	}
	// A view a Runtime transaction wrote may name a File Tab whose shared row
	// the next flush would have saved; the view's own copy stands in for it.
	for _, viewID := range s.worktreeViews[id] {
		if view := s.views[viewID]; view != nil {
			for _, tab := range view.Tabs {
				if file, ok := tab.(*c.FileTab); ok && s.files[fileRef{id, file.ID}] == nil {
					s.files[fileRef{id, file.ID}] = cloneFileTab(file)
					s.dirtyFiles[fileRef{id, file.ID}] = true
					s.scheduleLocked()
				}
			}
		}
	}
	s.loaded[id] = true
	return nil
}

// getWorktreeLocked returns the Worktree's active view, creating its blank
// view when no Chat is presented. Runtime writers change and save that view.
func (s *ChatViewStore) getWorktreeLocked(id string) (*c.ChatView, error) {
	if err := s.checkOwnerLocked(id); err != nil {
		return nil, err
	}
	if err := s.loadWorktreeLocked(id); err != nil {
		return nil, err
	}
	viewID := s.active[id]
	if viewID == "" || s.views[viewID] == nil {
		viewID = id
	}
	view := s.views[viewID]
	if view == nil {
		created, err := core.CreateBlankChatView(id)
		if err != nil {
			return nil, err
		}
		s.cacheLocked(created)
		view = created
	}
	if s.active[id] != viewID {
		s.setActiveLocked(id, viewID)
	}
	return s.hydrateLocked(view)
}

// presentedWithoutLocked returns the view a Worktree presents once leaving
// is gone, its blank new-chat view when leaving is presented now, without
// forgetting leaving yet.
func (s *ChatViewStore) presentedWithoutLocked(worktree, leaving string) (*c.ChatView, error) {
	current, err := s.getWorktreeLocked(worktree)
	if err != nil || current.ViewID != leaving {
		return current, err
	}
	blank := s.views[worktree]
	if blank == nil {
		if blank, err = core.CreateBlankChatView(worktree); err != nil {
			return nil, err
		}
		s.cacheLocked(blank)
	}
	return s.hydrateLocked(blank)
}

func (s *ChatViewStore) setActiveLocked(worktree, view string) {
	s.active[worktree] = view
	s.activeDirty[worktree] = true
	s.scheduleLocked()
}

// acceptFilesLocked takes the File Tabs of a view a writer changed as the
// Worktree's shared state. A draft an editor saved through UpdateFileDraft
// stays authoritative, and a view that holds the file without a draft, as
// one opened after a restart, does not erase another's.
func (s *ChatViewStore) acceptFilesLocked(session *c.ChatView) {
	for _, tab := range session.Tabs {
		file, ok := tab.(*c.FileTab)
		if !ok {
			continue
		}
		key := fileRef{session.WorktreeID, file.ID}
		next := cloneFileTab(file)
		if draft, accepted := s.fileDrafts[session.WorktreeID+":"+file.ID]; accepted {
			next.DirtyDraftContent, next.DiskBaseline = draft.content, draft.baseline
		} else if current := s.files[key]; next.DirtyDraftContent == nil && current != nil && current.DirtyDraftContent != nil {
			next.DirtyDraftContent, next.DiskBaseline = current.DirtyDraftContent, current.DiskBaseline
		}
		if current := s.files[key]; current != nil && sameSessionJSON(current, next) {
			continue
		}
		s.files[key] = next
		s.dirtyFiles[key] = true
	}
}

// fileTabLocked is a File Tab's shared state, or the view's own copy before
// the Worktree has any.
func (s *ChatViewStore) fileTabLocked(worktree string, file *c.FileTab) *c.FileTab {
	if shared := s.files[fileRef{worktree, file.ID}]; shared != nil {
		return cloneFileTab(shared)
	}
	return cloneFileTab(file)
}

// hydrateLocked returns a detached copy of a view whose File Tabs carry the
// Worktree's shared state, drafts included.
func (s *ChatViewStore) hydrateLocked(view *c.ChatView) (*c.ChatView, error) {
	next, err := cloneSession(view)
	if err != nil {
		return nil, err
	}
	next.SharedTabIDs = nil
	for i, tab := range next.Tabs {
		file, ok := tab.(*c.FileTab)
		if !ok {
			continue
		}
		next.Tabs[i] = s.fileTabLocked(view.WorktreeID, file)
		if s.shownElsewhereLocked(view.WorktreeID, view.ViewID, file.ID) {
			next.SharedTabIDs = append(next.SharedTabIDs, file.ID)
		}
	}
	return next, nil
}

// chatTerminal returns a Tab when it is a Terminal owned by the Chat whose view
// opened it. A command's output Terminal belongs to the Worktree instead.
func chatTerminal(item c.ViewTab) (*c.TerminalTab, bool) {
	tab, ok := item.(*c.TerminalTab)
	return tab, ok && !c.IsScriptRunTab(tab.ID)
}

// otherChatTerminalLocked reports whether a Tab is a Chat's Terminal that a
// view other than viewID holds.
func (s *ChatViewStore) otherChatTerminalLocked(item c.ViewTab, viewID string) bool {
	tab, ok := chatTerminal(item)
	return ok && s.terminalHeldElsewhereLocked(tab.ID, viewID)
}

// tabOwnerLocked names the view of a Worktree that holds a Tab, other than
// except; it is empty when none does.
func (s *ChatViewStore) tabOwnerLocked(worktree, tabID, except string) string {
	for _, id := range s.worktreeViews[worktree] {
		if view := s.views[id]; id != except && view != nil && core.HasViewTab(view, tabID) {
			return id
		}
	}
	return ""
}

// ShowsTab reports whether any of a Worktree's views holds a Tab.
func (s *ChatViewStore) ShowsTab(worktree, tabID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadWorktreeLocked(worktree); err != nil {
		return false, err
	}
	return s.tabOwnerLocked(worktree, tabID, "") != "", nil
}

// terminalViewLocked returns the one view that holds a Terminal Tab, other
// than except, whichever Worktree it belongs to; nil when none does. A view
// not loaded yet is found through storage.
func (s *ChatViewStore) terminalViewLocked(tabID, except string) (*c.ChatView, *c.TerminalTab, error) {
	find := func() (*c.ChatView, *c.TerminalTab) {
		for id, view := range s.views {
			if id == except {
				continue
			}
			for _, item := range view.Tabs {
				if tab, ok := item.(*c.TerminalTab); ok && tab.ID == tabID {
					return view, tab
				}
			}
		}
		return nil, nil
	}
	if view, tab := find(); view != nil {
		return view, tab, nil
	}
	worktree, err := s.storage.TerminalViewWorktree(tabID)
	if err != nil || worktree == "" || s.loaded[worktree] {
		return nil, nil, err
	}
	if err := s.loadWorktreeLocked(worktree); err != nil {
		return nil, nil, err
	}
	view, tab := find()
	return view, tab, nil
}

// TerminalTab returns a Terminal Tab by its ID and the Worktree it runs in,
// wherever a view shows it; nil when no view does.
func (s *ChatViewStore) TerminalTab(tabID string) (*c.TerminalTab, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	view, tab, err := s.terminalViewLocked(tabID, "")
	if err != nil || view == nil {
		return nil, "", err
	}
	copy := *tab
	copy.Panes = slices.Clone(tab.Panes)
	return &copy, tab.RunsIn(view.WorktreeID), nil
}

// TerminalTabView names the Worktree whose view holds a Terminal Tab, which is
// not always the one it runs in, or nothing when no view holds it.
func (s *ChatViewStore) TerminalTabView(tabID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	view, _, err := s.terminalViewLocked(tabID, "")
	if err != nil || view == nil {
		return "", err
	}
	return view.WorktreeID, nil
}

// UpdateTerminalView replaces the view that holds a Terminal Tab with change's
// result; it does nothing when no view holds it.
func (s *ChatViewStore) UpdateTerminalView(tabID string, change func(*c.ChatView) (*c.ChatView, error)) error {
	s.mu.Lock()
	view, _, err := s.terminalViewLocked(tabID, "")
	s.mu.Unlock()
	if err != nil || view == nil {
		return err
	}
	worktree, id := view.WorktreeID, view.ViewID
	return s.UpdateEachView(worktree, func(view *c.ChatView) (*c.ChatView, error) {
		if view.ViewID != id {
			return view, nil
		}
		return change(view)
	})
}

// shownElsewhereLocked reports whether another view of the Worktree shows a Tab.
func (s *ChatViewStore) shownElsewhereLocked(worktree, viewID, tabID string) bool {
	return s.tabOwnerLocked(worktree, tabID, viewID) != ""
}

// aggregateLocked merges every view's Tabs into the active view, for Runtime
// readers that ask what a Worktree holds. It is never saved.
func (s *ChatViewStore) aggregateLocked(id string) (*c.ChatView, error) {
	base, err := s.getWorktreeLocked(id)
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, tab := range base.Tabs {
		present[tab.TabIdentity().ID] = true
	}
	group := slices.IndexFunc(base.TabGroups, func(g c.ViewTabGroup) bool { return g.ID == base.FocusedGroupID })
	for _, viewID := range s.worktreeViews[id] {
		view := s.views[viewID]
		if view == nil || viewID == base.ViewID {
			continue
		}
		for _, tab := range view.Tabs {
			key := tab.TabIdentity().ID
			if present[key] {
				continue
			}
			present[key] = true
			if file, ok := tab.(*c.FileTab); ok {
				tab = s.fileTabLocked(id, file)
			}
			base.Tabs = append(base.Tabs, tab)
			g := &base.TabGroups[group]
			g.TabIDs = append(g.TabIDs, key)
			if g.ActiveTabID == nil {
				g.ActiveTabID = &g.TabIDs[0]
			}
			if base.ActiveTabID == nil {
				base.ActiveTabID = g.ActiveTabID
			}
		}
	}
	return cloneSession(base)
}

func (s *ChatViewStore) notifyLocked(worktree string) {
	if len(s.listeners) == 0 || slices.Contains(s.notifications, worktree) {
		return
	}
	s.notifications = append(s.notifications, worktree)
}

// GetWorktree returns every Tab the Worktree's views hold, laid out in its
// active view, for Runtime readers. Writers use GetActiveView.
func (s *ChatViewStore) GetWorktree(id string) (*c.ChatView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.aggregateLocked(id)
}

// GetActiveView returns the view the Worktree presents.
func (s *ChatViewStore) GetActiveView(id string) (*c.ChatView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getWorktreeLocked(id)
}

// viewsLocked returns a Worktree's views, loading them first.
func (s *ChatViewStore) viewsLocked(worktree string) ([]*c.ChatView, error) {
	if err := s.loadWorktreeLocked(worktree); err != nil {
		return nil, err
	}
	result := []*c.ChatView{}
	for _, id := range s.worktreeViews[worktree] {
		if view := s.views[id]; view != nil {
			result = append(result, view)
		}
	}
	return result, nil
}

// viewForThreadLocked finds the view that presents a Chat Thread.
func (s *ChatViewStore) viewForThreadLocked(worktree, thread string) (*c.ChatView, error) {
	views, err := s.viewsLocked(worktree)
	if err != nil {
		return nil, err
	}
	for _, view := range views {
		if readyChatTabForThread(view, thread) != nil {
			return view, nil
		}
	}
	return nil, nil
}

// newViewLocked starts a Chat's view with the Sidebar widths last chosen.
func (s *ChatViewStore) newViewLocked(worktree, viewID string) (*c.ChatView, error) {
	width := core.DefaultViewSidebarWidth
	if s.sidebarWidth.width != nil {
		width = *s.sidebarWidth.width
	}
	view, err := core.CreateChatView(worktree, viewID, width)
	if err != nil {
		return nil, err
	}
	view.Sidebar.ContentWidth = s.sidebarContentWidth.width
	return view, nil
}

// ActivateView presents one of a Worktree's views, or its blank new-chat view
// when viewID is the Worktree ID. The blank view takes over the right Sidebar
// of the view named by sidebarFrom, if any, except for the Tabs, which stay in
// the view that opened them.
func (s *ChatViewStore) ActivateView(worktree, viewID, sidebarFrom string) (*c.ChatView, error) {
	s.mu.Lock()
	result, err := func() (*c.ChatView, error) {
		if _, err := s.getWorktreeLocked(worktree); err != nil {
			return nil, err
		}
		view := s.views[viewID]
		if view == nil && viewID == worktree {
			created, err := core.CreateBlankChatView(worktree)
			if err != nil {
				return nil, err
			}
			s.cacheLocked(created)
			view = created
		}
		if view == nil || view.WorktreeID != worktree {
			return nil, &c.RuntimeError{Code: "CHAT_VIEW_NOT_FOUND", Message: "This Chat's view no longer exists."}
		}
		if from := s.views[sidebarFrom]; from != nil && from != view && from.WorktreeID == worktree && view.IsBlankView() {
			next, err := cloneSession(view)
			if err != nil {
				return nil, err
			}
			next.Sidebar.Visible, next.Sidebar.Width, next.Sidebar.ContentWidth = from.Sidebar.Visible, from.Sidebar.Width, from.Sidebar.ContentWidth
			if len(next.Sidebar.TabIDs) == 0 {
				next.Sidebar.OpenTools, next.Sidebar.ActiveTool = slices.Clone(from.Sidebar.OpenTools), from.Sidebar.ActiveTool
				next.Sidebar.ItemOrder = slices.Clone(from.Sidebar.ItemOrder)
			}
			if next, err = normalizeSession(next); err != nil {
				return nil, err
			}
			if _, err = s.updateLocked(next); err != nil {
				return nil, err
			}
			view = s.views[viewID]
		}
		return s.activateLocked(view)
	}()
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// OpenTerminalView presents the view a Terminal belongs to, with that Terminal
// active: the Chat that opened it, or an agent Terminal session's own view.
//
// created, when set, is a new agent Terminal session: its own view is created
// with it.
func (s *ChatViewStore) OpenTerminalView(worktree, tabID string, created *c.TerminalTab) (*c.ChatView, error) {
	s.mu.Lock()
	result, err := func() (*c.ChatView, error) {
		if _, err := s.getWorktreeLocked(worktree); err != nil {
			return nil, err
		}
		if stored := s.views[s.tabOwnerLocked(worktree, tabID, "")]; stored != nil {
			// The stored view keeps where its File Tabs sit, not their shared
			// state, which saving it again must not roll back.
			owner, err := s.hydrateLocked(stored)
			if err != nil {
				return nil, err
			}
			if owner.ActiveTabID == nil || *owner.ActiveTabID != tabID {
				next, err := core.ActivateViewTab(owner, tabID)
				if err != nil {
					return nil, err
				}
				s.putViewLocked(next)
				owner = next
			}
			return s.activateLocked(owner)
		}
		if created == nil {
			return nil, &c.RuntimeError{Code: "TERMINAL_SESSION_NOT_FOUND", Message: "The Terminal is no longer open."}
		}
		terminal := created
		if err := s.storage.CreateTerminalChat(worktree, terminal); err != nil {
			return nil, err
		}
		view, err := s.newViewLocked(worktree, c.TerminalViewID(tabID))
		if err != nil {
			return nil, err
		}
		if view, err = core.InsertViewTab(view, terminal, ""); err != nil {
			return nil, err
		}
		if view, err = normalizeSession(view); err != nil {
			return nil, err
		}
		s.putViewLocked(view)
		return s.activateLocked(view)
	}()
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// putViewLocked accepts a view Runtime created or replaced, queuing its write.
func (s *ChatViewStore) putViewLocked(view *c.ChatView) {
	s.acceptFilesLocked(view)
	s.cacheLocked(view)
	s.markDirtyLocked(view.ViewID)
	s.scheduleLocked()
	s.pruneFilesLocked(view.WorktreeID)
	s.notifyLocked(view.WorktreeID)
}

// activateLocked presents a view, which must already be cached.
func (s *ChatViewStore) activateLocked(view *c.ChatView) (*c.ChatView, error) {
	if s.active[view.WorktreeID] != view.ViewID {
		s.setActiveLocked(view.WorktreeID, view.ViewID)
		s.notifyLocked(view.WorktreeID)
	}
	return s.hydrateLocked(view)
}

// forgetViewsLocked drops views a Runtime transaction already deleted, and
// queues the deletion of views it did not. A Worktree whose active view is
// gone presents its blank view.
func (s *ChatViewStore) forgetViewsLocked(ids []string, persisted bool) {
	for _, id := range ids {
		view := s.views[id]
		if view == nil {
			continue
		}
		for _, item := range view.Tabs {
			// A command's output Terminal belongs to the Worktree; it only
			// leaves this view.
			if tab, ok := chatTerminal(item); ok {
				s.released = append(s.released, releasedTerminal{tab.RunsIn(view.WorktreeID), tab})
			}
		}
		delete(s.views, id)
		s.worktreeViews[view.WorktreeID] = removeSessionID(s.worktreeViews[view.WorktreeID], id)
		s.clearDirtyLocked(id)
		if !persisted {
			s.removed[id] = true
			s.scheduleLocked()
		}
		if s.active[view.WorktreeID] == id {
			s.setActiveLocked(view.WorktreeID, view.WorktreeID)
		}
		s.pruneFilesLocked(view.WorktreeID)
		s.notifyLocked(view.WorktreeID)
	}
}

func (s *ChatViewStore) listLocked() ([]*c.ChatView, error) {
	persisted, err := s.storage.ListAllChatViews()
	if err != nil {
		return nil, err
	}
	worktrees := []string{}
	for _, value := range persisted {
		if !slices.Contains(worktrees, value.WorktreeID) {
			worktrees = append(worktrees, value.WorktreeID)
		}
	}
	for id := range s.worktreeViews {
		if !slices.Contains(worktrees, id) {
			worktrees = append(worktrees, id)
		}
	}
	slices.Sort(worktrees)
	result := []*c.ChatView{}
	for _, id := range worktrees {
		if err := s.checkOwnerLocked(id); err != nil {
			continue
		}
		aggregate, err := s.aggregateLocked(id)
		if err != nil {
			return nil, err
		}
		result = append(result, aggregate)
	}
	return result, nil
}

// ListWorktrees returns each Worktree's merged Tabs, preferring accepted
// in-memory views over older durable snapshots.
func (s *ChatViewStore) ListWorktrees() ([]*c.ChatView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

// ListOpenChatThreadIDs lists the Threads some view presents.
func (s *ChatViewStore) ListOpenChatThreadIDs() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.listLocked()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, value := range values {
		for _, tab := range value.Tabs {
			if chat, ok := tab.(*c.ChatTab); ok && chat.Status == "ready" && !slices.Contains(ids, chat.ThreadID) {
				ids = append(ids, chat.ThreadID)
			}
		}
	}
	return ids, nil
}

// updateLocked accepts a view the desktop or a Runtime writer changed. A
// view deleted with its Chat cannot be recreated by a late write.
func (s *ChatViewStore) updateLocked(session *c.ChatView) (*c.ChatView, error) {
	if _, err := s.getWorktreeLocked(session.WorktreeID); err != nil {
		return nil, err
	}
	stored := s.views[session.ViewID]
	if stored == nil && !session.IsBlankView() {
		return nil, &c.RuntimeError{Code: "CHAT_VIEW_NOT_FOUND", Message: "This Chat's view no longer exists."}
	}
	if stored != nil && stored.WorktreeID != session.WorktreeID {
		return nil, &c.RuntimeError{Code: "CHAT_VIEW_NOT_FOUND", Message: "This view belongs to another Worktree."}
	}
	if session.IsBlankView() && session.Browser.ProfileScopeID != "" {
		for _, id := range s.worktreeViews[session.WorktreeID] {
			other := s.views[id]
			if other != nil && id != session.ViewID && other.Browser.ProfileScopeID == session.Browser.ProfileScopeID {
				return nil, &c.RuntimeError{Code: "CHAT_VIEW_NOT_FOUND", Message: "This new-chat view already became a Chat."}
			}
		}
	}
	if stored != nil && stored.Browser.ProfileScopeID != "" {
		session.Browser.ProfileScopeID = stored.Browser.ProfileScopeID
	}
	// A late write to a blank view that became its first Chat's view carries
	// that Chat's Terminals; the recreated page leaves them where they went.
	if stored == nil {
		for _, tab := range slices.Clone(session.Tabs) {
			if s.otherChatTerminalLocked(tab, session.ViewID) {
				next, err := core.RemoveViewTab(session, tab.TabIdentity().ID)
				if err != nil {
					return nil, err
				}
				session = next
			}
		}
	}
	// A Terminal belongs to the Chat that opened it; no other view may hold
	// it. A command's output Terminal belongs to the Worktree, so every view
	// may show it.
	for _, tab := range session.Tabs {
		if s.otherChatTerminalLocked(tab, session.ViewID) {
			return nil, &c.RuntimeError{Code: "TERMINAL_TAB_OWNED", Message: "This Terminal belongs to another Chat."}
		}
	}
	var previous *c.ChatView
	if stored != nil {
		var err error
		if previous, err = s.hydrateLocked(stored); err != nil {
			return nil, err
		}
	} else {
		previous = &c.ChatView{}
	}
	for _, old := range previous.Tabs {
		if terminal, ok := old.(*c.TerminalTab); ok {
			for _, next := range session.Tabs {
				candidate, ok := next.(*c.TerminalTab)
				if !ok || candidate.ID != terminal.ID {
					continue
				}
				for i := range candidate.Panes {
					for _, pane := range terminal.Panes {
						if candidate.Panes[i].ID == pane.ID && pane.ProviderInstanceID == nil {
							// An existing Shell pane cannot be relaunched by a stale snapshot.
							candidate.Panes[i].ProviderInstanceID = nil
							break
						}
					}
				}
				break
			}
			continue
		}
		chat, ok := old.(*c.ChatTab)
		if !ok || chat.Status != "ready" {
			continue
		}
		for _, next := range session.Tabs {
			if next.TabIdentity().ID != chat.ID {
				continue
			}
			candidate, ok := next.(*c.ChatTab)
			if !ok || candidate.Status != "ready" || candidate.ThreadID != chat.ThreadID || candidate.WorktreeID != chat.WorktreeID {
				return nil, &c.RuntimeError{Code: "CHAT_TAB_BINDING_IMMUTABLE", Message: "A Chat tab cannot be rebound to another Thread."}
			}
		}
	}
	s.acceptFilesLocked(session)
	s.cacheLocked(session)
	s.markDirtyLocked(session.ViewID)
	s.scheduleLocked()
	// A Terminal session's view exists to show that Terminal; without it the
	// Worktree returns to its new-chat page.
	if tab, ok := session.TerminalViewTab(); ok && !slices.ContainsFunc(session.Tabs, func(item c.ViewTab) bool {
		return item.TabIdentity().ID == tab
	}) {
		s.forgetViewsLocked([]string{session.ViewID}, false)
		// Resolving the Worktree first creates the blank view it opens on.
		presented, err := s.getWorktreeLocked(session.WorktreeID)
		if err != nil {
			return nil, err
		}
		s.persistViewRemovalLocked(session.WorktreeID, session.ViewID)
		return presented, nil
	}
	s.notifyLocked(session.WorktreeID)
	return s.hydrateLocked(session)
}

func (s *ChatViewStore) returnTerminalToShell(key terminalKey, provider string) error {
	s.mu.Lock()
	defer s.drainNotifications()
	defer s.mu.Unlock()
	holder, _, err := s.terminalViewLocked(key.tab, "")
	if err != nil || holder == nil {
		return err
	}
	changed := []*c.ChatView{}
	for _, view := range []*c.ChatView{holder} {
		next, err := cloneSession(view)
		if err != nil {
			return err
		}
		touched := false
		for _, item := range next.Tabs {
			tab, ok := item.(*c.TerminalTab)
			if !ok || tab.ID != key.tab {
				continue
			}
			for i, pane := range tab.Panes {
				if pane.ID == key.pane && pane.ProviderInstanceID != nil && *pane.ProviderInstanceID == provider {
					tab.Panes[i].ProviderInstanceID = nil
					touched = true
				}
			}
		}
		if touched {
			changed = append(changed, next)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	if err := s.storage.SaveChatViews(changed, nil, nil, nil); err != nil {
		return err
	}
	for _, next := range changed {
		s.cacheLocked(next)
		s.clearDirtyLocked(next.ViewID)
	}
	s.notifyLocked(holder.WorktreeID)
	return nil
}

// terminalHeldElsewhereLocked reports whether a view other than except holds
// a Terminal Tab; a storage failure counts as held, so the Tab is not taken.
func (s *ChatViewStore) terminalHeldElsewhereLocked(tabID, except string) bool {
	view, _, err := s.terminalViewLocked(tabID, except)
	return err != nil || view != nil
}

// UpdateWorktree accepts a complete view without permitting an existing Chat
// tab to switch its durable Thread or Worktree binding.
func (s *ChatViewStore) UpdateWorktree(input *c.ChatView) (*c.ChatView, error) {
	session, err := normalizeSession(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	result, err := s.updateLocked(session)
	if err == nil {
		s.pruneFilesLocked(session.WorktreeID)
	}
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// UpdateEachView rewrites every view of a Worktree, as when a Terminal is
// retired everywhere. change returns its input to leave a view unchanged.
func (s *ChatViewStore) UpdateEachView(worktree string, change func(*c.ChatView) (*c.ChatView, error)) error {
	s.mu.Lock()
	err := func() error {
		if _, err := s.getWorktreeLocked(worktree); err != nil {
			return err
		}
		views, err := s.viewsLocked(worktree)
		if err != nil {
			return err
		}
		for _, view := range views {
			current, err := s.hydrateLocked(view)
			if err != nil {
				return err
			}
			next, err := change(current)
			if err != nil {
				return err
			}
			if next == nil || next == current {
				continue
			}
			if next, err = normalizeSession(next); err != nil {
				return err
			}
			if _, err = s.updateLocked(next); err != nil {
				return err
			}
		}
		s.pruneFilesLocked(worktree)
		return nil
	}()
	s.mu.Unlock()
	s.drainNotifications()
	return err
}

// AdoptPersistedWorktree accepts an already-committed Runtime transaction and
// removes any older queued write for that view.
func (s *ChatViewStore) AdoptPersistedWorktree(input *c.ChatView) (*c.ChatView, error) {
	session, err := normalizeSession(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.acceptFilesLocked(session)
	s.cacheLocked(session)
	s.pruneFilesLocked(session.WorktreeID)
	s.clearDirtyLocked(session.ViewID)
	s.notifyLocked(session.WorktreeID)
	result, err := s.hydrateLocked(session)
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// OnWorktreeChanged names each Worktree whose accepted state or committed
// archive transaction changed; listeners read what they need. Listener
// reentry is supported and notifications remain ordered.
func (s *ChatViewStore) OnWorktreeChanged(fn func(worktreeID string)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextListener++
	id := s.nextListener
	s.listeners = append(s.listeners, sessionListener{id, fn})
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		s.listeners = slices.DeleteFunc(s.listeners, func(l sessionListener) bool { return l.id == id })
		s.mu.Unlock()
	}
}
func (s *ChatViewStore) drainNotifications() {
	s.releaseTerminals()
	s.mu.Lock()
	if s.notifying {
		s.mu.Unlock()
		return
	}
	s.notifying = true
	for len(s.notifications) > 0 {
		worktree := s.notifications[0]
		s.notifications = s.notifications[1:]
		listeners := slices.Clone(s.listeners)
		s.mu.Unlock()
		for _, listener := range listeners {
			s.mu.Lock()
			present := slices.ContainsFunc(s.listeners, func(l sessionListener) bool { return l.id == listener.id })
			s.mu.Unlock()
			if present {
				listener.fn(worktree)
			}
		}
		s.mu.Lock()
	}
	s.notifying = false
	s.mu.Unlock()
}
func (s *ChatViewStore) getApplicationLocked() (*c.ApplicationSession, error) {
	if s.application != nil {
		return s.application, nil
	}
	application, err := s.storage.GetApplicationSession()
	if err != nil {
		return nil, err
	}
	if application == nil {
		application = core.CreateApplicationSession()
	} else {
		application, err = cloneApplication(application)
		if err != nil {
			return nil, err
		}
	}
	s.application = application
	return application, nil
}

// GetApplication restores navigation without changing Worktree resource state.
func (s *ChatViewStore) GetApplication() (*c.ApplicationSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.getApplicationLocked()
	if err != nil {
		return nil, err
	}
	return cloneApplication(value)
}

// UpdateApplication validates navigation and coalesces its durable write.
func (s *ChatViewStore) UpdateApplication(input *c.ApplicationSession) (*c.ApplicationSession, error) {
	application, err := cloneApplication(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.application = application
	s.applicationDirty = true
	s.scheduleLocked()
	return cloneApplication(application)
}

// ForgetWorktrees must follow the caller's durable removal transaction. It drops
// queued views so a subsequent flush cannot recreate removed state, and flushes
// cleared selected navigation immediately.
func (s *ChatViewStore) ForgetWorktrees(ids []string, removedProjectID *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		for key, draft := range s.fileDrafts {
			if draft.worktree == id {
				delete(s.fileDrafts, key)
			}
		}
		// The Worktree's rows go with it; nothing is left to write.
		for key := range s.files {
			if key.worktree == id {
				delete(s.files, key)
				delete(s.dirtyFiles, key)
			}
		}
		for _, view := range s.worktreeViews[id] {
			delete(s.views, view)
			s.clearDirtyLocked(view)
		}
		delete(s.worktreeViews, id)
		delete(s.loaded, id)
		delete(s.active, id)
		delete(s.activeDirty, id)
	}
	app, err := s.getApplicationLocked()
	if err != nil {
		return err
	}
	if (app.CurrentWorktreeID != nil && slices.Contains(ids, *app.CurrentWorktreeID)) || (removedProjectID != nil && *removedProjectID != "" && app.CurrentProjectID != nil && *app.CurrentProjectID == *removedProjectID) {
		next := *app
		next.CurrentProjectID = nil
		next.CurrentWorktreeID = nil
		next.CurrentView = "standalone-chat"
		next.UpdatedAt = s.timestamp()
		s.application = &next
		s.applicationDirty = true
		s.scheduleLocked()
		return s.flushLocked()
	}
	return nil
}

// ListDirtyDrafts lists recoverable local File owners, including empty content,
// while excluding external read-only files and without transferring draft text.
// A file open in several views is listed once.
func (s *ChatViewStore) ListDirtyDrafts() ([]c.FileDraftRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.listLocked()
	if err != nil {
		return nil, err
	}
	result := []c.FileDraftRef{}
	for _, session := range values {
		for _, tab := range session.Tabs {
			file, ok := tab.(*c.FileTab)
			if !ok || file.Status != "ready" || file.ExternalPath != nil || file.DirtyDraftContent == nil {
				continue
			}
			ref := c.FileDraftRef{WorktreeID: session.WorktreeID, TabID: file.ID, Owner: "file", RelativePath: file.RelativePath}
			if file.DiskBaseline != nil {
				raw, err := json.Marshal(file.DiskBaseline)
				if err != nil {
					return nil, err
				}
				ref.DiskBaseline, err = c.ParseFileDiskBaseline(raw)
				if err != nil {
					return nil, err
				}
			}
			result = append(result, ref)
		}
	}
	return result, nil
}

// RemapGitRemote follows renamed remote refs in every view's Source Control
// preferences, preserving unrelated snapshot state.
func (s *ChatViewStore) RemapGitRemote(ids []string, changes []c.GitRefChange) error {
	for _, id := range ids {
		err := s.UpdateEachView(id, func(session *c.ChatView) (*c.ChatView, error) {
			preferences := core.RemapGitRemotePreferences(session.Sidebar.SourceControl, changes)
			if sameSessionJSON(preferences, session.Sidebar.SourceControl) {
				return session, nil
			}
			next, err := cloneSession(session)
			if err != nil {
				return nil, err
			}
			next.Sidebar.SourceControl = preferences
			next.UpdatedAt = s.timestamp()
			return next, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *ChatViewStore) scheduleLocked() {
	if s.trailing != nil {
		s.trailing.Stop()
	}
	s.trailingGeneration++
	generation := s.trailingGeneration
	s.trailing = s.clock.AfterFunc(time.Second, func() { s.timedFlush(false, generation) })
	if s.maximum == nil {
		s.maximumGeneration++
		generation := s.maximumGeneration
		s.maximum = s.clock.AfterFunc(5*time.Second, func() { s.timedFlush(true, generation) })
	}
}
func (s *ChatViewStore) clearTimersLocked() {
	if s.trailing != nil {
		s.trailing.Stop()
	}
	if s.maximum != nil {
		s.maximum.Stop()
	}
	s.trailing = nil
	s.maximum = nil
	s.trailingGeneration++
	s.maximumGeneration++
}
func (s *ChatViewStore) timedFlush(maximum bool, generation uint64) {
	s.mu.Lock()
	current := s.trailingGeneration
	if maximum {
		current = s.maximumGeneration
	}
	if generation != current {
		s.mu.Unlock()
		return
	}
	err := s.flushLocked()
	s.mu.Unlock()
	if err != nil {
		s.onError(err)
	}
}
func (s *ChatViewStore) flushLocked() error {
	s.clearTimersLocked()
	values := []*c.ChatView{}
	for _, id := range s.dirtyOrder {
		if value := s.views[id]; value != nil {
			copy, err := cloneSession(value)
			if err != nil {
				return err
			}
			values = append(values, copy)
		}
	}
	removed := []string{}
	for id := range s.removed {
		removed = append(removed, id)
	}
	slices.Sort(removed)
	active := map[string]string{}
	for worktree := range s.activeDirty {
		view := s.active[worktree]
		if view == "" {
			continue
		}
		active[worktree] = view
		// A Worktree records the view it opened on the view's row, so a view
		// opened before its first change is written with it.
		if value := s.views[view]; value != nil && !s.dirty[view] {
			copy, err := cloneSession(value)
			if err != nil {
				return err
			}
			values = append(values, copy)
		}
	}
	files := []worktreeFileWrite{}
	for key := range s.dirtyFiles {
		write := worktreeFileWrite{worktree: key.worktree, id: key.id}
		if file := s.files[key]; file != nil {
			write.tab = cloneFileTab(file)
		}
		files = append(files, write)
	}
	if len(values) > 0 || len(removed) > 0 || len(active) > 0 || len(files) > 0 {
		if err := s.storage.SaveChatViews(values, removed, active, files); err != nil {
			return err
		}
	}
	if s.applicationDirty && s.application != nil {
		copy, err := cloneApplication(s.application)
		if err != nil {
			return err
		}
		if err := s.storage.SaveApplicationSession(copy); err != nil {
			return err
		}
	}
	s.dirty = map[string]bool{}
	s.dirtyOrder = nil
	s.removed = map[string]bool{}
	s.activeDirty = map[string]bool{}
	s.dirtyFiles = map[fileRef]bool{}
	s.applicationDirty = false
	return nil
}

// persistViewRemovalLocked writes a removed view at once, together with the
// view its Worktree opens on in its place: a Chat list read right after the
// removal must not list it again, and a restart must not reopen the Worktree
// on another Chat's view. Everything else waits for the scheduled flush, which
// also retries this write if it fails.
func (s *ChatViewStore) persistViewRemovalLocked(worktree, removed string) {
	values := []*c.ChatView{}
	active := map[string]string{}
	if view := s.active[worktree]; s.activeDirty[worktree] && view != "" {
		// The Worktree records the view it opened on that view's row.
		if value := s.views[view]; value != nil {
			copy, err := cloneSession(value)
			if err != nil {
				return
			}
			values = append(values, copy)
		}
		active[worktree] = view
	}
	if err := s.storage.SaveChatViews(values, []string{removed}, active, nil); err != nil {
		return
	}
	delete(s.removed, removed)
	if len(active) > 0 {
		delete(s.activeDirty, worktree)
	}
}

// Flush persists pending snapshots; errors leave their dirty ownership intact.
func (s *ChatViewStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

// Close flushes before releasing listeners/indexes. A failed flush remains
// retryable and must prevent the application from reporting successful shutdown.
func (s *ChatViewStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushLocked(); err != nil {
		return err
	}
	s.listeners = nil
	s.notifications = nil
	return nil
}
