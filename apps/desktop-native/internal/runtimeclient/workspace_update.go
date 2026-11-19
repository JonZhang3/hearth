package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) UpdateWorkspace(ctx context.Context, input c.WorkspaceUpdateInput) (*c.Workspace, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	input, err = c.ParseWorkspaceUpdateInput(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, "workspace.update", input, &result); err != nil {
		return nil, err
	}
	return c.ParseWorkspace(result)
}
func (owner *Connection) UpdateWorkspace(ctx context.Context, input c.WorkspaceUpdateInput) (*c.Workspace, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateWorkspace(ctx, input)
}
