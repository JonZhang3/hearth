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

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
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
	calls    grokCalls
	// background holds the tool calls of this turn whose commands go on without them,
	// by the ID of the command.
	background map[string]string
	agents     map[string]*grokAgent // Subagents, by session.
	retrying   bool
	context    float64 // The tokens in the model's context, as last reported.
	// undelivered tells that Grok may still hold a message for the model. It would
	// run it after the turn was stopped.
	undelivered bool
}

// grokAgent is a subagent that a turn shows.
type grokAgent struct {
	run   string // Names one run, as a subagent can go on with another task later.
	texts grokTexts
	open  string // The text that goes on, if one does.
	calls grokCalls
}

// grokCalls follows tool calls. An update names only what changed, so known holds what
// Grok told so far about each call, and shown the state of it in the Chat.
type grokCalls struct {
	known map[string]map[string]any
	shown map[string]string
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
	return t.name(), text
}

// name is the item of the last text.
func (t *grokTexts) name() string {
	return fmt.Sprintf("%s/%d-%d", t.session, t.prompt, t.count)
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
	if p.news != "" && p.command == "" && p.execution.directProcess == nil {
		// Grok has no other way to tell a session something new. A command takes
		// everything after its name as its own, so the message after it brings this.
		p.input = append(p.input, codex.TurnInput{Type: "text", Text: p.takeNews()})
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fingerprint := p.service.grokLaunchFingerprint(p.config, p.worktree, p.env, p.home)
	directory := grokDirectory(p.env, p.home, p.worktree)
	var process *grokProcess
	// Grok began a turn by itself, which this one shows. It has no message to send.
	adopted := p.execution.directProcess != nil
	if adopted {
		process = p.execution.directProcess.grok
		p.execution.directProcess = nil
	} else {
		process, _ = p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*grokProcess)
		if process != nil && (process.session != p.resume || process.side != p.thread.IsSideChat() || p.outdatedContext(process.launch)) {
			go process.close()
			process = nil
		}
	}
	if process != nil {
		p.execution.timing.mark("reuse")
	} else {
		reportChatTurnStage(ctx, chatProcessStage(p.resume != ""))
		if process, err = p.service.startGrokProcess(ctx, p.thread, p.config, p.worktree, p.env, directory, p.resume); err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
		p.execution.timing.mark("launch")
	}
	process.fingerprint = cmp.Or(process.fingerprint, fingerprint)
	p.execution.browserSource = process.launch.browserSource
	t := &grokTurn{acpTurn: acpTurn{chatProviderTurn: p, acp: process.acpProcess}, process: process, background: map[string]string{}, agents: map[string]*grokAgent{}}
	process.served = true
	var rested bool
	defer func() {
		process.texts = t.texts
		// Work that goes on would make Grok reply again in a Chat that was stopped.
		if p.settled && ctx.Err() == nil || rested && !process.working() {
			p.keep(process, process.fingerprint, grokSessionLog(directory, process.session))
		} else {
			// The next message opens the same session, so the turn ends only
			// once this process has.
			for _, id := range process.helpers() {
				_ = t.endAgent(id, providerAgentUpdate{id: id, status: "canceled"})
			}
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
	if adopted {
		t.texts = process.texts
		t.texts.end()
		reason, err := t.exchange(ctx, nil)
		return t.finish(reason, err)
	}
	prompt, err := process.nextPrompt(ctx)
	if err != nil {
		return err
	}
	t.texts = grokTexts{session: process.session, prompt: prompt}
	if process.texts.session == "" {
		process.texts = grokTexts{session: process.session, prompt: prompt - 1}
	}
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
	if err != nil && ctx.Err() != nil && p.execution.stopped() && reason == "cancelled" {
		rested = true
		if !process.working() {
			endStrayCommands(process.cmd, started)
		}
	}
	return t.finish(reason, err)
}

// finish ends the Chat's turn for the reason that Grok gave.
func (t *grokTurn) finish(reason string, err error) error {
	switch {
	case err != nil:
		return err
	case reason == "cancelled":
		return t.complete("interrupted")
	case reason != "end_turn":
		// It also names limits, such as "max_tokens", and "refusal".
		return fmt.Errorf("Grok Build stopped before it finished: %s", reason)
	}
	return t.complete("completed")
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

// grokWakeLimit is how long to wait for the turn that Grok begins when a subagent ends.
// A turn that begins later gets one of its own in the Chat.
const grokWakeLimit = 2 * time.Second

// exchange sends the message and handles what Grok reports until it answers with the
// reason why it stopped, and no subagent works on. Without a message it shows the turn
// that Grok began by itself.
func (t *grokTurn) exchange(ctx context.Context, content []map[string]string) (string, error) {
	held := t.process.takeHeld()
	// late is set once Grok answered the message. A turn that begins after that answers
	// no request and only reports its end. resting tells that none runs now.
	late := content == nil
	resting := late
	var current string
	var refusal <-chan time.Time
	if !late {
		var err error
		if current, err = t.process.request("session/prompt", map[string]any{"sessionId": t.process.session, "prompt": content}); err != nil {
			return "", t.process.ended(err)
		}
		refusal = time.After(acpRefusalLimit)
	}

	// A message sent while Grok works joins its turn. One that comes just after the
	// turn gets a turn of its own.
	var wake <-chan struct{}
	var steering *chatDirectInput
	var steerTimeout, quiet <-chan time.Time
	var reason, steer string
	follows := false
	// begun is set once the turn of the message began, whose texts have the names asked.
	begun, asked := late, t.texts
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
	if late {
		if err := accept(); err != nil {
			return "", err
		}
	}

	for {
		lines := t.process.lines
		if len(held) > 0 {
			lines = held
		}
		select {
		case line, open := <-lines:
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
			report := t.process.follow(message)
			switch id := string(message.ID); {
			case message.Method == "_x.ai/session/steer_settled":
				var steered struct{ State string }
				_ = json.Unmarshal(message.Params, &steered)
				t.undelivered = false
				follows = !late && steered.State == "queued_for_next_turn"
				t.texts.end() // What comes now answers the message.
			case report.Running != "":
				if report.SessionID != t.process.session {
					continue
				}
				if resting = false; late {
					follows = false
				}
				switch own := uuid.Validate(report.Running) != nil; {
				case begun:
					t.nextNumber()
				case own: // Grok began it before it read the message.
					t.texts = t.process.texts
					t.nextNumber()
				default:
					t.texts, begun = asked, true
				}
			case message.Method != "":
				replying, end, err := t.report(message, report, accept)
				if replying && err == nil {
					err = accept()
				}
				if err != nil {
					return "", err
				}
				if late {
					ended, resting = end, resting && !replying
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
				if failure != nil {
					t.undelivered = false
				}
			}
			working := steering != nil || len(t.process.helpers()) > 0
			if ended == nil {
				if !resting || working {
					quiet = nil
				} else if quiet == nil {
					quiet = time.After(grokWakeLimit)
				}
				continue
			}
			if ended.Error != nil {
				return "", grokFailure(t.process.named(ended.Error))
			}
			reason = cmp.Or(ended.StopReason, ended.Reason)
			if ended.Meta.Category == "HookDenied" {
				return "", fmt.Errorf("A hook stopped Grok Build: %s", cmp.Or(ended.Meta.Context.Reason, "it gave no reason"))
			}
			if !working && !follows {
				return reason, nil
			}
			late, resting, begun = true, true, true
			t.texts.end()
		case <-quiet:
			return cmp.Or(reason, "end_turn"), nil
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
			steering, t.undelivered, quiet = item, true, nil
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

// nextNumber names the texts of a turn that Grok began by itself.
func (t *grokTurn) nextNumber() {
	if t.process.numbersOwnTurns() {
		t.texts.prompt, t.texts.count = t.texts.prompt+1, 0
	}
	t.texts.end()
}

// grokEnd is how a turn ended, in the answer to its message or in the report of a turn
// that has none.
type grokEnd struct {
	StopReason string    `json:"stopReason"`
	Reason     string    `json:"stop_reason"`
	Error      *acpError `json:"error"`
	Meta       struct {
		TotalTokens float64
		Category    string                  `json:"cancellationCategory"`
		Context     struct{ Reason string } `json:"cancellationContext"`
	} `json:"_meta"`
}

// grokFailure finds the cause of a refusal that the user can do something about.
func grokFailure(refused *acpError) error {
	var cause struct {
		Status int `json:"http_status"`
	}
	_ = json.Unmarshal(refused.Data, &cause)
	text := strings.ToLower(refused.text())
	spent := slices.ContainsFunc([]string{"out of credits", "balance exhausted", "usage limit", "spending-limit", "status 402"}, func(sign string) bool { return strings.Contains(text, sign) })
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

// report handles a notification, whose content is report, or a request of Grok's.
// replying tells whether it is part of the answer to the message, and end how a turn
// ended.
func (t *grokTurn) report(message acpMessage, report grokReport, accept func() error) (replying bool, end *grokEnd, err error) {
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
			return true, nil, t.askServer(message)
		}
		return false, nil, t.process.refuse(message.ID)
	}
	update := report.Update
	switch report.kind() {
	case "subagent_spawned", "subagent_finished":
		if err := accept(); err != nil {
			return false, nil, err
		}
		return true, nil, t.agent(report)
	case "task_completed":
		end := grokBackgroundEnd(report)
		if call := t.background[end.TaskID]; call != "" {
			return false, nil, t.emit("provider.background", map[string]any{"itemId": call, "background": end}, "")
		}
		t.process.settle(end)
		return false, nil, nil
	}
	if report.SessionID != t.process.session {
		return false, nil, t.agentReport(t.agents[report.SessionID], report)
	}
	switch report.kind() {
	case "agent_message_chunk", "agent_thought_chunk":
		if err := accept(); err != nil {
			return false, nil, err
		}
		return true, nil, errors.Join(t.retry(nil), t.text(update))
	case "tool_call", "tool_call_update":
		if err := accept(); err != nil {
			return false, nil, err
		}
		var known float64
		if report.kind() == "tool_call" {
			// The model has just ended a reply, so the count is exact.
			known = report.Meta.TotalTokens
		}
		return true, nil, errors.Join(t.retry(nil), t.endText(), t.tool(update), t.used(known))
	case "retry_state":
		if err := accept(); err != nil {
			return false, nil, err
		}
		var retry map[string]any
		if update["type"] == "retrying" {
			retry = map[string]any{"type": "retry", "attempt": update["attempt"], "maxAttempts": update["max_retries"], "message": chatProviderString(update, "reason")}
		}
		return true, nil, t.retry(retry)
	case "plan":
		return true, nil, t.emit("grok.todo.updated", map[string]any{"plan": update["entries"]}, "")
	case "response_completed":
		return false, nil, t.endText()
	case "auto_compact_started":
		return true, nil, t.autoCompact("", "running", "")
	case "auto_compact_completed":
		return true, nil, errors.Join(t.autoCompact("", "completed", ""), t.used(contextTokenCount(update["tokens_after"])))
	case "auto_compact_failed", "auto_compact_cancelled":
		return true, nil, t.autoCompact("", "failed", chatProviderString(update, "error", "message", "reason"))
	case "turn_completed":
		var params struct{ Update *grokEnd }
		err := json.Unmarshal(message.Params, &params)
		return false, params.Update, err
	}
	return false, nil, nil
}

// retry shows that Grok asks the model again after a failure, or without an item that
// it no longer does.
func (t *grokTurn) retry(item map[string]any) error {
	if item == nil && !t.retrying {
		return nil
	}
	t.retrying = item != nil
	return t.emit("provider.retry", map[string]any{"itemId": "grok:retry", "item": item}, "")
}

// used reports how full the model's context is.
func (t *grokTurn) used(tokens float64) error {
	if tokens <= 0 || tokens == t.context {
		return nil
	}
	t.context = tokens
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
	if t.texts.kind != kind {
		if err := t.endText(); err != nil {
			return err
		}
	}
	item, delta := t.texts.add(kind, chatProviderString(chatProviderObject(update, "content"), "text"))
	if delta == "" {
		return nil
	}
	return t.emit(method, map[string]any{"itemId": item, "delta": delta}, "")
}

// endText makes the next fragment a text of its own. Reasoning that ended no longer
// shows as going on.
func (t *grokTurn) endText() error {
	ended := t.texts
	t.texts.end()
	if ended.kind != "thought" {
		return nil
	}
	return t.emit("item/completed", map[string]any{"item": map[string]any{"id": ended.name(), "type": "reasoning"}}, "")
}

// tool shows the state of a tool call.
func (t *grokTurn) tool(update map[string]any) error {
	item, call := t.calls.follow(update)
	if item == nil {
		return nil
	}
	id, name, status := chatProviderString(item, "id"), chatProviderString(item, "command"), chatProviderString(item, "status")
	args := chatProviderObject(item, "input")
	if status != "failed" && (grokHiddenTool(name, args) || name == "spawn_subagent") || grokPlanTool(name) {
		return nil // A subagent has a card of its own.
	}
	if status == "" {
		if grokDeletes(call) {
			// Grok does not tell what a deleted file held. This comes too late if the
			// file is gone already.
			call["deletedText"] = t.execution.readEdited(t.execution.place(grokDeletedPath(call)))
		}
		return t.emit("item/started", map[string]any{"item": item}, "")
	}
	if task := grokBackgroundTask(chatProviderObject(item, "result")); task != "" {
		t.background[task] = id
	}
	if err := t.emit("item/completed", map[string]any{"item": item}, ""); err != nil || status == "failed" {
		return err
	}
	return t.edited(grokFileEdits(call)...)
}

// follow adds an update to its call. It returns the call as an item for the Chat, with
// the status "completed" or "failed" once it ended, and all that Grok told about it.
// The item is nil if the update changes nothing that the Chat shows.
func (calls *grokCalls) follow(update map[string]any) (item, call map[string]any) {
	id := chatProviderString(update, "toolCallId")
	call = calls.known[id]
	if call == nil {
		// A command in the background goes on to report what it prints after its
		// call ended. Only the beginning of a call names the tool.
		if id == "" || update["sessionUpdate"] != "tool_call" && chatProviderObject(update, "_meta") == nil {
			return nil, nil
		}
		if calls.known == nil {
			calls.known, calls.shown = map[string]map[string]any{}, map[string]string{}
		}
		call = map[string]any{}
		calls.known[id] = call
	}
	mergeGrokCall(call, update)
	name, args := grokTool(call)
	item = map[string]any{"id": id, "type": "tool", "command": name, "input": args}
	switch status := chatProviderString(call, "status"); status {
	case "completed", "failed":
		delete(calls.known, id)
		item["status"], item["result"] = status, grokToolResult(call)
	default:
		// A running command repeats its state with each line it prints.
		state := name + mcpJSON(args)
		if calls.shown[id] == state {
			return nil, call
		}
		calls.shown[id] = state
	}
	return item, call
}

// agent shows that a subagent began or ended its work.
func (t *grokTurn) agent(report grokReport) error {
	update := report.Update
	id := chatProviderString(update, "child_session_id")
	if report.kind() == "subagent_finished" {
		return t.endAgent(id, providerAgentUpdate{id: id, status: agentStatus(chatProviderString(update, "status")), progress: chatProviderString(update, "error")})
	}
	run := id + "/" + chatProviderString(update, "attempt_id", "parent_prompt_id")
	t.agents[id] = &grokAgent{run: run, texts: grokTexts{session: run}}
	parent := ""
	if report.SessionID != t.process.session {
		parent = report.SessionID // Another subagent began it.
	}
	return t.service.projectAgent(t.execution, "grok", providerAgentUpdate{
		id: id, announce: true, parent: parent, run: run, status: "running",
		title: chatProviderString(update, "subagent_type"), description: chatProviderString(update, "description"),
	})
}

// endAgent shows how the work of a subagent ended.
func (t *grokTurn) endAgent(id string, end providerAgentUpdate) error {
	return errors.Join(t.agentText(id, ""), t.service.projectAgent(t.execution, "grok", end))
}

// agentText notes which text of a subagent goes on now, and completes the one before.
func (t *grokTurn) agentText(id, item string) error {
	agent := t.agents[id]
	if agent == nil || agent.open == item {
		return nil
	}
	ended := agent.open
	agent.open = item
	if ended == "" {
		return nil
	}
	return t.service.projectAgent(t.execution, "grok", providerAgentUpdate{id: id, messageID: ended})
}

// agentReport adds to the transcript of a subagent. It is nil for a session that no
// subagent of this turn has.
func (t *grokTurn) agentReport(agent *grokAgent, report grokReport) error {
	if agent == nil {
		return nil
	}
	update, shown := report.Update, providerAgentUpdate{id: report.SessionID}
	text := chatProviderString(chatProviderObject(update, "content"), "text")
	switch kind := report.kind(); kind {
	case "user_message_chunk":
		shown.messageID, shown.role, shown.body = agent.run+"/task", "user", text
	case "agent_message_chunk", "agent_thought_chunk":
		shown.messageID, shown.body = agent.texts.add(kind, text)
		shown.delta = true
		if kind == "agent_thought_chunk" {
			shown.stream = "reasoning"
		}
		if shown.messageID == "" {
			return nil
		}
		if err := t.agentText(report.SessionID, shown.messageID); err != nil {
			return err
		}
	case "tool_call", "tool_call_update":
		agent.texts.end()
		if err := t.agentText(report.SessionID, ""); err != nil {
			return err
		}
		item, _ := agent.calls.follow(update)
		if item == nil {
			return nil
		}
		shown.toolID, shown.toolTitle, shown.toolStatus = agent.run+"/"+chatProviderString(item, "id"), chatProviderString(item, "command"), "running"
		shown.toolPayload = map[string]any{"type": "tool_use", "name": item["command"], "input": item["input"]}
		if result := chatProviderObject(item, "result"); result != nil {
			shown.toolStatus = "done"
			if item["status"] == "failed" {
				shown.toolStatus = "failed"
			}
			shown.toolPayload = map[string]any{"type": "tool_result", "content": result["content"]}
		}
	default:
		return nil
	}
	return t.service.projectAgent(t.execution, "grok", shown)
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

// grokDiffPlaces are the places at which a change replaced a text. Without any, Grok
// wrote the whole file.
func grokDiffPlaces(diff map[string]any) []map[string]any {
	var places []map[string]any
	for _, raw := range historyRows(chatProviderObject(diff, "_meta")["details"]) {
		places = append(places, accountObject(raw))
	}
	if places == nil {
		places = append(places, map[string]any{"old_string": diff["oldText"], "new_string": diff["newText"]})
	}
	return places
}

// grokFileEdits are the files that a tool call changed. Grok tells the replaced texts.
func grokFileEdits(call map[string]any) []fileEdit {
	var edits []fileEdit
	for _, diff := range grokDiffs(call) {
		edit := fileEdit{Path: chatProviderString(diff, "path")}
		for _, place := range grokDiffPlaces(diff) {
			// The lines before tell whether the file still holds the change there. Those
			// after it are not reliable if the text was replaced in several places.
			before := chatProviderString(place, "context_before")
			line, _ := place["new_line"].(float64)
			start := before + chatProviderString(place, "line_prefix")
			edit.Parts = append(edit.Parts, textEdit{
				Line: max(1, int(line)-strings.Count(before, "\n")),
				Old:  start + chatProviderString(place, "old_string"), New: start + chatProviderString(place, "new_string"),
			})
		}
		edits = append(edits, edit)
	}
	if grokDeletes(call) {
		edit := fileEdit{Path: grokDeletedPath(call)}
		if text, _ := call["deletedText"].(*string); text != nil {
			edit.Before, edit.After = text, new("")
		}
		edits = append(edits, edit)
	}
	return edits
}

// grokDeletes tells whether a call is one of the tool for deleting files.
func grokDeletes(call map[string]any) bool {
	// The first report of a call names the kind only here.
	tool := chatProviderObject(chatProviderObject(call, "_meta"), "x.ai/tool")
	return tool["kind"] == "delete" || call["kind"] == "delete"
}

// grokDeletedPath is the file that a call of the tool for deleting names.
func grokDeletedPath(call map[string]any) string {
	return chatProviderString(chatProviderObject(call, "rawInput"), "path", "file_path")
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
	case "BackgroundTaskStarted", "Monitor":
		// What the call returned is a note to the model.
		details["backgroundTaskId"] = chatProviderString(output, "task_id", "taskId")
		return map[string]any{"details": details}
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

// grokBackgroundTask is the ID of the command that goes on after a tool call with this
// result. It is empty if none does.
func grokBackgroundTask(result map[string]any) string {
	return chatProviderString(chatProviderObject(result, "details"), "backgroundTaskId")
}

// grokPatch describes a change as a patch. Grok reports only the replaced text, with
// the lines around it and where it stands in the file.
func grokPatch(diff map[string]any) string {
	var patch strings.Builder
	for _, place := range grokDiffPlaces(diff) {
		before, after, prefix := chatProviderString(place, "context_before"), chatProviderString(place, "context_after"), chatProviderString(place, "line_prefix")
		if chatProviderString(place, "new_string") == "" {
			after = "" // Grok leaves out the line right after a text that it removed.
		}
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
	calls, item := t.calls, id
	if agent := t.agents[chatProviderString(chatProviderObject(params.ToolCall, "_meta"), "x.ai/requestingSessionId")]; agent != nil {
		calls, item = agent.calls, agent.run+"/"+id // Subagents can use the same IDs.
	}
	call := maps.Clone(calls.known[id])
	if call == nil {
		call = map[string]any{}
	}
	maps.Copy(call, params.ToolCall)
	tool, args := grokTool(call)
	server := mcpToolServer(tool)
	// Hearth's own tools that change nothing need no answer, and Hearth remembers the
	// user's choice for the others.
	if _, allowed := t.process.allowed.Load(tool); server != "" && choices["accept"] != "" && (allowed || t.process.unprompted(server, tool) || t.service.mcp.unprompted(tool, claudeToolName)) {
		return t.process.respond(message.ID, respond("accept"))
	}
	payload := map[string]any{"itemId": item}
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
		questions = append(questions, map[string]any{"id": strconv.Itoa(i), "question": question.Question, "multiSelect": question.MultiSelect, "options": options, "allowCustom": true, "required": false})
	}
	payload := map[string]any{"itemId": asked.ToolCallID, "questions": questions, "canCancel": true}
	return t.ask("provider.question", message.ID, payload, cancelled, func(_ string, given map[string][]string) any {
		answers, notes := map[string][]string{}, map[string]any{}
		for i, question := range asked.Questions {
			if len(given[strconv.Itoa(i)]) == 0 {
				continue // The user left it out.
			}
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

// askServer shows what an MCP server asks the user for: to fill in a form, or to open a
// page, such as for a sign-in.
func (t *grokTurn) askServer(message acpMessage) error {
	var asked struct{ Mode, ServerName, Message, URL string }
	if err := json.Unmarshal(message.Params, &asked); err != nil {
		return err
	}
	if asked.Mode != "url" {
		return t.askForm(message, "outcome", "")
	}
	answer := func(outcome string) any { return map[string]string{"outcome": outcome} }
	if asked.ServerName != "" {
		asked.Message = asked.ServerName + ": " + asked.Message
	}
	payload := map[string]any{"message": asked.Message, "url": asked.URL, "availableDecisions": []string{"accept", "decline"}}
	return t.ask("provider.approval", message.ID, payload, answer("cancel"), func(decision string, _ map[string][]string) any { return answer(decision) })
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
