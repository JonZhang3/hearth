package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const historyEpoch = "1970-01-01T00:00:00.000Z"
const maxHistoryItems = 50000

func newHistorySession(id, title, fallback, created, updated string) historySession {
	title = limitHistoryText(withoutContext(title), 160)
	if title == "" {
		title = fallback
	}
	return historySession{id: id, cursor: id, ProviderHistorySession: c.ProviderHistorySession{Title: title, CreatedAt: created, UpdatedAt: updated}}
}

func (t *historyTranscript) message(role, stream, text, item, turn, stamp string, plan bool) {
	text = strings.TrimSpace(text)
	if role == "user" {
		text = withoutContext(text)
	}
	if len(text) > 4*1024*1024 {
		text = limitHistoryText(text, 1024*1024)
	}
	if text == "" {
		return
	}
	t.messages = append(t.messages, c.ChatMessage{Role: role, Source: "user", Stream: stream, Content: text, ItemID: item, TurnID: turn, LogicalTurnID: turn,
		Ordinal: t.nextOrdinal, Status: "done", CreatedAt: stamp, UpdatedAt: stamp, ProposedPlan: plan})
	t.nextOrdinal++
}

// Multiple visible parts of one native prompt cannot be edited independently.
// What Hearth added to it, such as the list of models, is not visible.
func (t *historyTranscript) setEditBoundary(before int, provider, kind, id string) {
	if len(t.messages) > before && t.messages[before].Role == "user" && !slices.ContainsFunc(t.messages[before+1:], func(part c.ChatMessage) bool { return !c.IsChatSystemMessage(part.Content) }) {
		t.messages[before].EditBoundary, _ = json.Marshal(chatEditBoundary{Provider: provider, Kind: kind, NativeID: id, SessionID: t.session.id})
	}
}

func (t *historyTranscript) activity(kind, item, turn, stamp, status string, payload map[string]any) {
	t.activities = append(t.activities, c.ChatActivity{Kind: kind, ItemID: item, TurnID: turn, LogicalTurnID: turn,
		Ordinal: t.nextOrdinal, Status: status, Title: kind, EventType: "item.completed", CreatedAt: stamp, UpdatedAt: stamp, Payload: payload})
	t.nextOrdinal++
}

func historyText(value any) string {
	switch content := value.(type) {
	case string:
		return content
	case []map[string]any:
		return joinedHistoryText(content)
	case []any:
		return joinedHistoryText(content)
	case map[string]any:
		for _, field := range []string{"text", "content", "summary", "thinking"} {
			if part := historyText(content[field]); part != "" {
				return part
			}
		}
	}
	return ""
}

func joinedHistoryText[T any](content []T) string {
	var parts []string
	for _, part := range content {
		if text := historyText(part); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func historyRows(value any) []any { rows, _ := value.([]any); return rows }

func historyItemID(item map[string]any, index int) string {
	if id := chatProviderString(item, "id"); id != "" {
		return id
	}
	return fmt.Sprint(index)
}

func sameHistoryPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	left, e := filepath.EvalSymlinks(a)
	right, f := filepath.EvalSymlinks(b)
	return e == nil && f == nil && left == right
}

// mergeHistorySessions returns the newest sessions of both lists, each once.
func mergeHistorySessions(rows, more []historySession) []historySession {
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		seen[row.id] = true
	}
	for _, row := range more {
		if !seen[row.id] {
			seen[row.id] = true
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b historySession) int { return strings.Compare(b.UpdatedAt, a.UpdatedAt) })
	return rows[:min(len(rows), 200)]
}

func openCodexHistory(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, cwd string) (historyAdapter, error) {
	userHome, _ := os.UserHomeDir()
	generationHome := codexHome(env, userHome)
	entries := probeEnvironmentEntries(env)
	open := func(ctx context.Context, frameLimit int) (*codex.Client, func(), error) {
		var client *codex.Client
		if err := providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(path providers.Launch) error {
			var err error
			client, err = codex.StartWithFrameLimit(path, cwd, entries, nil, frameLimit)
			return err
		}); err != nil {
			return nil, nil, err
		}
		stop := context.AfterFunc(ctx, client.Close)
		closeClient := func() { stop(); client.Close() }
		go func() {
			for event := range client.Events() {
				if len(event.ID) > 0 && event.Method != "" {
					_ = client.Respond(ctx, event.ID, nil, &codex.RPCError{Code: -32601, Message: "History reader cannot answer " + event.Method})
				}
			}
		}()
		if err := client.Initialize(ctx); err != nil {
			closeClient()
			return nil, nil, err
		}
		return client, closeClient, nil
	}
	client, closeClient, err := open(ctx, codex.DefaultFrameLimit)
	if err != nil {
		return historyAdapter{}, err
	}
	// Codex can list several rollout records with the same resumable thread ID.
	// The list is newest first, so keep the first matching worktree record.
	// Duplicates and other directories' records can leave a page short.
	listFrom := func(ctx context.Context, only string, index bool) ([]historySession, error) {
		var rows []historySession
		seen := map[string]bool{}
		cursors := map[string]bool{}
		var cursor *string
		for page := 0; page < 10 && len(rows) < 200; page++ {
			var reply struct {
				Data       []map[string]any
				NextCursor *string `json:"nextCursor"`
			}
			params := map[string]any{"cwd": cwd, "limit": 200, "archived": false, "sortKey": "updated_at", "cursor": cursor}
			if only != "" {
				params["includedThreadIds"] = []string{only}
			}
			if index {
				params["useStateDbOnly"] = true
			}
			if err := client.Request(ctx, "thread/list", params, &reply); err != nil {
				if len(rows) > 0 {
					// Keep the newest pages when a later one cannot be read in time.
					return rows, nil
				}
				return nil, err
			}
			for _, row := range reply.Data {
				id := chatProviderString(row, "id")
				if id == "" || seen[id] || only != "" && id != only || !sameHistoryPath(chatProviderString(row, "cwd"), cwd) || len(rows) >= 200 {
					continue
				}
				seen[id] = true
				created := historyTime(row["createdAt"], historyEpoch)
				title := chatProviderString(row, "name", "title", "preview")
				session := newHistorySession(id, title, config.DisplayName, created, historyTime(row["updatedAt"], created))
				session.ModelID = chatProviderString(row, "model")
				rows = append(rows, session)
			}
			if only != "" || reply.NextCursor == nil || *reply.NextCursor == "" || cursors[*reply.NextCursor] {
				break
			}
			cursors[*reply.NextCursor] = true
			cursor = reply.NextCursor
		}
		return rows, nil
	}
	// By default Codex filters by the directory a thread's file starts with,
	// which hides a thread that later moved into this Worktree. Its index has
	// the current directory but can lack older threads, so read both.
	list := func(ctx context.Context) ([]historySession, error) {
		rows, err := listFrom(ctx, "", false)
		if err != nil {
			return nil, err
		}
		indexed, err := listFrom(ctx, "", true)
		if err != nil {
			// An older Codex may refuse to list its index alone.
			return rows, nil
		}
		return mergeHistorySessions(rows, indexed), nil
	}
	return historyAdapter{
		close: closeClient,
		list:  list,
		// An archived thread or another Worktree's thread is not offered.
		find: func(ctx context.Context, id string) (historySession, bool, error) {
			rows, err := listFrom(ctx, id, false)
			if err != nil || len(rows) == 0 {
				return historySession{}, false, err
			}
			return rows[0], true, nil
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			value := historyTranscript{session: session, codexHome: generationHome}
			var wide codexHistoryRequest
			reader := codexHistoryReader{request: client.Request, id: session.id,
				wide: func(ctx context.Context) (codexHistoryRequest, error) {
					if wide == nil {
						// The read's context closes this Client.
						opened, _, err := open(ctx, codexHistoryFrameLimit)
						if err != nil {
							return nil, err
						}
						wide = opened.Request
					}
					return wide, nil
				},
				release: func(item map[string]any) { releaseCodexImage(generationHome, session.id, item) },
			}
			reading, done := context.WithCancel(ctx)
			turns, thread, err := reader.read(reading)
			done()
			if err != nil {
				return value, err
			}
			if !session.readableIn(chatProviderString(thread, "cwd"), cwd) {
				return value, errors.New("Provider session belongs to another Worktree.")
			}
			if title := limitHistoryText(withoutContext(chatProviderString(thread, "name", "title", "preview")), 160); title != "" {
				value.session.Title = title
			}
			if model := chatProviderString(thread, "model"); model != "" {
				value.session.ModelID = model
			}
			value.lastUsedModelID = value.session.ModelID
			value.session.CreatedAt = historyTime(thread["createdAt"], session.CreatedAt)
			value.session.UpdatedAt = historyTime(thread["updatedAt"], session.UpdatedAt)
			models := historyTurnModels{}
			for i, rawTurn := range turns {
				turn := accountObject(rawTurn)
				turnID := historyItemID(turn, i)
				models.record(turnID, chatProviderString(turn, "model"))
				stamp := historyTime(turn["startedAt"], value.session.CreatedAt)
				// Item timestamps can all fall back to the same turn start on import.
				// Retain the provider's independent completion time and elapsed duration.
				timing := map[string]any{}
				for _, field := range []string{"startedAt", "completedAt"} {
					if at := historyTime(turn[field], ""); at != "" {
						timing[field] = at
					}
				}
				if ms, ok := turn["durationMs"].(float64); ok && ms >= 0 {
					timing["durationMs"] = int64(ms)
				}
				var turnTiming json.RawMessage
				if len(timing) > 0 {
					turnTiming, _ = json.Marshal(timing)
				}
				var phase *c.ChatToolPhase
				for j, rawItem := range codexHistoryItems(historyRows(turn["items"])) {
					item := accountObject(rawItem)
					kind := chatProviderString(item, "type")
					key := historyItemID(item, j)
					at := historyTime(item["createdAt"], stamp)
					if marker := codexPhaseMarker(item); marker != nil {
						phase = marker
						value.activity("tool-phase", key, turnID, at, "done", nil)
						value.activities[len(value.activities)-1].Phase = phase
						continue
					}
					if isCodexPhaseTool(item) || isApprovedCodexReview(item) {
						continue
					}
					switch kind {
					case "userMessage":
						before := len(value.messages)
						value.message("user", "assistant", historyText(item), key, turnID, at, false)
						parts := historyBlocks(item["content"])
						value.codexImageReferences(parts, before, key, turnID, at)
						for i, p := range parts {
							if f, ok := value.recordFile(p, key+"/"+historyItemID(p, i), turnID); ok {
								value.activity("file", f.ref.Item, turnID, at, "done", map[string]any{"filename": f.ref.Name, "path": f.ref.Path})
							}
						}
					case "agentMessage", "plan":
						models.record(turnID, chatProviderString(item, "model"))
						before := len(value.messages)
						value.message("assistant", "assistant", historyText(item), key, turnID, at, kind == "plan")
						if len(value.messages) > before {
							value.messages[before].TurnTiming = turnTiming
							value.messages[before].Phase = chatProviderString(item, "phase")
						}
					case "reasoning":
						value.message("assistant", "reasoning", codexReasoningText(item), key, turnID, at, false)
					case "":
					case codexHistoryGap:
						value.activity("warning", key, turnID, at, "done", map[string]any{"reason": "history-gap"})
					default:
						value.activity("tool", key, turnID, at, "done", item)
						last := &value.activities[len(value.activities)-1]
						last.Phase = phase
						if explicit := reportedToolPhase(item); explicit != nil {
							last.Phase = explicit
						}
						last.ToolCallID = key
						decodeCodexActivity(last, item, true)
						// A final thread snapshot need not contain a final tool result.
						switch kind {
						case "commandExecution", "fileChange", "mcpToolCall", "dynamicToolCall":
							if last.Status == "running" || last.Status == "done" && item["status"] == nil && item["exitCode"] == nil && item["result"] == nil && item["success"] == nil && item["functionOutput"] == nil && item["contentItems"] == nil {
								last.Status = "unknown"
								last.Tool.Terminal = false
							}
						}
					}
					if value.nextOrdinal > maxHistoryItems {
						return value, errors.New("Provider transcript exceeds the supported import size.")
					}
				}
			}
			// Cursor refreshes can omit the session model. Only the final turn
			// can establish the current baseline from per-turn evidence.
			if last := len(turns) - 1; value.lastUsedModelID == "" && last >= 0 {
				value.lastUsedModelID = models[historyItemID(accountObject(turns[last]), last)]
			}
			models.apply(value.messages)
			return value, nil
		},
	}, nil
}

func (service *ChatService) openOpenCodeHistory(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, cwd string) (historyAdapter, error) {
	conn, closeClient, err := service.openCodeWorktree(ctx, config, cwd, env)
	if err != nil {
		return historyAdapter{}, err
	}
	request := conn.request
	return historyAdapter{
		close: closeClient,
		list: func(ctx context.Context) ([]historySession, error) {
			reply, err := conn.sessions(ctx, cwd)
			if err != nil {
				return nil, err
			}
			result := []historySession{}
			for _, row := range reply {
				if session, ok := openCodeHistorySession(row, config.DisplayName); ok && sameHistoryPath(chatProviderString(row, "directory"), cwd) && row["parentID"] == nil {
					result = append(result, session)
				}
			}
			return result, nil
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			result := historyTranscript{session: session}
			if !validOpenCodeID(session.id) {
				return result, errors.New("Invalid OpenCode session identity.")
			}
			path := "/session/" + session.id
			metadata, err := conn.sessionRow(ctx, session.id)
			if err != nil {
				return result, err
			}
			owned, ok := openCodeHistorySession(metadata, config.DisplayName)
			if !ok || owned.id != session.id || !session.readableIn(chatProviderString(metadata, "directory"), cwd) {
				return result, errors.New("OpenCode session is unavailable in this Worktree.")
			}
			result.session = owned
			result.session.ProviderKind = "opencode"
			var rows []openCodeMessage
			if conn.v2 {
				messages, _, err := openCode2Messages(ctx, request, session.id, "")
				if err != nil {
					return result, err
				}
				rows = openCode2History(session.id, messages)
			}
			before := ""
			seen := map[string]bool{}
			for !conn.v2 {
				var page []openCodeMessage
				query := url.Values{"limit": {"1000"}}
				if before != "" {
					query.Set("before", before)
				}
				// openCodeWorktree owns the configured server and merges the
				// Worktree query into every request.
				response, err := request(ctx, http.MethodGet, path+"/message?"+query.Encode(), nil, &page)
				if err != nil {
					return result, err
				}
				rows = append(page, rows...)
				if len(rows) > maxHistoryItems {
					return result, errors.New("OpenCode transcript exceeds the import size limit")
				}
				before = response.Header.Get("X-Next-Cursor")
				// Older servers accept the oldest message ID as their pagination cursor.
				if before == "" && len(page) == 1000 {
					for _, row := range page {
						id := chatProviderString(row.Info, "id")
						if id != "" && (before == "" || id < before) {
							before = id
						}
					}
				}
				if before == "" {
					break
				}
				if seen[before] {
					return result, errors.New("Invalid or oversized OpenCode history pagination.")
				}
				seen[before] = true
			}
			result.worktreePath = cwd
			result.decodeOpenCodeHistory(rows)
			if result.nextOrdinal > maxHistoryItems {
				return result, errors.New("Provider transcript exceeds the supported import size.")
			}
			return result, nil
		},
	}, nil
}

func openCodeHistorySession(row map[string]any, fallback string) (historySession, bool) {
	id := chatProviderString(row, "id")
	stamp := accountObject(row["time"])
	if id == "" || stamp["archived"] != nil {
		return historySession{}, false
	}
	created := historyTime(stamp["created"], historyEpoch)
	return newHistorySession(id, chatProviderString(row, "title"), fallback, created, historyTime(stamp["updated"], created)), true
}

func (t *historyTranscript) appendBlocks(role string, parts []map[string]any, id, turn, stamp string) {
	if role != "assistant" && role != "user" {
		return
	}
	before := len(t.messages)
	for i, part := range parts {
		item := id + "/" + historyItemID(part, i)
		t.appendBlock(role, part, item, turn, stamp)
	}
	t.collectImages(role, parts, before, id, turn, stamp)
}

func (t *historyTranscript) appendBlock(role string, part map[string]any, item, turn, stamp string) {
	kind := chatProviderString(part, "type")
	if plan := claudeHistoryPlan(part); role == "assistant" && plan != "" {
		t.message("assistant", "assistant", plan, item, turn, stamp, true)
		return
	}
	switch kind {
	case "text":
		t.message(role, "assistant", historyText(part), item, turn, stamp, false)
	case "reasoning", "thinking":
		t.message("assistant", "reasoning", historyText(part), item, turn, stamp, false)
	case "tool", "toolCall", "tool_use", "tool_result", "patch":
		t.historyTool(part, item, turn, stamp)
	case "compaction", "retry", "system", "branch_summary":
		t.activity("status", item, turn, stamp, "resolved", map[string]any{"type": kind})
		a := &t.activities[len(t.activities)-1]
		a.Title, a.Detail = kind, historyText(part)
	case "file", "document", "input_file", "inputFile", "local_file", "localFile":
		if f, ok := t.recordFile(part, item, turn); ok {
			t.activity("file", item, turn, stamp, "done", map[string]any{"filename": f.ref.Name, "path": f.ref.Path, "mime": part["mime"]})
		}
	}
}

// Native tool names are scoped to their provider; extensions keep their own names.
var providerToolActions = map[string]map[string]string{
	"claude":      {"Read": "read", "LS": "listFiles", "Grep": "search", "Glob": "find", "Bash": "run", "PowerShell": "run", "WebFetch": "web-search", "Edit": "edit", "Write": "edit", "MultiEdit": "edit", "NotebookEdit": "edit", "WebSearch": "web-search"},
	"pi":          {"read": "read", "ls": "listFiles", "grep": "search", "find": "find", "bash": "run", "edit": "edit", "write": "edit"},
	"opencode":    {"read": "read", "list": "listFiles", "grep": "search", "glob": "find", "bash": "run", "shell": "run", "edit": "edit", "write": "edit", "apply_patch": "edit", "patch": "edit", "websearch": "web-search"},
	"antigravity": {"read_file": "read", "run_command": "run", "write_file": "edit", "edit_file": "edit", "search_web": "web-search"},
	"grok":        {"read_file": "read", "list_dir": "listFiles", "grep": "search", "glob": "find", "run_terminal_command": "run", "search_replace": "edit", "write": "edit", "Delete": "edit", "web_search": "web-search", "x_search": "web-search"},
}

func setProviderToolAction(payload map[string]any, provider, name string, input any) *c.ChatToolPresentation {
	action := providerToolActions[provider][name]
	if action == "" {
		action = "tool"
	}
	itemType := map[string]string{"read": "file-read", "listFiles": "file-list", "search": "search", "find": "search", "run": "command", "edit": "file-change", "web-search": "web-search", "tool": "tool"}[action]
	args := accountObject(input)
	path := chatProviderString(args, "file_path", "filePath", "path", "directory", "notebook_path", "Path", "target_file", "target_directory")
	query := chatProviderString(args, "pattern", "query")
	command := chatProviderString(args, "command", "CommandLine")
	target := path
	if action == "run" {
		target = command
	} else if target == "" {
		target = query
	}
	payload["action"], payload["itemType"] = action, itemType
	if provider == "claude" {
		switch name {
		case "WebFetch":
			target = chatProviderString(args, "url")
			action = "open-page"
			payload["webSearch"] = map[string]any{"operation": "openPage", "url": args["url"]}
		case "WebSearch":
			payload["webSearch"] = map[string]any{"operation": "search", "query": args["query"]}
		case "Agent", "Task", "Workflow":
			action = "agent"
			target = chatProviderString(args, "description")
		case "Skill":
			action = "use-skill"
			target = chatProviderString(args, "skill")
		case "ToolSearch":
			action = "lookup-tool"
			target = query
		}
	}
	delete(payload, "target")
	if target != "" {
		payload["target"] = target
	}
	tool := &c.ChatToolPresentation{Action: c.ChatToolAction(action)}
	switch action {
	case "read", "listFiles", "find", "search":
		tool.Actions = []c.ChatCommandAction{{Type: action, Path: path, Query: query}}
	}
	return tool
}

func (t *historyTranscript) historyTool(part map[string]any, item, turn, stamp string) {
	state := accountObject(part["state"])
	status := "unknown"
	if part["type"] == "tool_result" || part["role"] == "toolResult" || part["type"] == "patch" || state["status"] == "completed" || part["status"] == "completed" {
		status = "done"
	}
	if part["is_error"] == true || part["isError"] == true || state["status"] == "error" || state["status"] == "failed" || part["status"] == "failed" {
		status = "failed"
	}
	native := chatProviderString(state, "status")
	if native == "" {
		native = chatProviderString(part, "status")
	}
	if t.session.ProviderKind == "claude" && part["type"] == "tool_result" {
		status = claudeResultStatus(part, chatProviderObject(part, "claudeResult"))
	}
	switch native {
	case "declined", "interrupted", "timedOut":
		status = native
	}
	call := chatProviderString(part, "toolCallId", "tool_use_id", "callID", "id")
	name := chatProviderString(part, "name", "toolName", "tool", "type")
	payload := map[string]any{"toolName": name, "toolCallId": call}
	input := part["input"]
	if input == nil {
		input = part["arguments"]
	}
	if input == nil {
		input = part["args"]
	}
	if input == nil {
		input = state["input"]
	}
	if input != nil {
		payload["input"] = input
	}
	tool := setProviderToolAction(payload, t.session.ProviderKind, name, input)
	out := state["output"]
	if out == nil {
		out = state["error"]
	}
	if out == nil {
		out = part["output"]
	}
	if out == nil {
		out = part["result"]
	}
	if out == nil {
		out = part["content"]
	}
	if out != nil {
		payload["result"] = map[string]any{"structured": out}
	}
	kind := "tool"
	if part["type"] == "patch" {
		kind = "diff"
		payload["itemType"] = "file-change"
		payload["changedFiles"] = part["files"]
		payload["type"] = "fileChange"
		payload["action"] = "edit"
	}
	key := [2]string{turn, call}
	if i, ok := t.toolCalls[key]; call != "" && ok {
		a := &t.activities[i]
		if t.session.ProviderKind == "claude" && part["type"] == "tool_use" && a.Tool != nil && a.Tool.Terminal {
			if a.Title == "tool_result" {
				prior := a.Tool
				a.Tool = setProviderToolAction(a.Payload, "claude", name, input)
				a.Tool.Results = prior.Results
				a.Tool.Terminal = true
				a.Title = name
				a.Payload["toolName"] = name
				a.Payload["input"] = input
			}
			return
		}
		if a.Phase == nil {
			a.Phase = reportedToolPhase(part)
		}
		if status != "unknown" || a.Status == "unknown" {
			a.Status = status
		}
		a.UpdatedAt = stamp
		if out != nil {
			a.Payload["result"] = payload["result"]
			a.Detail = historyText(out)
		}
		if input != nil {
			a.Payload["input"] = input
			a.Tool = setProviderToolAction(a.Payload, t.session.ProviderKind, name, input)
			a.Title = name
			a.Payload["toolName"] = name
		}
		if a.Tool != nil {
			a.Tool.Terminal = a.Status != "unknown"
			if t.session.ProviderKind == "pi" && part["role"] == "toolResult" {
				applyPiToolResult(a, part)
			}
			if t.session.ProviderKind == "claude" && part["type"] == "tool_result" {
				applyClaudeResult(a, out, chatProviderObject(part, "claudeResult"))
			}
		}
		return
	}
	if call != "" {
		if t.toolCalls == nil {
			t.toolCalls = make(map[[2]string]int)
		}
		t.toolCalls[key] = len(t.activities)
	}
	t.activity(kind, item, turn, stamp, status, payload)
	a := &t.activities[len(t.activities)-1]
	if kind == "tool" {
		a.Tool = tool
		a.Tool.Terminal = status != "unknown"
	}
	a.Phase = reportedToolPhase(part)
	a.Title, a.ToolCallID, a.Detail = name, call, historyText(out)
	if t.session.ProviderKind == "pi" && part["role"] == "toolResult" {
		applyPiToolResult(a, part)
	}
	if t.session.ProviderKind == "claude" && part["type"] == "tool_result" {
		applyClaudeResult(a, out, chatProviderObject(part, "claudeResult"))
	}
}

func claudeHistoryPlan(block map[string]any) string {
	if chatProviderString(block, "type") != "tool_use" || chatProviderString(block, "name") != "ExitPlanMode" {
		return ""
	}
	return strings.TrimSpace(chatProviderString(accountObject(block["input"]), "plan"))
}

func historyBlocks(value any) []map[string]any {
	if text, ok := value.(string); ok {
		return []map[string]any{{"type": "text", "text": text}}
	}
	var result []map[string]any
	for _, item := range historyRows(value) {
		if row := accountObject(item); row != nil {
			result = append(result, row)
		}
	}
	return result
}

// Keep the first position on replay, using the newest snapshot for that item.
// Pair outputs only with explicit identities, never a tool name or adjacency.
func codexHistoryItems(rows []any) []any {
	calls := map[string]map[string]any{}
	for _, raw := range rows {
		item := accountObject(raw)
		kind := chatProviderString(item, "type")
		if kind == "mcpToolCall" || kind == "dynamicToolCall" {
			id := chatProviderString(item, "id")
			if id != "" {
				calls[id] = item
			}
		}
	}
	positions := map[string]int{}
	items := make([]any, 0, len(rows))
	for _, raw := range rows {
		item := accountObject(raw)
		id := chatProviderString(item, "id")
		kind := chatProviderString(item, "type")
		if kind == "functionCallOutput" {
			if owner := calls[chatProviderString(item, "callId", "toolCallId", "id")]; owner != nil {
				owner["functionOutput"] = item["output"]
				continue
			}
		}
		if id != "" {
			if i, ok := positions[id]; ok {
				prior := accountObject(items[i])
				if item["status"] != "inProgress" || prior["status"] == nil || prior["status"] == "inProgress" {
					items[i] = raw
				}
				continue
			}
			positions[id] = len(items)
		}
		items = append(items, raw)
	}
	return items
}
