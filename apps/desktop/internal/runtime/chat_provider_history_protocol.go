package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const historyEpoch = "1970-01-01T00:00:00.000Z"
const maxHistoryItems = 50000

func newHistorySession(id, title, fallback, created, updated string) historySession {
	title = limitHistoryText(title, 160)
	if title == "" {
		title = fallback
	}
	return historySession{id: id, cursor: id, ProviderHistorySession: c.ProviderHistorySession{Title: title, CreatedAt: created, UpdatedAt: updated}}
}

func (t *historyTranscript) message(role, stream, text, item, turn, stamp string, plan bool) {
	text = strings.TrimSpace(text)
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
func (t *historyTranscript) setEditBoundary(before int, provider, kind, id string) {
	if len(t.messages) == before+1 && t.messages[before].Role == "user" {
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

func openCodexHistory(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, cwd string) (historyAdapter, error) {
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	if err := providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(path string) error {
		var err error
		client, err = codex.Start(path, cwd, entries, nil)
		return err
	}); err != nil {
		return historyAdapter{}, err
	}
	stop := context.AfterFunc(ctx, client.Close)
	closeClient := func() { stop(); client.Close() }
	go func() {
		for range client.Events() {
		}
	}()
	if err := client.Initialize(ctx); err != nil {
		closeClient()
		return historyAdapter{}, err
	}
	return historyAdapter{
		close: closeClient,
		list: func(ctx context.Context) ([]historySession, error) {
			var reply struct{ Data []map[string]any }
			err := client.Request(ctx, "thread/list", map[string]any{"cwd": cwd, "limit": 200, "archived": false, "sortKey": "updated_at"}, &reply)
			if err != nil {
				return nil, err
			}
			rows := make([]historySession, 0, len(reply.Data))
			// Codex can list several rollout records with the same resumable thread ID.
			// The list is newest first, so keep the first matching worktree record.
			seen := make(map[string]bool, len(reply.Data))
			for _, row := range reply.Data {
				id := chatProviderString(row, "id")
				if id == "" || seen[id] || !sameHistoryPath(chatProviderString(row, "cwd"), cwd) {
					continue
				}
				seen[id] = true
				created := historyTime(row["createdAt"], historyEpoch)
				title := chatProviderString(row, "name", "title", "preview")
				session := newHistorySession(id, title, config.DisplayName, created, historyTime(row["updatedAt"], created))
				session.ModelID = chatProviderString(row, "model")
				rows = append(rows, session)
			}
			return rows, nil
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			value := historyTranscript{session: session}
			turns, thread, err := readCodexHistoryTurns(ctx, client, session.id)
			if err != nil {
				return value, err
			}
			if !sameHistoryPath(chatProviderString(thread, "cwd"), cwd) {
				return value, errors.New("Provider session belongs to another Worktree.")
			}
			if title := limitHistoryText(chatProviderString(thread, "name", "title", "preview"), 160); title != "" {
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
				for j, rawItem := range historyRows(turn["items"]) {
					item := accountObject(rawItem)
					kind := chatProviderString(item, "type")
					key := historyItemID(item, j)
					at := historyTime(item["createdAt"], stamp)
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
						}
					case "reasoning":
						value.message("assistant", "reasoning", historyText(item), key, turnID, at, false)
					case "enteredReviewMode", "exitedReviewMode", "":
					default:
						status := "done"
						if item["status"] == "failed" {
							status = "failed"
						}
						if kind == "contextCompaction" {
							value.activity("compaction", key, turnID, at, status, map[string]any{"trigger": "auto"})
						} else {
							value.activity("tool", key, turnID, at, status, item)
							last := &value.activities[len(value.activities)-1]
							last.ToolCallID, last.Title, last.Detail = key, chatProviderString(item, "command", "type"), chatProviderString(item, "aggregatedOutput")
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

func readCodexHistoryTurns(ctx context.Context, client *codex.Client, id string) ([]any, map[string]any, error) {
	var reply struct{ Thread map[string]any }
	if err := client.Request(ctx, "thread/read", map[string]any{"threadId": id}, &reply); err != nil {
		return nil, nil, err
	}
	if reply.Thread == nil || reply.Thread["id"] != id {
		return nil, nil, errors.New("Invalid Codex history identity.")
	}
	if reply.Thread["historyMode"] != "paginated" {
		err := client.Request(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": true}, &reply)
		if err != nil {
			return nil, nil, err
		}
		turns, ok := reply.Thread["turns"].([]any)
		if !ok || reply.Thread["id"] != id {
			return nil, nil, errors.New("Invalid Codex history response.")
		}
		return turns, reply.Thread, nil
	}
	cursors := map[string]bool{}
	var turns []any
	cursor := ""
	for {
		var page struct {
			Data       []any
			NextCursor string
		}
		request := map[string]any{"threadId": id, "itemsView": "full", "sortDirection": "asc", "limit": 100}
		if cursor != "" {
			request["cursor"] = cursor
		}
		if err := client.Request(ctx, "thread/turns/list", request, &page); err != nil {
			return nil, nil, err
		}
		if page.Data == nil || cursors[page.NextCursor] || len(turns)+len(page.Data) > maxHistoryItems {
			return nil, nil, errors.New("Invalid or oversized Codex history pagination.")
		}
		turns = append(turns, page.Data...)
		if page.NextCursor == "" {
			return turns, reply.Thread, nil
		}
		cursor = page.NextCursor
		cursors[cursor] = true
	}
}

func (service *ChatService) openOpenCodeHistory(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, cwd string) (historyAdapter, error) {
	request, closeClient, err := service.openCodeWorktree(ctx, config, cwd, env)
	if err != nil {
		return historyAdapter{}, err
	}
	return historyAdapter{
		close: closeClient,
		list: func(ctx context.Context) ([]historySession, error) {
			var reply []map[string]any
			if _, err := request(ctx, http.MethodGet, "/session", nil, &reply); err != nil {
				return nil, err
			}
			result := []historySession{}
			for _, row := range reply {
				if session, ok := openCodeHistorySession(row, cwd, config.DisplayName); ok && row["parentID"] == nil {
					result = append(result, session)
				}
			}
			return result, nil
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			result := historyTranscript{session: session}
			if strings.ContainsAny(session.id, "/\\?#%") {
				return result, errors.New("Invalid OpenCode session identity.")
			}
			path := "/session/" + session.id
			var metadata map[string]any
			if _, err := request(ctx, http.MethodGet, path, nil, &metadata); err != nil {
				return result, err
			}
			owned, ok := openCodeHistorySession(metadata, cwd, config.DisplayName)
			if !ok || owned.id != session.id {
				return result, errors.New("OpenCode session is unavailable in this Worktree.")
			}
			result.session = owned
			var rows []struct {
				Info  map[string]any
				Parts []map[string]any
			}
			before := ""
			seen := map[string]bool{}
			for {
				var page []struct {
					Info  map[string]any
					Parts []map[string]any
				}
				query := url.Values{"limit": {"1000"}}
				if before != "" {
					query.Set("before", before)
				}
				// openCodeWorktree owns the configured server and merges the
				// Worktree query into every request.
				if _, err := request(ctx, http.MethodGet, path+"/message?"+query.Encode(), nil, &page); err != nil {
					return result, err
				}
				rows = append(page, rows...)
				if len(page) < 1000 {
					break
				}
				before = chatProviderString(page[0].Info, "id")
				for _, row := range page {
					if id := chatProviderString(row.Info, "id"); id != "" && id < before {
						before = id
					}
				}
				if before == "" || seen[before] || len(rows) > maxHistoryItems {
					return result, errors.New("Invalid or oversized OpenCode history pagination.")
				}
				seen[before] = true
			}
			models := historyTurnModels{}
			turn := ""
			for i, row := range rows {
				role := chatProviderString(row.Info, "role")
				id := historyItemID(row.Info, i)
				if role == "user" || turn == "" {
					turn = id
				}
				if role == "assistant" {
					p, m := chatProviderString(row.Info, "providerID"), chatProviderString(row.Info, "modelID")
					if p != "" && m != "" {
						result.session.ModelID = p + "/" + m
						result.lastUsedModelID = result.session.ModelID
						owner := chatProviderString(row.Info, "parentID")
						if owner == "" {
							owner = turn
						}
						models.record(owner, result.lastUsedModelID)
					}
				}
				stamp := historyTime(accountObject(row.Info["time"])["created"], owned.CreatedAt)
				before := len(result.messages)
				result.appendBlocks(role, row.Parts, id, turn, stamp)
				if role == "user" && chatProviderString(row.Info, "id") != "" {
					result.setEditBoundary(before, "opencode", "before-message", id)
				}
				if result.nextOrdinal > maxHistoryItems {
					return result, errors.New("Provider transcript exceeds the supported import size.")
				}
			}
			models.apply(result.messages)
			result.appendOpenCodeSessionActivities(ctx, request, path, turn)
			return result, nil
		},
	}, nil
}

func openCodeHistorySession(row map[string]any, cwd, fallback string) (historySession, bool) {
	id := chatProviderString(row, "id")
	stamp := accountObject(row["time"])
	if id == "" || stamp["archived"] != nil || !sameHistoryPath(chatProviderString(row, "directory"), cwd) {
		return historySession{}, false
	}
	created := historyTime(stamp["created"], historyEpoch)
	return newHistorySession(id, chatProviderString(row, "title"), fallback, created, historyTime(stamp["updated"], created)), true
}

func (t *historyTranscript) appendOpenCodeSessionActivities(ctx context.Context, request openCodeRequest, path, turn string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var changes []any
	var todo json.RawMessage
	var reads sync.WaitGroup
	reads.Go(func() {
		var value []any
		if _, err := request(ctx, http.MethodGet, path+"/diff", nil, &value); err == nil {
			changes = value
		}
	})
	reads.Go(func() {
		var value json.RawMessage
		if _, err := request(ctx, http.MethodGet, path+"/todo", nil, &value); err == nil {
			todo = value
		}
	})
	reads.Wait()
	if len(changes) != 0 {
		for _, change := range changes {
			if file := accountObject(change); file != nil {
				file["path"] = chatProviderString(file, "file", "path")
			}
		}
		t.activity("tool", "opencode.session.diff", turn, t.session.UpdatedAt, "done",
			map[string]any{"type": "fileChange", "changes": changes})
		t.activities[len(t.activities)-1].Title = "Session changes"
	}
	if steps := decodeChatTaskSteps(todo); len(steps) > 0 {
		t.activity("plan", "opencode.session.todo", turn, t.session.UpdatedAt, "done", map[string]any{"source": "opencode.todo"})
		activity := &t.activities[len(t.activities)-1]
		activity.Title = "Task plan"
		activity.Steps, _ = json.Marshal(steps)
	}
}

func (t *historyTranscript) appendBlocks(role string, parts []map[string]any, id, turn, stamp string) {
	if role != "assistant" && role != "user" {
		return
	}
	before := len(t.messages)
	for i, part := range parts {
		item := id + "/" + historyItemID(part, i)
		kind := chatProviderString(part, "type")
		if plan := claudeHistoryPlan(part); role == "assistant" && plan != "" {
			t.message("assistant", "assistant", plan, item, turn, stamp, true)
			continue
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
	t.collectImages(role, parts, before, id, turn, stamp)
}

var historyToolPresentation = []struct {
	pattern          *regexp.Regexp
	action, itemType string
}{
	{regexp.MustCompile("edit|write|patch|apply|filechange"), "edit", "file-change"},
	{regexp.MustCompile("bash|shell|exec|command|run"), "run", "command"},
	{regexp.MustCompile("web[_-]?search"), "search", "web-search"},
	{regexp.MustCompile("grep|find|search|glob"), "search", "search"},
	{regexp.MustCompile("read|view|list|^ls$"), "read", "file-read"},
}

func (t *historyTranscript) historyTool(part map[string]any, item, turn, stamp string) {
	state := accountObject(part["state"])
	status := "done"
	if part["is_error"] == true || part["isError"] == true || state["status"] == "error" || state["status"] == "failed" || part["status"] == "failed" {
		status = "failed"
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
		action, itemType := "tool", "tool"
		lower := strings.ToLower(name)
		for _, rule := range historyToolPresentation {
			if rule.pattern.MatchString(lower) {
				action, itemType = rule.action, rule.itemType
				break
			}
		}
		target := chatProviderString(accountObject(input), "path", "filePath", "file_path", "target", "directory", "query", "pattern")
		if action == "run" {
			target = chatProviderString(accountObject(input), "command", "cmd", "script")
		}
		payload["action"], payload["itemType"] = action, itemType
		if target != "" {
			payload["target"] = target
		}
	}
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
		a.Status, a.UpdatedAt = status, stamp
		if out != nil {
			a.Payload["result"] = payload["result"]
			a.Detail = historyText(out)
		}
		if input != nil {
			a.Payload["input"] = input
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
	a.Title, a.ToolCallID, a.Detail = name, call, historyText(out)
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
