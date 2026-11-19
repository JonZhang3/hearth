package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"sync"
)

// RetiredTerminalTabs is the original Terminal manager's lifetime tombstone set.
// Record is called only after confirmed tab termination; it is never cleared by
// a stale Renderer session update. Terminal admission must also consult Contains.
type RetiredTerminalTabs struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (t *RetiredTerminalTabs) Record(workspaceID, tabID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.keys == nil {
		t.keys = map[string]bool{}
	}
	t.keys[workspaceID+"\x00"+tabID] = true
}
func (t *RetiredTerminalTabs) Contains(workspaceID, tabID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.keys[workspaceID+"\x00"+tabID]
}
func (t *RetiredTerminalTabs) ReconcileWorkspace(session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reconcileLocked(session)
}
func (t *RetiredTerminalTabs) reconcileLocked(session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	result := session
	for _, tab := range session.Tabs {
		identity := tab.TabIdentity()
		if identity.Kind != "terminal" || !t.keys[session.WorkspaceID+"\x00"+identity.ID] {
			continue
		}
		next, err := core.RemoveWorkspaceTabFromSession(result, identity.ID)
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
func (t *RetiredTerminalTabs) ReconcileAndCommit(session *c.WorkspaceSession, commit func(*c.WorkspaceSession) (*c.WorkspaceSession, error)) (*c.WorkspaceSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	reconciled, err := t.reconcileLocked(session)
	if err != nil {
		return nil, err
	}
	return commit(reconciled)
}

// PersistWorkspace removes retired tabs from the latest saved workspace under
// the same gate as renderer snapshot updates.
func (t *RetiredTerminalTabs) PersistWorkspace(sessions *SessionSnapshotStore, workspace string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	session, err := sessions.GetWorkspace(workspace)
	if err != nil {
		return err
	}
	reconciled, err := t.reconcileLocked(session)
	if err != nil || reconciled == session {
		return err
	}
	_, err = sessions.UpdateWorkspace(reconciled)
	return err
}

type WorkspaceSessionReconciler interface {
	ReconcileAndCommit(*c.WorkspaceSession, func(*c.WorkspaceSession) (*c.WorkspaceSession, error)) (*c.WorkspaceSession, error)
}

// SessionService preserves the original host order: validate the contract,
// reconcile retired Terminal resources, then accept the session snapshot.
type SessionService struct {
	sessions  *SessionSnapshotStore
	terminals WorkspaceSessionReconciler
}

func NewSessionService(sessions *SessionSnapshotStore, terminals WorkspaceSessionReconciler) *SessionService {
	if sessions == nil || terminals == nil {
		panic("session service requires snapshot and Terminal reconciliation owners")
	}
	return &SessionService{sessions: sessions, terminals: terminals}
}
func (s *SessionService) Handle(request c.Request) (any, error) {
	switch request.Method {
	case "workspaceSession.updateFileDraft":
		input, err := c.ParseFileDraftUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.UpdateFileDraft(input)
	case "workspaceSession.get":
		id, err := c.ParseWorkspaceSessionGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.sessions.GetWorkspace(id)
	case "workspaceSession.update":
		session, err := c.ParseWorkspaceSessionUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.terminals.ReconcileAndCommit(session, s.sessions.UpdateWorkspace)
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
	case "workspaceSession.listDirtyDrafts":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return s.sessions.ListDirtyDrafts()
	default:
		return nil, errors.New("unsupported session method")
	}
}
