package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

var errChatTurnComplete = errors.New("owned Chat Turn completed")

func (service *ChatService) projectCodex(execution *chatExecution, nativeID string, event codex.Message) error {
	return service.projectProviderTurn(execution, "codex", nativeID, nativeID, event)
}

// Non-Codex adapters use the Hearth thread ID to route normalized events.
// Persist native references using the bound Provider cursor instead.
func (service *ChatService) projectProviderTurn(execution *chatExecution, provider, routingID, sessionID string, event codex.Message) error {
	execution.projectionMu.Lock()
	defer execution.projectionMu.Unlock()
	var params struct {
		ThreadID  string          `json:"threadId"`
		TurnID    string          `json:"turnId"`
		ItemID    string          `json:"itemId"`
		Plan      json.RawMessage `json:"plan"`
		TaskState json.RawMessage `json:"taskState"`
		Diff      string          `json:"diff"`
		Delta     string          `json:"delta"`
		Item      map[string]any  `json:"item"`
		Turn      struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(event.Params, &params); err != nil {
		return err
	}
	if provider == "codex" {
		if params.ItemID == "" {
			params.ItemID = chatProviderString(params.Item, "id")
		}
		if err := service.codexAgents(execution, routingID, params.ThreadID, event.Method, params.ItemID, params.Delta, params.Turn.Status, params.Item); err != nil {
			return err
		}
	}
	// The shared app-server delivers only this Chat's threads, so any other
	// thread here is one of its sub-agents, including one from an earlier
	// Turn that this Turn has not seen announced yet.
	subAgentRequest := provider == "codex" && params.ThreadID != "" && codexAgentRequest(event.Method)
	if params.ThreadID != routingID && !subAgentRequest {
		return nil
	}
	if execution.messages == nil {
		execution.messages = map[string]*c.ChatMessage{}
		execution.activities = map[string]*c.ChatActivity{}
	}
	if params.ItemID == "" {
		params.ItemID, _ = params.Item["id"].(string)
	}
	now, id := chatNow(), execution.input.ThreadID
	var settledFiles []c.SourceControlDiff
	diffKey := "turn-diff:" + execution.logicalTurn
	if event.Method == "turn/completed" && execution.turnBaseline != nil {
		if execution.turnPatch != "" {
			settledFiles = turnPatchFiles(execution.turnPatch)
			snapshots := execution.turnBaseline.settle(execution.turnPatch)
			for i, file := range settledFiles {
				if snapshot, ok := snapshots[file.Path]; ok {
					snapshot.Additions, snapshot.Deletions = file.Additions, file.Deletions
					settledFiles[i] = snapshot
				}
			}
		} else if !execution.turnCaptureOverlap.Load() {
			settledFiles = execution.turnBaseline.captureEnd()
			if execution.turnCaptureOverlap.Load() {
				settledFiles = nil
			}
		}
	}

	if event.Method == "turn/diff/updated" {
		settledFiles = turnPatchFiles(params.Diff)
	}
	evidence, err := prepareTurnEvidence(settledFiles)
	if err != nil {
		return err
	}

	terminal := false
	err = service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if execution.actionQuestions {
			if event.Method != "provider.question" && event.Method != "serverRequest/resolved" {
				return errors.New("Unexpected Provider event during Composer action")
			}
		} else if thread.LatestTurn == nil || thread.LatestTurn.TurnID != execution.logicalTurn {
			return errors.New("Provider event no longer belongs to the current Chat Turn")
		}
		switch event.Method {
		case "turn/plan/updated", "opencode.todo.updated", "claude.todo.updated":
			eventType := event.Method
			if eventType == "turn/plan/updated" {
				eventType = "codex.plan.updated"
			}
			projectChatTaskSnapshot(thread, write, execution, eventType, params.Plan, params.TaskState, now)
		case "turn/diff/updated":
			// The provider sends an updated net patch for this same turn; do not
			// append intermediate patches or rebuild it from the current disk.
			key := "turn-diff:" + execution.logicalTurn
			activity := execution.activities[key]
			files := settledFiles
			if activity == nil {
				if len(files) == 0 {
					return nil
				}
				activity = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "tool", EventType: "codex.diff.updated", Status: "done", Title: "Diff", CreatedAt: now}
				execution.activities[key] = activity
				thread.NextOrdinal++
			}
			execution.turnPatch = params.Diff
			if len(params.Diff) > sourceDiffLimit {
				execution.turnPatch = ""
			}
			activity.Payload = map[string]any{"fileCount": len(files)}
			if len(files) > 0 {
				activity.Payload["firstPath"] = files[0].Path
			}
			write.EvidenceTurnID, write.Evidence = execution.logicalTurn, evidence
			activity.UpdatedAt = now
			write.Activities = append(write.Activities, *activity)
		case "turn/started":
			thread.LatestTurn.StartedAt = &now
		case "turn/completed":
			if params.Turn.ID == "" {
				return errors.New("Provider completion has no Turn identity")
			}
			state := "done"
			status := "idle"
			switch params.Turn.Status {
			case "completed":
			case "failed":
				state, status = "failed", "failed"
			case "interrupted":
				state, status = "interrupted", "interrupted"
			default:
				return errors.New("Provider completion has no terminal status")
			}
			thread.LatestTurn.State = state
			thread.LatestTurn.CompletedAt = &now
			thread.ActiveTurnID = nil
			thread.Status = status
			startedAt := thread.LatestTurn.RequestedAt
			if thread.LatestTurn.StartedAt != nil {
				startedAt = *thread.LatestTurn.StartedAt
			}
			timing, _ := json.Marshal(map[string]string{"startedAt": startedAt, "completedAt": now})
			for _, message := range execution.messages {
				if message.Stream == "assistant" && message.Phase != "commentary" {
					message.TurnTiming = timing
				}
				if message.Status == "streaming" || message.Status == "pending" {
					message.Status = "done"
					if state == "failed" {
						message.Status = "failed"
					}
					message.Interrupted = state == "interrupted"
					message.UpdatedAt = now
				}
				write.Messages = append(write.Messages, *message)
			}
			if state == "done" {
				recordCompletedChatPlan(thread, write.Messages)
			}
			if thread.MessageQueue != nil && state != "done" {
				thread.MessageQueue.Paused = true
				thread.MessageQueue.Reason = "failed"
				if state == "interrupted" {
					thread.MessageQueue.Reason = "stopped"
				}
			}
			if state == "failed" {
				detail := ""
				if params.Turn.Error != nil {
					detail = params.Turn.Error.Message
				}
				if activeWriterMessage.MatchString(detail) {
					thread.ComposerBlock = "active-writer"
				}
				write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "error", EventType: "turn.failed", Status: "failed", Title: detail, Payload: map[string]any{}, CreatedAt: now, UpdatedAt: now})
				thread.NextOrdinal++
			}
			for _, activity := range execution.activities {
				if activity.Status != "pending" && activity.Status != "running" && activity.Status != "streaming" {
					continue
				}
				activity.Status = "failed"
				if activity.Kind == "approval" || activity.Kind == "user-input" {
					activity.Status = "resolved"
				}
				if activity.Payload == nil {
					activity.Payload = map[string]any{}
				}
				activity.Payload["interrupted"] = state != "done"
				activity.UpdatedAt = now
				write.Activities = append(write.Activities, *activity)
			}
			if len(evidence) > 0 {
				write.EvidenceTurnID, write.Evidence = execution.logicalTurn, evidence
				activity := execution.activities[diffKey]
				if activity == nil {
					activity = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "tool", EventType: "codex.diff.updated", Status: "done", Title: "Diff", CreatedAt: now}
					thread.NextOrdinal++
				}
				activity.Payload = map[string]any{"fileCount": len(settledFiles), "firstPath": settledFiles[0].Path}
				activity.UpdatedAt = now
				write.Activities = append(write.Activities, *activity)
			}
			if state == "interrupted" {
				execution.mu.Lock()
				stoppedAt := execution.stoppedAt
				execution.mu.Unlock()
				recordChatUserStop(thread, write, stoppedAt)
			}
			if err := service.storage.settleChatPlanLocked(thread, execution, state == "done"); err != nil {
				return err
			}
			execution.turnCaptureActive.Store(false)
			terminal = true
		case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta", "item/plan/delta":
			if params.ItemID == "" {
				return errors.New("Provider delta has no item identity")
			}
			key := params.ItemID
			if strings.Contains(event.Method, "reasoning") {
				key += ":reasoning"
			}
			message := execution.messages[key]
			if message == nil {
				stream := "assistant"
				if strings.Contains(event.Method, "reasoning") {
					stream = "reasoning"
				}
				refs, _ := json.Marshal(map[string]any{"provider": provider, "sessionId": sessionID, "itemId": params.ItemID, "turnId": params.TurnID})
				message = &c.ChatMessage{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, BlockID: params.ItemID, NativeRefs: refs, Ordinal: thread.NextOrdinal, Role: "assistant", Source: "user", Stream: stream, Status: "streaming", CreatedAt: now, UpdatedAt: now}
				execution.messages[key] = message
				thread.NextOrdinal++
				thread.MessageCount++
			}
			if len(message.Content)+len(params.Delta) > 4*1024*1024 {
				return errors.New("Provider message exceeds the Chat content limit")
			}
			message.Content += params.Delta
			message.UpdatedAt = now
			message.LastContentAt = now
			message.ProposedPlan = event.Method == "item/plan/delta"
			write.Messages = append(write.Messages, *message)
			if message.Stream == "assistant" {
				thread.LatestTurn.AssistantMessageID = &message.ID
			}
		case "item/started", "item/completed", "provider.content.snapshot":
			kind, _ := params.Item["type"].(string)
			if kind == "userMessage" {
				return nil
			}
			if kind == "agentMessage" || kind == "reasoning" || kind == "plan" {
				key := params.ItemID
				if kind == "reasoning" {
					key += ":reasoning"
				}
				message := execution.messages[key]
				if message == nil {
					message = &c.ChatMessage{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, BlockID: params.ItemID, Ordinal: thread.NextOrdinal, Role: "assistant", Source: "user", Stream: "assistant", Status: "streaming", CreatedAt: now}
					if kind == "reasoning" {
						message.Stream = "reasoning"
					}
					execution.messages[key] = message
					thread.NextOrdinal++
					thread.MessageCount++
				}
				if text, ok := params.Item["text"].(string); ok && event.Method != "item/started" {
					message.Content = text
				}
				if phase, ok := params.Item["phase"].(string); ok {
					message.Phase = phase
				}
				message.ProposedPlan = kind == "plan"
				message.UpdatedAt = now
				if event.Method == "item/completed" {
					message.Status = "done"
				}
				write.Messages = append(write.Messages, *message)
				if message.Stream == "assistant" {
					thread.LatestTurn.AssistantMessageID = &message.ID
				}
				return nil
			}
			if params.ItemID == "" {
				return errors.New("Provider activity has no item identity")
			}
			activity := execution.activities[params.ItemID]
			if activity == nil {
				activity = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, ToolCallID: params.ItemID, Ordinal: thread.NextOrdinal, Kind: "tool", Title: kind, CreatedAt: now}
				execution.activities[params.ItemID] = activity
				thread.NextOrdinal++
			}
			activity.Status = "running"
			activity.EventType = "item.started"
			if event.Method == "item/completed" {
				activity.Status = "done"
				activity.EventType = "item.completed"
			}
			if state, _ := params.Item["status"].(string); state == "failed" {
				activity.Status = "failed"
			}
			activity.Payload = params.Item
			activity.UpdatedAt = now
			if command, ok := params.Item["command"].(string); ok {
				activity.Title = command
			}
			if detail, ok := params.Item["aggregatedOutput"].(string); ok {
				activity.Detail = detail
			}
			write.Activities = append(write.Activities, *activity)
		case "item/commandExecution/outputDelta":
			if activity := execution.activities[params.ItemID]; activity != nil {
				activity.Detail += params.Delta
				activity.UpdatedAt = now
				if len(activity.Detail) > 256*1024 {
					activity.Detail = activity.Detail[len(activity.Detail)-256*1024:]
				}
				write.Activities = append(write.Activities, *activity)
			}
		case "thread/tokenUsage/updated":
			var usage map[string]any
			if err := json.Unmarshal(event.Params, &usage); err != nil {
				return err
			}
			if tokenUsage, ok := usage["tokenUsage"].(map[string]any); ok {
				if last, ok := tokenUsage["last"].(map[string]any); ok {
					value := map[string]any{"usedTokens": last["totalTokens"]}
					var frozen struct{ ModelID string }
					if json.Unmarshal(thread.TurnConfiguration, &frozen) == nil && frozen.ModelID != "" {
						value["modelId"] = frozen.ModelID
					}
					if maxTokens, ok := tokenUsage["modelContextWindow"].(float64); ok && maxTokens > 0 {
						value["maxTokens"] = maxTokens
					}
					if total, ok := tokenUsage["total"].(map[string]any); ok {
						value["totalProcessedTokens"] = total["totalTokens"]
					}
					thread.Usage, _ = json.Marshal(value)
				}
			}
		case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/tool/requestUserInput", "provider.question", "provider.approval", "mcpServer/elicitation/request":
			// Retain the full request scope. The UI must interpret all advertised
			// choices rather than replace this with a generic allow button.
			payload := map[string]any{}
			if err := json.Unmarshal(event.Params, &payload); err != nil {
				return err
			}
			if event.Method == "mcpServer/elicitation/request" {
				// An MCP server asks for consent, such as running one of its tools.
				var choices []any
				for _, choice := range codex.ElicitationChoices(event.Params) {
					choices = append(choices, choice)
				}
				payload["availableDecisions"] = choices
			}
			kind := "approval"
			if event.Method == "item/tool/requestUserInput" || event.Method == "provider.question" {
				kind = "user-input"
				removeSecretChatQuestionDefaults(payload)
			}
			activity := c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, RequestID: string(event.ID), Ordinal: thread.NextOrdinal, Kind: kind, EventType: event.Method, Status: "pending", Title: kind, Payload: payload, CreatedAt: now, UpdatedAt: now}
			provider := chatProviderString(payload, "provider")
			if provider == "" {
				provider = "codex"
			}
			if _, exists := execution.activities["request:"+string(event.ID)]; exists {
				return nil
			}
			activity.Interaction = projectChatInteraction(activity, provider)
			execution.activities["request:"+string(event.ID)] = &activity
			thread.NextOrdinal++
			write.Activities = append(write.Activities, activity)
		case "serverRequest/resolved":
			var request struct {
				RequestID       json.RawMessage `json:"requestId"`
				Cancelled       bool            `json:"cancelled"`
				ProviderAnswers json.RawMessage `json:"providerAnswers"`
			}
			if err := json.Unmarshal(event.Params, &request); err != nil {
				return err
			}
			key := string(request.RequestID)
			if provider != "codex" {
				_ = json.Unmarshal(request.RequestID, &key)
			}
			if activity := execution.activities["request:"+key]; activity != nil && activity.Status == "pending" {
				activity.Status = "resolved"
				if activity.Kind == "user-input" && request.ProviderAnswers != nil {
					var info struct{ Questions []c.ChatQuestion }
					var ordered [][]string
					if json.Unmarshal(request.ProviderAnswers, &ordered) == nil && len(ordered) > 0 && json.Unmarshal(activity.Interaction, &info) == nil && len(info.Questions) == len(ordered) {
						safe := map[string][]string{}
						for i, q := range info.Questions {
							if !q.Secret {
								safe[q.ID] = ordered[i]
							}
						}
						activity.Payload["answers"] = safe
					}
				}
				if request.Cancelled {
					activity.Payload["cancelled"] = true
				}
				activity.UpdatedAt = now
				write.Activities = append(write.Activities, *activity)
			}
		default:
			return nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	if terminal {
		thread, readErr := service.storage.ReadChatSnapshot(id, 1, nil)
		if readErr == nil && thread.Thread.LatestTurn != nil && thread.Thread.LatestTurn.State == "done" {
			service.navigationCompletions.Store(id, execution.logicalTurn)
		}
	}
	if _, err = service.publish(id); err != nil {
		return err
	}
	if terminal {
		service.publishPlanOwner(execution.input)
		return errChatTurnComplete
	}
	return nil
}

// Use the click time, not the Provider acknowledgement, for both timeline labels.
func recordChatUserStop(thread *c.ChatThread, write *chatWrite, stoppedAt time.Time) {
	if stoppedAt.IsZero() {
		return
	}
	turn := thread.LatestTurn
	requested, err := time.Parse(time.RFC3339Nano, turn.RequestedAt)
	var duration int64
	if err == nil {
		duration = max(0, stoppedAt.Sub(requested).Milliseconds())
	}
	at := stoppedAt.UTC().Format(time.RFC3339Nano)
	write.Activities = append(write.Activities, c.ChatActivity{
		ID: "user-stop:" + thread.ID + ":" + turn.TurnID, ThreadID: thread.ID,
		TurnID: turn.TurnID, LogicalTurnID: turn.TurnID, Ordinal: thread.NextOrdinal,
		Kind: "status", EventType: "chat.turn.stopped", Status: "done", Title: "Stopped by user",
		Payload: map[string]any{"durationMs": duration}, CreatedAt: at, UpdatedAt: at,
	})
	thread.NextOrdinal++
}

func (service *ChatService) finishExecution(execution *chatExecution, id string, failure error) {
	execution.mu.Lock()
	stoppedAt, stopDone := execution.stoppedAt, execution.stopDone
	execution.mu.Unlock()
	stopped := !stoppedAt.IsZero()
	if stopped {
		// A rejected interrupt is a real failure, even if it closes the transport.
		<-stopDone
		stopped = execution.stopErr == nil
	}
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.LatestTurn == nil || thread.LatestTurn.TurnID != execution.logicalTurn || thread.LatestTurn.State != "running" {
			return nil
		}
		if errors.Is(failure, errChatTurnComplete) {
			return errors.New("completion was not durably projected")
		}
		status := "failed"
		if stopped {
			status = "interrupted"
		}
		if !stopped && chatWriterConflict(failure) {
			thread.ComposerBlock = "active-writer"
		}
		thread.Status = status
		thread.ActiveTurnID = nil
		thread.LatestTurn.State = status
		now := chatNow()
		thread.LatestTurn.CompletedAt = &now
		message, err := service.storage.chatMessageLocked(execution.input.MessageID)
		if err != nil {
			return err
		}
		if message != nil && message.ThreadID == id && message.Status == "pending" {
			message.Status = "failed"
			if stopped {
				message.Status = "done"
			}
			message.UpdatedAt = now
			write.Messages = append(write.Messages, *message)
		}
		for i := range thread.ComposerSubmissions {
			submission := &thread.ComposerSubmissions[i]
			if submission.CommandID == execution.input.CommandID {
				if stopped && submission.Dispatched {
					continue
				}
				submission.Status = "failed"
				submission.Recovery = "pending"
				if stopped || execution.input.ComposerDraft == nil || submission.Dispatched {
					submission.Recovery = "retained"
				}
				if stopped {
					submission.Status = "cancelled"
					submission.Error = ""
				} else if failure != nil {
					submission.Error = failure.Error()
				}
			}
		}
		if thread.MessageQueue != nil {
			thread.MessageQueue.Paused = true
			thread.MessageQueue.Reason = "failed"
			if stopped {
				thread.MessageQueue.Reason = "stopped"
			}
		}
		if stopped {
			recordChatUserStop(thread, write, stoppedAt)
		} else {
			detail := "The Provider connection closed before completion."
			if failure != nil {
				detail = failure.Error()
			}
			payload := map[string]any{}
			if errors.Is(failure, errOpenCodeFreeUsageLimit) {
				payload["reason"] = c.ChatFailureOpenCodeFreeUsageLimit
			} else if errors.Is(failure, errOpenCodeOutcomeUnknown) {
				payload["reason"] = c.ChatFailureOpenCodeOutcomeUnknown
			}
			write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "error", EventType: "turn.failed", Status: "failed", Title: detail, Payload: payload, CreatedAt: now, UpdatedAt: now})
			thread.NextOrdinal++
		}
		// Failed startup stays in the transcript and submission ledger. Recovery
		// into a Composer must use its current draft revision, never overwrite it.
		for _, message := range execution.messages {
			if message.Status == "streaming" || message.Status == "pending" {
				message.Status = "failed"
				if stopped {
					message.Status = "done"
				}
				message.Interrupted = stopped
				message.UpdatedAt = now
				write.Messages = append(write.Messages, *message)
			}
		}
		for _, activity := range execution.activities {
			if activity.Status == "pending" || activity.Status == "running" {
				activity.Status = "failed"
				if activity.Kind == "approval" || activity.Kind == "user-input" {
					activity.Status = "resolved"
					if activity.Payload == nil {
						activity.Payload = map[string]any{}
					}
					activity.Payload["interrupted"] = true
				}
				activity.UpdatedAt = now
				write.Activities = append(write.Activities, *activity)
			}
		}
		return service.storage.settleChatPlanLocked(thread, execution, false)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Chat projection failed: %v\n", err)
		return
	}
	_, _ = service.publish(id)
	service.publishPlanOwner(execution.input)
}

// codexAgentRequest reports whether method is a Codex server request, or its
// resolution, that a Chat answers for its sub-agents as for its own thread.
// A sub-agent's approval or question left unshown would block it until the
// Turn ends.
func codexAgentRequest(method string) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "serverRequest/resolved":
		return true
	}
	return false
}
