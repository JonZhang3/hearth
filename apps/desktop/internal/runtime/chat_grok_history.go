package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openGrokHistory reads the sessions of a Worktree through Grok itself, which starts
// with the first question it has to answer.
func openGrokHistory(config c.ProviderInstanceConfig, env map[string]string, home, cwd string) historyAdapter {
	var process *grokProcess
	finish := func() {}
	start := func(ctx context.Context) error {
		if process != nil {
			return nil
		}
		started, end, err := startGrokReader(ctx, config, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
		if err != nil {
			return err
		}
		process, finish = started, end
		return nil
	}
	return historyAdapter{
		close: func() { finish() },
		list: func(ctx context.Context) ([]historySession, error) {
			// Someone who never used Grok need not install it to learn that it has
			// no sessions.
			if _, err := os.Stat(filepath.Join(grokDirectory(env, home, cwd), "sessions")); errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			if err := start(ctx); err != nil {
				return nil, err
			}
			var sessions []historySession
			params := map[string]string{"cwd": cwd}
			for {
				var listed struct {
					Sessions   []struct{ SessionID, CWD, Title, UpdatedAt string } `json:"sessions"`
					NextCursor string                                              `json:"nextCursor"`
				}
				if err := process.call(ctx, "session/list", params, &listed); err != nil {
					return nil, err
				}
				for _, row := range listed.Sessions {
					if row.SessionID != "" && sameHistoryPath(row.CWD, cwd) {
						// It does not tell when a session began.
						updated := historyTime(row.UpdatedAt, historyEpoch)
						sessions = append(sessions, newHistorySession(row.SessionID, row.Title, config.DisplayName, updated, updated))
					}
				}
				if listed.NextCursor == "" || listed.NextCursor == params["cursor"] || len(listed.Sessions) == 0 {
					return sessions, nil
				}
				params["cursor"] = listed.NextCursor
			}
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			result := historyTranscript{session: session, worktreePath: cwd}
			result.session.ProviderKind = config.Kind
			if err := start(ctx); err != nil {
				return result, err
			}
			updates, err := process.load(ctx, cwd, session.id)
			if err != nil {
				return result, err
			}
			result.session.ModelID = process.option("model").CurrentValue
			result.lastUsedModelID = result.session.ModelID
			result.decodeGrokHistory(updates)
			if result.nextOrdinal > maxHistoryItems {
				return result, errors.New("Provider transcript exceeds the supported import size.")
			}
			return result, nil
		},
	}
}

// decodeGrokHistory reads a session from what Grok reports as it loads it. That leaves
// out images.
func (t *historyTranscript) decodeGrokHistory(updates []map[string]any) {
	stamp := t.session.UpdatedAt
	texts, turn := grokTexts{session: t.session.id}, "prompt-0"
	first, plan := true, ""
	plans, diffRows := map[string]int{}, map[string]int{}
	background := map[string]int{} // Commands that go on after their tool call, by ID.
	defer func() {
		for _, index := range background {
			t.activities[index].Status = "unknown" // The session does not tell how they ended.
		}
	}()
	for i, update := range updates {
		content := chatProviderObject(update, "content")
		text, meta := chatProviderString(content, "text"), chatProviderObject(update, "_meta")
		kind := update["sessionUpdate"]
		if kind == "user_message_chunk" {
			texts.end()
			index, numbered := meta["promptIndex"].(float64)
			// Hearth's messages into a running turn have their own ID where the
			// session numbers them, and a mark where it does not.
			steer := meta["interjection"] == true || strings.HasPrefix(chatProviderString(meta, "messageId"), grokSteerPrefix)
			item := "prompt-" + strconv.Itoa(int(index))
			if !numbered {
				item = "message-" + strconv.Itoa(i) // Such as a command, or a message into a turn.
				text = cmp.Or(chatProviderString(chatProviderObject(content, "_meta"), "displayText"), text)
			}
			// A turn that Grok began by itself goes on with the last one, unless it has
			// a number.
			if !steer && (numbered || meta["hideFromScrollback"] != true) {
				turn, texts.count = item, 0
				if numbered {
					texts.prompt = int(index)
				}
			}
			if meta["hideFromScrollback"] == true {
				continue // Grok began this turn itself, such as after a command ended.
			}
			before := len(t.messages)
			t.message("user", "assistant", text, item, turn, stamp, false)
			switch {
			case !numbered:
			case first:
				t.setEditBoundary(before, "grok", "empty", "")
			default:
				t.setEditBoundary(before, "grok", "before-prompt", strconv.Itoa(int(index)))
			}
			first = false
			continue
		}
		switch kind {
		case "session_info_update":
			if title := limitHistoryText(chatProviderString(update, "title"), 160); title != "" {
				t.session.Title = title
			}
		case "agent_thought_chunk", "agent_message_chunk":
			label, stream := "reply", "assistant"
			if kind == "agent_thought_chunk" {
				label, stream = "thought", "reasoning"
			}
			item, shown := texts.add(label, text)
			if shown == "" {
				continue
			}
			if last := len(t.messages) - 1; last >= 0 && t.messages[last].ItemID == item {
				t.messages[last].Content += shown
				continue
			}
			t.message("assistant", stream, shown, item, turn, stamp, false)
		case "task_completed":
			end := grokBackgroundEnd(grokReport{Update: update})
			if index, known := background[end.TaskID]; known {
				end.settle(&t.activities[index])
				t.activities[index].UpdatedAt = stamp
				delete(background, end.TaskID)
			}
		case "plan":
			t.grokTasks(plans, turn, stamp, update["entries"])
		case "tool_call", "tool_call_update":
			texts.end()
			id, status := chatProviderString(update, "toolCallId"), chatProviderString(update, "status")
			if id == "" {
				id = historyItemID(update, i)
			}
			name, args := grokTool(update)
			switch {
			case grokPlanTool(name):
				// One kind of Grok gives the plan with the call. The other wrote
				// it into a file before.
				if name != "exit_plan_mode" {
					plan = ""
					for _, block := range historyRows(update["content"]) {
						plan += chatProviderString(chatProviderObject(accountObject(block), "content"), "text")
					}
				}
				t.message("assistant", "assistant", grokPlanText(plan), grokPlanItem(id), turn, stamp, true)
				continue
			case grokPlanFile(chatProviderString(args, "file_path")):
				for _, diff := range grokDiffs(update) {
					if old := chatProviderString(diff, "oldText"); old != "" {
						plan = strings.Replace(plan, old, chatProviderString(diff, "newText"), 1)
					} else {
						plan = chatProviderString(diff, "newText")
					}
				}
				continue
			case name == "ask_user_question" && status != "failed":
				t.activity("user-input", id, turn, stamp, "unknown", map[string]any{"questions": historyRows(args["questions"])})
				a := &t.activities[len(t.activities)-1]
				a.ToolCallID = id
				a.Interaction = projectChatInteraction(*a, "grok")
				applyGrokAnswers(a, chatProviderObject(update, "rawOutput"))
				continue
			case grokHiddenTool(name, args) && status != "failed":
				continue
			}
			t.historyTool(map[string]any{"type": "tool", "name": name, "id": id, "input": args, "status": status}, id, turn, stamp)
			a := &t.activities[t.toolCalls[[2]string{turn, id}]]
			result := grokToolResult(update)
			applyPiToolResult(a, result)
			if task := grokBackgroundTask(result); task != "" {
				startBackground(a, task)
				background[task] = t.toolCalls[[2]string{turn, id}]
			}
			if a.Status != "done" {
				continue
			}
			for _, path := range grokEditedFiles(name, update) {
				t.recordHistoryEdit(&diffRows, turn, stamp, path)
			}
		}
	}
}

// applyGrokAnswers shows what the user answered to the questions of a, in their order.
func applyGrokAnswers(a *c.ChatActivity, output map[string]any) {
	var asked struct{ Questions []c.ChatQuestion }
	_ = json.Unmarshal(a.Interaction, &asked)
	given := historyRows(chatProviderObject(output, "UserAnswered")["answers"])
	answers := map[string][]string{}
	for i, question := range asked.Questions {
		if i >= len(given) {
			break
		}
		for _, picked := range historyRows(accountObject(given[i])["picked"]) {
			if text, ok := picked.(string); ok {
				answers[question.ID] = append(answers[question.ID], text)
			}
		}
	}
	if len(answers) > 0 {
		a.Payload["answers"], a.Status = answers, "resolved"
	}
}

// grokTasks records the list of tasks of a turn, whose later states replace the first.
func (t *historyTranscript) grokTasks(plans map[string]int, turn, stamp string, entries any) {
	raw, _ := json.Marshal(entries)
	steps := decodeChatTaskSteps(raw)
	if len(steps) == 0 {
		return
	}
	index, known := plans[turn]
	if !known {
		index = len(t.activities)
		plans[turn] = index
		t.activity("plan", "tasks:"+turn, turn, stamp, "done", map[string]any{})
	}
	a := &t.activities[index]
	a.Steps, _ = json.Marshal(steps)
	a.Title, a.EventType = "Tasks", "grok.todo.updated"
}
