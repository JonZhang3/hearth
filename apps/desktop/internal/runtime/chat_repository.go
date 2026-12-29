package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// In a Worktree with a folder of its own, the other repositories of the Project are links
// to the user's checkouts until something is to change there; see worktree_folder.go. A
// Chat gets a checkout by asking for it, or with an edit that is allowed.

// prepareRepositoryTool is the tool an agent asks with.
const prepareRepositoryTool = "prepare_repository"

// preparedRepository answers that tool.
type preparedRepository struct {
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Note   string `json:"note"`
}

// prepareRepository gives the repository at path a checkout in the Chat's Worktree.
func (s *ChatService) prepareRepository(ctx context.Context, id, path string) (*preparedRepository, error) {
	thread, worktree, err := s.chatPlace(id)
	if err != nil {
		return nil, err
	}
	if thread.InteractionMode == "plan" {
		return nil, errors.New("This chat only plans for now, so nothing can change. Read the repository as it is and say in the plan what to do there")
	}
	if !worktree.Shared() {
		return nil, errors.New("Nothing to prepare: this chat works in the user's own folders or in an older worktree. Work in the folders as they are")
	}
	entries, err := s.storage.worktreeEntries(*worktree)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(worktree.Path, path)
	}
	at := slices.IndexFunc(entries, func(entry worktreeEntry) bool {
		return entry.path != "" && pathContains(entry.path, path) || pathContains(entry.folder.RootPath, path)
	})
	if at < 0 {
		return nil, errors.New("The project has no folder at this path")
	}
	if entries[at].folder.VCS != "git" {
		return nil, errors.New("This folder is not a Git repository, so it can't have a worktree. Change its files where they are")
	}
	checkout := entries[at].checkout
	note := "This repository already has its worktree."
	if checkout == nil {
		if checkout, err = s.isolateRepository(ctx, *thread, *worktree, entries[at].folder); err != nil {
			return nil, err
		}
		note = "Now a worktree of this repository, on a new branch. It can differ from what you read before, so read files again before you edit them. " +
			"It does not have what Git ignores or the user has not committed, such as installed dependencies and .env files."
	}
	prepared := &preparedRepository{Path: checkout.Path, Note: note}
	if checkout.Branch != nil {
		prepared.Branch = *checkout.Branch
	}
	return prepared, nil
}

// chatPlace reads a Chat and the Worktree it runs in.
func (s *ChatService) chatPlace(id string) (*c.ChatThread, *c.Worktree, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	thread, err := s.storage.chatThreadLocked(id)
	if err != nil {
		return nil, nil, err
	}
	worktree, err := s.storage.getWorktreeLocked(thread.WorktreeID)
	if err == nil && worktree == nil {
		err = errors.New("The worktree of this chat is unavailable")
	}
	return thread, worktree, err
}

// isolateRepository gives a repository a checkout in the Worktree that a Chat runs in, or
// returns the one that another Chat got there meanwhile.
func (s *ChatService) isolateRepository(ctx context.Context, thread c.ChatThread, worktree c.Worktree, folder c.ProjectHostBinding) (*c.Worktree, error) {
	if s.worktrees == nil {
		return nil, errors.New("Worktrees can't have more repositories on this host")
	}
	base, err := s.parentCommit(ctx, thread, worktree, folder)
	if err != nil {
		return nil, err
	}
	checkout, err := s.worktrees.queue.Run(worktree.ProjectID, func() (any, error) {
		checkout, _, err := s.worktrees.projects.isolateFolder(ctx, worktree.ID, folder.ID, base)
		return checkout, err
	})
	if err != nil {
		return nil, err
	}
	s.publishProjects()
	return checkout.(*c.Worktree), s.refreshTurnCheckouts(ctx, worktree.ID)
}

// parentCommit is where the repository stands for the Chat that a child with a Worktree of
// its own works for, or empty for any other Chat.
func (s *ChatService) parentCommit(ctx context.Context, thread c.ChatThread, worktree c.Worktree, folder c.ProjectHostBinding) (string, error) {
	if thread.ParentThreadID == nil {
		return "", nil
	}
	_, from, err := s.chatPlace(*thread.ParentThreadID)
	if err != nil || from.ID == worktree.ID || from.ProjectID != worktree.ProjectID {
		return "", err
	}
	path, err := s.storage.repositoryIn(*from, folder.ID)
	if err != nil {
		return "", err
	}
	head, err := worktreeGit(ctx, path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", nil // Without a commit there is nothing to start from, which is reported then.
	}
	return strings.TrimSpace(head), nil
}

// refreshTurnCheckouts tells the running turns in a Worktree which checkouts it has now.
func (s *ChatService) refreshTurnCheckouts(ctx context.Context, worktree string) error {
	checkouts, err := s.storage.otherCheckouts(ctx, worktree)
	if err != nil {
		return err
	}
	s.mu.Lock()
	var running []*chatExecution
	for _, execution := range s.live {
		if execution.worktreeID == worktree {
			running = append(running, execution)
		}
	}
	s.mu.Unlock()
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	for _, execution := range running {
		execution.turnCheckouts = checkouts
	}
	return nil
}

// linkedRepositories finds the repositories that files at paths, which can be relative to
// the Chat's checkout, would change through a link in its Worktree.
func (s *ChatService) linkedRepositories(worktree c.Worktree, paths []string) ([]c.ProjectHostBinding, error) {
	if !worktree.Shared() || len(paths) == 0 {
		return nil, nil
	}
	entries, err := s.storage.worktreeEntries(worktree)
	if err != nil {
		return nil, err
	}
	var folders []c.ProjectHostBinding
	for _, entry := range entries {
		if entry.original() && entry.path != "" && slices.ContainsFunc(paths, func(path string) bool {
			if !filepath.IsAbs(path) {
				path = filepath.Join(worktree.Path, path)
			}
			return pathContains(entry.path, path)
		}) {
			folders = append(folders, entry.folder)
		}
	}
	return folders, nil
}

// isolateEdited gives the repositories behind links that an edit of paths would change
// their checkouts, so that the edit ends there. It tells whether there were any.
func (s *ChatService) isolateEdited(ctx context.Context, id string, paths ...string) (bool, error) {
	thread, worktree, err := s.chatPlace(id)
	if err != nil {
		return false, err
	}
	folders, err := s.linkedRepositories(*worktree, paths)
	if err != nil {
		return false, err
	}
	for _, folder := range folders {
		if _, err := s.isolateRepository(ctx, *thread, *worktree, folder); err != nil {
			return false, err
		}
	}
	return len(folders) > 0, nil
}
