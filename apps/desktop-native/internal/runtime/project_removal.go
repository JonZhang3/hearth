package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectRemovalOwners supplies live ownership that SQLite cannot observe.
// Callers must provide the real terminal/script/navigation/file and SSH owners.
// Missing owners are never interpreted as an empty blocker list.
type ProjectRemovalOwners interface {
	Blockers(context.Context, []string) ([]string, error)
	RemoteBlockers(context.Context, c.ProjectHostBinding) ([]string, error)
	Unbind(context.Context, c.ProjectHostBinding) error
	CloseWorkspaceFiles(context.Context, []string) error
	ForgetNavigation([]string)
}

type ProjectRemoval struct {
	storage  *SQLiteStorage
	sessions *SessionSnapshotStore
	owners   ProjectRemovalOwners
	queue    *KeyedOperationQueue
}

func NewProjectRemoval(storage *SQLiteStorage, sessions *SessionSnapshotStore, owners ProjectRemovalOwners, queue *KeyedOperationQueue) *ProjectRemoval {
	if storage == nil || sessions == nil || owners == nil || queue == nil {
		panic("project removal requires all lifecycle owners")
	}
	return &ProjectRemoval{storage, sessions, owners, queue}
}
func (s *ProjectRemoval) inspect(ctx context.Context, id string, remote bool) (*c.ProjectRemoveInspection, []string, []c.ProjectHostBinding, error) {
	project, err := s.storage.GetProject(id)
	if err != nil {
		return nil, nil, nil, err
	}
	if project == nil {
		return nil, nil, nil, &c.RuntimeError{Code: "PROJECT_NOT_FOUND", Message: "The logical Project does not exist."}
	}
	projects, err := s.storage.ListProjects()
	if err != nil {
		return nil, nil, nil, err
	}
	ids := []string{}
	for _, p := range projects {
		if p.Project.ID == id {
			for _, w := range p.Workspaces {
				ids = append(ids, w.ID)
			}
		}
	}
	bindings, err := s.storage.ListProjectHostBindings(id)
	if err != nil {
		return nil, nil, nil, err
	}
	blockers, err := s.owners.Blockers(ctx, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	drafts, err := s.sessions.ListDirtyDrafts()
	if err != nil {
		return nil, nil, nil, err
	}
	for _, draft := range drafts {
		for _, workspaceID := range ids {
			if draft.WorkspaceID == workspaceID {
				blockers = append(blockers, "dirty-draft")
			}
		}
	}
	if remote {
		for _, binding := range bindings {
			if binding.Host.Kind == "ssh" {
				next, err := s.owners.RemoteBlockers(ctx, binding)
				if err != nil {
					return nil, nil, nil, err
				}
				blockers = append(blockers, next...)
			}
		}
	}
	seen := map[string]bool{}
	unique := []string{}
	for _, blocker := range blockers {
		if !seen[blocker] {
			seen[blocker] = true
			unique = append(unique, blocker)
		}
	}
	return &c.ProjectRemoveInspection{ProjectID: id, Blockers: unique}, ids, bindings, nil
}
func (s *ProjectRemoval) Handle(ctx context.Context, request c.Request) (any, error) {
	var input struct {
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if input.ProjectID == "" {
		return nil, errors.New("projectId is required")
	}
	local, err := s.storage.GetLocalProjectBinding(input.ProjectID)
	if err != nil {
		return nil, err
	}
	if request.Method == "project.remove.inspect" {
		inspection, _, _, err := s.inspect(ctx, input.ProjectID, local == nil)
		return inspection, err
	}
	if request.Method != "project.remove" {
		return nil, errors.New("unsupported project removal method")
	}
	return s.queue.Run(input.ProjectID, func() (any, error) {
		// Resolve binding ownership again after admission to the Project queue.
		local, err := s.storage.GetLocalProjectBinding(input.ProjectID)
		if err != nil {
			return nil, err
		}
		inspection, ids, bindings, err := s.inspect(ctx, input.ProjectID, local == nil)
		if err != nil {
			return nil, err
		}
		if local != nil {
			for _, binding := range bindings {
				if binding.Host.Kind == "ssh" {
					return nil, &c.RuntimeError{Code: "PROJECT_HOST_REMOVE_BLOCKED", Message: "Unbind the SSH repositories before removing this Project."}
				}
			}
		}
		if len(inspection.Blockers) > 0 {
			return nil, &c.RuntimeError{Code: "PROJECT_REMOVE_BLOCKED", Message: "Resolve the Project sessions and drafts before removing it.", Details: map[string]any{"blockers": inspection.Blockers}}
		}
		if local == nil {
			for _, binding := range bindings {
				if err := s.owners.Unbind(ctx, binding); err != nil {
					return nil, err
				}
			}
		}
		// Unbinding can change the Workspace projection; recheck live ownership.
		inspection, ids, _, err = s.inspect(ctx, input.ProjectID, false)
		if err != nil {
			return nil, err
		}
		if len(inspection.Blockers) > 0 {
			return nil, &c.RuntimeError{Code: "PROJECT_REMOVE_BLOCKED", Message: "Resolve the Project sessions and drafts before removing it.", Details: map[string]any{"blockers": inspection.Blockers}}
		}
		if err := s.owners.CloseWorkspaceFiles(ctx, ids); err != nil {
			return nil, err
		}
		if _, err := s.storage.DeleteProject(input.ProjectID); err != nil {
			return nil, err
		}
		if err := s.sessions.ForgetWorkspaces(ids, &input.ProjectID); err != nil {
			return nil, err
		}
		s.owners.ForgetNavigation(ids)
		return s.storage.ListProjects()
	})
}

// DeleteProject removes only application metadata. Repository files and worktrees
// remain on disk; the owning service must complete live-state checks beforehand.
func (s *SQLiteStorage) DeleteProject(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(context.Background(), "DELETE FROM projects WHERE id=?", id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
