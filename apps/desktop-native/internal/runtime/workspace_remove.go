package runtime

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoveWorkspace repeats the ownership and safety inspection after admission
// to the Project mutation queue. Git itself performs the final clean check.
func (p *ProjectAdder) RemoveWorkspace(ctx context.Context, input c.WorkspaceRemoveInput, sessions *SessionSnapshotStore, resources *WorkspaceResources) (*c.WorkspaceRemoveResult, error) {
	if input.DeleteBranch && !input.DeleteWorktree {
		return nil, sshPromptError("WORKSPACE_REMOVE_BLOCKED", "Remove the worktree before deleting its branch.")
	}
	inspection, err := p.InspectWorkspaceRemoval(ctx, input.WorkspaceID, sessions, resources)
	if err != nil {
		return nil, err
	}
	if input.DeleteBranch && input.ExpectedBranch != nil &&
		(inspection.Branch == nil || *input.ExpectedBranch != *inspection.Branch) {
		return nil, sshPromptError("WORKSPACE_REMOVE_BLOCKED", "The checked-out branch changed. Refresh the inspection before removing it.")
	}
	blockers := slices.DeleteFunc(slices.Clone(inspection.Blockers), func(x string) bool { return x == "dirty-files" && !input.DeleteWorktree })
	if len(blockers) > 0 {
		return nil, &c.RuntimeError{Code: "WORKSPACE_REMOVE_BLOCKED", Message: "Resolve the Workspace state before removing it.", Details: map[string]any{"blockers": blockers}}
	}
	w, err := p.storage.GetWorkspace(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKSPACE_NOT_FOUND", "The Workspace does not exist.")
	}
	project, err := p.localGitWorkspaceProject(w.ProjectID, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	records := p.inspect(ctx, project.RootPath)
	recordIndex := slices.IndexFunc(records, func(entry projectWorktree) bool {
		return canonicalProjectPath(entry.path) == canonicalProjectPath(w.Path)
	})
	if input.DeleteBranch && recordIndex >= 0 {
		current := records[recordIndex].branch
		if (current == nil) != (inspection.Branch == nil) || current != nil && *current != *inspection.Branch {
			return nil, sshPromptError("WORKSPACE_REMOVE_BLOCKED", "The checked-out branch changed. Refresh the inspection before removing it.")
		}
	}
	ids := []string{w.ID}
	if input.DeleteWorktree && recordIndex >= 0 {
		if out, err := workspaceGit(ctx, project.RootPath, "worktree", "remove", "--", w.Path); err != nil {
			return nil, sshPromptError("WORKSPACE_REMOVE_FAILED", strings.TrimSpace(out))
		}
	}
	if err := resources.CloseWorkspaceFiles(ctx, ids); err != nil {
		return nil, err
	}
	if err := p.storage.removeLocalWorkspace(ctx, *w, !input.DeleteWorktree); err != nil {
		return nil, err
	}
	if err := sessions.ForgetWorkspaces(ids, nil); err != nil {
		return nil, err
	}
	resources.ForgetNavigation(ids)
	result := &c.WorkspaceRemoveResult{}
	if input.DeleteBranch && inspection.Branch != nil {
		if _, err = workspaceGit(ctx, project.RootPath, "branch", "-D", "--", *inspection.Branch); err == nil {
			result.DeletedBranch = inspection.Branch
		} else {
			result.PreservedBranch = &c.WorkspacePreservedBranch{BranchName: *inspection.Branch, Head: w.Head}
		}
	}
	result.Projects, err = p.storage.ListProjects()
	return result, err
}

func (s *SQLiteStorage) removeLocalWorkspace(ctx context.Context, w c.Workspace, preserve bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if preserve {
			if _, err := s.conn.ExecContext(ctx, `INSERT OR IGNORE INTO removed_local_workspaces(project_id,path) VALUES(?,?)`, w.ProjectID, w.Path); err != nil {
				return err
			}
		}
		result, err := s.conn.ExecContext(ctx, `DELETE FROM workspaces WHERE id=? AND project_id=? AND is_main_worktree=0`, w.ID, w.ProjectID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.Join(sql.ErrNoRows, errors.New("Workspace no longer exists or is the main worktree"))
		}
		return nil
	})
}
