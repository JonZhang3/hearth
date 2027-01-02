package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// openCode2Message is one entry of a 2.x transcript. Besides the messages of
// both sides it records compactions, and an idle entry where a run ended.
type openCode2Message = map[string]any

// openCode2Messages reads a session's transcript, oldest first. A non-empty
// from stops the read at that message, which is then the first one returned.
// found tells whether the transcript has it.
func openCode2Messages(ctx context.Context, request openCodeRequest, session, from string) (rows []openCode2Message, found bool, err error) {
	return openCode2MessagesUntil(ctx, request, session, func(row openCode2Message) bool { return from != "" && row["id"] == from })
}

// openCode2MessagesUntil reads a transcript from its end back to the message where stop,
// which gets each once, tells to end. The rows are oldest first.
func openCode2MessagesUntil(ctx context.Context, request openCodeRequest, session string, stop func(openCode2Message) bool) (rows []openCode2Message, found bool, err error) {
	if !validOpenCodeID(session) {
		return nil, false, errors.New("Invalid OpenCode session identity")
	}
	query := url.Values{"limit": {"100"}, "order": {"desc"}}
	seen := map[string]bool{}
	for {
		var page struct {
			Data   []openCode2Message
			Cursor struct{ Next string }
		}
		if _, err := request(ctx, http.MethodGet, "/api/session/"+session+"/message?"+query.Encode(), nil, &page); err != nil {
			return nil, false, err
		}
		for _, row := range page.Data {
			rows = append(rows, row)
			if stop(row) {
				slices.Reverse(rows)
				return rows, true, nil
			}
		}
		if len(rows) > maxHistoryItems {
			return nil, false, errors.New("OpenCode transcript exceeds the import size limit")
		}
		next := page.Cursor.Next
		if next == "" || len(page.Data) == 0 {
			slices.Reverse(rows)
			return rows, false, nil
		}
		if seen[next] {
			return nil, false, errors.New("Invalid or oversized OpenCode history pagination.")
		}
		seen[next] = true
		query = url.Values{"limit": {"100"}, "cursor": {next}}
	}
}

// openCode2Failure gives a 2.x error the shape 1.x has, which names its kind
// apart from what the Provider said.
func openCode2Failure(value any) map[string]any {
	failure := accountObject(value)
	if failure == nil {
		return nil
	}
	message := chatProviderString(failure, "message")
	name := ""
	switch kind := chatProviderString(failure, "type"); kind {
	case "aborted":
		name = "MessageAbortedError"
	case "provider.auth":
		name = "ProviderAuthError"
	case "provider.free-limit":
		message = "Free usage limit reached"
	default:
		if message == "" {
			name = kind
		}
	}
	data := map[string]any{"message": message}
	if status, ok := failure["status"]; ok {
		data["statusCode"] = status
	}
	return map[string]any{"name": name, "data": data}
}

// openCode2ToolPart gives a 2.x tool call the shape of a 1.x part, keeping the
// name and input the model used.
func openCode2ToolPart(session, message string, call map[string]any) map[string]any {
	id := chatProviderString(call, "id")
	state := maps.Clone(chatProviderObject(call, "state"))
	if state == nil {
		state = map[string]any{}
	}
	switch state["status"] {
	case "streaming":
		state["status"] = "pending"
	case "error":
		failure := accountObject(state["error"])
		state["error"] = chatProviderString(failure, "message")
		if failure["type"] == "aborted" {
			state["status"] = "interrupted"
		}
	}
	if _, ok := state["input"].(map[string]any); !ok {
		// Arguments still arriving are text that does not parse yet.
		state["input"] = map[string]any{}
	}
	var output []string
	var attachments []any
	for _, raw := range historyRows(state["content"]) {
		switch block := accountObject(raw); block["type"] {
		case "text":
			output = append(output, chatProviderString(block, "text"))
		case "file":
			attachments = append(attachments, map[string]any{"url": block["uri"], "mime": block["mime"], "filename": block["name"]})
		}
	}
	delete(state, "content")
	if len(output) > 0 {
		state["output"] = strings.Join(output, "\n")
	}
	if len(attachments) > 0 {
		state["attachments"] = attachments
	}
	return map[string]any{"type": "tool", "id": id, "callID": id, "tool": call["name"], "sessionID": session, "messageID": message, "state": state}
}

// openCode2TextID names a block of a reply. The stream counts the blocks of
// each kind, so a transcript has to name them the same way.
func openCode2TextID(message, kind string, ordinal int) string {
	return fmt.Sprintf("%s:%s:%d", message, kind, ordinal)
}

// openCode2AssistantParts lists a reply's blocks in the shape of 1.x parts.
func openCode2AssistantParts(session string, row openCode2Message) []map[string]any {
	id := chatProviderString(row, "id")
	ordinals := map[string]int{}
	var parts []map[string]any
	for _, raw := range historyRows(row["content"]) {
		block := accountObject(raw)
		switch kind := chatProviderString(block, "type"); kind {
		case "text", "reasoning":
			parts = append(parts, map[string]any{"type": kind, "id": openCode2TextID(id, kind, ordinals[kind]), "sessionID": session, "messageID": id, "text": block["text"]})
			ordinals[kind]++
		case "tool":
			parts = append(parts, openCode2ToolPart(session, id, block))
		}
	}
	return parts
}

// openCode2History gives a 2.x transcript the shape of a 1.x one, which links
// each reply to the message it answers instead of relying on the order.
func openCode2History(session string, rows []openCode2Message) []openCodeMessage {
	var result []openCodeMessage
	prompt := ""
	for _, row := range rows {
		id := chatProviderString(row, "id")
		if id == "" {
			continue
		}
		info := map[string]any{"id": id, "sessionID": session, "time": row["time"]}
		text := func(value string) map[string]any {
			return map[string]any{"type": "text", "id": openCode2TextID(id, "text", 0), "sessionID": session, "messageID": id, "text": value}
		}
		switch row["type"] {
		case "user", "skill":
			prompt = id
			info["role"] = "user"
			parts := []map[string]any{}
			content := chatProviderString(row, "text")
			if row["type"] == "skill" {
				// Its text is the Skill itself, which the user never typed.
				content = "/" + chatProviderString(row, "skill")
			}
			if content != "" {
				parts = append(parts, text(content))
			}
			for i, raw := range historyRows(row["files"]) {
				file := accountObject(raw)
				mime := chatProviderString(file, "mime")
				parts = append(parts, map[string]any{"type": "file", "id": openCode2TextID(id, "file", i), "sessionID": session, "messageID": id, "mime": mime, "filename": file["name"], "url": "data:" + mime + ";base64," + chatProviderString(file, "data")})
			}
			result = append(result, openCodeMessage{Info: info, Parts: parts})
		case "assistant":
			model := chatProviderObject(row, "model")
			info["role"], info["parentID"] = "assistant", prompt
			info["providerID"], info["modelID"] = model["providerID"], model["id"]
			info["finish"], info["tokens"] = row["finish"], row["tokens"]
			if failure := openCode2Failure(row["error"]); failure != nil {
				info["error"] = failure
			}
			result = append(result, openCodeMessage{Info: info, Parts: openCode2AssistantParts(session, row)})
		case "compaction":
			info["role"] = "user"
			result = append(result, openCodeMessage{Info: info, Parts: []map[string]any{{"type": "compaction", "auto": row["reason"] == "auto", "id": openCode2TextID(id, "compaction", 0), "sessionID": session, "messageID": id}}})
			if row["reason"] != "auto" {
				prompt = id
			}
			summary := map[string]any{"id": id + ":summary", "sessionID": session, "role": "assistant", "parentID": id, "summary": true}
			switch row["status"] {
			case "completed":
				summary["finish"], summary["time"] = "stop", map[string]any{"completed": chatProviderObject(row, "time")["created"]}
			case "failed":
				summary["error"] = openCode2Failure(row["error"])
			}
			result = append(result, openCodeMessage{Info: summary})
		}
	}
	return result
}

// openCode2Input is a tool's input as the model wrote it, which the server
// parses only once it is complete.
func openCode2Input(text string) map[string]any {
	var input map[string]any
	_ = json.Unmarshal([]byte(text), &input)
	return input
}
