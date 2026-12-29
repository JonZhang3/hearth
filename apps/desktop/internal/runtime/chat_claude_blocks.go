package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Claude can emit one assistant envelope per completed block, sharing a message ID.
// The envelope UUID identifies a replay; the stream index identifies its delta buffer.
type claudeBlockCursor struct {
	next   map[string]int
	starts map[string][]int
	seen   map[string]int
}

func (b *claudeBlockCursor) snapshot(message, envelope string, count int) int {
	if b.next == nil {
		b.next = map[string]int{}
		b.seen = map[string]int{}
	}
	if envelope != "" {
		if first, ok := b.seen[envelope]; ok {
			return first
		}
	}
	first := b.next[message]
	if count > 1 {
		first = 0
	} else if indices := b.starts[message]; len(indices) > 0 {
		first = indices[0]
	}
	if indices := b.starts[message]; len(indices) >= count {
		b.starts[message] = indices[count:]
	}
	b.next[message] = max(b.next[message], first+count)
	if envelope != "" {
		b.seen[envelope] = first
	}
	return first
}

func claudeTextBlock(block map[string]any) (string, string) {
	switch block["type"] {
	case "text":
		return "agentMessage", chatProviderString(block, "text")
	case "thinking":
		return "reasoning", chatProviderString(block, "thinking")
	}
	return "", ""
}

func claudeResultMetadata(event map[string]any, blocks []map[string]any) map[string]any {
	count := 0
	for _, block := range blocks {
		if block["type"] == "tool_result" {
			count++
		}
	}
	if count != 1 {
		return nil
	}
	if value := chatProviderObject(event, "tool_use_result"); value != nil {
		return value
	}
	return chatProviderObject(event, "toolUseResult")
}

func claudeResultStatus(block, metadata map[string]any) string {
	if metadata["interrupted"] == true {
		return "interrupted"
	}
	if block["is_error"] == true {
		return "failed"
	}
	return "done"
}

func claudeResultBlocks(content any) []c.ChatToolResult {
	var results []c.ChatToolResult
	for _, block := range historyBlocks(content) {
		var result c.ChatToolResult
		switch block["type"] {
		case "text":
			result.Kind, result.Text = "text", chatProviderString(block, "text")
		case "image":
			src := chatProviderObject(block, "source")
			result.Kind, result.URI = "image", chatProviderString(src, "data", "url")
		case "tool_reference":
			result.Kind, result.Text = "text", chatProviderString(block, "tool_name")
		case "resource_link":
			result.Kind, result.URI, result.Text = "link", chatProviderString(block, "uri"), chatProviderString(block, "name")
		default:
			data, err := json.Marshal(privateChatPayload(block))
			if err == nil {
				result.Kind, result.Text = "json", string(data)
			}
		}
		if result.Text != "" || result.URI != "" {
			results = append(results, result)
		}
	}
	return results
}

// Only result metadata belonging to this call can supply its patch and exit status.
func applyClaudeResult(a *c.ChatActivity, content any, metadata map[string]any) {
	if a.Tool == nil {
		return
	}
	a.Tool.Results = claudeResultBlocks(content)
	if a.Title == "WebSearch" {
		for _, group := range historyRows(metadata["results"]) {
			for _, entry := range historyRows(accountObject(group)["content"]) {
				record := accountObject(entry)
				if url := chatProviderString(record, "url"); strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
					a.Tool.Results = append(a.Tool.Results, c.ChatToolResult{Kind: "link", URI: url, Text: chatProviderString(record, "title")})
				}
			}
		}
	}
	if a.Tool.Action == "agent" {
		if id := chatProviderString(metadata, "agentId"); id != "" {
			a.Payload["agentId"] = id
			a.Tool.Results = append(a.Tool.Results, c.ChatToolResult{Kind: "agent", URI: a.ToolCallID, Text: id})
		}
	}
	if len(a.Tool.Results) > 0 && a.Tool.Action != "run" {
		// Typed blocks own the output, including its relative position to images.
		a.Detail = ""
		delete(a.Payload, "result")
	}
	if a.Tool.Action == "run" {
		if task := chatProviderString(metadata, "backgroundTaskId"); task != "" && a.Status == "done" {
			startBackground(a, task)
		}
		if code, ok := metadata["exitCode"].(float64); ok {
			a.Payload["exitCode"] = code
		}
		var streams []string
		for _, k := range []string{"stdout", "stderr"} {
			if s := chatProviderString(metadata, k); s != "" {
				streams = append(streams, s)
			}
		}
		if len(streams) > 0 {
			a.Detail = strings.Join(streams, "\n")
		}
	}
	if a.Tool.Action != "edit" || a.Status != "done" {
		return
	}
	path := chatProviderString(metadata, "filePath")
	if path == "" {
		path = chatProviderString(chatProviderObject(a.Payload, "input"), "file_path", "notebook_path")
	}
	if path == "" {
		return
	}
	var diff strings.Builder
	for _, raw := range historyRows(metadata["structuredPatch"]) {
		h := accountObject(raw)
		old, ok1 := h["oldStart"].(float64)
		nOld, ok2 := h["oldLines"].(float64)
		start, ok3 := h["newStart"].(float64)
		nNew, ok4 := h["newLines"].(float64)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		fmt.Fprintf(&diff, "@@ -%d,%d +%d,%d @@\n", int(old), int(nOld), int(start), int(nNew))
		for _, raw := range historyRows(h["lines"]) {
			if line, ok := raw.(string); ok {
				diff.WriteString(line)
				diff.WriteByte('\n')
			}
		}
	}
	a.Tool.Changes = []c.ChatToolChange{{Path: path, Diff: diff.String()}}
}

// claudeFileEdits are the files that a tool call changed. Claude tells what a file held
// before; its patch is for display only, with spaces in place of tabs.
func claudeFileEdits(name string, input, metadata map[string]any) []fileEdit {
	if providerToolActions["claude"][name] != "edit" {
		return nil
	}
	text := func(key string) *string {
		if value, ok := metadata[key].(string); ok {
			return &value
		}
		return nil
	}
	edit := fileEdit{Path: chatProviderString(metadata, "filePath", "notebook_path"), Before: text("originalFile")}
	if edit.Path == "" {
		edit.Path = chatProviderString(input, "file_path", "notebook_path")
	}
	was, is := chatProviderString(metadata, "oldString"), text("newString")
	if edit.Before == nil && (metadata["type"] == "create" || is != nil && was == "") {
		edit.Before = new("") // A new file.
	}
	switch {
	case name == "NotebookEdit":
		edit.Before, edit.After = text("original_file"), text("updated_file")
	case name == "Write":
		edit.After = text("content")
	case edit.Before != nil && is != nil && strings.Contains(*edit.Before, was):
		if *is == "" && !strings.HasSuffix(was, "\n") && strings.Contains(*edit.Before, was+"\n") {
			was += "\n" // Claude removes the line, not only its text.
		}
		count := 1
		if metadata["replaceAll"] == true {
			count = -1
		}
		edit.After = new(strings.Replace(*edit.Before, was, *is, count))
	}
	return []fileEdit{edit}
}

func claudeGroupSummary(event map[string]any) *c.ChatToolGroupSummary {
	title := chatProviderString(event, "summary")
	if title == "" {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	calls := event["preceding_tool_use_ids"]
	if calls == nil {
		calls = event["precedingToolUseIds"]
	}
	for _, raw := range historyRows(calls) {
		id, ok := raw.(string)
		if !ok || id == "" || seen[id] {
			return nil
		}
		ids = append(ids, id)
		seen[id] = true
	}
	if len(ids) == 0 {
		return nil
	}
	return &c.ChatToolGroupSummary{Title: title, CallIDs: ids}
}

// Claude reports shell launch and job completion separately, sometimes in different turns.
func claudeBackgroundStatus(event map[string]any) string {
	if event["type"] != "system" || event["subtype"] != "task_notification" || event["parent_tool_use_id"] != nil || event["owned_by_subagent"] == true {
		return ""
	}
	switch event["status"] {
	case "completed":
		return "done"
	case "failed":
		return "failed"
	case "stopped":
		return "interrupted"
	}
	return ""
}

// startBackground marks a command that goes on after its tool call returned.
func startBackground(a *c.ChatActivity, task string) {
	a.Payload["backgroundTaskId"], a.Payload["backgroundStatus"] = task, "running"
	a.Status, a.Tool.Terminal = "running", false
}

// chatBackgroundEnd is how a command in the background ended.
type chatBackgroundEnd struct {
	TaskID   string `json:"taskId"`
	Status   string `json:"status"` // The state its row in the Chat gets.
	Detail   string `json:"detail"` // Replaces the text of the row, if there is any.
	ExitCode *int   `json:"exitCode"`
}

// settle shows on the row of a command how it ended.
func (end chatBackgroundEnd) settle(a *c.ChatActivity) {
	a.Status, a.Tool.Terminal, a.UpdatedAt = end.Status, true, chatNow()
	a.Payload["backgroundStatus"] = end.Status
	if end.Detail != "" {
		a.Detail = end.Detail
	}
	if end.ExitCode != nil {
		a.Payload["exitCode"] = float64(*end.ExitCode)
	}
}

// settleBackground records the end of a command that an earlier turn of a session left
// running. call names its tool call, if known.
func (s *ChatService) settleBackground(threadID, session, call string, end chatBackgroundEnd) error {
	err := s.storage.mutateChat(threadID, func(_ *c.ChatThread, w *chatWrite) error {
		var raw string
		err := s.storage.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.payload.backgroundTaskId')=? AND json_extract(snapshot_json,'$.payload.backgroundSession')=? AND json_extract(snapshot_json,'$.payload.backgroundStatus')='running'`, threadID, end.TaskID, session).Scan(&raw)
		if err != nil {
			return err
		}
		var a c.ChatActivity
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return err
		}
		if a.Tool == nil || call != "" && call != a.ToolCallID {
			return sql.ErrNoRows
		}
		end.settle(&a)
		w.Activities = append(w.Activities, a)
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		_, err = s.publish(threadID)
	}
	return err
}

// Only native hook feedback or a blocking decision is visible. Raw hook stdout
// can contain diagnostics and internal instructions.
func claudeNotice(event map[string]any) *c.ChatActivity {
	if event["type"] != "rate_limit_event" && event["type"] != "attachment" && (event["type"] != "system" || event["subtype"] != "hook_response") {
		return nil
	}
	id := chatProviderString(event, "uuid", "hook_id")
	if id == "" {
		return nil
	}
	a := &c.ChatActivity{ItemID: id, Payload: map[string]any{}, Status: "done"}
	if event["type"] == "rate_limit_event" {
		info := chatProviderObject(event, "rate_limit_info")
		if info["status"] != "rejected" || info["unifiedRateLimitFallbackAvailable"] == true || info["isUsingOverage"] == true {
			return nil
		}
		a.Kind = "warning"
		a.Payload["reason"] = "rate-limit"
		if resets, ok := info["resetsAt"].(float64); ok && resets > 0 {
			a.Payload["resetsAt"] = time.Unix(int64(resets), 0).UTC().Format(time.RFC3339)
		}
		return a
	}
	var text, hook string
	blocked := false
	if event["type"] == "system" && event["subtype"] == "hook_response" {
		hook = chatProviderString(event, "hook_event")
		var body struct {
			Decision, Reason, SystemMessage string
			HookSpecificOutput              struct{ PermissionDecision, PermissionDecisionReason string }
		}
		_ = json.Unmarshal([]byte(chatProviderString(event, "stdout")), &body)
		blocked = body.Decision == "block" || body.HookSpecificOutput.PermissionDecision == "deny" || event["exit_code"] == float64(2)
		text = body.SystemMessage
		if blocked {
			text = body.Reason
			if text == "" {
				text = body.HookSpecificOutput.PermissionDecisionReason
			}
			if text == "" {
				text = chatProviderString(event, "stderr")
			}
		}
	} else if event["type"] == "attachment" {
		item := chatProviderObject(event, "attachment")
		hook = chatProviderString(item, "hookEvent")
		switch item["type"] {
		case "hook_blocking_error":
			blocked = true
			text = chatProviderString(item, "blockingError", "stderr", "content")
			if text == "" {
				text = chatProviderString(chatProviderObject(item, "blockingError"), "blockingError", "message")
			}
		case "hook_system_message":
			text = chatProviderString(item, "content", "message")
		default:
			return nil
		}
	}
	if text == "" && !blocked {
		return nil
	}
	switch hook {
	case "Stop":
		hook = "stop"
	case "UserPromptSubmit":
		hook = "userPromptSubmit"
	}
	status := "completed"
	if blocked {
		status = "blocked"
	}
	a.Kind = "hook-run"
	a.Hook = &c.ChatHookRun{ID: id, Event: hook, Status: status, StatusMessage: text, Entries: []c.ChatHookEntry{{Kind: "feedback", Text: text}}}
	return a
}

func claudeApprovalCommand(request, input map[string]any) string {
	name := chatProviderString(request, "tool_name")
	switch name {
	case "Bash", "PowerShell":
		if command := chatProviderString(input, "command"); command != "" {
			return command
		}
	}
	return name
}

// claudeSessionGrant picks what "allow for this session" grants from what
// Claude suggests for a request, and the choice that offers it. Claude can
// suggest a rule for this command together with accepting every edit; the rule
// alone answers the request. acceptEdits tells whether the Chat's mode leaves
// room for accepting edits, unlike planning. Claude forgets session grants when its process
// ends, and none of them reach the user's settings files.
func claudeSessionGrant(suggestions any, worktree string, acceptEdits bool) (grant []any, choice map[string]any) {
	var rules, directories []string
	var edits bool
	for _, raw := range historyRows(suggestions) {
		suggestion := accountObject(raw)
		switch suggestion["type"] {
		case "addRules":
			if suggestion["behavior"] != "allow" {
				continue
			}
			var allowed []any
			for _, raw := range historyRows(suggestion["rules"]) {
				rule := accountObject(raw)
				tool, content := chatProviderString(rule, "toolName"), chatProviderString(rule, "ruleContent")
				if tool == "" || content == "" && (tool == "Bash" || tool == "PowerShell") {
					continue // Never every command.
				}
				allowed = append(allowed, rule)
				if content != "" {
					tool += "(" + content + ")"
				}
				rules = append(rules, tool)
			}
			if len(allowed) > 0 {
				grant = append(grant, map[string]any{"type": "addRules", "rules": allowed, "behavior": "allow", "destination": "session"})
			}
		case "addDirectories":
			for _, raw := range historyRows(suggestion["directories"]) {
				if directory, ok := raw.(string); ok && directory != "" && !sameHistoryPath(directory, worktree) {
					directories = append(directories, directory)
				}
			}
		case "setMode":
			edits = edits || acceptEdits && suggestion["mode"] == "acceptEdits"
		}
	}
	label := "acceptForSession"
	if len(rules) == 0 {
		if !edits {
			return nil, nil
		}
		label = "acceptEditsForSession"
		grant = append(grant, map[string]any{"type": "setMode", "mode": "acceptEdits", "destination": "session"})
	}
	if len(directories) > 0 {
		grant = append(grant, map[string]any{"type": "addDirectories", "directories": directories, "destination": "session"})
	}
	scope := slices.Concat(rules, directories)
	return grant, map[string]any{"id": "acceptForSession", "label": label, "scope": strings.Join(scope, "\n")}
}

// The native result can include the whole original document. Only the fields
// used to render this invocation cross the projection boundary.
func claudeToolMetadata(native map[string]any) map[string]any {
	var result map[string]any
	for _, key := range []string{"filePath", "structuredPatch", "stdout", "stderr", "exitCode", "backgroundTaskId", "agentId", "results"} {
		if v := native[key]; v != nil {
			if result == nil {
				result = map[string]any{}
			}
			result[key] = v
		}
	}
	return result
}

// claudeEditStarts answers the hook that runs before an edit of Claude's. A repository
// behind a link in the Chat's Worktree gets its checkout, so that the edit ends there.
// Whether the edit is allowed is decided afterwards, as for any other.
func (p *chatProviderTurn) claudeEditStarts(ctx context.Context, call map[string]any) map[string]any {
	path := chatProviderString(chatProviderObject(call, "tool_input"), "file_path", "notebook_path")
	if path == "" || p.thread.InteractionMode == "plan" {
		return map[string]any{}
	}
	if _, err := p.service.isolateEdited(ctx, p.thread.ID, path); err != nil {
		return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny",
			"permissionDecisionReason": "The repository could not get a worktree of its own: " + err.Error()}}
	}
	return map[string]any{}
}
