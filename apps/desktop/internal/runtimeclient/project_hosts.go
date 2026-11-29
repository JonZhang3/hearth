package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// BindProjectHost saves a logical Project binding only after the chosen SSH host
// has returned its repository; operationId is caller-owned across uncertain retries.
func (client *Client) BindProjectHost(ctx context.Context, input c.ProjectHostBindInput) (*c.ProjectWithWorktrees, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.host.bind", input, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorktrees(raw)
}
func (client *Client) SyncProjectHost(ctx context.Context, bindingID string) (*c.ProjectWithWorktrees, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.host.sync", map[string]string{"bindingId": bindingID}, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorktrees(raw)
}
func (client *Client) UnbindProjectHost(ctx context.Context, bindingID string) (*c.ProjectWithWorktrees, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "project.host.unbind", map[string]string{"bindingId": bindingID}, &raw); err != nil {
		return nil, err
	}
	return c.ParseProjectWithWorktrees(raw)
}
