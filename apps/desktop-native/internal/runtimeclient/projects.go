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
func (client *Client) ListProjects(ctx context.Context) ([]c.ProjectWithWorkspaces, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := client.Request(ctx, "project.list", struct{}{}, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectList(raw)
}
func (owner *Connection) ListProjects(ctx context.Context) ([]c.ProjectWithWorkspaces, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListProjects(ctx)
}

// AddProject waits for the accepted mutation; UI dismissal cannot imply cancellation.
func (client *Client) AddProject(ctx context.Context, input c.ProjectAddInput) (*c.ProjectAddResult, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.add", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectAddResult(raw)
}

// UpdateProject preserves the complete original project response.
func (client *Client) UpdateProject(ctx context.Context, input c.ProjectUpdateInput) (*c.ProjectWithWorkspaces, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.update", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorkspaces(raw)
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
func (client *Client) RemoveProject(ctx context.Context, id string) ([]c.ProjectWithWorkspaces, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.remove", map[string]string{"projectId": id}, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectList(raw)
}

// DefaultProjectParentDirectory reads the same host-owned default as Electron Main.
func (client *Client) DefaultProjectParentDirectory(ctx context.Context) (string, error) {
	var path string
	err := client.Request(ctx, "project.defaultParentDirectory", struct{}{}, &path)
	return path, err
}

// CloneProject waits for the mutation and validates the persisted Project response.
func (client *Client) CloneProject(ctx context.Context, input c.ProjectCloneInput) (*c.ProjectWithWorkspaces, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.clone", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorkspaces(raw)
}

// CreateProject initializes and registers the repository through its owning Runtime.
func (client *Client) CreateProject(ctx context.Context, input c.ProjectCreateInput) (*c.ProjectWithWorkspaces, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.create", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorkspaces(raw)
}

// RefreshProject returns the updated local projection, or nil for an SSH-only Project.
func (client *Client) RefreshProject(ctx context.Context, id string) (*c.ProjectWithWorkspaces, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.refresh", map[string]string{"projectId": id}, &raw); err != nil {
		return nil, err
	}
	if string(raw) == "null" {
		return nil, nil
	}
	return c.ParseProjectWithWorkspaces(raw)
}

// AddRemoteProject uses the SSH host's repository for discovery and mutation.
func (client *Client) AddRemoteProject(ctx context.Context, input c.RemoteProjectAddInput) (*c.ProjectAddResult, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.host.add", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectAddResult(raw)
}
