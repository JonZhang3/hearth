package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A child gets what the user wrote in the Chat they started, which the agent that hands
// over the task may have left out, with the attachments of the request at hand. It gets
// nothing twice, nothing another agent wrote, and no secret.
func TestChildGetsWhatTheUserWrote(t *testing.T) {
	t.Parallel()
	db, _, service := sqliteChatFixture(t, "ws")
	seedSQLiteThread(t, db, "ws", "main", map[string]any{
		"status": "running", "activeTurnId": "now", "nextOrdinal": 100,
		"latestTurn": c.ChatLatestTurn{TurnID: "now", State: "running"},
	})
	attach := func(name string) c.ChatAttachment {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte("contents of "+name), 0o600); err != nil {
			t.Fatal(err)
		}
		item, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: "main", Name: name, Path: path})
		if err != nil {
			t.Fatal(err)
		}
		return *item
	}
	ordinal := 0
	write := func(message c.ChatMessage, document map[string]any) {
		t.Helper()
		ordinal++
		message.ThreadID, message.Ordinal, message.Role = "main", ordinal, "user"
		if message.Source == "" {
			message.Source = "user"
		}
		if message.Status == "" {
			message.Status = "done"
		}
		if document != nil {
			message.Document, _ = json.Marshal(document)
		}
		if err := db.mutateChat("main", func(_ *c.ChatThread, w *chatWrite) error { w.Messages = append(w.Messages, message); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	write(c.ChatMessage{ID: "goal", LogicalTurnID: "before", Content: "Build the report. Never touch <main>."}, map[string]any{"files": []c.ChatAttachment{attach("old.txt")}})
	write(c.ChatMessage{ID: "lost", LogicalTurnID: "before", Content: "it failed", Status: "failed"}, nil)
	write(c.ChatMessage{ID: "notice", LogicalTurnID: "before", Content: "an agent reports", Source: "agent-notification"}, nil)
	write(c.ChatMessage{ID: "briefed", LogicalTurnID: "before", Content: "another agent's task"}, map[string]any{"userMessages": c.AgentUserMessages{Items: []c.AgentUserMessage{}}})
	interaction, _ := json.Marshal(map[string]any{"questions": []c.ChatQuestion{
		{ID: "format", Title: "Which format?", Options: []c.UserInputOption{{Label: "PDF file", Value: "pdf"}}}, {ID: "key", Title: "Which key?", Secret: true},
	}})
	ordinal++
	if err := db.mutateChat("main", func(_ *c.ChatThread, w *chatWrite) error {
		w.Activities = append(w.Activities, c.ChatActivity{ID: "question", ThreadID: "main", Ordinal: ordinal, Kind: "user-input", Status: "resolved", Interaction: interaction,
			Payload: map[string]any{"answers": map[string][]string{"format": {"pdf"}, "key": {"hunter2"}}}, CreatedAt: chatNow(), UpdatedAt: chatNow()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	gone := attach("gone.txt")
	if err := os.RemoveAll(filepath.Join(service.chatAttachmentDirectory("main"), gone.ID)); err != nil {
		t.Fatal(err)
	}
	write(c.ChatMessage{ID: "start", LogicalTurnID: "now", Content: "Start now"}, map[string]any{
		"files": []c.ChatAttachment{attach("numbers.csv"), gone},
		"contexts": []c.ChatFileContext{
			c.NewAgentReference("a", "codex", "", "", "Codex"), c.NewPluginReference("p", "notion", "account", "Notion"), c.NewChatReference("c", "other", "Older report"),
		},
	})

	// send makes the document of a message to a child and stores it there.
	send := func(parent, child string) (agentBrief, string) {
		t.Helper()
		raw, err := service.agentDocument(parent, child, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var brief agentBrief
		if err := json.Unmarshal(raw, &brief); err != nil {
			t.Fatal(err)
		}
		prompt, err := chatProviderPrompt(c.ChatSendInput{ThreadID: child, Content: "the task", Document: raw}, nil, c.ProviderInstanceConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.StartTurn(c.ChatSendInput{ThreadID: child, CommandID: chatNow() + child, MessageID: chatNow() + child, Content: "the task", Document: raw, Mode: c.ChatSendQueue, CreatedAt: chatNow()}); err != nil {
			t.Fatal(err)
		}
		return brief, prompt
	}
	working := map[string]any{"createdBy": "agent", "parentThreadId": "main", "status": "running", "providerInstanceId": "provider", "modelId": "model"}
	seedSQLiteThread(t, db, "ws", "child", working)
	brief, prompt := send("main", "child")
	at := -1
	for _, part := range []string{"the task", "Older report", "<user_messages>", "attachments=\"old.txt\">\nBuild the report. Never touch <main>.\n</message>",
		"<answer question=\"Which format?\">\nPDF file\n</answer>", "attachments=\"numbers.csv, gone.txt\">\nStart now", "</user_messages>"} {
		next := strings.Index(prompt, part)
		if next <= at {
			t.Fatalf("%q is missing or out of place:\n%s", part, prompt)
		}
		at = next
	}
	for _, part := range []string{"it failed", "an agent reports", "another agent's task", "hunter2", "Which key", "Notion", "create_agent"} {
		if strings.Contains(prompt, part) {
			t.Fatalf("the child should not get %q:\n%s", part, prompt)
		}
	}
	if len(brief.Files) != 1 || brief.Files[0].Name != "numbers.csv" || !service.chatAttachmentState("child", brief.Files[0]).Available {
		t.Fatalf("the child should have the file of this request: %+v", brief.Files)
	}

	// Later only what is new goes along, also what the last message still waiting had.
	if brief, prompt := send("main", "child"); len(brief.UserMessages.Items) != 0 || strings.Contains(prompt, "user_messages") || len(brief.Files) != 0 {
		t.Fatalf("the child got the same twice:\n%s", prompt)
	}
	write(c.ChatMessage{ID: "change", LogicalTurnID: "now", Content: "Make it blue"}, map[string]any{"files": []c.ChatAttachment{attach("blue.txt")}})
	if brief, _ := send("main", "child"); len(brief.UserMessages.Items) != 1 || brief.UserMessages.Items[0].ID != "change" || len(brief.Files) != 1 || brief.UserMessages.Omitted != 0 {
		t.Fatalf("the child should get what the user wrote since: %+v", brief)
	}

	// The newest words win, and long ones leave room for others.
	for i := range 4 {
		write(c.ChatMessage{ID: fmt.Sprint("long", i), LogicalTurnID: "now", Content: "begin" + strings.Repeat("字", 5_000) + fmt.Sprint("end", i)}, nil)
	}
	working["parentThreadId"] = "child"
	seedSQLiteThread(t, db, "ws", "grandchild", working)
	brief, prompt = send("child", "grandchild")
	if size := len([]rune(userMessagesPrompt(&brief.UserMessages))); size > userMessagesLimit+1_500 {
		t.Fatalf("the user's words take %d characters", size)
	}
	if brief.UserMessages.ThreadID != "main" {
		t.Fatalf("the words should name the Chat the user wrote them in: %q", brief.UserMessages.ThreadID)
	}
	if !strings.Contains(prompt, "end3") || !strings.Contains(prompt, "end2") || strings.Contains(prompt, "end1") || !strings.Contains(prompt, "characters omitted") || brief.UserMessages.Omitted != 6 {
		t.Fatalf("a grandchild should get the newest words of the user, and how many are missing: %d", brief.UserMessages.Omitted)
	}
}

// What a parent sends a child at work reaches the Turn it is in. That Turn's result
// settles all of its tasks and reaches the parent once. A parent whose words were not
// taken learns so, unless the child was stopped.
func TestTaskSentToAChildAtWorkIsNotLost(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, status, told string
		late               bool // The Provider confirms the message after the Turn ended.
		failure            error
	}{
		{name: "taken", status: "done"},
		{name: "taken as the Turn ends", status: "done", late: true},
		{name: "refused", status: "failed", told: "may not have received", failure: errors.New("no room")},
		{name: "stopped", status: "canceled", failure: errChatDirectStopped},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			storage := sqliteWorktreeFixture(t, "ws")
			bus, _ := NewRuntimeEventBus("agents")
			// The fabricated execution has no process, so the service is never closed.
			service := NewChatService(storage, sqliteChatViews(t, storage), bus, nil, NewWorktreeResources())
			parent := map[string]any{"status": "running", "activeTurnId": "owner", "nextOrdinal": 1, "latestTurn": c.ChatLatestTurn{TurnID: "owner", State: "running"}}
			seedSQLiteThread(t, storage, "ws", "parent", parent)
			seedSQLiteThread(t, storage, "ws", "child", map[string]any{
				"createdBy": "agent", "parentThreadId": "parent", "status": "running", "activeTurnId": "turn", "nextOrdinal": 1,
				"providerInstanceId": "provider", "modelId": "model", "latestTurn": c.ChatLatestTurn{TurnID: "turn", State: "running"},
			})
			storage.mu.Lock()
			err := errors.Join(storage.recordAgentTaskLocked("parent", "child", "first", "investigate", "owner"), storage.startAgentTaskLocked("child", "first"))
			storage.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			service.live["child"] = &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "child"}}
			snapshot, err := storage.ReadChatSnapshot("parent", 1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if result, err := service.promptAgent(&snapshot.Thread, "child", "use blue", "second"); err != nil || result.Disposition != "direct" {
				t.Fatalf("the message did not go to the child at work: %+v %v", result, err)
			}
			end := func() {
				t.Helper()
				if err := storage.mutateChat("child", func(thread *c.ChatThread, w *chatWrite) error {
					thread.Status, thread.LatestTurn.State = "idle", "done"
					w.Messages = append(w.Messages, c.ChatMessage{ID: "answer", ThreadID: "child", LogicalTurnID: "turn", Role: "assistant", Stream: "assistant", Content: "all done"})
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if test.late {
				end()
			}
			if err := service.settleDirect(service.direct["child"][0], "turn", test.failure, false); err != nil {
				t.Fatal(err)
			}
			if !test.late {
				end()
			}
			tasks := map[string]string{}
			var results []string
			rows, err := storage.conn.QueryContext(t.Context(), `SELECT command_id,kind,status,prompt FROM chat_agent_commands`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, kind, status, prompt string
				if err := rows.Scan(&id, &kind, &status, &prompt); err != nil {
					t.Fatal(err)
				}
				if kind == "notification" {
					results = append(results, prompt)
				} else {
					tasks[id] = status
				}
			}
			if tasks["first"] != "done" || tasks["second"] != test.status {
				t.Fatalf("the tasks ended as %v", tasks)
			}
			all := strings.Join(results, "\n")
			if strings.Count(all, "all done") != 1 || test.told == "" && len(results) != 1 || !strings.Contains(all, test.told) {
				t.Fatalf("the parent was told: %q", results)
			}
		})
	}
}
