package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

func (p *chatProviderTurn) runPi(parent context.Context) (result error) {
	if p.thread.InteractionMode == "plan" {
		return errors.New("Pi does not support Plan mode")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	p.env["PI_SKIP_VERSION_CHECK"] = "1"
	fingerprint := p.service.piLaunchFingerprint(p.config, p.worktree, p.env, p.home)
	// A kept process of this session serves the turn; each turn still reads
	// the session state and selects its model before prompting.
	var process *piProcess
	adopted := p.execution.directProcess != nil
	if adopted {
		process = p.execution.directProcess.pi
		p.execution.directProcess = nil
	} else {
		process, _ = p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*piProcess)
	}
	if process != nil && (process.session != p.resume || process.side != p.thread.IsSideChat() || !adopted && p.outdatedContext(process.launch)) {
		go process.close()
		process = nil
	}
	var err error
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		reportChatTurnStage(ctx, chatProcessStage(p.resume != ""))
		if process, err = p.service.startPiProcess(ctx, p.thread, p.config, p.worktree, p.env, p.resume); err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
		p.execution.timing.mark("launch")
	}
	if process.fingerprint == "" {
		process.fingerprint = fingerprint
	}
	p.execution.browserSource = process.launch.browserSource
	var sessionFile string
	bindSession := func(file, id string) error {
		sessionFile = file
		p.piFiles.Lock()
		p.piFiles.parentSession, p.piFiles.parentID = file, id
		p.piFiles.Unlock()
		return p.bind(file, id)
	}
	var transferred, discardProcess, rested, moved bool
	defer func() {
		if transferred {
			return
		}
		if (p.settled && ctx.Err() == nil || rested) && !discardProcess && sessionFile != "" {
			process.session, process.directSessionID = sessionFile, p.boundSessionID
			file := sessionFile
			if _, exists := statSessionFile(file); moved && !exists {
				file = "" // Pi creates it with the first message there.
			}
			p.keep(process, process.fingerprint, file)
		} else {
			// The next message opens the same session, so the turn ends only
			// once this process has.
			process.end()
		}
	}()
	returned := make(chan struct{})
	defer close(returned)
	abort := context.AfterFunc(ctx, func() {
		if p.execution.stopped() {
			// The turn asks Pi to stop and keeps its process. Ending it
			// here only frees a turn that cannot ask.
			select {
			case <-returned:
				return
			case <-time.After(piStopGrace + time.Second):
			}
		}
		process.close()
	})
	defer abort()
	send := process.send
	stateID, modelID, effortID, promptID, commandID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	effort := core.GetReasoningEffort(p.selection)
	command := p.command
	if !adopted {
		// This fails only when Pi has quit, and its output then says why.
		_ = send(map[string]any{"type": "get_state", "id": stateID})
	}
	modelProvider, model, ok := strings.Cut(p.selection.Model, "/")
	if !ok {
		return errors.New("Pi model identity has no Provider")
	}
	block := 0
	var messageStamp string
	seenMessages := map[string]bool{}
	finalBlocks := map[string]bool{}
	blockKinds := map[int]string{}
	// The tools of a reply start after it does, and those of earlier ones have
	// ended by then.
	stepStarted := time.Now()
	beginMessage := func(stamp string) {
		stepStarted = time.Now()
		block++
		messageStamp = stamp
		if stamp != "<nil>" {
			seenMessages[stamp] = true
		}
		clear(blockKinds)
		clear(finalBlocks)
	}
	snapshot := func(index any, kind, body string) error {
		id := fmt.Sprintf("%d:%v", block, index)
		finalBlocks[id] = true
		return p.emit("provider.content.snapshot", map[string]any{"item": map[string]string{"id": id, "type": kind, "text": body}}, "")
	}
	retrying := false
	retry := func(item map[string]any) error {
		if item == nil && !retrying {
			return nil
		}
		retrying = item != nil
		return p.emit("provider.retry", map[string]any{"itemId": "pi:retry", "item": item}, "")
	}
	defer p.expirePiQuestions()

	status := "completed"
	var responseError string
	var journal *os.File
	defer func() {
		if journal != nil {
			_ = journal.Close()
		}
	}()
	var userTimestamp float64
	promptSent, promptAccepted, settled := false, false, false
	// Pi can run before it has the message, or instead of it, as an extension
	// can begin a run at any time. Such a run is shown too, and delays next.
	running, handled := false, false
	var next func() error
	proceed := func(step func() error) error {
		if running {
			next = step
			return nil
		}
		return step()
	}
	// An extension's command can move Pi to another session. The Chat goes with
	// it, or its next message would continue the session the user left.
	followSession := func() error {
		id := uuid.NewString()
		if send(map[string]any{"type": "get_state", "id": id}) != nil {
			return nil
		}
		deadline := time.After(piStopGrace)
		for {
			select {
			case line, ok := <-process.lines:
				if !ok {
					return nil
				}
				var response struct {
					ID   string
					Data struct{ SessionFile, SessionID string }
				}
				if json.Unmarshal(line, &response) != nil || response.ID != id {
					process.hold(line)
					continue
				}
				if file := response.Data.SessionFile; file != "" && !sameHistoryPath(file, sessionFile) {
					moved = true
					return bindSession(file, response.Data.SessionID)
				}
				return nil
			case <-deadline:
				return nil
			case <-ctx.Done():
				return nil
			}
		}
	}
	startPrompt := func() error {
		images, err := piChatImages(p.input)
		if err != nil {
			return err
		}
		// Only this turn's appended entries can own its edit boundary.
		if p.resume != "" && sameHistoryPath(sessionFile, p.resume) {
			if f, err := os.Open(sessionFile); err == nil {
				if _, err = f.Seek(0, io.SeekEnd); err == nil {
					journal = f
				} else {
					_ = f.Close()
				}
			}
		}
		text := p.text()
		// Pi separates a Skill name from its arguments at the first ASCII space.
		if token := "/" + command; strings.HasPrefix(command, "skill:") && strings.HasPrefix(text, token) && len(text) > len(token) && text[len(token)] != ' ' {
			text = token + " " + strings.TrimLeft(text[len(token):], "\t\r\n")
		}
		if p.resume != "" {
			check, cancelCheck := context.WithTimeout(ctx, 3*time.Second)
			access := fileSessionAccess(check, "pi", p.resume, p.worktree, process.PID())
			cancelCheck()
			if access != "available" {
				return piSessionOwnershipError()
			}
		}
		if err := p.service.commitChatDispatch(p.execution); err != nil {
			return err
		}
		if p.begins && p.boundSessionID != "" {
			if err := p.recordEditBoundary(p.boundSessionID, "empty", ""); err != nil {
				return err
			}
		}
		if err := send(map[string]any{"type": "prompt", "id": promptID, "message": text, "images": images}); err != nil {
			return err
		}
		promptSent = true
		return nil
	}
	// Why the Turn failed is told however it ends.
	complete := func() error {
		if status == "failed" && responseError != "" {
			return readChatFailure(errors.New(responseError), responseError, time.Now())
		}
		return p.complete(status)
	}
	completeWithUsage := func() error {
		result := complete()
		if result != nil && !errors.Is(result, errChatTurnComplete) {
			return result
		}
		// The turn is already durable. Allow one short local RPC round trip
		// before releasing this process to the next queued turn. A late reply
		// is ignored by whoever reads the process next.
		statsID := uuid.NewString()
		if send(map[string]any{"type": "get_session_stats", "id": statsID}) != nil {
			return result
		}
		deadline := time.After(250 * time.Millisecond)
		for {
			select {
			case line, ok := <-process.lines:
				if !ok {
					return result
				}
				var response struct {
					ID      string
					Success bool
					Data    struct {
						ContextUsage struct{ Tokens, ContextWindow any }
					}
				}
				if json.Unmarshal(line, &response) != nil || response.ID != statsID {
					process.hold(line)
					continue
				}
				if response.Success {
					_ = p.reportUsage(contextTokenCount(response.Data.ContextUsage.Tokens), response.Data.ContextUsage.ContextWindow)
				}
				return result
			case <-deadline:
				return result
			case <-ctx.Done():
				return result
			}
		}
	}
	var steering *chatDirectInput
	var steerText string
	var steerAck bool
	var steerTimeout <-chan time.Time
	var steerTimer *time.Timer
	var firstUserSeen bool
	if adopted {
		if err := bindSession(process.session, process.directSessionID); err != nil {
			return err
		}
		if err := p.started(); err != nil {
			return err
		}
		promptSent, promptAccepted = true, true
	}
	wake := p.service.directSignal(p.execution)
	defer func() {
		if steerTimer != nil {
			steerTimer.Stop()
		}
		if steering != nil && !transferred {
			discardProcess = true
			_ = p.service.settleDirect(*steering, p.execution.logicalTurn, errChatDirectUnconfirmed, true)
		}
	}()
	stopFiles, filesDone := make(chan struct{}), make(chan struct{})
	go p.followPiAgents(stopFiles, filesDone)
	defer func() {
		close(stopFiles)
		<-filesDone
		if status == "completed" && (result == nil || errors.Is(result, errChatTurnComplete)) && parent.Err() == nil {
			p.followDetachedPiTranscripts(parent)
		}
	}()
	toolInputs := map[string]any{}
	replaced := map[string]*string{} // What the files of writes held before, by call.
	agentAliases := map[string]string{}
	awaitChildSettlement := false
	// Pi reads no input until its extensions have started, so a question one of
	// them asks by then cannot be answered.
	stateKnown, startupQuestion := adopted, ""
	startupError := func(err error) error {
		if !stateKnown && startupQuestion != "" {
			return fmt.Errorf("A Pi extension asked %q while Pi was starting, before Pi can receive an answer", startupQuestion)
		}
		if !stateKnown {
			return chatFailure{error: err, reason: c.ChatFailureProviderStart}
		}
		return err
	}
	startup, questionOpen := time.NewTimer(process.readyLimit()), false
	defer startup.Stop()
	held := process.takeHeld()
	for {
		var line []byte
		var open bool
		lines := process.lines
		if len(held) > 0 {
			lines = held
		}
		select {
		case line, open = <-lines:
			if !open {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !stateKnown {
					return startupError(process.ended(errors.New("Pi quit while starting")))
				}
				return process.ended(errors.New("Pi disconnected before the turn settled; its final result is unknown"))
			}
		case <-startup.C:
			if promptSent || running {
				continue
			}
			// The time the user took to answer is not Pi's.
			if stateKnown && questionOpen {
				questionOpen = p.awaitingReply()
				startup.Reset(process.stepLimit)
				continue
			}
			return startupError(errors.New("Pi did not become ready for the message"))
		case <-wake:
			if !promptAccepted || settled || steering != nil || p.thread.IsSideChat() || command != "" {
				continue
			}
			item, ok := p.service.nextDirect(p.execution)
			if !ok {
				continue
			}
			parts, err := p.directMedia(ctx, item)
			var images []map[string]string
			if err == nil {
				images, err = piChatImages(parts)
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
			steering, steerText, steerAck = &item, chatDirectText(parts), false
			if err := send(map[string]any{"type": "prompt", "id": item.input.MessageID, "message": steerText, "images": images, "streamingBehavior": "steer"}); err != nil {
				return err
			}
			steerTimer = time.NewTimer(10 * time.Second)
			steerTimeout = steerTimer.C
			continue
		case <-steerTimeout:
			return errChatDirectUnconfirmed
		case <-ctx.Done():
			// Agents run inside Pi and end only with its process.
			if p.execution.stopped() && promptAccepted && steering == nil && !p.startedAgents() {
				rested = process.stopTurn()
				if rested {
					endStrayCommands(process.cmd, stepStarted)
				}
			}
			return ctx.Err()
		}
		var event map[string]any
		if err = json.Unmarshal(line, &event); err != nil {
			return err
		}
		if err = p.piAgent(event, agentAliases); err != nil {
			return err
		}
		switch chatProviderString(event, "type") {
		case "tool_execution_start", "tool_execution_update", "tool_execution_end":
			if !promptSent && !running || event["sessionId"] != nil && event["sessionId"] != p.boundSessionID {
				continue
			}
			id := chatProviderString(event, "toolCallId")
			if id == "" {
				continue
			}
			name := chatProviderString(event, "toolName")
			if parent := chatProviderString(event, "parentToolCallId"); parent != "" {
				root, _, _ := strings.Cut(parent, "/")
				partial := chatProviderObject(event, "partialResult")
				if event["type"] == "tool_execution_end" {
					partial = chatProviderObject(event, "result")
				}
				state := "running"
				if event["type"] == "tool_execution_end" {
					state = "done"
					if event["isError"] == true {
						state = "failed"
					}
				}
				err = p.emit("pi.nestedTool", map[string]any{"itemId": root, "item": map[string]any{"id": id, "parent": parent, "name": name, "status": state, "output": limitHistoryText(historyText(partial), 4096)}}, "")
				break
			}
			if name == "Agent" || name == "subagent" || name == "bg_wait" || name == "get_subagent_result" {
				continue
			}
			args := event["args"]
			if args != nil {
				toolInputs[id] = args
			} else {
				args = toolInputs[id]
			}
			item := map[string]any{"id": id, "type": "tool", "command": name, "input": args, "activityPhase": event["activityPhase"]}
			method := "item/started"
			if event["type"] == "tool_execution_update" {
				item["result"] = event["partialResult"]
			}
			if event["type"] == "tool_execution_end" {
				method = "item/completed"
				item["result"] = event["result"]
				if event["isError"] == true {
					item["status"] = "failed"
				}
			}
			if err := p.emit(method, map[string]any{"item": item}, ""); err != nil {
				return err
			}
			if event["type"] == "tool_execution_end" {
				delete(toolInputs, id)
				if (name == "edit" || name == "write") && event["isError"] == false {
					err = p.edited(piFileEdit(accountObject(args), chatProviderObject(event, "result"), replaced[id]))
				}
				delete(replaced, id)
			}
		case "response":
			id := chatProviderString(event, "id")
			if steering != nil && id == steering.input.MessageID {
				steerTimer.Stop()
				steerTimeout = nil
				if event["success"] != true {
					err = p.service.settleDirect(*steering, p.execution.logicalTurn, fmt.Errorf("Pi: %s", chatProviderString(event, "error")), false)
					steering = nil
				} else {
					switch chatProviderObject(event, "data")["disposition"] {
					case "started":
						result := p.complete("completed")
						if errors.Is(result, errChatTurnComplete) {
							process.session, process.directSessionID = sessionFile, p.boundSessionID
							transferred = p.service.handoffDirect(*steering, chatDirectProcess{pi: process})
						}
						return result
					case "handled":
						err = p.service.settleDirect(*steering, p.execution.logicalTurn, nil, false)
						steering = nil
					case "queued":
						steerAck = true
					}
				}
				if err != nil {
					return err
				}
				if settled {
					if steering != nil {
						discardProcess = true
					}
					if discardProcess {
						return complete()
					}
					return completeWithUsage()
				}
				continue
			}
			if id != stateID && id != modelID && id != effortID && id != promptID && id != commandID {
				continue
			}
			if event["success"] != true {
				detail := chatProviderString(event, "error")
				return readChatFailure(fmt.Errorf("Pi %s failed: %s", chatProviderString(event, "command"), detail), detail, time.Now())
			}
			startup.Reset(process.stepLimit)
			if id == stateID {
				stateKnown, process.answered = true, true
				data := chatProviderObject(event, "data")
				cursor := chatProviderString(data, "sessionFile")
				if p.resume != "" && !sameHistoryPath(cursor, p.resume) {
					if process.directSessionID == "" {
						return errors.New("Pi did not resume the selected session file")
					}
					p.resume = cursor // An extension moved Pi since the last turn.
				}
				running = running || data["isStreaming"] == true
				if err = bindSession(cursor, chatProviderString(data, "sessionId")); err == nil {
					err = proceed(func() error {
						return send(map[string]any{"type": "set_model", "id": modelID, "provider": modelProvider, "modelId": model})
					})
				}
			} else if id == modelID && effort != "" {
				// Choosing a model resets Pi to its configured thinking level.
				err = send(map[string]any{"type": "set_thinking_level", "id": effortID, "level": effort})
			} else if id == modelID || id == effortID {
				if command != "" {
					err = send(map[string]any{"type": "get_commands", "id": commandID})
				} else {
					err = proceed(startPrompt)
				}
			} else if id == commandID {
				commands, _ := chatProviderObject(event, "data")["commands"].([]any)
				known := false
				for _, raw := range commands {
					item, _ := raw.(map[string]any)
					if chatProviderString(item, "name") == command {
						known = true
						break
					}
				}
				if !known {
					return errors.New("The Pi command is unavailable in this Worktree")
				}
				err = proceed(startPrompt)
			} else {
				if !promptSent || promptAccepted {
					continue
				}
				if err = p.started(); err != nil {
					return err
				}
				promptAccepted = true
				p.service.directSignal(p.execution)
				if handled = chatProviderObject(event, "data")["disposition"] == "handled"; handled && !running {
					if err = followSession(); err != nil {
						return err
					}
					if !settled {
						return p.complete("completed")
					}
				}
				if settled {
					return completeWithUsage()
				}
			}
		case "message_start":
			if msg := chatProviderObject(event, "message"); promptSent && msg["role"] == "user" {
				if firstUserSeen && steering != nil && steerAck {
					if err = p.service.settleDirect(*steering, p.execution.logicalTurn, nil, false); err != nil {
						return err
					}
					steering = nil
				}
				firstUserSeen = true
			}
			if msg := chatProviderObject(event, "message"); (promptSent || running) && msg["role"] == "assistant" {
				stamp := fmt.Sprint(msg["timestamp"])
				if seenMessages[stamp] && stamp != messageStamp {
					continue
				}
				if stamp == "<nil>" || stamp != messageStamp {
					beginMessage(stamp)
				}
				status = "completed"
				responseError = ""
				err = retry(nil)
			}
		case "message_update":
			if !promptSent && !running {
				continue
			}
			msg := chatProviderObject(event, "message")
			if stamp := fmt.Sprint(msg["timestamp"]); stamp != "<nil>" && stamp != messageStamp {
				continue
			}
			part := chatProviderObject(event, "assistantMessageEvent")
			index, valid := part["contentIndex"].(float64)
			if !valid || index < 0 || index != float64(int(index)) {
				continue
			}
			idx := int(index)
			typ := chatProviderString(part, "type")
			switch typ {
			case "thinking_end", "text_end":
				kind := "agentMessage"
				if typ == "thinking_end" {
					kind = "reasoning"
				}
				blockKinds[idx] = kind
				if body, ok := part["content"].(string); ok {
					err = snapshot(idx, kind, body)
				}
			case "thinking_delta", "text_delta":
				id := fmt.Sprintf("%d:%v", block, idx)
				if finalBlocks[id] {
					continue
				}
				method := "item/agentMessage/delta"
				if typ == "thinking_delta" {
					method = "item/reasoning/textDelta"
					blockKinds[idx] = "reasoning"
				} else {
					blockKinds[idx] = "agentMessage"
				}
				if delta := chatProviderString(part, "delta"); delta != "" {
					err = p.emit(method, map[string]any{"itemId": id, "delta": delta}, "")
				}
			}
		case "message_end":
			if !promptSent && !running {
				continue
			}
			msg := chatProviderObject(event, "message")
			if promptSent && p.resume != "" && msg["role"] == "user" {
				if userTimestamp == 0 {
					userTimestamp, _ = msg["timestamp"].(float64)
				} else {
					userTimestamp = -1
				}
			}
			if msg["role"] != "assistant" {
				continue
			}
			stamp := fmt.Sprint(msg["timestamp"])
			if seenMessages[stamp] && stamp != messageStamp {
				continue
			}
			if block == 0 || (stamp != "<nil>" && stamp != messageStamp) {
				beginMessage(stamp)
			}
			parts, hasSnapshot := msg["content"].([]any)
			for index, raw := range parts {
				part := accountObject(raw)
				switch part["type"] {
				case "toolCall":
					if id := chatProviderString(part, "id"); id != "" && part["arguments"] != nil {
						toolInputs[id] = part["arguments"]
					}
				case "text":
					if blockKinds[index] == "agentMessage" {
						delete(blockKinds, index)
					}
					err = snapshot(index, "agentMessage", chatProviderString(part, "text"))
				case "thinking":
					if blockKinds[index] == "reasoning" {
						delete(blockKinds, index)
					}
					err = snapshot(index, "reasoning", chatProviderString(part, "thinking"))
				}
				if err != nil {
					return err
				}
			}
			if hasSnapshot {
				for index, kind := range blockKinds {
					if err = snapshot(index, kind, ""); err != nil {
						return err
					}
				}
				clear(blockKinds)
			}
			switch msg["stopReason"] {
			case "error":
				status = "failed"
				responseError = chatProviderString(msg, "errorMessage")
			case "aborted":
				status = "interrupted"
			}
		case "summarization_retry_scheduled", "summarization_retry_attempt_start", "summarization_retry_finished":
			if p.autoCompactStatus == "running" {
				err = p.emit("pi.compactionRetry", map[string]any{"itemId": "auto-compact:" + p.autoCompactID, "item": map[string]any{"message": event["errorMessage"]}}, "")
			}
		case "auto_retry_start":
			if !promptSent && !running {
				continue
			}
			delay, _ := event["delayMs"].(float64)
			err = retry(map[string]any{"type": "retry", "attempt": event["attempt"], "maxAttempts": event["maxAttempts"], "next": time.Now().UnixMilli() + int64(delay), "message": event["errorMessage"]})
		case "auto_retry_end":
			err = retry(nil)
			if event["success"] == false {
				status = "failed"
				if detail := chatProviderString(event, "finalError"); detail != "" {
					responseError = detail
				}
			}
		case "compaction_start", "compaction_end":
			if !promptSent && !running || (event["reason"] != "threshold" && event["reason"] != "overflow") {
				continue
			}
			if event["type"] == "compaction_start" {
				err = p.autoCompact("", "running", "")
				break
			}
			outcome := "completed"
			detail := chatProviderString(event, "errorMessage")
			switch {
			case event["aborted"] == true:
				outcome = "interrupted"
			case detail != "" || event["result"] == nil:
				outcome = "failed"
			}
			err = p.autoCompact("", outcome, detail)
			if outcome == "completed" && event["willRetry"] == true {
				status = "completed"
			}
		case "extension_ui_request":
			if event["method"] == "notify" && event["message"] == "HEARTH_CHILD_DRAIN" {
				awaitChildSettlement = true
				continue
			}
			if raw, ok := strings.CutPrefix(chatProviderString(event, "message"), "HEARTH_FILE_BEFORE "); ok && event["method"] == "notify" {
				var file struct {
					ID   string
					Text string
				}
				if json.Unmarshal([]byte(raw), &file) == nil {
					replaced[file.ID] = &file.Text
				}
				continue
			}
			// An extension can ask before the message is sent, such as when the
			// model changes, and holds Pi until it is answered.
			if !promptSent {
				asked := p.asksPiQuestion(event)
				if err = p.handlePiQuestion(ctx, event, send); err == nil && asked {
					questionOpen = true
					if !stateKnown {
						startupQuestion = chatProviderString(event, "title")
						startup.Reset(process.stepLimit)
					}
				}
				break
			}
			switch event["method"] {
			case "notify":
				kind := "notice"
				if event["notifyType"] == "warning" || event["notifyType"] == "error" {
					kind = "warning"
				}
				err = p.emitPiNotice("pi:notice:"+chatProviderString(event, "id"), kind, "done", chatProviderString(event, "message"))
			case "setStatus":
				key := chatProviderString(event, "statusKey")
				body := chatProviderString(event, "statusText")
				if key != "" {
					state := "running"
					if body == "" {
						state = "resolved"
					}
					err = p.emitPiNotice("pi:status:"+key, "provider-status", state, body)
				}
			default:
				err = p.handlePiQuestion(ctx, event, send)
			}
		case "extension_error":
			if promptSent {
				err = p.emitPiNotice("pi:error:"+uuid.NewString(), "warning", "done", strings.TrimSpace(chatProviderString(event, "extensionPath")+" · "+chatProviderString(event, "error")))
			}
		case "agent_start":
			running = true
		case "agent_end", "agent_settled":
			// Current Pi emits agent_end before automatic compaction and retry.
			// Its agent_settled event also accounts for in-process children.
			if event["type"] == "agent_end" && (!process.legacySettlement || awaitChildSettlement || event["willRetry"] == true) {
				continue
			}
			running = false
			if !promptSent {
				// How that run ended says nothing about the message.
				status, responseError, awaitChildSettlement = "completed", "", false
				startup.Reset(process.stepLimit)
				if err = retry(nil); err == nil && next != nil {
					err = next()
					next = nil
				}
			} else {
				if event["aborted"] == true {
					status = "interrupted"
				}
				if !settled && journal != nil && userTimestamp > 0 {
					if id := piTurnUserEntry(journal, userTimestamp); id != "" {
						if err = p.recordEditBoundary(p.boundSessionID, "before-entry", id); err != nil {
							return err
						}
					}
				}
				settled = true
				if promptAccepted && steering == nil {
					if handled {
						if err = followSession(); err != nil {
							return err
						}
					}
					return completeWithUsage()
				}
				if steering != nil && steerAck {
					discardProcess = true
					return complete()
				}
			}
		}
		if err != nil {
			return err
		}
	}
}

// startedAgents tells whether the turn's Provider began any Agent of its own.
func (p *chatProviderTurn) startedAgents() bool {
	storage := p.service.storage
	storage.mu.Lock()
	defer storage.mu.Unlock()
	started := true
	err := storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_provider_agents WHERE parent_thread_id=? AND json_extract(snapshot_json,'$.originTurnId')=?)`, p.thread.ID, p.execution.logicalTurn).Scan(&started)
	return err != nil || started
}

func piChatImages(input []codex.TurnInput) ([]map[string]string, error) {
	images := []map[string]string{}
	for _, part := range input {
		if part.Type != "image" {
			continue
		}
		meta, data, valid := strings.Cut(part.URL, ",")
		if !valid || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
			return nil, errors.New("Invalid Pi image")
		}
		images = append(images, map[string]string{"type": "image", "data": data, "mimeType": strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64")})
	}
	return images, nil
}

// Ambiguous or unreadable entries leave editing unavailable for this turn.
func piTurnUserEntry(journal io.Reader, timestamp float64) string {
	scan := bufio.NewScanner(journal)
	scan.Buffer(make([]byte, 4096), 16<<20)
	// Inherit the boundary only along the active branch, as Pi does for forks.
	type boundary struct {
		target    string
		ambiguous bool
	}
	byID := map[string]boundary{}
	var current boundary
	for scan.Scan() {
		var entry struct {
			Type, ID, ParentID string
			Message            struct {
				Role      string
				Timestamp float64
			}
		}
		if json.Unmarshal(scan.Bytes(), &entry) != nil || entry.ID == "" {
			return ""
		}
		current = byID[entry.ParentID]
		if entry.Type == "message" && entry.Message.Role == "user" && entry.Message.Timestamp == timestamp {
			current.ambiguous = current.target != ""
			current.target = entry.ID
		}
		byID[entry.ID] = current
	}
	if scan.Err() != nil || current.ambiguous {
		return ""
	}
	return current.target
}

func (service *ChatService) piActionQuestions(execution *chatExecution, thread c.ChatThread, cfg c.ProviderInstanceConfig) *chatProviderTurn {
	p := &chatProviderTurn{service: service, execution: execution, thread: thread, config: cfg, nativeID: thread.ID, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
	execution.mu.Lock()
	execution.providerReply = p.reply
	execution.mu.Unlock()
	return p
}
func (p *chatProviderTurn) expirePiQuestions() {
	p.mu.Lock()
	ids := make([]string, 0, len(p.requestIDs))
	for id := range p.requestIDs {
		ids = append(ids, id)
	}
	p.mu.Unlock()
	for _, providerID := range ids {
		_ = p.expire(providerID)
	}
}

// asksPiQuestion tells whether event is a question not asked before. Extensions
// report their status and notices the same way.
func (p *chatProviderTurn) asksPiQuestion(event map[string]any) bool {
	if !isPiQuestion(event) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requestIDs[chatProviderString(event, "id")] == ""
}

// isPiQuestion tells whether an extension's request waits for an answer.
func isPiQuestion(event map[string]any) bool {
	switch event["method"] {
	case "select", "confirm", "input", "editor":
		return chatProviderString(event, "id") != ""
	}
	return false
}

// piQuestionLimit is how long Pi waits for an answer to a question, if not
// without end.
func piQuestionLimit(event map[string]any) (time.Duration, bool) {
	timeout, ok := event["timeout"].(float64)
	return time.Duration(min(timeout, 86400000*365) * float64(time.Millisecond)), ok && timeout > 0
}

func (p *chatProviderTurn) handlePiQuestion(ctx context.Context, event map[string]any, send func(map[string]any) error) error {
	if !isPiQuestion(event) {
		return nil
	}
	operation, id := chatProviderString(event, "method"), chatProviderString(event, "id")
	event["operation"] = operation
	event["canCancel"] = true
	p.mu.Lock()
	duplicate := p.requestIDs[id] != ""
	p.mu.Unlock()
	if duplicate {
		return nil
	}
	var deadline time.Time
	if limit, ok := piQuestionLimit(event); ok {
		deadline = time.Now().Add(limit)
		event["expiresAt"] = deadline.UnixMilli()
	}
	if call := chatProviderString(event, "toolCallId"); call != "" {
		event["itemId"] = call
	}
	err := p.request("provider.question", id, event, func(_ context.Context, decision string, answers map[string][]string) error {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			p.mu.Lock()
			requestID := p.requestIDs[id]
			p.mu.Unlock()
			_ = p.emit("serverRequest/resolved", map[string]any{"requestId": requestID, "cancelled": true, "expired": true}, "")
			return errors.New("Pi question expired")
		}
		reply := map[string]any{"type": "extension_ui_response", "id": id}
		if decision == "cancel" {
			reply["cancelled"] = true
			return send(reply)
		}
		for _, values := range answers {
			if len(values) == 0 {
				continue
			}
			if operation == "confirm" {
				reply["confirmed"] = values[0] == "true"
			} else {
				reply["value"] = values[0]
			}
		}
		if len(reply) == 2 {
			reply["cancelled"] = true
		}
		return send(reply)
	})
	if err == nil && !deadline.IsZero() {
		go func() {
			timer := time.NewTimer(time.Until(deadline))
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-timer.C:
				_ = p.resolveProviderRequest(id, nil, true)
			}
		}()
	}
	return err
}

const piForkMoved = "moved"

// Ask Pi to fork before the exact user entry, then confirm the new session file before binding the Chat.
// An empty operation publishes the copy `--fork` makes of the whole source,
// which is the source's latest position even while another process appends to it.
// So does piForkMoved, for a source that belongs to another folder: the Chat's
// own before that moved. An empty sessionID accepts the source's own session ID.
func forkPiChat(ctx context.Context, cfg c.ProviderInstanceConfig, worktree string, env map[string]string, source, sessionID, entry, operation string, questions *chatProviderTurn) (string, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	moved := operation == piForkMoved
	if moved {
		operation = ""
	}
	f, err := os.Open(source)
	if err != nil {
		return "", "", err
	}
	var header struct{ Type, ID, CWD string }
	line, readErr := bufio.NewReader(io.LimitReader(f, 65536)).ReadBytes('\n')
	_ = f.Close()
	if readErr == nil && sessionID == "" && json.Unmarshal(line, &header) == nil {
		sessionID = header.ID
	}
	if readErr != nil || json.Unmarshal(line, &header) != nil || header.Type != "session" || header.ID == "" || header.ID != sessionID || !moved && !sameHistoryPath(header.CWD, worktree) {
		return "", "", errors.New("Pi fork source changed")
	}
	// Opening the original with --session allows startup events to append to it.
	stage, err := os.MkdirTemp(filepath.Dir(source), ".hearth-fork-")
	if err != nil {
		return "", "", err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	args := append(append([]string{}, cfg.LaunchArgs...), "--mode", "rpc", "--session-dir", stage, "--fork", source)
	cmd, in, out, err := startCatalogCommand(ctx, cfg.BinaryPath, args, providers.ProbeCommandOptions{Cwd: worktree, Env: probeEnvironmentEntries(env), Kind: "pi"})
	if err != nil {
		return "", "", err
	}
	defer func() { cancel(); _ = in.Close(); _ = cmd.Wait() }()
	var writeMu sync.Mutex
	send := func(msg map[string]any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return json.NewEncoder(in).Encode(msg)
	}
	call := func(kind string) (map[string]any, error) {
		id := uuid.NewString()
		req := map[string]any{"type": kind, "id": id}
		if kind == "fork" {
			req["entryId"], req["position"] = entry, "before"
		}
		if err := send(req); err != nil {
			return nil, err
		}
		for out.Scan() {
			var ev map[string]any
			if err := json.Unmarshal(out.Bytes(), &ev); err != nil {
				return nil, err
			}
			if ev["type"] == "extension_ui_request" {
				if questions != nil {
					if err := questions.handlePiQuestion(ctx, ev, send); err != nil {
						return nil, err
					}
				} else if id := chatProviderString(ev, "id"); id != "" {
					if err := send(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true}); err != nil {
						return nil, err
					}
				}
				continue
			}
			if ev["type"] != "response" || ev["id"] != id {
				continue
			}
			if ev["success"] != true {
				return nil, errors.New("Pi could not confirm the session fork")
			}
			return chatProviderObject(ev, "data"), nil
		}
		if err := out.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("Pi exited before confirming the fork")
	}
	state, err := call("get_state")
	if err != nil {
		return "", "", err
	}
	clone := chatProviderString(state, "sessionFile")
	cloneID := chatProviderString(state, "sessionId")
	if cloneID == "" || cloneID == sessionID || clone == "" || sameHistoryPath(clone, source) || !sameHistoryPath(filepath.Dir(clone), stage) {
		return "", "", errors.New("Pi fork source changed")
	}
	child, id := clone, cloneID
	if operation != "" {
		result, err := call(operation)
		if err != nil {
			return "", "", err
		}
		if result["cancelled"] != false {
			return "", "", errors.New("Pi cancelled the fork")
		}
		state, err = call("get_state")
		if err != nil {
			return "", "", err
		}
		child, id = chatProviderString(state, "sessionFile"), chatProviderString(state, "sessionId")
		if id == cloneID || sameHistoryPath(child, clone) {
			return "", "", errors.New("Pi returned an unrelated session file")
		}
	}
	if id == "" || id == sessionID || !filepath.IsAbs(child) || filepath.Ext(child) != ".jsonl" || sameHistoryPath(child, source) || !sameHistoryPath(filepath.Dir(child), stage) {
		return "", "", errors.New("Pi returned an unrelated session file")
	}
	// Publish only the confirmed child, with its durable parent in the header.
	f, err = os.Open(child)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = f.Close() }()
	reader := bufio.NewReader(f)
	line, err = reader.ReadBytes('\n')
	var childHeader map[string]json.RawMessage
	if err != nil || json.Unmarshal(line, &childHeader) != nil || json.Unmarshal(line, &header) != nil || header.ID != id || header.Type != "session" || !sameHistoryPath(header.CWD, worktree) {
		return "", "", errors.New("Pi fork header changed")
	}
	childHeader["parentSession"], _ = json.Marshal(source)
	tmp, err := os.CreateTemp(stage, "publish-")
	if err != nil {
		return "", "", err
	}
	err = json.NewEncoder(tmp).Encode(childHeader)
	if err == nil {
		_, err = io.Copy(tmp, reader)
	}
	closeErr := tmp.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return "", "", err
	}
	published := filepath.Join(filepath.Dir(source), filepath.Base(child))
	if err = os.Link(tmp.Name(), published); err != nil {
		return "", "", err
	}
	return published, id, nil
}

func (p *chatProviderTurn) emitPiNotice(id, kind, status, body string) error {
	return p.emit("provider.notice", map[string]any{"itemId": id, "item": map[string]string{"kind": kind, "status": status, "title": "Pi", "message": body}}, "")
}
