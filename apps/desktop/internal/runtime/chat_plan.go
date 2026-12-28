package runtime

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

func recordCompletedChatPlan(thread *c.ChatThread, messages []c.ChatMessage) {
	// A child's plan is its report to the parent, not a question to the user.
	var frozen struct{ InteractionMode string }
	if thread.CreatedBy == "agent" || json.Unmarshal(thread.TurnConfiguration, &frozen) != nil || frozen.InteractionMode != "plan" {
		return
	}
	var selected *c.ChatMessage
	for i := range messages {
		message := &messages[i]
		if message.Role != "assistant" || message.Stream != "assistant" || message.Status != "done" || message.Interrupted {
			continue
		}
		if chatPlanMarkdown(*message) != "" && (selected == nil || message.Ordinal > selected.Ordinal) {
			selected = message
		}
	}
	if selected != nil {
		thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: uuid.NewString(), MessageID: selected.ID, TurnID: thread.LatestTurn.TurnID})
		if queue := thread.MessageQueue; queue != nil && len(queue.Items) != 0 {
			queue.Paused, queue.Reason = true, "plan"
		}
	}
}

func chatPlanMarkdown(message c.ChatMessage) string {
	if message.ProposedPlan {
		return strings.TrimSpace(message.Content)
	}
	_, plan, _, complete := core.ProposedPlan(message.Content)
	if complete {
		return plan
	}
	return ""
}

func (service *ChatService) dismissChatPlan(threadID, requestID string) (*c.ChatThreadSnapshot, error) {
	err := service.storage.mutateChat(threadID, func(thread *c.ChatThread, _ *chatWrite) error {
		var plan c.ChatPlanRequest
		if requestID == "" || thread.ArchivedAt != nil || thread.Status == "running" || len(thread.PlanExecution) != 0 || json.Unmarshal(thread.PendingPlanRequest, &plan) != nil || plan.ID != requestID {
			return sshPromptError("CHAT_PLAN_UNAVAILABLE", "This plan is no longer available.")
		}
		if !slices.Contains(thread.DismissedPlanMessageIDs, plan.MessageID) {
			thread.DismissedPlanMessageIDs = append(thread.DismissedPlanMessageIDs, plan.MessageID)
			if n := len(thread.DismissedPlanMessageIDs); n > 100 {
				thread.DismissedPlanMessageIDs = thread.DismissedPlanMessageIDs[n-100:]
			}
		}
		thread.PendingPlanRequest = nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	return service.publish(threadID)
}

func projectChatTaskSnapshot(thread *c.ChatThread, write *chatWrite, execution *chatExecution, event string, raw, taskState json.RawMessage, now string) {
	steps := decodeChatTaskSteps(raw)
	if steps == nil {
		return
	}
	activity := execution.activities["task-list"]
	if activity == nil {
		activity = &c.ChatActivity{ID: uuid.NewString(), ThreadID: thread.ID, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "plan", EventType: event, Status: "done", Title: "Tasks", CreatedAt: now, Payload: map[string]any{}}
		thread.NextOrdinal++
		execution.activities["task-list"] = activity
	}
	activity.Steps, _ = json.Marshal(steps)
	if event == "claude.todo.updated" && len(taskState) != 0 {
		activity.Payload["taskState"] = taskState
	}
	activity.UpdatedAt = now
	write.Activities = append(write.Activities, *activity)
}

func decodeChatTaskSteps(raw json.RawMessage) []c.ChatTaskStep {
	var values []struct {
		ID, Step, Content, Status string
	}
	if len(raw) == 0 || json.Unmarshal(raw, &values) != nil || values == nil {
		return nil
	}
	steps := make([]c.ChatTaskStep, 0, len(values))
	ids := map[string]bool{}
	for i, value := range values {
		title, id, status := value.Step, value.ID, value.Status
		if title == "" {
			title = value.Content
		}
		if id == "" {
			id = strconv.Itoa(i)
		}
		switch status {
		case "in_progress", "inProgress":
			status = "in-progress"
		case "pending", "completed", "cancelled":
		default:
			return nil
		}
		if strings.TrimSpace(title) == "" || ids[id] {
			return nil
		}
		ids[id] = true
		steps = append(steps, c.ChatTaskStep{ID: id, Title: title, Status: status})
	}
	return steps
}

type chatPlanSource struct {
	ThreadID  string `json:"threadId"`
	MessageID string `json:"messageId"`
	RequestID string `json:"requestId"`
}

type chatPlanExecution struct {
	TargetThreadID  string `json:"targetThreadId"`
	TargetMessageID string `json:"targetMessageId"`
}

func readChatPlanSource(raw json.RawMessage) (*chatPlanSource, error) {
	var doc struct {
		Source *chatPlanSource `json:"sourcePlan"`
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc.Source, nil
}

// withoutChatPlan is the document of a message that no longer carries out the
// plan it was sent for. That decision was used up; its text still names the plan.
func withoutChatPlan(raw json.RawMessage) json.RawMessage {
	if source, err := readChatPlanSource(raw); err != nil || source == nil {
		return raw
	}
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &fields)
	delete(fields, "sourcePlan")
	raw, _ = json.Marshal(fields)
	return raw
}

// reserveChatPlanLocked runs in the target's acceptance transaction.
func (s *SQLiteStorage) reserveChatPlanLocked(target *c.ChatThread, source *chatPlanSource, messageID string) (string, error) {
	unavailable := func() error {
		return sshPromptError("CHAT_PLAN_UNAVAILABLE", "This plan is no longer available for execution.")
	}
	if source.RequestID == "" || source.ThreadID == "" || source.MessageID == "" {
		return "", unavailable()
	}
	owner := target
	if source.ThreadID != target.ID {
		var err error
		owner, err = s.chatThreadLocked(source.ThreadID)
		if err != nil {
			return "", unavailable()
		}
	}
	var request c.ChatPlanRequest
	if owner.ArchivedAt != nil || owner.Status == "running" || owner.WorktreeID != target.WorktreeID ||
		owner.ProviderInstanceID == nil || target.ProviderInstanceID == nil || *owner.ProviderInstanceID != *target.ProviderInstanceID ||
		!equalChatAccounts(owner.ProviderAccountID, target.ProviderAccountID) || len(owner.PlanExecution) != 0 || json.Unmarshal(owner.PendingPlanRequest, &request) != nil ||
		request.ID != source.RequestID || request.MessageID != source.MessageID {
		return "", unavailable()
	}
	message, err := s.chatMessageLocked(source.MessageID)
	if err != nil {
		return "", err
	}
	if message == nil || message.ThreadID != owner.ID || message.LogicalTurnID != request.TurnID ||
		message.Role != "assistant" || message.Status != "done" || message.Interrupted || chatPlanMarkdown(*message) == "" {
		return "", unavailable()
	}
	content := "Proceed with the plan above."
	if owner != target {
		if target.MessageCount != 0 || target.InteractionMode != "default" {
			return "", unavailable()
		}
		content = "Implement the following plan:\n\n" + chatPlanMarkdown(*message)
	}
	owner.PlanExecution, _ = json.Marshal(chatPlanExecution{TargetThreadID: target.ID, TargetMessageID: messageID})
	if owner != target {
		if _, err := s.writeChatThreadLocked(owner); err != nil {
			return "", err
		}
	}
	target.InteractionMode = "default"
	return content, nil
}

func (s *SQLiteStorage) settleChatPlanLocked(target *c.ChatThread, input c.ChatSendInput, success bool) error {
	source, err := readChatPlanSource(input.Document)
	if err != nil || source == nil {
		return err
	}
	owner := target
	if source.ThreadID != target.ID {
		owner, err = s.chatThreadLocked(source.ThreadID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
	}
	var running chatPlanExecution
	if json.Unmarshal(owner.PlanExecution, &running) != nil || running.TargetThreadID != target.ID || running.TargetMessageID != input.MessageID {
		return nil
	}
	if message := s.resending[target.ID]; message != "" {
		// The same work goes on as another message, on the next account.
		running.TargetMessageID = message
		owner.PlanExecution, _ = json.Marshal(running)
		if owner != target {
			_, err = s.writeChatThreadLocked(owner)
		}
		return err
	}
	owner.PlanExecution = nil
	// A confirmed decision is consumed even if its implementation stops or fails.
	owner.PendingPlanRequest = nil
	if success {
		var implemented []json.RawMessage
		_ = json.Unmarshal(owner.ImplementedPlans, &implemented)
		item, _ := json.Marshal(map[string]string{"messageId": source.MessageID, "targetThreadId": target.ID, "targetMessageId": running.TargetMessageID})
		owner.ImplementedPlans, _ = json.Marshal(append(implemented, item))
	} else {
		owner.InteractionMode = "default"
		target.InteractionMode = "default"
	}
	if owner != target {
		_, err = s.writeChatThreadLocked(owner)
	}
	return err
}

func (service *ChatService) publishPlanOwner(input c.ChatSendInput) {
	if source, _ := readChatPlanSource(input.Document); source != nil && source.ThreadID != input.ThreadID {
		_, _ = service.publish(source.ThreadID)
	}
}

func equalChatAccounts(a, b json.RawMessage) bool {
	var first, second string
	_ = json.Unmarshal(a, &first)
	_ = json.Unmarshal(b, &second)
	return first == second
}
