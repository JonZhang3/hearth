package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"slices"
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
	if result.SourceView == nil || result.TargetView == nil || result.Snapshot == nil ||
		result.TargetView.WorktreeID != input.TargetWorktreeID ||
		result.Snapshot.Thread.ID != input.ThreadID || result.Snapshot.Thread.WorktreeID != input.TargetWorktreeID {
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
	return client.ReadWorktreeChat(ctx, "", id)
}

// ReadWorktreeChat scopes a sidebar open to its owning Worktree.
func (client *Client) ReadWorktreeChat(ctx context.Context, worktree, id string) (*c.ChatThreadSnapshot, error) {
	return client.readChatHistory(ctx, c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id})
}

// ReadEarlierChat reads transcript rows before the cursor owned by this thread.
func (client *Client) ReadEarlierChat(ctx context.Context, worktree, id string, before, activity *string) (*c.ChatThreadSnapshot, error) {
	return client.readChatHistory(ctx, c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id, BeforeCursor: before, BeforeActivityCursor: activity})
}

// ReadChatActivity reads one activity whole, including the output a
// transcript page omitted.
func (client *Client) ReadChatActivity(ctx context.Context, worktree, id, activity string) (*c.ChatActivity, error) {
	result, err := client.readChatHistory(ctx, c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id, ActivityID: activity})
	if err != nil {
		return nil, err
	}
	if result.Thread.ID != id || len(result.Activities) != 1 || result.Activities[0].ID != activity || result.Activities[0].OutputOmitted {
		return nil, errors.New("Chat activity changed identity")
	}
	return &result.Activities[0], nil
}

// ReadChatPaste reads the message holding a pasted block, or nil.
func (client *Client) ReadChatPaste(ctx context.Context, worktree, id, paste string) (*c.ChatMessage, error) {
	result, err := client.readChatHistory(ctx, c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id, PastedTextID: paste})
	if err != nil {
		return nil, err
	}
	if result.Thread.ID != id {
		return nil, errors.New("Chat message changed identity")
	}
	for i := range result.Messages {
		if slices.ContainsFunc(core.ReadChatDocument(result.Messages[i].Content, result.Messages[i].Document).Pasted, func(p core.ChatPastedRange) bool { return p.ID == paste }) {
			return &result.Messages[i], nil
		}
	}
	return nil, nil
}

// ReadChatQuestions reads only the prompt index and thread identity.
func (client *Client) ReadChatQuestions(ctx context.Context, worktree, id string) (*c.ChatThreadSnapshot, error) {
	input := c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id, QuestionsOnly: true}
	result, err := client.readChatHistory(ctx, input)
	if err != nil || result.Questions == nil {
		return result, err // Older SSH relays return an ordinary transcript page.
	}
	for result.Questions.NextCursor != nil {
		input.QuestionsAfter = result.Questions.NextCursor
		page, err := client.readChatHistory(ctx, input)
		if err != nil {
			return nil, err
		}
		if page.Thread.ID != result.Thread.ID || page.Thread.WorktreeID != result.Thread.WorktreeID || page.Questions == nil {
			return nil, errors.New("Chat question index changed identity")
		}
		next := page.Questions.NextCursor
		previous := input.QuestionsAfter
		if next != nil && (next.Ordinal < previous.Ordinal || next.Ordinal == previous.Ordinal && next.MessageID <= previous.MessageID) {
			return nil, errors.New("Chat question cursor did not advance")
		}
		result.Questions.Items = append(result.Questions.Items, page.Questions.Items...)
		result.Questions.NextCursor = next
	}
	return result, nil
}

// ReadChatAt reads a bounded page around a prompt, or starts a page at it.
func (client *Client) ReadChatAt(ctx context.Context, worktree, id, message string, forward bool) (*c.ChatThreadSnapshot, error) {
	input := c.ChatHistoryRead{WorktreeID: worktree, ThreadID: id, AtMessageID: message}
	if forward {
		input.AtMessageID, input.FromMessageID = "", message
	}
	result, err := client.readChatHistory(ctx, input)
	if err != nil || !forward || result.Page == nil || result.Page.TargetMessageID != message {
		return result, err
	}
	// A forward page is appended to a different viewport window. Complete
	// its activity pages before advancing the viewport's newer cursor.
	seen := map[string]bool{}
	var older [][]c.ChatActivity
	for cursor := result.Page.BeforeActivityCursor; cursor != nil; {
		if seen[*cursor] {
			return nil, errors.New("Chat activity cursor did not advance")
		}
		seen[*cursor] = true
		input.BeforeActivityCursor = cursor
		page, err := client.readChatHistory(ctx, input)
		if err != nil {
			return nil, err
		}
		if page.Thread.ID != result.Thread.ID || page.Thread.WorktreeID != result.Thread.WorktreeID ||
			page.Page == nil || page.Page.TargetMessageID != message || page.Page.NextMessageID != result.Page.NextMessageID {
			return nil, errors.New("Chat activity page changed bounds")
		}
		older = append(older, page.Activities)
		cursor = page.Page.BeforeActivityCursor
	}
	if len(older) != 0 {
		slices.Reverse(older)
		result.Activities = slices.Concat(append(older, result.Activities)...)
		result.Page.BeforeActivityCursor = nil
	}
	return result, nil
}

func (client *Client) readChatHistory(ctx context.Context, input c.ChatHistoryRead) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.thread.get", input, &result)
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

// DecideChatQuestions releases one live question without aborting the entire turn.
func (client *Client) DecideChatQuestions(ctx context.Context, id, request, decision string) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, "chat.userInput.respond", map[string]string{"threadId": id, "requestId": request, "decision": decision}, &result)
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

// ChatList reads a stable page from the Worktree that owns the conversations.
func (client *Client) ChatList(ctx context.Context, input c.ChatListRead) (c.ChatListResult, error) {
	var result c.ChatListResult
	err := client.Request(ctx, "chatNavigation.list", input, &result)
	return result, err
}

// ChatNavigationSnapshot seeds the active projection independently of history pagination.
func (client *Client) ChatNavigationSnapshot(ctx context.Context) (c.ChatNavigationSnapshot, error) {
	var result c.ChatNavigationSnapshot
	err := client.Request(ctx, "chatNavigation.getSnapshot", struct{}{}, &result)
	return result, err
}

// CreateSideChat forks a side chat from the parent Chat in input.ThreadID.
// Close and reopen a side chat by archiving and restoring it with ManageChat.
func (client *Client) CreateSideChat(ctx context.Context, input c.ChatSideCreateInput) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, c.ChatSideCreateMethod, input, &result)
	return &result, err
}

// DetachSideChat turns a side chat into a top-level Chat.
func (client *Client) DetachSideChat(ctx context.Context, id string) (*c.ChatThreadSnapshot, error) {
	var result c.ChatThreadSnapshot
	err := client.Request(ctx, c.ChatSideDetachMethod, map[string]string{"threadId": id}, &result)
	return &result, err
}

func (client *Client) ManageChat(ctx context.Context, input c.ChatManageInput) (*c.ChatManageResult, error) {
	var result c.ChatManageResult
	err := client.Request(ctx, "chat.manage", input, &result)
	return &result, err
}
