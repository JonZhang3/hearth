package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Keep the two independently indexed streams separate. Summary text replaces the
// visible reasoning content as soon as the provider supplies a summary.
type codexReasoning struct {
	summary, content map[int]string
	size             int
}

func (p *codexReasoning) append(summary bool, index int, delta string) error {
	if index < 0 || index > 65535 || p.size+len(delta) > 4<<20 {
		return errors.New("Invalid or oversized Codex reasoning")
	}
	dest := &p.content
	if summary {
		dest = &p.summary
	}
	if *dest == nil {
		*dest = map[int]string{}
	}
	(*dest)[index] += delta
	p.size += len(delta)
	return nil
}

func (p *codexReasoning) text() string {
	parts := p.summary
	if len(parts) == 0 {
		parts = p.content
	}
	var keys []int
	for k := range parts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var text []string
	for _, k := range keys {
		text = append(text, parts[k])
	}
	return strings.Join(text, "\n")
}

func codexReasoningText(item map[string]any) string {
	for _, key := range []string{"summary", "content", "text"} {
		if s := historyText(item[key]); s != "" {
			return s
		}
	}
	return ""
}

// isCodexPhaseTool identifies the namespaced summary tool used for Chat phases.
func isCodexPhaseTool(item map[string]any) bool {
	tool := chatProviderString(item, "tool")
	server := chatProviderString(item, "server", "namespace")
	return (item["type"] == "mcpToolCall" || item["type"] == "dynamicToolCall") &&
		(tool == "update_running_summary" && (server == "codex_app" || server == "mcp__codex_app") || tool == "mcp__codex_app__update_running_summary")
}

func codexPhaseMarker(item map[string]any) *c.ChatToolPhase {
	if !isCodexPhaseTool(item) {
		return nil
	}
	args := accountObject(item["arguments"])
	if raw, ok := item["arguments"].(string); ok {
		_ = json.Unmarshal([]byte(raw), &args)
	}
	p := c.ChatToolPhase{ID: chatProviderString(item, "id"), Summary: chatProviderString(args, "summary"), Past: chatProviderString(args, "past")}
	labels := historyRows(args["labels"])
	if len(labels) == 2 || len(labels) == 3 {
		p.Summary, _ = labels[0].(string)
		p.Past, _ = labels[1].(string)
		if len(labels) == 3 {
			subject, ok := labels[2].(string)
			if !ok {
				return nil
			}
			p.Summary += " " + subject
			p.Past += " " + subject
		}
	}
	if p.ID == "" || len(labels) == 0 && args["past"] == nil || strings.TrimSpace(p.Summary) == "" && strings.TrimSpace(p.Past) == "" {
		return nil
	}
	return &p
}

func reportedToolPhase(item map[string]any) *c.ChatToolPhase {
	raw := accountObject(item["activityPhase"])
	id := chatProviderString(raw, "id")
	if id == "" {
		return nil
	}
	return &c.ChatToolPhase{ID: id, Summary: chatProviderString(raw, "summary"), Past: chatProviderString(raw, "past")}
}

func isApprovedCodexReview(item map[string]any) bool {
	return item["type"] == "approvalReview" && chatProviderString(accountObject(item["review"]), "status") == "approved"
}

// Both thread/read imports and live item snapshots pass through this decoder.
func decodeCodexActivity(a *c.ChatActivity, item map[string]any, completed bool) {
	kind := chatProviderString(item, "type")
	tool := &c.ChatToolPresentation{Action: "tool", Terminal: completed}
	a.Tool = tool
	a.Title = chatProviderString(item, "command", "tool", "name", "type")
	status := c.ChatToolRunning
	if completed {
		status = c.ChatToolDone
	}
	switch chatProviderString(item, "status") {
	case "timedOut":
		status = "timedOut"
	case "failed":
		status = c.ChatToolFailed
	case "declined", "denied", "blocked":
		status = c.ChatToolDeclined
	case "interrupted", "aborted", "cancelled", "canceled", "stopped":
		status = c.ChatToolInterrupted
	case "inProgress":
		status = c.ChatToolRunning
	}
	if success, ok := item["success"].(bool); ok && !success {
		status = c.ChatToolFailed
	}
	add := func(kind, text, uri string) {
		if text != "" || uri != "" {
			tool.Results = append(tool.Results, c.ChatToolResult{Kind: c.ChatToolResultKind(kind), Text: text, URI: uri})
		}
	}
	switch kind {
	case "collabAgentToolCall", "subAgentActivity":
		tool.Action = "agent"
		for _, id := range historyRows(item["receiverThreadIds"]) {
			if child, ok := id.(string); ok {
				add("agent", "", child)
			}
		}
		add("agent", "", chatProviderString(item, "agentThreadId"))
	case "commandExecution":
		tool.Action = "run"
		for _, native := range historyRows(item["commandActions"]) {
			b := accountObject(native)
			kind := chatProviderString(b, "type")
			switch kind {
			case "read", "listFiles", "search", "unknown":
				tool.Actions = append(tool.Actions, c.ChatCommandAction{Type: kind, Command: chatProviderString(b, "command"), Path: chatProviderString(b, "path"), Name: chatProviderString(b, "name"), Query: chatProviderString(b, "query")})
			}
		}
		if s, ok := item["aggregatedOutput"].(string); ok {
			a.Detail = s
		}
	case "fileChange":
		tool.Action = "edit"
		for _, native := range historyRows(item["changes"]) {
			b := accountObject(native)
			if path := chatProviderString(b, "path"); path != "" {
				tool.Changes = append(tool.Changes, c.ChatToolChange{Path: path, Diff: chatProviderString(b, "diff")})
			}
		}
	case "webSearch":
		tool.Action = "search"
	case "approvalReview":
		tool.Action = "approval-review"
		review := accountObject(item["review"])
		add("text", chatProviderString(review, "status"), "")
		add("text", chatProviderString(review, "rationale"), "")
	case "strictReview":
		tool.Action = "strict-review"
		tool.Standalone = true
	case "contextCompaction":
		a.Kind = "compaction"
	case "imageView":
		tool.Action = "view-image"
		add("file", "", chatProviderString(item, "path"))
	case "imageGeneration":
		tool.Action = "generate-image"
		tool.Standalone = true
		path := chatProviderString(item, "savedPath")
		raw := chatProviderString(item, "result")
		if raw != "" && len(raw) <= 14<<20 {
			add("image", "", raw)
			add("file", "", path)
		} else if path != "" {
			add("image-file", "", path)
		} else {
			add("text", chatProviderString(item, "fileId"), "")
		}
		if failure := accountObject(item["failure"]); failure != nil {
			// The payload keeps the failure's type, which the Desktop explains.
			add("text", chatProviderString(failure, "message", "reason"), "")
			status = c.ChatToolFailed
		}
	case "hookRun", "hookPrompt":
		decodeCodexHook(a, item)
	case "enteredReviewMode", "exitedReviewMode":
		tool.Action = "enter-review"
		if kind == "exitedReviewMode" {
			tool.Action = "exit-review"
		}
		add("text", chatProviderString(item, "review"), "")
	case "sleep":
		tool.Action = "wait"
		if ms, ok := item["durationMs"].(float64); ok {
			add("text", fmt.Sprintf("%g ms", ms), "")
		}
	case "mcpToolCall", "dynamicToolCall", "functionCallOutput":
		tool.Action = "tool"
		blocks := item["contentItems"]
		result := accountObject(item["result"])
		if result != nil {
			blocks = result["content"]
			if failed, _ := result["isError"].(bool); failed {
				status = c.ChatToolFailed
			}
		}
		if kind == "functionCallOutput" {
			blocks = item["output"]
		}
		groups := []any{blocks}
		if associated := item["functionOutput"]; associated != nil && !reflect.DeepEqual(associated, blocks) {
			groups = append(groups, associated)
		}
		for _, group := range groups {
			if s, ok := group.(string); ok {
				add("text", s, "")
				continue
			}
			for _, v := range historyRows(group) {
				b := accountObject(v)
				switch chatProviderString(b, "type") {
				case "inputText", "input_text", "text":
					add("text", chatProviderString(b, "text"), "")
				case "image", "inputImage", "input_image":
					add("image", "", chatProviderString(b, "data", "imageUrl", "image_url", "file_id"))
				case "code", "diff", "terminal":
					add(chatProviderString(b, "type"), chatProviderString(b, "text", "code", "diff", "output"), "")
				case "resource_link":
					add("link", chatProviderString(b, "name", "title"), chatProviderString(b, "uri"))
				case "resource":
					resource := accountObject(b["resource"])
					add("text", chatProviderString(resource, "text"), "")
					add("link", "", chatProviderString(resource, "uri"))
				case "encrypted_content":
					continue
				default:
					data, _ := json.Marshal(privateChatValue(v))
					add("json", string(data), "")
				}
			}
		}
		if failure := item["error"]; failure != nil {
			if status == c.ChatToolDone || status == c.ChatToolRunning {
				status = c.ChatToolFailed
			}
			if message, ok := failure.(string); ok {
				add("text", message, "")
			} else {
				add("text", chatProviderString(accountObject(failure), "message"), "")
			}
		}
		if v := result["structuredContent"]; v != nil {
			data, _ := json.Marshal(privateChatValue(v))
			add("json", string(data), "")
		}
		uri := chatProviderString(accountObject(item["mcpAppUi"]), "resourceUri")
		if uri == "" {
			uri = chatProviderString(accountObject(item["appContext"]), "resourceUri")
		}
		if uri == "" {
			uri = chatProviderString(item, "mcpAppResourceUri")
		}
		if uri != "" {
			add("link", "", uri)
			tool.Standalone = strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "http://")
		}
	}
	a.Status = string(status)
}

// Legacy Hearth transcripts stored both hook shapes as ordinary tools.
func decodeCodexHook(a *c.ChatActivity, item map[string]any) {
	a.Tool, a.ToolCallID = nil, ""
	if item["type"] == "hookPrompt" {
		a.Kind = "hook-feedback"
		a.Detail = strings.TrimSpace(historyText(item["fragments"]))
		return
	}
	a.Kind = "hook-run"
	run := &c.ChatHookRun{ID: chatProviderString(item, "id"), Event: chatProviderString(item, "eventName"), Source: chatProviderString(item, "source"), Status: chatProviderString(item, "status"), StatusMessage: chatProviderString(item, "statusMessage")}
	for _, raw := range historyRows(item["entries"]) {
		entry := accountObject(raw)
		switch kind := chatProviderString(entry, "kind"); kind {
		case "warning", "feedback", "stop", "error":
			if body := strings.TrimSpace(chatProviderString(entry, "text")); body != "" {
				run.Entries = append(run.Entries, c.ChatHookEntry{Kind: kind, Text: body})
			}
		}
	}
	a.Hook = run
}

// codexFileEdit is a change of a file as Codex reports it once made. Its net diff of the
// turn leaves out a file that it changed after a question.
func codexFileEdit(change map[string]any) fileEdit {
	path, diff := chatProviderString(change, "path"), chatProviderString(change, "diff")
	edit := fileEdit{Path: path}
	kind := chatProviderObject(change, "kind")
	if move := chatProviderString(kind, "move_path", "movePath"); move != "" {
		edit.Path, edit.PreviousPath = move, path
	}
	switch chatProviderString(kind, "type") {
	case "add": // Of a new or a deleted file Codex gives the text.
		edit.Before, edit.After = new(""), &diff
	case "delete":
		edit.Before, edit.After = &diff, new("")
	case "update":
		edit.Parts = patchTextEdits(diff)
	}
	return edit
}
