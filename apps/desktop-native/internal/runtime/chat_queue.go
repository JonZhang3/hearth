package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"slices"
)

func (service *ChatService) releaseExecution(id string, execution *chatExecution) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.live[id] != execution {
		return
	}
	delete(service.live, id)
	service.navigationLive.Delete(id)
	if service.navigationRefresh != nil {
		_ = service.navigationRefresh(id)
	}
	service.resources.SetAgentActivity(execution.workspaceID, id, "idle")
	if !service.closed {
		service.dispatchQueuedLocked(id)
	}
}

func (service *ChatService) dispatchQueuedLocked(id string) {
	if service.live[id] != nil || service.closed {
		return
	}
	var next *c.ChatSendInput
	logical := uuid.NewString()
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		queue := thread.MessageQueue
		if queue == nil || queue.Paused || len(queue.Items) == 0 || thread.Status == "running" || thread.ArchivedAt != nil {
			return nil
		}
		if thread.ProviderInstanceID == nil || thread.ModelID == nil {
			queue.Paused = true
			queue.Reason = "failed"
			return nil
		}
		if thread.PendingPlanRequest != nil {
			queue.Paused = true
			queue.Reason = "plan"
			return nil
		}
		queued := queue.Items[0]
		queue.Items = slices.Delete(queue.Items, 0, 1)
		next = &c.ChatSendInput{ThreadID: id, CommandID: queued.CommandID, MessageID: queued.MessageID, Content: queued.Content, Document: queued.Document, CreatedAt: queued.CreatedAt, Source: "user"}
		for i := range thread.ComposerSubmissions {
			if thread.ComposerSubmissions[i].CommandID == queued.CommandID {
				thread.ComposerSubmissions[i].Status = "preparing"
			}
		}
		freezeChatTurnConfiguration(thread)
		thread.Status = "running"
		thread.ActiveTurnID = &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		write.Messages = append(write.Messages, c.ChatMessage{ID: queued.MessageID, ThreadID: id, Ordinal: thread.NextOrdinal, Role: "user", Source: "user", Stream: "assistant", Content: queued.Content, Document: queued.Document, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: queued.CreatedAt, UpdatedAt: chatNow()})
		thread.NextOrdinal++
		thread.MessageCount++
		return nil
	})
	if err != nil || next == nil {
		return
	}
	snapshot, err := service.publish(id)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	execution := &chatExecution{cancel: cancel, done: make(chan struct{}), logicalTurn: logical, input: *next, workspaceID: snapshot.Thread.WorkspaceID, providerInstanceID: *snapshot.Thread.ProviderInstanceID}
	service.live[id] = execution
	service.navigationCompletions.Delete(id)
	service.navigationLive.Store(id, true)
	if service.navigationRefresh != nil {
		_ = service.navigationRefresh(id)
	}
	service.resources.SetAgentActivity(execution.workspaceID, id, "connecting")
	go service.runTurn(ctx, execution, snapshot.Thread)
}

func (service *ChatService) queueAction(id, action, messageID string, revision *int64) (*c.ChatThreadSnapshot, error) {
	if id == "" || action != "remove" && action != "edit" && action != "resume" {
		return nil, errors.New("invalid Chat queue action")
	}
	if action != "resume" && messageID == "" || action == "edit" && revision == nil {
		return nil, errors.New("queue message and draft revision required")
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		queue := thread.MessageQueue
		if action == "resume" {
			if queue != nil {
				queue.Paused = false
				queue.Reason = ""
				queue.Error = ""
			}
			return nil
		}
		if queue == nil {
			return sshPromptError("CHAT_QUEUED_MESSAGE_NOT_FOUND", "The queued message is unavailable.")
		}
		index := slices.IndexFunc(queue.Items, func(item c.ChatQueuedMessage) bool { return item.MessageID == messageID })
		if index < 0 {
			return sshPromptError("CHAT_QUEUED_MESSAGE_NOT_FOUND", "The queued message is unavailable.")
		}
		item := queue.Items[index]
		if action == "edit" {
			if thread.DraftRevision != *revision || hasChatDraftContent(thread.Draft, thread.DraftDocument) {
				return sshPromptError("CHAT_DRAFT_BUSY", "Send or clear the current draft before editing a queued message.")
			}
			thread.Draft = item.Content
			thread.DraftDocument = item.Document
			thread.DraftRevision++
		}
		queue.Items = slices.Delete(queue.Items, index, index+1)
		for i := range thread.ComposerSubmissions {
			if thread.ComposerSubmissions[i].CommandID == item.CommandID {
				thread.ComposerSubmissions[i].Status = "cancelled"
				thread.ComposerSubmissions[i].Recovery = "retained"
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if action == "resume" {
		service.dispatchQueuedLocked(id)
	}
	return service.publish(id)
}
