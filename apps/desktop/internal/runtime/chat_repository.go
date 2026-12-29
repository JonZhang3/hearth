package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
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
	// The user may have chosen another mode for the next turn meanwhile.
	running, err := runningChatConfiguration(*thread)
	if err != nil {
		return nil, err
	}
	if running.InteractionMode == "plan" {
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
		return &preparedRepository{Path: entries[at].path, Note: "This folder is not a Git repository, so it can't have a worktree. Change its files where they are."}, nil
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
	base, err := s.parentCommit(ctx, thread, worktree, folder)
	if err != nil {
		return nil, err
	}
	return s.addRepository(ctx, worktree, folder.ID, base)
}

// AddRepository gives a repository a checkout in a Worktree because the user asks for it.
func (s *ChatService) AddRepository(ctx context.Context, input c.WorktreeRepositoryInput) (*c.Worktree, error) {
	worktree, err := s.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	return s.addRepository(ctx, *worktree, input.BindingID, input.BaseRef)
}

// addRepository gives a repository a checkout that starts at base, and tells the turns that
// run in the Worktree about it.
func (s *ChatService) addRepository(ctx context.Context, worktree c.Worktree, folder, base string) (*c.Worktree, error) {
	if s.worktrees == nil {
		return nil, errors.New("Worktrees can't have more repositories on this host")
	}
	checkout, err := s.worktrees.queue.Run(worktree.ProjectID, func() (any, error) {
		checkout, _, err := s.worktrees.projects.isolateFolder(ctx, worktree.ID, folder, base)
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

// requestedEdits are the files that a tool call would change which the Provider asks to
// allow, as far as it names them. A Provider can ask with the path that a link leads to,
// so the one in the call counts as well.
func (e *chatExecution) requestedEdits(request map[string]any) []string {
	e.projectionMu.Lock()
	defer e.projectionMu.Unlock()
	item := chatProviderString(request, "itemId")
	paths := e.changedPathsLocked(item)
	if activity := e.activities[item]; activity != nil && activity.Tool != nil {
		if slices.Contains(readingActions, activity.Tool.Action) {
			return nil
		}
		if target := chatProviderString(activity.Payload, "target"); activity.Tool.Action == "edit" && target != "" {
			paths = append(paths, target)
		}
	}
	if path := chatProviderString(request, "path"); path != "" {
		paths = append(paths, strings.Split(path, "\n")...)
	}
	return paths
}

// changedPathsLocked are the files that a file change of Codex names.
func (e *chatExecution) changedPathsLocked(item string) (paths []string) {
	activity := e.activities[item]
	if activity == nil {
		return nil
	}
	for _, change := range historyRows(activity.Payload["changes"]) {
		if path := chatProviderString(accountObject(change), "path"); path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

// allowCodexEdit answers a file change that Codex only asks about as its sandbox sees the
// user's own repository behind a link. With a checkout in the place of the link, the change
// is one that needs no question. handled is false for any other event.
func (s *ChatService) allowCodexEdit(ctx context.Context, execution *chatExecution, session *codex.Session, thread c.ChatThread, event codex.Message) (handled bool, err error) {
	var request struct {
		TurnID string `json:"turnId"`
		ItemID string `json:"itemId"`
		Action struct {
			Type  string   `json:"type"`
			Files []string `json:"files"`
		} `json:"action"`
	}
	if event.Method != "item/fileChange/requestApproval" && event.Method != "item/autoApprovalReview/started" || thread.InteractionMode == "plan" {
		return false, nil
	}
	if err := json.Unmarshal(event.Params, &request); err != nil {
		return false, err
	}
	if event.Method == "item/autoApprovalReview/started" {
		// Codex decides by itself, but the change must not end in the original.
		if request.Action.Type == "applyPatch" {
			_, err = s.isolateEdited(ctx, thread.ID, request.Action.Files...)
		}
		return false, err
	}
	execution.projectionMu.Lock()
	paths := execution.changedPathsLocked(request.ItemID)
	execution.projectionMu.Unlock()
	places, err := s.storage.agentPlaces(thread.WorktreeID, execution.turnRoot)
	if err != nil || places.root == "" || slices.ContainsFunc(paths, func(path string) bool { return !pathContains(places.root, path) }) {
		return false, err
	}
	if isolated, err := s.isolateEdited(ctx, thread.ID, paths...); err != nil || !isolated {
		return false, err
	}
	_, err = session.DecideApproval(ctx, string(event.ID), request.TurnID, "accept")
	return err == nil, err
}
