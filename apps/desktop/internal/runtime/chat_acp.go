package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	// acpStepLimit is how long a CLI may take to answer a request before the
	// message. Opening a session also starts its MCP servers.
	acpStepLimit = 2 * time.Minute

	// acpRefusalLimit is how long to wait for a CLI to refuse a message before
	// taking it as accepted. None confirms one, and a CLI stays silent while its
	// model's service has no capacity.
	acpRefusalLimit = time.Second

	// acpSignInNeeded is the error code of a CLI that nobody signed in to.
	acpSignInNeeded = -32000
)

// acpError is a request that the Provider refused.
type acpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	// Data says more about some errors, as text or in fields.
	Data json.RawMessage `json:"data"`
	// provider is the name of the CLI that refused, for the text of the error.
	provider string
}

func (e *acpError) Error() string { return e.provider + ": " + e.text() }

// text says what went wrong. The message of some errors is only the name of their
// kind, and the cause stands in the data.
func (e *acpError) text() string {
	var cause string
	if json.Unmarshal(e.Data, &cause) != nil {
		var fields struct{ Message string }
		_ = json.Unmarshal(e.Data, &fields)
		cause = fields.Message
	}
	// Technical details follow a blank line.
	cause, _, _ = strings.Cut(strings.TrimSpace(cause), "\n\n")
	switch {
	case cause == "" || strings.Contains(e.Message, cause):
		return e.Message
	case e.Message == "" || e.Message == "Internal error":
		return cause
	}
	return e.Message + ": " + cause
}

// acpMessage is one line of the Agent Client Protocol, which a CLI speaks
// over stdio: a request, a notification or a response.
type acpMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *acpError       `json:"error"`
}

// acpOption is a setting of a session, such as its model, with its choices.
type acpOption struct {
	ID           string `json:"id"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value string `json:"value"`
		Name  string `json:"name"`
	} `json:"options"`
}

// acpProcess is a Provider CLI that speaks the Agent Client Protocol and serves
// the session of one Chat. Antigravity and Grok Build share it.
type acpProcess struct {
	*lineProcess
	name    string      // What the user calls the CLI.
	session string      // Empty until it has one open.
	side    bool        // It serves a side chat, which has other tools.
	options []acpOption // The settings of the open session.
	// allowed holds the MCP tools that the user allowed until the process ends.
	allowed sync.Map
	lastID  int
	// updates receives what the CLI reports about a session while it answers a
	// call, which is otherwise dropped.
	updates func(sessionID string, update map[string]any)
	// keep, if set, sees what the CLI sends while it answers a call, and tells
	// whether it kept that for the turn that reads the process next.
	keep func(line []byte, message acpMessage) bool
}

// named gives a refusal the name of the CLI.
func (p *acpProcess) named(refused *acpError) *acpError {
	if refused != nil {
		refused.provider = p.name
	}
	return refused
}

// initialize agrees on the protocol. The CLI reads and writes files and runs
// commands itself, and may ask the user to fill in a form.
func (p *acpProcess) initialize(ctx context.Context) error {
	return p.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "hearth", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false, "elicitation": map[string]any{"form": map[string]any{}}},
	}, nil)
}

// configure gives a session one of its settings. A new choice of model changes
// the reasoning efforts it offers.
func (p *acpProcess) configure(ctx context.Context, option, value string) error {
	index := slices.IndexFunc(p.options, func(known acpOption) bool { return known.ID == option })
	if index < 0 {
		return fmt.Errorf("%s does not offer the setting %q", p.name, option)
	}
	known := p.options[index]
	if known.CurrentValue == value {
		return nil
	}
	if !slices.Contains(known.values(), value) {
		return fmt.Errorf("%s does not offer %q for the setting %q", p.name, value, option)
	}
	var changed struct {
		ConfigOptions []acpOption `json:"configOptions"`
	}
	if err := p.call(ctx, "session/set_config_option", map[string]string{"sessionId": p.session, "configId": option, "value": value}, &changed); err != nil {
		return err
	}
	p.options = changed.ConfigOptions
	return nil
}

func (o acpOption) values() []string {
	values := make([]string, len(o.Options))
	for i, choice := range o.Options {
		values[i] = choice.Value
	}
	return values
}

// option finds a setting of the open session. It is empty if there is none.
func (p *acpProcess) option(id string) acpOption {
	for _, option := range p.options {
		if option.ID == id {
			return option
		}
	}
	return acpOption{}
}

// request sends a request and returns its ID.
func (p *acpProcess) request(method string, params any) (string, error) {
	p.lastID++
	return strconv.Itoa(p.lastID), p.send(map[string]any{"jsonrpc": "2.0", "id": p.lastID, "method": method, "params": params})
}

// respond answers a request of the CLI's.
func (p *acpProcess) respond(id json.RawMessage, result any) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// refuse answers a request that Hearth does not serve, which would otherwise
// hold the CLI up.
func (p *acpProcess) refuse(id json.RawMessage) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "Method not found"}})
}

// call makes a request outside a turn and reads its answer into result.
func (p *acpProcess) call(ctx context.Context, method string, params, result any) error {
	id, err := p.request(method, params)
	if err != nil {
		return p.startFailure(err)
	}
	limit := time.NewTimer(acpStepLimit)
	defer limit.Stop()
	for {
		select {
		case line, open := <-p.lines:
			if !open {
				return p.startFailure(errors.New(p.name + " quit before it was ready"))
			}
			var message acpMessage
			if json.Unmarshal(line, &message) != nil {
				continue
			}
			message.Error = p.named(message.Error)
			switch {
			case message.Method != "" && p.keep != nil && p.keep(line, message):
			case message.Method != "" && message.ID != nil:
				if err := p.refuse(message.ID); err != nil {
					return err
				}
			case (message.Method == "session/update" || message.Method == "_x.ai/session/update") && p.updates != nil:
				var report struct {
					SessionID string         `json:"sessionId"`
					Update    map[string]any `json:"update"`
				}
				if err := json.Unmarshal(message.Params, &report); err != nil {
					return err
				}
				p.updates(report.SessionID, report.Update)
			case message.Method != "" || string(message.ID) != id:
			case message.Error != nil && message.Error.Code == acpSignInNeeded:
				return chatFailure{error: message.Error, reason: c.ChatFailureSignIn}
			case message.Error != nil:
				return message.Error
			case result != nil:
				return json.Unmarshal(message.Result, result)
			default:
				return nil
			}
		case <-limit.C:
			return errors.New(p.name + " did not become ready for the message")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *acpProcess) startFailure(err error) error {
	return chatFailure{error: p.ended(err), reason: c.ChatFailureProviderStart}
}

// acpTurn is what the turns of the CLIs that speak the protocol have in common.
type acpTurn struct {
	*chatProviderTurn
	acp *acpProcess
	// waiting holds how to cancel each request of the CLI's that has no answer.
	waiting sync.Map
}

// nextSteer takes the next message the user sent into the running turn, with its
// text first. It is nil if there is none, or if it cannot be sent, which the message
// then tells. fits, if given, refuses a text that the CLI cannot take.
func (t *acpTurn) nextSteer(ctx context.Context, fits func(text string) error) (*chatDirectInput, []map[string]string, error) {
	item, ok := t.service.nextDirect(t.execution)
	if !ok {
		return nil, nil, nil
	}
	parts, err := t.directMedia(ctx, item)
	if errors.Is(err, errChatDirectIndependent) {
		return nil, nil, err
	}
	var images []map[string]string
	if err == nil {
		images, err = piChatImages(parts)
	}
	text := chatDirectText(parts)
	if err == nil && fits != nil {
		err = fits(text)
	}
	if err != nil {
		return nil, nil, t.service.settleDirect(item, t.execution.logicalTurn, err, false)
	}
	if t.execution.stopped() {
		return nil, nil, nil
	}
	// The CLI gives it a turn of its own if the current one just ended.
	if err := t.service.markDirectSent(item, true); err != nil {
		return nil, nil, err
	}
	return &item, append([]map[string]string{{"type": "text", "text": text}}, images...), nil
}

// stop asks the CLI to abandon its turn and reports whether it came to rest,
// with the session ready for the next one.
func (t *acpTurn) stop(prompt string) bool {
	if t.acp.send(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": t.acp.session}}) != nil {
		return false
	}
	t.waiting.Range(func(id, _ any) bool {
		_ = t.answer(id.(string), nil)
		return true
	})
	deadline := time.After(piStopGrace)
	for {
		select {
		case line, open := <-t.acp.lines:
			if !open {
				return false
			}
			var message acpMessage
			if json.Unmarshal(line, &message) != nil {
				continue
			}
			if message.Method == "" && string(message.ID) == prompt {
				return message.Error == nil
			}
			if message.Method != "" && message.ID != nil {
				_ = t.acp.refuse(message.ID)
			}
		case <-deadline:
			return false
		}
	}
}

// ask shows a request of the CLI's and answers it with what respond makes of
// the user's decision, or with cancelled if the turn stops first.
func (t *acpTurn) ask(kind string, id json.RawMessage, payload map[string]any, cancelled any, respond func(decision string, answers map[string][]string) any) error {
	key := string(id)
	t.waiting.Store(key, cancelled)
	return t.request(kind, key, payload, func(_ context.Context, decision string, answers map[string][]string) error {
		if decision == "cancel" {
			return t.answer(key, nil)
		}
		return t.answer(key, respond(decision, answers))
	})
}

// answer responds to a request once. Without a result it cancels the request.
func (t *acpTurn) answer(id string, result any) error {
	cancelled, waiting := t.waiting.LoadAndDelete(id)
	if !waiting {
		return errors.New("Provider request is no longer active")
	}
	if result == nil {
		result = cancelled
	}
	return t.acp.respond(json.RawMessage(id), result)
}

// mcpToolServer is the MCP server in a name of the form mcp__server__tool. It
// is empty for another tool.
func mcpToolServer(tool string) string {
	qualified, _ := strings.CutPrefix(tool, "mcp__")
	server, _, found := strings.Cut(qualified, "__")
	if !found || qualified == tool {
		return ""
	}
	return server
}

// unprompted tells whether a tool is one of Hearth's own that needs no yes from
// the user: an agent tool, which Hearth itself checks, or one that only reads.
func (p *acpProcess) unprompted(server, tool string) bool {
	return server == p.launch.agentServer || slices.Contains(p.launch.acpOwn, server) &&
		hearthToolReads(strings.TrimPrefix(tool, "mcp__"+server+"__"))
}

// hearthToolReads tells whether that tool of Hearth's only reads, so that it runs
// without asking the user.
func hearthToolReads(name string) bool {
	return slices.Contains([]string{"read_thread", "list_agents", "browser_tabs", "browser_observe"}, name)
}

// startACPReader launches a CLI that answers questions about its models and
// sessions and serves no Chat. finish ends it and waits for its exit.
func startACPReader(parent context.Context, name, binary string, args []string, options providers.ProbeCommandOptions) (process *acpProcess, finish func(), err error) {
	ctx, cancel := context.WithCancel(parent)
	cmd, input, output, err := startCatalogCommand(ctx, binary, args, options)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	process = &acpProcess{name: name, lineProcess: &lineProcess{cmd: cmd, in: input, lines: make(chan []byte), exited: make(chan struct{}), errors: &providers.OutputTail{}}}
	go func() {
		defer close(process.lines)
		defer close(process.exited)
		defer func() { _ = cmd.Wait() }()
		for output.Scan() {
			select {
			case process.lines <- append([]byte(nil), output.Bytes()...):
			case <-ctx.Done():
				return
			}
		}
	}()
	return process, func() {
		defer cancel()
		// It writes a session until it exits, which it does without input.
		_ = input.Close()
		grace := time.After(3 * time.Second)
		for open := true; open; {
			select {
			case _, open = <-process.lines:
			case <-grace:
				cancel()
				grace = nil
			}
		}
	}, nil
}

// acpServer describes an MCP server of Hearth's for a session.
func acpServer(name, address string, headers map[string]string) map[string]any {
	list := []map[string]string{}
	for name, value := range headers {
		list = append(list, map[string]string{"name": name, "value": value})
	}
	return map[string]any{"type": "http", "name": name, "url": address, "headers": list}
}

// unifiedDiff describes the change from one text to another as a single hunk. The
// texts begin at the lines oldLine and newLine of the file.
func unifiedDiff(before, after string, oldLine, newLine int) string {
	if before == after {
		return ""
	}
	lines := func(text string) []string {
		if text == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	old, new := lines(before), lines(after)
	start := 0
	for start < len(old) && start < len(new) && old[start] == new[start] {
		start++
	}
	oldEnd, newEnd := len(old), len(new)
	for oldEnd > start && newEnd > start && old[oldEnd-1] == new[newEnd-1] {
		oldEnd--
		newEnd--
	}
	const context = 3 // Unchanged lines shown around the change.
	from, tail := max(0, start-context), min(context, len(old)-oldEnd)
	first := func(line, count int) int { // An empty side starts at the line before.
		if count == 0 {
			line--
		}
		return line + from
	}
	oldCount, newCount := oldEnd+tail-from, newEnd+tail-from
	var diff strings.Builder
	fmt.Fprintf(&diff, "@@ -%d,%d +%d,%d @@\n", first(oldLine, oldCount), oldCount, first(newLine, newCount), newCount)
	write := func(mark string, lines []string) {
		for _, line := range lines {
			diff.WriteString(mark + line + "\n")
		}
	}
	write(" ", old[from:start])
	write("-", old[start:oldEnd])
	write("+", new[start:newEnd])
	write(" ", old[oldEnd:oldEnd+tail])
	return diff.String()
}

// models lists the models of the open session. effort names its option for the
// reasoning effort, which offers those of the chosen model.
func (p *acpProcess) models(ctx context.Context, effort string) ([]c.ProviderModel, error) {
	models := []c.ProviderModel{}
	offered := p.option("model")
	for _, choice := range offered.Options {
		if err := p.configure(ctx, "model", choice.Value); err != nil {
			return models, err
		}
		efforts, images := p.option(effort), true
		reasoning := len(efforts.Options) > 0
		models = append(models, c.ProviderModel{
			ID: choice.Value, Name: choice.Name, IsDefault: choice.Value == offered.CurrentValue, SupportsImages: &images,
			Reasoning: &reasoning, ReasoningEfforts: efforts.values(), DefaultReasoningEffort: efforts.CurrentValue,
			ServiceTiers: []string{}, Availability: "available",
		})
	}
	if len(models) == 0 {
		return models, errors.New(p.name + " did not report any models")
	}
	return models, nil
}
