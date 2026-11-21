package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"
)

func (p *chatProviderTurn) runClaude(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	mode := map[string]string{"provider-default": "default", "claude-default": "default", "claude-accept-edits": "acceptEdits", "claude-auto": "auto", "claude-bypass": "bypassPermissions"}[p.thread.RuntimeMode]
	if mode == "" {
		return errors.New("Claude permission mode is unavailable")
	}
	if p.thread.InteractionMode == "plan" {
		mode = "plan"
	}
	p.env["CLAUDE_CODE_ENTRYPOINT"] = "hearth"
	p.env["CLAUDE_CODE_ENABLE_TODO_TOOLS"] = "1"
	p.env["CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS"] = "1"
	args := append(append([]string{}, p.config.LaunchArgs...), "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--permission-prompt-tool", "stdio", "--permission-mode", mode, "--model", p.selection.Model)
	if p.claudeFork != nil {
		args = append(args, "--resume", p.claudeFork.SessionID, "--resume-session-at", p.claudeFork.NativeID, "--fork-session", "--session-id", p.resume)
	} else if p.resume != "" {
		args = append(args, "--resume", p.resume)
	}
	cmd, in, out, err := startCatalogCommand(ctx, p.config.BinaryPath, args, p.options())
	if err != nil {
		return err
	}
	defer p.service.resources.observeProcess(p.thread.WorkspaceID, "chat", p.thread.Title, func() int { return cmd.Process.Pid })()
	defer func() { cancel(); _ = in.Close(); _ = cmd.Wait() }()
	var writeMu sync.Mutex
	send := func(message map[string]any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return json.NewEncoder(in).Encode(message)
	}
	controls := func(id string, response map[string]any) error {
		return send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": response}})
	}
	initID := uuid.NewString()
	if err = send(map[string]any{"type": "control_request", "request_id": initID, "request": map[string]any{"subtype": "initialize"}}); err != nil {
		return err
	}
	blocks := []map[string]any{}
	for _, input := range p.input {
		switch input.Type {
		case "text":
			blocks = append(blocks, map[string]any{"type": "text", "text": input.Text})
		case "image":
			meta, data, ok := strings.Cut(input.URL, ",")
			if !ok || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
				return errors.New("Invalid Claude image")
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64"), "data": data}})
		}
	}
	promptSent, accepted := false, false
	messageID := ""
	lastAssistant := ""
	lastUsage := -1.0
	toolCalls := map[string]map[string]any{}
	tasks := p.previousTaskSnapshot()
	visibleTasks := map[string]bool{}
	projectedTools := map[string]bool{}
	agentAliases := map[string]string{}
	for out.Scan() {
		var event map[string]any
		if err = json.Unmarshal(out.Bytes(), &event); err != nil {
			return err
		}
		kind := chatProviderString(event, "type")
		// Initialization identifies the session. A root turn event confirms that
		// Claude actually accepted the prompt in that session.
		turnEvent := kind == "assistant" && event["error"] == nil || kind == "stream_event" && chatProviderObject(event, "event")["type"] == "message_start" ||
			kind == "control_request" && chatProviderObject(event, "request")["subtype"] == "can_use_tool" ||
			kind == "result" && event["subtype"] == "success" && event["is_error"] != true
		if !accepted && event["parent_tool_use_id"] == nil && turnEvent {
			if !promptSent || p.boundSessionID == "" || (event["session_id"] != nil && event["session_id"] != p.boundSessionID) {
				return errors.New("Claude did not confirm the selected session")
			}
			if err = p.started(); err != nil {
				return err
			}
			accepted = true
		}
		if err = p.claudeAgent(event, agentAliases); err != nil {
			return err
		}
		switch chatProviderString(event, "type") {
		case "control_response":
			response := chatProviderObject(event, "response")
			if chatProviderString(response, "request_id") != initID {
				continue
			}
			if chatProviderString(response, "subtype") != "success" {
				return errors.New("Claude CLI initialization failed")
			}
			if command := p.command; command != "" {
				catalog := chatProviderObject(response, "response")
				rows, _ := catalog["commands"].([]any)
				valid := false
				for _, row := range rows {
					item, _ := row.(map[string]any)
					if item["name"] == command {
						valid = true
						break
					}
				}
				if !valid {
					return errors.New("The Claude command is unavailable in this Workspace")
				}
			}
			err = send(map[string]any{"type": "user", "session_id": p.resume, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": blocks}})
			promptSent = err == nil
		case "commands_changed", "system":
			if event["type"] == "commands_changed" || event["subtype"] == "commands_changed" {
				if catalog := p.service.skills; catalog != nil && catalog.changed != nil {
					catalog.changed()
				}
			}
			if chatProviderString(event, "subtype") == "init" {
				sessionID := chatProviderString(event, "session_id")
				if p.resume != "" && sessionID != p.resume {
					return errors.New("Claude returned an unrelated session")
				}
				err = p.bind(sessionID, sessionID)
			}
		case "stream_event":
			if event["parent_tool_use_id"] != nil {
				continue
			}
			part := chatProviderObject(event, "event")
			switch chatProviderString(part, "type") {
			case "message_start":
				messageID = chatProviderString(chatProviderObject(part, "message"), "id")
			case "content_block_delta":
				delta := chatProviderObject(part, "delta")
				id := fmt.Sprintf("%s:%v", messageID, part["index"])
				switch chatProviderString(delta, "type") {
				case "text_delta":
					err = p.emit("item/agentMessage/delta", map[string]any{"itemId": id, "delta": chatProviderString(delta, "text")}, "")
				case "thinking_delta":
					err = p.emit("item/reasoning/textDelta", map[string]any{"itemId": id, "delta": chatProviderString(delta, "thinking")}, "")
				}
			}
		case "assistant":
			if event["parent_tool_use_id"] != nil {
				continue
			}
			if id := chatProviderString(event, "uuid"); id != "" {
				lastAssistant = id
			}
			msg := chatProviderObject(event, "message")
			if u := chatProviderObject(msg, "usage"); u != nil {
				lastUsage = contextTokenCount(u["input_tokens"], u["cache_read_input_tokens"], u["cache_creation_input_tokens"], u["output_tokens"])
				if err = p.reportUsage(lastUsage, nil); err != nil {
					return err
				}
			}
			content, _ := msg["content"].([]any)
			for i, value := range content {
				item, _ := value.(map[string]any)
				switch chatProviderString(item, "type") {
				case "tool_use":
					id := chatProviderString(item, "id")
					if chatProviderString(item, "name") == "ExitPlanMode" {
						if plan := chatProviderString(chatProviderObject(item, "input"), "plan"); id != "" && strings.TrimSpace(plan) != "" {
							err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": id, "type": "plan", "text": plan}}, "")
						}
					} else {
						toolCalls[id] = item
					}
				case "text":
					err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": fmt.Sprintf("%s:%d", chatProviderString(msg, "id"), i), "type": "agentMessage", "text": chatProviderString(item, "text")}}, "")
				}
				if err != nil {
					return err
				}
			}
		case "user":
			if event["parent_tool_use_id"] != nil {
				continue
			}
			msg := chatProviderObject(event, "message")
			if u := chatProviderObject(msg, "usage"); u != nil {
				lastUsage = contextTokenCount(u["input_tokens"], u["cache_read_input_tokens"], u["cache_creation_input_tokens"], u["output_tokens"])
				if err = p.reportUsage(lastUsage, nil); err != nil {
					return err
				}
			}
			content, _ := msg["content"].([]any)
			for _, value := range content {
				item, _ := value.(map[string]any)
				id := chatProviderString(item, "tool_use_id")
				if chatProviderString(item, "type") != "tool_result" || item["is_error"] == true || projectedTools[id] {
					continue
				}
				tool := toolCalls[id]
				result := chatProviderObject(event, "tool_use_result")
				if next, changed := updateClaudeChatTasks(tasks, tool, result); changed {
					visible := claudeTasksForTurn(tasks, next, visibleTasks, tool, result)
					tasks, projectedTools[id] = next, true
					if err = p.emit("claude.todo.updated", map[string]any{"plan": visible, "taskState": tasks}, ""); err != nil {
						return err
					}
				}
			}
		case "control_cancel_request":
			err = p.expire(chatProviderString(event, "request_id"))
		case "control_request":
			id := chatProviderString(event, "request_id")
			request := chatProviderObject(event, "request")
			if id == "" {
				continue
			}
			if chatProviderString(request, "subtype") != "can_use_tool" {
				err = send(map[string]any{"type": "control_response", "response": map[string]string{"subtype": "error", "request_id": id, "error": "Unsupported request"}})
				break
			}
			input := chatProviderObject(request, "input")
			switch chatProviderString(request, "tool_name") {
			case "ExitPlanMode":
				text := chatProviderString(input, "plan")
				if text != "" {
					itemID := chatProviderString(request, "tool_use_id")
					if itemID == "" {
						itemID = "proposed-plan"
					}
					if err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": itemID, "type": "plan", "text": text}}, ""); err != nil {
						return err
					}
				}
				err = controls(id, map[string]any{"behavior": "deny", "message": "The proposed plan was captured. Stop and wait for user feedback or a later explicit implementation request."})
			case "AskUserQuestion":
				err = p.request("provider.question", id, map[string]any{"input": input}, func(_ context.Context, _ string, answers map[string][]string) error {
					values := map[string]string{}
					for k, v := range answers {
						values[k] = strings.Join(v, ", ")
					}
					input["answers"] = values
					return controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
				})
			default:
				err = p.request("provider.approval", id, map[string]any{"command": chatProviderString(request, "tool_name"), "message": chatProviderString(request, "decision_reason")}, func(_ context.Context, decision string, _ map[string][]string) error {
					if decision == "accept" {
						return controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
					}
					return controls(id, map[string]any{"behavior": "deny", "message": "Declined by user."})
				})
			}
		case "result":
			if event["is_error"] == true || chatProviderString(event, "subtype") != "success" {
				return errors.New("Claude Code could not complete the response")
			}
			if u := chatProviderObject(chatProviderObject(event, "modelUsage"), p.selection.Model); u != nil && lastUsage >= 0 {
				if err = p.reportUsage(lastUsage, u["contextWindow"]); err != nil {
					return err
				}
			}
			if lastAssistant != "" && p.boundSessionID != "" {
				session, err := p.service.storage.readChatNativeSession(p.thread.ID)
				if err != nil {
					return err
				}
				if session == nil || session.ResumeCursor == nil || session.ResumeCursor.ThreadID != p.boundSessionID {
					return errors.New("Claude session changed before completion")
				}
				session.LastAssistantUUID = lastAssistant
				if err := p.service.storage.writeChatNativeSession(session); err != nil {
					return err
				}
			}
			return p.complete("completed")
		}
		if err != nil {
			return err
		}
	}
	if err = out.Err(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return errors.New("Claude Code disconnected before the turn settled")
}

type claudeChatTask struct{ ID, Content, Status string }

func (p *chatProviderTurn) previousTaskSnapshot() []claudeChatTask {
	p.service.storage.mu.Lock()
	defer p.service.storage.mu.Unlock()
	var raw string
	err := p.service.storage.conn.QueryRowContext(context.Background(), `SELECT coalesce(json_extract(snapshot_json,'$.payload.taskState'),json_extract(snapshot_json,'$.steps')) FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')='claude.todo.updated' ORDER BY updated_at DESC LIMIT 1`, p.thread.ID).Scan(&raw)
	if err != nil {
		return nil
	}
	var result []struct{ ID, Title, Content, Status string }
	_ = json.Unmarshal([]byte(raw), &result)
	tasks := make([]claudeChatTask, 0, len(result))
	for _, t := range result {
		if t.Content == "" {
			t.Content = t.Title
		}
		tasks = append(tasks, claudeChatTask{t.ID, t.Content, strings.ReplaceAll(t.Status, "-", "_")})
	}
	return tasks
}

// Keep the catalog needed for future deltas separate from this turn's visible tasks.
func claudeTasksForTurn(previous, next []claudeChatTask, visible map[string]bool, tool, result map[string]any) []claudeChatTask {
	prior := make(map[string]claudeChatTask, len(previous))
	for _, task := range previous {
		prior[task.ID] = task
	}
	kind := chatProviderString(tool, "name")
	id := chatProviderString(chatProviderObject(result, "task"), "id")
	if kind == "TaskUpdate" {
		id = chatProviderString(result, "taskId")
		if id == "" {
			id = chatProviderString(chatProviderObject(tool, "input"), "taskId")
		}
	}
	steps := make([]claudeChatTask, 0, len(next))
	for _, task := range next {
		if visible[task.ID] || task != prior[task.ID] || task.ID == id ||
			kind == "TodoWrite" && (task.Status == "pending" || task.Status == "in_progress") {
			steps = append(steps, task)
			visible[task.ID] = true
		}
	}
	return steps
}

func updateClaudeChatTasks(previous []claudeChatTask, tool, result map[string]any) ([]claudeChatTask, bool) {
	input := chatProviderObject(tool, "input")
	tasks := append([]claudeChatTask{}, previous...)
	switch chatProviderString(tool, "name") {
	case "TodoWrite", "TaskList":
		raw, ok := result["tasks"].([]any)
		name := chatProviderString(tool, "name")
		if name == "TodoWrite" {
			raw, ok = result["newTodos"].([]any)
			if !ok {
				raw, ok = input["todos"].([]any)
			}
		}
		if !ok {
			return previous, false
		}
		tasks = tasks[:0]
		for i, value := range raw {
			item, _ := value.(map[string]any)
			id, title := chatProviderString(item, "id"), chatProviderString(item, "subject")
			if name == "TodoWrite" {
				id, title = fmt.Sprint(i), chatProviderString(item, "content")
			}
			status := chatProviderString(item, "status")
			if id == "" || title == "" || status != "in_progress" && status != "pending" && status != "completed" {
				return previous, false
			}
			tasks = append(tasks, claudeChatTask{id, title, status})
		}
	case "TaskCreate", "TaskGet", "TaskUpdate":
		record := chatProviderObject(result, "task")
		id, title, status := chatProviderString(record, "id"), chatProviderString(record, "subject"), chatProviderString(record, "status")
		switch chatProviderString(tool, "name") {
		case "TaskCreate":
			if title == "" {
				title = chatProviderString(input, "subject")
			}
			status = "pending"
		case "TaskUpdate":
			if result["success"] != true {
				return previous, false
			}
			id, title, status = chatProviderString(result, "taskId"), chatProviderString(input, "subject"), chatProviderString(input, "status")
			if id == "" {
				id = chatProviderString(input, "taskId")
			}
			if next := chatProviderString(chatProviderObject(result, "statusChange"), "to"); next != "" {
				status = next
			}
		}
		if id == "" {
			return previous, false
		}
		for i, t := range tasks {
			if t.ID != id {
				continue
			}
			if status == "deleted" {
				return append(tasks[:i], tasks[i+1:]...), true
			}
			if title != "" {
				tasks[i].Content = title
			}
			if status == "pending" || status == "in_progress" || status == "completed" {
				tasks[i].Status = status
			}
			return tasks, true
		}
		if title == "" || status != "pending" && status != "in_progress" && status != "completed" {
			return previous, false
		}
		tasks = append(tasks, claudeChatTask{id, title, status})
	default:
		return previous, false
	}
	return tasks, true
}
