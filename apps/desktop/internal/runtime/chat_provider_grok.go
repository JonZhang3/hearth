package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// grokPermissionModes are Grok's modes for the Chat's permission modes.
var grokPermissionModes = map[string]string{
	"provider-default": "default", "grok-default": "default", "grok-auto": "auto", "grok-always-approve": "always-approve",
}

// grokSteerPrefix begins the ID of each message that Hearth sends into a running turn,
// by which a session's history tells it from one that began a turn.
const grokSteerPrefix = "hearth-steer-"

// grokPlanShown ends a turn whose plan the user has yet to judge.
const grokPlanShown = "The plan was shown to the user. Stop now and wait for the user's feedback or a request to implement it."

// grokTurn is a turn that Grok runs.
type grokTurn struct {
	acpTurn
	process *grokProcess
	// accepted is set once Grok has the message.
	accepted bool
	texts    grokTexts
	// calls holds what Grok told so far about each tool call, as an update names
	// only what changed, and shown the state of it in the Chat.
	calls map[string]map[string]any
	shown map[string]string
	// undelivered tells that Grok may still hold a message for the model. It would
	// run it after the turn was stopped.
	undelivered bool
	// leased tells the kind of Grok that numbers a message sent into a turn.
	leased bool
}

// grokTexts names the texts of a turn, which Grok does not. The names are the same
// each time the session is read: the message that began the turn and a count.
type grokTexts struct {
	session       string
	prompt, count int
	kind          string // Of the text that goes on, if one does.
}

// add returns the item that a fragment belongs to, and what to show of it. A text that
// is blank so far has no item.
func (t *grokTexts) add(kind, text string) (item, shown string) {
	if t.kind != kind {
		if text = strings.TrimLeft(text, " \t\r\n"); text == "" {
			return "", ""
		}
		t.kind = kind
		t.count++
	}
	return fmt.Sprintf("%s/%d-%d", t.session, t.prompt, t.count), text
}

// end makes the next fragment a text of its own.
func (t *grokTexts) end() { t.kind = "" }

// runGrok sends the message to the Chat's Grok session and follows the turn until it
// ends.
func (p *chatProviderTurn) runGrok(parent context.Context) error {
	images, err := piChatImages(p.input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fingerprint := p.service.grokLaunchFingerprint(p.config, p.worktree, p.env, p.home)
	process, _ := p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*grokProcess)
	if process != nil && (process.session != p.resume || process.side != p.thread.IsSideChat()) {
		go process.close()
		process = nil
	}
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		reportChatTurnStage(ctx, chatProcessStage(p.resume != ""))
		if process, err = p.service.startGrokProcess(ctx, p.thread, p.config, p.worktree, p.env, p.resume); err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
		p.execution.timing.mark("launch")
	}
	process.fingerprint = cmp.Or(process.fingerprint, fingerprint)
	p.execution.browserSource = process.launch.browserSource
	t := &grokTurn{acpTurn: acpTurn{chatProviderTurn: p, acp: process.acpProcess}, process: process, calls: map[string]map[string]any{}, shown: map[string]string{}}
	var rested bool
	defer func() {
		if p.settled && ctx.Err() == nil || rested {
			p.keep(process, process.fingerprint, grokSessionLog(grokDirectory(p.env, p.home, p.worktree), process.session))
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
			// The turn asks Grok to stop and keeps its process. Ending it here
			// only frees a turn that cannot ask.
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
	prompt, err := process.nextPrompt(ctx)
	if err != nil {
		return err
	}
	t.texts = grokTexts{session: process.session, prompt: prompt}
	if !p.begins {
		if err := p.recordEditBoundary(process.session, "before-prompt", strconv.Itoa(prompt)); err != nil {
			return err
		}
	}
	if err := t.configure(ctx); err != nil {
		return err
	}
	if err := p.service.commitChatDispatch(p.execution); err != nil {
		return err
	}
	content := []map[string]string{{"type": "text", "text": p.text()}}
	if p.thread.IsSideChat() {
		content = append(content, map[string]string{"type": "text", "text": sideChatBoundary + "\n\n" + sideReadInstruction(*p.thread.ParentThreadID)})
	}
	started := time.Now()
	reason, err := t.exchange(ctx, append(content, images...))
	switch {
	case err != nil:
		if ctx.Err() != nil && p.execution.stopped() && reason == "cancelled" {
			rested = true
			endStrayCommands(process.cmd, started)
		}
		return err
	case reason == "cancelled":
		return p.complete("interrupted")
	case reason != "end_turn":
		// It also names limits, such as "max_tokens", and "refusal".
		return fmt.Errorf("Grok Build stopped before it finished: %s", reason)
	}
	return p.complete("completed")
}

// configure applies the Chat's model, reasoning effort and modes. A resumed or copied
// session has lost the last ones.
func (t *grokTurn) configure(ctx context.Context) error {
	if err := t.process.configure(ctx, "model", t.selection.Model); err != nil {
		return err
	}
	if effort := core.GetReasoningEffort(t.selection); effort != "" && t.process.option("reasoning_effort").ID != "" {
		if err := t.process.configure(ctx, "reasoning_effort", effort); err != nil {
			return err
		}
	}
	if t.process.windows == nil {
		windows, err := t.process.contextWindows(ctx)
		if err != nil {
			return err
		}
		t.process.windows = windows
	}
	mode, permissions := "default", cmp.Or(grokPermissionModes[t.thread.RuntimeMode], "default")
	if t.thread.InteractionMode == "plan" {
		// Grok would approve the plan itself in the other permission modes.
		mode, permissions = "plan", "default"
	}
	if err := t.process.call(ctx, "session/set_mode", map[string]string{"sessionId": t.process.session, "modeId": mode}, nil); err != nil {
		return err
	}
	return t.process.send(map[string]any{"jsonrpc": "2.0", "method": "_x.ai/yolo_mode_changed", "params": map[string]any{
		"sessionId": t.process.session, "yolo_mode": permissions == "always-approve", "auto_mode": permissions == "auto", "permission_mode": permissions,
	}})
}

// exchange sends the message and handles what Grok reports until it answers with the
// reason why it stopped.
func (t *grokTurn) exchange(ctx context.Context, content []map[string]string) (string, error) {
	current, err := t.process.request("session/prompt", map[string]any{"sessionId": t.process.session, "prompt": content})
	if err != nil {
		return "", t.process.ended(err)
	}
	refusal := time.After(acpRefusalLimit)

	// A message sent while Grok works joins its turn. One that comes just after the
	// turn gets a turn of its own, which answers no request and only reports its end.
	var wake <-chan struct{}
	var steering *chatDirectInput
	var steerTimeout <-chan time.Time
	var reason, steer string
	late, follows := false, false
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
		if t.accepted {
			return nil
		}
		t.accepted, refusal = true, nil
		if err := t.started(); err != nil {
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
				return "", t.process.ended(errors.New("Grok Build disconnected before the turn ended; its final result is unknown"))
			}
			var message acpMessage
			if err := json.Unmarshal(line, &message); err != nil {
				return "", err
			}
			message.Error = t.process.named(message.Error)
			var ended *grokEnd
			switch id := string(message.ID); {
			case message.Method == "_x.ai/session/steer_settled":
				var steered struct{ State string }
				_ = json.Unmarshal(message.Params, &steered)
				t.leased, t.undelivered = true, false
				follows = !late && steered.State == "queued_for_next_turn"
				t.texts.end() // What comes now answers the message.
			case message.Method != "":
				replying, end, err := t.report(message, accept)
				if replying && err == nil {
					err = accept()
				}
				if err != nil {
					return "", err
				}
				if late {
					ended = end
				}
			case id == current:
				if message.Error != nil {
					return "", grokFailure(message.Error)
				}
				ended = &grokEnd{}
				if err := json.Unmarshal(message.Result, ended); err != nil {
					return "", err
				}
				if err := errors.Join(accept(), t.used(ended.Meta.TotalTokens)); err != nil {
					return "", err
				}
			case steering != nil && id == steer:
				var failure error
				if message.Error != nil {
					failure = message.Error
				}
				if err := settle(failure, false); err != nil {
					return "", err
				}
				switch {
				case failure != nil && late:
					return reason, nil
				case failure != nil:
					t.undelivered = false
				case late && !t.leased:
					// The session counts it as the message of another turn.
					t.texts.prompt, t.texts.count = t.texts.prompt+1, 0
				}
			}
			if ended == nil {
				continue
			}
			if ended.Error != nil {
				return "", grokFailure(t.process.named(ended.Error))
			}
			reason = cmp.Or(ended.StopReason, ended.Reason)
			if steering == nil && !follows {
				return reason, nil
			}
			late, follows = true, false
			t.texts.end()
		case <-refusal:
			if err := accept(); err != nil {
				return "", err
			}
		case <-wake:
			if steering != nil {
				continue
			}
			item, content, err := t.nextSteer(ctx, nil)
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
			steering, t.undelivered = item, true
			steer, err = t.process.request("_x.ai/interject", map[string]any{
				"sessionId": t.process.session, "interjectionId": grokSteerPrefix + uuid.NewString(), "text": content[0]["text"], "content": content,
			})
			if err != nil {
				return "", t.process.ended(err)
			}
			steerTimeout = time.After(10 * time.Second)
		case <-steerTimeout:
			return "", errChatDirectUnconfirmed
		case <-ctx.Done():
			if t.execution.stopped() && !t.undelivered && !late && t.stop(current) {
				_ = accept() // It answers only for a message it has.
				return "cancelled", ctx.Err()
			}
			return "", ctx.Err()
		}
	}
}

// grokEnd is how a turn ended, in the answer to its message or in the report of a turn
// that has none.
type grokEnd struct {
	StopReason string    `json:"stopReason"`
	Reason     string    `json:"stop_reason"`
	Error      *acpError `json:"error"`
	Meta       struct{ TotalTokens float64 }
}

// grokFailure finds the cause of a refusal that the user can do something about.
func grokFailure(refused *acpError) error {
	var cause struct {
		Status int `json:"http_status"`
	}
	_ = json.Unmarshal(refused.Data, &cause)
	text := strings.ToLower(refused.text())
	spent := slices.ContainsFunc([]string{"out of credits", "usage limit", "spending-limit", "status 402"}, func(sign string) bool { return strings.Contains(text, sign) })
	const rateLimited = -32003
	switch {
	case refused.Code == acpSignInNeeded, cause.Status == 401:
		return chatFailure{error: refused, reason: c.ChatFailureSignIn}
	case spent, cause.Status == 402:
		return chatFailure{error: refused, reason: c.ChatFailureUsageLimit}
	case refused.Code == rateLimited, cause.Status == 429, cause.Status >= 500:
		return chatFailure{error: refused, reason: c.ChatFailureProviderBusy}
	}
	return readChatFailure(refused, refused.text(), time.Now())
}

// report handles a notification or a request of Grok's. replying tells whether it is
// part of the answer to the message, and end how a turn ended.
func (t *grokTurn) report(message acpMessage, accept func() error) (replying bool, end *grokEnd, err error) {
	if message.ID != nil {
		if err := accept(); err != nil {
			return false, nil, err
		}
		switch message.Method {
		case "session/request_permission":
			return true, nil, t.askPermission(message)
		case "_x.ai/ask_user_question":
			return true, nil, t.askQuestions(message)
		case "_x.ai/exit_plan_mode":
			return true, nil, t.showPlan(message)
		case "_x.ai/mcp/elicit":
			return true, nil, t.askForm(message, "outcome", "")
		}
		return false, nil, t.process.refuse(message.ID)
	}
	var params struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if message.Method != "session/update" && message.Method != "_x.ai/session_notification" {
		return false, nil, nil
	}
	if err := json.Unmarshal(message.Params, &params); err != nil || params.SessionID != t.process.session {
		return false, nil, err // Subagents have sessions of their own.
	}
	var update map[string]any
	if err := json.Unmarshal(params.Update, &update); err != nil {
		return false, nil, err
	}
	switch update["sessionUpdate"] {
	case "agent_message_chunk", "agent_thought_chunk":
		if err := accept(); err != nil {
			return false, nil, err
		}
		return true, nil, t.text(update)
	case "tool_call", "tool_call_update":
		if err := accept(); err != nil {
			return false, nil, err
		}
		t.texts.end()
		return true, nil, t.tool(update)
	case "plan":
		return true, nil, t.emit("grok.todo.updated", map[string]any{"plan": update["entries"]}, "")
	case "response_completed":
		t.texts.end()
	case "auto_compact_started":
		return true, nil, t.autoCompact("", "running", "")
	case "auto_compact_completed":
		return true, nil, errors.Join(t.autoCompact("", "completed", ""), t.used(contextTokenCount(update["tokens_after"])))
	case "auto_compact_failed", "auto_compact_cancelled":
		return true, nil, t.autoCompact("", "failed", chatProviderString(update, "error", "message", "reason"))
	case "turn_completed":
		end = &grokEnd{}
		err := json.Unmarshal(params.Update, end)
		return false, end, err
	}
	return false, nil, nil
}

// used reports how full the model's context is.
func (t *grokTurn) used(tokens float64) error {
	if tokens <= 0 {
		return nil
	}
	var window any
	if size := t.process.windows[t.selection.Model]; size > 0 {
		window = size
	}
	return t.reportUsage(tokens, window)
}

// text shows a fragment of a reply or of the reasoning before it.
func (t *grokTurn) text(update map[string]any) error {
	kind, method := "reply", "item/agentMessage/delta"
	if update["sessionUpdate"] == "agent_thought_chunk" {
		kind, method = "thought", "item/reasoning/textDelta"
	}
	item, delta := t.texts.add(kind, chatProviderString(chatProviderObject(update, "content"), "text"))
	if delta == "" {
		return nil
	}
	return t.emit(method, map[string]any{"itemId": item, "delta": delta}, "")
}

// tool shows the state of a tool call.
func (t *grokTurn) tool(update map[string]any) error {
	id := chatProviderString(update, "toolCallId")
	if id == "" {
		return nil
	}
	call := t.calls[id]
	if call == nil {
		call = map[string]any{}
		t.calls[id] = call
	}
	mergeGrokCall(call, update)
	name, args := grokTool(call)
	status := chatProviderString(call, "status")
	if grokHiddenTool(name, args) && status != "failed" || grokPlanTool(name) {
		return nil
	}
	item := map[string]any{"id": id, "type": "tool", "command": name, "input": args}
	if status != "completed" && status != "failed" {
		// A running command repeats its state with each line it prints.
		state := name + mcpJSON(args)
		if t.shown[id] == state {
			return nil
		}
		t.shown[id] = state
		return t.emit("item/started", map[string]any{"item": item}, "")
	}
	delete(t.calls, id)
	if status == "failed" {
		item["status"] = status
	}
	item["result"] = grokToolResult(call)
	if err := t.emit("item/completed", map[string]any{"item": item}, ""); err != nil || status == "failed" {
		return err
	}
	for _, path := range grokEditedFiles(name, call) {
		if err := t.editedPath(path); err != nil {
			return err
		}
	}
	return nil
}

// mergeGrokCall adds an update to what a call said before. An update names only what
// changed, in its _meta too.
func mergeGrokCall(call, update map[string]any) {
	for name, value := range update {
		if meta := chatProviderObject(call, "_meta"); name == "_meta" && meta != nil {
			maps.Copy(meta, chatProviderObject(update, name))
		} else if value != nil {
			call[name] = value
		}
	}
}

// grokTool is the name and input of the tool in a call. A tool of an MCP server reads
// as mcp__server__tool.
func grokTool(call map[string]any) (string, map[string]any) {
	args := maps.Clone(chatProviderObject(call, "rawInput"))
	delete(args, "variant") // The name of the tool in Grok's code.
	if output := chatProviderObject(call, "rawOutput"); output["type"] == "MCP" {
		return "mcp__" + chatProviderString(output, "server_name") + "__" + chatProviderString(output, "tool_name"), chatProviderObject(args, "tool_input")
	}
	name := chatProviderString(chatProviderObject(chatProviderObject(call, "_meta"), "x.ai/tool"), "name")
	if tool := chatProviderString(args, "tool_name"); strings.Contains(tool, "__") {
		return "mcp__" + tool, chatProviderObject(args, "tool_input")
	}
	if name == "" {
		// The title of a call that Grok could not make holds the reason too.
		name, _, _ = strings.Cut(chatProviderString(call, "title"), " (")
	}
	return cmp.Or(name, "tool"), args
}

// grokPlanTool tells whether a tool ends the planning. The Chat shows the plan itself.
func grokPlanTool(name string) bool {
	return slices.Contains([]string{"exit_plan_mode", "CreatePlan"}, name)
}

// grokHiddenTool tells whether the Chat shows what a tool does in another way: a
// question, the list of tasks, or the file in which one kind of Grok writes its plan.
func grokHiddenTool(name string, args map[string]any) bool {
	return slices.Contains([]string{"ask_user_question", "todo_write", "enter_plan_mode"}, name) || grokPlanFile(chatProviderString(args, "file_path"))
}

// grokPlanFile tells whether a file is the plan of a session, in the session's folder.
func grokPlanFile(path string) bool {
	session := filepath.Dir(path)
	return filepath.Base(path) == "plan.md" && uuid.Validate(filepath.Base(session)) == nil && filepath.Base(filepath.Dir(filepath.Dir(session))) == "sessions"
}

// grokDiffs are the changes a tool call made, each with the text it replaced.
func grokDiffs(call map[string]any) []map[string]any {
	var diffs []map[string]any
	for _, raw := range historyRows(call["content"]) {
		if part := accountObject(raw); part["type"] == "diff" {
			diffs = append(diffs, part)
		}
	}
	return diffs
}

// grokEditedFiles are the files a tool call changed.
func grokEditedFiles(name string, call map[string]any) []string {
	var paths []string
	add := func(path string) {
		if path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	for _, diff := range grokDiffs(call) {
		add(chatProviderString(diff, "path"))
	}
	if chatProviderString(call, "kind") == "delete" {
		add(chatProviderString(chatProviderObject(call, "rawInput"), "path", "file_path"))
	}
	return paths
}

// grokToolResult is what a tool returned, as content blocks and details.
func grokToolResult(call map[string]any) map[string]any {
	var content []any
	details := map[string]any{}
	text := func(value string) {
		if strings.TrimSpace(value) != "" {
			content = append(content, map[string]any{"type": "text", "text": value})
		}
	}
	output := chatProviderObject(call, "rawOutput")
	switch output["type"] {
	case "Bash":
		printed := make([]byte, 0, len(historyRows(output["output"])))
		for _, value := range historyRows(output["output"]) {
			if code, ok := value.(float64); ok {
				printed = append(printed, byte(code))
			}
		}
		text(string(printed))
		if code, ok := output["exit_code"].(float64); ok {
			details["exitCode"] = code
		}
		details["truncated"] = output["truncated"] == true
	case "ReadFile":
		text(chatProviderString(chatProviderObject(output, "FileContent"), "raw_output"))
	case "MCP":
		// Images stand between the lines of text.
		var lines []string
		for line := range strings.SplitSeq(chatProviderString(chatProviderObject(output, "output"), "OkayOutput", "Error"), "\n") {
			mime, data, found := strings.Cut(line, ";base64,")
			if mime, image := strings.CutPrefix(mime, "data:"); found && image && c.ChatImageAttachment(mime) {
				text(strings.Join(lines, "\n"))
				lines = nil
				content = append(content, map[string]any{"type": "image", "mimeType": mime, "data": data})
				continue
			}
			lines = append(lines, line)
		}
		text(strings.Join(lines, "\n"))
	}
	var patches []string
	for _, diff := range grokDiffs(call) {
		patches = append(patches, grokPatch(diff))
	}
	if len(patches) > 0 {
		details["patch"] = strings.Join(patches, "")
	}
	if content == nil {
		for _, raw := range historyRows(call["content"]) {
			if block := chatProviderObject(accountObject(raw), "content"); block != nil {
				content = append(content, block)
			}
		}
	}
	return map[string]any{"content": content, "details": details}
}

// grokPatch describes a change as a patch. Grok reports only the replaced text, with
// the lines around it and where it stands in the file.
func grokPatch(diff map[string]any) string {
	places := historyRows(chatProviderObject(diff, "_meta")["details"])
	if len(places) == 0 {
		return unifiedDiff(chatProviderString(diff, "oldText"), chatProviderString(diff, "newText"), 1, 1)
	}
	var patch strings.Builder
	for _, raw := range places {
		place := accountObject(raw)
		before, after, prefix := chatProviderString(place, "context_before"), chatProviderString(place, "context_after"), chatProviderString(place, "line_prefix")
		whole := func(field string) string {
			text := chatProviderString(place, field)
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			return before + prefix + text + after
		}
		first := func(field string) int {
			line, _ := place[field].(float64)
			return max(1, int(line)-strings.Count(before, "\n"))
		}
		patch.WriteString(unifiedDiff(whole("old_string"), whole("new_string"), first("old_line"), first("new_line")))
	}
	return patch.String()
}

// askPermission shows a tool call that Grok may not make by itself.
func (t *grokTurn) askPermission(message acpMessage) error {
	var params struct {
		ToolCall map[string]any `json:"toolCall"`
		Options  []struct {
			ID string `json:"optionId"`
		} `json:"options"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	// Grok keeps "always-allow" for later sessions of the project as well, which is
	// more than the Chat's choice says, so the choice is left out.
	choices := map[string]string{}
	var decisions []any
	for _, choice := range [][2]string{{"allow-once", "accept"}, {"allow-edits-session", "acceptForSession"}, {"reject-once", "decline"}} {
		if slices.ContainsFunc(params.Options, func(option struct {
			ID string `json:"optionId"`
		}) bool {
			return option.ID == choice[0]
		}) {
			choices[choice[1]] = choice[0]
			decisions = append(decisions, choice[1])
		}
	}
	respond := func(decision string) any {
		return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": choices[decision]}}
	}
	id := chatProviderString(params.ToolCall, "toolCallId")
	call := maps.Clone(t.calls[id])
	if call == nil {
		call = map[string]any{}
	}
	maps.Copy(call, params.ToolCall)
	tool, args := grokTool(call)
	server := mcpToolServer(tool)
	// Hearth's own tools that change nothing need no answer, and Hearth remembers the
	// user's choice for the others.
	if _, allowed := t.process.allowed.Load(tool); server != "" && choices["accept"] != "" && (allowed || t.process.reads(server, tool) || t.service.mcp.unprompted(tool, claudeToolName)) {
		return t.process.respond(message.ID, respond("accept"))
	}
	payload := map[string]any{"itemId": id}
	switch {
	case server != "":
		if choices["accept"] != "" {
			choices["acceptForSession"] = choices["accept"]
			decisions = slices.Insert(decisions, 1, any("acceptForSession"))
		}
		payload["message"] = server + ": " + strings.TrimPrefix(tool, "mcp__"+server+"__") + " " + mcpJSON(args)
	case chatProviderString(args, "command") != "":
		payload["command"] = args["command"]
	case chatProviderString(args, "file_path", "path", "target_file") != "":
		payload["path"] = chatProviderString(args, "file_path", "path", "target_file")
	default:
		payload["message"] = cmp.Or(chatProviderString(params.ToolCall, "title"), tool)
	}
	payload["availableDecisions"] = decisions
	return t.ask("provider.approval", message.ID, payload, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, func(decision string, _ map[string][]string) any {
		if decision == "acceptForSession" && server != "" {
			t.process.allowed.Store(tool, true)
		}
		return respond(decision)
	})
}

// askQuestions shows the questions of Grok's own question tool. The answer names each
// one by its text, and an answer of the user's own as a note to the choice "Other".
func (t *grokTurn) askQuestions(message acpMessage) error {
	var asked struct {
		ToolCallID string `json:"toolCallId"`
		Questions  []struct {
			Question    string
			MultiSelect bool
			Options     []struct{ Label, Description string }
		}
	}
	if err := json.Unmarshal(message.Params, &asked); err != nil {
		return err
	}
	cancelled := map[string]any{"outcome": "cancelled"}
	if len(asked.Questions) == 0 {
		return t.process.respond(message.ID, cancelled)
	}
	var questions []any
	for i, question := range asked.Questions {
		var options []any
		for _, option := range question.Options {
			options = append(options, map[string]any{"value": option.Label, "label": option.Label, "description": option.Description})
		}
		questions = append(questions, map[string]any{"id": strconv.Itoa(i), "question": question.Question, "multiSelect": question.MultiSelect, "options": options, "allowCustom": true, "required": true})
	}
	payload := map[string]any{"itemId": asked.ToolCallID, "questions": questions, "canCancel": true}
	return t.ask("provider.question", message.ID, payload, cancelled, func(_ string, given map[string][]string) any {
		answers, notes := map[string][]string{}, map[string]any{}
		for i, question := range asked.Questions {
			chosen := []string{}
			for _, answer := range given[strconv.Itoa(i)] {
				if slices.ContainsFunc(question.Options, func(option struct{ Label, Description string }) bool { return option.Label == answer }) {
					chosen = append(chosen, answer)
				} else {
					chosen = append(chosen, "Other")
					notes[question.Question] = map[string]string{"notes": answer}
				}
			}
			answers[question.Question] = chosen
		}
		return map[string]any{"outcome": "accepted", "answers": answers, "annotations": notes}
	})
}

// showPlan shows the plan that Grok finished and ends the turn, as the user judges it
// in the Chat and then sends the next message.
func (t *grokTurn) showPlan(message acpMessage) error {
	var finished struct{ ToolCallID, PlanContent string }
	if err := json.Unmarshal(message.Params, &finished); err != nil {
		return err
	}
	if plan := grokPlanText(finished.PlanContent); plan != "" {
		if err := t.emit("item/completed", map[string]any{"item": map[string]string{"id": grokPlanItem(finished.ToolCallID), "type": "plan", "text": plan}}, ""); err != nil {
			return err
		}
	}
	return t.process.respond(message.ID, map[string]string{"outcome": "cancelled", "feedback": grokPlanShown})
}

func grokPlanItem(call string) string { return "plan:" + call }

// grokPlanText is a plan without the settings that may stand before it.
func grokPlanText(plan string) string {
	if rest, found := strings.CutPrefix(plan, "---\n"); found {
		if _, body, closed := strings.Cut(rest, "\n---\n"); closed {
			plan = body
		}
	}
	return strings.TrimSpace(plan)
}
