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

// GetWorktreeTabs reads every Tab the Worktree's Chat views hold, laid out in
// its presented view. It is read-only: write views with UpdateWorktreeSession.
func (client *Client) GetWorktreeTabs(ctx context.Context, id string) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.get", map[string]any{"worktreeId": id, "all": true})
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

// ActivateWorktreeView presents an existing view of the Worktree, or its blank
// new-chat view when view is the Worktree ID.
func (client *Client) ActivateWorktreeView(ctx context.Context, worktree, view string) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.activate", c.WorktreeViewActivateInput{WorktreeID: worktree, ViewID: view})
	if err != nil {
		return nil, err
	}
	return c.ParseWorktreeSession(raw)
}

// SetSimulatorDevice saves the device a Simulator tab connects to in the view
// that holds the tab, and returns the Worktree's presented view.
func (client *Client) SetSimulatorDevice(ctx context.Context, worktree, tab, device string) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.simulatorDevice", c.WorktreeSimulatorDeviceInput{WorktreeID: worktree, TabID: tab, DeviceID: device})
	if err != nil {
		return nil, err
	}
	return c.ParseWorktreeSession(raw)
}

// OpenTerminalView presents an agent Terminal session's own view of its
// Worktree, which becomes the Worktree's active view.
// created, when set, starts a new agent Terminal session in that view.
func (client *Client) OpenTerminalView(ctx context.Context, worktree, tab string, created *c.TerminalTab) (*c.WorktreeSession, error) {
	raw, err := client.sessionRequest(ctx, "worktreeSession.openTerminal", c.WorktreeTerminalViewInput{WorktreeID: worktree, TabID: tab, Tab: created})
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

// InspectChatTerminals lists a Chat's Terminals that still run processes,
// which end if the Chat's view goes away.
func (client *Client) InspectChatTerminals(ctx context.Context, worktreeID, threadID string) ([]c.TerminalBusyTab, error) {
	var result []c.TerminalBusyTab
	err := client.Request(ctx, "terminal.inspectChat", c.TerminalRequest{WorktreeID: worktreeID, ThreadID: threadID}, &result)
	return result, err
}
