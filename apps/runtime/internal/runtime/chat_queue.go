package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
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
	service.offerSuggestionLocked(id, execution)
	service.settleChatAccountLocked(id)
	service.navigationLive.Delete(id)
	if service.navigationRefresh != nil {
		_ = service.navigationRefresh(id)
	}
	service.resources.SetAgentActivity(execution.worktreeID, id, "idle")
	if service.closed || execution.abandonDirect || execution.stopped() {
		for len(service.direct[id]) > 0 {
			item := service.direct[id][0]
			failure := errChatDirectStopped
			if item.process != nil {
				item.process.close()
				failure = errChatDirectUnconfirmed
			}
			if err := service.settleDirectLocked(item, execution.logicalTurn, failure, item.process != nil); err != nil {
				log.Printf("Chat direct cancellation: %v", err)
				break
			}
		}
	}
	if !service.closed {
		execution.mu.Lock()
		stopped := !execution.stoppedAt.IsZero()
		execution.mu.Unlock()
		if execution.managedChild {
			if err := service.notifyAgentParent(id, execution.logicalTurn); err != nil {
				log.Printf("Chat agent completion: %v", err)
			}
		}
		if execution.resending.Load() {
			// The prompt goes on to another account; what waits follows it.
			return
		}
		service.continueChatLocked(id, execution.abandonDirect, stopped)
	}
}

// continueChatLocked starts what waits for a Chat's Turn to end.
func (service *ChatService) continueChatLocked(id string, abandonDirect, stopped bool) {
	if !stopped {
		service.continueAgentTurnLocked(id)
		if service.live[id] != nil {
			return
		}
	}
	if !abandonDirect && !stopped && service.startDirectLocked(id) {
		return
	}
	if !abandonDirect || stopped {
		service.dispatchQueuedLocked(id, stopped)
	}
	// A Provider can begin a reply of its own while this turn is still ending.
	if service.live[id] == nil {
		if p := service.providerProcesses.unread(id); p != nil {
			service.startProviderWakeLocked(p)
		}
	}
}

func (service *ChatService) dispatchQueuedLocked(id string, stopped bool) {
	if service.live[id] != nil || service.closed || !stopped && (service.directAdmissions[id] != 0 || len(service.direct[id]) != 0) {
		return
	}
	var next *c.ChatSendInput
	var item *c.ChatQueuedMessage
	var paused bool
	logical := uuid.NewString()
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if service.storage.resending[id] != "" {
			return nil
		}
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
		if queue != nil {
			dropLegacyAgentResults(queue)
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
		if err := service.storage.leaveOtherProviderLocked(thread, write); err != nil {
			return err
		}
		queued := queue.Items[0]
		document, err := withUnfinishedPlan(queued.Document, thread)
		if err != nil {
			return err
		}
		queued.Document = document
		item = &queued
		next = &c.ChatSendInput{ThreadID: id, CommandID: queued.CommandID, MessageID: queued.MessageID, Content: queued.Content, Document: queued.Document, CreatedAt: queued.CreatedAt, Source: "user"}
		// Older queues have only the item. Registered Composer submissions also
		// own the untrimmed editor draft needed if Provider startup fails.
		var raw []byte
		err = service.storage.conn.QueryRowContext(context.Background(), `SELECT original_json FROM chat_composer_submissions WHERE thread_id=? AND command_id=? AND message_id=?`, id, queued.CommandID, queued.MessageID).Scan(&raw)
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
	configured := snapshot.Thread
	freezeChatTurnConfiguration(&configured)
	execution := &chatExecution{queueItem: item, queueConfiguration: configured.TurnConfiguration, browserRoute: browserRoute, managedChild: snapshot.Thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: logical, input: *next, worktreeID: snapshot.Thread.WorktreeID, providerInstanceID: *snapshot.Thread.ProviderInstanceID, timing: newChatTurnTiming(id)}
	_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &execution.providerAccountID)
	service.launchChatExecutionLocked(ctx, execution, snapshot.Thread)
}

// messageWaitingLocked tells whether a message starts the Chat's next turn as soon as
// the current one ends.
func (service *ChatService) messageWaitingLocked(id string) bool {
	if len(service.direct[id]) != 0 {
		return true
	}
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil || snapshot == nil {
		return false
	}
	queue := snapshot.Thread.MessageQueue
	return queue != nil && !queue.Paused && len(queue.Items) > 0
}

// yieldToMessage lets a turn that only waits for its sub-agents end if a
// message waits for the next one.
func (service *ChatService) yieldToMessage(id string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.yieldToMessageLocked(id)
}

func (service *ChatService) yieldToMessageLocked(id string) {
	execution := service.live[id]
	if execution == nil {
		return
	}
	execution.mu.Lock()
	end := execution.codexEnd
	execution.mu.Unlock()
	if end != nil && end.holding() && service.messageWaitingLocked(id) {
		end.yield()
	}
}

// commitChatDispatch is the last arbitration before the first Provider prompt.
func (service *ChatService) commitChatDispatch(execution *chatExecution) error {
	return startUnheld(func() error { return service.tryCommitChatDispatch(execution) })
}

func (service *ChatService) tryCommitChatDispatch(execution *chatExecution) error {
	if execution.queueItem == nil {
		return nil
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if execution.queueCommitted {
		return nil
	}
	id := execution.input.ThreadID
	if service.closed || execution.stopped() || len(service.direct[id]) != 0 || service.directAdmissions[id] != 0 {
		return errChatDispatchYield
	}
	item := execution.queueItem
	logical := execution.logicalTurn
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		queue := thread.MessageQueue
		if queue == nil || queue.Paused || len(queue.Items) == 0 || queue.Items[0].CommandID != item.CommandID ||
			thread.Status == "running" || thread.ArchivedAt != nil || thread.PendingPlanRequest != nil {
			return errChatDispatchYield
		}
		if len(execution.queueConfiguration) != 0 {
			configured := *thread
			freezeChatTurnConfiguration(&configured)
			if !bytes.Equal(execution.queueConfiguration, configured.TurnConfiguration) {
				return errChatDispatchYield
			}
		}
		queue.Items = slices.Delete(queue.Items, 0, 1)
		thread.SkippedPlan = nil // The message has it.
		if err := service.storage.startAgentTaskLocked(id, item.CommandID); err != nil {
			return err
		}
		for i := range thread.ComposerSubmissions {
			if thread.ComposerSubmissions[i].CommandID == item.CommandID {
				thread.ComposerSubmissions[i].Status = "preparing"
			}
		}
		thread.ConfigurationLocked = true
		beginChatTurnConfiguration(thread)
		thread.Status, thread.ActiveTurnID = "running", &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		write.Messages = append(write.Messages, c.ChatMessage{ID: item.MessageID, ThreadID: id, Ordinal: thread.NextOrdinal, LogicalTurnID: logical, Role: "user", Source: execution.input.Source, Stream: "assistant", Content: item.Content, Document: item.Document, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: item.CreatedAt, UpdatedAt: chatNow()})
		thread.NextOrdinal++
		thread.MessageCount++
		return nil
	})
	if err != nil {
		return err
	}
	execution.queueCommitted = true
	delete(service.queuedBrowserRoutes, id+"\x00"+item.CommandID)
	_, err = service.publish(id)
	return err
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
				if c.IsChatSystemMessage(item.Content) {
					return sshPromptError("CHAT_QUEUED_MESSAGE_NOT_FOUND", "Only a message the user wrote can be edited.")
				}
				if thread.ComposerBlock != "" || thread.DraftRevision != *revision || hasChatDraftContent(thread.Draft, thread.DraftDocument) {
					return sshPromptError("CHAT_DRAFT_BUSY", "Send or clear the current draft before editing a queued message.")
				}
				thread.Draft, thread.DraftDocument = core.FoldChatPastes(item.Content, item.Document)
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
		service.yieldToMessageLocked(id)
		service.dispatchQueuedLocked(id, false)
	}
	return service.publish(id)
}

// dropLegacyAgentResults removes Agent results earlier versions queued as user
// messages. The Turn they reported to has ended.
func dropLegacyAgentResults(queue *c.ChatMessageQueue) bool {
	before := len(queue.Items)
	queue.Items = slices.DeleteFunc(queue.Items, func(item c.ChatQueuedMessage) bool { return item.Source == "agent-notification" })
	return len(queue.Items) != before
}
