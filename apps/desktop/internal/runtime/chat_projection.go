package runtime

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

var errChatTurnComplete = errors.New("owned Chat Turn completed")

// Guardian warnings carry only a message, even for approval confirmations.
const codexGuardianApprovalPrefix = "Automatic approval review approved ("

func (service *ChatService) projectCodex(execution *chatExecution, nativeID string, event codex.Message) error {
	return service.projectProviderTurn(execution, "codex", nativeID, nativeID, event)
}

// Non-Codex adapters use the Hearth thread ID to route normalized events.
// Persist native references using the bound Provider cursor instead.
func (service *ChatService) projectProviderTurn(execution *chatExecution, provider, routingID, sessionID string, event codex.Message) error {
	execution.projectionMu.Lock()
	defer execution.projectionMu.Unlock()
	var params struct {
		ThreadID     string                `json:"threadId"`
		TurnID       string                `json:"turnId"`
		Notice       *c.ChatActivity       `json:"notice"`
		Background   chatBackgroundEnd     `json:"background"`
		SummaryIndex int                   `json:"summaryIndex"`
		ContentIndex int                   `json:"contentIndex"`
		Changes      []any                 `json:"changes"`
		Stdin        string                `json:"stdin"`
		ItemID       string                `json:"itemId"`
		Plan         json.RawMessage       `json:"plan"`
		TaskState    json.RawMessage       `json:"taskState"`
		Files        []c.SourceControlDiff `json:"files"`
		Edits        []fileEdit            `json:"edits"`
		Diff         *string               `json:"diff"`
		Delta        string                `json:"delta"`
		Item         map[string]any        `json:"item"`
		Turn         struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
				Info    any    `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(event.Params, &params); err != nil {
		return err
	}
	if provider == "codex" && params.ThreadID == routingID && execution.nativeTurnID != "" {
		turn := params.TurnID
		if turn == "" {
			turn = params.Turn.ID
		}
		if turn != "" && turn != execution.nativeTurnID {
			return nil
		}
	}
	failureDetail, failurePayload := "", map[string]any{}
	var turnFailure error
	if failure := params.Turn.Error; failure != nil && event.Method == "turn/completed" && params.Turn.Status == "failed" {
		// The limit's end is read under the quota's lock, whose holders also read
		// storage, so it must not wait until storage is locked below.
		failureDetail = failure.Message
		turnFailure = codexTurnFailure(failureDetail, failure.Info, execution.codexLimitReset, time.Now())
		failurePayload = chatFailurePayload(turnFailure)
	}
	// A Turn that ends at its account's limit records it before the failure
	// is written, so that write can already say what happens next.
	var limited *chatAccountSwitch
	if turnFailure != nil {
		limited = service.accountLimitReached(execution, turnFailure)
	}
	var left *c.ChatAgentRun
	if event.Method == "turn/completed" {
		left = service.settledAgentRun(execution, execution.input.ThreadID)
	}
	resend := false
	// Reviews have their own identity even when several reviews target one command.
	if provider == "codex" {
		switch event.Method {
		case "warning", "configWarning", "deprecationNotice":
			// Keep diagnostic notifications out of the transcript,
			// including generic warnings that happen to carry a thread ID.
			return nil
		case "guardianWarning":
			var notice struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(event.Params, &notice) == nil && strings.HasPrefix(notice.Message, codexGuardianApprovalPrefix) {
				return nil
			}
		case "hook/started", "hook/completed":
			var body struct{ Run map[string]any }
			if err := json.Unmarshal(event.Params, &body); err != nil {
				return err
			}
			id := chatProviderString(body.Run, "id")
			if id == "" || params.TurnID == "" || params.ThreadID != routingID {
				return nil
			}
			// Codex reuses handler IDs when a hook fires repeatedly in one turn.
			key := fmt.Sprintf("codex-hook:%s:%v", id, body.Run["startedAt"])
			if execution.hookInstances == nil {
				execution.hookInstances = map[string]int{}
			}
			index := execution.hookInstances[key]
			params.ItemID = fmt.Sprintf("%s:%d", key, index)
			if prev := execution.activities[params.ItemID]; prev != nil && prev.Status != "running" && event.Method == "hook/started" {
				index++
				execution.hookInstances[key] = index
				params.ItemID = fmt.Sprintf("%s:%d", key, index)
			}
			body.Run["type"] = "hookRun"
			params.Item = body.Run
			if event.Method == "hook/started" {
				event.Method = "item/started"
			} else {
				event.Method = "item/completed"
			}
		case "item/autoApprovalReview/started":
			// Wait for the outcome so a successful review never creates a timeline row.
			return nil
		case "item/autoApprovalReview/completed", "autoApprovalReview/strictReviewRequired":
			var fields map[string]any
			if err := json.Unmarshal(event.Params, &fields); err != nil {
				return err
			}
			key := chatProviderString(fields, "reviewId")
			if key == "" {
				key = fmt.Sprint(fields["startedAtMs"])
			}
			params.ItemID = "codex-review:" + key
			fields["type"] = "approvalReview"
			if event.Method == "autoApprovalReview/strictReviewRequired" {
				fields["type"] = "strictReview"
			}
			review := accountObject(fields["review"])
			fields["status"] = review["status"]
			params.Item = fields
			event.Method = "item/completed"
		}
		if isApprovedCodexReview(params.Item) {
			return nil
		}
	}
	if provider == "codex" {
		if params.ItemID == "" {
			params.ItemID = chatProviderString(params.Item, "id")
		}
		if err := service.codexAgents(execution, routingID, params.ThreadID, event.Method, params.ItemID, params.Delta, params.Turn.Status, params.Item); err != nil {
			return err
		}
	}
	if provider == "codex" && params.ThreadID == routingID && event.Method == "item/completed" && params.Item["type"] == "imageGeneration" && chatProviderString(params.Item, "result") == "" {
		if raw := codexGeneratedImage(execution.codexHome, routingID, chatProviderString(params.Item, "savedPath")); raw != "" {
			params.Item["result"] = raw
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
	if provider == "codex" && event.Method == "item/completed" && params.Item["type"] == "userMessage" {
		if err := service.confirmDirect(execution, chatProviderString(params.Item, "clientId", "id")); err != nil {
			return err
		}
	}

	now, id := chatNow(), execution.input.ThreadID
	// Index and compress large net patches before taking the SQLite write lock.
	netDiff := provider == "codex" && event.Method == "turn/diff/updated" && params.Diff != nil || provider != "codex" && event.Method == "provider.turnDiff"
	var evidence []storedTurnEvidence
	if netDiff {
		files := params.Files
		if provider == "codex" {
			files = turnPatchFiles(*params.Diff)
		}
		clean := files[:0]
		for _, file := range files {
			place := execution.place(file.Path)
			file.Path, file.Checkout, file.PreviousPath = place.path, place.checkout, execution.beside(place, file.PreviousPath)
			if file.Path != "" {
				clean = append(clean, file)
			}
		}
		var err error
		if evidence, err = prepareTurnEvidence(clean); err != nil {
			return err
		}
	}
	edits, edited, err := execution.recordEdits(params.Edits)
	if err != nil {
		return err
	}
	terminal := false
	var delta c.ChatUpdatedEvent
	err = service.storage.mutateChatWithDelta(id, func(thread *c.ChatThread, write *chatWrite) error {
		if execution.actionQuestions {
			if event.Method != "provider.question" && event.Method != "serverRequest/resolved" {
				return errors.New("Unexpected Provider event during Composer action")
			}
		} else if thread.LatestTurn == nil || thread.LatestTurn.TurnID != execution.logicalTurn {
			return errors.New("Provider event no longer belongs to the current Chat Turn")
		}
		if edited {
			execution.writeTurnFiles(thread, write, edits, now)
		}
		switch event.Method {
		case "claude.denied":
			if a := execution.activities[params.ItemID]; a != nil && a.Kind == "tool" && a.Status != "done" {
				a.Status, a.EventType, a.UpdatedAt = "declined", "item.completed", now
				if a.Tool != nil {
					a.Tool.Terminal = true
				}
				write.Activities = append(write.Activities, *a)
			}
			return nil
		case "opencode.questionResult":
			var a *c.ChatActivity
			for _, existing := range execution.activities {
				if existing.ItemID == params.ItemID && existing.Kind == "user-input" {
					a = existing
					break
				}
			}
			if a == nil {
				a = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, ToolCallID: params.ItemID, Ordinal: thread.NextOrdinal, Kind: "user-input", EventType: event.Method, Status: "unknown", CreatedAt: now, Payload: map[string]any{"questions": chatProviderObject(params.Item, "input")["questions"]}}
				a.Interaction = projectChatInteraction(*a, provider)
				thread.NextOrdinal++
				execution.activities[params.ItemID] = a
			}
			// Preserve recovered answers while request/reply still owns the live buttons.
			pending := a.Status == "pending"
			applyOpenCodeAnswers(a, params.Item)
			if pending {
				a.Status = "pending"
			}
			a.UpdatedAt = now
			write.Activities = append(write.Activities, *a)
		case "claude.answeredQuestion":
			a := &c.ChatActivity{ID: uuid.NewString(), Kind: "user-input", Status: "unknown", ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, ToolCallID: params.ItemID, Ordinal: thread.NextOrdinal, EventType: event.Method, CreatedAt: now, UpdatedAt: now, Payload: map[string]any{"questions": params.Item["questions"]}}
			a.Interaction = projectChatInteraction(*a, "claude")
			applyClaudeQuestionAnswers(a, params.Item, params.Item["failed"] == true)
			execution.activities[params.ItemID] = a
			thread.NextOrdinal++
			write.Activities = append(write.Activities, *a)
			return nil
		case "claude.notice":
			a := params.Notice
			if provider != "claude" || a == nil || a.ItemID == "" || execution.activities[a.ItemID] != nil {
				return nil
			}
			a.ID, a.ThreadID, a.TurnID, a.LogicalTurnID = uuid.NewString(), id, execution.logicalTurn, execution.logicalTurn
			a.Ordinal, a.EventType, a.CreatedAt, a.UpdatedAt = thread.NextOrdinal, event.Method, now, now
			thread.NextOrdinal++
			execution.activities[a.ItemID] = a
			write.Activities = append(write.Activities, *a)
			return nil
		case "provider.background":
			a := execution.activities[params.ItemID]
			if a != nil && a.Tool != nil && a.Payload["backgroundStatus"] == "running" && a.Payload["backgroundTaskId"] == params.Background.TaskID {
				params.Background.settle(a)
				write.Activities = append(write.Activities, *a)
			}
			return nil
		case "claude.tool_use_summary":
			if summary := claudeGroupSummary(params.Item); summary != nil {
				for _, id := range summary.CallIDs {
					if a := execution.activities[id]; a == nil || a.Kind != "tool" {
						return nil
					}
				}
				a := execution.activities[summary.CallIDs[0]]
				a.GroupSummary = summary
				a.UpdatedAt = now
				write.Activities = append(write.Activities, *a)
			}
			return nil
		case "claude.tool_progress":
			elapsed, ok := params.Item["elapsed_time_seconds"].(float64)
			if a := execution.activities[params.ItemID]; ok && elapsed >= 0 && a != nil && a.Kind == "tool" && a.Status == "running" {
				a.Payload["elapsedTimeSeconds"] = elapsed
				a.UpdatedAt = now
				write.Activities = append(write.Activities, *a)
			}
			return nil
		case "provider.notice":
			a := execution.activities[params.ItemID]
			if a == nil {
				a = &c.ChatActivity{ID: uuid.NewString(), ItemID: params.ItemID, ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, CreatedAt: now}
				thread.NextOrdinal++
				execution.activities[params.ItemID] = a
			}
			a.Kind = chatProviderString(params.Item, "kind")
			a.Status = chatProviderString(params.Item, "status")
			a.Title = chatProviderString(params.Item, "title")
			a.Detail = chatProviderString(params.Item, "message")
			if reason := chatProviderString(params.Item, "reason"); reason != "" {
				a.Payload = map[string]any{"reason": reason}
			}
			a.UpdatedAt = now
			write.Activities = append(write.Activities, *a)
		case "pi.compactionRetry":
			if a := execution.activities[params.ItemID]; a != nil && a.Kind == "compaction" && a.Status == "running" {
				a.Detail = chatProviderString(params.Item, "message")
				a.UpdatedAt = now
				write.Activities = append(write.Activities, *a)
			}
		case "pi.nestedTool":
			a := execution.activities[params.ItemID]
			if a == nil || a.Tool == nil || a.Tool.Terminal {
				return nil
			}
			key := chatProviderString(params.Item, "id")
			nested := chatProviderObject(a.Payload, "nestedTools")
			if nested == nil {
				nested = map[string]any{}
				a.Payload["nestedTools"] = nested
			}
			if len(nested) >= 100 && nested[key] == nil {
				return nil
			}
			if prior := chatProviderObject(nested, key); prior != nil && prior["status"] != "running" && params.Item["status"] == "running" {
				return nil
			}
			nested[key] = privateChatPayload(params.Item)
			write.streaming = a.Status == "running"
			a.UpdatedAt = now
			write.Activities = append(write.Activities, *a)
		case "provider.retry":
			a := execution.activities[params.ItemID]
			if a == nil {
				a = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, Ordinal: thread.NextOrdinal, Kind: "retry", EventType: event.Method, CreatedAt: now}
				thread.NextOrdinal++
				execution.activities[params.ItemID] = a
			}
			a.Status = "resolved"
			if params.Item["type"] == "retry" {
				a.Status = "running"
			}
			a.Payload = map[string]any{"attempt": params.Item["attempt"], "next": params.Item["next"], "maxAttempts": params.Item["maxAttempts"]}
			a.Detail = chatProviderString(params.Item, "message")
			a.UpdatedAt = now
			write.Activities = append(write.Activities, *a)
		case "provider.compaction":
			a := execution.activities[params.ItemID]
			if a == nil {
				a = &c.ChatActivity{ID: uuid.NewString(), ItemID: params.ItemID, ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "compaction", Payload: map[string]any{"trigger": "auto"}, CreatedAt: now}
				thread.NextOrdinal++
				execution.activities[params.ItemID] = a
			} else if a.Status != "running" {
				return nil
			}
			a.Status = chatProviderString(params.Item, "status")
			a.EventType = "context.compaction." + a.Status
			if a.Status == "running" {
				a.EventType = "context.compaction.started"
			}
			a.Detail = chatProviderString(params.Item, "detail")
			a.UpdatedAt = now
			write.Activities = append(write.Activities, *a)
		case "turn/plan/updated", "opencode.todo.updated", "claude.todo.updated", "grok.todo.updated":
			eventType := event.Method
			if eventType == "turn/plan/updated" {
				eventType = "codex.plan.updated"
			}
			projectChatTaskSnapshot(thread, write, execution, eventType, params.Plan, params.TaskState, now)
		case "turn/diff/updated", "provider.turnDiff":
			if netDiff {
				execution.recordNetDiff(thread, write, evidence, now)
			}
		case "guardianWarning", "model/rerouted":
			var body map[string]any
			if err := json.Unmarshal(event.Params, &body); err != nil {
				return err
			}
			detail := chatProviderString(body, "message")
			if event.Method == "model/rerouted" {
				detail = chatProviderString(body, "fromModel") + " → " + chatProviderString(body, "toModel")
			}
			if detail != "" {
				write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, LogicalTurnID: execution.logicalTurn, TurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "warning", Status: "done", EventType: event.Method, Detail: detail, CreatedAt: now, UpdatedAt: now})
				thread.NextOrdinal++
			}
		case "turn/started":
			// A Turn continued for its Agents keeps the time it started.
			if thread.LatestTurn.StartedAt == nil {
				thread.LatestTurn.StartedAt = &now
			}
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
			thread.AgentRun = cmp.Or(left, thread.AgentRun)
			thread.LatestTurn.State = state
			thread.LatestTurn.CompletedAt = &now
			thread.ActiveTurnID = nil
			thread.Status = status
			if _, err := service.storage.settleAgentTurnLocked(thread, execution.logicalTurn, state == "done"); err != nil {
				return err
			}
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
				if limited != nil {
					limited.queuePaused = thread.MessageQueue.Paused
				}
				thread.MessageQueue.Paused = true
				thread.MessageQueue.Reason = "failed"
				if state == "interrupted" {
					thread.MessageQueue.Reason = "stopped"
				}
			}
			if state == "failed" {
				if activeWriterMessage.MatchString(failureDetail) {
					thread.ComposerBlock = "active-writer"
				}
				write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "error", EventType: "turn.failed", Status: "failed", Title: failureDetail, Payload: failurePayload, CreatedAt: now, UpdatedAt: now})
				thread.NextOrdinal++
				if limited != nil {
					var err error
					if resend, err = limited.applyLocked(service.storage, thread, write, execution); err != nil {
						return err
					}
				}
			}
			for _, activity := range execution.activities {
				if activity.Payload["backgroundStatus"] == "running" {
					// A settled turn cannot vouch for the final state of its child process.
					activity.Status = "unknown"
					activity.UpdatedAt = now
					if provider == "grok" && state != "done" {
						// Grok's process ended with the turn, and the command with it.
						chatBackgroundEnd{Status: "interrupted"}.settle(activity)
					}
					write.Activities = append(write.Activities, *activity)
					continue
				}
				if activity.Status != "pending" && activity.Status != "running" && activity.Status != "streaming" {
					continue
				}
				activity.Status = "failed"
				if activity.Kind == "compaction" && state != "failed" || provider == "codex" && activity.Kind == "hook-run" {
					activity.Status = "interrupted"
				}
				if activity.Kind == "tool" {
					activity.Status = "unknown"
					if state == "interrupted" {
						activity.Status = "interrupted"
					}
				}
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
			if state == "interrupted" {
				execution.mu.Lock()
				stoppedAt := execution.stoppedAt
				execution.mu.Unlock()
				recordChatUserStop(thread, write, stoppedAt)
			}
			if err := service.storage.settleChatPlanLocked(thread, execution.input, state == "done"); err != nil {
				return err
			}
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
			// The first visible text can change navigation or add a row. Keep
			// that transition on the snapshot path.
			write.streaming = message != nil && strings.TrimSpace(message.Content) != ""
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
			if provider == "codex" && message.Status == "done" {
				return nil
			}
			if len(message.Content)+len(params.Delta) > 4*1024*1024 {
				return errors.New("Provider message exceeds the Chat content limit")
			}
			if provider == "codex" && message.Stream == "reasoning" {
				if execution.reasoning == nil {
					execution.reasoning = map[string]*codexReasoning{}
				}
				parts := execution.reasoning[key]
				if parts == nil {
					parts = &codexReasoning{}
					execution.reasoning[key] = parts
				}
				index := params.ContentIndex
				summary := event.Method == "item/reasoning/summaryTextDelta"
				if summary {
					index = params.SummaryIndex
				}
				if err := parts.append(summary, index, params.Delta); err != nil {
					return err
				}
				message.Content = parts.text()
			} else {
				message.Content += params.Delta
			}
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
				text, hasText := params.Item["text"].(string)
				write.streaming = event.Method == "provider.content.snapshot" && message != nil &&
					message.Status == "streaming" && strings.TrimSpace(message.Content) != "" && strings.TrimSpace(text) != ""
				if message == nil {
					message = &c.ChatMessage{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, BlockID: params.ItemID, Ordinal: thread.NextOrdinal, Role: "assistant", Source: "user", Stream: "assistant", Status: "streaming", CreatedAt: now}
					if kind == "reasoning" {
						message.Stream = "reasoning"
					}
					execution.messages[key] = message
					thread.NextOrdinal++
					thread.MessageCount++
				}
				if hasText && event.Method != "item/started" {
					message.Content = text
				}
				if kind == "reasoning" && provider == "codex" && event.Method == "item/completed" {
					if text := codexReasoningText(params.Item); text != "" {
						message.Content = text
					}
					delete(execution.reasoning, key)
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
			if provider == "codex" && kind == "functionCallOutput" {
				owner := chatProviderString(params.Item, "callId", "toolCallId", "id")
				if original := execution.activities[owner]; original != nil && original.Payload != nil && (original.Payload["type"] == "dynamicToolCall" || original.Payload["type"] == "mcpToolCall") {
					original.Payload["functionOutput"] = params.Item["output"]
					decodeCodexActivity(original, original.Payload, original.Tool != nil && original.Tool.Terminal)
					original.UpdatedAt = now
					write.Activities = append(write.Activities, *original)
					return nil
				}
			}
			activity := execution.activities[params.ItemID]
			// A tool that was running and still is only refreshes its own row.
			write.streaming = provider != "codex" && event.Method == "item/started" && activity != nil && activity.Status == "running" && activity.Tool != nil
			if provider == "codex" && isCodexPhaseTool(params.Item) {
				if phase := codexPhaseMarker(params.Item); phase != nil {
					if activity != nil {
						return nil
					}
					execution.toolPhase = phase
					a := &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, Ordinal: thread.NextOrdinal, Kind: "tool-phase", Phase: phase, Status: "done", CreatedAt: now, UpdatedAt: now}
					execution.activities[params.ItemID] = a
					thread.NextOrdinal++
					write.Activities = append(write.Activities, *a)
				}
				return nil
			}
			if activity != nil && activity.Kind == "tool-phase" {
				return nil
			}
			if activity == nil {
				phase := reportedToolPhase(params.Item)
				if phase == nil {
					phase = execution.toolPhase
				}
				activity = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, ItemID: params.ItemID, ToolCallID: params.ItemID, Phase: phase, Ordinal: thread.NextOrdinal, Kind: "tool", Title: kind, CreatedAt: now}
				execution.activities[params.ItemID] = activity
				thread.NextOrdinal++
			}
			if phase := reportedToolPhase(params.Item); phase != nil && activity.Phase == nil {
				activity.Phase = phase
			}
			if event.Method == "item/started" && activity.EventType == "item.completed" && activity.Payload["type"] == kind {
				return nil
			}
			if provider == "codex" && event.Method == "item/started" && activity.Tool != nil && activity.Tool.Terminal && activity.Payload["type"] == kind {
				return nil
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
			if provider == "codex" {
				if prior := activity.Payload; prior != nil {
					if _, ok := params.Item["changes"]; (!ok || event.Method == "item/started" && len(historyRows(params.Item["changes"])) == 0) && prior["changes"] != nil {
						params.Item["changes"] = prior["changes"]
					}
					if prior["type"] == "functionCallOutput" && (kind == "dynamicToolCall" || kind == "mcpToolCall") {
						params.Item["functionOutput"] = prior["output"]
					}
					if prior["functionOutput"] != nil {
						params.Item["functionOutput"] = prior["functionOutput"]
					}
					if prior["terminalInput"] != nil {
						params.Item["terminalInput"] = prior["terminalInput"]
					}
				}
				if kind == "imageView" {
					if params.TurnID != "" {
						activity.NativeTurnID = params.TurnID
					} else if activity.NativeTurnID == "" {
						activity.NativeTurnID = execution.nativeTurnID
					}
				}
				decodeCodexActivity(activity, params.Item, event.Method == "item/completed")
			}
			if provider != "codex" && kind == "tool" {
				if params.Item["input"] == nil && activity.Payload != nil {
					params.Item["input"] = activity.Payload["input"]
				}
				name := chatProviderString(params.Item, "command")
				if name == "" {
					name = activity.Title
					params.Item["command"] = name
				}
				activity.Tool = setProviderToolAction(params.Item, provider, name, params.Item["input"])
				activity.Tool.Terminal = event.Method == "item/completed"
				activity.Title = name
				params.Item["toolName"] = name
				delete(params.Item, "command")
				if result := params.Item["result"]; result != nil {
					activity.Detail = historyText(result)
					params.Item["result"] = map[string]any{"structured": result}
				} else if detail := chatProviderString(params.Item, "error"); detail != "" {
					activity.Detail = detail
				}
				switch chatProviderString(params.Item, "status") {
				case "pending", "declined", "interrupted", "timedOut":
					activity.Status = chatProviderString(params.Item, "status")
				}
				if part := chatProviderObject(params.Item, "nativePart"); provider == "opencode" && part != nil {
					delete(params.Item, "nativePart")
					activity.Payload = params.Item
					applyOpenCodeTool(activity, part)
				}
				if provider == "pi" || provider == "antigravity" || provider == "grok" {
					if nested := activity.Payload["nestedTools"]; nested != nil {
						params.Item["nestedTools"] = nested
					}
					activity.Payload = params.Item
					result := chatProviderObject(chatProviderObject(params.Item, "result"), "structured")
					applyPiToolResult(activity, result)
					if task := grokBackgroundTask(result); provider == "grok" && task != "" {
						startBackground(activity, task)
						params.Item["backgroundSession"] = sessionID
					}
				}
				if provider == "claude" && event.Method == "item/completed" {
					if elapsed, ok := activity.Payload["elapsedTimeSeconds"].(float64); ok {
						params.Item["elapsedTimeSeconds"] = elapsed
					}
					metadata := chatProviderObject(params.Item, "claudeResult")
					delete(params.Item, "claudeResult")
					activity.Payload = params.Item
					applyClaudeResult(activity, chatProviderObject(params.Item, "result")["structured"], metadata)
					if params.Item["backgroundStatus"] == "running" {
						params.Item["backgroundSession"] = sessionID
					}
				}
			}
			if tool := execution.browserSource.tool(provider, params.Item); tool != "" {
				activity.BrowserTool = tool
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
			if provider == "codex" && event.Method == "item/completed" && kind == "fileChange" && params.Item["status"] == "completed" {
				var files []fileEdit
				for _, raw := range historyRows(params.Item["changes"]) {
					files = append(files, codexFileEdit(accountObject(raw)))
				}
				evidence, changed, err := execution.recordEdits(files)
				if changed {
					execution.writeTurnFiles(thread, write, evidence, now)
				}
				return err
			}
		case "item/fileChange/patchUpdated", "item/commandExecution/terminalInteraction", "item/fileChange/outputDelta", "item/commandExecution/outputDelta":
			if activity := execution.activities[params.ItemID]; activity != nil && event.Method != "item/fileChange/patchUpdated" {
				kind, _ := activity.Payload["type"].(string)
				write.streaming = activity.Kind == "tool" && activity.Status == "running" && (kind == "commandExecution" || kind == "fileChange") &&
					(activity.Tool != nil || activity.Payload["toolName"] == nil)
			}
			if provider == "codex" && params.ItemID != "" && execution.activities[params.ItemID] == nil {
				kind := "commandExecution"
				if strings.HasPrefix(event.Method, "item/fileChange/") {
					kind = "fileChange"
				}
				execution.activities[params.ItemID] = &c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, ItemID: params.ItemID, ToolCallID: params.ItemID, Phase: execution.toolPhase, Kind: "tool", Title: kind, Status: "running", CreatedAt: now, Payload: map[string]any{"type": kind}}
				thread.NextOrdinal++
			}
			if activity := execution.activities[params.ItemID]; activity != nil {
				if activity.Tool != nil && activity.Tool.Terminal {
					return nil
				}
				switch event.Method {
				case "item/fileChange/patchUpdated":
					activity.Payload["changes"] = params.Changes
					decodeCodexActivity(activity, activity.Payload, false)
				case "item/commandExecution/terminalInteraction":
					prior, _ := activity.Payload["terminalInput"].(string)
					input := prior + params.Stdin
					if len(input) > 256*1024 {
						input = input[len(input)-256*1024:]
					}
					activity.Payload["terminalInput"] = input
				default:
					activity.Detail += params.Delta
				}
				activity.UpdatedAt = now
				if len(activity.Detail) > 256*1024 {
					activity.Detail = activity.Detail[len(activity.Detail)-256*1024:]
				}
				write.Activities = append(write.Activities, *activity)
			}
		case "thread/tokenUsage/updated":
			write.streaming = true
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
					thread.Usage, _ = json.Marshal(value)
				}
			}
		case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "provider.question", "provider.approval", "mcpServer/elicitation/request":
			// Retain the full request scope. The UI must interpret all advertised
			// choices rather than replace this with a generic allow button.
			payload := map[string]any{}
			if err := json.Unmarshal(event.Params, &payload); err != nil {
				return err
			}
			if event.Method == "item/permissions/requestApproval" {
				payload["availableDecisions"] = []any{"accept", "acceptForSession", "decline"}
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
				Expired         bool            `json:"expired"`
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
					storeOrderedAnswers(activity, request.ProviderAnswers)
				}
				if provider == "opencode" && (activity.Kind == "approval" || activity.Kind == "user-input") {
					var decision string
					if json.Unmarshal(request.ProviderAnswers, &decision) == nil && decision != "" {
						activity.Payload["decision"] = decision
					}
				}
				if request.Cancelled && activity.Payload["answers"] == nil {
					activity.Payload["cancelled"] = true
					if provider == "opencode" || request.Expired {
						activity.Payload["expired"] = true
					}
				}
				activity.UpdatedAt = now
				write.Activities = append(write.Activities, *activity)
			}
		default:
			return nil
		}
		return nil
	}, &delta)
	if err != nil {
		if resend {
			service.storage.endResend(id)
		}
		return err
	}
	if terminal {
		thread, readErr := service.storage.ReadChatSnapshot(id, 1, nil)
		if readErr == nil && thread.Thread.LatestTurn != nil && thread.Thread.LatestTurn.State == "done" {
			service.navigationCompletions.Store(id, execution.logicalTurn)
		}
	}
	if delta.BaseSequence != nil {
		if _, err = service.events.Publish(c.RuntimeEvent{Type: delta.Type, ChatUpdated: &delta}); err != nil {
			return err
		}
		// Managed watches read the child's committed transcript. Native agent
		// metadata changes still arrive through their own snapshot events.
		service.publishStreamingAgentWatches(delta.Thread, delta.Sequence)
		for _, a := range delta.Activities {
			// Output of the call the row already shows changes nothing there.
			if shown, _ := service.agentRows.Load(id); a.Kind == "tool" && (shown == nil || !strings.HasSuffix(shown.(string), a.ID)) {
				service.publishAgentRow(delta.Thread)
				break
			}
		}
	} else if _, err = service.publish(id); err != nil {
		return err
	}
	if resend {
		execution.resending.Store(true)
		go service.resendAfterAccountSwitch(execution, id, limited)
	}
	if terminal {
		service.publishPlanOwner(execution.input)
		return errChatTurnComplete
	}
	return nil
}

// Measure the stop notice's duration at the time of the click.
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
		stopped = execution.stopFailure() == nil
	}
	service.mu.Lock()
	closing := service.closed && !stopped && !errors.Is(failure, errChatTurnComplete)
	service.mu.Unlock()
	var limited *chatAccountSwitch
	if !stopped && !closing {
		limited = service.accountLimitReached(execution, failure)
	}
	resend, unsent := false, false
	var left *c.ChatAgentRun
	if !errors.Is(failure, errChatTurnComplete) {
		left = service.settledAgentRun(execution, id)
	}
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.LatestTurn == nil || thread.LatestTurn.TurnID != execution.logicalTurn || thread.LatestTurn.State != "running" {
			return nil
		}
		thread.AgentRun = cmp.Or(left, thread.AgentRun)
		if closing {
			// Hearth ended this Turn by closing, which is no failure of the agent. The
			// next start marks it as interrupted. Keep what has arrived until now.
			for _, message := range execution.messages {
				if message.Status == "streaming" {
					write.Messages = append(write.Messages, *message)
				}
			}
			for _, activity := range execution.activities {
				if activity.Status == "pending" || activity.Status == "running" {
					write.Activities = append(write.Activities, *activity)
				}
			}
			return nil
		}
		if agent, ok := thread.AgentTurnState(); ok && agent.Phase == c.ChatAgentTurnWaiting && errors.Is(failure, errChatTurnComplete) {
			// The Provider Turn completed; the logical Turn waits for its Agents.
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
		if _, err := service.storage.settleAgentTurnLocked(thread, execution.logicalTurn, false); err != nil {
			return err
		}
		now := chatNow()
		thread.LatestTurn.CompletedAt = &now
		message, err := service.storage.chatMessageLocked(execution.input.MessageID)
		if err != nil {
			return err
		}
		if message != nil && message.ThreadID == id && message.Status == "pending" {
			message.Status = "failed"
			if stopped && !message.Direct {
				message.Status = "done"
			}
			if message.Direct {
				for _, submission := range thread.ComposerSubmissions {
					if submission.CommandID == execution.input.CommandID {
						message.ReceiptUnknown = submission.Dispatched
						break
					}
				}
			}
			unsent = message.Status == "failed"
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
			if limited != nil {
				limited.queuePaused = thread.MessageQueue.Paused
			}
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
			write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "error", EventType: "turn.failed", Status: "failed", Title: detail, Payload: chatFailurePayload(failure), CreatedAt: now, UpdatedAt: now})
			thread.NextOrdinal++
			if limited != nil {
				if resend, err = limited.applyLocked(service.storage, thread, write, execution); err != nil {
					return err
				}
			}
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
				if activity.Kind == "compaction" && stopped || activity.Kind != "compaction" && (activity.Tool != nil || activity.Kind == "hook-run") {
					activity.Status = "interrupted"
				}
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
		return service.storage.settleChatPlanLocked(thread, execution.input, false)
	})
	if err != nil {
		if resend {
			service.storage.endResend(id)
		}
		fmt.Fprintf(os.Stderr, "Chat projection failed: %v\n", err)
		return
	}
	_, _ = service.publish(id)
	service.publishPlanOwner(execution.input)
	if resend {
		execution.resending.Store(true)
		go service.resendAfterAccountSwitch(execution, id, limited)
	} else if unsent && execution.input.Source == "agent-notification" && service.notificationUnsent != nil {
		service.notificationUnsent(execution.input.MessageID)
	}
}

// codexAgentRequest reports whether method is a Codex server request, or its
// resolution, that a Chat answers for its sub-agents as for its own thread.
// A sub-agent's approval or question left unshown would block it until the
// Turn ends.
func codexAgentRequest(method string) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "serverRequest/resolved":
		return true
	}
	return false
}

func storeOrderedAnswers(a *c.ChatActivity, raw json.RawMessage) bool {
	var shape struct{ Questions []c.ChatQuestion }
	var ordered [][]string
	if json.Unmarshal(raw, &ordered) != nil || len(ordered) == 0 || json.Unmarshal(a.Interaction, &shape) != nil || len(shape.Questions) != len(ordered) {
		return false
	}
	safe := map[string][]string{}
	for i, q := range shape.Questions {
		if !q.Secret {
			safe[q.ID] = ordered[i]
		}
	}
	a.Payload["answers"] = safe
	return true
}
