package runtime

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
	checkouts, err := p.storage.WorktreeCheckouts(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	ids := make([]string, len(checkouts))
	for i, checkout := range checkouts {
		ids[i] = checkout.ID
	}
	if input.DeleteWorktree {
		// A command still writing to a checkout would make Git fail midway, and Windows
		// keeps a folder that anyone watches.
		if err := resources.CloseWorktreeFiles(ctx, ids); err != nil {
			return nil, err
		}
	}
	result := &c.WorktreeRemoveResult{}
	// The Worktree's own checkout goes last: without it, nothing would show the others.
	for _, checkout := range slices.Backward(checkouts) {
		if err := p.removeCheckout(ctx, checkout, input, resources, result); err != nil {
			return nil, err
		}
	}
	if input.DeleteWorktree && checkouts[0].Shared() {
		removeWorktreeFolder(filepath.Dir(checkouts[0].Path))
	}
	if err := sessions.ForgetWorktrees(ids, nil); err != nil {
		return nil, err
	}
	resources.ForgetNavigation(ids)
	result.Projects, err = p.storage.ListProjects()
	return result, err
}

// removeCheckout takes one repository's checkout out of Hearth and, if asked, off the
// disk with its branch. What became of the branch goes into result.
func (p *ProjectAdder) removeCheckout(ctx context.Context, w c.Worktree, input c.WorktreeRemoveInput, resources *WorktreeResources, result *c.WorktreeRemoveResult) error {
	binding, err := p.storage.ResolveWorktreeBinding(w.ID)
	if err != nil {
		return err
	}
	_, repository, err := p.localRepository(w.ProjectID, binding.ID)
	if err != nil {
		return err
	}
	records := p.inspect(ctx, repository.RootPath)
	recordIndex := slices.IndexFunc(records, func(entry projectWorktree) bool {
		return canonicalProjectPath(entry.path) == canonicalProjectPath(w.Path)
	})
	branch := w.Branch
	if recordIndex >= 0 {
		branch = records[recordIndex].branch
	}
	if input.DeleteBranch && w.ID == input.WorktreeID && input.ExpectedBranch != nil && (branch == nil || *branch != *input.ExpectedBranch) {
		return sshPromptError("WORKTREE_REMOVE_BLOCKED", "The checked-out branch changed. Refresh the inspection before removing it.")
	}
	// Hearth gives up its own lock either way: Git needs it gone to delete the
	// checkout, and a checkout left on disk is no longer Hearth's to guard.
	ownLock := recordIndex >= 0 && records[recordIndex].locked && !records[recordIndex].foreignLock()
	if ownLock && input.DeleteWorktree {
		if _, err := worktreeGit(ctx, repository.RootPath, "worktree", "unlock", "--", w.Path); err != nil {
			return sshPromptError("WORKTREE_REMOVE_FAILED", strings.TrimSpace(err.Error()))
		}
	}
	if input.DeleteWorktree {
		if recordIndex >= 0 {
			_, err = worktreeGit(ctx, repository.RootPath, "worktree", "remove", "--", w.Path)
		}
		// Git forgets a checkout even if some program keeps its folders from being
		// deleted, so what an earlier attempt left has no record.
		if (err != nil || recordIndex < 0) && holdsOnlyFolders(w.Path) {
			err = removeEmptyFolders(ctx, w.Path)
		}
		if err != nil {
			if ownLock {
				_, _ = worktreeGit(ctx, repository.RootPath, "worktree", "lock", "--reason", hearthWorktreeLock, "--", w.Path)
			}
			return sshPromptError("WORKTREE_REMOVE_FAILED", strings.TrimSpace(err.Error()))
		}
	}
	if err := resources.CloseWorktreeFiles(ctx, []string{w.ID}); err != nil {
		return err
	}
	if err := p.storage.removeLocalWorktree(ctx, w, !input.DeleteWorktree); err != nil {
		return err
	}
	if ownLock && !input.DeleteWorktree {
		_, _ = worktreeGit(ctx, repository.RootPath, "worktree", "unlock", "--", w.Path)
	}
	if input.DeleteBranch && branch != nil {
		if _, err := worktreeGit(ctx, repository.RootPath, "branch", "-D", "--", *branch); err == nil {
			result.DeletedBranch = branch
		} else {
			result.PreservedBranch = &c.WorktreePreservedBranch{BranchName: *branch, Head: w.Head}
		}
	}
	return nil
}

// emptyFoldersLimit is how long a program may hold on to a folder being deleted. On
// Windows a virus scanner or a Git command that is about to end does so for a moment.
const emptyFoldersLimit = 3 * time.Second

// holdsOnlyFolders tells whether path is a folder without a single file or link in it.
func holdsOnlyFolders(path string) bool {
	return filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			err = fs.ErrExist
		}
		return err
	}) == nil
}

// removeEmptyFolders deletes a folder that holds only folders. Anything that appears in
// it meanwhile stays.
func removeEmptyFolders(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, emptyFoldersLimit)
	defer cancel()
	for {
		var folders []string
		err := filepath.WalkDir(path, func(folder string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				folders = append(folders, folder)
			}
			return err
		})
		for _, folder := range slices.Backward(folders) {
			err = errors.Join(err, os.Remove(folder))
		}
		if _, gone := os.Lstat(path); errors.Is(gone, fs.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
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
