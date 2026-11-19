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
func (client *Client) GetWorkspaceSession(ctx context.Context, id string) (*c.WorkspaceSession, error) {
	raw, err := client.sessionRequest(ctx, "workspaceSession.get", map[string]string{"workspaceId": id})
	if err != nil {
		return nil, err
	}
	return c.ParseWorkspaceSession(raw)
}
func (client *Client) UpdateWorkspaceSession(ctx context.Context, session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	raw, err := client.sessionRequest(ctx, "workspaceSession.update", map[string]any{"session": session})
	if err != nil {
		return nil, err
	}
	return c.ParseWorkspaceSession(raw)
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
func (client *Client) ListDirtyDrafts(ctx context.Context) ([]c.WorkspaceDirtyDraftRef, error) {
	raw, err := client.sessionRequest(ctx, "workspaceSession.listDirtyDrafts", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseDirtyDraftRefs(raw)
}
func (owner *Connection) GetWorkspaceSession(ctx context.Context, id string) (*c.WorkspaceSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetWorkspaceSession(ctx, id)
}
func (owner *Connection) UpdateWorkspaceSession(ctx context.Context, session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateWorkspaceSession(ctx, session)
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
func (owner *Connection) ListDirtyDrafts(ctx context.Context) ([]c.WorkspaceDirtyDraftRef, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListDirtyDrafts(ctx)
}
