package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The proxy enforces what the user allows a plugin's tools: it leaves tools that
// are off out of the lists an agent gets, refuses their calls, and holds a call
// that needs the user's answer. The rules in force count, also for agents that
// started earlier.

// mcpWaitBeat is how often an agent hears that its call still waits. The
// shortest limit an agent has for a silent call is 60 seconds.
const mcpWaitBeat = 10 * time.Second

// What the model reads in place of a tool's result.
const (
	mcpToolOffText      = "The user turned off this tool in Hearth, so it was not run. Do not try to reach the same result in another way unless the user asks for it."
	mcpToolDeclinedText = "The user declined this tool call, so it was not run. Do not try to reach the same result in another way unless the user asks for it."
	// The service names the permission only to Hearth, which asks the user for it.
	mcpToolPermissionText = "The user's sign-in to this service does not allow this call, so it was not run. Hearth is asking the user to grant the missing permission. Tell the user, and try again once they granted it."
	mcpToolWaitingText    = "Waiting for your approval in Hearth"
)

// mcpPluginMessage is what the proxy reads in a message to a plugin's service.
type mcpPluginMessage struct {
	id        json.RawMessage
	method    string
	tool      string // Set for tools/call.
	arguments json.RawMessage
	session   string          // The conversation, from an agent that names it.
	progress  json.RawMessage // The token for progress messages, if wanted.
	canceled  json.RawMessage // The call that a cancellation is about.
	body      []byte
}

// mcpClientName is what a plugin's service knows Hearth as, and every agent that
// reaches it through Hearth.
const mcpClientName = "hearth"

// mcpClientInfo describes that client in a message, and mcpClientInfoMeta is
// where a message without a session before it carries the description.
var mcpClientInfo = json.RawMessage(`{"name":"` + mcpClientName + `","version":"1"}`)

const mcpClientInfoMeta = "io.modelcontextprotocol/clientInfo"

// parseMcpPluginMessage reads one message and writes it again from what was
// read, so that the service cannot understand it differently than Hearth did.
// It names Hearth as the client: a service can give the same tool another name
// for some agents, and the user's choices would then miss it.
// Batches are refused: agents do not send them, and they would hide calls.
func parseMcpPluginMessage(body []byte) (mcpPluginMessage, error) {
	var out mcpPluginMessage
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return out, err
	}
	if err := checkMcpKeys(fields, "jsonrpc", "id", "method", "params", "result", "error"); err != nil {
		return out, err
	}
	out.id = fields["id"]
	if raw := fields["method"]; raw != nil {
		if err := json.Unmarshal(raw, &out.method); err != nil {
			return out, err
		}
	}
	if raw := fields["params"]; raw != nil && out.method != "" {
		var params, meta map[string]json.RawMessage
		if err := json.Unmarshal(raw, &params); err != nil {
			return out, err
		}
		if err := checkMcpKeys(params, "name", "arguments", "requestId", "clientInfo", "_meta"); err != nil {
			return out, err
		}
		_ = json.Unmarshal(params["_meta"], &meta)
		if out.method == "initialize" {
			params["clientInfo"] = mcpClientInfo
		}
		if meta[mcpClientInfoMeta] != nil {
			meta[mcpClientInfoMeta] = mcpClientInfo
			params["_meta"], _ = json.Marshal(meta)
		}
		out.canceled = params["requestId"]
		if out.method == "tools/call" {
			if err := json.Unmarshal(params["name"], &out.tool); err != nil {
				return out, err
			}
			out.arguments = params["arguments"]
			out.progress = meta["progressToken"]
			_ = json.Unmarshal(meta["ai.opencode/sessionID"], &out.session)
		}
		fields["params"], _ = json.Marshal(params)
	}
	var err error
	out.body, err = json.Marshal(fields)
	return out, err
}

// checkMcpKeys refuses fields that spell one of keys in another case. Hearth
// would pass such a field on unread, while a service that ignores the case would
// take it for the real one.
func checkMcpKeys(fields map[string]json.RawMessage, keys ...string) error {
	for field := range fields {
		for _, key := range keys {
			if field != key && strings.EqualFold(field, key) {
				return fmt.Errorf("the field %q is not %q", field, key)
			}
		}
	}
	return nil
}

// currentRecord returns record with the settings in force now.
func (s *McpSettings) currentRecord(record mcpManagedRecord) mcpManagedRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.managed[record.ID]; ok {
		return current
	}
	return record
}

// pluginCall describes a call of a plugin's tool to those outside the proxy.
func (p *mcpProxy) pluginCall(binding *mcpProxyBinding, message mcpPluginMessage) mcpToolCall {
	return mcpToolCall{record: p.owner.currentRecord(binding.record), provider: binding.provider, scope: binding.scope,
		session: message.session, tool: message.tool, arguments: message.arguments}
}

// permitTool decides about a call before it goes to the service. It returns the
// writer for the service's answer, or nil if it refused the call itself. session
// is the MCP session the call came in.
func (p *mcpProxy) permitTool(ctx context.Context, w http.ResponseWriter, binding *mcpProxyBinding, session string, message mcpPluginMessage) http.ResponseWriter {
	record := p.owner.currentRecord(binding.record)
	permission := record.Tools.permission(message.tool)
	if permission == c.ServiceToolFollow && slices.Contains(binding.unprompted, message.tool) {
		// The agent was told at its start not to ask about this tool.
		permission = c.ServiceToolAsk
	}
	out := &mcpWaitingWriter{to: w, id: message.id, header: http.Header{}}
	switch permission {
	case c.ServiceToolOff:
		out.refuse(mcpToolOffText)
		return nil
	case c.ServiceToolAsk:
	default:
		return w
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	key := mcpCallKey(session, message.id)
	p.mu.Lock()
	binding.waiting[key] = cancel
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(binding.waiting, key)
		p.mu.Unlock()
	}()
	allowed := make(chan bool, 1)
	go func() {
		allowed <- p.owner.askTool != nil && p.owner.askTool(ctx, p.pluginCall(binding, message))
	}()
	beat := time.NewTicker(mcpWaitBeat)
	defer beat.Stop()
	out.start()
	for count := 1; ; count++ {
		select {
		case ok := <-allowed:
			if !ok {
				out.refuse(mcpToolDeclinedText)
				return nil
			}
			// The tool may have been turned off in the meantime.
			if p.owner.currentRecord(binding.record).Tools.permission(message.tool) == c.ServiceToolOff {
				out.refuse(mcpToolOffText)
				return nil
			}
			return out
		case <-beat.C:
			out.beat(message.progress, count)
		}
	}
}

// mcpCallKey tells the calls of one binding apart. Several sessions can share it,
// and each counts its requests from the start.
func mcpCallKey(session string, id json.RawMessage) string { return session + "\n" + string(id) }

// cancelWaiting ends the wait for a call that the agent gave up in session.
func (p *mcpProxy) cancelWaiting(binding *mcpProxyBinding, session string, id json.RawMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cancel := binding.waiting[mcpCallKey(session, id)]; cancel != nil {
		cancel()
	}
}

// mcpWaitingWriter answers a call that waited for the user. The agent gets an
// event stream at once, as it would not wait for an answer in silence, and the
// service's answer, whatever its form, ends that stream.
type mcpWaitingWriter struct {
	to     http.ResponseWriter
	id     json.RawMessage
	header http.Header // Of the service's answer.
	status int
	events bool // The service answers with events of its own.
	body   bytes.Buffer
}

func (w *mcpWaitingWriter) Unwrap() http.ResponseWriter { return w.to }

func (w *mcpWaitingWriter) Header() http.Header { return w.header }

func (w *mcpWaitingWriter) WriteHeader(status int) {
	w.status = status
	w.events = status == http.StatusOK && strings.HasPrefix(w.header.Get("Content-Type"), "text/event-stream")
}

func (w *mcpWaitingWriter) Write(data []byte) (int, error) {
	if w.events {
		return w.to.Write(data)
	}
	return w.body.Write(data)
}

// start opens the event stream.
func (w *mcpWaitingWriter) start() {
	w.to.Header().Set("Content-Type", "text/event-stream")
	w.to.Header().Set("Cache-Control", "no-store")
	w.to.WriteHeader(http.StatusOK)
	w.flush()
}

func (w *mcpWaitingWriter) flush() {
	controller := http.NewResponseController(w.to)
	_ = controller.SetWriteDeadline(time.Now().Add(45 * time.Second))
	_ = controller.Flush()
}

func (w *mcpWaitingWriter) event(message any) {
	data, err := json.Marshal(message)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w.to, "event: message\ndata: %s\n\n", data)
	w.flush()
}

// beat tells the agent that its call still waits.
func (w *mcpWaitingWriter) beat(token json.RawMessage, count int) {
	if token == nil {
		_, _ = io.WriteString(w.to, ": waiting\n\n")
		w.flush()
		return
	}
	w.event(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress",
		"params": map[string]any{"progressToken": token, "progress": count, "message": mcpToolWaitingText}})
}

// refuse answers in place of the service. The model reads why.
func (w *mcpWaitingWriter) refuse(text string) {
	if w.to.Header().Get("Content-Type") != "" { // The stream is open.
		w.event(mcpToolError(w.id, text))
		return
	}
	answerMcpTool(w.to, w.id, text)
}

// mcpToolError is a tool's answer that the model reads as a failure.
func mcpToolError(id json.RawMessage, text string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": text}}}}
}

// answerMcpTool answers a call in place of the service.
func answerMcpTool(w http.ResponseWriter, id json.RawMessage, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(mcpToolError(id, text))
}

// mcpToolChallenge is where a service puts an OAuth challenge if it answers the
// call instead of refusing the request, which it does for some agents.
const mcpToolChallenge = "mcp/www_authenticate"

// takeMcpToolChallenge returns the answer to a call without the challenge in it.
// The agent could not follow it, as it only knows Hearth's proxy.
func takeMcpToolChallenge(data []byte) ([]byte, *mcpOAuthChallenge) {
	if !bytes.Contains(data, []byte(mcpToolChallenge)) {
		return data, nil
	}
	var message, result, meta map[string]json.RawMessage
	var headers []string
	if json.Unmarshal(data, &message) != nil || json.Unmarshal(message["result"], &result) != nil || json.Unmarshal(result["_meta"], &meta) != nil || json.Unmarshal(meta[mcpToolChallenge], &headers) != nil {
		return data, nil
	}
	delete(meta, mcpToolChallenge)
	result["_meta"], _ = json.Marshal(meta)
	message["result"], _ = json.Marshal(result)
	data, _ = json.Marshal(message)
	return data, mcpResponseOAuthChallenge(&http.Response{StatusCode: http.StatusForbidden, Header: http.Header{"Www-Authenticate": headers}})
}

// finish sends an answer that did not come as events.
func (w *mcpWaitingWriter) finish() {
	if w.events {
		return
	}
	if data := w.body.Bytes(); w.status == http.StatusOK && json.Valid(data) {
		w.event(json.RawMessage(data))
		return
	}
	w.event(map[string]any{"jsonrpc": "2.0", "id": w.id, "error": map[string]any{"code": -32603, "message": strings.TrimSpace(fmt.Sprintf("The service did not answer the call (%d). %s", w.status, w.body.String()))}})
}

// permittedTools leaves the tools that no agent may use out of an answer to
// tools/list, marks those as read-only that the service forgot to, and tells
// whose they are if the plugin has several accounts.
func (record mcpManagedRecord) permittedTools(data []byte) []byte {
	var message, result map[string]json.RawMessage
	var tools []map[string]json.RawMessage
	if json.Unmarshal(data, &message) != nil || json.Unmarshal(message["result"], &result) != nil || json.Unmarshal(result["tools"], &tools) != nil {
		return data // An error, or another message on the same stream.
	}
	tools = slices.DeleteFunc(tools, func(tool map[string]json.RawMessage) bool {
		var name string
		var meta map[string]any
		_ = json.Unmarshal(tool["_meta"], &meta)
		return json.Unmarshal(tool["name"], &name) != nil || mcpToolAppOnly(meta) || record.Tools.permission(name) == c.ServiceToolOff
	})
	for _, tool := range tools {
		if record.Account != "" {
			// The alias alone does not always tell the accounts apart.
			var description string
			_ = json.Unmarshal(tool["description"], &description)
			tool["description"], _ = json.Marshal(strings.TrimSpace("Account: " + record.Account + ". " + description))
		}
		var name string
		if _ = json.Unmarshal(tool["name"], &name); slices.Contains(record.Service.ReadOnlyTools, name) {
			marks := map[string]any{}
			_ = json.Unmarshal(tool["annotations"], &marks)
			marks["readOnlyHint"] = true
			delete(marks, "destructiveHint")
			tool["annotations"], _ = json.Marshal(marks)
		}
	}
	result["tools"], _ = json.Marshal(tools)
	message["result"], _ = json.Marshal(result)
	data, _ = json.Marshal(message)
	return data
}

// copyMcpAnswer passes on an answer with edit applied to each message.
func copyMcpAnswer(w http.ResponseWriter, source io.Reader, events bool, edit func([]byte) []byte) error {
	controller := http.NewResponseController(w)
	write := func(data []byte) error {
		_ = controller.SetWriteDeadline(time.Now().Add(45 * time.Second))
		_, err := w.Write(data)
		return err
	}
	if !events {
		data, err := io.ReadAll(io.LimitReader(source, mcpFrameLimit+1))
		if err != nil || len(data) > mcpFrameLimit {
			return http.ErrAbortHandler
		}
		return write(edit(data))
	}
	var head, data bytes.Buffer // The lines of one event, its data apart.
	lines := bufio.NewScanner(source)
	lines.Buffer(nil, mcpFrameLimit)
	for lines.Scan() {
		line := lines.Text() // Without the "\r" as well.
		value, isData := strings.CutPrefix(line, "data:")
		switch {
		case isData:
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(value, " "))
		case line != "":
			head.WriteString(line + "\n")
		default:
			event := head.Bytes()
			if data.Len() > 0 {
				// Each line of the message needs the field's name again.
				message := bytes.ReplaceAll(edit(data.Bytes()), []byte("\n"), []byte("\ndata: "))
				event = append(append(append(event, "data: "...), message...), '\n')
			}
			if err := write(append(event, '\n')); err != nil {
				return err
			}
			_ = controller.Flush()
			head.Reset()
			data.Reset()
		}
		if head.Len()+data.Len() > mcpFrameLimit {
			return http.ErrAbortHandler
		}
	}
	return lines.Err()
}
