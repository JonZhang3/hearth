package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) sessionRequest(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var raw json.RawMessage
	err := client.Request(ctx, method, params, &raw)
	return raw, err
}
func (client *Client) GetWorktreeSession(ctx context.Context, id string) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.get", map[string]string{"worktreeId": id})
	if err != nil {
		return nil, err
	}
	return c.ParseWorktreeSession(raw)
}
func (client *Client) UpdateWorktreeSession(ctx context.Context, session *c.WorktreeSession) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.update", map[string]any{"session": session})
	if err != nil {
		return nil, err
	}
	return c.ParseWorktreeSession(raw)
}
func (client *Client) GetApplicationSession(ctx context.Context) (*c.ApplicationSession, error) {
	raw, err := client.sessionRequest(ctx, "applicationSession.get", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseApplicationSession(raw)
}
func (client *Client) UpdateApplicationSession(ctx context.Context, session *c.ApplicationSession) (*c.ApplicationSession, error) {
	raw, err := client.sessionRequest(ctx, "applicationSession.update", map[string]any{"session": session})
	if err != nil {
		return nil, err
	}
	return c.ParseApplicationSession(raw)
}
func (client *Client) ListDirtyDrafts(ctx context.Context) ([]c.WorktreeDirtyDraftRef, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.listDirtyDrafts", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseDirtyDraftRefs(raw)
}
func (owner *Connection) GetWorktreeSession(ctx context.Context, id string) (*c.WorktreeSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetWorktreeSession(ctx, id)
}
func (owner *Connection) UpdateWorktreeSession(ctx context.Context, session *c.WorktreeSession) (*c.WorktreeSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateWorktreeSession(ctx, session)
}
func (owner *Connection) GetApplicationSession(ctx context.Context) (*c.ApplicationSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetApplicationSession(ctx)
}
func (owner *Connection) UpdateApplicationSession(ctx context.Context, session *c.ApplicationSession) (*c.ApplicationSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateApplicationSession(ctx, session)
}
func (owner *Connection) ListDirtyDrafts(ctx context.Context) ([]c.WorktreeDirtyDraftRef, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListDirtyDrafts(ctx)
}
