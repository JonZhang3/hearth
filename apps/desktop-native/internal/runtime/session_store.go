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

// SessionStorage is the original snapshot persistence boundary. Workspace batch
// writes must be transactional, including pruning closed empty Chat threads.
// Implementations return validated snapshots and must not call back into the store.
type SessionStorage interface {
	GetWorkspaceSession(string) (*c.WorkspaceSession, error)
	ListWorkspaceSessions() ([]*c.WorkspaceSession, error)
	SaveWorkspaceSessions([]*c.WorkspaceSession) error
	GetApplicationSession() (*c.ApplicationSession, error)
	SaveApplicationSession(*c.ApplicationSession) error
}

type ownedSessionStorage interface {
	SessionStorage
	GetWorkspace(string) (*c.Workspace, error)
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
	fn func(*c.WorkspaceSession)
}

// SessionSnapshotStore owns recoverable state. Operations and synchronous storage
// commits serialize under mu, so a queued flush cannot overwrite a newer accepted
// snapshot. Callers and listeners receive detached copies rather than mutable cache
// references. Notifications drain in acceptance order outside mu, allowing reentry.
type SessionSnapshotStore struct {
	fileDrafts                            map[string]fileDraftState
	mu                                    sync.Mutex
	storage                               SessionStorage
	workspaceOwner                        ownedSessionStorage
	clock                                 sessionClock
	onError                               func(error)
	workspaces                            map[string]*c.WorkspaceSession
	workspaceOrder                        []string
	dirty                                 map[string]bool
	dirtyOrder                            []string
	application                           *c.ApplicationSession
	applicationDirty                      bool
	chatIndex                             map[string][]string
	chatOrder                             []string
	trailing, maximum                     sessionTimer
	trailingGeneration, maximumGeneration uint64
	listeners                             []sessionListener
	nextListener                          uint64
	notifications                         []*c.WorkspaceSession
	notifying                             bool
}

// NewSessionSnapshotStore requires a supervisor error sink so a failed timed
// flush cannot be mistaken for durability. Explicit Flush and Close return errors;
// failed writes remain dirty for retry in both paths.
func NewSessionSnapshotStore(storage SessionStorage, onError func(error)) (*SessionSnapshotStore, error) {
	if storage == nil || onError == nil {
		return nil, fmt.Errorf("session storage and persistence error handler are required")
	}
	return newSessionSnapshotStore(storage, onError, realSessionClock{}), nil
}

// NewOwnedSessionSnapshotStore binds production snapshots to registered Workspaces.
// A late desktop write cannot recreate a session after its Workspace was removed.
func NewOwnedSessionSnapshotStore(storage ownedSessionStorage, onError func(error)) (*SessionSnapshotStore, error) {
	store, err := NewSessionSnapshotStore(storage, onError)
	if err != nil {
		return nil, err
	}
	store.workspaceOwner = storage
	return store, nil
}
func newSessionSnapshotStore(storage SessionStorage, onError func(error), clock sessionClock) *SessionSnapshotStore {
	return &SessionSnapshotStore{storage: storage, onError: onError, clock: clock, workspaces: map[string]*c.WorkspaceSession{}, dirty: map[string]bool{}}
}
func cloneSession(s *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return c.ParseWorkspaceSession(raw)
}
func normalizeSession(s *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return core.NormalizeWorkspaceSession(raw)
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
func (s *SessionSnapshotStore) timestamp() string {
	return s.clock.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}
func (s *SessionSnapshotStore) cacheLocked(session *c.WorkspaceSession) {
	if _, exists := s.workspaces[session.WorkspaceID]; !exists {
		s.workspaceOrder = append(s.workspaceOrder, session.WorkspaceID)
	}
	s.workspaces[session.WorkspaceID] = session
	s.indexLocked(session)
}
func (s *SessionSnapshotStore) markDirtyLocked(id string) {
	if !s.dirty[id] {
		s.dirtyOrder = append(s.dirtyOrder, id)
	}
	s.dirty[id] = true
}

// commitPersistedLocked adopts a session that a Runtime transaction already
// wrote, so the queued snapshot cannot overwrite it, and notifies observers.
func (s *SessionSnapshotStore) commitPersistedLocked(session *c.WorkspaceSession) {
	s.cacheLocked(session)
	s.clearDirtyLocked(session.WorkspaceID)
	s.notifications = append(s.notifications, session)
}

func (s *SessionSnapshotStore) clearDirtyLocked(id string) {
	delete(s.dirty, id)
	s.dirtyOrder = removeSessionID(s.dirtyOrder, id)
}
func (s *SessionSnapshotStore) getWorkspaceLocked(id string) (*c.WorkspaceSession, error) {
	if s.workspaceOwner != nil {
		workspace, err := s.workspaceOwner.GetWorkspace(id)
		if err != nil {
			return nil, err
		}
		if workspace == nil {
			return nil, &c.RuntimeError{Code: "WORKSPACE_NOT_FOUND", Message: "The Workspace does not exist."}
		}
	}
	if cached := s.workspaces[id]; cached != nil {
		return cached, nil
	}
	persisted, err := s.storage.GetWorkspaceSession(id)
	if err != nil {
		return nil, err
	}
	var session *c.WorkspaceSession
	if persisted == nil {
		session, err = core.CreateWorkspaceSession(id)
	} else {
		session, err = normalizeSession(persisted)
	}
	if err != nil {
		return nil, err
	}
	// RuntimeStorage owns the lookup key, as in the original implementation.
	if _, exists := s.workspaces[id]; !exists {
		s.workspaceOrder = append(s.workspaceOrder, id)
	}
	s.workspaces[id] = session
	s.indexLocked(session)
	if persisted != nil && !sameSessionJSON(persisted, session) {
		s.markDirtyLocked(id)
		s.scheduleLocked()
	}
	return session, nil
}

// GetWorkspace restores once, scheduling a write only when recovery changes data.
func (s *SessionSnapshotStore) GetWorkspace(id string) (*c.WorkspaceSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.getWorkspaceLocked(id)
	if err != nil {
		return nil, err
	}
	return cloneSession(session)
}
func (s *SessionSnapshotStore) listLocked() ([]*c.WorkspaceSession, error) {
	persisted, err := s.storage.ListWorkspaceSessions()
	if err != nil {
		return nil, err
	}
	result := []*c.WorkspaceSession{}
	positions := map[string]int{}
	put := func(value *c.WorkspaceSession) {
		if i, exists := positions[value.WorkspaceID]; exists {
			result[i] = value
		} else {
			positions[value.WorkspaceID] = len(result)
			result = append(result, value)
		}
	}
	for _, value := range persisted {
		normalized, err := normalizeSession(value)
		if err != nil {
			return nil, err
		}
		put(normalized)
	}
	for _, id := range s.workspaceOrder {
		put(s.workspaces[id])
	}
	return result, nil
}

// ListWorkspaces prefers accepted in-memory state over older durable snapshots.
func (s *SessionSnapshotStore) ListWorkspaces() ([]*c.WorkspaceSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.listLocked()
	if err != nil {
		return nil, err
	}
	result := make([]*c.WorkspaceSession, 0, len(values))
	for _, value := range values {
		copy, err := cloneSession(value)
		if err != nil {
			return nil, err
		}
		result = append(result, copy)
	}
	return result, nil
}
func (s *SessionSnapshotStore) indexLocked(session *c.WorkspaceSession) {
	if s.chatIndex == nil {
		return
	}
	ids := []string{}
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.Status == "ready" && !slices.Contains(ids, chat.ThreadID) {
			ids = append(ids, chat.ThreadID)
		}
	}
	if len(ids) == 0 {
		delete(s.chatIndex, session.WorkspaceID)
		s.chatOrder = removeSessionID(s.chatOrder, session.WorkspaceID)
		return
	}
	if _, exists := s.chatIndex[session.WorkspaceID]; !exists {
		s.chatOrder = append(s.chatOrder, session.WorkspaceID)
	}
	s.chatIndex[session.WorkspaceID] = ids
}

// ListOpenChatThreadIDs maintains the original lazy index used by session cleanup.
func (s *SessionSnapshotStore) ListOpenChatThreadIDs() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chatIndex == nil {
		values, err := s.listLocked()
		if err != nil {
			return nil, err
		}
		s.chatIndex = map[string][]string{}
		s.chatOrder = nil
		for _, value := range values {
			s.indexLocked(value)
		}
	}
	ids := []string{}
	for _, workspace := range s.chatOrder {
		for _, id := range s.chatIndex[workspace] {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}
func (s *SessionSnapshotStore) updateLocked(session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	previous, err := s.getWorkspaceLocked(session.WorkspaceID)
	if err != nil {
		return nil, err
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
			if !ok || candidate.Status != "ready" || candidate.ThreadID != chat.ThreadID || candidate.WorkspaceID != chat.WorkspaceID {
				return nil, &c.RuntimeError{Code: "CHAT_TAB_BINDING_IMMUTABLE", Message: "A Chat tab cannot be rebound to another Thread."}
			}
		}
	}
	s.cacheLocked(session)
	s.markDirtyLocked(session.WorkspaceID)
	s.scheduleLocked()
	s.notifications = append(s.notifications, session)
	return cloneSession(session)
}

func (s *SessionSnapshotStore) returnTerminalToShell(key nativeTerminalKey, provider string) error {
	s.mu.Lock()
	defer s.drainNotifications()
	defer s.mu.Unlock()
	current, err := s.getWorkspaceLocked(key.workspace)
	if err != nil {
		return err
	}
	next, err := cloneSession(current)
	if err != nil {
		return err
	}
	for _, item := range next.Tabs {
		tab, ok := item.(*c.TerminalTab)
		if !ok || tab.ID != key.tab {
			continue
		}
		for i, pane := range tab.Panes {
			if pane.ID != key.pane || pane.ProviderInstanceID == nil || *pane.ProviderInstanceID != provider {
				continue
			}
			tab.Panes[i].ProviderInstanceID = nil
			if err := s.storage.SaveWorkspaceSessions([]*c.WorkspaceSession{next}); err != nil {
				return err
			}
			s.cacheLocked(next)
			s.clearDirtyLocked(key.workspace)
			s.notifications = append(s.notifications, next)
			return nil
		}
	}
	return nil
}

// UpdateWorkspace accepts a complete normalized snapshot without permitting an
// existing Chat tab to switch its durable Thread or Workspace binding.
func (s *SessionSnapshotStore) UpdateWorkspace(input *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	session, err := normalizeSession(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.overlayFileDraftsLocked(session)
	result, err := s.updateLocked(session)
	if err == nil {
		s.pruneFileDraftsLocked(session)
	}
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// AdoptPersistedWorkspace accepts an already-committed Runtime transaction and
// removes any older queued write for that Workspace.
func (s *SessionSnapshotStore) AdoptPersistedWorkspace(input *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	session, err := normalizeSession(input)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.overlayFileDraftsLocked(session)
	s.cacheLocked(session)
	s.pruneFileDraftsLocked(session)
	s.clearDirtyLocked(session.WorkspaceID)
	s.notifications = append(s.notifications, session)
	result, err := cloneSession(session)
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// OnWorkspaceChanged observes accepted state and committed archive transactions.
// Listener reentry is supported; notifications remain ordered and independently owned.
func (s *SessionSnapshotStore) OnWorkspaceChanged(fn func(*c.WorkspaceSession)) func() {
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
func (s *SessionSnapshotStore) drainNotifications() {
	s.mu.Lock()
	if s.notifying {
		s.mu.Unlock()
		return
	}
	s.notifying = true
	for len(s.notifications) > 0 {
		value := s.notifications[0]
		s.notifications = s.notifications[1:]
		listeners := slices.Clone(s.listeners)
		s.mu.Unlock()
		for _, listener := range listeners {
			s.mu.Lock()
			present := slices.ContainsFunc(s.listeners, func(l sessionListener) bool { return l.id == listener.id })
			s.mu.Unlock()
			if !present {
				continue
			}
			copy, err := cloneSession(value)
			if err != nil {
				s.onError(err)
				continue
			}
			listener.fn(copy)
		}
		s.mu.Lock()
	}
	s.notifying = false
	s.mu.Unlock()
}
func (s *SessionSnapshotStore) getApplicationLocked() (*c.ApplicationSession, error) {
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

// GetApplication restores navigation without changing Workspace resource state.
func (s *SessionSnapshotStore) GetApplication() (*c.ApplicationSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.getApplicationLocked()
	if err != nil {
		return nil, err
	}
	return cloneApplication(value)
}

// UpdateApplication validates navigation and coalesces its durable write.
func (s *SessionSnapshotStore) UpdateApplication(input *c.ApplicationSession) (*c.ApplicationSession, error) {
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

// ForgetWorkspaces must follow the caller's durable removal transaction. It drops
// queued snapshots so a subsequent flush cannot recreate removed state, and flushes
// cleared selected navigation immediately, matching the original removal workflow.
func (s *SessionSnapshotStore) ForgetWorkspaces(ids []string, removedProjectID *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		for key, draft := range s.fileDrafts {
			if draft.workspace == id {
				delete(s.fileDrafts, key)
			}
		}
		delete(s.workspaces, id)
		s.workspaceOrder = removeSessionID(s.workspaceOrder, id)
		delete(s.chatIndex, id)
		s.chatOrder = removeSessionID(s.chatOrder, id)
		s.clearDirtyLocked(id)
	}
	app, err := s.getApplicationLocked()
	if err != nil {
		return err
	}
	if (app.CurrentWorkspaceID != nil && slices.Contains(ids, *app.CurrentWorkspaceID)) || (removedProjectID != nil && *removedProjectID != "" && app.CurrentProjectID != nil && *app.CurrentProjectID == *removedProjectID) {
		next := *app
		next.CurrentProjectID = nil
		next.CurrentWorkspaceID = nil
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
func (s *SessionSnapshotStore) ListDirtyDrafts() ([]c.WorkspaceDirtyDraftRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.listLocked()
	if err != nil {
		return nil, err
	}
	result := []c.WorkspaceDirtyDraftRef{}
	for _, session := range values {
		for _, tab := range session.Tabs {
			file, ok := tab.(*c.FileTab)
			if !ok || file.Status != "ready" || file.ExternalPath != nil || file.DirtyDraftContent == nil {
				continue
			}
			ref := c.WorkspaceDirtyDraftRef{WorkspaceID: session.WorkspaceID, TabID: file.ID, Owner: "file", RelativePath: file.RelativePath}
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

// RemapGitRemote preserves unrelated snapshot state through remote ref changes.
func (s *SessionSnapshotStore) RemapGitRemote(ids []string, changes []c.GitRefChange) error {
	s.mu.Lock()
	err := func() error {
		for _, id := range ids {
			session, err := s.getWorkspaceLocked(id)
			if err != nil {
				return err
			}
			preferences := core.RemapGitRemotePreferences(session.Sidebar.SourceControl, changes)
			if sameSessionJSON(preferences, session.Sidebar.SourceControl) {
				continue
			}
			next, err := cloneSession(session)
			if err != nil {
				return err
			}
			next.Sidebar.SourceControl = preferences
			next.UpdatedAt = s.timestamp()
			next, err = normalizeSession(next)
			if err != nil {
				return err
			}
			if _, err = s.updateLocked(next); err != nil {
				return err
			}
		}
		return nil
	}()
	s.mu.Unlock()
	s.drainNotifications()
	return err
}
func (s *SessionSnapshotStore) scheduleLocked() {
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
func (s *SessionSnapshotStore) clearTimersLocked() {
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
func (s *SessionSnapshotStore) timedFlush(maximum bool, generation uint64) {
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
func (s *SessionSnapshotStore) flushLocked() error {
	s.clearTimersLocked()
	values := []*c.WorkspaceSession{}
	for _, id := range s.dirtyOrder {
		if value := s.workspaces[id]; value != nil {
			copy, err := cloneSession(value)
			if err != nil {
				return err
			}
			values = append(values, copy)
		}
	}
	if len(values) > 0 {
		if err := s.storage.SaveWorkspaceSessions(values); err != nil {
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
	s.applicationDirty = false
	return nil
}

// Flush persists pending snapshots; errors leave their dirty ownership intact.
func (s *SessionSnapshotStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

// Close flushes before releasing listeners/indexes. A failed flush remains
// retryable and must prevent the application from reporting successful shutdown.
func (s *SessionSnapshotStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushLocked(); err != nil {
		return err
	}
	s.listeners = nil
	s.notifications = nil
	s.chatIndex = nil
	s.chatOrder = nil
	return nil
}
