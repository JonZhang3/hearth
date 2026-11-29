package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// InspectWorktreeRemoval checks repository safety and live ownership without
// changing a checkout. The SSH unbind path uses the same inspection as deletion.
func (p *ProjectAdder) InspectWorktreeRemoval(ctx context.Context, id string, sessions *SessionSnapshotStore, resources *WorktreeResources) (*c.WorktreeRemoveInspection, error) {
	worktree, err := p.storage.GetWorktree(id)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	project, err := p.storage.GetProject(worktree.ProjectID)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	if project.VCS != "git" {
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "Worktree removal requires a Git Project.")
	}
	binding, err := p.storage.ResolveWorktreeBinding(id)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.Host.Kind != "local" {
		return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "Inspect the Worktree on its owning host.")
	}
	result := &c.WorktreeRemoveInspection{WorktreeID: id, Path: worktree.Path, Branch: worktree.Branch, MergeStatus: "unknown", Blockers: []string{}}
	if worktree.IsMainWorktree {
		result.Blockers = append(result.Blockers, "main-worktree")
	}
	operation, cancel := context.WithTimeout(ctx, 30*time.Second)
	records := p.inspect(operation, project.RootPath)
	cancel()
	index := slices.IndexFunc(records, func(record projectWorktree) bool {
		return canonicalProjectPath(record.path) == canonicalProjectPath(worktree.Path)
	})
	registered := index >= 0
	if registered {
		result.Branch = records[index].branch
		// Like dirty files, a lock only blocks deleting the directory; the
		// Worktree can still leave Hearth while its checkout stays.
		if records[index].foreignLock() {
			result.Blockers = append(result.Blockers, "locked")
		}
	}
	if !worktree.IsMainWorktree && worktree.Availability == "available" && registered {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		output, err := projectGit(operation, 4*1024*1024, false, "-C", worktree.Path, "status", "--porcelain=v1", "--untracked-files=all")
		cancel()
		if err != nil || strings.TrimSpace(output) != "" {
			result.Blockers = append(result.Blockers, "dirty-files")
		}
	}
	optional := func(args ...string) *string {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		output, err := projectGit(operation, 1024*1024, false, append([]string{"-C", project.RootPath}, args...)...)
		output = strings.TrimSpace(output)
		if err != nil || output == "" {
			return nil
		}
		return &output
	}
	result.DefaultBaseRef = optional("symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	if result.DefaultBaseRef == nil {
		if remote := optional("for-each-ref", "--format=%(symref)", "refs/remotes/*/HEAD"); remote != nil {
			for _, line := range strings.Split(*remote, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					result.DefaultBaseRef = &line
					break
				}
			}
		}
	}
	if result.DefaultBaseRef == nil {
		result.DefaultBaseRef = optional("symbolic-ref", "--quiet", "HEAD")
	}
	if result.DefaultBaseRef == nil {
		result.DefaultBaseRef = optional("rev-parse", "--verify", "HEAD")
	}
	if result.Branch != nil && result.DefaultBaseRef != nil {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err := projectGit(operation, 64*1024, false, "-C", project.RootPath, "merge-base", "--is-ancestor", "refs/heads/"+*result.Branch, *result.DefaultBaseRef)
		cancel()
		var exit *exec.ExitError
		if err == nil {
			result.MergeStatus = "merged"
		} else if errors.As(err, &exit) && exit.ExitCode() == 1 {
			result.MergeStatus = "unmerged"
		}
	}
	blockers, err := resources.Blockers(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	result.Blockers = append(result.Blockers, blockers...)
	drafts, err := sessions.ListDirtyDrafts()
	if err != nil {
		return nil, err
	}
	for _, draft := range drafts {
		if draft.WorktreeID == id {
			result.Blockers = append(result.Blockers, "dirty-draft")
			break
		}
	}
	return result, nil
}
