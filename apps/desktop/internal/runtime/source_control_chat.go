package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// switchForChat puts a Worktree on the branch an unsent Chat starts in, or the
// one a person picks for the Worktree itself, which names no Chat. It changes
// every file the other Chats see, so none of them may be working, and
// it leaves the Worktree as it was unless the branch takes all that is there.
func (s *SourceControlService) switchForChat(ctx context.Context, dir string, in c.SourceControlRequest) error {
	local, create, err := chatBranch(ctx, dir, in.Branch)
	if err != nil {
		return err
	}
	head, _ := sourceGit(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	if head = strings.TrimSpace(head); head == "refs/heads/"+local {
		return nil
	}
	release, err := s.files.storage.holdChats(ctx, in.WorktreeID, in.ThreadID)
	if err != nil {
		return err
	}
	defer release()
	if sourceOperation(ctx, dir) != "none" {
		return sshPromptError("GIT_SWITCH_OPERATION", "Finish the active Git operation before switching branches.")
	}
	if commit, err := sourceCommit(ctx, dir, "HEAD"); err == nil {
		if head == "" {
			stranded, err := sourceGit(ctx, dir, "rev-list", "--max-count=1", commit, "--not", "--branches", "--tags", "--remotes")
			if err != nil {
				return err
			}
			if strings.TrimSpace(stranded) != "" {
				return sshPromptError("GIT_SWITCH_DETACHED", "Commits here are on no branch.")
			}
		}
		// What Git does not track stays, so only a tracked file can go.
		tracked, err := treePaths(ctx, dir, commit, in.Paths)
		if err != nil {
			return err
		}
		named := slices.DeleteFunc(slices.Clone(in.Paths), func(path string) bool { return !slices.Contains(tracked, path) })
		// A local branch can be behind the remote one it was chosen by.
		target := "refs/heads/" + local
		if create {
			target = in.Branch
		}
		if err := requireWorktreePaths(ctx, dir, target, named); err != nil {
			return err
		}
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	args := []string{"switch", "--no-overwrite-ignore", "--no-guess", local}
	if create {
		args = []string{"switch", "--no-overwrite-ignore", "-c", local, "--track", in.Branch}
	}
	_, err = sourceGit(ctx, dir, args...)
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), "would be overwritten by checkout"), strings.Contains(err.Error(), "would lose untracked files"):
		return errors.Join(sshPromptError("GIT_SWITCH_CONFLICT", "Uncommitted changes here conflict with the branch."), err)
	case strings.Contains(err.Error(), "already used by worktree"), strings.Contains(err.Error(), "already checked out at"):
		return errors.Join(sshPromptError("GIT_BRANCH_OCCUPIED", "The branch is checked out in another Worktree."), err)
	}
	return err
}

// chatBranch names the local branch for ref. A remote branch is worked on in
// a local one of the same name, created when there is none yet.
func chatBranch(ctx context.Context, dir, ref string) (local string, create bool, err error) {
	if !sourceRef(ref) {
		return "", false, errors.New("Invalid Git branch")
	}
	if _, err := sourceGit(ctx, dir, "show-ref", "--verify", "--quiet", ref); err != nil {
		return "", false, errors.Join(sshPromptError("GIT_BRANCH_MISSING", "The branch no longer exists."), err)
	}
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return name, false, nil
	}
	name, ok := strings.CutPrefix(ref, "refs/remotes/")
	if !ok {
		return "", false, errors.New("Invalid Git branch")
	}
	remotes, err := sourceGit(ctx, dir, "remote")
	if err != nil {
		return "", false, err
	}
	owner := ""
	for remote := range strings.Lines(remotes) {
		if remote = strings.TrimSpace(remote); len(remote) > len(owner) && strings.HasPrefix(name, remote+"/") {
			owner = remote
		}
	}
	local = strings.TrimPrefix(name, owner+"/")
	if owner == "" || local == "HEAD" {
		return "", false, errors.New("Select a remote tracking branch")
	}
	if _, err := sourceGit(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+local); err != nil {
		return local, true, ctx.Err()
	}
	upstream, err := sourceGit(ctx, dir, "for-each-ref", "--format=%(upstream)", "refs/heads/"+local)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(upstream) != ref {
		return "", false, sshPromptError("GIT_TRACKING_BRANCH_NAME_EXISTS", "A local branch with this name already exists.")
	}
	return local, false, nil
}

// checkChatPaths refuses a Worktree that lacks one of the paths a draft names.
func checkChatPaths(ctx context.Context, root *os.Root, paths []string) (any, error) {
	for _, path := range paths {
		if _, err := root.Lstat(filepath.FromSlash(path)); errors.Is(err, os.ErrNotExist) {
			return nil, &c.RuntimeError{Code: "CHAT_WORKTREE_PATH_MISSING", Message: "The Worktree does not have " + path + ".", Details: map[string]any{"path": path}}
		} else if err != nil {
			return nil, err
		}
	}
	status, err := readSourceStatus(ctx, root.Name())
	return c.SourceControlMutation{Status: status, StatusUnavailable: err != nil}, nil
}

// chatsHeld refuses to start a Chat while the branch of its Worktree is being
// switched. done closes once it is.
type chatsHeld struct {
	error
	done <-chan struct{}
}

func (e *chatsHeld) Unwrap() error { return e.error }

// holdChats keeps every Chat that can change a Worktree from starting until release:
// its own ones and, for a folder of a Project, those in the Project's other folders. It
// fails when one other than except, side chats included, is at work.
func (s *SQLiteStorage) holdChats(ctx context.Context, worktree, except string) (release func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	places, err := s.sharedCheckoutsLocked(ctx, worktree)
	if err != nil {
		return nil, err
	}
	for _, place := range places {
		if s.held[place] != nil {
			return nil, sshPromptError("GIT_SWITCH_RUNNING", "The branch of this Worktree is being switched.")
		}
	}
	shared, err := json.Marshal(places)
	if err != nil {
		return nil, err
	}
	resending, err := json.Marshal(slices.AppendSeq([]string{}, maps.Keys(s.resending)))
	if err != nil {
		return nil, err
	}
	var running bool
	if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_threads t WHERE t.thread_id<>? AND
		(json_extract(t.snapshot_json,'$.status')='running' OR t.thread_id IN (SELECT value FROM json_each(?)))
		AND `+chatSQL(chatThreadWorktreeID, "t")+` IN (SELECT value FROM json_each(?)))`,
		except, string(resending), string(shared)).Scan(&running); err != nil {
		return nil, err
	}
	if running {
		return nil, sshPromptError("GIT_SWITCH_CHAT_RUNNING", "Another Chat that can change this Worktree is working.")
	}
	done := make(chan struct{})
	if s.held == nil {
		s.held = map[string]chan struct{}{}
	}
	for _, place := range places {
		s.held[place] = done
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, place := range places {
			delete(s.held, place)
		}
		close(done)
	}, nil
}

// sharedCheckoutsLocked lists a checkout with those whose Chats may change it as freely
// as its own: the main checkouts of one Project do so with each other, and so do the
// repositories in one Worktree.
func (s *SQLiteStorage) sharedCheckoutsLocked(ctx context.Context, worktree string) ([]string, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT o.id FROM worktrees w
		JOIN project_host_bindings b ON b.id=w.binding_id AND b.host_key='local'
		JOIN project_host_bindings ob ON ob.project_id=b.project_id AND ob.host_key='local'
		JOIN worktrees o ON o.binding_id=ob.id AND o.is_main_worktree
		WHERE w.id=?1 AND w.is_main_worktree AND o.id<>w.id
		UNION ALL SELECT o.id FROM worktrees w JOIN worktrees o ON o.owner_worktree_id=w.owner_worktree_id WHERE w.id=?1 AND o.id<>w.id`, worktree)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	places := []string{worktree}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		places = append(places, id)
	}
	return places, rows.Err()
}

// startUnheld has work that starts on its own, which no one would send again,
// wait for a branch switch instead of being refused.
func startUnheld(start func() error) error {
	for {
		err := start()
		var held *chatsHeld
		if !errors.As(err, &held) {
			return err
		}
		<-held.done
	}
}
