package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/JonZhang3/hearth/internal/ownership"
)

const (
	openCode2ProbeTimeout = 4 * time.Second
	// openCode2Instructions is the one entry of a session's instructions that
	// Hearth owns. 2.x keeps it between prompts, so each turn writes it anew.
	openCode2Instructions = "hearth"
)

// openCode2Turn is one Chat turn on a 2.x server. The server runs a session
// until its inbox is empty and reports the end of that run, not of a prompt.
// The turn owns what follows the delivery of its own message.
type openCode2Turn struct {
	p *chatProviderTurn
	// conn changes when another server takes over. Only the turn's own loop
	// reads it directly; everything else asks for the current one.
	conn    openCodeConnection
	session string
	// outbound is the ID of the turn's message. A command's is known only once
	// the server has made the message of it, after the message named previous.
	outbound, previous string
	delivered          bool // The model has the message.
	running            bool // A run is under way, as far as the stream told.
	waiting            bool // The run ended while a sub-agent of it still works.
	quiet              int  // Checks in a row that found nothing left to wait for.
	stalled            *openCode2Stall
	started            bool
	retrying           bool
	recovered          map[string][sha256.Size]byte
	tools              map[string]map[string]any // Calls by session and ID.
	toolOrder          map[string]string         // Arguments still arriving.
	blocks             map[string]int            // Text blocks seen before a repeated step.
	children           map[string]string         // Names of sub-agent calls.
	asked              map[string]string         // Tool calls by the request they wait on.
	forms              map[string][]map[string]any
	declined           map[string]bool // Tool calls the user refused.
	strangers          map[string]bool // Sessions that belong to other Chats.
	refused            map[string]bool // Sessions whose run the user's refusal ends.
}

// openCode2Stall is a session that came to rest without a result for the turn.
type openCode2Stall struct {
	outcome string // How its run ended, empty when the stream did not tell.
	failure any
	resumes bool // The server may go on with the run by itself.
	quiet   int
}

func newOpenCode2Turn(p *chatProviderTurn, conn openCodeConnection) *openCode2Turn {
	return &openCode2Turn{p: p, conn: conn, recovered: map[string][sha256.Size]byte{}, tools: map[string]map[string]any{}, toolOrder: map[string]string{}, blocks: map[string]int{}, children: map[string]string{}, asked: map[string]string{}, forms: map[string][]map[string]any{}, declined: map[string]bool{}, strangers: map[string]bool{}, refused: map[string]bool{}}
}

func openCode2Error(value any) error {
	failure := accountObject(value)
	err := openCodeResponseError(openCode2Failure(value))
	switch failure["type"] {
	case "provider.quota", "provider.go-limit", "provider.budget-limit", "provider.model-budget-limit", "provider.chatgpt-limit", "provider.chatgpt-workspace-limit":
		limited := chatFailure{error: err, reason: c.ChatFailureUsageLimit}
		if wait, ok := failure["retryAfterMs"].(float64); ok && wait > 0 {
			limited.resetsAt = time.Now().Add(time.Duration(wait) * time.Millisecond)
		}
		return limited
	}
	return err
}

func (t *openCode2Turn) call(ctx context.Context, method, path string, input, result any) error {
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	_, err := t.conn.request(ctx, method, path, input, result)
	return err
}

func (t *openCode2Turn) path(suffix string) string { return "/api/session/" + t.session + suffix }

// agent picks the session's agent: the one for plans, or the one to return to
// from it. It is empty when the session keeps its own.
func (t *openCode2Turn) agent(ctx context.Context, current string) (string, error) {
	plan := t.p.thread.InteractionMode == "plan"
	if !plan && !strings.EqualFold(current, "plan") {
		return "", nil
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	agents, err := t.conn.agents(ctx)
	if err != nil {
		return "", err
	}
	if plan {
		for _, agent := range agents {
			if strings.EqualFold(agent.ID, "plan") {
				return agent.ID, nil
			}
		}
		return "", errors.New("This OpenCode worktree does not provide a Plan agent")
	}
	first := ""
	for _, agent := range agents {
		if agent.ID == "build" {
			return agent.ID, nil
		}
		if first == "" && agent.Mode != "subagent" && !agent.Hidden && !strings.EqualFold(agent.ID, "plan") {
			first = agent.ID
		}
	}
	return first, nil
}

// open creates the Chat's session, or brings the one it has to the turn's
// agent and model, which 2.x keeps on the session instead of the prompt.
func (t *openCode2Turn) open(ctx context.Context) (openCodeSession, error) {
	provider, id, ok := strings.Cut(t.p.selection.Model, "/")
	if !ok {
		return openCodeSession{}, errors.New("OpenCode model identity has no Provider")
	}
	model := openCodeModelRef{ProviderID: provider, ID: id, Variant: core.GetModelVariant(t.p.selection)}
	if t.p.resume == "" {
		reportChatTurnStage(ctx, c.ChatTurnStageOpening)
		defer reportChatTurnStage(ctx, "")
		agent, err := t.agent(ctx, "")
		if err != nil {
			return openCodeSession{}, err
		}
		input := map[string]any{"location": map[string]string{"directory": t.p.worktree}, "model": model}
		if agent != "" {
			input["agent"] = agent
		}
		var created struct{ Data openCodeSession }
		if err := t.call(ctx, http.MethodPost, "/api/session", input, &created); err != nil {
			return openCodeSession{}, err
		}
		if !validOpenCodeID(created.Data.ID) {
			return openCodeSession{}, errors.New("Invalid OpenCode session identity")
		}
		return created.Data, nil
	}
	var current struct{ Data openCodeSession }
	if !validOpenCodeID(t.p.resume) {
		return openCodeSession{}, errors.New("Invalid OpenCode session identity")
	}
	t.session = t.p.resume
	if err := t.call(ctx, http.MethodGet, t.path(""), nil, &current); err != nil {
		return openCodeSession{}, err
	}
	if current.Data.ID != t.session {
		return openCodeSession{}, errors.New("OpenCode session identity changed")
	}
	agent, err := t.agent(ctx, current.Data.Agent)
	if err != nil {
		return openCodeSession{}, err
	}
	if agent != "" && agent != current.Data.Agent {
		if err := t.call(ctx, http.MethodPost, t.path("/agent"), map[string]string{"agent": agent}, nil); err != nil {
			return openCodeSession{}, err
		}
	}
	if current.Data.Model == nil || *current.Data.Model != model {
		if err := t.call(ctx, http.MethodPost, t.path("/model"), map[string]any{"model": model}, nil); err != nil {
			return openCodeSession{}, err
		}
	}
	return current.Data, nil
}

// connect registers one of the Chat's own endpoints and reports whether the
// server reaches it.
func (t *openCode2Turn) connect(ctx context.Context, binding *openCodeAgentBinding) bool {
	if binding == nil {
		return false
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	connected, err := t.conn.addMCP(ctx, binding.name, binding.config)
	return err == nil && connected && binding.reached.Load()
}

func (t *openCode2Turn) disconnect(binding *openCodeAgentBinding) {
	if binding == nil {
		return
	}
	binding.revoke()
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	_ = t.conn.removeMCP(ctx, binding.name)
}

// scope keeps the session from calling the endpoints of other Chats in its
// directory. 2.x replaces a session's rules as a whole, so the ones for
// endpoints that are gone leave with it. It never grants this Chat's own. In a Worktree
// with links the session also asks before it leaves its checkout, see worktreeAsks.
func (t *openCode2Turn) scope(ctx context.Context, current []openCodeRule) error {
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	statuses, err := t.conn.mcpStatus(ctx)
	if err != nil {
		return err
	}
	own := map[string]bool{}
	for _, binding := range []*openCodeAgentBinding{t.p.sharedAgent, t.p.sharedBrowser} {
		if binding != nil {
			own[binding.name] = true
		}
	}
	rules := slices.DeleteFunc(slices.Clone(current), func(rule openCodeRule) bool {
		return rule.Effect == "deny" && rule.Resource == "*" && isOpenCodeAgentEndpoint(strings.TrimSuffix(rule.Action, "_*"))
	})
	for _, name := range slices.Sorted(maps.Keys(statuses)) {
		if isOpenCodeAgentEndpoint(name) && !own[name] {
			rules = append(rules, openCodeRule{Action: name + "_*", Resource: "*", Effect: "deny"})
		}
	}
	outside, err := t.p.worktreeAsks()
	if err != nil {
		return err
	}
	if ask := (openCodeRule{Action: "external_directory", Resource: outside, Effect: "ask"}); outside != "" && !slices.Contains(rules, ask) {
		rules = append(rules, ask)
	}
	if slices.Equal(rules, current) {
		return nil
	}
	_, err = t.conn.request(ctx, http.MethodPatch, t.path(""), map[string]any{"permissions": append([]openCodeRule{}, rules...)}, nil)
	return err
}

// instruct sets what the model is told besides the prompt.
func (t *openCode2Turn) instruct(ctx context.Context, text string) error {
	path := "/api/experimental/session/" + t.session + "/instructions/entries/" + openCode2Instructions
	if text != "" {
		return t.call(ctx, http.MethodPut, path, map[string]string{"value": text}, nil)
	}
	if t.p.resume == "" {
		return nil
	}
	err := t.call(ctx, http.MethodDelete, path, nil, nil)
	if openCodeNotFound(err) {
		return nil
	}
	return err
}

type openCode2File struct {
	URI  string `json:"uri"`
	Name string `json:"name,omitempty"`
}

func openCode2Prompt(id string, input []codex.TurnInput) map[string]any {
	var text []string
	files := []openCode2File{}
	for _, part := range input {
		switch part.Type {
		case "text":
			text = append(text, part.Text)
		case "image":
			files = append(files, openCode2File{URI: part.URL})
		}
	}
	prompt := map[string]any{"id": id, "text": strings.Join(text, "\n\n"), "delivery": "steer"}
	if len(files) > 0 {
		prompt["files"] = files
	}
	return prompt
}

// dispatch prepares the request that starts the turn.
func (t *openCode2Turn) dispatch(ctx context.Context) (string, map[string]any, error) {
	t.outbound = openCodeChatMessageID()
	prompt := openCode2Prompt(t.outbound, t.p.input)
	command := t.p.command
	if command == "" {
		return t.path("/prompt"), prompt, nil
	}
	read, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	commands, err := t.conn.commands(read)
	if err != nil {
		return "", nil, err
	}
	at := slices.IndexFunc(commands, func(item openCodeCommand) bool { return item.Name == command })
	if at < 0 {
		return "", nil, errors.New("The OpenCode command is unavailable in this Worktree")
	}
	if skill := commands[at].Skill; skill != "" {
		prompt["skills"] = []map[string]string{{"id": skill}}
		return t.path("/prompt"), prompt, nil
	}
	// Keep contextual text out of the command's arguments.
	arguments := t.p.text()
	files, _ := prompt["files"].([]openCode2File)
	if original := t.p.execution.input.Content; original != "" && strings.HasPrefix(arguments, original) {
		if extra := strings.TrimSpace(strings.TrimPrefix(arguments, original)); extra != "" {
			file := openCodeTextFile("chat-context.txt", extra)
			files = append(files, openCode2File{URI: file["url"], Name: file["filename"]})
		}
		arguments = original
	}
	if len(files) > 0 {
		prompt["files"] = files
	}
	delete(prompt, "id")
	prompt["name"] = command
	prompt["text"] = strings.TrimLeft(strings.TrimPrefix(arguments, "/"+command), " \t\r\n")
	rows, err := openCode2Data[[]openCode2Message](read, t.conn.request, http.MethodGet, t.path("/message?limit=1&order=desc"), nil)
	if err != nil {
		return "", nil, err
	}
	if len(rows) > 0 {
		t.previous = chatProviderString(rows[0], "id")
	}
	t.outbound = ""
	return t.path("/command"), prompt, nil
}

// accepted records that the server has the turn's message.
func (t *openCode2Turn) accepted() error {
	if t.started {
		return nil
	}
	t.started = true
	return t.p.started()
}

// deliver records that the model has the turn's message. Replies before it
// answer someone else's.
func (t *openCode2Turn) deliver(id string) error {
	t.delivered, t.stalled = true, nil
	if err := t.accepted(); err != nil {
		return err
	}
	return t.p.recordEditBoundary(t.session, "before-message", id)
}

func (p *chatProviderTurn) runOpenCode2(parent context.Context, conn openCodeConnection, release func(), hostDone <-chan struct{}) (turnErr error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	t := newOpenCode2Turn(p, conn)
	session, err := t.open(ctx)
	if err != nil {
		return err
	}
	t.session = session.ID
	// Resumed sessions are already locked by runTurn. Claim a newly created
	// cursor before publishing it or sending anything to the Provider.
	if p.resume == "" {
		var writer *ownership.Lock
		if writer, err = acquireChatCursorWriter(t.session, p.config); err != nil {
			return err
		}
		if writer != nil {
			defer func() { _ = writer.Close() }()
		}
	}
	if err := p.bind(t.session, t.session); err != nil {
		return err
	}
	stream, err := conn.request(ctx, http.MethodGet, "/api/event", nil, nil)
	if err != nil {
		return err
	}
	defer func() { _ = stream.Body.Close() }()

	// OpenCode may register an endpoint even when its response is lost.
	defer t.disconnect(p.sharedBrowser)
	defer t.disconnect(p.sharedAgent)
	reader, browser := t.connect(ctx, p.sharedAgent), t.connect(ctx, p.sharedBrowser)
	if !reader {
		t.disconnect(p.sharedAgent)
	}
	if !browser {
		t.disconnect(p.sharedBrowser)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err := t.scope(ctx, session.Permissions); err != nil {
		return err
	}
	if reader {
		p.sharedAgent.bindSession(t.session)
	}
	if browser {
		p.sharedBrowser.bindSession(t.session)
		p.execution.browserSource = browserToolSource{server: p.sharedBrowser.name, tools: p.sharedBrowser.browserTools}
	}
	if p.thread.IsSideChat() {
		p.context = sideContext(p.thread, reader)
	}
	if err := t.instruct(ctx, joinInstructions(roleInstructions(p.thread), p.context)); err != nil {
		return err
	}
	path, payload, err := t.dispatch(ctx)
	if err != nil {
		return err
	}

	streamCtx, stopStream := context.WithCancel(ctx)
	in, streamDone := readOpenCodeEvents(streamCtx, stream, conn.request, "/api/event")
	defer func() {
		stopStream()
		_ = stream.Body.Close()
		<-streamDone
	}()
	// Events carry no history. Wait for the greeting, so none of the turn's
	// own can precede the subscription.
	select {
	case frame, ok := <-in:
		if !ok {
			return errOpenCodeDisconnected
		}
		if frame.reconnect != nil {
			frame.reconnect <- errOpenCodeDisconnected
			return errOpenCodeDisconnected
		}
		if frame.err != nil {
			return frame.err
		}
	case <-time.After(10 * time.Second):
		return errOpenCodeDisconnected
	case <-ctx.Done():
		return context.Cause(ctx)
	}

	// Install cancellation before dispatch: the server may accept a prompt
	// even if its HTTP response never reaches this turn.
	abortDone := make(chan struct{})
	stopAbort := context.AfterFunc(parent, func() { defer close(abortDone); t.abort() })
	defer func() {
		if !stopAbort() {
			<-abortDone
		} else if parent.Err() != nil || errors.Is(turnErr, errOpenCodeFreeUsageLimit) {
			// The turn can end by the stop before the call above has begun.
			t.abort()
		}
	}()
	defer func() {
		if parent.Err() == nil && openCodeDispatchUncertain(turnErr) {
			turnErr = t.reconcile(parent, turnErr, release, hostDone)
		}
	}()
	if err := p.service.commitChatDispatch(p.execution); err != nil {
		return err
	}
	var commandDone chan struct{}
	if t.outbound == "" {
		// A command can wait for a permission before its request returns.
		var stopRequest context.CancelCauseFunc
		ctx, stopRequest = context.WithCancelCause(ctx)
		commandDone = make(chan struct{})
		done := commandDone
		defer func() { stopRequest(nil); <-done }()
		go func() {
			defer close(done)
			if _, err := conn.request(ctx, http.MethodPost, path, payload, nil); err != nil {
				stopRequest(err)
			}
		}()
	} else {
		if err := t.call(ctx, http.MethodPost, path, payload, nil); err != nil {
			return err
		}
		if err := t.accepted(); err != nil {
			return err
		}
	}
	return t.follow(ctx, in, commandDone)
}

// abort withdraws the turn's messages the model has yet to get, which would
// otherwise start another run, and stops the one under way with its sub-agents.
func (t *openCode2Turn) abort() {
	ctx, stop := context.WithTimeout(context.Background(), openCode2ProbeTimeout)
	defer stop()
	_ = t.withdraw(ctx)
	_ = t.connection().stop(ctx, t.session)
}

// withdraw takes back the turn's messages that the model has yet to get. One it
// already has stays.
func (t *openCode2Turn) withdraw(ctx context.Context) error {
	t.p.mu.Lock()
	conn, ids := t.conn, []string{t.outbound, t.p.openCodePending}
	t.p.mu.Unlock()
	var failure error
	for _, id := range ids {
		if id != "" {
			_, err := conn.request(ctx, http.MethodDelete, t.path("/inbox/"+id), nil, nil)
			if !openCodeNotFound(err) { // Nothing waits in a session that is gone.
				failure = cmp.Or(failure, err)
			}
		}
	}
	return failure
}

// connection is the server that has the turn now, for callers outside its loop.
func (t *openCode2Turn) connection() openCodeConnection {
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	return t.conn
}

func (t *openCode2Turn) connectTo(conn openCodeConnection) {
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	t.conn = conn
}

// setPending names the message sent into the running turn that the model has
// yet to get.
func (t *openCode2Turn) setPending(id string) {
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	t.p.openCodePending = id
}

func (t *openCode2Turn) setOutbound(id string) {
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	t.outbound = id
}

func (t *openCode2Turn) pickup(id string) error {
	if id == "" || id != t.p.openCodePending {
		return nil
	}
	if err := t.p.service.settleDirect(t.p.openCodeDirect[id], t.p.execution.logicalTurn, nil, false); err != nil {
		return err
	}
	t.setPending("")
	return nil
}

// reconcile learns what became of a turn whose request or event stream was
// lost. The prompt is never sent again.
func (t *openCode2Turn) reconcile(parent context.Context, failure error, release func(), hostDone <-chan struct{}) error {
	recover := func(ctx context.Context, conn openCodeConnection, gone bool) (bool, error) {
		ctx, stop := context.WithTimeout(ctx, openCode2ProbeTimeout)
		defer stop()
		t.connectTo(conn)
		settled, err := t.recover(ctx, gone)
		if gone && !settled && !t.delivered {
			// Left there, the message would start with the next one.
			_ = t.withdraw(ctx)
		}
		return settled, err
	}
	aborted, unknown := false, 0
	for parent.Err() == nil {
		select {
		case <-hostDone:
			// Only a reaped host can no longer execute tools. Its replacement
			// can read the durable result without submitting the prompt again.
			release()
			check, stop := context.WithTimeout(parent, 20*time.Second)
			defer stop()
			fresh, drop, err := t.p.service.openCodeWorktree(check, t.p.config, t.p.worktree, t.p.env)
			if err != nil {
				return failure
			}
			defer drop()
			if settled, err := recover(check, fresh, true); settled {
				return err
			}
			return failure
		default:
		}
		if settled, err := recover(parent, t.conn, false); settled {
			return err
		}
		if !aborted {
			check, stop := context.WithTimeout(parent, openCode2ProbeTimeout)
			aborted = t.conn.stop(check, t.session) == nil
			stop()
		}
		check, stop := context.WithTimeout(parent, openCode2ProbeTimeout)
		state, _ := t.conn.writerAccess(check, t.session, "")
		stop()
		if state == "available" {
			if settled, err := recover(parent, t.conn, true); settled {
				return err
			}
			if !aborted {
				return errOpenCodeOutcomeUnknown
			}
			return failure
		}
		// External hosts have no process-exit signal. Bound consecutive
		// inconclusive probes, while retaining the lease for a known busy session.
		if hostDone == nil && state == "unknown" {
			if unknown++; unknown >= 3 {
				return errOpenCodeOutcomeUnknown
			}
		} else {
			unknown = 0
		}
		select {
		case <-parent.Done():
		case <-hostDone:
		case <-time.After(500 * time.Millisecond):
		}
	}
	return failure
}

func (t *openCode2Turn) follow(ctx context.Context, in <-chan openCodeChatFrame, commandDone <-chan struct{}) error {
	p := t.p
	wake := p.service.directSignal(p.execution)
	receipt := time.NewTimer(time.Hour)
	receipt.Stop()
	check := time.NewTicker(2 * time.Second)
	defer func() {
		receipt.Stop()
		check.Stop()
		if p.openCodePending == "" {
			return
		}
		if !p.execution.stopped() && ctx.Err() == nil {
			read, stop := context.WithTimeout(ctx, openCode2ProbeTimeout)
			_, _ = t.recover(read, false)
			stop()
		}
		if item, ok := p.openCodeDirect[p.openCodePending]; ok {
			_ = p.service.settleDirect(item, p.execution.logicalTurn, errChatDirectUnconfirmed, true)
			t.setPending("")
		}
	}()
	probe := func(read func(context.Context) (bool, error)) (bool, error) {
		ctx, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		return read(ctx)
	}
	for {
		select {
		case frame, ok := <-in:
			if !ok {
				return cmp.Or(context.Cause(ctx), errOpenCodeDisconnected)
			}
			if frame.reconnect != nil {
				settled, err := probe(func(ctx context.Context) (bool, error) { return t.recover(ctx, false) })
				if err == nil && settled {
					err = errChatTurnComplete
				}
				frame.reconnect <- err
				continue
			}
			if frame.err != nil {
				return frame.err
			}
			var event struct {
				ID, Type string
				Data     map[string]any
			}
			if err := json.Unmarshal([]byte(frame.raw), &event); err != nil {
				return err
			}
			if settled, err := t.event(ctx, event.ID, event.Type, event.Data); err != nil || settled {
				return err
			}
		case <-commandDone:
			// Not every command makes a message. One that did has told by now.
			commandDone = nil
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if err := t.accepted(); err != nil {
				return err
			}
			if t.outbound == "" {
				t.waiting = true
			}
		case <-check.C:
			look := t.rested
			if !t.waiting {
				if t.stalled == nil || t.outbound == "" {
					continue
				}
				look = t.unanswered
			}
			settled, err := probe(look)
			if err != nil || settled {
				return err
			}
		case <-wake:
			if !t.started || p.openCodePending != "" || p.command != "" || p.thread.IsSideChat() {
				continue
			}
			if t.delivered && !t.running && !t.waiting {
				// The run has ended. Let its result settle before the message
				// starts another one.
				wake = nil
				continue
			}
			sent, err := t.steer(ctx)
			if errors.Is(err, errChatDirectIndependent) {
				wake = nil
				continue
			}
			if err != nil {
				return err
			}
			if sent {
				receipt.Reset(20 * time.Second)
			}
		case <-receipt.C:
			if p.openCodePending == "" {
				continue
			}
			settled, err := probe(t.unconfirmed)
			if err != nil || settled {
				return err
			}
			if p.openCodePending != "" {
				receipt.Reset(20 * time.Second)
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// steer sends the user's next message into the running turn.
func (t *openCode2Turn) steer(ctx context.Context) (bool, error) {
	p := t.p
	send, ok := p.service.nextDirect(p.execution)
	if !ok {
		return false, nil
	}
	parts, err := p.directMedia(ctx, send)
	if errors.Is(err, errChatDirectIndependent) {
		return false, err
	}
	if err != nil {
		_ = p.service.settleDirect(send, p.execution.logicalTurn, err, false)
		return false, nil
	}
	if p.execution.stopped() {
		return false, nil
	}
	if err := p.service.markDirectSent(send, false); err != nil {
		return false, err
	}
	id := openCodeChatMessageID()
	if p.openCodeDirect == nil {
		p.openCodeDirect = make(map[string]chatDirectInput)
	}
	p.openCodeDirect[id] = send
	t.setPending(id)
	if err := t.call(ctx, http.MethodPost, t.path("/prompt"), openCode2Prompt(id, parts), nil); err != nil && !openCodeDispatchUncertain(err) {
		delete(p.openCodeDirect, id)
		t.setPending("")
		return false, p.service.settleDirect(send, p.execution.logicalTurn, err, false)
	}
	return true, nil
}

// unconfirmed looks for a message sent into the turn that the model did not
// get in time. One the session will never reach is withdrawn.
func (t *openCode2Turn) unconfirmed(ctx context.Context) (bool, error) {
	id := t.p.openCodePending
	active, err := t.conn.statuses(ctx)
	if err != nil || active[t.session] != "" {
		return false, nil
	}
	if settled, err := t.recover(ctx, false); err != nil || settled || t.p.openCodePending != id {
		return settled, err
	}
	_, _ = t.conn.request(ctx, http.MethodDelete, t.path("/inbox/"+id), nil, nil)
	if err := t.unsent(id); err != nil {
		return false, err
	}
	return t.recover(ctx, false)
}

// busy tells whether a sub-agent of the session still works in the background.
// Its result wakes the session, which then goes on with the same turn. A
// command left running in the background does not.
func (t *openCode2Turn) busy(ctx context.Context) (bool, error) {
	jobs, err := openCode2Data[[]struct{ Kind, SessionID, Status string }](ctx, t.conn.request, http.MethodGet, "/api/experimental/job?sessionID="+url.QueryEscape(t.session), nil)
	if openCodeNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(jobs, func(job struct{ Kind, SessionID, Status string }) bool {
		return job.SessionID == t.session && job.Status == "running" && job.Kind != "shell"
	}), nil
}

// rested ends a turn that waited for work in the background once none is left
// and the session did not go on with its result.
func (t *openCode2Turn) rested(ctx context.Context) (bool, error) {
	active, err := t.conn.statuses(ctx)
	if err != nil {
		return false, nil // The event stream tells whether the server is gone.
	}
	busy, err := t.busy(ctx)
	if err != nil {
		return false, nil
	}
	if busy || active[t.session] != "" || t.p.openCodePending != "" {
		t.quiet = 0
		return false, nil
	}
	if t.quiet++; t.quiet < 2 {
		return false, nil
	}
	if t.outbound == "" {
		if t.stalled != nil && t.stalled.outcome != "" {
			return t.settle(ctx, t.stalled.outcome, t.stalled.failure)
		}
		return true, t.p.complete("completed")
	}
	if settled, err := t.recover(ctx, true); err != nil || settled {
		return settled, err
	}
	return true, t.p.complete("completed")
}

// unanswered ends a turn whose session came to rest without a result for it. A
// run can fail before the model gets the message, which then stays in the inbox
// and would start with the next one. A server that restarted may still go on.
func (t *openCode2Turn) unanswered(ctx context.Context) (bool, error) {
	stalled := t.stalled
	active, err := t.conn.statuses(ctx)
	if err != nil {
		return false, nil // The event stream tells whether the server is gone.
	}
	if active[t.session] != "" {
		stalled.quiet = 0
		return false, nil
	}
	if stalled.quiet++; (stalled.outcome == "" || stalled.resumes) && stalled.quiet < 5 {
		return false, nil
	}
	if !t.delivered {
		if err := t.withdraw(ctx); err != nil {
			return false, nil
		}
	}
	// The model may have got the message right before it was withdrawn.
	settled, err := t.recover(ctx, true)
	if openCodeNotFound(err) && stalled.outcome != "" {
		settled, err = false, nil // The session is gone, its outcome is known.
	}
	if err != nil || settled || t.stalled != stalled {
		return settled, err
	}
	if id := t.p.openCodePending; id != "" {
		if err := t.unsent(id); err != nil {
			return false, err
		}
	}
	if stalled.outcome == "" {
		return false, errOpenCodeDisconnected
	}
	return t.settle(ctx, stalled.outcome, stalled.failure)
}

// unsent gives a message back to the queue that the model did not get.
func (t *openCode2Turn) unsent(id string) error {
	if err := t.p.service.settleDirect(t.p.openCodeDirect[id], t.p.execution.logicalTurn, errChatDirectUnconfirmed, true); err != nil {
		return err
	}
	delete(t.p.openCodeDirect, id)
	t.setPending("")
	return nil
}

// settle ends the turn with the outcome of the run that answered it.
func (t *openCode2Turn) settle(ctx context.Context, outcome string, failure any) (bool, error) {
	t.running = false
	if t.p.openCodePending != "" {
		// The message arrived too late for this run and starts the next one.
		return false, nil
	}
	if outcome == "succeeded" {
		busy, err := t.busy(ctx)
		if errors.Is(ctx.Err(), context.Canceled) {
			return false, context.Cause(ctx) // Stopped, maybe with work left.
		}
		if err == nil && busy {
			t.waiting, t.quiet = true, 0
			return false, nil
		}
	}
	t.waiting = false
	if err := t.diff(ctx); err != nil {
		return false, err
	}
	switch {
	case outcome == "failed":
		err := openCode2Error(failure)
		if errors.Is(err, errOpenCodeAborted) {
			return true, t.p.complete("interrupted")
		}
		return true, err
	case outcome == "interrupted" && !t.refused[t.session]:
		return true, t.p.complete("interrupted")
	}
	// Refusing a request ends the run too, as the user asked for.
	return true, t.p.complete("completed")
}

// diff shows what the turn changed on disk, all of its messages included, if the server
// compares only this turn.
func (t *openCode2Turn) diff(ctx context.Context) error {
	if t.outbound == "" {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	rows, err := openCode2Data[[]any](ctx, t.conn.request, http.MethodGet, t.path("/diff?from="+t.outbound), nil)
	if err != nil || len(rows) == 0 {
		return nil // The edits are known from the tools without it.
	}
	if own, err := t.opensRange(ctx); err != nil || !own {
		return nil // Changes from before the turn would show as its own.
	}
	files, _ := openCodeNetFiles(map[string]any{"summary": map[string]any{"diffs": rows}})
	return t.p.emit("provider.turnDiff", map[string]any{"files": files}, "")
}

// opensRange tells whether the server's comparison begins with this turn. It begins with
// the first message after the session was last idle. That can be an older one: a session
// from 1.x has no idle entries, and another client may have begun the run.
func (t *openCode2Turn) opensRange(ctx context.Context) (bool, error) {
	reached := false
	rows, before, err := openCode2MessagesUntil(ctx, t.conn.request, t.session, func(row openCode2Message) bool {
		if row["id"] == t.outbound {
			reached = true
			return false
		}
		return reached && (row["type"] == "user" || row["type"] == "idle")
	})
	if err != nil || !reached {
		return false, err
	}
	// Without such an entry, this is the session's first message.
	return !before || rows[0]["type"] == "idle", nil
}

func (t *openCode2Turn) retry(status map[string]any) error {
	if !t.retrying && status == nil {
		return nil
	}
	t.retrying = status != nil
	return t.p.emit("provider.retry", map[string]any{"itemId": "opencode:retry", "item": status}, "")
}

func (t *openCode2Turn) usage(tokens map[string]any) error {
	cache := chatProviderObject(tokens, "cache")
	return t.p.reportUsage(contextTokenCount(tokens["input"], tokens["output"], tokens["reasoning"], cache["read"], cache["write"]), nil)
}

func (t *openCode2Turn) edited(files any) error {
	var changed []fileEdit
	for _, raw := range historyRows(files) {
		if path, ok := raw.(string); ok {
			changed = append(changed, fileEdit{Path: path})
		}
	}
	return t.p.edited(changed...)
}

// event applies one event of the server, which reports all of its sessions.
func (t *openCode2Turn) event(ctx context.Context, id, kind string, data map[string]any) (bool, error) {
	if kind == "form.created" {
		form := chatProviderObject(data, "form")
		if owner := chatProviderString(form, "sessionID"); owner == openCode2GlobalSession || t.owns(ctx, owner) {
			return false, t.interaction(ctx, "form", form)
		}
		return false, nil
	}
	session := chatProviderString(data, "sessionID")
	switch kind {
	case "permission.replied", "form.replied", "form.cancelled":
		return false, t.resolved(kind, data)
	case "permission.asked":
		if t.owns(ctx, session) {
			return false, t.interaction(ctx, "permission", data)
		}
		return false, nil
	}
	if session != t.session {
		return false, t.agentEvent(session, kind, data)
	}
	inbox := chatProviderString(data, "inboxID")
	switch kind {
	case "session.inbox.enqueued":
		if t.outbound == "" && t.p.command != "" && chatProviderObject(data, "item")["type"] == "user" {
			t.setOutbound(inbox)
			t.waiting = false
			return false, t.accepted()
		}
		return false, nil
	case "session.inbox.delivered":
		switch inbox {
		case "":
		case t.outbound:
			t.running = true
			return false, t.deliver(inbox)
		case t.p.openCodePending:
			t.running, t.waiting = true, false
			return false, t.pickup(inbox)
		}
		return false, nil
	}
	if kind == "session.step.started" {
		delete(t.refused, session)
	}
	if t.suspended(session, kind, data) {
		// The server keeps the run to go on with it once it is back. One that
		// stays and leaves the session at rest has ended it.
		t.stalled = &openCode2Stall{outcome: "interrupted", resumes: true}
		return false, nil
	}
	if !t.delivered {
		switch kind {
		case "session.execution.started":
			t.stalled = nil
		case "session.execution.failed":
			t.stalled = &openCode2Stall{outcome: "failed", failure: data["error"]}
		case "session.execution.interrupted":
			t.stalled = &openCode2Stall{outcome: "interrupted"}
		}
		return false, nil
	}
	switch kind {
	case "session.execution.started":
		t.running, t.waiting, t.stalled = true, false, nil
	case "session.execution.succeeded":
		return t.settle(ctx, "succeeded", nil)
	case "session.execution.failed":
		return t.settle(ctx, "failed", data["error"])
	case "session.execution.interrupted":
		return t.settle(ctx, "interrupted", nil)
	case "session.step.started":
		// A step tried again keeps its message and counts its blocks anew.
		message := chatProviderString(data, "assistantMessageID")
		for _, kind := range []string{"text", "reasoning"} {
			t.blocks[message+":"+kind] = t.blocks[message+":"+kind+":next"]
		}
		return false, t.retry(nil)
	case "session.step.ended":
		return false, cmp.Or(t.usage(chatProviderObject(data, "tokens")), t.edited(data["files"]))
	case "session.step.failed":
		return false, t.edited(data["files"])
	case "session.retry.scheduled":
		failure := openCode2Error(data["error"])
		if errors.Is(failure, errOpenCodeFreeUsageLimit) {
			return false, failure
		}
		return false, t.retry(map[string]any{"type": "retry", "attempt": data["attempt"], "next": data["at"], "message": chatProviderString(accountObject(data["error"]), "message")})
	case "session.compaction.started":
		if data["reason"] == "auto" {
			return false, t.p.autoCompact(id, "running", "")
		}
	case "session.compaction.ended":
		if t.p.autoCompactStatus == "running" {
			return false, t.p.autoCompact("", "completed", "")
		}
	case "session.compaction.failed":
		if t.p.autoCompactStatus == "running" {
			return false, t.p.autoCompact("", "failed", openCode2Error(data["error"]).Error())
		}
	case "session.text.started", "session.reasoning.started", "session.text.delta", "session.reasoning.delta", "session.text.ended", "session.reasoning.ended":
		return false, t.content(kind, data)
	default:
		if part := t.toolEvent(t.session, kind, data); part != nil {
			return false, t.p.emitOpenCodeTool(chatProviderString(part, "id"), part)
		}
	}
	return false, nil
}

// suspended tells whether a run stopped only because its server did. Before
// 2.4.5 a run that a refusal ended gave the same reason.
func (t *openCode2Turn) suspended(session, kind string, data map[string]any) bool {
	return kind == "session.execution.interrupted" && data["reason"] == "shutdown" && !t.refused[session]
}

// block names the text block an event is about.
func (t *openCode2Turn) block(stream string, data map[string]any) string {
	message := chatProviderString(data, "assistantMessageID")
	ordinal, _ := data["ordinal"].(float64)
	key := message + ":" + stream
	at := t.blocks[key] + int(ordinal)
	t.blocks[key+":next"] = max(t.blocks[key+":next"], at+1)
	return openCode2TextID(message, stream, at)
}

func (t *openCode2Turn) content(event string, data map[string]any) error {
	stream, phase, _ := strings.Cut(strings.TrimPrefix(event, "session."), ".")
	id := t.block(stream, data)
	if err := t.retry(nil); err != nil {
		return err
	}
	if phase == "delta" {
		method := "item/agentMessage/delta"
		if stream == "reasoning" {
			method = "item/reasoning/textDelta"
		}
		return t.p.emit(method, map[string]any{"itemId": id, "delta": chatProviderString(data, "delta")}, "")
	}
	return t.p.emitOpenCodePart(id, map[string]any{"type": stream, "text": chatProviderString(data, "text")})
}

// toolEvent gathers what the events say about a tool call into the part that a
// transcript would show for it.
func (t *openCode2Turn) toolEvent(session, kind string, data map[string]any) map[string]any {
	phase, ok := strings.CutPrefix(kind, "session.tool.")
	id := chatProviderString(data, "id")
	if !ok || id == "" {
		return nil
	}
	key := session + ":" + id
	call := map[string]any{"id": id}
	state := map[string]any{}
	if known := t.tools[key]; known != nil {
		call["name"] = known["tool"]
		state = maps.Clone(chatProviderObject(known, "state"))
	}
	switch phase {
	case "input.started":
		call["name"], state["status"] = data["name"], "streaming"
	case "input.ended":
		state["input"] = openCode2Input(chatProviderString(data, "text"))
	case "called":
		state["input"], state["status"] = data["input"], "running"
	case "progress":
		state["status"] = "running"
		metadata := maps.Clone(chatProviderObject(state, "metadata"))
		if metadata == nil {
			metadata = map[string]any{}
		}
		maps.Copy(metadata, chatProviderObject(data, "metadata"))
		state["metadata"] = metadata
	case "success":
		state["status"], state["content"] = "completed", data["content"]
		if data["metadata"] != nil {
			state["metadata"] = data["metadata"]
		}
	case "failed":
		state["status"], state["error"], state["content"] = "error", data["error"], data["content"]
		if data["metadata"] != nil {
			state["metadata"] = data["metadata"]
		}
	default:
		return nil
	}
	call["state"] = state
	part := openCode2ToolPart(session, chatProviderString(data, "assistantMessageID"), call)
	t.tools[key] = part
	return t.declinedPart(part)
}

// declinedPart marks a call the user refused. The server reports it as stopped.
func (t *openCode2Turn) declinedPart(part map[string]any) map[string]any {
	state := chatProviderObject(part, "state")
	if state["status"] == "interrupted" && part["tool"] != "question" && t.declined[chatProviderString(part, "id")] {
		state["status"] = "declined"
	}
	return part
}

// agentEvent shows the work of the sub-agents this turn started.
func (t *openCode2Turn) agentEvent(session, kind string, data map[string]any) error {
	agents := t.p.execution.providerAgents
	if kind == "session.created" {
		parent := chatProviderString(data, "parentID")
		if parent == "" || parent != t.session && !agents[parent] || parent == t.session && !t.delivered {
			return nil
		}
		if parent == t.session {
			parent = ""
		}
		return t.p.service.projectAgent(t.p.execution, "opencode", providerAgentUpdate{id: session, parent: parent, announce: true, title: chatProviderString(data, "title")})
	}
	if !agents[session] {
		return nil
	}
	if t.suspended(session, kind, data) {
		return nil
	}
	u := providerAgentUpdate{id: session}
	switch kind {
	case "session.step.started":
		delete(t.refused, session)
		return nil
	case "session.renamed":
		u.title = chatProviderString(data, "title")
	case "session.execution.started":
		u.status = "running"
	case "session.execution.succeeded":
		u.status = "completed"
	case "session.execution.failed":
		u.status = "failed"
	case "session.execution.interrupted":
		u.status = "canceled"
	case "session.inbox.enqueued":
		item := chatProviderObject(data, "item")
		if item["type"] != "user" {
			return nil
		}
		u.messageID, u.role, u.body = chatProviderString(data, "inboxID"), "user", chatProviderString(chatProviderObject(item, "payload"), "text")
	case "session.text.started", "session.reasoning.started", "session.text.delta", "session.reasoning.delta", "session.text.ended", "session.reasoning.ended":
		stream, phase, _ := strings.Cut(strings.TrimPrefix(kind, "session."), ".")
		u.messageID, u.role = t.block(stream, data), "assistant"
		if stream == "reasoning" {
			u.stream = "reasoning"
		}
		if phase == "delta" {
			u.delta, u.body = true, chatProviderString(data, "delta")
		} else {
			u.body = chatProviderString(data, "text")
		}
	default:
		part := t.toolEvent(session, kind, data)
		if part == nil {
			return nil
		}
		u = openCode2AgentTool(session, part)
	}
	if u.messageID != "" && u.delta && u.body == "" {
		return nil
	}
	return t.p.service.projectAgent(t.p.execution, "opencode", u)
}

// owns tells whether a request comes from the Chat's session or a sub-agent of
// it. One that started while the event stream was lost is taken in here.
func (t *openCode2Turn) owns(ctx context.Context, id string) bool {
	agents := t.p.execution.providerAgents
	ctx, stop := context.WithTimeout(ctx, openCode2ProbeTimeout)
	defer stop()
	var line []openCodeSession
	for id != t.session && !agents[id] {
		if t.strangers[id] || len(line) == 16 {
			return false
		}
		session, err := t.conn.session(ctx, id)
		if err != nil {
			return false
		}
		line = append(line, session)
		if session.ParentID == "" {
			for _, session := range line {
				t.strangers[session.ID] = true
			}
			return false
		}
		id = session.ParentID
	}
	for _, session := range slices.Backward(line) {
		if err := t.takeIn(session, "running"); err != nil {
			return false
		}
	}
	return true
}

func (t *openCode2Turn) takeIn(session openCodeSession, status string) error {
	parent := session.ParentID
	if parent == t.session {
		parent = ""
	}
	return t.p.service.projectAgent(t.p.execution, "opencode", providerAgentUpdate{id: session.ID, parent: parent, announce: true, title: session.Title, status: status})
}

// findAgents takes in the sub-agents that started while the event stream was
// lost, and brings the others up to date.
func (t *openCode2Turn) findAgents(ctx context.Context) error {
	active, err := t.conn.statuses(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{t.session: true}
	for parents := []string{t.session}; len(parents) > 0; parents = parents[1:] {
		children, err := openCode2Data[[]openCodeSession](ctx, t.conn.request, http.MethodGet, "/api/session?limit=200&parentID="+url.QueryEscape(parents[0]), nil)
		if err != nil {
			return err
		}
		for _, child := range children {
			if !validOpenCodeID(child.ID) || child.ParentID != parents[0] || seen[child.ID] {
				continue
			}
			seen[child.ID] = true
			status := map[string]string{"succeeded": "completed", "failed": "failed", "interrupted": "canceled"}[child.Outcome]
			if active[child.ID] != "" {
				status = "running"
			}
			// One at rest that the turn does not know is of an earlier turn or
			// has nothing left to ask.
			if !t.p.execution.providerAgents[child.ID] && status != "running" {
				continue
			}
			if err := t.takeIn(child, status); err != nil {
				return err
			}
			parents = append(parents, child.ID)
		}
	}
	return nil
}

func openCode2AgentTool(session string, part map[string]any) providerAgentUpdate {
	state := chatProviderObject(part, "state")
	status := chatProviderString(state, "status")
	switch status {
	case "completed":
		status = "done"
	case "error":
		status = "failed"
	}
	return providerAgentUpdate{id: session, toolID: chatProviderString(part, "id"), toolTitle: chatProviderString(part, "tool"), toolStatus: status, toolPayload: state}
}

// recover reads the turn back from the transcript after events were lost, and
// ends it if its run did. gone tells that no run can be under way, so a reply
// without the mark of its end is the last there will be.
func (t *openCode2Turn) recover(ctx context.Context, gone bool) (bool, error) {
	from := mcpFirst(t.outbound, t.previous)
	rows, found, err := openCode2Messages(ctx, t.conn.request, t.session, from)
	if err != nil {
		return false, err
	}
	if t.outbound == "" {
		if found {
			rows = rows[1:]
		}
		at := slices.IndexFunc(rows, func(row openCode2Message) bool { return row["type"] == "user" })
		if at < 0 || t.previous != "" && !found {
			return false, nil
		}
		rows = rows[at:]
		t.setOutbound(chatProviderString(rows[0], "id"))
		found = true
	}
	if !found {
		inbox, err := openCode2Data[[]struct{ ID string }](ctx, t.conn.request, http.MethodGet, t.path("/inbox"), nil)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(inbox, func(item struct{ ID string }) bool { return item.ID == t.outbound }) {
			if err := t.accepted(); err != nil {
				return false, err
			}
		}
		if gone {
			return false, nil
		}
		return false, t.rest(ctx)
	}
	if !t.delivered {
		if err := t.deliver(t.outbound); err != nil {
			return false, err
		}
	}
	outcome, finished := "", false
	var failure any
rows:
	for _, row := range rows[1:] {
		id := chatProviderString(row, "id")
		switch row["type"] {
		case "user":
			if _, direct := t.p.openCodeDirect[id]; !direct {
				if outcome != "" {
					break rows // Another client's turn.
				}
				continue
			}
			if err := t.pickup(id); err != nil {
				return false, err
			}
			outcome, finished = "", false
		case "synthetic":
			// The result of a sub-agent wakes the session.
			outcome, finished = "", false
		case "idle":
			outcome, failure = chatProviderString(row, "outcome"), row["error"]
		case "compaction":
			if row["reason"] == "auto" {
				detail := ""
				if row["error"] != nil {
					detail = openCode2Error(row["error"]).Error()
				}
				if err := t.p.autoCompact(cmp.Or(t.runningCompaction(), strings.Replace(id, "msg_", "evt_", 1)), chatProviderString(row, "status"), detail); err != nil {
					return false, err
				}
			}
		case "assistant":
			if err := t.replay(row); err != nil {
				return false, err
			}
			finished = chatProviderObject(row, "time")["completed"] != nil && row["finish"] != "tool-calls" && row["finish"] != "error"
			if row["error"] != nil {
				failure = row["error"]
			}
		}
	}
	active, err := t.conn.statuses(ctx)
	if err != nil {
		return false, err
	}
	t.running = active[t.session] != ""
	if gone && !t.running && outcome == "" && finished {
		outcome = "succeeded"
	}
	if outcome != "" && !t.running {
		settled, err := t.settle(ctx, outcome, failure)
		if settled || err != nil {
			return settled, err
		}
	}
	if gone {
		return false, nil
	}
	if outcome == "" && !t.running && t.stalled == nil {
		t.stalled = &openCode2Stall{}
	}
	return false, t.pendingInteractions(ctx)
}

// rest notes when nothing runs that would still get to the turn's message.
func (t *openCode2Turn) rest(ctx context.Context) error {
	active, err := t.conn.statuses(ctx)
	if err == nil && active[t.session] == "" && t.stalled == nil {
		t.stalled = &openCode2Stall{}
	}
	return err
}

// runningCompaction is the one the stream announced, whose ID a transcript may
// not repeat.
func (t *openCode2Turn) runningCompaction() string {
	if t.p.autoCompactStatus == "running" {
		return t.p.autoCompactID
	}
	return ""
}

// replay shows a reply of the transcript. Text still being written is empty in
// it and must not replace what the stream already brought.
func (t *openCode2Turn) replay(row openCode2Message) error {
	message := chatProviderString(row, "id")
	done := chatProviderObject(row, "time")["completed"] != nil
	if tokens := chatProviderObject(row, "tokens"); tokens != nil {
		if err := t.usage(tokens); err != nil {
			return err
		}
	}
	seen := map[string]int{}
	for _, part := range openCode2AssistantParts(t.session, row) {
		id, kind := chatProviderString(part, "id"), chatProviderString(part, "type")
		if kind != "tool" {
			seen[kind]++
			if key := message + ":" + kind + ":next"; done {
				// The stream may have counted some of them.
				t.blocks[key] = max(t.blocks[key], seen[kind])
			}
			if chatProviderString(part, "text") == "" {
				continue
			}
		} else {
			t.tools[t.session+":"+id] = part
			part = t.declinedPart(part)
		}
		raw, err := json.Marshal(part)
		if err != nil {
			return err
		}
		fingerprint := sha256.Sum256(raw)
		if t.recovered[id] == fingerprint {
			continue
		}
		t.recovered[id] = fingerprint
		if err := t.p.emitOpenCodePart(id, part); err != nil {
			return err
		}
	}
	return t.edited(chatProviderObject(row, "snapshot")["files"])
}

// compact shortens a session at rest and waits for the result, which the
// server reports only as an event.
func (conn openCodeConnection) compact(ctx context.Context, session string, model openCodeModelRef) error {
	current, err := conn.session(ctx, session)
	if err != nil {
		return err
	}
	path := "/api/session/" + session
	if current.Model == nil || *current.Model != model {
		if _, err := conn.request(ctx, http.MethodPost, path+"/model", map[string]any{"model": model}, nil); err != nil {
			return err
		}
	}
	streamCtx, stop := context.WithCancel(ctx)
	defer stop()
	stream, err := conn.request(streamCtx, http.MethodGet, "/api/event", nil, nil)
	if err != nil {
		return err
	}
	lost := errors.New("OpenCode disconnected before compaction completed")
	asked := false
	for raw, err := range openCodeEvents(streamCtx, stream, conn.request, "/api/event", func() error { return lost }) {
		if err != nil {
			return err
		}
		if !asked {
			// The greeting shows that the stream will carry the result. The
			// server can outlive this request, so stop its work with it.
			asked = true
			aborted := make(chan struct{})
			release := context.AfterFunc(ctx, func() {
				defer close(aborted)
				ctx, cancel := context.WithTimeout(context.Background(), openCode2ProbeTimeout)
				defer cancel()
				_ = conn.abort(ctx, session)
			})
			defer func() {
				if !release() {
					<-aborted
				}
			}()
			if _, err := conn.request(ctx, http.MethodPost, path+"/compact", map[string]any{}, nil); err != nil {
				return err
			}
			continue
		}
		var event struct {
			Type string
			Data map[string]any
		}
		if json.Unmarshal([]byte(raw), &event) != nil || event.Data["sessionID"] != session {
			continue
		}
		switch event.Type {
		case "session.compaction.ended":
			return nil
		case "session.compaction.failed", "session.execution.failed":
			return openCode2Error(event.Data["error"])
		case "session.execution.succeeded", "session.execution.interrupted":
			return errors.New("OpenCode compaction failed")
		}
	}
	return lost
}
