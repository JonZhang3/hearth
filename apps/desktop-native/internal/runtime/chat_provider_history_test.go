package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestProviderHistoryUsesClaudeHomeAndImportsReadOnlyPlan(t *testing.T) {
	root := t.TempDir()
	cwd, defaultHome, configuredHome := filepath.Join(root, "work"), filepath.Join(root, "default"), filepath.Join(root, "configured")
	write := func(home, id, content string) {
		t.Helper()
		path := filepath.Join(home, ".claude", "projects", claudeProjectEscape.ReplaceAllString(cwd, "-"))
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, id+".jsonl"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	records := func(id, prompt string) string {
		var transcript string
		for _, row := range []struct {
			role, uuid string
			content    any
		}{
			{"user", "prompt", prompt},
			{"assistant", "plan", []any{map[string]any{"type": "tool_use", "name": "ExitPlanMode", "id": "plan-tool", "input": map[string]any{"plan": "# Historical plan"}}}},
			{"user", "ack", []any{map[string]any{"type": "tool_result", "tool_use_id": "plan-tool", "content": "Plan accepted"}}},
		} {
			raw, _ := json.Marshal(map[string]any{"type": row.role, "uuid": row.uuid, "sessionId": id, "cwd": cwd,
				"message": map[string]any{"role": row.role, "content": row.content}})
			transcript += string(raw) + "\n"
		}
		return transcript
	}
	write(defaultHome, "foreign", records("foreign", "Another account's prompt"))
	write(configuredHome, "owned", records("owned", "Owned prompt"))
	config := c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude", DisplayName: "Claude", BinaryPath: "claude", HomePath: &configuredHome,
		LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage("{}")}
	env, err := BuildProviderEnvironment(config, map[string]string{"HOME": defaultHome}, nil, defaultHome, cwd)
	if err != nil {
		t.Fatal(err)
	}
	adapter := fileProviderHistory(config, env, defaultHome, cwd)
	rows, err := adapter.list(context.Background())
	if err != nil || len(rows) != 1 || rows[0].id != "owned" {
		t.Fatalf("Claude history crossed homes: %+v, %v", rows, err)
	}
	history, err := adapter.read(context.Background(), rows[0])
	if err != nil || len(history.messages) != 2 || !history.messages[1].ProposedPlan ||
		history.messages[1].Content != "# Historical plan" || len(history.activities) != 0 {
		t.Fatalf("Claude history lost the Plan or retained its raw tool blocks: %+v, %v", history, err)
	}
}

func TestProviderHistoryOpenCodeKeepsOptionalSessionActivities(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	for _, failed := range []string{"", "diff", "todo"} {
		t.Run("unavailable="+failed, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodGet || request.URL.Query().Get("directory") != root {
					t.Error("history request is outside the owning Workspace or is not read-only")
					http.Error(w, "invalid request", http.StatusBadRequest)
					return
				}
				switch request.URL.Path {
				case "/session/owned":
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "owned", "directory": root, "title": "Imported"})
				case "/session/owned/message":
					_, _ = w.Write([]byte(`[{"info":{"id":"first","role":"user"},"parts":[{"type":"text","text":"Owned prompt"}]}]`))
				case "/session/owned/diff":
					if failed == "diff" {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(`[{"file":"main.go","before":"before","after":"after"}]`))
				case "/session/owned/todo":
					if failed == "todo" {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(`[{"id":"task","content":"Review change","status":"completed"}]`))
				default:
					http.NotFound(w, request)
				}
			}))
			defer server.Close()
			adapter, err := openOpenCodeHistory(context.Background(), c.ProviderInstanceConfig{ServerURL: &server.URL}, nil, root)
			if err != nil {
				t.Fatal(err)
			}
			defer adapter.close()
			history, err := adapter.read(context.Background(), historySession{id: "owned", cursor: "owned"})
			if err != nil || len(history.messages) != 1 || history.messages[0].Content != "Owned prompt" {
				t.Fatalf("optional activity request lost the transcript: %+v, %v", history, err)
			}
			var hasDiff, hasSteps bool
			for _, activity := range history.activities {
				if changes, ok := activity.Payload["changes"].([]any); ok && len(changes) == 1 {
					hasDiff = accountObject(changes[0])["path"] == "main.go" && accountObject(changes[0])["after"] == "after"
				}
				var steps []c.ChatTaskStep
				if activity.Kind == "plan" && json.Unmarshal(activity.Steps, &steps) == nil && len(steps) == 1 {
					hasSteps = steps[0].Title == "Review change" && steps[0].Status == "completed"
				}
			}
			if hasDiff != (failed != "diff") || hasSteps != (failed != "todo") {
				t.Fatalf("unexpected optional history projection: %+v", history.activities)
			}
		})
	}
}

// Import must bind the Provider cursor and transcript to one durable Chat.
// A repeated import, external history update and app restart cannot fork it,
// overwrite a newer draft, or make a historic plan executable.
func TestProviderHistoryImportSynchronizesAndResumesTheSameCodexSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Fixture app server uses a POSIX shell.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := t.TempDir()
	dbPath := filepath.Join(root, "history.sqlite")
	cwd := filepath.Join(root, "workspace")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(root, "codex")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"method":"initialize"'*) value='{}';;
		*'"method":"thread/list"'*) value=$(/bin/cat "$CODEX_HOME/list.json");;
		*'"method":"thread/read"'*) value=$(/bin/cat "$CODEX_HOME/thread.json");;
		*'"method":"thread/resume"'*'"threadId":"native-owned"'*) value='{"thread":{"id":"native-owned"}}'; printf owned > "$CODEX_HOME/resumed";;
		*'"method":"turn/start"'*'"threadId":"native-owned"'*) value='{"turn":{"id":"continued-turn"}}';;
		*) continue;;
	esac
	id=${line#*'"id":'}
	id=${id%%,*}
	printf '{"id":%s,"result":%s}\n' "$id" "$value"
	case "$line" in
		*'"method":"turn/start"'*)
			printf ready > "$CODEX_HOME/turn-started"
			while [ ! -f "$CODEX_HOME/finish-turn" ]; do /bin/sleep 0.01; done
			printf '%s\n' '{"method":"item/completed","params":{"threadId":"native-owned","turnId":"continued-turn","item":{"id":"answer","type":"agentMessage","text":"Resumed answer"}}}'
			printf '%s\n' '{"method":"turn/completed","params":{"threadId":"native-owned","turn":{"id":"continued-turn","status":"completed"}}}';;
	esac
done
`
	if err := os.WriteFile(filename, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(root, file), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const ts = "2026-11-18T12:00:00.000Z"
	row := map[string]any{"id": "native-owned", "cwd": cwd, "createdAt": ts, "updatedAt": ts, "name": "Imported history", "model": "fixture"}
	foreign := map[string]any{"id": "native-foreign", "cwd": root, "createdAt": ts, "updatedAt": ts, "name": "Other project"}
	write("list.json", map[string]any{"data": []any{row, foreign}})
	writeTranscript := func(extra bool) {
		turns := []map[string]any{{"id": "turn-one", "startedAt": ts, "items": []any{
			map[string]any{"id": "prompt", "type": "userMessage", "content": []any{map[string]string{"type": "text", "text": "Historical prompt"}}},
			map[string]any{"id": "outline", "type": "plan", "text": "Historical plan"},
			map[string]any{"id": "terminal", "type": "commandExecution", "command": "fixture", "aggregatedOutput": "archived output"},
		}}}
		if extra {
			turns = append(turns, map[string]any{"id": "turn-external", "items": []any{map[string]string{"id": "external", "type": "agentMessage", "text": "Written before first send"}}})
		}
		thread := map[string]any{"id": "native-owned", "cwd": cwd, "updatedAt": ts, "turns": turns}
		write("thread.json", map[string]any{"thread": thread})
	}
	writeTranscript(false)
	t.Setenv("HEARTH_FIXTURE_CODEX_HOME", root)
	unresolvedHome := filepath.Join(root, "unused-home")
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: filename, HomePath: &unresolvedHome,
		EnvironmentVariables: json.RawMessage(`{"CODEX_HOME":"HEARTH_FIXTURE_CODEX_HOME"}`), LaunchArgs: []string{}}
	start := func(seed bool) (*ChatService, *SQLiteStorage, func()) {
		t.Helper()
		db, err := OpenSQLiteStorage(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if seed {
			seedSQLiteWorkspaces(t, db, "history-workspace")
			sqliteExec(t, db, "UPDATE workspaces SET path=? WHERE id='history-workspace'", cwd)
			binding, _ := json.Marshal(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: cwd, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: ts, UpdatedAt: ts})
			sqliteExec(t, db, "UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'", string(binding), cwd)
			if err = db.UpsertProvider(config); err != nil {
				t.Fatal(err)
			}
		}
		registry, err := NewProviderRegistryState(db, []c.ProviderInstanceConfig{config}, "en")
		if err != nil {
			t.Fatal(err)
		}
		ready := codexProbeBase(config)
		ready.Status, ready.Installed, ready.Auth.Status = "ready", true, "authenticated"
		ready.Models = []c.ProviderModel{{ID: "fixture", Name: "Fixture", IsDefault: true, Availability: "available", ReasoningEfforts: []string{}, ServiceTiers: []string{}}}
		adapter := &ProviderProbeAdapter{InstanceID: "codex", Checking: func() c.ProviderSnapshot { return codexProbeBase(config) }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return ready, nil }}
		if err = registry.ReplaceAdapter(config, adapter, nil); err != nil {
			t.Fatal(err)
		}
		if _, err = registry.ProbeTasks().Probe(ctx, adapter); err != nil {
			t.Fatal(err)
		}
		sessions, err := NewSessionSnapshotStore(db, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		bus, err := NewRuntimeEventBus("history-test")
		if err != nil {
			t.Fatal(err)
		}
		bus.On(func(event c.RuntimeEventEnvelope) {
			if changed := event.Event.ChatUpdated; changed != nil {
				// Production observers may load the accepted Workspace while
				// consuming an import event.
				if _, err := sessions.GetWorkspace(changed.WorkspaceID); err != nil {
					t.Error(err)
				}
			}
		})
		service := NewChatService(db, sessions, bus, registry, NewWorkspaceResources())
		return service, db, func() {
			service.Close()
			bus.Close()
			if err := sessions.Close(); err != nil {
				t.Error(err)
			}
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		}
	}
	service, db, shutdown := start(true)
	closed := false
	defer func() {
		if !closed {
			shutdown()
		}
	}()
	list, err := service.listProviderHistory(ctx, "history-workspace")
	if err != nil || len(list.Failures) != 0 || len(list.Sessions) != 1 {
		t.Fatalf("Workspace history included a foreign session or failed discovery: %+v, %v", list, err)
	}
	session := list.Sessions[0]
	workspace, err := service.sessions.GetWorkspace("history-workspace")
	if err != nil {
		t.Fatal(err)
	}
	input := c.ProviderHistoryRequest{WorkspaceID: workspace.WorkspaceID, ProviderInstanceID: "codex", SessionKey: session.SessionKey, TargetGroupID: workspace.FocusedGroupID, TabID: "import-one"}
	preview, err := service.previewProviderHistory(ctx, input)
	if err != nil || preview.FirstPrompt == nil || preview.FirstPrompt.Content != "Historical prompt" {
		t.Fatalf("unexpected preview: %+v %v", preview, err)
	}
	foreignInput := input
	foreignInput.SessionKey = historyKey{ID: "native-foreign"}.encode()
	if _, err = service.previewProviderHistory(ctx, foreignInput); err == nil {
		t.Fatal("foreign history key was accepted")
	}
	imported, err := service.importProviderHistory(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	id := imported.Snapshot.Thread.ID
	if len(imported.Snapshot.Messages) != 2 || len(imported.Snapshot.Activities) != 1 || imported.Snapshot.ActivePlan != nil {
		t.Fatal("import lost transcript content or created a live plan")
	}
	// Two restores for the same native transcript must never create a second
	// Hearth thread or an extra tab.
	races := make(chan error, 2)
	for _, tabID := range []string{"concurrent-restore-a", "concurrent-restore-b"} {
		go func() {
			request := input
			request.TabID = tabID
			result, err := service.importProviderHistory(ctx, request)
			if err == nil && (result.Snapshot.Thread.ID != id || len(result.WorkspaceSession.Tabs) != 1) {
				err = errors.New("concurrent restore changed thread or tab ownership")
			}
			races <- err
		}()
	}
	for range 2 {
		if err := <-races; err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: id, Draft: "Retained draft", ExpectedDraftRevision: 0}); err != nil {
		t.Fatal(err)
	}
	shutdown()
	closed = true
	writeTranscript(true)
	service, db, shutdown = start(false)
	closed = false
	input.TabID = "import-two"
	repeated, err := service.importProviderHistory(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Snapshot.Thread.ID != id || repeated.Snapshot.Thread.Draft != "Retained draft" || len(repeated.Snapshot.Messages) != 3 || len(repeated.WorkspaceSession.Tabs) != 1 {
		t.Fatal("repeat import lost the original Chat or draft")
	}
	// The browse window can advance independently of the saved resume cursor.
	write("list.json", map[string]any{"data": []any{foreign}})
	if _, err = service.StartTurn(c.ChatSendInput{ThreadID: id, CommandID: "first-send", MessageID: "first-native-message", CreatedAt: ts, Content: "Continue from the imported transcript."}); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "turn-started")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the isolated Codex turn did not start", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	roots := service.resources.processRoots()
	if len(roots) != 1 {
		t.Fatalf("the running Chat App Server had no unambiguous resource owner: %+v", roots)
	}
	for _, owner := range roots {
		if owner.workspace != input.WorkspaceID {
			t.Fatalf("the Chat App Server was attributed to %q, want %q", owner.workspace, input.WorkspaceID)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "finish-turn"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for {
		snapshot, err := db.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Thread.Status != "running" {
			if !slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool { return message.Content == "Resumed answer" }) ||
				!slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool { return message.Content == "Written before first send" }) {
				t.Fatalf("continuation did not retain the imported transcript and new reply: %+v", snapshot.Thread.LatestTurn)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err = os.Stat(filepath.Join(root, "resumed")); err != nil {
		t.Fatal("turn did not resume the owned native cursor", err)
	}

	// Chats created in Hearth predate the import ledger. A stale client that
	// still submits their history key must reopen that Chat without copying it.
	ordinary, err := service.CreateTab(c.ChatTabCreateInput{
		WorkspaceID: input.WorkspaceID, TabID: "ordinary-tab", TargetGroupID: input.TargetGroupID, OpenMode: "pinned",
	})
	if err != nil {
		t.Fatal(err)
	}
	ordinaryID := ordinary.Snapshot.Thread.ID
	ordinaryRef := chatNativeSession{ThreadID: ordinaryID, Provider: "codex", ProviderInstanceID: "codex", CWD: cwd, Status: "ready", UpdatedAt: ts}
	ordinaryRef.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"codex", "native-chat"}
	if err = db.writeChatNativeSession(&ordinaryRef); err != nil {
		t.Fatal(err)
	}
	createdInHearth := map[string]any{"id": "native-chat", "cwd": cwd, "createdAt": ts, "updatedAt": ts}
	unowned := map[string]any{"id": "native-unowned", "cwd": cwd, "createdAt": ts, "updatedAt": ts}
	write("list.json", map[string]any{"data": []any{row, createdInHearth, unowned, foreign}})
	list, err = service.listProviderHistory(ctx, input.WorkspaceID)
	if err != nil || len(list.Failures) != 0 || len(list.Sessions) != 3 {
		t.Fatalf("history discovery: %+v, %v", list, err)
	}
	for _, session := range list.Sessions {
		native, err := parseHistoryKey(session.SessionKey)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"native-owned": id, "native-chat": ordinaryID, "native-unowned": ""}[native.ID]
		if session.ImportedThreadID != want {
			t.Errorf("unexpected Hearth owner for %s: got %q, want %q", native.ID, session.ImportedThreadID, want)
		}
	}
	write("thread.json", map[string]any{"thread": map[string]any{"id": "native-chat", "cwd": cwd, "turns": []any{}}})
	input.SessionKey, input.TabID = (historyKey{ID: "native-chat"}).encode(), "stale-import"
	reopened, err := service.importProviderHistory(ctx, input)
	if err != nil || reopened.Snapshot.Thread.ID != ordinaryID || len(reopened.WorkspaceSession.Tabs) != 2 {
		t.Fatalf("stale import did not reuse the original Chat: %+v, %v", reopened, err)
	}
}

// The same Codex cursor in a different account must remain available. Pi
// ownership uses the transcript path that its existing Chat will resume.
func TestProviderHistoryOwnersRespectAccountAndResumeCursor(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, db, "history")
	const account = "a1111111-1111-4111-8111-111111111111"
	piPath := filepath.Join(t.TempDir(), "session.jsonl")
	for _, fixture := range []struct {
		thread, instance, cursor, account string
	}{
		{"system-chat", "codex", "same-cursor", "null"},
		{"managed-chat", "codex", "same-cursor", `"` + account + `"`},
		{"pi-chat", "pi", piPath, "null"},
	} {
		seedSQLiteThread(t, db, "history", fixture.thread, nil)
		session := chatNativeSession{
			ThreadID: fixture.thread, Provider: fixture.instance, ProviderInstanceID: fixture.instance,
			ProviderAccountID: json.RawMessage(fixture.account), UpdatedAt: chatNow(),
		}
		session.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{fixture.instance, fixture.cursor}
		if err := db.writeChatNativeSession(&session); err != nil {
			t.Fatal(err)
		}
	}
	codex := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex"}
	system, err := db.historyOwners(codex, "")
	if err != nil || system["same-cursor"] != "system-chat" {
		t.Fatalf("system history lost its account scope: %v %v", system, err)
	}
	managed, err := db.historyOwners(codex, account)
	if err != nil || managed["same-cursor"] != "managed-chat" {
		t.Fatalf("managed history lost its account scope: %v %v", managed, err)
	}
	pi, err := db.historyOwners(c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi"}, "")
	if err != nil || historyOwner(pi, "pi", historySession{id: "pi-session-id", cursor: piPath}) != "pi-chat" {
		t.Fatalf("Pi history did not resolve its file resume cursor: %v %v", pi, err)
	}
}
