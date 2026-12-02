package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"log"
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
	service.resources.SetAgentActivity(execution.worktreeID, id, "idle")
	if !service.closed {
		execution.mu.Lock()
		stopped := !execution.stoppedAt.IsZero()
		execution.mu.Unlock()
		if execution.managedChild {
			if err := service.notifyAgentParent(id, execution.logicalTurn); err != nil {
				log.Printf("Chat agent completion: %v", err)
			}
		}
		service.dispatchQueuedLocked(id, stopped)
	}
}

func (service *ChatService) dispatchQueuedLocked(id string, stopped bool) {
	if service.live[id] != nil || service.closed {
		return
	}
	var next *c.ChatSendInput
	var paused bool
	logical := uuid.NewString()
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		queue := thread.MessageQueue
		// A child can finish after its parent stops, even if nothing is queued yet.
		if stopped && (queue == nil || !queue.Paused) {
			if queue == nil {
				queue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{}}
				thread.MessageQueue = queue
			}
			queue.Reason, queue.Paused, paused = "stopped", true, true
			return nil
		}
		if queue == nil || queue.Paused || len(queue.Items) == 0 || thread.Status == "running" || thread.ArchivedAt != nil {
			return nil
		}
		// A Provider can report success while its stop request is in flight.
		reason := ""
		switch {
		case thread.ComposerBlock == "active-writer":
			reason = "blocked"
		case thread.ProviderInstanceID == nil || thread.ModelID == nil:
			reason = "failed"
		case thread.PendingPlanRequest != nil:
			reason = "plan"
		default:
			binding, err := service.storage.resolveWorktreeBindingLocked(thread.WorktreeID)
			if err != nil || binding.Host.Kind != "local" {
				reason = "blocked"
			}
		}
		if reason != "" {
			queue.Reason = reason
			queue.Paused, paused = true, true
			return nil
		}
		queued := queue.Items[0]
		queue.Items = slices.Delete(queue.Items, 0, 1)
		next = &c.ChatSendInput{ThreadID: id, CommandID: queued.CommandID, MessageID: queued.MessageID, Content: queued.Content, Document: queued.Document, CreatedAt: queued.CreatedAt, Source: "user"}
		if queued.Source == "agent-notification" {
			next.Source = queued.Source
		}
		// Older queues have only the item. Registered Composer submissions also
		// own the untrimmed editor draft needed if Provider startup fails.
		var raw []byte
		err := service.storage.conn.QueryRowContext(context.Background(), `SELECT original_json FROM chat_composer_submissions WHERE thread_id=? AND command_id=? AND message_id=?`, id, queued.CommandID, queued.MessageID).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if len(raw) > 0 {
			var original c.ChatSendInput
			if err := json.Unmarshal(raw, &original); err != nil {
				return err
			}
			next.ComposerDraft = original.ComposerDraft
			if original.Source != "" {
				next.Source = original.Source
			}
		}
		for i := range thread.ComposerSubmissions {
			if thread.ComposerSubmissions[i].CommandID == queued.CommandID {
				thread.ComposerSubmissions[i].Status = "preparing"
			}
		}
		thread.ConfigurationLocked = true
		beginChatTurnConfiguration(thread)
		thread.Status = "running"
		thread.ActiveTurnID = &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		write.Messages = append(write.Messages, c.ChatMessage{ID: queued.MessageID, ThreadID: id, Ordinal: thread.NextOrdinal, LogicalTurnID: logical, Role: "user", Source: next.Source, Stream: "assistant", Content: queued.Content, Document: queued.Document, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: queued.CreatedAt, UpdatedAt: chatNow()})
		thread.NextOrdinal++
		thread.MessageCount++
		return nil
	})
	if err != nil || (next == nil && !paused) {
		return
	}
	snapshot, err := service.publish(id)
	if err != nil || next == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	browserKey := id + "\x00" + next.CommandID
	browserRoute := service.queuedBrowserRoutes[browserKey]
	delete(service.queuedBrowserRoutes, browserKey)
	execution := &chatExecution{browserRoute: browserRoute, managedChild: snapshot.Thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: logical, input: *next, worktreeID: snapshot.Thread.WorktreeID, providerInstanceID: *snapshot.Thread.ProviderInstanceID, timing: newChatTurnTiming(id)}
	_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &execution.providerAccountID)
	service.live[id] = execution
	service.navigationCompletions.Delete(id)
	service.navigationLive.Store(id, true)
	if service.navigationRefresh != nil {
		_ = service.navigationRefresh(id)
	}
	service.resources.SetAgentActivity(execution.worktreeID, id, "connecting")
	go service.runTurn(ctx, execution, snapshot.Thread)
}

func (service *ChatService) queueAction(id, action, messageID string, revision *int64) (*c.ChatThreadSnapshot, error) {
	queueControl := action == "pause" || action == "resume"
	clearQueue := action == "clear"
	if id == "" || !queueControl && !clearQueue && action != "remove" && action != "edit" {
		return nil, errors.New("invalid Chat queue action")
	}
	if !queueControl && !clearQueue && messageID == "" || action == "edit" && revision == nil {
		return nil, errors.New("queue message and draft revision required")
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	cancelled := make(map[string]struct{})
	var worktree string
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		worktree = thread.WorktreeID
		queue := thread.MessageQueue
		if queueControl {
			if queue != nil && len(queue.Items) > 0 && queue.Paused != (action == "pause") {
				queue.Paused = action == "pause"
				queue.Reason = ""
				queue.Error = ""
			}
			return nil
		}
		if clearQueue {
			if queue == nil || len(queue.Items) == 0 {
				return nil
			}
			for _, item := range queue.Items {
				cancelled[item.CommandID] = struct{}{}
			}
			queue.Items = slices.Delete(queue.Items, 0, len(queue.Items))
		} else {
			if queue == nil {
				return sshPromptError("CHAT_QUEUED_MESSAGE_NOT_FOUND", "The queued message is unavailable.")
			}
			index := slices.IndexFunc(queue.Items, func(item c.ChatQueuedMessage) bool { return item.MessageID == messageID })
			if index < 0 {
				return sshPromptError("CHAT_QUEUED_MESSAGE_NOT_FOUND", "The queued message is unavailable.")
			}
			item := queue.Items[index]
			if action == "edit" {
				if thread.ComposerBlock != "" || thread.DraftRevision != *revision || hasChatDraftContent(thread.Draft, thread.DraftDocument) {
					return sshPromptError("CHAT_DRAFT_BUSY", "Send or clear the current draft before editing a queued message.")
				}
				thread.Draft = item.Content
				thread.DraftDocument = item.Document
				thread.DraftRevision++
			}
			cancelled[item.CommandID] = struct{}{}
			queue.Items = slices.Delete(queue.Items, index, index+1)
		}
		for i := range thread.ComposerSubmissions {
			if _, removed := cancelled[thread.ComposerSubmissions[i].CommandID]; removed {
				thread.ComposerSubmissions[i].Status = "cancelled"
				thread.ComposerSubmissions[i].Recovery = "retained"
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for command := range cancelled {
		key := id + "\x00" + command
		if route := service.queuedBrowserRoutes[key]; route != nil {
			delete(service.queuedBrowserRoutes, key)
			go finishBrowserRoute(route, id, worktree)
		}
	}
	if action == "resume" {
		service.dispatchQueuedLocked(id, false)
	}
	return service.publish(id)
}
