package runtime

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type openCodeMessage struct {
	Info  map[string]any
	Parts []map[string]any
}

// Provider-generated compaction parents belong to the prompt they continued.
func (t *historyTranscript) decodeOpenCodeHistory(rows []openCodeMessage) {
	owners := map[string]string{}
	seen := map[string]bool{}
	compact := map[string]int{}
	plans := map[string]int{}
	models := historyTurnModels{}
	edits := map[string]map[string]c.SourceControlDiff{}
	// compared is what OpenCode 1 compared for each turn, by path, whoever changed the files.
	compared := map[string]map[string]c.SourceControlDiff{}
	stamps := map[string]string{}
	var prompts []string
	turn := ""
	overflowPrompt := ""
	prompt := ""
	t.turnDiffs = map[string][]c.SourceControlDiff{}
	for i, row := range rows {
		info := row.Info
		if sid := chatProviderString(info, "sessionID"); sid != "" && sid != t.session.id {
			continue
		}
		id := historyItemID(info, i)
		if seen[id] {
			continue
		}
		seen[id] = true
		role := chatProviderString(info, "role")
		stamp := historyTime(chatProviderObject(info, "time")["created"], t.session.CreatedAt)
		parts := slices.DeleteFunc(slices.Clone(row.Parts), func(b map[string]any) bool {
			return b["ignored"] == true || b["sessionID"] != nil && b["sessionID"] != t.session.id || b["messageID"] != nil && b["messageID"] != id
		})
		if role == "user" {
			generated := false
			for _, part := range parts {
				if part["type"] == "compaction" && part["auto"] == true && turn != "" {
					compact[id] = len(t.activities)
					t.activity("compaction", "auto-compact:"+id, turn, stamp, "unknown", map[string]any{"trigger": "auto"})
					if part["overflow"] == true {
						overflowPrompt = prompt
					}
					generated = true
				}
				if part["synthetic"] == true && chatProviderObject(part, "metadata")["compaction_continue"] == true || overflowPrompt != "" && part["type"] == "text" && part["text"] == overflowPrompt {
					generated = true
					overflowPrompt = ""
				}
			}
			if generated {
				owners[id] = turn
				continue
			}
			turn = id
			owners[id] = turn
			prompts = append(prompts, turn)
			overflowPrompt = ""
			prompt = ""
			compared[turn] = openCodeCompared(t.worktreePath, info)
		} else if role == "assistant" {
			parent := chatProviderString(info, "parentID")
			if owner := owners[parent]; owner != "" {
				turn = owner
			} else if parent != "" {
				continue
			}
			if turn == "" {
				turn = id
			}
			if provider, model := chatProviderString(info, "providerID"), chatProviderString(info, "modelID"); provider != "" && model != "" {
				t.lastUsedModelID = provider + "/" + model
				t.session.ModelID = t.lastUsedModelID
				models.record(turn, t.lastUsedModelID)
			}
			if info["summary"] == true {
				if idx, ok := compact[parent]; ok {
					a := &t.activities[idx]
					if info["error"] != nil {
						a.Status = "failed"
						a.Detail = openCodeResponseError(info["error"]).Error()
					} else if openCodeAssistantFinished(info) {
						a.Status = "completed"
					}
				}
				continue
			}
		} else {
			continue
		}
		stamps[turn] = stamp
		before := len(t.messages)
		for j, part := range parts {
			key := id + "/" + historyItemID(part, j)
			for _, f := range openCodeEditedParts(part) {
				f.Path = turnFilePath(t.worktreePath, f.Path)
				if f.Path == "" {
					continue
				}
				if edits[turn] == nil {
					edits[turn] = map[string]c.SourceControlDiff{}
				}
				previous := turnFilePath(t.worktreePath, f.PreviousPath)
				delete(edits[turn], previous)
				file, known := compared[turn][f.Path]
				if !known || previous != "" {
					file = c.SourceControlDiff{Path: f.Path, PreviousPath: previous, State: "missing"}
				}
				edits[turn][f.Path] = file
			}
			if part["type"] == "patch" || part["synthetic"] == true {
				continue
			}
			if part["type"] != "tool" {
				t.appendBlock(role, part, key, turn, stamp)
				if role == "user" && part["type"] == "text" {
					prompt = chatProviderString(part, "text")
				}
				continue
			}
			t.openCodeHistoryTool(part, key, turn, stamp, plans)
		}
		t.collectImages(role, parts, before, id, turn, stamp)
		if role == "user" {
			t.setEditBoundary(before, "opencode", "before-message", id)
		}
		if role == "assistant" {
			if err := openCodeFinishError(info); err != nil {
				t.activity("error", id+"/error", turn, stamp, "failed", map[string]any{})
				a := &t.activities[len(t.activities)-1]
				a.Detail = err.Error()
				a.Title = a.Detail
				if err == errOpenCodeAborted {
					a.EventType = "turn.interrupted"
					a.Status = "interrupted"
				}
			}
		}
	}
	models.apply(t.messages)
	// Emit in native prompt order even when two turns share the same timestamp.
	for _, turn := range prompts {
		out := slices.Collect(maps.Values(edits[turn]))
		sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
		t.turnDiffs[turn] = out
		if len(out) > 0 {
			t.activity("tool", "turn-diff:"+turn, turn, stamps[turn], "done", map[string]any{"fileCount": len(out), "firstPath": out[0].Path})
			a := &t.activities[len(t.activities)-1]
			a.EventType = c.ChatTurnDiffUpdated
			a.Title = "Diff"
		}
	}
}

func (t *historyTranscript) openCodeHistoryTool(part map[string]any, key, turn, stamp string, plans map[string]int) {
	state := chatProviderObject(part, "state")
	input := chatProviderObject(state, "input")

	if part["tool"] == "question" && len(historyRows(input["questions"])) > 0 {
		t.activity("user-input", key, turn, stamp, "unknown", map[string]any{"questions": input["questions"]})
		a := &t.activities[len(t.activities)-1]
		a.ToolCallID = chatProviderString(part, "callID", "id")
		a.Interaction = projectChatInteraction(*a, "opencode")
		applyOpenCodeAnswers(a, state)
		return
	}
	if part["tool"] == "todowrite" && state["status"] == "completed" {
		todos := openCodeTodos(state)
		if todos != nil {
			idx, ok := plans[turn]
			if !ok {
				idx = len(t.activities)
				plans[turn] = idx
				t.activity("plan", key, turn, stamp, "done", map[string]any{})
			}
			a := &t.activities[idx]
			raw, _ := json.Marshal(todos)
			a.Steps, _ = json.Marshal(decodeChatTaskSteps(raw))
			a.Title = "Tasks"
			a.EventType = "opencode.todo.updated"
			return
		}
	}
	call := chatProviderString(part, "callID", "id")
	if idx, ok := t.toolCalls[[2]string{turn, call}]; ok && t.activities[idx].Tool != nil && t.activities[idx].Tool.Terminal && (state["status"] == "pending" || state["status"] == "running") {
		return
	}
	t.historyTool(part, key, turn, stamp)
	if idx, ok := t.toolCalls[[2]string{turn, call}]; ok {
		applyOpenCodeTool(&t.activities[idx], part)
	}
}

// openCodeCompared reads what OpenCode 1 compared for a message, by path.
func openCodeCompared(root string, message map[string]any) map[string]c.SourceControlDiff {
	files := map[string]c.SourceControlDiff{}
	for _, raw := range historyRows(chatProviderObject(message, "summary")["diffs"]) {
		row := accountObject(raw)
		path := turnFilePath(root, turnPatchPath(chatProviderString(row, "file", "path"), ""))
		added, hasAdded := row["additions"].(float64)
		deleted, hasDeleted := row["deletions"].(float64)
		if patch := chatProviderString(row, "patch"); path != "" && patch != "" && hasAdded && hasDeleted {
			files[path] = c.SourceControlDiff{Path: path, State: "patch", Patch: patch, Additions: new(int(added)), Deletions: new(int(deleted))}
		}
	}
	return files
}
