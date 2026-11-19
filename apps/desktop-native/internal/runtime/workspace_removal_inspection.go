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

// InspectWorkspaceRemoval checks repository safety and live ownership without
// changing a checkout. The SSH unbind path uses the same inspection as deletion.
func (p *ProjectAdder) InspectWorkspaceRemoval(ctx context.Context, id string, sessions *SessionSnapshotStore, resources *WorkspaceResources) (*c.WorkspaceRemoveInspection, error) {
	workspace, err := p.storage.GetWorkspace(id)
	if err != nil {
		return nil, err
	}
	if workspace == nil {
		return nil, sshPromptError("WORKSPACE_NOT_FOUND", "The Workspace does not exist.")
	}
	project, err := p.storage.GetProject(workspace.ProjectID)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	if project.VCS != "git" {
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "Workspace removal requires a Git Project.")
	}
	binding, err := p.storage.ResolveWorkspaceBinding(id)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.Host.Kind != "local" {
		return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "Inspect the Workspace on its owning host.")
	}
	result := &c.WorkspaceRemoveInspection{WorkspaceID: id, Path: workspace.Path, Branch: workspace.Branch, MergeStatus: "unknown", Blockers: []string{}}
	if workspace.IsMainWorktree {
		result.Blockers = append(result.Blockers, "main-worktree")
	}
	operation, cancel := context.WithTimeout(ctx, 30*time.Second)
	records := p.inspect(operation, project.RootPath)
	cancel()
	index := slices.IndexFunc(records, func(record projectWorktree) bool {
		return canonicalProjectPath(record.path) == canonicalProjectPath(workspace.Path)
	})
	registered := index >= 0
	if registered {
		result.Branch = records[index].branch
	}
	if !workspace.IsMainWorktree && workspace.Availability == "available" && registered {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		output, err := projectGit(operation, 4*1024*1024, false, "-C", workspace.Path, "status", "--porcelain=v1", "--untracked-files=all")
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
		if draft.WorkspaceID == id {
			result.Blockers = append(result.Blockers, "dirty-draft")
			break
		}
	}
	return result, nil
}
