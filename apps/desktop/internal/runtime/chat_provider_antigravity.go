package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

const (
	// antigravityPromptLimit is how many bytes of text one message may have.
	// Antigravity cuts a message at 192,000 without a word, and the new message
	// stands at the end.
	antigravityPromptLimit = 190_000
)

// antigravityModes are Antigravity's modes for the Chat's permission modes.
var antigravityModes = map[string]string{
	"provider-default": "default", "antigravity-default": "default", "antigravity-accept-edits": "accept-edits", "antigravity-auto": "auto",
}

// antigravityExitCode opens the output of a command that ended.
const antigravityExitCode = "Command exited with code "

// antigravityTurn is a turn that Antigravity runs.
type antigravityTurn struct {
	acpTurn
	process *antigravityProcess
	// accepted is set once Antigravity has the message itself, after the parts
	// of a long handoff.
	accepted bool
	// step names the last step of the reply, where a copy of the session can end.
	step  string
	begun map[string]bool // The texts that have something to show.
	// question is the newest call of Antigravity's own question tool.
	question string
}

// runAntigravity sends the message to the Chat's Antigravity session and follows
// the turn until it ends.
func (p *chatProviderTurn) runAntigravity(parent context.Context) (result error) {
	prompts, err := antigravityPrompts(p.text(), p.handoff)
	if err != nil {
		return err
	}
	images, err := piChatImages(p.input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fingerprint := p.service.antigravityLaunchFingerprint(p.config, p.thread.WorktreeID, p.worktree, p.env, p.home)
	process, _ := p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*antigravityProcess)
	if process != nil && (process.session != p.resume || process.side != p.thread.IsSideChat() || p.outdatedContext(process.launch)) {
		go process.close()
		process = nil
	}
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		reportChatTurnStage(ctx, chatProcessStage(p.resume != ""))
		if process, err = p.service.startAntigravityProcess(ctx, p.thread, p.config, p.worktree, p.env, p.resume); err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
		p.execution.timing.mark("launch")
	}
	process.fingerprint = cmp.Or(process.fingerprint, fingerprint)
	p.execution.browserSource = process.launch.browserSource
	t := &antigravityTurn{acpTurn: acpTurn{chatProviderTurn: p, acp: process.acpProcess}, process: process, begun: map[string]bool{}}
	var rested, partial bool
	defer func() {
		if partial && !t.accepted {
			// The session knows a part of the conversation. Telling it everything
			// again would repeat that part.
			result = errors.Join(result, p.service.storage.dropChatSession(p.thread.ID))
		} else if t.step != "" {
			_ = p.service.storage.recordHistoryBoundary(context.Background(), p.thread.ID, process.session, t.step)
		}
		if p.settled && ctx.Err() == nil || rested {
			p.keep(process, process.fingerprint, antigravitySessionLog(p.config, p.env, p.home, process.session))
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
			// The turn asks Antigravity to stop and keeps its process. Ending it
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
	defer p.expirePiQuestions()

	if process.session == "" {
		if err := process.open(ctx, p.worktree, ""); err != nil {
			return err
		}
	}
	if err := p.bind(process.session, process.session); err != nil {
		return err
	}
	if err := t.configure(ctx); err != nil {
		return err
	}
	if err := p.service.commitChatDispatch(p.execution); err != nil {
		return err
	}
	stepStarted := time.Now()
	for i, text := range prompts {
		content := []map[string]string{{"type": "text", "text": text}}
		last := i == len(prompts)-1
		if last {
			if p.thread.IsSideChat() {
				reference := sideChatBoundary + "\n\n" + sideReadInstruction(*p.thread.ParentThreadID)
				content = append(content, map[string]string{"type": "text", "text": reference})
			}
			content = append(content, images...)
		}
		partial = !last || partial
		reason, err := t.exchange(ctx, content, last)
		if err != nil {
			var refused *acpError
			partial = partial && (i > 0 || !errors.As(err, &refused))
			if ctx.Err() != nil && p.execution.stopped() && reason == "cancelled" {
				rested = !partial || t.accepted
				endStrayCommands(process.cmd, stepStarted)
			}
			return err
		}
		switch {
		case reason == "cancelled" && last:
			return p.complete("interrupted")
		case reason != "end_turn":
			// It also names limits, such as "max_tokens", and "refusal".
			return fmt.Errorf("Antigravity stopped before it finished: %s", reason)
		}
	}
	return p.complete("completed")
}

// configure applies the Chat's model, reasoning effort and mode. A resumed or
// copied session has lost the last two.
func (t *antigravityTurn) configure(ctx context.Context) error {
	mode := antigravityModes[t.thread.RuntimeMode]
	if t.thread.InteractionMode == "plan" {
		mode = "plan"
	}
	settings := [][2]string{{"model", t.selection.Model}}
	if effort := core.GetReasoningEffort(t.selection); effort != "" {
		settings = append(settings, [2]string{"thought_level", effort})
	}
	for _, setting := range append(settings, [2]string{"mode", cmp.Or(mode, "default")}) {
		if err := t.process.configure(ctx, setting[0], setting[1]); err != nil {
			return err
		}
	}
	return nil
}

// antigravityPrompts are the messages that bring Antigravity text, which may
// hold a handoff. A long handoff goes in several, the last with the user's own.
func antigravityPrompts(text, handoff string) ([]string, error) {
	if len(text) <= antigravityPromptLimit {
		return []string{text}, nil
	}
	message := strings.TrimSpace(strings.Replace(text, handoff, "", 1))
	if len(message) > antigravityPromptLimit {
		return nil, antigravityTooLong(message)
	}
	const frame = 400 // Room for the words around a part.
	parts := splitHandoff(handoff, antigravityPromptLimit-frame)
	total := len(parts)
	for i := range parts {
		if i < total-1 {
			parts[i] = fmt.Sprintf("This is part %d of %d of the earlier conversation. The rest follows in the next messages. Do nothing yet and reply only with OK.\n\n%s", i+1, total, parts[i])
		} else {
			parts[i] = fmt.Sprintf("This is part %d of %d of the earlier conversation, the last one.\n\n%s", i+1, total, parts[i])
		}
	}
	if end := parts[total-1]; len(end)+len("\n\n")+len(message) <= antigravityPromptLimit {
		parts[total-1] = end + "\n\n" + message
		return parts, nil
	}
	parts[total-1] += "\n\nThe user's new message comes next. Do nothing yet and reply only with OK."
	return append(parts, message), nil
}

// antigravityFits tells what is wrong with a text that Antigravity would cut.
func antigravityFits(text string) error {
	if len(text) > antigravityPromptLimit {
		return antigravityTooLong(text)
	}
	return nil
}

func antigravityTooLong(message string) error {
	return fmt.Errorf("Antigravity takes at most %d KB of text in a message, and this one has %d KB. Attach long text as a file instead", antigravityPromptLimit/1000, (len(message)+999)/1000)
}

// splitHandoff cuts text into pieces of up to limit bytes, between paragraphs
// where it can.
func splitHandoff(text string, limit int) []string {
	var pieces []string
	for len(text) > limit {
		end := strings.LastIndex(text[:limit], "\n\n")
		if end < limit/2 {
			for end = limit; !utf8.RuneStart(text[end]); end-- {
			}
		}
		pieces = append(pieces, text[:end])
		text = strings.TrimPrefix(text[end:], "\n\n")
	}
	return append(pieces, text)
}

// exchange sends one message and handles what Antigravity reports until it
// answers with the reason why it stopped. Only the message itself, which is the
// last, begins the turn and shows its reply.
func (t *antigravityTurn) exchange(ctx context.Context, content []map[string]string, last bool) (string, error) {
	send := func(content any) (string, error) {
		return t.process.request("session/prompt", map[string]any{"sessionId": t.process.session, "prompt": content})
	}
	current, err := send(content)
	if err != nil {
		return "", t.process.ended(err)
	}
	var refusal <-chan time.Time
	if last {
		refusal = time.After(acpRefusalLimit)
	}

	// A message sent while Antigravity works joins its turn: the request before
	// ends at once, and the new one ends with the turn.
	var wake <-chan struct{}
	var steering *chatDirectInput
	var steerTimeout <-chan time.Time
	earlier := ""
	settle := func(failure error, uncertain bool) error {
		item := *steering
		steering, steerTimeout = nil, nil
		return t.service.settleDirect(item, t.execution.logicalTurn, failure, uncertain)
	}
	defer func() {
		if steering != nil {
			_ = settle(errChatDirectUnconfirmed, true)
		}
	}()
	accept := func() error {
		if !last || t.accepted {
			return nil
		}
		t.accepted, refusal = true, nil
		if err := t.started(); err != nil {
			return err
		}
		// Until this turn has a step of its own, the next message has no known
		// place in the session.
		if err := t.service.storage.recordHistoryBoundary(context.Background(), t.thread.ID, t.process.session, ""); err != nil {
			return err
		}
		if !t.thread.IsSideChat() {
			wake = t.service.directSignal(t.execution)
		}
		return nil
	}

	for {
		select {
		case line, open := <-t.process.lines:
			if !open {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				return "", t.process.ended(errors.New("Antigravity disconnected before the turn ended; its final result is unknown"))
			}
			var message acpMessage
			if err := json.Unmarshal(line, &message); err != nil {
				return "", err
			}
			message.Error = t.process.named(message.Error)
			if message.Method != "" {
				replying, err := t.report(ctx, message, last, accept)
				if err != nil {
					return "", err
				}
				if replying {
					err = accept()
				}
				if err != nil {
					return "", err
				}
				continue
			}
			switch id := string(message.ID); {
			case id == earlier && steering != nil:
				if err := settle(nil, false); err != nil {
					return "", err
				}
			case id != current:
			case message.Error != nil && steering != nil:
				// The turn goes on without the message.
				current = earlier
				if err := settle(message.Error, false); err != nil {
					return "", err
				}
			case message.Error != nil:
				return "", readChatFailure(message.Error, message.Error.Message, time.Now())
			default:
				if err := accept(); err != nil {
					return "", err
				}
				if steering != nil {
					if err := settle(nil, false); err != nil {
						return "", err
					}
				}
				var stopped struct{ StopReason string }
				err := json.Unmarshal(message.Result, &stopped)
				return stopped.StopReason, err
			}
		case <-refusal:
			if err := accept(); err != nil {
				return "", err
			}
		case <-wake:
			if steering != nil {
				continue
			}
			item, content, err := t.nextSteer(ctx, antigravityFits)
			if errors.Is(err, errChatDirectConfigChanged) || errors.Is(err, errChatDirectIndependent) {
				wake = nil // The message begins the next turn.
				continue
			}
			if err != nil {
				return "", err
			}
			if item == nil {
				continue
			}
			steering, earlier = item, current
			if current, err = send(content); err != nil {
				return "", t.process.ended(err)
			}
			steerTimeout = time.After(10 * time.Second)
		case <-steerTimeout:
			return "", errChatDirectUnconfirmed
		case <-ctx.Done():
			if t.execution.stopped() && steering == nil && t.stop(current) {
				_ = accept() // It answers only for a message it has.
				return "cancelled", ctx.Err()
			}
			return "", ctx.Err()
		}
	}
}

// report handles a notification or a request of Antigravity's. replying tells
// whether it is part of the answer to the message.
func (t *antigravityTurn) report(ctx context.Context, message acpMessage, shown bool, accept func() error) (replying bool, err error) {
	var params struct {
		SessionID string         `json:"sessionId"`
		Update    map[string]any `json:"update"`
		ToolCall  map[string]any `json:"toolCall"`
		Options   []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return false, err
	}
	if params.SessionID != t.process.session {
		if message.ID != nil {
			return false, t.process.refuse(message.ID)
		}
		return false, nil
	}
	switch message.Method {
	case "session/request_permission":
		if err := accept(); err != nil {
			return false, err
		}
		tool, args := antigravityTool(params.ToolCall)
		server := mcpToolServer(tool)
		choices := map[string]string{}
		var decisions []any
		for _, option := range params.Options {
			decision := map[string]string{"allow_once": "accept", "allow_always": "acceptForSession", "reject_once": "decline"}[option.Kind]
			if decision != "" && choices[decision] == "" {
				choices[decision] = option.ID
				decisions = append(decisions, decision)
			}
		}
		respond := func(decision string) any {
			return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": choices[decision]}}
		}
		// Antigravity asks each time an MCP tool is called and offers no lasting
		// choice. Hearth's own tools that change nothing need none, and Hearth
		// remembers the user's choice for the others.
		if _, allowed := t.process.allowed.Load(tool); server != "" && choices["accept"] != "" && (allowed || t.process.unprompted(server, tool) || t.service.mcp.unprompted(tool, claudeToolName)) {
			return true, t.process.respond(message.ID, respond("accept"))
		}
		if server != "" && choices["accept"] != "" && choices["acceptForSession"] == "" {
			choices["acceptForSession"] = choices["accept"]
			decisions = slices.Insert(decisions, 1, any("acceptForSession"))
		}
		// It also asks for what is outside its folders once a link is followed.
		asked, written := antigravityToolPath(params.ToolCall), chatProviderString(args, "Path")
		action := c.ChatToolAction(providerToolActions["antigravity"][tool])
		reads, edits := slices.Contains(readingActions, action), action == "edit" && t.thread.InteractionMode != "plan" && runtimeModeLevels[t.thread.RuntimeMode] > 1
		if choices["accept"] != "" && (reads || edits) {
			if !reads {
				asked = written
			}
			if reach, err := t.mayReach(ctx, reads, asked); err != nil {
				log.Printf("Folders for Antigravity in Chat %s: %v", t.thread.ID, err)
			} else if reach {
				return true, t.process.respond(message.ID, respond("accept"))
			}
		}
		payload := map[string]any{"itemId": params.ToolCall["toolCallId"], "availableDecisions": decisions}
		if server != "" {
			payload["message"] = server + ": " + strings.TrimPrefix(tool, "mcp__"+server+"__") + " " + mcpJSON(args)
		} else if command := chatProviderString(args, "CommandLine"); command != "" {
			payload["command"] = command
		} else if path := antigravityToolPath(params.ToolCall); path != "" {
			payload["path"] = path
		} else {
			payload["message"] = chatProviderString(params.ToolCall, "title", "name")
		}
		return true, t.ask("provider.approval", message.ID, payload, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, func(decision string, _ map[string][]string) any {
			if decision == "acceptForSession" && server != "" {
				t.process.allowed.Store(tool, true)
			}
			return respond(decision)
		})
	case "elicitation/create":
		if err := accept(); err != nil {
			return false, err
		}
		return true, t.askForm(message, "action", t.question)
	case "session/update":
	default:
		if message.ID != nil {
			return false, t.process.refuse(message.ID)
		}
		return false, nil
	}
	switch update := params.Update; update["sessionUpdate"] {
	case "agent_message_chunk", "agent_thought_chunk":
		if !shown {
			return true, nil
		}
		if err := accept(); err != nil {
			return false, err
		}
		return true, t.text(update)
	case "tool_call", "tool_call_update":
		if err := accept(); err != nil {
			return false, err
		}
		return true, t.tool(update)
	case "usage_update":
		if used := contextTokenCount(update["used"]); used > 0 {
			return false, t.reportUsage(used, update["size"])
		}
	}
	return false, nil
}

// text shows a fragment of a reply or of the reasoning before it. Later steps of
// a turn open with a blank line, which separates them in a terminal.
func (t *antigravityTurn) text(update map[string]any) error {
	step := chatProviderString(update, "messageId")
	if step != "" {
		t.step = step
	}
	method := "item/agentMessage/delta"
	if update["sessionUpdate"] == "agent_thought_chunk" {
		method = "item/reasoning/textDelta"
	}
	delta := chatProviderString(chatProviderObject(update, "content"), "text")
	if !t.begun[method+step] {
		delta = strings.TrimLeft(delta, "\r\n")
	}
	if delta == "" {
		return nil
	}
	t.begun[method+step] = true
	return t.emit(method, map[string]any{"itemId": antigravityItem(t.process.session, cmp.Or(step, "reply")), "delta": delta}, "")
}

// antigravityItem identifies a step of a session. Its number alone could also be
// that of a step in another session of the Chat.
func antigravityItem(session, step string) string { return session + "/" + step }

// tool shows the state of a tool call. Antigravity writes a plan with the tool
// for files, and then ends its turn to wait for what the user says to it.
func (t *antigravityTurn) tool(update map[string]any) error {
	id, status := chatProviderString(update, "toolCallId"), chatProviderString(update, "status")
	name, args := antigravityTool(update)
	if name == "ask_question" {
		t.question = id
	}
	// The form it brings up shows a question, unless it failed before that.
	if id == "" || name == "ask_question" && status != "failed" {
		return nil
	}
	path := antigravityToolPath(update)
	plan := antigravityPlan(antigravityDirectory(t.env, t.home), path, args)
	if plan && status != "failed" {
		if status != "completed" {
			return nil
		}
		return t.emit("item/completed", map[string]any{"item": map[string]string{"id": "plan:" + path, "type": "plan", "text": antigravityPlanText(update)}}, "")
	}
	item := map[string]any{"id": id, "type": "tool", "command": cmp.Or(name, chatProviderString(update, "title"), "tool"), "input": args}
	if status != "completed" && status != "failed" {
		return t.emit("item/started", map[string]any{"item": item}, "")
	}
	if status == "failed" {
		item["status"] = status
	}
	item["result"] = antigravityToolResult(update)
	if err := t.emit("item/completed", map[string]any{"item": item}, ""); err != nil || status == "failed" {
		return err
	}
	return t.edited(antigravityFileEdits(update)...)
}

// antigravityOwnTool is how the model calls a tool of Hearth's own servers, which
// it knows in full. Their names have no digits, unlike the end of a server's.
var antigravityOwnTool = regexp.MustCompile(`^mcp_(hearth_(?:agents|browser)(?:_\d+)?)_([a-z_]+)$`)

// antigravityTool is the name and input of the tool in a call. An MCP tool reads as
// mcp__server__tool, also if the model reaches it through call_mcp_tool.
func antigravityTool(call map[string]any) (string, map[string]any) {
	name, args := chatProviderString(call, "name"), chatProviderObject(call, "args")
	if server, tool := chatProviderString(args, "ServerName"), chatProviderString(args, "ToolName"); name == "call_mcp_tool" && server != "" && tool != "" {
		return "mcp__" + server + "__" + tool, chatProviderObject(args, "Arguments")
	}
	if own := antigravityOwnTool.FindStringSubmatch(name); own != nil {
		args = maps.Clone(args)
		delete(args, "toolSummary") // Antigravity adds it for its own display.
		return "mcp__" + own[1] + "__" + own[2], args
	}
	return name, args
}

// antigravityPlan tells whether a file is the plan Antigravity asks the user about.
// Each session has a folder for its documents, and a copied session names that of
// the first one for what came before.
func antigravityPlan(directory, path string, args map[string]any) bool {
	return path != "" && sameHistoryPath(filepath.Dir(filepath.Dir(path)), filepath.Join(directory, "brain")) &&
		(chatProviderObject(args, "ArtifactMetadata")["RequestFeedback"] == true || filepath.Base(path) == "implementation_plan.md")
}

// antigravityPlanText is the plan that a completed tool call wrote.
func antigravityPlanText(call map[string]any) string {
	text := chatProviderString(chatProviderObject(call, "args"), "Content")
	for _, diff := range antigravityDiffs(call) {
		text = chatProviderString(diff, "newText")
	}
	return text
}

// antigravityToolPath is the file a tool call works on, if it names one.
func antigravityToolPath(call map[string]any) string {
	for _, location := range historyRows(call["locations"]) {
		if path := chatProviderString(accountObject(location), "path"); path != "" {
			return path
		}
	}
	return chatProviderString(chatProviderObject(call, "args"), "Path")
}

// antigravityDiffs are the files a tool call changed, each with its whole text
// before and after.
func antigravityDiffs(call map[string]any) []map[string]any {
	var diffs []map[string]any
	for _, raw := range historyRows(call["content"]) {
		if part := accountObject(raw); part["type"] == "diff" {
			diffs = append(diffs, part)
		}
	}
	return diffs
}

// antigravityFileEdits are the files that a tool call changed. Antigravity tells the whole
// file, without an old text for one that it created.
func antigravityFileEdits(call map[string]any) []fileEdit {
	var edits []fileEdit
	args := chatProviderObject(call, "rawInput")
	for _, diff := range antigravityDiffs(call) {
		edit := fileEdit{Path: chatProviderString(diff, "path"), Before: new(chatProviderString(diff, "oldText"))}
		if text, ok := diff["newText"].(string); ok {
			edit.After = &text
		}
		if text, ok := args["Content"].(string); ok && args["Append"] != true {
			edit.After = &text // The diff leaves out a line end that only one of the texts has.
		}
		edits = append(edits, edit)
	}
	return edits
}

// antigravityToolResult is what a tool returned, as content blocks and details.
func antigravityToolResult(call map[string]any) map[string]any {
	details := map[string]any{}
	output, _ := call["rawOutput"].(string)
	if fields := chatProviderObject(call, "rawOutput"); len(fields) > 0 {
		if text, ok := fields["output"].(string); ok {
			output = text
		} else if raw, err := json.Marshal(fields); err == nil {
			output = string(raw)
		}
		if code, ok := fields["exit_code"].(float64); ok {
			details["exitCode"] = code
		}
	}
	// The exit code is shown by itself.
	if strings.HasPrefix(output, antigravityExitCode) && details["exitCode"] != nil {
		if _, printed, ok := strings.Cut(output, "Command output:\n"); ok {
			output = printed
		}
	}
	var content []any
	if output != "" {
		content = append(content, map[string]any{"type": "text", "text": output})
	}
	for _, raw := range historyRows(call["content"]) {
		switch part := accountObject(raw); part["type"] {
		case "diff":
			before, _ := part["oldText"].(string)
			after, _ := part["newText"].(string)
			details["patch"] = unifiedDiff(before, after, 1, 1)
		case "content":
			// A text here repeats the output.
			if block := chatProviderObject(part, "content"); block != nil && (block["type"] != "text" || output == "") {
				content = append(content, block)
			}
		}
	}
	return map[string]any{"content": content, "details": details}
}
