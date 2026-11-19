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

// DiscoverScripts asks the owning Runtime for a read-only Workspace scan.
func (client *Client) DiscoverScripts(ctx context.Context, workspaceID string) (*c.ScriptDiscoverResult, error) {
	var result c.ScriptDiscoverResult
	err := client.Request(ctx, "script.discover", map[string]string{"workspaceId": workspaceID}, &result)
	return &result, err
}
