package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"slices"
	"sync"
)

// RetiredTerminalTabs is the original Terminal manager's lifetime tombstone set.
// Record is called only after confirmed tab termination; it is never cleared by
// a stale Renderer session update. Terminal admission must also consult Contains.
type RetiredTerminalTabs struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (t *RetiredTerminalTabs) Record(worktreeID, tabID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.keys == nil {
		t.keys = map[string]bool{}
	}
	t.keys[worktreeID+"\x00"+tabID] = true
}
func (t *RetiredTerminalTabs) Contains(worktreeID, tabID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.keys[worktreeID+"\x00"+tabID]
}
func (t *RetiredTerminalTabs) ReconcileWorktree(session *c.WorktreeSession) (*c.WorktreeSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reconcileLocked(session)
}
func (t *RetiredTerminalTabs) reconcileLocked(session *c.WorktreeSession) (*c.WorktreeSession, error) {
	result := session
	for _, tab := range session.Tabs {
		identity := tab.TabIdentity()
		if identity.Kind != "terminal" || !t.keys[session.WorktreeID+"\x00"+identity.ID] {
			continue
		}
		next, err := core.RemoveWorktreeTabFromSession(result, identity.ID)
		if err != nil {
			return nil, err
		}
		if next != nil {
			result = next
		}
	}
	return result, nil
}

// ReconcileAndCommit serializes a stale snapshot against retirement. Holding the
// ownership gate through commit prevents concurrent RPC dispatch from accepting
// a tab that was retired between normalization and SessionSnapshotStore update.
func (t *RetiredTerminalTabs) ReconcileAndCommit(session *c.WorktreeSession, commit func(*c.WorktreeSession) (*c.WorktreeSession, error)) (*c.WorktreeSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	reconciled, err := t.reconcileLocked(session)
	if err != nil {
		return nil, err
	}
	return commit(reconciled)
}

// PersistWorktree removes retired tabs from the latest saved worktree under
// the same gate as renderer snapshot updates.
func (t *RetiredTerminalTabs) PersistWorktree(sessions *SessionSnapshotStore, worktree string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	// A Terminal shared by several Chats is retired from each of their views.
	return sessions.UpdateEachView(worktree, t.reconcileLocked)
}

type WorktreeSessionReconciler interface {
	ReconcileAndCommit(*c.WorktreeSession, func(*c.WorktreeSession) (*c.WorktreeSession, error)) (*c.WorktreeSession, error)
}

// SessionService preserves the original host order: validate the contract,
// reconcile retired Terminal resources, then accept the session snapshot.
type SessionService struct {
	sessions  *SessionSnapshotStore
	terminals WorktreeSessionReconciler
}

func NewSessionService(sessions *SessionSnapshotStore, terminals WorktreeSessionReconciler) *SessionService {
	if sessions == nil || terminals == nil {
		panic("session service requires snapshot and Terminal reconciliation owners")
	}
	return &SessionService{sessions: sessions, terminals: terminals}
}
func (s *SessionService) Handle(request c.Request) (any, error) {
	switch request.Method {
	case "worktreeSession.browserAgentTab":
		input, err := decodeBrowserTabInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.browserAgentTab(input)
	case "worktreeSession.updateFileDraft":
		input, err := c.ParseFileDraftUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.UpdateFileDraft(input)
	case "worktreeSession.get":
		id, all, err := c.ParseWorktreeSessionGetAllInput(request.Params)
		if err != nil {
			return nil, err
		}
		if all {
			return s.sessions.GetWorktree(id)
		}
		return s.sessions.GetActiveView(id)
	case "worktreeSession.simulatorDevice":
		input, err := c.ParseWorktreeSimulatorDeviceInput(request.Params)
		if err != nil {
			return nil, err
		}
		if err = s.sessions.UpdateEachView(input.WorktreeID, func(view *c.WorktreeSession) (*c.WorktreeSession, error) {
			return withSimulatorDevice(view, input.TabID, input.DeviceID), nil
		}); err != nil {
			return nil, err
		}
		return s.sessions.GetActiveView(input.WorktreeID)
	case "worktreeSession.activate":
		input, err := c.ParseWorktreeViewActivateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.ActivateView(input.WorktreeID, input.ViewID)
	case "worktreeSession.openTerminal":
		input, err := c.ParseWorktreeTerminalViewInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.OpenTerminalView(input.WorktreeID, input.TabID, input.Tab)
	case "worktreeSession.update":
		session, err := c.ParseWorktreeSessionUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.terminals.ReconcileAndCommit(session, s.sessions.UpdateWorktree)
	case "applicationSession.get":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return s.sessions.GetApplication()
	case "applicationSession.update":
		session, err := c.ParseApplicationSessionUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.UpdateApplication(session)
	case "worktreeSession.listDirtyDrafts":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return s.sessions.ListDirtyDrafts()
	default:
		return nil, errors.New("unsupported session method")
	}
}

// withSimulatorDevice returns view with the Simulator tab's device replaced, or
// view itself when it does not hold the tab or already names the device.
func withSimulatorDevice(view *c.WorktreeSession, tabID, device string) *c.WorktreeSession {
	for i, item := range view.Tabs {
		tab, ok := item.(*c.SimulatorTab)
		if !ok || tab.ID != tabID {
			continue
		}
		if tab.DeviceID == device {
			return view
		}
		next, saved := *view, *tab
		saved.DeviceID = device
		next.Tabs = slices.Clone(view.Tabs)
		next.Tabs[i] = &saved
		return &next
	}
	return view
}
