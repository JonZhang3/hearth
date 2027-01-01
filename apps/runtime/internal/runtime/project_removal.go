package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectRemovalOwners supplies live ownership that SQLite cannot observe.
// Callers must provide the real terminal/script/navigation/file and SSH owners.
// Missing owners are never interpreted as an empty blocker list.
type ProjectRemovalOwners interface {
	Blockers(context.Context, []string) ([]string, error)
	RemoteBlockers(context.Context, c.ProjectHostBinding) ([]string, error)
	Unbind(context.Context, c.ProjectHostBinding) error
	CloseWorktreeFiles(context.Context, []string) error
	ForgetNavigation([]string)
}

type ProjectRemoval struct {
	storage  *SQLiteStorage
	sessions *ChatViewStore
	owners   ProjectRemovalOwners
	queue    *KeyedOperationQueue
	// resources ends what runs in the Project once the person agrees. Without
	// it, as on an SSH host, running Terminals block the removal.
	resources *ChatResources
}

// AttachResources lets removal stop what still runs in the Project.
func (s *ProjectRemoval) AttachResources(resources *ChatResources) { s.resources = resources }

func NewProjectRemoval(storage *SQLiteStorage, sessions *ChatViewStore, owners ProjectRemovalOwners, queue *KeyedOperationQueue) *ProjectRemoval {
	if storage == nil || sessions == nil || owners == nil || queue == nil {
		panic("project removal requires all lifecycle owners")
	}
	return &ProjectRemoval{storage: storage, sessions: sessions, owners: owners, queue: queue}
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
			for _, w := range p.Worktrees {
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
		for _, worktreeID := range ids {
			if draft.WorktreeID == worktreeID {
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
		// Stop lists the running work the person agreed to end.
		Stop []string `json:"stop"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if input.ProjectID == "" {
		return nil, errors.New("projectId is required")
	}
	if input.ProjectID == c.StandaloneProjectID {
		return nil, &c.RuntimeError{Code: "PROJECT_NOT_FOUND", Message: "The logical Project does not exist."}
	}
	local, err := s.storage.GetLocalProjectBinding(input.ProjectID)
	if err != nil {
		return nil, err
	}
	if request.Method == "project.remove.inspect" {
		inspection, ids, _, err := s.inspect(ctx, input.ProjectID, local == nil)
		if err != nil || s.resources == nil {
			return inspection, err
		}
		if inspection.Running, err = s.resources.running(ctx, ids); err != nil {
			return nil, err
		}
		if local != nil || len(inspection.Running) > 0 {
			inspection.Blockers = slices.DeleteFunc(inspection.Blockers, func(blocker string) bool { return blocker == "running-terminal" })
		}
		return inspection, nil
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
		inspection, worktrees, bindings, err := s.inspect(ctx, input.ProjectID, local == nil)
		if err != nil {
			return nil, err
		}
		// Nothing is stopped for a removal that something else refuses.
		if local != nil {
			for _, binding := range bindings {
				if binding.Host.Kind == "ssh" {
					return nil, &c.RuntimeError{Code: "PROJECT_HOST_REMOVE_BLOCKED", Message: "Unbind the SSH repositories before removing this Project."}
				}
			}
		}
		if s.resources != nil && !slices.ContainsFunc(inspection.Blockers, func(blocker string) bool { return blocker != "running-terminal" }) {
			running, err := s.resources.running(ctx, worktrees)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(running, func(item c.ProjectRunning) bool { return !slices.Contains(input.Stop, item.ID) }) {
				return nil, &c.RuntimeError{Code: "PROJECT_REMOVE_RUNNING", Message: "Something else started running in this Project."}
			}
			if err := s.resources.stop(ctx, worktrees, running); err != nil {
				return nil, err
			}
			if inspection, _, bindings, err = s.inspect(ctx, input.ProjectID, local == nil); err != nil {
				return nil, err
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
		// Unbinding can change the Worktree projection; recheck live ownership.
		inspection, ids, _, err := s.inspect(ctx, input.ProjectID, false)
		if err != nil {
			return nil, err
		}
		if len(inspection.Blockers) > 0 {
			return nil, &c.RuntimeError{Code: "PROJECT_REMOVE_BLOCKED", Message: "Resolve the Project sessions and drafts before removing it.", Details: map[string]any{"blockers": inspection.Blockers}}
		}
		if err := s.owners.CloseWorktreeFiles(ctx, ids); err != nil {
			return nil, err
		}
		if _, err := s.storage.DeleteProject(input.ProjectID); err != nil {
			return nil, err
		}
		if err := s.sessions.ForgetWorktrees(ids, &input.ProjectID); err != nil {
			return nil, err
		}
		s.owners.ForgetNavigation(ids)
		return s.storage.ListProjects()
	})
}

// DeleteProject hides a Project from Hearth. Repository files, Worktrees and
// Chats stay so adding the same directory again restores them; the owning
// service must complete live-state checks beforehand.
func (s *SQLiteStorage) DeleteProject(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := false
	err := s.transaction(func() error {
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		result, err := s.conn.ExecContext(context.Background(), "UPDATE projects SET removed_at=? WHERE id=? AND removed_at IS NULL", now, id)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 0 {
			return err
		}
		removed = true
		// An SSH-only Project has no binding left after unbinding: its Chats
		// live on the host and a later add creates a fresh projection, so the
		// row has nothing to restore.
		var bound bool
		if err = s.conn.QueryRowContext(context.Background(), "SELECT EXISTS(SELECT 1 FROM project_host_bindings WHERE project_id=?)", id).Scan(&bound); err != nil {
			return err
		}
		if !bound {
			_, err = s.conn.ExecContext(context.Background(), "DELETE FROM projects WHERE id=?", id)
			return err
		}
		// Sidebar placement is presentation; a restored Project joins the end.
		if _, err = s.conn.ExecContext(context.Background(), "DELETE FROM sidebar_pins WHERE kind='project' AND target_id=?", id); err != nil {
			return err
		}
		_, err = s.conn.ExecContext(context.Background(), "DELETE FROM sidebar_project_order WHERE id=?", id)
		return err
	})
	return removed, err
}
