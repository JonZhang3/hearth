package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (client *Client) RestoreChatSubmission(ctx context.Context, id, command string, revision int64, retain bool) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.submission.restore", struct {
		ThreadID              string `json:"threadId"`
		CommandID             string `json:"commandId"`
		ExpectedDraftRevision int64  `json:"expectedDraftRevision"`
		Retain                bool   `json:"retain,omitempty"`
	}{id, command, revision, retain}, &result)
	return &result, err
}

func (client *Client) MoveEmptyChat(ctx context.Context, input c.ChatEmptyTabMoveInput) (*c.ChatEmptyTabMoveResult, error) {
	var result c.ChatEmptyTabMoveResult
	if err := client.Request(ctx, "chat.tab.moveEmpty", input, &result); err != nil {
		return nil, err
	}
	if result.SourceWorkspaceSession == nil || result.TargetWorkspaceSession == nil || result.Snapshot == nil ||
		result.TargetWorkspaceSession.WorkspaceID != input.TargetWorkspaceID ||
		result.Snapshot.Thread.ID != input.ThreadID || result.Snapshot.Thread.WorkspaceID != input.TargetWorkspaceID {
		return nil, errors.New("invalid Chat move acknowledgement")
	}
	return &result, nil
}

func (client *Client) CreateChatTab(ctx context.Context, input c.ChatTabCreateInput) (*c.ChatTabCreateResult, error) {
	var result c.ChatTabCreateResult
	err := client.Request(ctx, "chat.tab.create", input, &result)
	return &result, err
}
func (client *Client) ReadChat(ctx context.Context, id string) (*c.ChatThreadSnapshot, error) {
	return client.ReadWorkspaceChat(ctx, "", id)
}

// ReadWorkspaceChat scopes a sidebar open to its owning Workspace.
func (client *Client) ReadWorkspaceChat(ctx context.Context, workspace, id string) (*c.ChatThreadSnapshot, error) {
	return client.readChatPage(ctx, workspace, id, nil, nil)
}

// ReadEarlierChat reads transcript rows before the cursor owned by this thread.
func (client *Client) ReadEarlierChat(ctx context.Context, workspace, id string, before, activity *string) (*c.ChatThreadSnapshot, error) {
	return client.readChatPage(ctx, workspace, id, before, activity)
}

func (client *Client) readChatPage(ctx context.Context, workspace, id string, before, activity *string) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.thread.get", struct {
		ThreadID             string  `json:"threadId"`
		WorkspaceID          string  `json:"workspaceId,omitempty"`
		BeforeCursor         *string `json:"beforeCursor,omitempty"`
		BeforeActivityCursor *string `json:"beforeActivityCursor,omitempty"`
	}{id, workspace, before, activity}, &result)
	return &result, err
}
func (client *Client) SaveChatDraft(ctx context.Context, input c.ChatDraftUpdateInput) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.draft.update", input, &result)
	return &result, err
}
func (client *Client) StartChatTurn(ctx context.Context, input c.ChatSendInput) (*c.ChatTurnStartResult, error) {
	var result c.ChatTurnStartResult
	err := client.Request(ctx, "chat.turn.start", input, &result)
	return &result, err
}
func (client *Client) InterruptChat(ctx context.Context, id string) error {
	return client.Request(ctx, "chat.turn.interrupt", struct {
		ThreadID string `json:"threadId"`
	}{id}, nil)
}

// ChatQueueAction preserves Runtime's queue and draft ownership checks.
func (client *Client) ChatQueueAction(ctx context.Context, id, action, message string, revision *int64) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.queue.action", struct {
		ThreadID              string `json:"threadId"`
		Action                string `json:"action"`
		MessageID             string `json:"messageId,omitempty"`
		ExpectedDraftRevision *int64 `json:"expectedDraftRevision,omitempty"`
	}{id, action, message, revision}, &result)
	return &result, err
}
func (client *Client) RespondChatApproval(ctx context.Context, id, request, decision string) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.approval.respond", struct {
		ThreadID  string `json:"threadId"`
		RequestID string `json:"requestId"`
		Decision  string `json:"decision"`
	}{id, request, decision}, &result)
	return &result, err
}
func (client *Client) RespondChatQuestions(ctx context.Context, id, request string, answers map[string][]string, details any) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.userInput.respond", struct {
		ThreadID      string              `json:"threadId"`
		RequestID     string              `json:"requestId"`
		Answers       map[string][]string `json:"answers"`
		AnswerDetails any                 `json:"answerDetails,omitempty"`
	}{id, request, answers, details}, &result)
	return &result, err
}

// ChatConfigurationCatalog reads the Runtime's admitted selection view.
func (client *Client) ChatConfigurationCatalog(ctx context.Context) ([]c.ChatConfigurationProvider, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, "chat.configuration.catalog", struct{}{}, &raw); err != nil {
		return nil, err
	}
	return c.ParseChatConfigurationCatalog(raw)
}

func (client *Client) ConfigureChat(ctx context.Context, input c.ChatThreadConfigurationInput) (*c.ChatThreadSnapshot, error) {
	if input.ModelOptions == nil {
		input.ModelOptions = map[string]any{}
	}
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.thread.updateConfiguration", struct {
		c.ChatThreadConfigurationInput
		ModelOptions map[string]any `json:"modelOptions"`
	}{input, input.ModelOptions}, &result)
	return &result, err
}

func (client *Client) OpenChatTab(ctx context.Context, input c.ChatTabOpenInput) (*c.ChatTabCreateResult, error) {
	var result c.ChatTabCreateResult
	err := client.Request(ctx, "chat.tab.open", input, &result)
	return &result, err
}

// AgentHistory reads a stable page from the Workspace that owns the conversations.
func (client *Client) AgentHistory(ctx context.Context, input c.AgentHistoryRead) (c.AgentHistoryResult, error) {
	var result c.AgentHistoryResult
	err := client.Request(ctx, "workspaceSession.agentHistory", input, &result)
	return result, err
}

// AgentSnapshot seeds the active projection independently of history pagination.
func (client *Client) AgentSnapshot(ctx context.Context) (c.AgentNavigationSnapshot, error) {
	var result c.AgentNavigationSnapshot
	err := client.Request(ctx, "workspaceSession.agentSnapshot", struct{}{}, &result)
	return result, err
}

func (client *Client) ManageChat(ctx context.Context, input c.ChatManageInput) (*c.ChatManageResult, error) {
	var result c.ChatManageResult
	err := client.Request(ctx, "chat.manage", input, &result)
	return &result, err
}
