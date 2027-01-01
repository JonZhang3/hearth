package runtimeclient

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// BindProjectHost saves a logical Project binding only after the chosen SSH host
// has returned its repository; operationId is caller-owned across uncertain retries.
func (client *Client) BindProjectHost(ctx context.Context, input c.ProjectHostBindInput) (*c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.host.bind", input, c.ParseProjectWithWorktrees)
}
func (client *Client) SyncProjectHost(ctx context.Context, bindingID string) (*c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.host.sync", map[string]string{"bindingId": bindingID}, c.ParseProjectWithWorktrees)
}
func (client *Client) UnbindProjectHost(ctx context.Context, bindingID string) (*c.ProjectWithWorktrees, error) {
	return requestParsed(ctx, client, "project.host.unbind", map[string]string{"bindingId": bindingID}, c.ParseProjectWithWorktrees)
}
