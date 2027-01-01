package runtimeclient

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ListScripts reads only this Project's command definitions.
func (client *Client) ListScripts(ctx context.Context, projectID string) ([]c.ScriptDefinition, error) {
	var result []c.ScriptDefinition
	err := client.Request(ctx, "script.list", map[string]string{"projectId": projectID}, &result)
	return result, err
}

// CreateScript saves a definition without launching its shell command.
func (client *Client) CreateScript(ctx context.Context, input c.ScriptCreateInput) (*c.ScriptDefinition, error) {
	var result c.ScriptDefinition
	err := client.Request(ctx, "script.create", input, &result)
	return &result, err
}

// CreateScripts commits an explicitly selected discovery batch atomically.
func (client *Client) CreateScripts(ctx context.Context, input c.ScriptCreateManyInput) (*c.ScriptCreateManyResult, error) {
	var result c.ScriptCreateManyResult
	err := client.Request(ctx, "script.createMany", input, &result)
	return &result, err
}

// DiscoverScripts asks the owning Runtime for a read-only Worktree scan.
func (client *Client) DiscoverScripts(ctx context.Context, worktreeID string) (*c.ScriptDiscoverResult, error) {
	var result c.ScriptDiscoverResult
	err := client.Request(ctx, "script.discover", map[string]string{"worktreeId": worktreeID}, &result)
	return &result, err
}

// UpdateScript changes a saved command; a running command keeps its process.
func (client *Client) UpdateScript(ctx context.Context, input c.ScriptUpdateInput) (*c.ScriptDefinition, error) {
	var result c.ScriptDefinition
	err := client.Request(ctx, "script.update", input, &result)
	return &result, err
}

// DeleteScript removes a saved command; a running command keeps its process.
func (client *Client) DeleteScript(ctx context.Context, id string) error {
	return client.Request(ctx, "script.delete", map[string]string{"id": id}, nil)
}

// ListScriptRuns reads a Worktree's command runs.
func (client *Client) ListScriptRuns(ctx context.Context, worktreeID string) ([]c.ScriptRun, error) {
	var result []c.ScriptRun
	err := client.Request(ctx, "script.run.list", map[string]string{"worktreeId": worktreeID}, &result)
	return result, err
}

// ScriptAvailability reads which of a Worktree's Project commands can start
// there. A Worktree that cannot run commands reports none.
func (client *Client) ScriptAvailability(ctx context.Context, worktreeID string) ([]c.ScriptAvailability, error) {
	var result []c.ScriptAvailability
	err := client.Request(ctx, "script.availability", map[string]string{"worktreeId": worktreeID}, &result)
	return result, err
}

// ScriptDirectoryMissing reports whether a command could not start in the
// Worktree's directory because it has no such directory.
func (client *Client) ScriptDirectoryMissing(ctx context.Context, input c.ScriptDirectoryInput) (bool, error) {
	var result c.ScriptDirectoryResult
	err := client.Request(ctx, "script.directory.check", input, &result)
	return result.Missing, err
}

// ScriptRunPorts reads the ports each command running in a Worktree listens on.
func (client *Client) ScriptRunPorts(ctx context.Context, worktreeID string) ([]c.ScriptRunPorts, error) {
	var result []c.ScriptRunPorts
	err := client.Request(ctx, "script.run.ports", map[string]string{"worktreeId": worktreeID}, &result)
	return result, err
}

// StartScriptRun runs a command in a Worktree, or returns its live run.
func (client *Client) StartScriptRun(ctx context.Context, input c.ScriptRunInput) (*c.ScriptRun, error) {
	var result *c.ScriptRun
	err := client.Request(ctx, "script.run.start", input, &result)
	return result, err
}

// StopScriptRun ends a command's run; an exited or unknown one is returned as is.
func (client *Client) StopScriptRun(ctx context.Context, input c.ScriptRunInput) (*c.ScriptRun, error) {
	var result *c.ScriptRun
	err := client.Request(ctx, "script.run.stop", input, &result)
	return result, err
}

// HandOverScriptRun gives the result of a reply's finished command to the
// Chat's agent once the person agreed.
func (client *Client) HandOverScriptRun(ctx context.Context, input c.ScriptRunInput) (*c.ScriptRun, error) {
	var result *c.ScriptRun
	err := client.Request(ctx, "script.run.handOver", input, &result)
	return result, err
}

// StopWorktreeScriptRuns stops every command running in a Worktree.
func (client *Client) StopWorktreeScriptRuns(ctx context.Context, worktreeID string) error {
	return client.Request(ctx, "script.run.stopAll", map[string]string{"worktreeId": worktreeID}, nil)
}
