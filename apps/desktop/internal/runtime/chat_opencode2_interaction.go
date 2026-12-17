package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// openCode2Session names the owner of a request. A form that an MCP server
// opens belongs to no session, which the server spells "global".
const openCode2GlobalSession = "global"

// interaction shows a request the server waits on. Its session is the Chat's,
// one of a sub-agent, or none for a form of an MCP server.
func (t *openCode2Turn) interaction(ctx context.Context, kind string, props map[string]any) error {
	id, session := chatProviderString(props, "id"), chatProviderString(props, "sessionID")
	if !validOpenCodeID(id) || !validOpenCodeID(session) {
		return nil
	}
	if kind == "form" {
		return t.form(id, session, props)
	}
	path := "/api/session/" + session + "/permission/" + id + "/reply"
	if t.p.thread.AutoAcceptPermissions {
		// Match the per-turn preference without granting future requests.
		if _, err := t.conn.request(ctx, http.MethodPost, path, map[string]string{"decision": "once"}, nil); err == nil {
			return nil
		}
	}
	source := chatProviderObject(props, "source")
	t.asked[id] = chatProviderString(source, "id")
	payload := openCodeApprovalPayload(map[string]any{
		"tool":       map[string]any{"callID": source["id"]},
		"permission": props["action"],
		"patterns":   props["resources"],
		"always":     props["save"],
		"metadata":   props["metadata"],
	})
	if message := chatProviderString(props, "message"); message != "" && payload["message"] == nil {
		payload["message"] = message
	}
	if payload["alwaysPatterns"] == "" {
		// There is nothing the server would remember.
		payload["availableDecisions"] = []string{"accept", "decline"}
	}
	return t.p.request("provider.approval", id, payload, t.retryable(id, func(call context.Context, decision string, _ map[string][]string) error {
		reply := map[string]string{"accept": "once", "acceptAlways": "always", "decline": "reject"}[decision]
		if reply == "" {
			return errors.New("unsupported OpenCode approval decision")
		}
		_, err := t.connection().request(call, http.MethodPost, path, map[string]string{"decision": reply}, nil)
		return err
	}))
}

// retryable keeps a request open when its answer did not get through, as the
// server still waits. An answer whose response was lost may have arrived: then
// the server tells that it is settled, or no longer lists or knows the request.
func (t *openCode2Turn) retryable(id string, send chatProviderReply) chatProviderReply {
	var reply chatProviderReply
	reply = func(call context.Context, decision string, answers map[string][]string) error {
		err := send(call, decision, answers)
		if err == nil {
			return nil
		}
		t.p.mu.Lock()
		outcome, ended := t.answered[id]
		t.p.replies[t.p.requestIDs[id]] = reply
		t.p.mu.Unlock()
		// The server refuses a second answer to a form as a conflict.
		var status openCodeHTTPError
		if outcome != nil {
			return errors.Join(err, t.p.resolveRequest(id, outcome))
		}
		if ended || openCodeNotFound(err) || errors.As(err, &status) && status == http.StatusConflict {
			return errors.Join(err, t.p.expire(id))
		}
		return err
	}
	return reply
}

// closeRequest ends a request the server has an outcome for. A reply still
// under way finds the outcome here.
func (t *openCode2Turn) closeRequest(id string, outcome any) error {
	t.p.mu.Lock()
	t.answered[id] = outcome
	t.p.mu.Unlock()
	return t.p.resolveRequest(id, outcome)
}

func (t *openCode2Turn) form(id, session string, props map[string]any) error {
	metadata := chatProviderObject(props, "metadata")
	tool := chatProviderString(chatProviderObject(metadata, "tool"), "id")
	if session == openCode2GlobalSession && !t.ownsElicitation(chatProviderString(metadata, "server")) {
		return nil
	}
	var all []map[string]any
	fields := make([]map[string]any, 0, 1)
	for _, raw := range historyRows(props["fields"]) {
		field := accountObject(raw)
		if chatProviderString(field, "key") == "" {
			continue
		}
		all = append(all, field)
		if field["hidden"] != true {
			fields = append(fields, field)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	questions := openCode2Questions(fields, metadata["kind"] == "question", chatProviderString(metadata, "message"))
	t.asked[id], t.forms[id] = tool, fields
	path := "/api/session/" + session + "/form/" + id
	reply := func(call context.Context, decision string, answers map[string][]string) error {
		if decision == "decline" {
			_, err := t.connection().request(call, http.MethodDelete, path, nil, nil)
			return err
		}
		answer, err := openCode2Answer(all, answers)
		if err == nil {
			_, err = t.connection().request(call, http.MethodPost, path+"/reply", map[string]any{"answer": answer}, nil)
		}
		return err
	}
	return t.p.request("provider.question", id, map[string]any{"itemId": tool, "canDecline": true, "questions": questions}, t.retryable(id, reply))
}

// ownsElicitation tells whether this turn's tool call made an MCP server open a
// form. The form names only the server, and so does a call of one of its tools.
// Code the model runs can call any server, so a form that could be its own is
// shown: an answer in another Chat withdraws it here, while a form nobody shows
// never ends. Otherwise the turn must be the only one the server has.
func (t *openCode2Turn) ownsElicitation(server string) bool {
	if server == "" {
		return false
	}
	running := false
	for _, part := range t.tools {
		if state := chatProviderObject(part, "state"); state["status"] == "running" {
			running = true
			if tool := chatProviderString(part, "tool"); tool == "execute" || strings.HasPrefix(tool, openCode2ToolNamespace(server)+"_") {
				return true
			}
		}
	}
	if !running {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), openCode2ProbeTimeout)
	defer cancel()
	active, err := t.conn.statuses(ctx)
	if err != nil {
		return true
	}
	for id := range active {
		if id != t.session && !t.p.execution.providerAgents[id] {
			return false
		}
	}
	return true
}

// openCode2ToolNamespace is how the server spells an MCP server's name in front
// of its tools.
func openCode2ToolNamespace(server string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, server)
}

// openCode2Questions shows the fields of a form as questions. A tool's question
// has to be answered; a form says itself which fields do.
func openCode2Questions(fields []map[string]any, asked bool, message string) []any {
	questions := make([]any, 0, len(fields))
	for i, field := range fields {
		title, description := chatProviderString(field, "title"), chatProviderString(field, "description")
		question := map[string]any{"id": field["key"], "question": cmp.Or(description, title, chatProviderString(field, "key"))}
		if description != "" && title != "" {
			question["header"] = title
		}
		if !asked {
			// A field other answers decide about may not apply at all.
			question["required"] = field["required"] == true && len(historyRows(field["when"])) == 0
		}
		confirm := []any{map[string]any{"value": "true", "label": "confirm"}, map[string]any{"value": "false", "label": "decline"}}
		switch field["type"] {
		case "external":
			question["question"] = strings.TrimSpace(fmt.Sprint(question["question"], "\n", field["url"]))
			if title == "" && description == "" {
				question["question"] = field["url"]
			}
			question["options"], question["custom"], question["required"] = confirm[:1], false, true
		case "boolean":
			question["options"], question["custom"] = confirm, false
		case "multiselect":
			question["multiple"] = true
			question["options"], question["custom"] = field["options"], field["custom"] == true
		default:
			if options := historyRows(field["options"]); len(options) > 0 {
				question["options"], question["custom"] = options, field["custom"] == true
				break
			}
			if text := openCode2FieldText(field["default"]); text != "" {
				question["prefill"] = text
			}
			if placeholder := chatProviderString(field, "placeholder"); placeholder != "" {
				question["placeholder"] = placeholder
			}
		}
		if i == 0 && message != "" && message != question["question"] {
			question["question"] = message + "\n\n" + fmt.Sprint(question["question"])
		}
		questions = append(questions, question)
	}
	return questions
}

func openCode2FieldText(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(value)
	}
	return ""
}

// openCode2Answer gives each answer the type its field has. A hidden field is
// answered with its default, which conditions of other fields can refer to.
func openCode2Answer(fields []map[string]any, answers map[string][]string) (map[string]any, error) {
	result := map[string]any{}
	for _, field := range fields {
		key := chatProviderString(field, "key")
		if field["hidden"] == true {
			if field["default"] != nil && openCode2FieldApplies(field, result) {
				result[key] = field["default"]
			}
			continue
		}
		given := answers[key]
		if len(given) == 0 || !openCode2FieldApplies(field, result) {
			continue
		}
		switch field["type"] {
		case "multiselect":
			result[key] = given
		case "boolean", "external":
			result[key] = given[0] == "true"
		case "number", "integer":
			text := strings.TrimSpace(given[0])
			if text == "" {
				continue
			}
			name := mcpFirst(chatProviderString(field, "title"), key)
			if field["type"] == "integer" {
				value, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("%s must be a whole number", name)
				}
				result[key] = value
				continue
			}
			value, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be a number", name)
			}
			result[key] = value
		default:
			if given[0] != "" {
				result[key] = given[0]
			}
		}
	}
	return result, nil
}

// openCode2FieldApplies checks a field's conditions against the answers before
// it. The server refuses an answer to a field that does not apply.
func openCode2FieldApplies(field map[string]any, answers map[string]any) bool {
	for _, raw := range historyRows(field["when"]) {
		condition := accountObject(raw)
		answer, ok := answers[chatProviderString(condition, "key")]
		if !ok {
			return false
		}
		want := fmt.Sprint(condition["value"])
		equal := fmt.Sprint(answer) == want
		switch selected := answer.(type) {
		case []string:
			equal = slices.Contains(selected, want)
		case []any: // The default of a hidden field.
			equal = slices.Contains(selected, condition["value"])
		}
		if equal != (condition["op"] == "eq") {
			return false
		}
	}
	return true
}

// resolved handles a reply or a withdrawal, by this Chat or another client.
func (t *openCode2Turn) resolved(kind string, props map[string]any) error {
	id := mcpFirst(chatProviderString(props, "requestID"), chatProviderString(props, "id"))
	call, known := t.asked[id]
	if !known {
		return nil
	}
	switch kind {
	case "permission.replied":
		decision := map[string]string{"once": "accept", "always": "acceptAlways", "reject": "decline"}[chatProviderString(props, "reply")]
		if decision == "decline" {
			t.declined[call], t.refused[chatProviderString(props, "sessionID")] = true, true
		}
		return t.closeRequest(id, decision)
	case "form.cancelled":
		t.declined[call], t.refused[chatProviderString(props, "sessionID")] = true, true
		return t.closeRequest(id, "decline")
	}
	answer := chatProviderObject(props, "answer")
	ordered := make([][]string, 0, len(t.forms[id]))
	for _, field := range t.forms[id] {
		values := []string{}
		switch value := answer[chatProviderString(field, "key")].(type) {
		case nil:
		case []any:
			for _, item := range value {
				values = append(values, fmt.Sprint(item))
			}
		default:
			values = append(values, openCode2FieldText(value))
		}
		ordered = append(ordered, values)
	}
	return t.closeRequest(id, ordered)
}

// pendingInteractions shows what still waits for the user after the event
// stream was lost, and withdraws what no longer does.
func (t *openCode2Turn) pendingInteractions(ctx context.Context) error {
	if err := t.findAgents(ctx); err != nil {
		return err
	}
	live := map[string]bool{}
	sessions := []string{t.session}
	for id := range t.p.execution.providerAgents {
		sessions = append(sessions, id)
	}
	for _, kind := range []string{"permission", "form"} {
		for _, session := range sessions {
			rows, err := openCode2Data[[]map[string]any](ctx, t.conn.request, http.MethodGet, "/api/session/"+session+"/"+kind, nil)
			if openCodeNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			for _, row := range rows {
				live[chatProviderString(row, "id")] = true
				if err := t.interaction(ctx, kind, row); err != nil {
					return err
				}
			}
		}
	}
	// Forms without a session are listed only by directory.
	rows, err := openCode2Data[[]map[string]any](ctx, t.conn.request, http.MethodGet, "/api/form", nil)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row["sessionID"] == openCode2GlobalSession {
			live[chatProviderString(row, "id")] = true
			if err := t.interaction(ctx, "form", row); err != nil {
				return err
			}
		}
	}
	t.p.mu.Lock()
	var expired []string
	for providerID, id := range t.p.requestIDs {
		if live[providerID] {
			continue
		}
		if t.p.replies[id] != nil {
			expired = append(expired, providerID)
		} else if _, ok := t.answered[providerID]; !ok {
			// A reply still under way must not open the request again.
			t.answered[providerID] = nil
		}
	}
	t.p.mu.Unlock()
	for _, id := range expired {
		if err := t.p.expire(id); err != nil {
			return err
		}
	}
	return nil
}
