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
func (client *Client) GetChatView(ctx context.Context, id string) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.get", map[string]string{"worktreeId": id})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// GetChatViewTabs reads every Tab the Worktree's Chat views hold, laid out in
// its presented view. It is read-only: write views with UpdateChatView.
func (client *Client) GetChatViewTabs(ctx context.Context, id string) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.get", map[string]any{"worktreeId": id, "all": true})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}
func (client *Client) UpdateChatView(ctx context.Context, session *c.ChatView) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.update", map[string]any{"session": session})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// ActivateChatView presents an existing view of the Worktree, or its blank
// new-chat view when view is the Worktree ID.
func (client *Client) ActivateChatView(ctx context.Context, worktree, view string) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.activate", c.ChatViewActivateInput{WorktreeID: worktree, ViewID: view})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// ActivateBlankChatView presents the Worktree's new-chat page with the right
// Sidebar of the view named by sidebarFrom, when that names one.
func (client *Client) ActivateBlankChatView(ctx context.Context, worktree, sidebarFrom string) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.activate", c.ChatViewActivateInput{WorktreeID: worktree, ViewID: worktree, SidebarFrom: sidebarFrom})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// SetSimulatorDevice saves the device a Simulator tab connects to in the view
// that holds the tab, and returns the Worktree's presented view.
func (client *Client) SetSimulatorDevice(ctx context.Context, worktree, tab, device string) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.simulatorDevice", c.ChatViewSimulatorDeviceInput{WorktreeID: worktree, TabID: tab, DeviceID: device})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// OpenTerminalView presents an agent Terminal session's own view of its
// Worktree, which becomes the Worktree's active view.
// created, when set, starts a new agent Terminal session in that view.
func (client *Client) OpenTerminalView(ctx context.Context, worktree, tab string, created *c.TerminalTab) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.openTerminal", c.TerminalChatCreateInput{WorktreeID: worktree, TabID: tab, Tab: created})
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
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
func (client *Client) ListDirtyDrafts(ctx context.Context) ([]c.FileDraftRef, error) {
	raw, err := client.sessionRequest(ctx, "fileDraft.listDirty", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseDirtyDraftRefs(raw)
}
func (owner *Connection) GetChatView(ctx context.Context, id string) (*c.ChatView, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetChatView(ctx, id)
}
func (owner *Connection) UpdateChatView(ctx context.Context, session *c.ChatView) (*c.ChatView, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateChatView(ctx, session)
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
func (owner *Connection) ListDirtyDrafts(ctx context.Context) ([]c.FileDraftRef, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListDirtyDrafts(ctx)
}

// InspectChatEnding lists what goes away when a Chat's view does: unsaved
// files, running Terminals and the services it started.
func (client *Client) InspectChatEnding(ctx context.Context, input c.ChatResourcesRequest) (*c.ChatEnding, error) {
	var result c.ChatEnding
	if err := client.Request(ctx, "chatView.inspectClose", input, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CloseChatView closes a Chat and returns the view its Worktree presents.
func (client *Client) CloseChatView(ctx context.Context, input c.ChatResourcesRequest) (*c.ChatView, error) {
	raw, err := client.sessionRequest(ctx, "chatView.close", input)
	if err != nil {
		return nil, err
	}
	return c.ParseChatView(raw)
}

// ChatServices lists the background tasks a Chat started.
func (client *Client) ChatServices(ctx context.Context, input c.ChatResourcesRequest) ([]c.ChatService, error) {
	var result []c.ChatService
	err := client.Request(ctx, "chatView.services", input, &result)
	return result, err
}

// ChatPlugins lists the plugins a Chat used, the last one first.
func (client *Client) ChatPlugins(ctx context.Context, threadID string) ([]c.ChatPlugin, error) {
	var result []c.ChatPlugin
	err := client.Request(ctx, "plugins.used", c.ChatPluginsRequest{ThreadID: threadID}, &result)
	return result, err
}

func (client *Client) StopChatServices(ctx context.Context, input c.ChatResourcesRequest) error {
	return client.Request(ctx, "chatView.stopServices", input, nil)
}
