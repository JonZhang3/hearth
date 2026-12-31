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

// A Terminal Tab's ID names it wherever a view shows it, so a retired
// Terminal is recorded by its ID alone.
func (t *RetiredTerminalTabs) Record(tabID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.keys == nil {
		t.keys = map[string]bool{}
	}
	t.keys[tabID] = true
}
func (t *RetiredTerminalTabs) Contains(tabID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.keys[tabID]
}
func (t *RetiredTerminalTabs) reconcileLocked(session *c.ChatView) (*c.ChatView, error) {
	result := session
	for _, item := range session.Tabs {
		identity := item.TabIdentity()
		if identity.Kind != "terminal" || !t.keys[identity.ID] {
			continue
		}
		next, err := core.RemoveViewTab(result, identity.ID)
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
// a tab that was retired between normalization and ChatViewStore update.
func (t *RetiredTerminalTabs) ReconcileAndCommit(session *c.ChatView, commit func(*c.ChatView) (*c.ChatView, error)) (*c.ChatView, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	reconciled, err := t.reconcileLocked(session)
	if err != nil {
		return nil, err
	}
	return commit(reconciled)
}

// Persist removes a retired Terminal from the view that holds it, whichever
// Worktree that view belongs to, under the same gate as renderer snapshot
// updates.
func (t *RetiredTerminalTabs) Persist(sessions *ChatViewStore, tabID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return sessions.UpdateTerminalView(tabID, t.reconcileLocked)
}

type ChatViewReconciler interface {
	ReconcileAndCommit(*c.ChatView, func(*c.ChatView) (*c.ChatView, error)) (*c.ChatView, error)
}

// SessionService preserves the original host order: validate the contract,
// reconcile retired Terminal resources, then accept the session snapshot.
type SessionService struct {
	sessions  *ChatViewStore
	terminals ChatViewReconciler
}

func NewSessionService(sessions *ChatViewStore, terminals ChatViewReconciler) *SessionService {
	if sessions == nil || terminals == nil {
		panic("session service requires snapshot and Terminal reconciliation owners")
	}
	return &SessionService{sessions: sessions, terminals: terminals}
}
func (s *SessionService) Handle(request c.Request) (any, error) {
	switch request.Method {
	case "chatView.browserAgentTab":
		input, err := decodeBrowserTabInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.browserAgentTab(input)
	case "fileDraft.update":
		input, err := c.ParseFileDraftUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.UpdateFileDraft(input)
	case "chatView.get":
		id, all, err := c.ParseChatViewGetAllInput(request.Params)
		if err != nil {
			return nil, err
		}
		if all {
			return s.sessions.GetWorktree(id)
		}
		return s.sessions.GetActiveView(id)
	case "chatView.simulatorDevice":
		input, err := c.ParseChatViewSimulatorDeviceInput(request.Params)
		if err != nil {
			return nil, err
		}
		if err = s.sessions.UpdateEachView(input.WorktreeID, func(view *c.ChatView) (*c.ChatView, error) {
			return withSimulatorDevice(view, input.TabID, input.DeviceID), nil
		}); err != nil {
			return nil, err
		}
		return s.sessions.GetActiveView(input.WorktreeID)
	case "chatView.activate":
		input, err := c.ParseChatViewActivateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.ActivateView(input.WorktreeID, input.ViewID, input.SidebarFrom)
	case "chatView.openTerminal":
		input, err := c.ParseTerminalChatCreateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.OpenTerminalView(input.WorktreeID, input.TabID, input.Tab)
	case "chatView.update":
		session, err := c.ParseChatViewUpdateInput(request.Params)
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
	case "fileDraft.listDirty":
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
func withSimulatorDevice(view *c.ChatView, tabID, device string) *c.ChatView {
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
