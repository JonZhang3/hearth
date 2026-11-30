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
	c "github.com/JonZhang3/hearth/internal/contracts"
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
	process, _ := p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*piProcess)
	if process != nil && (process.session != p.resume || process.side != p.thread.IsSideChat()) {
		go process.close()
		process = nil
	}
	var err error
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		if process, err = p.service.startPiProcess(ctx, p.thread, p.config, p.worktree, p.env, p.resume); err != nil {
			return err
		}
		p.execution.timing.mark("launch")
	}
	var sessionFile string
	defer func() {
		if p.settled && ctx.Err() == nil && sessionFile != "" {
			process.session = sessionFile
			p.keep(process, fingerprint, sessionFile)
		} else {
			go process.close()
		}
	}()
	abort := context.AfterFunc(ctx, func() { go process.close() })
	defer abort()
	send := process.send
	stateID, modelID, promptID, commandID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	command := p.command
	if err = send(map[string]any{"type": "get_state", "id": stateID}); err != nil {
		return err
	}
	modelProvider, model, ok := strings.Cut(p.selection.Model, "/")
	if !ok {
		return errors.New("Pi model identity has no Provider")
	}
	block := 0
	status := "completed"
	var journal *os.File
	defer func() {
		if journal != nil {
			_ = journal.Close()
		}
	}()
	var userTimestamp float64
	promptSent, promptAccepted, settled := false, false, false
	startPrompt := func() error {
		images := []map[string]string{}
		for _, part := range p.input {
			if part.Type != "image" {
				continue
			}
			meta, data, valid := strings.Cut(part.URL, ",")
			if !valid || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
				return errors.New("Invalid Pi image")
			}
			images = append(images, map[string]string{"type": "image", "data": data, "mimeType": strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64")})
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
			access := fileSessionAccess(check, "pi", p.resume, process.PID())
			cancelCheck()
			if access != "available" {
				return piSessionOwnershipError()
			}
		}
		if err := send(map[string]any{"type": "prompt", "id": promptID, "message": text, "images": images}); err != nil {
			return err
		}
		promptSent = true
		return nil
	}
	completeWithUsage := func() error {
		result := p.complete(status)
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
	stopFiles, filesDone := make(chan struct{}), make(chan struct{})
	go p.followPiAgents(stopFiles, filesDone)
	defer func() {
		close(stopFiles)
		<-filesDone
		if status == "completed" && (result == nil || errors.Is(result, errChatTurnComplete)) && parent.Err() == nil {
			p.followDetachedPiTranscripts(parent)
		}
	}()
	agentAliases := map[string]string{}
	awaitChildSettlement := false
	for line := range process.lines {
		var event map[string]any
		if err = json.Unmarshal(line, &event); err != nil {
			return err
		}
		if err = p.piAgent(event, agentAliases); err != nil {
			return err
		}
		switch chatProviderString(event, "type") {
		case "response":
			id := chatProviderString(event, "id")
			if id != stateID && id != modelID && id != promptID && id != commandID {
				continue
			}
			if event["success"] != true {
				return fmt.Errorf("Pi %s failed: %s", chatProviderString(event, "command"), chatProviderString(event, "error"))
			}
			if id == stateID {
				data := chatProviderObject(event, "data")
				cursor := chatProviderString(data, "sessionFile")
				if p.resume != "" && !sameHistoryPath(cursor, p.resume) {
					return errors.New("Pi did not resume the selected session file")
				}
				sessionFile = cursor
				p.piFiles.Lock()
				p.piFiles.parentSession = cursor
				p.piFiles.parentID = chatProviderString(data, "sessionId")
				p.piFiles.Unlock()
				if err = p.bind(cursor, chatProviderString(data, "sessionId")); err == nil {
					err = send(map[string]any{"type": "set_model", "id": modelID, "provider": modelProvider, "modelId": model})
				}
			} else if id == modelID {
				if command != "" {
					err = send(map[string]any{"type": "get_commands", "id": commandID})
				} else {
					err = startPrompt()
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
				err = startPrompt()
			} else {
				if !promptSent || promptAccepted {
					continue
				}
				if err = p.started(); err != nil {
					return err
				}
				promptAccepted = true
				if chatProviderObject(event, "data")["disposition"] == "handled" {
					return p.complete("completed")
				}
				if settled {
					return completeWithUsage()
				}
			}
		case "message_start":
			if chatProviderString(chatProviderObject(event, "message"), "role") == "assistant" {
				block++
			}
		case "message_update":
			if !promptSent {
				continue
			}
			part := chatProviderObject(event, "assistantMessageEvent")
			method := "item/agentMessage/delta"
			switch chatProviderString(part, "type") {
			case "thinking_delta":
				method = "item/reasoning/textDelta"
			case "text_delta":
			default:
				continue
			}
			if delta := chatProviderString(part, "delta"); delta != "" {
				err = p.emit(method, map[string]any{"itemId": fmt.Sprintf("%d:%v", block, part["contentIndex"]), "delta": delta}, "")
			}
		case "message_end":
			msg := chatProviderObject(event, "message")
			if promptSent && p.resume != "" && msg["role"] == "user" {
				if userTimestamp == 0 {
					userTimestamp, _ = msg["timestamp"].(float64)
				} else {
					userTimestamp = -1
				}
			}
			switch chatProviderString(msg, "stopReason") {
			case "error":
				status = "failed"
			case "aborted":
				status = "interrupted"
			}
		case "extension_ui_request":
			if event["method"] == "notify" && event["message"] == "HEARTH_CHILD_DRAIN" {
				awaitChildSettlement = true
				continue
			}
			if promptSent {
				err = p.handlePiQuestion(event, send)
			}
		case "agent_end", "agent_settled":
			// In-process children can enqueue a follow-up between end and settlement.
			if event["type"] == "agent_end" && awaitChildSettlement {
				continue
			}
			if promptSent {
				if !settled && journal != nil && userTimestamp > 0 {
					if id := piTurnUserEntry(journal, userTimestamp); id != "" {
						if err = p.recordEditBoundary(p.boundSessionID, "before-entry", id); err != nil {
							return err
						}
					}
				}
				settled = true
				if promptAccepted {
					return completeWithUsage()
				}
			}
		}
		if err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return errors.New("Pi disconnected before the turn settled")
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
	for providerID := range p.requestIDs {
		_ = p.expire(providerID)
	}
}

func (p *chatProviderTurn) handlePiQuestion(event map[string]any, send func(map[string]any) error) error {
	operation, id := chatProviderString(event, "method"), chatProviderString(event, "id")
	if id == "" {
		return nil
	}
	switch operation {
	case "select", "confirm", "input", "editor":
	default:
		return nil
	}
	event["operation"] = operation
	return p.request("provider.question", id, event, func(_ context.Context, _ string, answers map[string][]string) error {
		reply := map[string]any{"type": "extension_ui_response", "id": id}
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
}

// Ask Pi to fork before the exact user entry, then confirm the new session file before binding the Chat.
// An empty operation publishes the copy `--fork` makes of the whole source,
// which is the source's latest position even while another process appends to it.
// An empty sessionID accepts the source's own session ID.
func forkPiChat(ctx context.Context, cfg c.ProviderInstanceConfig, worktree string, env map[string]string, source, sessionID, entry, operation string, questions *chatProviderTurn) (string, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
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
	if readErr != nil || json.Unmarshal(line, &header) != nil || header.Type != "session" || header.ID == "" || header.ID != sessionID || !sameHistoryPath(header.CWD, worktree) {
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
					if err := questions.handlePiQuestion(ev, send); err != nil {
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
