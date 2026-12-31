package runtimeclient

import (
	"context"
	"encoding/json"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// ListProjects validates the complete original list response, including remote
// bindings. It must not substitute refreshAll, which performs additional Git work.
func (client *Client) ListProjects(ctx context.Context) ([]c.ProjectWithWorktrees, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return requestParsed(ctx, client, "project.list", struct{}{}, c.ParseProjectList)
}

// AddProject waits for the accepted mutation; UI dismissal cannot imply cancellation.
func (client *Client) AddProject(ctx context.Context, input c.ProjectAddInput) (*c.ProjectAddResult, error) {
	return requestParsed(ctx, client, "project.add", input, c.ParseProjectAddResult)
}

// RelinkProject points a Project whose folder is gone to where it moved.
func (client *Client) RelinkProject(ctx context.Context, input c.ProjectRelinkInput) (*c.ProjectRelinkResult, error) {
	return requestParsed(ctx, client, "project.relink", input, c.ParseProjectRelinkResult)
}

// InspectProjectFolders tells what a new Project of the folders would be.
func (client *Client) InspectProjectFolders(ctx context.Context, paths []string) (*c.ProjectFoldersInspection, error) {
	var result c.ProjectFoldersInspection
	if err := client.Request(ctx, "project.folders.inspect", c.ProjectFoldersInput{Paths: paths}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// AddProjectFolders adds folders to one Project, new or not. Instead of a new one it can
// return the Project that has exactly these.
func (client *Client) AddProjectFolders(ctx context.Context, input c.ProjectFoldersInput) (*c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.folders.add", input, c.ParseProjectWithWorktrees)
}

// PutProjectFolderFirst makes new Chats of a Project start in the folder.
func (client *Client) PutProjectFolderFirst(ctx context.Context, input c.ProjectFolderInput) error {
	return client.Request(ctx, "project.folder.first", input, nil)
}

// RemoveProjectFolder takes a folder out of its Project. With Chats or commands of its
// own, it is a Project by itself afterwards.
func (client *Client) RemoveProjectFolder(ctx context.Context, input c.ProjectFolderInput) error {
	return client.Request(ctx, "project.folder.remove", input, nil)
}

// UpdateProject preserves the complete original project response.
func (client *Client) UpdateProject(ctx context.Context, input c.ProjectUpdateInput) (*c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.update", input, c.ParseProjectWithWorktrees)
}

// InspectProjectRemoval reads current blockers; it does not authorize a later mutation.
func (client *Client) InspectProjectRemoval(ctx context.Context, id string) (*c.ProjectRemoveInspection, error) {
	var result c.ProjectRemoveInspection
	if err := client.Request(ctx, "project.remove.inspect", map[string]string{"projectId": id}, &result); err != nil {
		return nil, err
	}
	if result.ProjectID != id || result.Blockers == nil {
		return nil, fmt.Errorf("invalid project removal inspection")
	}
	return &result, nil
}

// RemoveProject waits for Runtime's repeated live checks and lifecycle cleanup.
// stop names the running work the person agreed to end; anything else that
// runs by then refuses the removal.
func (client *Client) RemoveProject(ctx context.Context, id string, stop []string) ([]c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.remove", map[string]any{"projectId": id, "stop": stop}, c.ParseProjectList)
}

// CloneProjectFolder clones a repository for a Project that is being put together, and
// returns its folder. DiscardProjectFolder ends it.
func (client *Client) CloneProjectFolder(ctx context.Context, input c.ProjectFolderCloneInput) (*c.ProjectFolder, error) {
	return requestParsed(ctx, client, "project.folder.clone", input, c.ParseProjectFolder)
}

// DiscardProjectFolder stops a clone and deletes what it made, unless a Project has it.
func (client *Client) DiscardProjectFolder(ctx context.Context, input c.ProjectFolderDiscardInput) error {
	return client.Request(ctx, "project.folder.discard", input, nil)
}

// ResolveHostFolder finds a folder on an SSH host.
func (client *Client) ResolveHostFolder(ctx context.Context, host, path string) (*c.RemoteProjectDirectory, error) {
	return requestParsed(ctx, client, "project.folder.resolve", map[string]string{"connectionProfileId": host, "path": path}, c.ParseRemoteProjectDirectory)
}

// RefreshProject returns the updated local projection, or nil for an SSH-only Project.
func (client *Client) RefreshProject(ctx context.Context, id string) (*c.ProjectWithWorktrees, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.refresh", map[string]string{"projectId": id}, &raw); err != nil {
		return nil, err
	}
	if string(raw) == "null" {
		return nil, nil
	}
	return c.ParseProjectWithWorktrees(raw)
}

// AddRemoteProject uses the SSH host's repository for discovery and mutation.
func (client *Client) AddRemoteProject(ctx context.Context, input c.RemoteProjectAddInput) (*c.ProjectAddResult, error) {
	return requestParsed(ctx, client, "project.host.add", input, c.ParseProjectAddResult)
}

// AddWorktreeRepository gives a repository of the Project a checkout in a Worktree.
func (client *Client) AddWorktreeRepository(ctx context.Context, input c.WorktreeRepositoryInput) error {
	return client.Request(ctx, "worktree.repository.add", input, nil)
}
