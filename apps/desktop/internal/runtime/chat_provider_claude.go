package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func (p *chatProviderTurn) runClaude(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	mode, err := claudePermissionMode(p.thread)
	if err != nil {
		return err
	}
	claudeLaunchEnvironment(p.env)
	suggests := p.service.claudeSuggests(p.thread, p.config.InstanceID)
	fingerprint := p.service.claudeLaunchFingerprint(p.config, p.thread.WorktreeID, p.worktree, p.env, p.home)
	// A fork starts from its own launch arguments; otherwise a kept process of
	// this session serves the turn after switching its model settings and permission mode.
	var process *claudeProcess
	adopted := p.execution.directProcess != nil
	if adopted {
		process = p.execution.directProcess.claude
		p.execution.directProcess = nil
	} else if p.claudeRewind != "" {
		// A process kept from before still has the messages taken back.
		p.service.releaseIdleProvider(p.thread.ID)
	} else if p.claudeFork == nil {
		process, _ = p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*claudeProcess)
		// A command added since the process started is missing from its
		// catalog; a fresh launch reads the current one.
		if process != nil && (process.sessionID != p.resume || p.command != "" && !process.hasCommand(p.command) || process.outdated(suggests) || p.outdatedContext(process.launch) || process.configure(ctx, p.selection, mode) != nil) {
			go process.close()
			process = nil
		}
	}
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		reportChatTurnStage(ctx, chatProcessStage(p.resume != "" || p.claudeFork != nil))
		launch := ctx
		if p.thread.IsSideChat() {
			var cancelLaunch context.CancelFunc
			launch, cancelLaunch = context.WithTimeout(ctx, 45*time.Second)
			defer cancelLaunch()
		}
		start := func() {
			process, err = p.service.startClaudeProcess(launch, p.thread, p.config, p.worktree, p.env, p.selection, mode, claudeResumeArgs(p.claudeFork, p.resume, p.claudeRewind), suggests)
		}
		start()
		if errors.Is(err, errClaudeSessionMissing) && p.claudeFork == nil && p.resume != "" && !p.thread.IsSideChat() {
			// The Chat's own record outlives Claude's. Continue from it in a new
			// session, or every later message would fail the same way.
			if p.handoff == "" || p.handoffFrom > 0 {
				p.input = slices.DeleteFunc(p.input, func(part codex.TurnInput) bool { return p.handoff != "" && part.Text == p.handoff })
				history, readErr := p.service.conversationHandoff(ctx, p.thread, p.execution.input.MessageID, 0)
				if readErr != nil {
					return readErr
				}
				p.handoff, p.handoffFrom, p.begins = history.text(), 0, true
				if p.handoff != "" {
					p.input = slices.Insert(p.input, 0, codex.TurnInput{Type: "text", Text: p.handoff})
				}
			}
			if contextErr := p.learnContext(ctx, true); contextErr != nil {
				return contextErr
			}
			log.Printf("Claude session of Chat %s is gone; continuing from the Chat's own history", p.thread.ID)
			p.resume, p.priorAssistant, p.claudeRewind = "", "", ""
			start()
		}
		if err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
		p.execution.timing.mark("launch")
	}
	if process.fingerprint == "" {
		process.fingerprint = fingerprint
	}
	p.execution.browserSource = process.launch.browserSource
	// Only a turn that settles cleanly, or stops at rest, hands the process
	// back for reuse, bound to the session it now holds. Any other process ends
	// before the turn does, as the next message opens the same session.
	transferred, rested := false, false
	defer func() {
		if transferred {
			return
		}
		file := ""
		if (p.settled && ctx.Err() == nil || rested) && p.boundSessionID != "" {
			file = claudeSessionFile(p.env, p.home, p.worktree, p.boundSessionID)
		}
		if file == "" {
			process.end()
			return
		}
		process.sessionID = p.boundSessionID
		p.execution.claudeSuggestion = process.suggestion
		p.keep(process, process.fingerprint, file)
	}()
	returned := make(chan struct{})
	defer close(returned)
	abort := context.AfterFunc(ctx, func() {
		if p.execution.stopped() {
			// The turn asks Claude to stop and keeps its process. Ending it
			// here only frees a turn that cannot ask.
			select {
			case <-returned:
				return
			case <-time.After(claudeStopGrace + time.Second):
			}
		}
		process.end()
	})
	defer abort()
	send := process.send
	controls := func(id string, response map[string]any) error {
		return send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": response}})
	}
	if p.command != "" && !process.hasCommand(p.command) {
		return errors.New("The Claude command is unavailable in this Worktree")
	}
	promptSent, accepted := false, false
	if adopted {
		if err := p.bind(p.resume, process.sessionID); err != nil {
			return err
		}
	} else {
		blocks, err := claudeChatInput(p.input)
		if err != nil {
			return err
		}
		if err := p.service.commitChatDispatch(p.execution); err != nil {
			return err
		}
		if err = send(map[string]any{"type": "user", "uuid": p.execution.input.MessageID, "session_id": p.resume, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": blocks}}); err != nil {
			return err
		}
	}
	promptSent = true
	var steering *chatDirectInput
	var pickup bool
	wake := p.service.directSignal(p.execution)
	defer func() {
		if steering != nil && !transferred {
			_ = p.service.settleDirect(*steering, p.execution.logicalTurn, errChatDirectUnconfirmed, true)
		}
	}()

	messageID := ""
	cursor := claudeBlockCursor{starts: map[string][]int{}}
	lastAssistant := ""
	lastUsage := -1.0
	toolCalls := map[string]map[string]any{}
	tasks := p.previousTaskSnapshot()
	visibleTasks := map[string]bool{}
	projectedTools := map[string]bool{}
	pendingResults := map[string]claudePendingResult{}
	backgroundCalls := map[string]string{}
	agentAliases := map[string]string{}
	// UserPromptSubmit can finish before init identifies the process session.
	earlyNotices := map[string][]*c.ChatActivity{}
	var reply, limit map[string]any // Claude's last one, and the limit it is at.
	// A limit that ends the reply is told by its failure. One that only stopped
	// other work, such as a sub-agent's, gets its own notice: once the reply goes
	// on, or when the turn ends another way. Each sub-agent can report it again.
	var limitNotice *c.ChatActivity
	limitsTold := map[any]bool{}
	emitNotice := func(a *c.ChatActivity) error { return p.emit("claude.notice", map[string]any{"notice": a}, "") }
	// bindSession records the session Claude names, then what it said there first.
	bindSession := func(session string) error {
		if err := p.bind(session, session); err != nil {
			return err
		}
		for _, a := range earlyNotices[session] {
			if err := emitNotice(a); err != nil {
				return err
			}
		}
		clear(earlyNotices)
		return nil
	}
	tellLimit := func() error {
		notice := limitNotice
		limitNotice = nil
		if notice == nil || limitsTold[notice.Payload["resetsAt"]] {
			return nil
		}
		limitsTold[notice.Payload["resetsAt"]] = true
		return emitNotice(notice)
	}
	defer func() { _ = tellLimit() }()
	retrying := false
	retry := func(item map[string]any) error {
		if item == nil && !retrying {
			return nil
		}
		retrying = item != nil
		return p.emit("provider.retry", map[string]any{"itemId": "claude:retry", "item": item}, "")
	}
	// Claude reads a message sent to a working turn once its command ends, which
	// can take long. Commands it reports as still in the foreground can go on in
	// the background instead. An older version does not report them.
	foreground := map[string]bool{}
	release := func() error {
		if steering == nil || pickup {
			return nil
		}
		for call := range foreground {
			delete(foreground, call)
			if projectedTools[call] {
				continue
			}
			if err := send(map[string]any{"type": "control_request", "request_id": uuid.NewString(), "request": map[string]any{"subtype": "background_tasks", "tool_use_id": call}}); err != nil {
				return err
			}
		}
		return nil
	}
	// Claude can be replying to finished background work, or running a task set
	// for this time, when the message arrives. It answers the message in a later
	// run unless it read it here.
	held, read := process.takeHeld(), adopted
	// Until Claude reads the message, output belongs to such a reply and does
	// not confirm the message. Newer versions report when the message is queued
	// and when its run starts.
	waiting, reportsQueue := len(held) > 0, false
	// Claude reports a forked command's steps only once it ends; its transcript
	// has them as they happen.
	transcripts := newClaudeAgentTranscripts(ctx, claudeConfigDir(p.env, p.home, p.worktree))
	defer transcripts.stop()
	// The messages this turn sent, and the one Claude runs now. A forked
	// command's task names its command but not its message, so it is this
	// turn's work only while Claude runs one of them.
	own, current := map[string]bool{p.execution.input.MessageID: true}, ""
	forks := func(description string) bool {
		ours := own[current] || !process.reportsRuns && (read || !waiting)
		name, slash := strings.CutPrefix(description, "/")
		return ours && slash && process.hasCommand(name)
	}
	for {
		var line []byte
		var open bool
		lines := process.lines
		if len(held) > 0 {
			lines = held
		}
		select {
		case row := <-transcripts.rows:
			if err := p.claudeAgent(row, agentAliases, nil); err != nil {
				return err
			}
			continue
		case line, open = <-lines:
			if !open {
				if err := ctx.Err(); err != nil {
					return err
				}
				return process.ended(errors.New("Claude Code disconnected before the turn settled"))
			}
		case <-wake:
			if !accepted || steering != nil || p.thread.IsSideChat() || p.command != "" {
				continue
			}
			item, ok := p.service.nextDirect(p.execution)
			if !ok {
				continue
			}
			parts, err := p.directMedia(ctx, item)
			var blocks []map[string]any
			if err == nil {
				blocks, err = claudeChatInput(parts)
			}
			if errors.Is(err, errChatDirectIndependent) {
				wake = nil
				continue
			}
			if err != nil {
				_ = p.service.settleDirect(item, p.execution.logicalTurn, err, false)
				continue
			}
			if p.execution.stopped() {
				continue
			}
			if err := p.service.markDirectSent(item, true); errors.Is(err, errChatDirectConfigChanged) {
				wake = nil
				continue
			} else if err != nil {
				return err
			}
			steering, pickup = &item, false
			own[item.input.MessageID] = true
			if err := send(map[string]any{"type": "user", "uuid": item.input.MessageID, "session_id": p.boundSessionID, "parent_tool_use_id": nil, "priority": "next", "client_composed": true, "origin": map[string]any{"kind": "human"}, "message": map[string]any{"role": "user", "content": blocks}}); err != nil {
				return err
			}
			if err := release(); err != nil {
				return err
			}
			continue
		case <-ctx.Done():
			// A reply to other work, or a message Claude has yet to read, would
			// go on after an interrupt.
			if p.execution.stopped() && accepted && (read || !waiting) && steering == nil {
				process.sessionID = p.boundSessionID
				rested = process.stopTurn()
			}
			return ctx.Err()
		}
		var event map[string]any
		if err = json.Unmarshal(line, &event); err != nil {
			return err
		}
		process.track(event)
		kind := chatProviderString(event, "type")
		if kind == "command_lifecycle" {
			command := chatProviderString(event, "command_uuid")
			switch event["state"] {
			case "started":
				current = command
			case "completed", "cancelled", "discarded", "refused":
				if current == command {
					current = ""
				}
			}
		}
		if id := p.execution.input.MessageID; claudeAnswersMessage(event, id) {
			read = true
		} else if kind == "command_lifecycle" && event["command_uuid"] == id {
			if event["state"] == "queued" {
				waiting, reportsQueue = true, true
			} else {
				read = true
			}
		}
		// Only a reply to background work names its origin.
		if kind == "result" && !read && event["parent_tool_use_id"] == nil && (chatProviderObject(event, "origin")["kind"] == "task-notification" || waiting && process.reportsRuns) {
			waiting = reportsQueue
			continue
		}
		// Initialization identifies the session. A root turn event confirms that
		// Claude actually accepted the prompt in that session.
		// Claude can run the message long before it replies, as when its slash
		// command forks a sub-agent first; the run itself names the session.
		running := kind == "command_lifecycle" && event["command_uuid"] == p.execution.input.MessageID && event["state"] == "started"
		if running && promptSent && p.boundSessionID == "" && !p.thread.IsSideChat() {
			// A side chat's session is confirmed only by its init.
			if session := chatProviderString(event, "session_id"); session != "" && (p.resume == "" || session == p.resume) {
				if err = bindSession(session); err != nil {
					return err
				}
			}
		}
		turnEvent := running && p.boundSessionID != "" || kind == "assistant" && event["error"] == nil || kind == "stream_event" && chatProviderObject(event, "event")["type"] == "message_start" ||
			kind == "control_request" && chatProviderObject(event, "request")["subtype"] == "can_use_tool" ||
			kind == "result" && event["subtype"] == "success" && event["is_error"] != true
		if !accepted && (read || !waiting || kind == "result") && event["parent_tool_use_id"] == nil && turnEvent {
			if !promptSent || p.boundSessionID == "" || (event["session_id"] != nil && event["session_id"] != p.boundSessionID) {
				return errors.New("Claude did not confirm the selected session")
			}
			if err = p.started(); err != nil {
				return err
			}
			accepted = true
			p.service.directSignal(p.execution)
		}
		if p.claudeRewind != "" && accepted && event["parent_tool_use_id"] == nil && event["session_id"] == p.boundSessionID && (kind == "assistant" || kind == "stream_event") {
			if err = p.service.storage.settleClaudeRewind(ctx, p.thread.ID, p.boundSessionID); err != nil {
				return err
			}
			p.claudeRewind = ""
		}
		if event["session_id"] != nil && p.boundSessionID != "" && event["session_id"] != p.boundSessionID && (kind != "system" || event["subtype"] != "init") {
			if (kind == "assistant" || kind == "user") && event["parent_tool_use_id"] != nil {
				if err = p.claudeAgent(event, agentAliases, nil); err != nil {
					return err
				}
			}
			continue
		}
		if steering != nil && event["parent_tool_use_id"] == nil {
			id := steering.input.MessageID
			if kind == "command_lifecycle" && event["command_uuid"] == id {
				switch event["state"] {
				case "started", "completed":
					pickup = true
				case "cancelled", "discarded", "refused":
					if err = p.service.settleDirect(*steering, p.execution.logicalTurn, errors.New("Claude Code did not accept this message."), false); err != nil {
						return err
					}
					steering = nil
				}
			}
			if steering != nil && kind != "result" && claudeAnswersMessage(event, id) {
				if err = p.service.settleDirect(*steering, p.execution.logicalTurn, nil, false); err != nil {
					return err
				}
				steering = nil
			}
		}
		if session := chatProviderString(event, "session_id"); session != "" && event["parent_tool_use_id"] == nil {
			if kind == "rate_limit_event" {
				limit = chatProviderObject(event, "rate_limit_info")
				if notice := claudeNotice(event); notice != nil {
					limitNotice = notice
				}
			} else if notice := claudeNotice(event); notice != nil {
				if p.boundSessionID == "" {
					earlyNotices[session] = append(earlyNotices[session], notice)
				} else if session == p.boundSessionID {
					if err = emitNotice(notice); err != nil {
						return err
					}
				}
			}
		}
		if p.boundSessionID != "" && event["session_id"] == p.boundSessionID && event["parent_tool_use_id"] == nil {
			if status := claudeBackgroundStatus(event); status != "" {
				call := chatProviderString(event, "tool_use_id")
				task := chatProviderString(event, "task_id")
				if owner := backgroundCalls[task]; owner != "" && (call == "" || owner == call) {
					call = owner
					if err = p.emit("provider.background", map[string]any{"itemId": call, "background": chatBackgroundEnd{TaskID: task, Status: status, Detail: chatProviderString(event, "summary")}}, ""); err != nil {
						return err
					}
				} else if err = process.background(event); err != nil {
					return err
				}
			}
		} else if !accepted && claudeBackgroundStatus(event) != "" {
			if err = process.background(event); err != nil {
				return err
			}
		}
		// Only once Claude runs this message can a fork be its command's.
		if err = p.claudeAgent(event, agentAliases, forks); err != nil {
			return err
		}
		if task := chatProviderString(event, "task_id"); kind == "system" && task != "" && agentAliases[task] == task {
			switch event["subtype"] {
			case "task_started":
				transcripts.follow(chatProviderString(event, "session_id"), task)
			case "task_notification":
				// Its last words are only in the transcript.
				for row := range transcripts.finish(task) {
					if err = p.claudeAgent(row, agentAliases, nil); err != nil {
						return err
					}
				}
			}
		}
		if kind == "assistant" && event["parent_tool_use_id"] == nil {
			reply = event
		}
		if event["parent_tool_use_id"] == nil && (kind == "stream_event" || kind == "assistant" || kind == "result") {
			if err = retry(nil); err != nil {
				return err
			}
		}
		switch chatProviderString(event, "type") {
		case "commands_changed", "system":
			if promptSent && p.boundSessionID != "" && event["session_id"] == p.boundSessionID && event["parent_tool_use_id"] == nil {
				switch event["subtype"] {
				case "task_started":
					if event["task_type"] == "local_bash" && event["is_backgrounded"] == false && event["owned_by_subagent"] != true {
						foreground[chatProviderString(event, "tool_use_id")] = true
						err = release()
					}
				case "api_retry":
					delay, _ := event["retry_delay_ms"].(float64)
					detail := chatProviderString(event, "error")
					if status, ok := event["error_status"].(float64); ok {
						detail = strings.TrimSpace(fmt.Sprintf("%d %s", int(status), detail))
					}
					err = retry(map[string]any{"type": "retry", "attempt": event["attempt"], "maxAttempts": event["max_retries"], "next": time.Now().UnixMilli() + int64(delay), "message": detail})
				case "status":
					switch {
					case event["status"] == "compacting":
						err = p.autoCompact("", "running", "")
					case event["compact_result"] == "success":
						err = p.autoCompact("", "completed", "")
					case event["compact_result"] == "failed":
						status := "failed"
						detail := chatProviderString(event, "compact_error")
						if detail == "aborted" {
							status = "interrupted"
						}
						err = p.autoCompact("", status, detail)
					}
				case "compact_boundary":
					if chatProviderObject(event, "compact_metadata")["trigger"] != "manual" {
						err = p.autoCompact("", "completed", "")
					}
				}
			}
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
				if p.thread.IsSideChat() {
					if err := validateClaudeSideSession(event, p.thread.ID); err != nil {
						return err
					}
				}
				if err = bindSession(sessionID); err != nil {
					return err
				}
			}
		case "stream_event":
			if event["parent_tool_use_id"] != nil || event["session_id"] != nil && event["session_id"] != p.boundSessionID {
				continue
			}
			part := chatProviderObject(event, "event")
			switch chatProviderString(part, "type") {
			case "message_start":
				messageID = chatProviderString(chatProviderObject(part, "message"), "id")
				// The limit let this request through.
				err = tellLimit()
			case "content_block_start":
				if index, ok := part["index"].(float64); ok {
					cursor.starts[messageID] = append(cursor.starts[messageID], int(index))
				}
			case "content_block_delta":
				delta := chatProviderObject(part, "delta")
				id := fmt.Sprintf("%s:%v", messageID, part["index"])
				switch chatProviderString(delta, "type") {
				case "text_delta":
					err = p.emit("item/agentMessage/delta", map[string]any{"itemId": id, "delta": chatProviderString(delta, "text")}, "")
				case "thinking_delta":
					// Claude reports thinking it does not summarize as empty text.
					if text := chatProviderString(delta, "thinking"); text != "" {
						err = p.emit("item/reasoning/textDelta", map[string]any{"itemId": id, "delta": text}, "")
					}
				}
			}
		case "assistant":
			if event["parent_tool_use_id"] != nil || event["session_id"] != nil && event["session_id"] != p.boundSessionID {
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
			mid := chatProviderString(msg, "id")
			if mid == "" {
				mid = chatProviderString(event, "uuid")
			}
			offset := cursor.snapshot(mid, chatProviderString(event, "uuid"), len(content))
			for i, value := range content {
				item, _ := value.(map[string]any)
				switch chatProviderString(item, "type") {
				case "tool_use":
					id := chatProviderString(item, "id")
					if id == "" {
						continue
					}
					switch item["name"] {
					case "AskUserQuestion":
						toolCalls[id] = item
					case "ExitPlanMode":
						projectedTools[id] = true
						if plan := claudeHistoryPlan(item); plan != "" {
							err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": id, "type": "plan", "text": plan}}, "")
						}
					default:
						toolCalls[id] = item
						if prior, ok := pendingResults[id]; ok {
							prior.item["command"], prior.item["input"] = item["name"], item["input"]
							err = p.claudeToolResult(prior.item, item, prior.metadata)
							delete(pendingResults, id)
						} else if !projectedTools[id] {
							err = p.emit("item/started", map[string]any{"item": map[string]any{"id": id, "type": "tool", "command": item["name"], "input": item["input"], "activityPhase": item["activityPhase"]}}, "")
						}
					}
				case "text", "thinking":
					kind, text := claudeTextBlock(item)
					err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": fmt.Sprintf("%s:%d", mid, offset+i), "type": kind, "text": text}}, "")
				}
				if err != nil {
					return err
				}
			}
		case "user":
			if event["parent_tool_use_id"] != nil || event["session_id"] != nil && event["session_id"] != p.boundSessionID {
				continue
			}
			msg := chatProviderObject(event, "message")
			if u := chatProviderObject(msg, "usage"); u != nil {
				lastUsage = contextTokenCount(u["input_tokens"], u["cache_read_input_tokens"], u["cache_creation_input_tokens"], u["output_tokens"])
				if err = p.reportUsage(lastUsage, nil); err != nil {
					return err
				}
			}
			content := historyBlocks(msg["content"])
			metadata := claudeResultMetadata(event, content)
			for _, item := range content {
				id := chatProviderString(item, "tool_use_id")
				if item["type"] != "tool_result" || id == "" || projectedTools[id] {
					continue
				}
				projectedTools[id] = true
				tool := toolCalls[id]
				if tool["name"] == "AskUserQuestion" {
					// A provider hook can answer before a Hearth control request exists.
					err = p.emit("claude.answeredQuestion", map[string]any{"itemId": id, "item": map[string]any{"questions": chatProviderObject(tool, "input")["questions"], "answers": metadata["answers"], "failed": item["is_error"] == true}}, "")
					if err != nil {
						return err
					}
					continue
				}
				value := map[string]any{"id": id, "type": "tool", "command": tool["name"], "input": tool["input"], "result": item["content"], "claudeResult": claudeToolMetadata(metadata), "status": claudeResultStatus(item, metadata)}
				if tool == nil {
					value["command"] = "tool_result"
					pendingResults[id] = claudePendingResult{value, metadata}
				}
				if task := chatProviderString(metadata, "backgroundTaskId"); task != "" {
					backgroundCalls[task] = id
				}
				if err = p.claudeToolResult(value, tool, metadata); err != nil {
					return err
				}
				if item["is_error"] == true {
					continue
				}
				result := metadata
				if next, changed := updateClaudeChatTasks(tasks, tool, result); changed {
					visible := claudeTasksForTurn(tasks, next, visibleTasks, tool, result)
					tasks = next
					if err = p.emit("claude.todo.updated", map[string]any{"plan": visible, "taskState": tasks}, ""); err != nil {
						return err
					}
				}
			}
		case "tool_use_summary", "tool_progress":
			if event["parent_tool_use_id"] == nil && event["session_id"] == p.boundSessionID {
				err = p.emit("claude."+kind, map[string]any{"itemId": event["tool_use_id"], "item": event}, "")
			}
		case "control_cancel_request":
			err = p.expire(chatProviderString(event, "request_id"))
		case "control_request":
			id := chatProviderString(event, "request_id")
			request := chatProviderObject(event, "request")
			if id == "" {
				continue
			}
			if answer, ok := claudePromptAnswer(event, p.news); ok {
				if err = send(answer); err == nil && p.takeNews() != "" {
					err = p.recordContext()
				}
				break
			}
			if chatProviderString(request, "subtype") == "hook_callback" && request["callback_id"] == claudeEditHook {
				err = controls(id, p.claudeEditStarts(ctx, chatProviderObject(request, "input")))
				break
			}
			if chatProviderString(request, "subtype") != "can_use_tool" {
				err = send(map[string]any{"type": "control_response", "response": map[string]string{"subtype": "error", "request_id": id, "error": "Unsupported request"}})
				break
			}
			input := chatProviderObject(request, "input")
			if p.thread.IsSideChat() {
				name := chatProviderString(request, "tool_name")
				if claudeSideToolAllowed(name, p.thread.ID, p.worktree, input) {
					err = controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
				} else {
					err = controls(id, map[string]any{"behavior": "deny", "message": "This side chat only permits read-only worktree inspection and reading its main chat."})
				}
				break
			}
			if server := mcpToolServer(chatProviderString(request, "tool_name")); server != "" && server == process.launch.agentServer {
				// Hearth itself decides which Chats this one may read and what
				// its agents may do, so there is nothing left to ask the user.
				err = controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
				break
			}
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
				projectedTools[chatProviderString(request, "tool_use_id")] = true
				err = p.request("provider.question", id, map[string]any{"itemId": request["tool_use_id"], "input": input}, func(_ context.Context, _ string, answers map[string][]string) error {
					values := map[string]string{}
					for k, v := range answers {
						values[k] = strings.Join(v, ", ")
					}
					input["answers"] = values
					return controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
				})
			default:
				payload := map[string]any{"command": claudeApprovalCommand(request, input), "path": chatProviderString(request, "blocked_path"), "itemId": request["tool_use_id"], "message": chatProviderString(request, "decision_reason")}
				grant, choice := claudeSessionGrant(request["permission_suggestions"], p.worktree, mode == "default")
				if grant != nil {
					payload["availableDecisions"] = []any{"accept", choice, "decline"}
				}
				err = p.request("provider.approval", id, payload, func(_ context.Context, decision string, _ map[string][]string) error {
					switch decision {
					case "accept":
						return controls(id, map[string]any{"behavior": "allow", "updatedInput": input})
					case "acceptForSession":
						return controls(id, map[string]any{"behavior": "allow", "updatedInput": input, "updatedPermissions": grant})
					}
					return controls(id, map[string]any{"behavior": "deny", "message": "Declined by user."})
				})
			}
		case "result":
			if steering != nil && claudeAnswersMessage(event, steering.input.MessageID) {
				if err = p.service.settleDirect(*steering, p.execution.logicalTurn, nil, false); err != nil {
					return err
				}
				steering = nil
			}
			for _, raw := range historyRows(event["permission_denials"]) {
				if id := chatProviderString(accountObject(raw), "tool_use_id"); id != "" && toolCalls[id] != nil {
					if err = p.emit("claude.denied", map[string]any{"itemId": id}, ""); err != nil {
						return err
					}
				}
			}
			if event["is_error"] == true || chatProviderString(event, "subtype") != "success" {
				// Claude rests after a failed reply too. Ending it would also
				// end the work the Chat still has in it.
				rested = steering == nil && process.working()
				failure := errors.New("Claude Code could not complete the response")
				if reason := chatProviderString(event, "result"); reason != "" {
					failure = fmt.Errorf("Claude Code: %s", reason)
				} else if details, ok := event["errors"].([]any); ok && len(details) > 0 {
					failure = fmt.Errorf("Claude Code: %v", details)
				}
				failure = claudeTurnFailure(failure, event, reply, limit)
				if chatFailurePayload(failure)["reason"] == c.ChatFailureUsageLimit {
					limitNotice = nil
				}
				return failure
			}
			if err = tellLimit(); err != nil {
				return err
			}
			if u := chatProviderObject(chatProviderObject(event, "modelUsage"), p.selection.Model); u != nil && lastUsage >= 0 {
				if err = p.reportUsage(lastUsage, u["contextWindow"]); err != nil {
					return err
				}
			}
			if !p.thread.IsSideChat() && lastAssistant != "" && p.boundSessionID != "" {
				if err := p.service.storage.recordHistoryBoundary(ctx, p.thread.ID, p.boundSessionID, lastAssistant); err != nil {
					return err
				}
			}
			result := p.complete("completed")
			if steering != nil && errors.Is(result, errChatTurnComplete) && (pickup || contextTokenCount(event["queued_turn_count"]) > 0) {
				process.sessionID = p.boundSessionID
				transferred = p.service.handoffDirect(*steering, chatDirectProcess{claude: process})
			}
			if steering != nil && !transferred {
				// The next run must not inherit an unresolved stdin message.
				p.settled = false
			}
			return result
		}
		if err != nil {
			return err
		}
	}
}

func claudeAnswersMessage(event map[string]any, id string) bool {
	if event["user_message_uuid"] == id {
		return true
	}
	if ids, ok := event["user_message_uuids"].([]any); ok {
		for _, candidate := range ids {
			if candidate == id {
				return true
			}
		}
	}
	return false
}

func claudeChatInput(input []codex.TurnInput) ([]map[string]any, error) {
	blocks := []map[string]any{}
	for _, part := range input {
		switch part.Type {
		case "text":
			blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
		case "image":
			meta, data, ok := strings.Cut(part.URL, ",")
			if !ok || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
				return nil, errors.New("Invalid Claude image")
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64"), "data": data}})
		}
	}
	return blocks, nil
}

// claudePendingResult is the result of a tool call that Claude has not told about yet.
type claudePendingResult struct{ item, metadata map[string]any }

// claudeToolResult shows how a tool call ended, and records the files it changed.
func (p *chatProviderTurn) claudeToolResult(item, tool, metadata map[string]any) error {
	fields := map[string]any{"item": item}
	if item["status"] == "done" {
		fields["edits"] = claudeFileEdits(chatProviderString(tool, "name"), chatProviderObject(tool, "input"), metadata)
	}
	return p.emit("item/completed", fields, "")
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
