package runtime

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openAntigravityHistory reads the sessions of a Worktree through Antigravity
// itself, which starts with the first question it has to answer.
func openAntigravityHistory(config c.ProviderInstanceConfig, env map[string]string, home, cwd string) historyAdapter {
	var process *antigravityProcess
	finish := func() {}
	start := func(ctx context.Context) error {
		if process != nil {
			return nil
		}
		started, end, err := startAntigravityReader(ctx, config, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
		if err != nil {
			return err
		}
		process, finish = started, end
		return process.initialize(ctx)
	}
	return historyAdapter{
		close: func() { finish() },
		list: func(ctx context.Context) ([]historySession, error) {
			// Someone who never used Antigravity need not install it or sign in to
			// learn that it has no sessions.
			if folder := antigravityConversations(config, env, home); folder != "" {
				if entries, err := os.ReadDir(folder); errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0 {
					return nil, nil
				}
			}
			if err := start(ctx); err != nil {
				return nil, err
			}
			var listed struct {
				Sessions []struct{ SessionID, CWD, Title, UpdatedAt string } `json:"sessions"`
			}
			if err := process.call(ctx, "session/list", map[string]string{"cwd": cwd}, &listed); err != nil {
				return nil, err
			}
			var sessions []historySession
			for _, row := range listed.Sessions {
				if row.SessionID != "" && sameHistoryPath(row.CWD, cwd) {
					// It does not tell when a session began.
					updated := historyTime(row.UpdatedAt, historyEpoch)
					sessions = append(sessions, newHistorySession(row.SessionID, row.Title, config.DisplayName, updated, updated))
				}
			}
			return sessions, nil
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
			result.decodeAntigravityHistory(updates, antigravityDirectory(env, home))
			if result.nextOrdinal > maxHistoryItems {
				return result, errors.New("Provider transcript exceeds the supported import size.")
			}
			return result, nil
		},
	}
}

// decodeAntigravityHistory reads a session from what Antigravity reports as it
// loads it. That has no times, names no message of the user's, and leaves out
// images and the answers to questions.
func (t *historyTranscript) decodeAntigravityHistory(updates []map[string]any, directory string) {
	stamp := t.session.UpdatedAt
	turn, prompts, prompted := "prompt-0", 0, false
	plans, diffRows := map[string]int{}, map[string]int{}
	for i, update := range updates {
		text := chatProviderString(chatProviderObject(update, "content"), "text")
		kind := update["sessionUpdate"]
		if kind == "user_message_chunk" {
			prompts++
			item := "prompt-" + strconv.Itoa(prompts)
			// Text right after other text is a part of the same message, or the
			// message after one that got no reply. Nothing tells which.
			if !prompted {
				turn = item
			}
			before := len(t.messages)
			t.message("user", "assistant", text, item, turn, stamp, false)
			switch {
			case prompts == 1:
				t.setEditBoundary(before, "antigravity", "empty", "")
			case t.lastAssistant != "":
				t.setEditBoundary(before, "antigravity", "through-message", t.lastAssistant)
			}
			// A copy of the session can only end with a reply.
			prompted, t.lastAssistant = true, ""
			continue
		}
		switch kind {
		case "session_info_update":
			if title := limitHistoryText(chatProviderString(update, "title"), 160); title != "" {
				t.session.Title = title
			}
		case "agent_thought_chunk", "agent_message_chunk":
			prompted = false
			step, stream := chatProviderString(update, "messageId"), "assistant"
			if step != "" {
				t.lastAssistant = step
			}
			item := antigravityItem(t.session.id, step)
			if kind == "agent_thought_chunk" {
				item, stream = item+"/thought", "reasoning"
			}
			if last := len(t.messages) - 1; step != "" && last >= 0 && t.messages[last].ItemID == item {
				t.messages[last].Content += text
				continue
			}
			t.message("assistant", stream, text, item, turn, stamp, false)
		case "tool_call", "tool_call_update":
			prompted = false
			id, status := chatProviderString(update, "toolCallId"), chatProviderString(update, "status")
			if id == "" {
				id = historyItemID(update, i)
			}
			name, args := antigravityTool(update)
			name, path := cmp.Or(name, chatProviderString(update, "title")), antigravityToolPath(update)
			if status != "failed" && antigravityPlan(directory, path, args) {
				if status != "completed" {
					continue
				}
				// A plan written again in the same turn takes the place of the first.
				if index, ok := plans[turn+path]; ok {
					t.messages[index].Content = antigravityPlanText(update)
					continue
				}
				// Its item names the step before it, where a copy of the session can end.
				before := len(t.messages)
				t.message("assistant", "assistant", antigravityPlanText(update), antigravityItem(t.session.id, t.lastAssistant+"/"+id), turn, stamp, true)
				if len(t.messages) > before {
					plans[turn+path] = before
				}
				continue
			}
			if questions := antigravityQuestions(args); name == "ask_question" && status != "failed" && len(questions) > 0 {
				t.activity("user-input", id, turn, stamp, "unknown", map[string]any{"questions": questions})
				a := &t.activities[len(t.activities)-1]
				a.ToolCallID = id
				a.Interaction = projectChatInteraction(*a, "antigravity")
				continue
			}
			t.historyTool(map[string]any{"type": "tool", "name": name, "id": id, "input": args, "status": status}, id, turn, stamp)
			a := &t.activities[t.toolCalls[[2]string{turn, id}]]
			applyPiToolResult(a, antigravityToolResult(update))
			if a.Status != "done" {
				continue
			}
			for _, diff := range antigravityDiffs(update) {
				t.recordHistoryEdit(&diffRows, turn, stamp, chatProviderString(diff, "path"))
			}
		}
	}
}

// antigravityQuestions are the questions in a call of Antigravity's question tool.
func antigravityQuestions(args map[string]any) []any {
	questions := slices.Clone(historyRows(args["questions"]))
	for i, raw := range questions {
		question := accountObject(raw)
		questions[i] = map[string]any{"question": question["question"], "options": question["options"], "multiSelect": question["is_multi_select"]}
	}
	return questions
}
