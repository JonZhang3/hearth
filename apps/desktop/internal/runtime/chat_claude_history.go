package runtime

import (
	"cmp"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A transcript may contain both the queued notification and its delivered user
// envelope. Only the provider-marked origin may settle an existing shell job.
type claudeHistoryState struct {
	completed map[[2]string]bool
	diffRows  map[string]int
	questions map[[2]string]int
	cursor    claudeBlockCursor
	messages  map[string]int
	jobs      map[string]int
	tasks     []claudeChatTask
	planRow   map[string]int
	visible   map[string]map[string]bool
}

// Detached summaries use call IDs for ownership and do not link history messages.
func claudeDetachedHistorySummary(row map[string]any) bool {
	return row["type"] == "tool_use_summary" && (chatProviderString(row, "uuid") == "" || chatProviderString(row, "parentUuid") == "")
}

// keepClaudeParallelCalls adds the calls one reply made together, and their
// results, to the active branch. Claude links each result to its own call, so
// only one of them leads to the message that follows.
func keepClaudeParallelCalls(records []map[string]any, active map[string]bool) {
	replies := map[string]bool{}
	for _, row := range records {
		if id := chatProviderString(chatProviderObject(row, "message"), "id"); id != "" && row["type"] == "assistant" && active[chatProviderString(row, "uuid")] {
			replies[id] = true
		}
	}
	calls, answered := map[string]bool{}, map[string]bool{}
	for _, row := range records {
		message, id := chatProviderObject(row, "message"), chatProviderString(row, "uuid")
		blocks := historyBlocks(message["content"])
		if id != "" && row["type"] == "assistant" && replies[chatProviderString(message, "id")] && len(blocks) > 0 &&
			!slices.ContainsFunc(blocks, func(b map[string]any) bool { return b["type"] != "tool_use" }) {
			active[id] = true
		}
		if !active[id] {
			continue
		}
		for _, b := range blocks {
			switch b["type"] {
			case "tool_use":
				calls[chatProviderString(b, "id")] = true
			case "tool_result":
				answered[chatProviderString(b, "tool_use_id")] = true
			}
		}
	}
	for _, row := range records {
		content := chatProviderObject(row, "message")["content"]
		if row["type"] != "user" || active[chatProviderString(row, "uuid")] || !claudeToolResultOnly(content) {
			continue
		}
		// A call answered on the branch keeps that answer, not a replaced one.
		if !slices.ContainsFunc(historyBlocks(content), func(b map[string]any) bool {
			id := chatProviderString(b, "tool_use_id")
			return !calls[id] || answered[id]
		}) {
			active[chatProviderString(row, "uuid")] = true
		}
	}
}

func claudeHistoryEvent(row map[string]any) bool {
	a := chatProviderObject(row, "attachment")
	return row["type"] == "tool_use_summary" || row["type"] == "rate_limit_event" || row["subtype"] == "compact_boundary" || row["subtype"] == "hook_response" || a["type"] == "hook_blocking_error" || a["type"] == "hook_system_message" || a["type"] == "queued_command" && chatProviderObject(a, "origin")["kind"] == "task-notification"
}

func (s *claudeHistoryState) event(t *historyTranscript, row map[string]any, item, turn, stamp string) bool {
	source := row
	content := chatProviderObject(row, "message")["content"]
	if row["type"] == "attachment" {
		source = chatProviderObject(row, "attachment")
		content = source["prompt"]
	}
	if chatProviderObject(source, "origin")["kind"] == "task-notification" {
		var note struct {
			XMLName xml.Name `xml:"task-notification"`
			Task    string   `xml:"task-id"`
			Call    string   `xml:"tool-use-id"`
			Status  string   `xml:"status"`
			Summary string   `xml:"summary"`
		}
		if xml.Unmarshal([]byte(historyText(content)), &note) == nil {
			if i, ok := s.jobs[note.Task]; ok {
				a := &t.activities[i]
				status := claudeBackgroundStatus(map[string]any{"type": "system", "subtype": "task_notification", "status": note.Status})
				if status != "" && a.ToolCallID == note.Call && a.Payload["backgroundStatus"] == "running" {
					chatBackgroundEnd{Status: status, Detail: note.Summary}.settle(a)
					a.UpdatedAt = stamp
				}
			}
		}
		return true
	}
	if !claudeHistoryEvent(row) {
		return false
	}
	if row["subtype"] == "compact_boundary" {
		trigger := chatProviderString(chatProviderObject(row, "compactMetadata"), "trigger")
		if trigger == "" {
			trigger = chatProviderString(chatProviderObject(row, "compact_metadata"), "trigger")
		}
		if trigger == "manual" {
			turn = "" // The person compacted between turns.
		}
		t.activity("compaction", item, turn, stamp, "done", map[string]any{"trigger": cmp.Or(trigger, "auto")})
		return true
	}
	if turn == "" {
		return true
	}
	if a := claudeNotice(row); a != nil {
		t.activity(a.Kind, item, turn, stamp, a.Status, a.Payload)
		last := &t.activities[len(t.activities)-1]
		last.Detail, last.Hook = a.Detail, a.Hook
	} else if row["type"] == "tool_use_summary" {
		if summary := claudeGroupSummary(row); summary != nil {
			for _, id := range summary.CallIDs {
				if _, ok := t.toolCalls[[2]string{turn, id}]; !ok {
					return true
				}
			}
			t.activities[t.toolCalls[[2]string{turn, summary.CallIDs[0]}]].GroupSummary = summary
		}
	}
	return true
}

func (s *claudeHistoryState) blocks(t *historyTranscript, row map[string]any, role string, blocks []map[string]any, item, turn, stamp string) {
	msg := chatProviderObject(row, "message")
	mid := chatProviderString(msg, "id")
	if mid == "" {
		mid = item
	}
	offset := 0
	if role == "assistant" {
		offset = s.cursor.snapshot(mid, item, len(blocks))
	}
	metadata := claudeResultMetadata(row, blocks)
	before := len(t.messages)
	for i, b := range blocks {
		if role == "assistant" {
			if kind, text := claudeTextBlock(b); kind != "" {
				key := fmt.Sprintf("%s:%s:%d", turn, mid, offset+i)
				if idx, ok := s.messages[key]; ok {
					t.messages[idx].Content = text
					t.messages[idx].UpdatedAt = stamp
					continue
				}
				stream := "assistant"
				if kind == "reasoning" {
					stream = "reasoning"
				}
				idx := len(t.messages)
				t.message(role, stream, text, item+"/"+historyItemID(b, i), turn, stamp, false)
				if len(t.messages) > idx {
					if s.messages == nil {
						s.messages = map[string]int{}
					}
					s.messages[key] = idx
				}
				continue
			}
		}
		if b["type"] == "image" || b["type"] == "input_image" {
			continue
		}
		if b["type"] == "tool_use" && b["name"] == "AskUserQuestion" {
			id := chatProviderString(b, "id")
			key := [2]string{turn, id}
			if id == "" {
				continue
			}
			if _, found := s.questions[key]; found {
				continue
			}
			if s.questions == nil {
				s.questions = map[[2]string]int{}
			}
			s.questions[key] = len(t.activities)
			input := chatProviderObject(b, "input")
			t.activity("user-input", item+"/"+id, turn, stamp, "unknown", map[string]any{"questions": input["questions"]})
			a := &t.activities[len(t.activities)-1]
			a.ToolCallID = id
			a.Interaction = projectChatInteraction(*a, "claude")
			continue
		}
		if b["type"] == "tool_result" {
			key := [2]string{turn, chatProviderString(b, "tool_use_id")}
			if key[1] != "" {
				if s.completed[key] {
					continue
				}
				if s.completed == nil {
					s.completed = map[[2]string]bool{}
				}
				s.completed[key] = true
			}
			if idx, ok := s.questions[[2]string{turn, chatProviderString(b, "tool_use_id")}]; ok {
				a := &t.activities[idx]
				applyClaudeQuestionAnswers(a, metadata, b["is_error"] == true)
				a.UpdatedAt = stamp
				continue
			}
			b["claudeResult"] = metadata
		}
		// Preserve the native envelope/part key used by existing imports.
		t.appendBlock(role, b, item+"/"+historyItemID(b, i), turn, stamp)
		if b["type"] != "tool_result" {
			continue
		}
		idx, ok := t.toolCalls[[2]string{turn, chatProviderString(b, "tool_use_id")}]
		if !ok {
			continue
		}
		a := &t.activities[idx]
		if task := chatProviderString(a.Payload, "backgroundTaskId"); task != "" {
			if s.jobs == nil {
				s.jobs = map[string]int{}
			}
			s.jobs[task] = idx
		}
		if a.Status != "done" {
			continue
		}
		tool := map[string]any{"name": a.Title, "input": a.Payload["input"]}
		t.recordHistoryEdits(&s.diffRows, turn, stamp, claudeFileEdits(a.Title, chatProviderObject(tool, "input"), metadata)...)
		next, changed := updateClaudeChatTasks(s.tasks, tool, metadata)
		if !changed {
			continue
		}
		if s.visible == nil {
			s.visible = map[string]map[string]bool{}
			s.planRow = map[string]int{}
		}
		if s.visible[turn] == nil {
			s.visible[turn] = map[string]bool{}
		}
		visible := claudeTasksForTurn(s.tasks, next, s.visible[turn], tool, metadata)
		s.tasks = next
		j, ok := s.planRow[turn]
		if !ok {
			j = len(t.activities)
			t.activity("plan", "task-list", turn, stamp, "done", map[string]any{})
			s.planRow[turn] = j
		}
		plan := &t.activities[j]
		plan.Title, plan.EventType, plan.UpdatedAt = "Tasks", "claude.todo.updated", stamp
		raw, _ := json.Marshal(visible)
		plan.Steps, _ = json.Marshal(decodeChatTaskSteps(raw))
		plan.Payload["taskState"] = next
	}
	t.collectImages(role, blocks, before, item, turn, stamp)
}

// recordHistoryEdits adds files that a tool call changed to those of its turn. The files on
// disk have changed since, so only an agent that tells the whole file has its changes shown.
func (t *historyTranscript) recordHistoryEdits(diffRows *map[string]int, turn, stamp string, edits ...fileEdit) {
	for _, edit := range edits {
		path := turnFilePath(t.worktreePath, edit.Path)
		if path == "" {
			continue
		}
		if t.editedFiles == nil {
			t.editedFiles = map[string]map[string]*turnFile{}
			*diffRows = map[string]int{}
		}
		files := t.editedFiles[turn]
		if files == nil {
			if t.editedBytes > historyEditLimit {
				for _, earlier := range t.editedFiles {
					for _, file := range earlier {
						file.before, file.after = nil, nil
					}
				}
				t.editedBytes = 0
			}
			files = map[string]*turnFile{}
			t.editedFiles[turn] = files
			(*diffRows)[turn] = len(t.activities)
			t.activity("tool", "turn-diff:"+turn, turn, stamp, "done", map[string]any{"firstPath": path})
			a := &t.activities[len(t.activities)-1]
			a.Title, a.EventType = "Diff", c.ChatTurnDiffUpdated
		}
		if files[path] == nil {
			files[path] = &turnFile{}
		}
		edit.Parts = nil
		if edit.Before != nil && edit.After != nil {
			t.editedBytes += len(*edit.Before) + len(*edit.After)
		}
		if t.editedBytes > historyEditLimit {
			edit.Before, edit.After = nil, nil
		}
		files[path].record(nil, edit) // Without parts, it reads nothing.
		a := &t.activities[(*diffRows)[turn]]
		a.Payload["fileCount"] = len(files)
		a.Payload["firstPath"] = min(chatProviderString(a.Payload, "firstPath"), path)
		a.UpdatedAt = stamp
	}
}

// Only answers explicitly returned by Claude are safe to display on replay.
func applyClaudeQuestionAnswers(a *c.ChatActivity, metadata map[string]any, failed bool) {
	var shape struct{ Questions []c.ChatQuestion }
	_ = json.Unmarshal(a.Interaction, &shape)
	reported := chatProviderObject(metadata, "answers")
	answers := map[string][]string{}
	for _, q := range shape.Questions {
		if v, ok := reported[q.ID].(string); ok && !q.Secret {
			answers[q.ID] = []string{v}
		}
	}
	if len(answers) > 0 {
		a.Payload["answers"] = answers
		a.Status = "resolved"
	} else if failed {
		a.Status = "failed"
	}

}
