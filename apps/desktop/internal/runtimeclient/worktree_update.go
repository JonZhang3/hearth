package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) UpdateWorktree(ctx context.Context, input c.WorktreeUpdateInput) (*c.Worktree, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	input, err = c.ParseWorktreeUpdateInput(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, "worktree.update", input, &result); err != nil {
		return nil, err
	}
	return c.ParseWorktree(result)
}
func (owner *Connection) UpdateWorktree(ctx context.Context, input c.WorktreeUpdateInput) (*c.Worktree, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateWorktree(ctx, input)
}
