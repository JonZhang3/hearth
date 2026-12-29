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

// RemoveWorktree repeats the ownership and safety inspection after admission
// to the Project mutation queue. Git itself performs the final clean check.
func (p *ProjectAdder) RemoveWorktree(ctx context.Context, input c.WorktreeRemoveInput, sessions *ChatViewStore, resources *WorktreeResources) (*c.WorktreeRemoveResult, error) {
	if input.DeleteBranch && !input.DeleteWorktree {
		return nil, sshPromptError("WORKTREE_REMOVE_BLOCKED", "Remove the worktree before deleting its branch.")
	}
	inspection, err := p.InspectWorktreeRemoval(ctx, input.WorktreeID, sessions, resources)
	if err != nil {
		return nil, err
	}
	if input.DeleteBranch && input.ExpectedBranch != nil &&
		(inspection.Branch == nil || *input.ExpectedBranch != *inspection.Branch) {
		return nil, sshPromptError("WORKTREE_REMOVE_BLOCKED", "The checked-out branch changed. Refresh the inspection before removing it.")
	}
	blockers := slices.DeleteFunc(slices.Clone(inspection.Blockers), func(x string) bool { return (x == "dirty-files" || x == "locked") && !input.DeleteWorktree })
	if len(blockers) > 0 {
		return nil, &c.RuntimeError{Code: "WORKTREE_REMOVE_BLOCKED", Message: "Resolve the Worktree state before removing it.", Details: map[string]any{"blockers": blockers}}
	}
	w, err := p.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	binding, err := p.storage.ResolveWorktreeBinding(w.ID)
	if err != nil {
		return nil, err
	}
	_, repository, err := p.localRepository(w.ProjectID, binding.ID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	records := p.inspect(ctx, repository.RootPath)
	recordIndex := slices.IndexFunc(records, func(entry projectWorktree) bool {
		return canonicalProjectPath(entry.path) == canonicalProjectPath(w.Path)
	})
	if input.DeleteBranch && recordIndex >= 0 {
		current := records[recordIndex].branch
		if (current == nil) != (inspection.Branch == nil) || current != nil && *current != *inspection.Branch {
			return nil, sshPromptError("WORKTREE_REMOVE_BLOCKED", "The checked-out branch changed. Refresh the inspection before removing it.")
		}
	}
	ids := []string{w.ID}
	// Hearth gives up its own lock either way: Git needs it gone to delete the
	// checkout, and a checkout left on disk is no longer Hearth's to guard.
	ownLock := recordIndex >= 0 && records[recordIndex].locked && !records[recordIndex].foreignLock()
	if ownLock && input.DeleteWorktree {
		if out, err := worktreeGit(ctx, repository.RootPath, "worktree", "unlock", "--", w.Path); err != nil {
			return nil, sshPromptError("WORKTREE_REMOVE_FAILED", strings.TrimSpace(out))
		}
	}
	if input.DeleteWorktree && recordIndex >= 0 {
		// A command still writing to the checkout would make Git fail midway.
		resources.ReleaseChats(ids)
		if out, err := worktreeGit(ctx, repository.RootPath, "worktree", "remove", "--", w.Path); err != nil {
			if ownLock {
				_, _ = worktreeGit(ctx, repository.RootPath, "worktree", "lock", "--reason", hearthWorktreeLock, "--", w.Path)
			}
			return nil, sshPromptError("WORKTREE_REMOVE_FAILED", strings.TrimSpace(out))
		}
	}
	if err := resources.CloseWorktreeFiles(ctx, ids); err != nil {
		return nil, err
	}
	if err := p.storage.removeLocalWorktree(ctx, *w, !input.DeleteWorktree); err != nil {
		return nil, err
	}
	if ownLock && !input.DeleteWorktree {
		_, _ = worktreeGit(ctx, repository.RootPath, "worktree", "unlock", "--", w.Path)
	}
	if err := sessions.ForgetWorktrees(ids, nil); err != nil {
		return nil, err
	}
	resources.ForgetNavigation(ids)
	result := &c.WorktreeRemoveResult{}
	if input.DeleteBranch && inspection.Branch != nil {
		if _, err = worktreeGit(ctx, repository.RootPath, "branch", "-D", "--", *inspection.Branch); err == nil {
			result.DeletedBranch = inspection.Branch
		} else {
			result.PreservedBranch = &c.WorktreePreservedBranch{BranchName: *inspection.Branch, Head: w.Head}
		}
	}
	result.Projects, err = p.storage.ListProjects()
	return result, err
}

func (s *SQLiteStorage) removeLocalWorktree(ctx context.Context, w c.Worktree, preserve bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		// A checkout kept on disk is only hidden: adding it again revives it.
		availability := "removed"
		if preserve {
			availability = "detached"
		}
		result, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET availability=? WHERE id=? AND project_id=? AND is_main_worktree=0 AND availability NOT IN ('removed','detached')`, availability, w.ID, w.ProjectID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.Join(sql.ErrNoRows, errors.New("Worktree no longer exists or is the main worktree"))
		}
		return nil
	})
}
