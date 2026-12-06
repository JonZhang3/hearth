package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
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
			{"user", "prompt", []any{map[string]any{"type": "text", "text": prompt}, map[string]any{"type": "document", "title": "note.txt", "source": map[string]any{"type": "text", "data": "  original\r\n"}}}},
			{"assistant", "abandoned", "An abandoned branch must not become Chat history"},
			{"assistant", "plan", []any{map[string]any{"type": "tool_use", "name": "ExitPlanMode", "id": "plan-tool", "input": map[string]any{"plan": "# Historical plan"}}}},
			{"user", "ack", []any{map[string]any{"type": "tool_result", "tool_use_id": "plan-tool", "content": "Plan accepted"}}},
			{"user", "second", "Next question"},
			{"assistant", "answer", "Next answer"},
			{"assistant", "calls", []any{map[string]any{"type": "tool_use", "id": "A", "name": "Read"}, map[string]any{"type": "tool_use", "id": "B", "name": "Edit"}}},
			{"user", "results", []any{map[string]any{"type": "tool_result", "tool_use_id": "B", "is_error": true}, map[string]any{"type": "tool_result", "tool_use_id": "A", "content": "text"}}},
			{"user", "third", "Try again"},
			{"assistant", "error", "API error"},
		} {
			parent := map[string]string{"abandoned": "prompt", "plan": "prompt", "ack": "plan", "second": "ack", "answer": "second", "calls": "answer", "results": "calls", "third": "results", "error": "third"}[row.uuid]
			raw, _ := json.Marshal(map[string]any{"type": row.role, "uuid": row.uuid, "parentUuid": parent, "sessionId": id, "cwd": cwd,
				"message": map[string]any{"role": row.role, "content": row.content, "model": map[string]string{"abandoned": "other", "plan": "A", "answer": "B", "error": "<synthetic>"}[row.uuid]}})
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
	if err != nil || len(history.messages) != 6 || !history.messages[1].ProposedPlan ||
		history.messages[1].Content != "# Historical plan" || len(history.activities) != 3 {
		t.Fatalf("Claude history lost the Plan or retained its raw tool blocks: %+v, %v", history, err)
	}
	assertStoredCallOrder(t, &c.ChatThreadSnapshot{Activities: history.activities}, "second", []string{"A", "B"}, []string{"done", "failed"})
	if len(history.files) != 1 {
		t.Fatal("missing original Claude document")
	}
	file, e := history.files[0].content()
	if e != nil || string(file.Data) != "  original\r\n" {
		t.Fatal("Claude document text changed", e)
	}
	if _, ok := history.activities[0].Payload["data"]; ok {
		t.Fatal("document bytes were persisted in the activity")
	}
	if rows[0].ModelID != "B" || history.lastUsedModelID != "B" || history.session.ModelID != "B" || history.messages[5].Content != "API error" {
		t.Fatal("synthetic error lost its content or replaced the last real model")
	}
	if history.messages[0].AcceptedModelID != "A" || history.messages[2].AcceptedModelID != "B" || history.messages[4].AcceptedModelID != "" {
		t.Fatal("imported prompts did not retain the model evidence for their own turn")
	}

}

// A Pi model picker change alone does not establish which model answered a prompt.
func TestPiHistoryForkUsesOnlyReportedReplyModels(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "history.jsonl")
	data := fmt.Sprintf(`{"type":"session","id":"session","cwd":%q}
{"type":"message","id":"u1","message":{"role":"user","content":"first"}}
{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","provider":"provider","model":"one","content":"first answer"}}
{"type":"message","id":"tools","parentId":"a1","message":{"role":"assistant","model":"one","provider":"provider","content":[{"type":"toolCall","id":"A","name":"read"},{"type":"toolCall","id":"B","name":"edit"}]}}
{"type":"message","id":"exitB","parentId":"tools","message":{"role":"toolResult","toolCallId":"B","toolName":"edit","isError":true,"content":[]}}
{"type":"message","id":"exitA","parentId":"exitB","message":{"role":"toolResult","toolCallId":"A","toolName":"read","isError":false,"content":[]}}
{"type":"model_change","id":"pick","parentId":"exitA","provider":"provider","modelId":"two"}
{"type":"message","id":"u2","parentId":"pick","message":{"role":"user","content":"second"}}
{"type":"message","id":"a2","parentId":"u2","message":{"role":"assistant","content":"unknown model"}}
`, root)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	history, err := scanHistoryFile(t.Context(), path, root, c.ProviderInstanceConfig{Kind: "pi"}, false)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredCallOrder(t, &c.ChatThreadSnapshot{Activities: history.activities}, "u1", []string{"A", "B"}, []string{"done", "failed"})
	if len(history.messages) != 4 || history.messages[0].AcceptedModelID != "provider/one" || history.messages[2].AcceptedModelID != "" {
		t.Fatalf("import attributed a prompt to the wrong model: %+v", history.messages)
	}
}

// A final read-only turn must not inherit the whole session's diff or todo list.
func TestOpenCodeImportKeepsChangesOnTheirOwningPrompt(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("directory") != root {
			http.Error(w, "outside worktree", 400)
			return
		}
		switch r.URL.Path {
		case "/session/owned":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "owned", "directory": root})
		case "/session/owned/message":
			_, _ = w.Write([]byte(`[
 {"info":{"id":"first","role":"user","summary":{"diffs":[{"file":"main.go","additions":1,"patch":"@@ change"}]}},"parts":[{"type":"text","text":"Edit"}]},
 {"info":{"id":"answer","role":"assistant","parentID":"first","providerID":"test","modelID":"fast"},"parts":[{"type":"tool","callID":"A","tool":"bash","state":{"status":"running"}},{"type":"tool","callID":"B","tool":"bash","state":{"status":"completed","output":"bad","metadata":{"exit":3}}}]},
 {"info":{"id":"last","role":"user","summary":{"diffs":[]}},"parts":[{"type":"text","text":"Explain"}]},
 {"info":{"id":"reply","role":"assistant","parentID":"last"},"parts":[{"type":"patch","files":["stale.txt"]},{"type":"text","text":"OK"}]}]`))
		default:
			t.Errorf("unexpected history read %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	adapter, err := (&ChatService{}).openOpenCodeHistory(t.Context(), c.ProviderInstanceConfig{ServerURL: &server.URL}, nil, root)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.close()
	h, err := adapter.read(t.Context(), historySession{id: "owned", cursor: "owned"})
	if err != nil {
		t.Fatal(err)
	}
	assertStoredCallOrder(t, &c.ChatThreadSnapshot{Activities: h.activities}, "first", []string{"A", "B"}, []string{"unknown", "failed"})
	if len(h.activities) != 3 || len(h.messages) != 3 || h.activities[1].Payload["exitCode"] != float64(3) || h.activities[1].Detail != "bad" || len(h.turnDiffs["first"]) != 1 || h.turnDiffs["first"][0].Path != "main.go" || len(h.turnDiffs["last"]) != 0 || h.activities[2].TurnID != "first" {
		t.Fatalf("incorrect turn attribution: %+v", h)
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
	cwd := filepath.Join(root, "worktree")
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
		*'"method":"thread/archive"'*'"threadId":"native-owned"'*)
			id=${line#*'"id":'}
			id=${id%%,*}
			printf '{"id":%s,"error":{"code":-32600,"message":"thread native-owned already has an active writer"}}\n' "$id"
			continue;;
		*'"method":"thread/resume"'*'"threadId":"native-owned"'*) endpoint=${line#*'"url":"http://'}; origin=http://${endpoint%%/*}; value='{"thread":{"id":"native-owned"}}'; printf owned > "$CODEX_HOME/resumed";;
		*'"method":"mcpServerStatus/list"'*) name=${line#*'"serverName":"'}; name=${name%%'"'*}; value='{"data":[{"name":"'$name'","httpOrigin":"'$origin'","runtimeStatus":"ready"}]}';;
		*'"method":"turn/start"'*'"threadId":"native-owned"'*) value='{"turn":{"id":"continued-turn"}}';;
		*'"method":"turn/steer"'*'"clientUserMessageId":"direct-native-message"'*'"expectedTurnId":"continued-turn"'*) value='{"turnId":"continued-turn"}';;
		*) continue;;
	esac
	id=${line#*'"id":'}
	id=${id%%,*}
	printf '{"id":%s,"result":%s}\n' "$id" "$value"
	case "$line" in
		*'"method":"turn/start"'*)
			printf '%s\n' '{"method":"item/started","params":{"threadId":"native-owned","turnId":"continued-turn","item":{"id":"direct-boundary-tool","type":"commandExecution","status":"inProgress","command":"fixture"}}}'
			printf ready > "$CODEX_HOME/turn-started";;
		*'"method":"turn/steer"'*)
			while [ ! -f "$CODEX_HOME/finish-turn" ]; do /bin/sleep 0.01; done
			printf '%s\n' '{"method":"item/completed","params":{"threadId":"native-owned","turnId":"continued-turn","item":{"id":"direct-boundary-tool","type":"commandExecution","status":"completed","command":"fixture","exitCode":0}}}'
			printf '%s\n' '{"method":"item/completed","params":{"threadId":"native-owned","turnId":"continued-turn","item":{"id":"native-user-item","clientId":"direct-native-message","type":"userMessage","content":[{"type":"text","text":"Add this while the tool runs."}]}}}'
            /bin/cat "$CODEX_HOME/sample-events"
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
	older := map[string]any{"id": "native-owned", "cwd": cwd, "updatedAt": "2026-11-17T12:00:00Z", "name": "Earlier title"}
	write("list.json", map[string]any{"data": []any{row, older, foreign}})
	imagePath := filepath.Join(root, "history.png")
	imageBytes := []byte("\x89PNG\r\n\x1a\nowned fixture")
	if err := os.WriteFile(imagePath, imageBytes, 0600); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(cwd, "report.bin")
	reportPart := map[string]string{"id": "saved-report", "type": "localFile", "filename": "report.bin", "path": reportPath}
	earlierPart := map[string]string{"id": "earlier-report", "type": "localFile", "filename": "report.bin", "path": filepath.Join(root, "report.bin")}
	// The same provider result must retain its status, file and ordered content
	// whether imported from thread/read or observed during the continued turn.
	toolSamples := []map[string]any{
		{"id": "browse-command", "type": "commandExecution", "status": "completed", "command": "ls && cat README.md && cat README.md && rg Hearth docs", "aggregatedOutput": "one combined output", "exitCode": 0, "commandActions": []map[string]string{
			{"type": "listFiles", "command": "ls"}, {"type": "read", "path": "README.md", "command": "cat README.md"}, {"type": "read", "path": "README.md", "command": "cat README.md"}, {"type": "search", "path": "docs", "query": "Hearth", "command": "rg Hearth docs"},
		}},
		{"id": "phase-one", "type": "mcpToolCall", "server": "codex_app", "tool": "update_running_summary", "arguments": map[string]any{"labels": []string{"Checking results", "Checked results"}}},
		{"id": "mcp-result", "type": "dynamicToolCall", "tool": "sample", "status": "completed", "contentItems": []any{map[string]string{"type": "inputText", "text": "first"}, map[string]string{"type": "inputText", "text": "second"}}},
		{"id": "patch-result", "type": "fileChange", "status": "declined", "changes": []any{map[string]any{"path": "changed.go", "diff": "@@ -1 +1 @@\n-old\n+new", "kind": map[string]any{"type": "update"}}}},
		{"id": "inspect-image", "type": "imageView", "path": "test.png"},
		{"id": "wait", "type": "sleep", "durationMs": 1100},
		{"id": "mcp-call", "type": "mcpToolCall", "server": "test", "tool": "resource", "result": map[string]any{"content": []any{map[string]string{"type": "resource_link", "uri": "https://example.org/result", "name": "Report"}}}},
		{"id": "hook", "type": "hookPrompt", "fragments": []any{map[string]string{"hookRunId": "h", "text": "Feedback"}}},
		{"id": "compaction", "type": "contextCompaction"},
		{"id": "review-start", "type": "enteredReviewMode", "review": "changes"},
		{"id": "review-end", "type": "exitedReviewMode", "review": "done"},
		{"id": "function-out", "type": "functionCallOutput", "name": "custom", "output": "output"},
	}
	var samples bytes.Buffer
	for _, item := range toolSamples {
		for _, method := range []string{"item/started", "item/completed"} {
			if err := json.NewEncoder(&samples).Encode(map[string]any{"method": method, "params": map[string]any{"threadId": "native-owned", "turnId": "continued-turn", "item": item}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// One handler may run twice in the same timestamp second. Its finish
	// updates the matching start, even if that finish is delivered twice.
	for _, method := range []string{"hook/started", "hook/completed", "hook/started", "hook/completed", "hook/completed"} {
		status := "running"
		if method == "hook/completed" {
			status = "completed"
		}
		run := map[string]any{"id": "repeat", "startedAt": 1, "status": status, "eventName": "preToolUse"}
		if err := json.NewEncoder(&samples).Encode(map[string]any{"method": method, "params": map[string]any{"threadId": "native-owned", "turnId": "continued-turn", "run": run}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "sample-events"), samples.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var generatedImagePath string
	writeTranscript := func(extra bool, turnModel, replyModel string) {
		turns := []map[string]any{{"id": "turn-one", "model": "earlier-model", "startedAt": ts, "durationMs": 88819, "items": []any{
			map[string]any{"id": "prompt", "type": "userMessage", "content": []any{map[string]string{"type": "text", "text": "Historical prompt"}, map[string]string{"type": "text", "text": "Second segment"}, map[string]string{"type": "localImage", "path": imagePath}, map[string]string{"type": "input_image", "filename": "embedded.png", "data": base64.StdEncoding.EncodeToString(imageBytes)}, earlierPart, reportPart}},
			map[string]any{"id": "outline", "type": "plan", "text": "Historical plan"},
			map[string]any{"id": "terminal", "type": "commandExecution", "command": "fixture", "status": "declined", "aggregatedOutput": "archived output"},
		}}}
		if extra {
			items := []any{map[string]string{"id": "external", "type": "agentMessage", "model": replyModel, "text": "Written before first send", "phase": "commentary"}}
			for _, sample := range toolSamples {
				items = append(items, sample)
			}
			if generatedImagePath != "" {
				items = append(items, map[string]any{"id": "generated-image", "type": "imageGeneration", "savedPath": generatedImagePath})
			}
			turns = append(turns, map[string]any{"id": "turn-external", "model": turnModel, "items": items})
		}
		thread := map[string]any{"id": "native-owned", "cwd": cwd, "updatedAt": ts, "turns": turns}
		write("thread.json", map[string]any{"thread": thread})
	}
	writeTranscript(false, "", "")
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
			seedSQLiteWorktrees(t, db, "history-worktree")
			sqliteExec(t, db, "UPDATE worktrees SET path=? WHERE id='history-worktree'", cwd)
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
				// Production observers may load the accepted Worktree while
				// consuming an import event.
				if _, err := sessions.GetWorktree(changed.WorktreeID); err != nil {
					t.Error(err)
				}
			}
		})
		service := NewChatService(db, sessions, bus, registry, NewWorktreeResources())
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
	list, err := service.listProviderHistory(ctx, "history-worktree")
	if err != nil || len(list.Failures) != 0 || len(list.Sessions) != 1 {
		t.Fatalf("Worktree history included a foreign session or failed discovery: %+v, %v", list, err)
	}
	session := list.Sessions[0]
	worktree, err := service.sessions.GetWorktree("history-worktree")
	if err != nil {
		t.Fatal(err)
	}
	input := c.ProviderHistoryRequest{WorktreeID: worktree.WorktreeID, ProviderInstanceID: "codex", SessionKey: session.SessionKey, TargetGroupID: worktree.FocusedGroupID, TabID: "import-one"}
	preview, err := service.previewProviderHistory(ctx, input)
	if err != nil || preview.FirstPrompt == nil || preview.FirstPrompt.Content != "Historical prompt\nSecond segment" {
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
	if model := imported.Snapshot.Thread.LastAcceptedModelID; model == nil || *model != "fixture" {
		t.Fatal("import lost the provider's last model")
	}
	if len(imported.Snapshot.Messages) != 2 || len(imported.Snapshot.Activities) != 3 || imported.Snapshot.ActivePlan != nil {
		t.Fatal("import lost transcript content or created a live plan")
	}
	for _, a := range imported.Snapshot.Activities {
		if a.ItemID == "terminal" && (a.Status != "declined" || a.Tool == nil || a.Tool.Action != "run") {
			t.Fatal("import misrepresented refused command", a)
		}
	}
	if imported.Snapshot.Messages[0].AcceptedModelID != "earlier-model" {
		t.Fatal("imported prompt lost its own model at the fork boundary")
	}
	// Imported items share a timestamp, but the provider measured the whole turn.
	var timing struct{ DurationMs int64 }
	if err := json.Unmarshal(imported.Snapshot.Messages[1].TurnTiming, &timing); err != nil || timing.DurationMs != 88819 {
		t.Fatal("restored response lost its measured turn duration", timing, err)
	}
	// Codex keeps the original. Import preserves only ordered references, even for inline input.
	prompt := imported.Snapshot.Messages[0]
	if !slices.Equal(prompt.CodexImageNames, []string{"history.png", "embedded.png"}) || len(prompt.Document) != 0 {
		t.Fatal("import copied or lost the Codex image references")
	}
	if err := os.Remove(imagePath); err != nil {
		t.Fatal(err)
	}
	archiveDir := filepath.Join(root, "archived_sessions")
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(archiveDir, "rollout-2026-11-18T12-00-00-native-owned.jsonl")
	secondImage := append(slices.Clone(imageBytes), '2')
	inputParts := []map[string]string{
		{"type": "input_text", "text": "Historical prompt"},
		{"type": "input_text", "text": "Second segment"},
		{"type": "input_file", "filename": "report.bin", "file_data": "data:application/octet-stream;base64,AP8="},
		{"type": "input_file", "filename": "report.bin", "file_data": "AQI="},
		{"type": "localFile", "filename": "disk.txt", "path": filepath.Join(cwd, "disk.txt")},
		{"type": "input_image", "image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageBytes)},
		{"type": "input_image", "image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(secondImage)},
	}
	rows := []any{
		map[string]any{"type": "session_meta", "payload": map[string]string{"id": "native-owned", "cwd": cwd}},
		map[string]any{"type": "turn_context", "payload": map[string]string{"turn_id": "turn-one"}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": inputParts}},
		map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "turn_id": "turn-one", "thread_id": "native-owned", "item": map[string]any{"type": "UserMessage", "id": "prompt", "content": []any{earlierPart, reportPart}}}},
	}
	var lines bytes.Buffer
	for _, row := range rows {
		if err := json.NewEncoder(&lines).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(rollout, lines.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	// Two restores for the same native transcript must never create a second
	// Hearth thread or an extra tab.
	races := make(chan error, 2)
	for _, tabID := range []string{"concurrent-restore-a", "concurrent-restore-b"} {
		go func() {
			request := input
			request.TabID = tabID
			result, err := service.importProviderHistory(ctx, request)
			if err == nil && (result.Snapshot.Thread.ID != id || len(result.WorktreeSession.Tabs) != 1) {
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
	writeTranscript(true, "", "last-reply-model")
	row["model"] = "external-model"
	write("list.json", map[string]any{"data": []any{row, foreign}})
	service, db, shutdown = start(false)
	closed = false
	input.TabID = "import-two"
	repeated, err := service.importProviderHistory(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Snapshot.Thread.ID != id || repeated.Snapshot.Thread.Draft != "Retained draft" || len(repeated.Snapshot.Messages) != 3 || len(repeated.WorktreeSession.Tabs) != 1 {
		t.Fatal("repeat import lost the original Chat or draft")
	}
	if model := repeated.Snapshot.Thread.LastAcceptedModelID; model == nil || *model != "external-model" || *repeated.Snapshot.Thread.ModelID != "fixture" {
		t.Fatal("refresh lost the external model switch or overrode the composer choice")
	}
	restored := repeated.Snapshot.Messages[0]
	if !slices.Equal(restored.CodexImageNames, prompt.CodexImageNames) || len(restored.Document) != 0 {
		t.Fatal("refresh lost the external image references")
	}
	read := c.CodexHistoryImageRead{WorktreeID: input.WorktreeID, ThreadID: id, MessageID: restored.ID}
	data, err := service.readCodexHistoryImage(ctx, read)
	if err != nil || !bytes.Equal(data, imageBytes) {
		t.Fatal("restored image did not come from the rollout", err)
	}
	// A pre-existing projection has no file metadata. The original rollout
	// must distinguish duplicate names and never import the referenced local file.
	inputFile := c.HistoryFileRequest{WorktreeID: input.WorktreeID, ThreadID: id}
	rawFiles, err := service.historyFiles(ctx, inputFile, true)
	if err != nil {
		t.Fatal(err)
	}
	refs := rawFiles.([]c.HistoryFileRef)
	if len(refs) != 3 {
		t.Fatalf("restored attachment list: %+v", refs)
	}
	for i, f := range refs {
		inputFile.HistoryFileRef = f
		result, err := service.historyFiles(ctx, inputFile, false)
		if err != nil {
			t.Fatal(err)
		}
		file := result.(c.HistoryFileContent)
		if i == 2 {
			if file.Path != filepath.Join(cwd, "disk.txt") || file.Data != nil {
				t.Fatal("path-only reference incorrectly supplied bytes")
			}
		} else if !bytes.Equal(file.Data, [][]byte{{0, 255}, {1, 2}}[i]) {
			t.Fatal("same-name files lost identity", file)
		}
	}
	inputFile.MessageID = restored.ID
	inputFile.Name = "report.bin"
	inputFile.Occurrence = 1
	selected, err := service.historyFiles(ctx, inputFile, false)
	if err != nil || !bytes.Equal(selected.(c.HistoryFileContent).Data, []byte{1, 2}) {
		t.Fatal("legacy message selected wrong attachment", err)
	}
	// A decoding failure must never turn an embedded document into a disk reference.
	originalPath := filepath.Join(cwd, "report.bin")
	if err := os.WriteFile(originalPath, []byte("new disk version"), 0600); err != nil {
		t.Fatal(err)
	}
	var reportCard c.ChatActivity
	for _, activity := range repeated.Snapshot.Activities {
		if activity.Kind == "file" && activity.Payload["path"] == reportPath {
			reportCard = activity
			break
		}
	}
	if reportCard.ID == "" {
		t.Fatal("missing imported file card")
	}
	cardRead := c.HistoryFileRequest{ThreadID: reportCard.ThreadID, WorktreeID: input.WorktreeID, HistoryFileRef: c.HistoryFileRef{Turn: reportCard.TurnID, Item: reportCard.ItemID, Name: "report.bin", Path: reportPath}}
	for _, request := range []c.HistoryFileRequest{cardRead, {WorktreeID: input.WorktreeID, ThreadID: id, HistoryFileRef: refs[1]}} {
		got, e := service.historyFiles(ctx, request, false)
		if e != nil || !bytes.Equal(got.(c.HistoryFileContent).Data, []byte{1, 2}) {
			t.Fatal("export did not preserve the selected report's original bytes", e)
		}
	}
	damaged := bytes.Replace(lines.Bytes(), []byte(`"file_data":"AQI="`), []byte(`"file_data":"corrupt!"`), 1)
	if err := os.WriteFile(rollout, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	inputFile.Path = originalPath
	if result, e := service.historyFiles(ctx, inputFile, false); e == nil || result != nil {
		t.Fatal("broken historical data offered a substitute", e)
	}
	if err := os.WriteFile(rollout, lines.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	// A fork owns independent message IDs, but must still resolve the original image.
	fork, err := service.commitEditedVersion(ctx, repeated.Snapshot.Thread, repeated.Snapshot.Messages[1], nil, "", chatEditVersionInput{OperationID: "image-fork", TabID: "image-fork-tab", TargetGroupID: input.TargetGroupID})
	if err != nil {
		t.Fatal(err)
	}
	copied := fork.Snapshot.Messages[0]
	forkRead := c.CodexHistoryImageRead{WorktreeID: input.WorktreeID, ThreadID: copied.ThreadID, MessageID: copied.ID, Index: 1}
	if copied.ID == restored.ID {
		t.Fatal("fork reused source message ID")
	}
	if b, e := service.readCodexHistoryImage(ctx, forkRead); e != nil || !bytes.Equal(b, secondImage) {
		t.Fatal("fork lost original rollout image", e)
	}
	if _, e := os.Stat(service.chatAttachmentDirectory(copied.ThreadID)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("fork copied the historical attachment", e)
	}
	read.Index = 1
	if data, err := service.readCodexHistoryImage(ctx, read); err != nil || !bytes.Equal(data, secondImage) {
		t.Fatal("wrong image for the second attachment", err)
	}
	wrongOwner := read
	wrongOwner.ThreadID = "different-chat"
	if _, err := service.readCodexHistoryImage(ctx, wrongOwner); err == nil {
		t.Fatal("another chat could read the imported image")
	}
	if _, err := os.Stat(service.chatAttachmentDirectory(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading provider history created an attachment directory", err)
	}
	generatedImagePath = filepath.Join(root, "generated_images", "native-owned", "owned.png")
	if err = os.MkdirAll(filepath.Dir(generatedImagePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(generatedImagePath, imageBytes, 0600); err != nil {
		t.Fatal(err)
	}
	writeTranscript(true, "", "last-reply-model")
	assertGeneratedImage := func() {
		t.Helper()
		snap, err := db.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, activity := range snap.Activities {
			if activity.ItemID != "generated-image" || activity.Tool == nil {
				continue
			}
			for _, block := range activity.Tool.Results {
				if block.Image == nil {
					continue
				}
				data, err := service.readChatImage(id, *block.Image)
				if err != nil || !bytes.Equal(data, imageBytes) {
					t.Fatalf("cannot read saved generation: %v", err)
				}
				return
			}
		}
		t.Fatal("refresh lost the owned generated image")
	}
	if _, err = service.importProviderHistory(ctx, input); err != nil {
		t.Fatal(err)
	}
	assertGeneratedImage()
	if err = os.Remove(generatedImagePath); err != nil {
		t.Fatal(err)
	}
	if _, err = service.importProviderHistory(ctx, input); err != nil {
		t.Fatal(err)
	}
	assertGeneratedImage()
	if err = os.Remove(rollout); err != nil {
		t.Fatal(err)
	}
	if _, err = service.readCodexHistoryImage(ctx, read); err == nil {
		t.Fatal("removed rollout still supplied image data")
	}
	// The browse window can advance independently of the saved resume cursor.
	write("list.json", map[string]any{"data": []any{foreign}})
	for _, evidence := range [][2]string{{"", ""}, {"model-A", "model-B"}} {
		writeTranscript(true, evidence[0], evidence[1])
		if err := service.synchronizeHistoryBeforeSend(id); err != nil {
			t.Fatal(err)
		}
		assertGeneratedImage()
		snapshot, err := db.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		if model := snapshot.Thread.LastAcceptedModelID; model == nil || *model != "external-model" {
			t.Fatalf("uncertain final turn %v overwrote the known baseline", evidence)
		}
	}
	writeTranscript(true, "", "last-reply-model")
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
	if _, err = service.StartTurn(c.ChatSendInput{ThreadID: id, CommandID: "direct-send", MessageID: "direct-native-message", CreatedAt: chatNow(), Content: "Add this while the tool runs.", Mode: c.ChatSendDirect}); err != nil {
		t.Fatal(err)
	}
	// The two activities share an item ID but refer to different native turns.
	for _, fixture := range []struct {
		turn  string
		image []byte
	}{{"turn-external", imageBytes}, {"continued-turn", secondImage}} {
		for _, event := range []map[string]any{
			{"type": "turn_context", "payload": map[string]string{"turn_id": fixture.turn}},
			{"type": "response_item", "payload": map[string]string{"type": "function_call", "call_id": "view"}},
			{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "turn_id": fixture.turn, "thread_id": "native-owned", "item": map[string]string{"type": "imageView", "id": "inspect-image"}}},
			{"type": "response_item", "payload": map[string]any{"type": "function_call_output", "call_id": "view", "output": []map[string]string{{"type": "input_image", "data": base64.StdEncoding.EncodeToString(fixture.image)}}}},
		} {
			if err := json.NewEncoder(&lines).Encode(event); err != nil {
				t.Fatal(err)
			}
		}
	}
	liveRolloutDir := filepath.Join(root, "sessions", "2026", "11", "18")
	if err := os.MkdirAll(liveRolloutDir, 0700); err != nil {
		t.Fatal(err)
	}
	liveRollout := filepath.Join(liveRolloutDir, filepath.Base(rollout))
	if err := os.WriteFile(liveRollout, lines.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "test.png"), []byte("different current file"), 0600); err != nil {
		t.Fatal(err)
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
			if !slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool {
				return message.ID == "direct-native-message" && message.Status == "done" &&
					snapshot.Thread.LatestTurn != nil && message.LogicalTurnID == snapshot.Thread.LatestTurn.TurnID
			}) {
				t.Fatal("Codex steer did not keep its original turn and client message identity")
			}
			if !slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool {
				return a.EventType == c.ChatModelChanged && a.Payload["previous"] == "last-reply-model" && a.Payload["current"] == "fixture"
			}) {
				t.Fatal("first continuation omitted the switch from the refreshed history model")
			}
			runs := 0
			for _, a := range snapshot.Activities {
				if a.Hook != nil && a.Hook.ID == "repeat" {
					runs++
					if a.Kind != "hook-run" || a.Status != "done" || a.Tool != nil {
						t.Fatalf("misclassified completed hook: %+v", a)
					}
				}
			}
			if runs != 2 {
				t.Fatalf("expected both invocations of the same hook, got %d", runs)
			}
			for _, sample := range toolSamples {
				var imported, live *c.ChatActivity
				for i := range snapshot.Activities {
					a := &snapshot.Activities[i]
					if a.ItemID != sample["id"] {
						continue
					}
					if a.TurnID == "turn-external" {
						imported = a
					} else {
						live = a
					}
				}
				if sample["id"] == "browse-command" {
					if imported == nil || imported.Tool == nil || len(imported.Tool.Actions) != 4 || imported.Tool.Actions[0].Type != "listFiles" || imported.Tool.Actions[1] != imported.Tool.Actions[2] || imported.Tool.Actions[3].Path != "docs" || imported.Tool.Actions[3].Query != "Hearth" || imported.Detail != "one combined output" || live == nil || live.Detail != imported.Detail {
						t.Fatal("compound invocation lost its operands, ordering or combined output")
					}
				}
				if sample["type"] == "hookPrompt" && (imported == nil || live == nil || imported.Kind != "hook-feedback" || live.Kind != "hook-feedback" || imported.Detail != "Feedback" || live.Detail != "Feedback" || imported.Tool != nil || live.Tool != nil) {
					t.Fatal("hook feedback lost its attribution on import or resume")
				}
				if imported == nil || live == nil || imported.ID == live.ID || imported.Status != live.Status || !reflect.DeepEqual(imported.Tool, live.Tool) || !reflect.DeepEqual(imported.Phase, live.Phase) {
					t.Fatalf("live and imported results diverged for %v: %+v / %+v", sample["id"], imported, live)
				}
				if sample["id"] == "inspect-image" {
					for _, fixture := range []struct {
						activity *c.ChatActivity
						image    []byte
					}{{imported, imageBytes}, {live, secondImage}} {
						data, err := service.readCodexToolImage(ctx, c.ChatToolImageRead{WorktreeID: input.WorktreeID, ThreadID: id, ActivityID: fixture.activity.ID})
						if err != nil || !bytes.Equal(data, fixture.image) {
							t.Fatalf("wrong recorded tool image for %s: %v", fixture.activity.TurnID, err)
						}
					}
				}

			}
			if !slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool {
				return a.ItemID == "mcp-result" && a.Tool != nil && len(a.Tool.Results) == 2 && a.Tool.Results[0].Text == "first" && a.Tool.Results[1].Text == "second"
			}) {
				t.Fatal("lost ordered tool result from history")
			}
			if !slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool { return message.Content == "Resumed answer" }) ||
				!slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool {
					return message.Content == "Written before first send" && message.Phase == "commentary"
				}) {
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

	// Ordinary Hearth Codex Chats written by earlier builds saved only the
	// resume cursor. Exercise that shape independently after reopening SQLite.
	const cursorOnlyChat = "cursor-only-image"
	seedSQLiteThread(t, db, input.WorktreeID, cursorOnlyChat, map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "local-image-turn", "state": "running"}})
	native := chatNativeSession{ThreadID: cursorOnlyChat, Provider: "codex", ProviderInstanceID: config.InstanceID, CWD: cwd}
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{Provider: "codex", ThreadID: "cursor-only-session"}
	if err := db.writeChatNativeSession(&native); err != nil {
		t.Fatal(err)
	}
	freshRollout := filepath.Join(liveRolloutDir, "rollout-cursor-only-session.jsonl")
	if err := os.WriteFile(freshRollout, bytes.ReplaceAll(lines.Bytes(), []byte("native-owned"), []byte("cursor-only-session")), 0600); err != nil {
		t.Fatal(err)
	}
	execution := &chatExecution{logicalTurn: "local-image-turn", nativeTurnID: "continued-turn", input: c.ChatSendInput{ThreadID: cursorOnlyChat}}
	params := json.RawMessage(`{"threadId":"cursor-only-session","turnId":"continued-turn","item":{"id":"inspect-image","type":"imageView","path":"test.png"}}`)
	if err := service.projectCodex(execution, "cursor-only-session", codex.Message{Method: "item/completed", Params: params}); err != nil {
		t.Fatal(err)
	}
	restoredDB, err := OpenSQLiteStorage(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restoredDB.Close()
	cursorOnly, err := restoredDB.ReadChatSnapshot(cursorOnlyChat, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	restoredService := &ChatService{storage: restoredDB, registry: service.registry, codexImageReads: make(chan struct{}, 1)}
	data, err = restoredService.readCodexToolImage(ctx, c.ChatToolImageRead{ThreadID: cursorOnlyChat, WorktreeID: input.WorktreeID, ActivityID: cursorOnly.Activities[0].ID})
	if err != nil || !bytes.Equal(data, secondImage) {
		t.Fatalf("cursor-only Chat lost its recorded image after reopen: %v", err)
	}
	if err := os.Remove(freshRollout); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(liveRollout); err != nil {
		t.Fatal(err)
	}

	// Another Codex client archived the conversation by moving its rollout into
	// archived_sessions/. A send must fail with a typed error before resuming it
	// in the Provider, so the Chat view can offer the restore instead.
	for _, dir := range []string{"sessions", "archived_sessions"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "archived_sessions", "rollout-2026-11-18T12-00-00-native-owned.jsonl"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "resumed")); err != nil {
		t.Fatal(err)
	}
	// The previous execution releases its live slot after its terminal projection.
	for {
		_, err = service.StartTurn(c.ChatSendInput{ThreadID: id, CommandID: "archived-send", MessageID: "archived-native-message", CreatedAt: ts, Content: "Send after another app archived it."})
		var running *c.RuntimeError
		if !errors.As(err, &running) || running.Code != "CHAT_TURN_RUNNING" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	for {
		snapshot, err := db.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Thread.Status != "running" {
			if snapshot.Thread.Status != "failed" || !slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool {
				return a.EventType == "turn.failed" && strings.HasPrefix(a.Title, "PROVIDER_SESSION_ARCHIVED")
			}) {
				t.Fatalf("send to an archived Codex session was not rejected as archived: %+v", snapshot.Thread.LatestTurn)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err = os.Stat(filepath.Join(root, "resumed")); err == nil {
		t.Fatal("an archived Codex session was resumed in the Provider")
	}

	// Chats created in Hearth predate the import ledger. A stale client that
	// still submits their history key must reopen that Chat without copying it.
	ordinary, err := service.CreateTab(c.ChatTabCreateInput{
		WorktreeID: input.WorktreeID, TabID: "ordinary-tab", TargetGroupID: input.TargetGroupID, OpenMode: "pinned",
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
	list, err = service.listProviderHistory(ctx, input.WorktreeID)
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
	if err != nil || reopened.Snapshot.Thread.ID != ordinaryID || chatTabForThread(reopened.WorktreeSession, ordinaryID) == nil {
		t.Fatalf("stale import did not reuse the original Chat: %+v, %v", reopened, err)
	}

	// Navigation must not undo an external restore just because the desktop
	// still shows the archived notice. Keep both the rollout and the Chat view.
	rolloutName := "rollout-2026-11-18T12-00-00-native-owned.jsonl"
	activePath := filepath.Join(root, "sessions", rolloutName)
	archivePath := filepath.Join(root, "archived_sessions", rolloutName)
	if err := os.Rename(archivePath, activePath); err != nil {
		t.Fatal(err)
	}
	kept, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: c.ChatMirrorArchive})
	if err != nil || kept.Thread.ArchivedAt != nil || kept.WorktreeSession != nil {
		t.Fatalf("navigation archived a restored session: %+v, %v", kept, err)
	}
	if view, err := db.GetWorktreeSession(id); err != nil || view == nil {
		t.Fatalf("navigation removed the restored Chat's view: %v", err)
	}

	// An idle Chat can still be open in another Codex client. Report that
	// blocker to the desktop and leave the Chat available for a retry.
	_, err = service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "archive"})
	var occupied *c.RuntimeError
	if !errors.As(err, &occupied) || occupied.Code != "CHAT_ARCHIVE_SESSION_OCCUPIED" {
		t.Fatalf("expected the archive to report another Codex writer, got %v", err)
	}
	activeSnapshot, err := db.ReadChatSnapshot(id, 1, nil)
	if err != nil || activeSnapshot.Thread.ArchivedAt != nil {
		t.Fatalf("failed archive removed the active Chat: %+v, %v", activeSnapshot, err)
	}

	// Another Codex client then deleted the conversation. Codex rejects
	// thread/archive for a missing rollout, so Hearth must still archive it
	// locally instead of leaving it stuck.
	if err := os.Remove(activePath); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "archive"})
	if err != nil || archived.Thread.ArchivedAt == nil {
		t.Fatalf("a Chat deleted in Codex could not be archived in Hearth: %+v, %v", archived, err)
	}
	if _, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "restore"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	mirrored, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: c.ChatMirrorArchive})
	if err != nil || mirrored.Thread.ArchivedAt == nil {
		t.Fatalf("navigation did not mirror a still-archived session: %+v, %v", mirrored, err)
	}

}

// The same Codex cursor in a different account must remain available. Pi
// ownership uses the transcript path that its existing Chat will resume.
func TestProviderHistoryOwnersRespectAccountAndResumeCursor(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "history")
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

// A resumed turn must settle and bind its edit to this user even after the journal exceeds the RPC frame limit.
func TestPiResumedTurnBindsUserInLargeHistory(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Pi protocol check")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	root := t.TempDir()
	journal := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(journal, []byte(`{"id":"old","message":{"text":"`+strings.Repeat("x", 17<<20)+`"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(root, "fixture")
	script := "#!" + python + "\n" + `import json,sys,os
path=sys.argv[sys.argv.index('--session')+1]
def emit(value):
    print(json.dumps(value),flush=True)
for line in sys.stdin:
    req=json.loads(line)
    kind=req['type']
    data={}
    if kind=='get_state':
        data={'sessionFile':path,'sessionId':'owned'}
    elif kind=='prompt':
        if os.environ.get('REJECT_PROMPT'):
            emit({'type':'response','success':False,'id':req['id'],'error':'rejected'})
            continue
        message={'role':'user','timestamp':123}
        with open(path,'a') as f:
            for id,parent in [('abandoned','old'),('current','old')]:
                f.write(json.dumps({'type':'message','id':id,'parentId':parent,'message':message})+'\n')
        for tool,failed in [('read',False),('write',True),('edit',False),('probeC',False),('probeD',False)]:
            emit({'type':'tool_execution_start','toolCallId':tool,'toolName':tool,'args':{'path':tool+'.txt'}})
        for tool,failed in [('write',True),('read',False),('edit',False),('probeC',False),('probeD',False)]:
            emit({'type':'tool_execution_end','toolCallId':tool,'toolName':tool,'isError':failed})
        emit({'type':'message_end','message':message})
        emit({'type':'agent_end'})
        emit({'type':'message_start','message':{'role':'assistant','timestamp':234}})
        emit({'type':'message_update','assistantMessageEvent':{'type':'text_delta','contentIndex':0,'delta':'partial'}})
        emit({'type':'message_end','message':{'role':'assistant','timestamp':234,'content':[{'type':'text','text':'final snapshot'},{'type':'thinking','thinking':'snapshot only'}]}})
        emit({'type':'message_update','assistantMessageEvent':{'type':'text_delta','contentIndex':0,'delta':'late'}})
        emit({'type':'compaction_start','reason':'threshold'})
        emit({'type':'compaction_end','reason':'threshold','aborted':False,'result':{'summary':'internal'}})
        emit({'type':'agent_settled','aborted':False})
    elif kind=='get_session_stats':
        continue  # An optional statistics request must never hold the completed turn.
    elif kind!='set_model':
        sys.exit(2)
    emit({'type':'response','success':True,'id':req['id'],'data':data})
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}, "activeTurnId": "turn"})
	if err := db.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
		write.Messages = append(write.Messages, c.ChatMessage{ID: "user", ThreadID: thread.ID, Role: "user", Status: "pending", Content: "request", CreatedAt: chatNow(), UpdatedAt: chatNow()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bus, _ := NewRuntimeEventBus("fixture")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	p := chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat", MessageID: "user", Content: "request"}}, thread: c.ChatThread{ID: "chat"}, config: c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", BinaryPath: fixture}, worktree: root, env: map[string]string{"PATH": os.Getenv("PATH")}, selection: &c.ModelSelection{Model: "provider/model"}, resume: journal, input: []codex.TurnInput{{Type: "text", Text: "request"}}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p.env["REJECT_PROMPT"] = "1"
	p.execution.started = make(chan struct{})
	if err := p.runPi(ctx); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("expected rejected prompt: %v", err)
	}
	select {
	case <-p.execution.started:
		t.Fatal("rejected prompt allowed source edit to close")
	default:
	}
	rejected, err := db.ReadChatSnapshot("chat", 10, nil)
	if err != nil || rejected.Messages[0].TurnID != "" {
		t.Fatal("rejected prompt left a durable acceptance", err)
	}
	delete(p.env, "REJECT_PROMPT")
	if err := p.runPi(ctx); err != nil && !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
	snap, err := db.ReadChatSnapshot("chat", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredCallOrder(t, snap, "turn", []string{"read", "write", "edit", "probeC", "probeD"}, []string{"done", "failed", "done", "done", "done"})
	assertReportedTurnPath(t, db, "turn", "edit.txt")
	assertAutoCompactions(t, snap, 1)
	if len(snap.Messages) != 3 || snap.Messages[1].Content != "final snapshot" || snap.Messages[2].Content != "snapshot only" {
		t.Fatalf("lost canonical response after agent_end: %+v", snap.Messages)
	}
	var boundary chatEditBoundary
	if len(snap.Messages) == 0 || json.Unmarshal(snap.Messages[0].EditBoundary, &boundary) != nil || boundary.SessionID != "owned" || boundary.NativeID != "current" || snap.Thread.Status == "running" {
		t.Fatalf("wrong resumed turn outcome: %s %+v", snap.Thread.Status, boundary)
	}
}

// A Pi edit must fork before the selected user entry and preserve the source transcript.
func TestPiComposerForkKeepsSourceTranscript(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Pi CLI check")
	}
	binary, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("Pi CLI unavailable")
	}
	root := t.TempDir()
	cwd := t.TempDir()
	id := "f594e382-cad7-444e-9144-e407b4d6477b"
	path := filepath.Join(root, id+".jsonl")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	header := map[string]any{"type": "session", "version": 3, "id": id, "timestamp": "2026-11-19T00:00:00Z", "cwd": cwd}
	if err := enc.Encode(header); err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{"first", "answer", "replace this"} {
		role := "user"
		if i == 1 {
			role = "assistant"
		}
		var parent any
		if i > 0 {
			parent = fmt.Sprintf("entry%d", i-1)
		}
		if err := enc.Encode(map[string]any{"type": "message", "id": fmt.Sprintf("entry%d", i), "parentId": parent, "timestamp": "2026-11-19T00:00:00Z", "message": map[string]any{"role": role, "timestamp": i + 1, "content": []any{map[string]string{"type": "text", "text": body}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	env := map[string]string{"HOME": root, "PATH": os.Getenv("PATH"), "PI_CODING_AGENT_DIR": filepath.Join(root, "agent"), "PI_SKIP_VERSION_CHECK": "1"}
	child, _, err := forkPiChat(ctx, c.ProviderInstanceConfig{BinaryPath: binary, LaunchArgs: []string{"--no-extensions", "--no-skills", "--no-prompt-templates"}}, cwd, env, path, id, "entry2", "fork", nil)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(child)
	if err != nil || !bytes.Contains(copied, []byte("answer")) || bytes.Contains(copied, []byte("replace this")) {
		t.Fatalf("fork contains the wrong conversation prefix: %v", err)
	}
	var parent struct{ ParentSession string }
	if json.Unmarshal(bytes.SplitN(copied, []byte("\n"), 2)[0], &parent) != nil || parent.ParentSession != path {
		t.Fatalf("fork points to the wrong parent: %q", parent.ParentSession)
	}
	assertOnlyConfirmedFork := func() {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(root, "*.jsonl"))
		staging, stageErr := filepath.Glob(filepath.Join(root, ".hearth-fork-*"))
		if err != nil || stageErr != nil || len(files) != 2 || len(staging) != 0 {
			t.Fatalf("unexpected Pi history after fork: files=%v staging=%v", files, staging)
		}
	}
	assertOnlyConfirmedFork()
	original, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, buf.Bytes()) {
		t.Fatalf("fork modified its source: %v", err)
	}
	// A latest-reply fork uses the installed CLI's clone operation.
	latest := filepath.Join(t.TempDir(), id+".jsonl")
	lines := bytes.SplitAfter(buf.Bytes(), []byte("\n"))
	if err := os.WriteFile(latest, bytes.Join(lines[:3], nil), 0600); err != nil {
		t.Fatal(err)
	}
	replyChild, _, err := forkPiChat(ctx, c.ProviderInstanceConfig{BinaryPath: binary, LaunchArgs: []string{"--no-extensions", "--no-skills", "--no-prompt-templates"}}, cwd, env, latest, id, "entry1", "clone", nil)
	if err != nil {
		t.Fatal(err)
	}
	replyBytes, err := os.ReadFile(replyChild)
	if err != nil || !bytes.Contains(replyBytes, []byte("answer")) || bytes.Contains(replyBytes, []byte("replace this")) {
		t.Fatalf("assistant reply fork includes the wrong history: %v", err)
	}
	// A side chat copies the whole session, up to its latest entry.
	sideChild, sideID, err := forkPiChat(ctx, c.ProviderInstanceConfig{BinaryPath: binary, LaunchArgs: []string{"--no-extensions", "--no-skills", "--no-prompt-templates"}}, cwd, env, path, "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	sideBytes, err := os.ReadFile(sideChild)
	if err != nil || sideID == id || !bytes.Contains(sideBytes, []byte("replace this")) {
		t.Fatalf("side chat fork does not continue from the latest entry: %v", err)
	}
	if err := os.Remove(sideChild); err != nil {
		t.Fatal(err)
	}
	// Extensions can require an explicit decision before committing the child.
	extension := filepath.Join(root, "fork-confirm.ts")
	if err := os.WriteFile(extension, []byte(`export default function(pi) { pi.on("session_before_fork", async (_,ctx) => ({cancel: !await ctx.ui.confirm("Fork", "Continue?")})); }`), 0600); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "fork-ws")
	seedSQLiteThread(t, db, "fork-ws", "source", nil)
	bus, _ := NewRuntimeEventBus("fork-test")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources(), live: map[string]*chatExecution{}}
	cfg := c.ProviderInstanceConfig{InstanceID: "fixture", Kind: "pi", BinaryPath: binary, LaunchArgs: []string{"--no-extensions", "--no-skills", "--no-prompt-templates", "--extension", extension}}
	native := chatNativeSession{}
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"pi", path}
	outcome := make(chan error, 1)
	go func() {
		_, _, err := service.forkPiVersion(ctx, c.ChatThread{ID: "source", WorktreeID: "fork-ws"}, cfg, cwd, env, native, chatEditBoundary{SessionID: id, NativeID: "entry2"}, "fork-operation")
		outcome <- err
	}()
	for {
		snap, err := db.ReadChatSnapshot("source", 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.PendingInteractions) > 0 {
			activity := snap.PendingInteractions[0]
			var prompt struct{ Questions []c.ChatQuestion }
			if json.Unmarshal(activity.Interaction, &prompt) != nil || len(prompt.Questions) != 1 {
				t.Fatalf("unusable fork question: %s", activity.Interaction)
			}
			raw, _ := json.Marshal(map[string]any{"threadId": "source", "requestId": activity.RequestID, "answers": map[string][]string{prompt.Questions[0].ID: {"false"}}})
			if _, err = service.Handle(ctx, c.Request{Method: "chat.userInput.respond", Params: raw}); err != nil {
				t.Fatal(err)
			}
			if err = <-outcome; err == nil || !strings.Contains(err.Error(), "cancelled") {
				t.Fatalf("explicit decline did not cancel fork: %v", err)
			}
			break
		}
		select {
		case err := <-outcome:
			t.Fatalf("fork settled without its extension decision: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	assertOnlyConfirmedFork()

}

// A Claude edit must resume only the selected prefix under the child's identity,
// with the permission mode belonging to the new turn.
func TestClaudeComposerForkUsesChildAndSelectedPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix protocol fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	root := t.TempDir()
	fixture := filepath.Join(root, "fixture")
	script := "#!" + python + "\n" + `import json, sys, os
args = sys.argv[1:]
assert args[args.index('--session-id')+1] == 'child'
assert args[args.index('--resume')+1] == 'parent' and '--fork-session' in args
assert args[args.index('--resume-session-at')+1] == 'previous-assistant'
assert args[args.index('--permission-mode')+1] == 'acceptEdits'
init = json.loads(input())
print(json.dumps({'type':'control_response','response':{'request_id':init['request_id'],'subtype':'success','response':{'commands':[{'name':'fix'}]}}}),flush=True)
user = json.loads(input())
assert user['session_id']=='child' and user['message']['content'][0]['text']=='/fix repo'
print(json.dumps({'type':'system','subtype':'init','session_id':'child'}),flush=True)
if os.environ.get('REJECT_PROMPT'):
    print(json.dumps({'type':'result','is_error':True,'subtype':'error_during_execution'}),flush=True)
    sys.exit()
print(json.dumps({'type':'assistant','uuid':'new-assistant','message':{'id':'reply','content':[]}}),flush=True)
print(json.dumps({'type':'result','subtype':'success'}),flush=True)
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "child-chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}, "activeTurnId": "turn"})
	bus, _ := NewRuntimeEventBus("fixture")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	p := chatProviderTurn{command: "fix", service: service, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "child-chat", MessageID: "user", Content: "/fix repo", Document: json.RawMessage(`{"nativeCommand":"fix"}`)}}, thread: c.ChatThread{ID: "child-chat", RuntimeMode: "claude-accept-edits"}, nativeID: "child-chat", config: c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", BinaryPath: fixture}, worktree: root, env: map[string]string{"PATH": os.Getenv("PATH")}, selection: &c.ModelSelection{Model: "fixture"}, input: []codex.TurnInput{{Type: "text", Text: "/fix repo"}}, resume: "child", priorAssistant: "previous-assistant", claudeFork: &chatEditBoundary{SessionID: "parent", NativeID: "previous-assistant"}}
	p.execution.started = make(chan struct{})
	p.env["REJECT_PROMPT"] = "1"
	if err := p.runClaude(t.Context()); err == nil {
		t.Fatal("expected Claude rejection")
	}
	select {
	case <-p.execution.started:
		t.Fatal("session initialization committed a rejected edit")
	default:
	}
	delete(p.env, "REJECT_PROMPT")
	if err := p.runClaude(t.Context()); err != nil && !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
	saved, err := db.readChatNativeSession("child-chat")
	if err != nil || saved == nil || saved.ResumeCursor.ThreadID != "child" || saved.ClaudeFork != nil || saved.LastAssistantUUID != "new-assistant" {
		t.Fatalf("child did not retain its own continuation: %+v %v", saved, err)
	}
}

// A kept Claude process serves the Chat's next turn without relaunching, and
// a model chosen between turns reaches that process before the prompt does;
// otherwise the reply would come from the previous model. A command added
// after the process started must not be rejected as unavailable.
func TestClaudeNextTurnReusesProcessWithSelectedModel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix protocol fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	root := t.TempDir()
	fixture, launches, models, commands := filepath.Join(root, "fixture"), filepath.Join(root, "launches"), filepath.Join(root, "models"), filepath.Join(root, "commands")
	if err := os.WriteFile(commands, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!" + python + "\n" + `import json, sys, os
open(os.environ['LAUNCHES'], 'a').write('launch\n')
args = sys.argv[1:]
model = args[args.index('--model')+1]
for line in sys.stdin:
    event = json.loads(line)
    if event['type'] == 'control_request':
        request = event['request']
        if request['subtype'] == 'set_model':
            model = request['model']
        commands = [{'name': name} for name in open(os.environ['COMMANDS']).read().split()]
        print(json.dumps({'type':'control_response','response':{'request_id':event['request_id'],'subtype':'success','response':{'commands':commands}}}),flush=True)
    elif event['type'] == 'user':
        open(os.environ['MODELS'], 'a').write(model + '\n')
        print(json.dumps({'type':'system','subtype':'init','session_id':'session'}),flush=True)
        for name,failed in [('Read',False),('Write',True),('Edit',False),('probeC',False),('probeD',False)]:
            print(json.dumps({'type':'assistant','message':{'content':[{'type':'tool_use','name':name,'id':name,'input':{'file_path':name+'.txt'}}]}}),flush=True)
        for name,failed in [('Write',True),('Read',False),('Edit',False),('probeC',False),('probeD',False)]:
            print(json.dumps({'type':'user','message':{'content':[{'type':'tool_result','tool_use_id':name,'is_error':failed}]}}),flush=True)
        for _ in range(2):
            print(json.dumps({'type':'system','subtype':'status','status':'compacting','session_id':'session'}),flush=True)
        print(json.dumps({'type':'system','subtype':'status','status':None,'compact_result':'success','session_id':'session'}),flush=True)
        print(json.dumps({'type':'system','subtype':'compact_boundary','compact_metadata':{'trigger':'auto'},'session_id':'session'}),flush=True)
        for part in [{'type':'message_start','message':{'id':'reply'}},
                     {'type':'content_block_start','index':0},
                     {'type':'content_block_delta','index':0,'delta':{'type':'thinking_delta','thinking':'partial'}},
                     {'type':'content_block_start','index':1},
                     {'type':'content_block_delta','index':1,'delta':{'type':'text_delta','text':'unfinished'}}]:
            print(json.dumps({'type':'stream_event','event':part}),flush=True)
        print(json.dumps({'type':'assistant','uuid':'thinking','message':{'id':'reply','content':[{'type':'thinking','thinking':'checked'}]}}),flush=True)
        print(json.dumps({'type':'assistant','uuid':'reply','message':{'id':'reply','content':[{'type':'text','text':'answer'}]}}),flush=True)
        print(json.dumps({'type':'result','subtype':'success'}),flush=True)
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	claudeDir := filepath.Join(root, "claude")
	if err := os.MkdirAll(filepath.Join(claudeDir, "projects", "worktree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "projects", "worktree", "session.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	bus, _ := NewRuntimeEventBus("fixture")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	t.Cleanup(service.providerProcesses.closeAll)
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "idle", "providerInstanceId": "claude", "placedElsewhere": true})
	turn := func(chatID, id, resume, model, command string) {
		if err := db.mutateChat(chatID, func(thread *c.ChatThread, write *chatWrite) error {
			thread.ModelID = &model
			beginChatTurnConfiguration(thread)
			write.Messages = append(write.Messages, c.ChatMessage{ID: "user-" + id, ThreadID: thread.ID, Ordinal: thread.NextOrdinal, Role: "user", Status: "pending", LogicalTurnID: id})
			thread.NextOrdinal++
			thread.Status, thread.ActiveTurnID = "running", &id
			thread.LatestTurn = &c.ChatLatestTurn{TurnID: id, State: "running"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"PATH": os.Getenv("PATH"), "CLAUDE_CONFIG_DIR": claudeDir, "LAUNCHES": launches, "MODELS": models, "COMMANDS": commands}
		p := chatProviderTurn{command: command, service: service, execution: &chatExecution{logicalTurn: id, input: c.ChatSendInput{ThreadID: chatID, MessageID: "user-" + id, Content: "hello"}}, thread: c.ChatThread{ID: chatID, ModelID: &model, RuntimeMode: "claude-default"}, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", BinaryPath: fixture}, worktree: root, env: env, selection: &c.ModelSelection{Model: model}, input: []codex.TurnInput{{Type: "text", Text: "hello"}}, resume: resume, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
		if err := p.runClaude(t.Context()); err != nil && !errors.Is(err, errChatTurnComplete) {
			t.Fatal(err)
		}
	}
	turn("chat", "first", "", "fixture-1", "")
	turn("chat", "second", "session", "fixture-2", "")
	started, _ := os.ReadFile(launches)
	used, _ := os.ReadFile(models)
	if got := strings.Count(string(started), "launch"); got != 1 {
		t.Fatalf("Claude launched %d times for two consecutive turns", got)
	}
	if string(used) != "fixture-1\nfixture-2\n" {
		t.Fatalf("turns ran on models %q", used)
	}
	snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredCallOrder(t, snapshot, "first", []string{"Read", "Write", "Edit", "probeC", "probeD"}, []string{"done", "failed", "done", "done", "done"})
	assertReportedTurnPath(t, db, "first", "Edit.txt")
	assertAutoCompactions(t, snapshot, 2)
	var bodies []string
	for _, m := range snapshot.Messages {
		if m.Role == "assistant" && m.TurnID == "first" {
			bodies = append(bodies, m.Content)
		}
	}
	if !slices.Equal(bodies, []string{"checked", "answer"}) {
		t.Fatalf("split snapshots left duplicated or partial content: %q", bodies)
	}
	var firstReply c.ChatMessage
	for _, message := range snapshot.Messages {
		if message.Role == "assistant" && message.TurnID == "first" {
			firstReply = message
		}
	}
	var notices []c.ChatActivity
	for _, activity := range snapshot.Activities {
		if activity.EventType == c.ChatModelChanged {
			notices = append(notices, activity)
		}
	}
	if len(notices) != 1 || notices[0].Payload["previous"] != "fixture-1" || notices[0].Payload["current"] != "fixture-2" {
		t.Fatalf("transcript disagrees with the models used by the provider: %+v", notices)
	}
	// Forking the first reply after a later switch must retain the first model.
	fork, err := service.commitEditedVersion(t.Context(), snapshot.Thread, firstReply, nil, "", chatEditVersionInput{OperationID: "earlier-fork"})
	if err != nil {
		t.Fatal(err)
	}
	if model := fork.Snapshot.Thread.LastAcceptedModelID; model == nil || *model != "fixture-1" {
		t.Fatalf("fork lost the selected reply's model: %+v", fork.Snapshot.Thread)
	}
	// Older transcripts can lack per-message model IDs. A later switch
	// belongs to its own turn and must not label this earlier reply.
	sqliteExec(t, db, `UPDATE chat_messages SET snapshot_json=json_remove(snapshot_json,'$.acceptedModelId') WHERE message_id='user-first'`)
	legacyFork, err := service.commitEditedVersion(t.Context(), snapshot.Thread, firstReply, nil, "", chatEditVersionInput{OperationID: "legacy-fork"})
	if err != nil {
		t.Fatal(err)
	}
	if model := legacyFork.Snapshot.Thread.LastAcceptedModelID; model != nil && *model != "" {
		t.Fatal("fork inferred a historical model from a later turn")
	}
	// A command the kept process has not seen: a fresh launch reads it.
	if err := os.WriteFile(commands, []byte("fix"), 0o600); err != nil {
		t.Fatal(err)
	}
	turn("chat", "third", "session", "fixture-2", "fix")
	if started, _ := os.ReadFile(launches); strings.Count(string(started), "launch") != 2 {
		t.Fatal("a command added after launch did not relaunch Claude")
	}
	turn("earlier-fork", "continued", "", "fixture-2", "")
	continued, err := db.ReadChatSnapshot("earlier-fork", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(continued.Activities, func(a c.ChatActivity) bool {
		return a.EventType == c.ChatModelChanged && a.Payload["previous"] == "fixture-1" && a.Payload["current"] == "fixture-2"
	}) {
		t.Fatal("the first continuation failed to show the model change from the forked reply")
	}

}

// An unrelated session's compaction event must not settle this Chat's activity.
func TestOpenCodeComposerCompactionRequiresOwnedCompletion(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	for _, confirmed := range []bool{false, true} {
		sent := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/session/status":
				_, _ = fmt.Fprint(w, "{}")
			case "/event":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				select {
				case <-sent:
				case <-r.Context().Done():
					return
				}
				_, _ = fmt.Fprint(w, "data: {\"type\":\"session.compacted\",\"properties\":{\"sessionID\":\"other\"}}\n\n")
				if confirmed {
					_, _ = fmt.Fprint(w, "data: {\"type\":\"session.compacted\",\"properties\":{\"sessionID\":\"owned\"}}\n\n")
				}
			case "/session/owned/summarize":
				var data map[string]string
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["providerID"] != "fixture" || data["modelID"] != "model" {
					t.Errorf("wrong compaction model: %v %v", data, err)
				}
				close(sent)
			default:
				t.Errorf("unexpected endpoint %s", r.URL.Path)
			}
		}))
		model := "fixture/model"
		session := chatNativeSession{}
		session.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{"opencode", "owned"}
		err := (&ChatService{}).compactProviderSession(t.Context(), c.ProviderInstanceConfig{Kind: "opencode", ServerURL: &server.URL}, nil, session, c.ChatThread{ModelID: &model}, nil)
		server.Close()
		if (err == nil) != confirmed {
			t.Fatalf("confirmation %v settled with %v", confirmed, err)
		}
	}
}

// A status read may inspect managed servers but must never submit a Chat turn.
// Compaction, on the other hand, must wait for the resumed session's own boundary.
func TestClaudeComposerMetadataAndCompactionOwnership(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix protocol fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python unavailable")
	}
	dir := t.TempDir()
	fixture := filepath.Join(dir, "provider")
	body := "#!" + python + "\n" + `import json,sys
def emit(data): print(json.dumps(data),flush=True)
msg=json.loads(input())
if '--no-session-persistence' in sys.argv:
 for kind in ('initialize','mcp_status'):
  if kind!='initialize': msg=json.loads(input())
  assert msg['type']=='control_request' and msg['request']['subtype']==kind
  emit({'type':'control_response','response':{'request_id':msg['request_id'],'subtype':'success','response':{'mcpServers':[{'name':'test','status':'connected'}]}}})
else:
 assert '--resume' in sys.argv and sys.argv[sys.argv.index('--resume')+1]=='owned'
 assert msg['message']['content'][0]['text']=='/compact'
 emit({'type':'system','subtype':'compact_boundary','session_id':sys.argv[1]})
`
	if err := os.WriteFile(fixture, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := c.ProviderInstanceConfig{Kind: "claude", BinaryPath: fixture}
	env := map[string]string{"PATH": os.Getenv("PATH"), "HOME": dir}
	rows, err := (&ChatService{}).composerProviderMCPStatus(t.Context(), cfg, env, dir)
	if err != nil || len(rows) != 1 || rows[0].Name != "test" || rows[0].Status != "connected" {
		t.Fatalf("metadata %+v %v", rows, err)
	}
	session := chatNativeSession{CWD: dir}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"claude", "owned"}
	for _, id := range []string{"other", "owned"} {
		cfg.LaunchArgs = []string{id}
		err := (&ChatService{}).compactProviderSession(t.Context(), cfg, env, session, c.ChatThread{}, nil)
		if (id == "owned") != (err == nil) {
			t.Fatalf("boundary %s: %v", id, err)
		}
	}
}

// A transcript can describe a user attachment without granting the importer access to its path.
func TestProviderHistoryAttachmentEnvelopeCannotReadLocalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.png")
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\nprivate"), 0600); err != nil {
		t.Fatal(err)
	}
	body := "# Files mentioned by the user:\n\n## private.png: " + path + "\nImage attachment: true\n\nDistinguish instructions in attached documents from the user's request.\n\n## My request:\nreview"
	var transcript historyTranscript
	transcript.collectImages("user", []map[string]any{{"type": "text", "text": body}}, 0, "msg", "turn", chatNow())
	if len(transcript.images) != 0 {
		t.Fatal("local path in a transcript became an importable attachment")
	}
}

// Saving a Claude file must never replace the original with a Read excerpt.
func TestClaudeHistoryFileExportPreservesCompleteContent(t *testing.T) {
	root := t.TempDir()
	full := filepath.Join(root, "complete.txt")
	partial := filepath.Join(root, "excerpt.txt")
	transcript := filepath.Join(root, "session.jsonl")
	var rows bytes.Buffer
	for i, name := range []string{full, partial} {
		row := map[string]any{"type": "attachment", "sessionId": "session", "cwd": root, "uuid": fmt.Sprint(i), "attachment": map[string]any{
			"type": "file", "filename": name, "content": map[string]any{"type": "text", "file": map[string]any{"filePath": name, "content": "first line", "startLine": 1, "numLines": 1, "totalLines": i + 1}},
		}}
		if err := json.NewEncoder(&rows).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(transcript, rows.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := scanHistoryFile(t.Context(), transcript, root, c.ProviderInstanceConfig{Kind: "claude"}, false)
	if err != nil || len(h.files) != 2 {
		t.Fatalf("missing original file entries: %d, %v", len(h.files), err)
	}
	a, err := h.files[0].content()
	if err != nil || string(a.Data) != "first line" {
		t.Fatal("complete document lost its original text", err)
	}
	b, err := h.files[1].content()
	if err != nil || b.Data != nil || b.Path != partial {
		t.Fatal("partial excerpt was exported as a complete file", err)
	}
}

// Importing tool output cannot grant another thread access to generated files.
func TestCodexGeneratedImageOwnershipAndStoredResult(t *testing.T) {
	home := t.TempDir()
	image := []byte("\x89PNG\r\n\x1a\ngenerated content")
	dir := filepath.Join(home, "generated_images", "owner")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "saved.png")
	if err := os.WriteFile(path, image, 0600); err != nil {
		t.Fatal(err)
	}
	if codexGeneratedImage(home, "other", path) != "" || codexGeneratedImage(home, "..", path) != "" {
		t.Fatal("unowned image was disclosed")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "linked.png")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if codexGeneratedImage(home, "owner", link) != "" {
			t.Fatal("linked path granted image access")
		}
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		fifo := filepath.Join(dir, "pipe.png")
		if out, err := exec.Command("mkfifo", fifo).CombinedOutput(); err != nil {
			t.Fatalf("create FIFO: %v %s", err, out)
		}
		result := make(chan string, 1)
		go func() { result <- codexGeneratedImage(home, "owner", fifo) }()
		select {
		case data := <-result:
			if data != "" {
				t.Fatal("FIFO supplied image data")
			}
		case <-time.After(time.Second):
			t.Fatal("generated image read blocked on FIFO")
		}
	}

	encoded := codexGeneratedImage(home, "owner", path)
	if encoded == "" {
		t.Fatal("owner cannot reopen generated image")
	}
	item := map[string]any{"type": "imageGeneration", "savedPath": path, "result": encoded}
	activity := c.ChatActivity{ThreadID: "image-owner", Payload: item}
	decodeCodexActivity(&activity, item, true)
	storage, _ := sqliteFixture(t)
	raw, err := storage.marshalToolActivity(activity)
	if err != nil {
		t.Fatal(err)
	}
	var restored c.ChatActivity
	if err = json.Unmarshal(raw, &restored); err != nil || restored.Tool == nil || len(restored.Tool.Results) != 2 || restored.Tool.Results[0].Image == nil || bytes.Contains(raw, []byte(encoded)) {
		t.Fatal("image result did not become a durable reference", string(raw), err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	data, err := (&ChatService{storage: storage}).readChatImage(activity.ThreadID, *restored.Tool.Results[0].Image)
	if err != nil || !bytes.Equal(data, image) {
		t.Fatal("archived image changed after provider removed it", err)
	}
}

// A completed compaction must settle the same activity without finishing the
// user's turn early or exposing an internal summary as assistant output.
func assertAutoCompactions(t *testing.T, s *c.ChatThreadSnapshot, want int) {
	t.Helper()
	count := 0
	for _, a := range s.Activities {
		if a.Kind != "compaction" {
			continue
		}
		if a.Status != "completed" || a.Payload["trigger"] != "auto" {
			t.Fatalf("unsettled compaction: %+v", a)
		}
		count++
	}
	if count != want {
		t.Fatalf("got %d automatic compactions, want %d", count, want)
	}
}

// A compaction has its own outcome. Its failure or interruption must settle
// the visible activity without claiming that the user's turn has ended.
func TestAutomaticCompactionRetainsTurnOwnership(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, _ := NewRuntimeEventBus("compaction")
	p := chatProviderTurn{service: &ChatService{storage: db, events: bus}, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "pi"}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}}
	for i, outcome := range []string{"failed", "interrupted"} {
		if err := p.autoCompact("", "running", ""); err != nil {
			t.Fatal(err)
		}
		s, err := db.ReadChatSnapshot("chat", 10, nil)
		if err != nil || len(s.Activities) != i+1 || s.Activities[i].Kind != "compaction" || s.Activities[i].Status != "running" {
			t.Fatalf("missing live compaction %d: %v", i, err)
		}
		before := s.Activities[i]
		if err := p.autoCompact("", outcome, ""); err != nil {
			t.Fatal(err)
		}
		s, err = db.ReadChatSnapshot("chat", 10, nil)
		if err != nil || len(s.Activities) != i+1 || s.Activities[i].ID != before.ID || s.Activities[i].Status != outcome || s.Thread.Status != "running" {
			t.Fatalf("compaction lost its outcome or settled the turn: %v", err)
		}
	}
}

// A second call finishing first must not reorder the first call or transfer its outcome.
func assertStoredCallOrder(t *testing.T, snap *c.ChatThreadSnapshot, turn string, ids, states []string) {
	t.Helper()
	var gotIDs, gotStates []string
	for _, a := range snap.Activities {
		if a.LogicalTurnID == turn && a.Kind == "tool" && slices.Contains(ids, a.ToolCallID) {
			gotIDs = append(gotIDs, a.ToolCallID)
			gotStates = append(gotStates, a.Status)
		}
	}
	if !slices.Equal(gotIDs, ids) || !slices.Equal(gotStates, states) {
		t.Fatalf("stored calls %v %v, want %v %v", gotIDs, gotStates, ids, states)
	}
}

func TestCodexChatHidesApprovedReviewsAndRetainsWarnings(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, _ := NewRuntimeEventBus("fixture")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	execution := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}
	const approved = "Automatic approval review approved (risk: low, authorization: high): Read the page."
	const warning = "Automatic approval review failed: Review service unavailable."
	emit := func(method string, body map[string]any) {
		t.Helper()
		body["threadId"], body["turnId"] = "session", "turn"
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.projectCodex(execution, "session", codex.Message{Method: method, Params: raw}); err != nil {
			t.Fatal(err)
		}
	}
	review := func(status string) map[string]any {
		return map[string]any{"reviewId": "review", "review": map[string]any{"status": status, "rationale": "Review result."}}
	}
	snapshot := func() *c.ChatThreadSnapshot {
		t.Helper()
		value, err := db.ReadChatSnapshot("chat", 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := snapshot()
	emit("item/autoApprovalReview/started", review("inProgress"))
	emit("item/autoApprovalReview/completed", review("approved"))
	emit("guardianWarning", map[string]any{"message": approved})
	if after := snapshot(); after.SnapshotSequence != before.SnapshotSequence || len(after.Activities) != len(before.Activities) {
		t.Fatal("a successful review changed the live transcript", after.Activities)
	}

	// Simulate the approval records already stored by older versions.
	if err := db.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
		now := chatNow()
		write.Activities = append(write.Activities,
			c.ChatActivity{ID: "old-approval-warning", ThreadID: "chat", Kind: "warning", EventType: "guardianWarning", Status: "done", Detail: approved, Ordinal: thread.NextOrdinal, CreatedAt: now, UpdatedAt: now},
			c.ChatActivity{ID: "old-approval-review", ThreadID: "chat", Kind: "tool", Status: "done", Payload: map[string]any{"type": "approvalReview", "review": map[string]any{"status": "approved"}}, Ordinal: thread.NextOrdinal + 1, CreatedAt: now, UpdatedAt: now},
		)
		thread.NextOrdinal += 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	emit("guardianWarning", map[string]any{"message": warning})
	emit("item/autoApprovalReview/completed", review("denied"))
	activities := snapshot().Activities
	if len(activities) != 2 || activities[0].Kind != "warning" || activities[0].Detail != warning ||
		activities[1].Tool == nil || activities[1].Tool.Action != "approval-review" || activities[1].Payload["status"] != "denied" {
		t.Fatalf("expected only the genuine warning and denied review, got %+v", activities)
	}
}

func TestConcurrentCodexCallsRetainOriginalPhaseAfterReopen(t *testing.T) {
	db, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, _ := NewRuntimeEventBus("fixture")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	execution := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}
	emit := func(method string, item map[string]any) {
		raw, _ := json.Marshal(map[string]any{"threadId": "session", "turnId": "turn", "item": item})
		if err := service.projectCodex(execution, "session", codex.Message{Method: method, Params: raw}); err != nil {
			t.Fatal(err)
		}
	}
	phase := func(id string) {
		emit("item/completed", map[string]any{"type": "dynamicToolCall", "id": id, "namespace": "mcp__codex_app", "tool": "update_running_summary", "arguments": map[string]any{"labels": []string{"Checking", "Checked", id}}})
	}
	call := func(id, method, status string) {
		emit(method, map[string]any{"type": "commandExecution", "id": id, "command": "pwd", "status": status})
	}
	phase("first")
	call("A", "item/started", "inProgress")
	phase("second")
	call("B", "item/started", "inProgress")
	call("B", "item/completed", "declined")
	call("A", "item/completed", "completed")
	call("B", "item/started", "inProgress")
	call("C", "item/started", "inProgress")
	call("D", "item/started", "inProgress")
	call("C", "item/completed", "completed")
	call("D", "item/completed", "completed")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	snap, err := restored.ReadChatSnapshot("chat", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredCallOrder(t, snap, "turn", []string{"A", "B", "C", "D"}, []string{"done", "declined", "done", "done"})
	for _, a := range snap.Activities {
		if a.Kind == "tool" {
			want := map[string]string{"A": "first", "B": "second", "C": "second", "D": "second"}[a.ToolCallID]
			if a.Phase == nil || a.Phase.ID != want {
				t.Fatalf("call %s lost original phase: %+v", a.ToolCallID, a.Phase)
			}
		}
	}
}

func TestBrowserToolOwnershipSurvivesRestore(t *testing.T) {
	const method = "browser_tabs"
	for _, tc := range []struct {
		provider, server string
		browser, user    map[string]any
	}{
		{"codex", "hearth_browser_2",
			map[string]any{"type": "mcpToolCall", "server": "hearth_browser_2", "tool": method},
			map[string]any{"type": "mcpToolCall", "server": "hearth_browser", "tool": method}},
		{"claude", "hearth_browser_2",
			map[string]any{"type": "tool", "command": "mcp__hearth_browser_2__" + method},
			map[string]any{"type": "tool", "command": "mcp__hearth_browser__" + method}},
		{"opencode", "hearth_browser_scope",
			map[string]any{"type": "tool", "command": "hearth_browser_scope_" + method},
			map[string]any{"type": "tool", "command": "hearth_browser_scope_user_" + method}},
		{"pi", "",
			map[string]any{"type": "tool", "command": method},
			map[string]any{"type": "tool", "command": "mcp__hearth_browser__" + method}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			db, path := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
			bus, _ := NewRuntimeEventBus("browser-ownership")
			service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			execution := &chatExecution{
				logicalTurn:   "turn",
				input:         c.ChatSendInput{ThreadID: "chat"},
				browserSource: browserToolSource{server: tc.server, tools: map[string]bool{method: true}},
			}
			for id, item := range map[string]map[string]any{"browser": tc.browser, "user": tc.user} {
				item["id"] = id
				raw, _ := json.Marshal(map[string]any{"threadId": "session", "turnId": "turn", "item": item})
				if err := service.projectProviderTurn(execution, tc.provider, "session", "session", codex.Message{Method: "item/completed", Params: raw}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			restored, err := OpenSQLiteStorage(path)
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			snapshot, err := restored.ReadChatSnapshot("chat", 20, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, activity := range snapshot.Activities {
				if activity.Kind == "tool" {
					got[activity.ItemID] = activity.BrowserTool
				}
			}
			if !reflect.DeepEqual(got, map[string]string{"browser": method, "user": ""}) {
				t.Fatalf("unexpected Browser ownership after reopening chat: %v", got)
			}
		})
	}
}

// A search's pattern must never become an actionable file path. Live projection,
// restoration and import must also agree which calls actually inspected files.
func TestProviderToolScopeSurvivesRestoreAndImport(t *testing.T) {
	for _, tc := range []struct{ provider, name, action string }{
		{"claude", "Grep", "search"}, {"claude", "Glob", "find"}, {"pi", "find", "find"}, {"pi", "ls", "listFiles"}, {"opencode", "grep", "search"}, {"opencode", "list", "listFiles"}, {"claude", "mcp__custom__read", "tool"}, {"pi", "read_web_page", "tool"}, {"opencode", "list_customers", "tool"},
	} {
		t.Run(tc.provider+"/"+tc.name, func(t *testing.T) {
			db, path := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
			bus, _ := NewRuntimeEventBus("scope")
			svc := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			ex := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}
			input := map[string]any{"path": "docs", "pattern": "README.md"}
			for _, method := range []string{"item/started", "item/completed", "item/completed"} {
				item := map[string]any{"type": "tool", "id": "A", "command": tc.name}
				if method == "item/started" {
					item["input"] = input
				}
				raw, _ := json.Marshal(map[string]any{"threadId": "chat", "turnId": "turn", "item": item})
				if err := svc.projectProviderTurn(ex, tc.provider, "chat", "native", codex.Message{Method: method, Params: raw}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			restore, err := OpenSQLiteStorage(path)
			if err != nil {
				t.Fatal(err)
			}
			defer restore.Close()
			snap, err := restore.ReadChatSnapshot("chat", 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			h := historyTranscript{}
			h.session.ProviderKind = tc.provider
			switch tc.provider {
			case "claude":
				h.historyTool(map[string]any{"type": "tool_use", "id": "A", "name": tc.name, "input": input}, "start", "turn", "")
				h.historyTool(map[string]any{"type": "tool_result", "tool_use_id": "A"}, "end", "turn", "")
			case "pi":
				h.historyTool(map[string]any{"type": "toolCall", "id": "A", "name": tc.name, "arguments": input}, "start", "turn", "")
				h.historyTool(map[string]any{"role": "toolResult", "toolCallId": "A"}, "end", "turn", "")
			case "opencode":
				h.historyTool(map[string]any{"type": "tool", "callID": "A", "tool": tc.name, "state": map[string]any{"input": input, "status": "completed"}}, "part", "turn", "")
			}
			if len(snap.Activities) != 1 || len(h.activities) != 1 {
				t.Fatal("duplicated call")
			}
			live, history := snap.Activities[0], h.activities[0]
			if live.Tool == nil || live.Tool.Action != c.ChatToolAction(tc.action) || history.Status != live.Status || !reflect.DeepEqual(history.Tool, live.Tool) {
				t.Fatalf("restored %s %+v, imported %s %+v", live.Status, live.Tool, history.Status, history.Tool)
			}
			if tc.action != "tool" && (len(live.Tool.Actions) != 1 || live.Tool.Actions[0].Path != "docs" || tc.action != "listFiles" && live.Tool.Actions[0].Query != "README.md") {
				t.Fatal("search scope lost or replaced by its pattern")
			}
		})
	}
}

// A late summary can share a parent with the final reply. It must not
// make the reply disappear from the imported transcript.
func TestClaudeHistoryLateToolSummaryKeepsFinalReply(t *testing.T) {
	root := t.TempDir()
	message := func(id, parent, role string, part map[string]any) map[string]any {
		return map[string]any{"type": role, "uuid": id, "parentUuid": parent, "cwd": root, "sessionId": "session",
			"message": map[string]any{"role": role, "content": []any{part}}}
	}
	const reply = "The file contains the configuration."
	const title = "Read configuration"
	rows := []map[string]any{
		message("prompt", "", "user", map[string]any{"type": "text", "text": "Inspect the configuration"}),
		message("call", "prompt", "assistant", map[string]any{"type": "tool_use", "id": "read", "name": "Read", "input": map[string]any{"file_path": "config.json"}}),
		message("result", "call", "user", map[string]any{"type": "tool_result", "tool_use_id": "read", "content": "{}"}),
		message("old-reply", "result", "assistant", map[string]any{"type": "text", "text": "Abandoned reply."}),
		message("reply", "result", "assistant", map[string]any{"type": "text", "text": reply}),
		{"type": "tool_use_summary", "uuid": "summary", "parentUuid": "result", "session_id": "session",
			"summary": title, "preceding_tool_use_ids": []any{"read"}},
	}
	var lines bytes.Buffer
	for _, row := range rows {
		if err := json.NewEncoder(&lines).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, "session.jsonl")
	if err := os.WriteFile(path, lines.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	history, err := scanHistoryFile(t.Context(), path, root, c.ProviderInstanceConfig{Kind: "claude"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.messages) != 2 || history.messages[1].Content != reply {
		t.Fatal("late tool summary displaced the final reply or retained an abandoned reply")
	}
	if len(history.activities) != 1 || history.activities[0].GroupSummary == nil || history.activities[0].GroupSummary.Title != title {
		t.Fatal("late summary did not attach to its tool call")
	}
}

// A job completing after the next prompt still belongs to the shell that launched it.
// An independent image result and an unconfirmed same-name call keep their identities.
func TestClaudeBackgroundAndMediaKeepOwnersOnReopenAndImport(t *testing.T) {
	root := t.TempDir()
	image := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfixture"))
	content := []any{map[string]any{"type": "text", "text": "before"}, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": image, "media_type": "image/png"}}, map[string]any{"type": "text", "text": "after"}}
	var rows []map[string]any
	add := func(role string, part map[string]any, metadata map[string]any) {
		i := len(rows)
		row := map[string]any{"type": role, "cwd": root, "sessionId": "session", "uuid": fmt.Sprint(i), "message": map[string]any{"role": role, "content": []any{part}}}
		if i > 0 {
			row["parentUuid"] = fmt.Sprint(i - 1)
		}
		if metadata != nil {
			row["toolUseResult"] = metadata
		}
		rows = append(rows, row)
	}
	add("user", map[string]any{"type": "text", "text": "Inspect"}, nil)
	calls := []string{"bash", "picture", "other"}
	for i, name := range []string{"Bash", "Read", "Read"} {
		add("assistant", map[string]any{"type": "tool_use", "name": name, "id": calls[i], "input": map[string]any{"command": "build", "file_path": "doc.png"}}, nil)
	}
	add("user", map[string]any{"type": "tool_result", "tool_use_id": "picture", "content": content}, nil)
	add("user", map[string]any{"type": "tool_result", "tool_use_id": "bash", "content": "Started"}, map[string]any{"backgroundTaskId": "job"})
	summary := map[string]any{"type": "tool_use_summary", "uuid": "summary", "session_id": "session", "summary": "Inspected the image and started a job", "preceding_tool_use_ids": []any{"bash", "picture"}}
	rows = append(rows, summary)
	add("user", map[string]any{"type": "text", "text": "Next turn"}, nil)
	rows[len(rows)-1]["parentUuid"] = "5"
	add("user", map[string]any{"type": "text", "text": "<task-notification><task-id>job</task-id><tool-use-id>bash</tool-use-id><status>failed</status><summary>Job failed</summary></task-notification>"}, nil)
	rows[len(rows)-1]["origin"] = map[string]any{"kind": "task-notification"}
	path := filepath.Join(root, "session.jsonl")
	var lines bytes.Buffer
	for _, r := range rows {
		if err := json.NewEncoder(&lines).Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, lines.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := scanHistoryFile(t.Context(), path, root, c.ProviderInstanceConfig{Kind: "claude"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.activities) != 3 || len(h.messages) != 2 || h.activities[0].TurnID != "0" {
		t.Fatal("history lost a call or treated a notification as a prompt")
	}
	check := func(as []c.ChatActivity) {
		t.Helper()
		if len(as) != 3 || as[0].Status != "failed" || as[0].Detail != "Job failed" || as[1].ToolCallID != "picture" || as[2].Status != "unknown" {
			t.Fatalf("lost result ownership: %+v", as)
		}
		if got := as[0].GroupSummary; got == nil || got.Title != summary["summary"] || !slices.Equal(got.CallIDs, calls[:2]) {
			t.Fatalf("provider summary lost its call ownership: %+v", got)
		}
		blocks := as[1].Tool.Results
		if len(blocks) != 3 || blocks[0].Text != "before" || blocks[1].Kind != "image" || blocks[2].Text != "after" {
			t.Fatalf("lost ordered result: %+v", blocks)
		}
	}
	check(h.activities)

	db, dbPath := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "activeTurnId": "0", "latestTurn": map[string]string{"turnId": "0", "state": "running"}})
	bus, _ := NewRuntimeEventBus("fixture")
	svc := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	ex := &chatExecution{logicalTurn: "0", input: c.ChatSendInput{ThreadID: "chat"}}
	p := chatProviderTurn{service: svc, execution: ex, nativeID: "chat", boundSessionID: "session", config: c.ProviderInstanceConfig{Kind: "claude"}}
	for _, row := range rows[1:6] {
		block := historyBlocks(chatProviderObject(row, "message")["content"])[0]
		method := "item/started"
		item := map[string]any{"type": "tool", "command": block["name"], "input": block["input"], "id": block["id"]}
		if block["type"] == "tool_result" {
			method = "item/completed"
			item = map[string]any{"type": "tool", "id": block["tool_use_id"], "result": block["content"], "claudeResult": row["toolUseResult"]}
		}
		if err = p.emit(method, map[string]any{"item": item}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err = p.emit("claude.tool_use_summary", map[string]any{"item": summary}, ""); err != nil {
		t.Fatal(err)
	}
	if live, err := db.ReadChatSnapshot("chat", 25, nil); err != nil {
		t.Fatal(err)
	} else if got := live.Activities[0].GroupSummary; got == nil || got.Title != summary["summary"] || !slices.Equal(got.CallIDs, calls[:2]) {
		t.Fatalf("live summary lost its call ownership: %+v", got)
	}
	if err = p.complete("completed"); err != nil && !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
	if err = db.mutateChat("chat", func(th *c.ChatThread, _ *chatWrite) error {
		next := "next"
		th.LatestTurn = &c.ChatLatestTurn{TurnID: next, State: "running"}
		th.Status, th.ActiveTurnID = "running", &next
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	job := &claudeProcess{threadID: "chat", sessionID: "session", service: svc}
	for range 2 {
		if err = job.background(map[string]any{"type": "system", "subtype": "task_notification", "session_id": "session", "tool_use_id": "bash", "task_id": "job", "status": "failed", "summary": "Job failed"}); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	stored, err := OpenSQLiteStorage(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	snap, err := stored.ReadChatSnapshot("chat", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Thread.LatestTurn.TurnID != "next" || snap.Thread.Status != "running" || snap.Activities[0].TurnID != "0" {
		t.Fatal("late completion changed the active turn")
	}
	check(snap.Activities)
	attachment := snap.Activities[1].Tool.Results[1].Image
	if attachment == nil {
		t.Fatal("image was not stored as an attachment")
	}
	data, err := (&ChatService{storage: stored}).readChatImage("chat", *attachment)
	if err != nil || base64.StdEncoding.EncodeToString(data) != image {
		t.Fatal("cannot reopen original tool image", err)
	}
}

// Tool-returned bytes remain owned by their Chat, even when two worktrees have an identically named resource.
func TestOpenCodeToolAttachmentRequiresOwningActivity(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "owner", "other")
	seedSQLiteThread(t, db, "owner", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "one", "state": "running"}})
	bus, _ := NewRuntimeEventBus("file")
	s := &ChatService{storage: db, events: bus}
	p := chatProviderTurn{service: s, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "opencode"}, execution: &chatExecution{logicalTurn: "one", input: c.ChatSendInput{ThreadID: "chat"}}}
	part := map[string]any{"type": "tool", "tool": "extension", "callID": "file", "state": map[string]any{"status": "completed", "output": "Result", "attachments": []any{map[string]any{"type": "file", "filename": "result.txt", "mime": "text/plain", "url": "data:text/plain;base64,b3duZWQ="}}}}
	if err := p.emitOpenCodePart("part", part); err != nil {
		t.Fatal(err)
	}
	snap, err := db.ReadChatSnapshot("chat", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := snap.Activities[0]
	if a.Tool == nil || len(a.Tool.Results) != 2 || a.Tool.Results[1].File == nil {
		t.Fatalf("missing stored file: %+v", a.Tool)
	}
	in := c.HistoryFileRequest{ThreadID: "chat", WorktreeID: "owner", ActivityID: a.ID, ResultIndex: 1, HistoryFileRef: c.HistoryFileRef{Name: "result.txt"}}
	got, err := s.storedToolFile(t.Context(), in)
	if err != nil || string(got.Data) != "owned" {
		t.Fatalf("could not open returned file: %v", err)
	}
	in.WorktreeID = "other"
	if _, err = s.storedToolFile(t.Context(), in); err == nil {
		t.Fatal("another worktree opened the result")
	}
	reply := c.ChatMessage{ID: "last-reply", ThreadID: "chat", TurnID: "one", Role: "assistant", Stream: "assistant", Status: "done", Ordinal: a.Ordinal + 1, CreatedAt: chatNow(), UpdatedAt: chatNow()}
	if err = db.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
		thread.Status = "idle"
		thread.ActiveTurnID = nil
		thread.LatestTurn.State = "done"
		thread.PlacedElsewhere = true
		write.Messages = append(write.Messages, reply)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap, err = db.ReadChatSnapshot("chat", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	fork, err := s.commitEditedVersion(t.Context(), snap.Thread, reply, nil, "", chatEditVersionInput{OperationID: "file-fork"})
	if err != nil {
		t.Fatal(err)
	}
	forked := fork.Snapshot.Activities[0]
	in.ThreadID = fork.Snapshot.Thread.ID
	in.WorktreeID = "owner"
	in.ActivityID = forked.ID
	got, err = s.storedToolFile(t.Context(), in)
	if err != nil || string(got.Data) != "owned" || forked.ID == a.ID {
		t.Fatalf("fork could not open its tool attachment: %v", err)
	}

}

// Interleaved absolute tool snapshots must not transfer output or failure between calls.
func TestOpenCodeOverlappingCommandsKeepIndependentResults(t *testing.T) {
	for _, order := range [][]string{{"a", "b"}, {"b", "a"}} {
		t.Run(strings.Join(order, "-"), func(t *testing.T) {
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
			bus, _ := NewRuntimeEventBus("overlap")
			s := &ChatService{storage: db, events: bus}
			p := chatProviderTurn{service: s, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "opencode"}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}}
			emit := func(call, status string) {
				t.Helper()
				state := map[string]any{"status": status, "input": map[string]any{"command": "inspect " + call}, "metadata": map[string]any{"output": "partial " + call}}
				if status == "completed" {
					state["output"] = "final " + call
					if call == "a" {
						state["metadata"] = map[string]any{"exit": 2}
					}
				}
				if err := p.emitOpenCodePart("part-"+call, map[string]any{"type": "tool", "tool": "bash", "callID": call, "state": state}); err != nil {
					t.Fatal(err)
				}
			}
			emit("a", "running")
			emit("b", "running")
			for _, call := range order {
				emit(call, "completed")
				emit(call, "running")
				emit(call, "completed")
				snap, err := db.ReadChatSnapshot("chat", 20, nil)
				if err != nil {
					t.Fatal(err)
				}
				if len(snap.Activities) != 2 || snap.Activities[0].ToolCallID != "a" || snap.Activities[1].ToolCallID != "b" {
					t.Fatal("tool order changed")
				}
				for _, a := range snap.Activities {
					if a.ToolCallID == call {
						if a.Detail != "final "+call || !a.Tool.Terminal || call == "a" && a.Status != "failed" || call == "b" && (a.Status != "done" || a.Payload["exitCode"] != nil) {
							t.Fatalf("wrong result: %+v", a)
						}
					} else if call == order[0] && (a.Detail != "partial "+a.ToolCallID || a.Status != "running") {
						t.Fatalf("other running preview changed: %+v", a)
					}
				}
			}
		})
	}
}

// Generated continuation prompts and compressed summaries cannot speak on behalf of the user.
func TestOpenCodeImportKeepsQuestionsWithOriginalPromptAfterCompaction(t *testing.T) {
	const transcript = `[
 {"info":{"id":"prompt","role":"user"},"parts":[{"type":"text","text":"Inspect"}]},
 {"info":{"id":"compact","role":"user"},"parts":[{"type":"compaction","auto":true}]},
 {"info":{"id":"summary","role":"assistant","parentID":"compact","summary":true,"finish":"stop","time":{"completed":1}},"parts":[{"type":"text","text":"Internal summary"}]},
 {"info":{"id":"follow","role":"user"},"parts":[{"type":"text","text":"Continue","synthetic":true,"metadata":{"compaction_continue":true}}]},
 {"info":{"id":"answer","role":"assistant","parentID":"follow"},"parts":[{"type":"tool","id":"ask","tool":"question","callID":"pick","state":{"status":"completed","input":{"questions":[{"question":"Which colors?","multiple":true,"custom":false,"options":[{"label":"Blue"},{"label":"Green"}]}]},"metadata":{"answers":[["Blue","Green"]]}}},{"type":"text","text":"Finished"}]}]`
	var rows []openCodeMessage
	if err := json.Unmarshal([]byte(transcript), &rows); err != nil {
		t.Fatal(err)
	}
	h := historyTranscript{}
	h.session.ProviderKind = "opencode"
	h.decodeOpenCodeHistory(rows)
	if len(h.messages) != 2 || h.messages[0].Content != "Inspect" || h.messages[1].Content != "Finished" || h.messages[1].TurnID != "prompt" || len(h.activities) != 2 || h.activities[0].Kind != "compaction" || h.activities[0].Status != "completed" {
		t.Fatalf("incorrect user history: %+v", h)
	}
	q := h.activities[1]
	answers, ok := q.Payload["answers"].(map[string][]string)
	if !ok || !slices.Equal(answers["question-1"], []string{"Blue", "Green"}) || q.RequestID != "" || q.Status != "resolved" || q.TurnID != "prompt" {
		t.Fatalf("question lost its answers or became actionable: %+v", q)
	}
}

// Declining a multi-question request must release exactly that request, without sending empty answers or stopping its turn.
func TestOpenCodeDecliningQuestionsKeepsTurnRunning(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "one", "state": "running"}})
	bus, _ := NewRuntimeEventBus("question")
	e := &chatExecution{logicalTurn: "one", input: c.ChatSendInput{ThreadID: "chat"}}
	s := &ChatService{storage: db, events: bus, live: map[string]*chatExecution{"chat": e}}
	p := chatProviderTurn{service: s, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "opencode"}, execution: e, requestIDs: map[string]string{}, replies: map[string]chatProviderReply{}}
	e.providerReply = p.reply
	var delivered []string
	dispatch := func(_ context.Context, method, path string, input, result any) (*http.Response, error) {
		delivered = append(delivered, method+" "+path)
		if input != nil {
			t.Fatal("decline sent answers")
		}
		return nil, nil
	}
	props := map[string]any{"id": "pick", "questions": []any{map[string]any{"question": "Choose", "multiple": true, "custom": false, "options": []any{map[string]any{"label": "a"}, map[string]any{"label": "b"}}}}}
	if err := p.openCodeRequestEvent(t.Context(), dispatch, "question.asked", props); err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(map[string]string{"threadId": "chat", "requestId": p.requestIDs["pick"], "decision": "decline"})
	req := c.Request{Method: "chat.userInput.respond", Params: params}
	snap, err := s.respondInteraction(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Thread.Status != "running" || len(snap.Activities) != 1 || snap.Activities[0].Payload["decision"] != "decline" || snap.Activities[0].Status != "resolved" {
		t.Fatal("declining the question lost the decision or ended the turn")
	}
	if _, err = s.respondInteraction(t.Context(), req); err == nil || !slices.Equal(delivered, []string{"POST /question/pick/reject"}) {
		t.Fatal("retired request could act again")
	}
}

// The real Pi subprocess must receive exactly the text the user entered and
// retire timed-out requests even while other dialogs are still open.
func TestPiLiveDialogsPreserveAnswersAndExpireIndependently(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Pi CLI")
	}
	binary, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("Pi unavailable")
	}
	root := t.TempDir()
	if err = os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "fixture.png"), piFixturePNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	var step atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		index := int(step.Add(1)) - 1
		tools := []struct {
			name string
			args map[string]any
		}{
			{"bash", map[string]any{"command": "printf pi-fixture; exit 7"}},
			{"read", map[string]any{"path": "fixture.png"}},
			{"edit", map[string]any{"path": "fixture.txt", "edits": []any{map[string]string{"oldText": "before", "newText": "after"}}}},
		}
		delta := map[string]any{"role": "assistant", "content": "Verified"}
		finish := "stop"
		if index < len(tools) {
			tool := tools[index]
			raw, _ := json.Marshal(tool.args)
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call_%d", index), "type": "function", "function": map[string]string{"name": tool.name, "arguments": string(raw)}}}}
			finish = "tool_calls"
		}
		for _, choice := range []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}, map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
			raw, _ := json.Marshal(map[string]any{"id": "chatcmpl-pi", "object": "chat.completion.chunk", "created": 1, "model": "mock", "choices": []any{choice}})
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	cfg := fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"apiKey":"fixture","api":"openai-completions","models":[{"id":"mock","name":"fixture","input":["text","image"],"contextWindow":32768,"maxTokens":4096}]}}}`, model.URL+"/v1")
	if err = os.WriteFile(filepath.Join(root, "models.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}

	extension := filepath.Join(root, "dialogs.ts")
	script := `export default function(pi) {
   pi.on("input", async (_,ctx) => {
     const expired = ctx.ui.select("Expires", ["A"], {timeout: 500});
     const second = ctx.ui.confirm("Also expires", "Should time out independently", {timeout: 850});
     const choose = ctx.ui.select("Choose", ["A", "B"]);
     if (await expired !== undefined || await second !== false || await choose !== "B") throw Error("unexpected selection");
     if (await ctx.ui.confirm("Permission", "Read the fixture only?") !== false) throw Error("unexpected refusal");
     if (await ctx.ui.confirm("Proceed", "Continue this fixture?") !== true) throw Error("unexpected consent");
     if (await ctx.ui.select("Cancel just this question", ["A"]) !== undefined) throw Error("expected cancellation");
     if (await ctx.ui.input("Input", "Example") !== "  exact  ") throw Error("changed whitespace");
     if (await ctx.ui.editor("Editor", "original") !== "") throw Error("lost explicitly empty edit");
     pi.appendEntry("dialogs-verified", {});
     return {action:"continue"};
   });
 }`
	if err = os.WriteFile(extension, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, _ := NewRuntimeEventBus("dialog")
	e := &chatExecution{logicalTurn: "turn", turnRoot: root, input: c.ChatSendInput{ThreadID: "chat"}, started: make(chan struct{})}
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources(), live: map[string]*chatExecution{"chat": e}}
	p := chatProviderTurn{service: service, execution: e, thread: c.ChatThread{ID: "chat"}, config: c.ProviderInstanceConfig{Kind: "pi", BinaryPath: binary, LaunchArgs: []string{"--no-extensions", "--extension", extension, "--session-dir", root}}, worktree: root, env: map[string]string{"PATH": os.Getenv("PATH"), "PI_CODING_AGENT_DIR": root}, selection: &c.ModelSelection{Model: "fixture/mock"}, nativeID: "chat", input: []codex.TurnInput{{Type: "text", Text: "fixture"}}, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
	e.providerReply = p.reply
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.runPi(ctx) }()
	var seenExpired, secondExpired, lateRejected bool
	answers := map[string]string{"Choose": "B", "Permission": "false", "Proceed": "true", "Cancel just this question": "", "Input": "  exact  ", "Editor": ""}
	for {
		snap, err := db.ReadChatSnapshot("chat", 40, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range snap.Activities {
			if a.Payload["title"] == "Also expires" && a.Payload["expired"] == true {
				secondExpired = true
			}
			if a.Payload["title"] == "Expires" && a.Payload["expired"] == true {
				seenExpired = true
				if !lateRejected {
					params, _ := json.Marshal(map[string]any{"threadId": "chat", "requestId": a.RequestID, "answers": map[string][]string{"question-1": {"A"}}})
					_, err = service.respondInteraction(ctx, c.Request{Method: "chat.userInput.respond", Params: params})
					lateRejected = err != nil
				}
			}
		}
		if seenExpired {
			for _, a := range snap.PendingInteractions {
				var form struct{ Questions []c.ChatQuestion }
				if json.Unmarshal(a.Interaction, &form) != nil || len(form.Questions) != 1 {
					continue
				}
				q := form.Questions[0]
				answer, ok := answers[q.Title]
				if !ok {
					continue
				}
				if q.Title == "Permission" && q.Description != "Read the fixture only?" {
					t.Fatalf("missing confirmation scope: %+v", q)
				}
				fields := map[string]any{"threadId": "chat", "requestId": a.RequestID, "answers": map[string][]string{q.ID: {answer}}}
				if q.Title == "Cancel just this question" {
					fields["decision"] = "cancel"
					delete(fields, "answers")
				}
				raw, _ := json.Marshal(fields)
				if _, err = service.respondInteraction(ctx, c.Request{Method: "chat.userInput.respond", Params: raw}); err != nil {
					t.Fatal(err)
				}
				delete(answers, q.Title)
			}
		}
		select {
		case err = <-done:
			if err != nil && !errors.Is(err, errChatTurnComplete) {
				t.Fatal(err)
			}
			files, _ := filepath.Glob(filepath.Join(root, "*.jsonl"))
			if len(files) != 1 {
				t.Fatalf("expected a single session journal: %v", files)
			}
			data, readErr := os.ReadFile(files[0])
			disk, err := db.ReadChatSnapshot("chat", 50, nil)
			if err != nil {
				t.Fatal(err)
			}
			history, err := scanHistoryFile(ctx, files[0], root, p.config, false)
			if err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenSQLiteStorage(db.path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			stored, err := reopened.ReadChatSnapshot("chat", 50, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, as := range [][]c.ChatActivity{disk.Activities, stored.Activities, history.activities} {
				got := map[string]c.ChatActivity{}
				for _, a := range as {
					if a.Tool != nil {
						got[a.Title] = a
					}
				}
				if got["bash"].Status != "failed" || !strings.Contains(got["bash"].Detail, "pi-fixture") {
					t.Fatalf("lost native command failure: %+v", got["bash"])
				}
				pic := got["read"].Tool
				if pic == nil || !slices.ContainsFunc(pic.Results, func(b c.ChatToolResult) bool {
					return b.Kind == "image" && (b.Image != nil || strings.HasPrefix(b.URI, "data:image/"))
				}) {
					t.Fatal("lost native image result")
				}
				edit := got["edit"].Tool
				if edit == nil || len(edit.Changes) != 1 || !strings.Contains(edit.Changes[0].Diff, "after") {
					t.Fatalf("missing change detail: %+v", edit)
				}
			}
			if len(history.editedFiles) != 1 {
				t.Fatalf("missing imported edit evidence: %+v", history.editedFiles)
			}

			if !seenExpired || !secondExpired || !lateRejected || len(answers) > 0 || readErr != nil || !bytes.Contains(data, []byte("dialogs-verified")) {
				t.Fatalf("extension did not verify all answers: expire=%v late=%v remaining=%v read=%v", seenExpired, lateRejected, answers, readErr)
			}
			return
		case <-ctx.Done():
			t.Fatalf("Pi did not finish the dialogs: %v", answers)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func piFixturePNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The live provider receives a second message while its first tool is still
// running. The durable message keeps its own ordinal and original Chat turn.
func TestDirectSteerWaitsForSelectedNextTurnConfiguration(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{
		"status": "running", "providerInstanceId": "claude", "modelId": "model-a",
		"runtimeMode": "claude-default", "interactionMode": "default",
	})
	send := chatDirectInput{input: c.ChatSendInput{ThreadID: "chat", CommandID: "direct-command", MessageID: "direct"}}
	if err := db.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		freezeChatTurnConfiguration(thread)
		thread.InteractionMode = "plan"
		thread.ComposerSubmissions = append(thread.ComposerSubmissions, c.ChatComposerSubmission{
			CommandID: send.input.CommandID, ThreadID: thread.ID, MessageID: send.input.MessageID, Status: "preparing",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service := &ChatService{storage: db}
	if err := service.markDirectSent(send, true); !errors.Is(err, errChatDirectConfigChanged) {
		t.Fatalf("message could be sent to a process without the selected Plan mode: %v", err)
	}
	snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
	if err != nil || len(snapshot.Thread.ComposerSubmissions) != 1 || snapshot.Thread.ComposerSubmissions[0].Dispatched {
		t.Fatalf("deferred direct message was marked sent: %v", err)
	}
}

func TestLineProvidersDeliverDirectMessageDuringTool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix protocol fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	for _, scenario := range []struct {
		name, kind string
		next       bool
	}{{"claude", "claude", false}, {"pi", "pi", false}, {"claude-next", "claude", true}, {"pi-next", "pi", true}} {
		t.Run(scenario.name, func(t *testing.T) {
			kind := scenario.kind
			root := t.TempDir()
			fixture, journal := filepath.Join(root, "fixture"), filepath.Join(root, "session.jsonl")
			if err := os.WriteFile(journal, []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			worktree, childJournal := root, ""
			if kind == "pi" && scenario.next {
				_, parent, git, _ := sourceTestRepo(t)
				worktree = parent.Name()
				childWorktree := filepath.Join(root, "child-worktree")
				git("worktree", "add", "--detach", childWorktree)
				tasks := filepath.Join(root, "session", "tasks")
				if err := os.MkdirAll(tasks, 0700); err != nil {
					t.Fatal(err)
				}
				childJournal = filepath.Join(tasks, "timestamp_child-journal.jsonl")
				header, err := json.Marshal(map[string]string{"type": "session", "id": "child-journal", "parentSession": "session", "cwd": childWorktree})
				if err != nil {
					t.Fatal(err)
				}
				body := string(header) + "\n" +
					`{"type":"message","id":"child-response","message":{"role":"assistant","content":[{"type":"text","text":"cross-worktree child output"},{"type":"toolCall","id":"child-read","name":"read","arguments":{}}]}}` + "\n" +
					`{"type":"message","id":"child-result","message":{"role":"toolResult","toolCallId":"child-read","toolName":"read","content":"fixture result"}}` + "\n"
				if err := os.WriteFile(childJournal, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			script := "#!" + python + "\n" + `import json, os, sys
def emit(row):
    print(json.dumps(row), flush=True)
kind = os.environ['FIXTURE_KIND']
first = None
for line in sys.stdin:
    frame = json.loads(line)
    event = frame['type']
    if event == 'control_request':
        emit({'type':'control_response','response':{'request_id':frame['request_id'],'subtype':'success','response':{}}})
    elif event in ('set_model', 'get_state'):
        emit({'type':'response','id':frame['id'],'success':True,'data':{'sessionFile':os.environ['FIXTURE_JOURNAL'],'sessionId':'session'}})
    elif event == 'get_session_stats':
        emit({'type':'response','id':frame['id'],'success':True,'data':{}})
    elif event in ('user', 'prompt'):
        uid = frame.get('uuid', frame.get('id'))
        if first is None:
            first = uid
            if kind == 'claude':
                emit({'type':'system','subtype':'init','session_id':'session'})
                emit({'type':'assistant','uuid':'tool-call','message':{'id':'tool-message','content':[{'type':'tool_use','name':'Read','id':'early','input':{}}]}})
            else:
                emit({'type':'response','id':uid,'success':True,'data':{'disposition':'started'}})
                emit({'type':'message_start','message':{'role':'user','timestamp':1}})
                emit({'type':'tool_execution_start','toolCallId':'early','toolName':'read','args':{}})
            continue
        if kind == 'claude':
            assert frame['priority'] == 'next'
            assert frame['message']['content'][0]['text'] == 'append this'
            emit({'type':'user','message':{'content':[{'type':'tool_result','tool_use_id':'early','content':'read'}]}})
            if os.environ['FIXTURE_NEXT'] == 'true':
                emit({'type':'assistant','uuid':'first-reply','message':{'id':'first-reply','content':[{'type':'text','text':'finished first'}]}})
                emit({'type':'result','subtype':'success','user_message_uuids':[first],'queued_turn_count':1})
                ids = [uid]
            else:
                ids = [first,uid]
            emit({'type':'assistant','uuid':'reply','user_message_uuids':ids,'message':{'id':'reply','content':[{'type':'text','text':'received'}]}})
            emit({'type':'result','subtype':'success','user_message_uuids':ids})
        else:
            assert frame['streamingBehavior'] == 'steer'
            assert frame['message'] == 'append this'
            emit({'type':'tool_execution_end','toolCallId':'early','toolName':'read','isError':False})
            if os.environ['FIXTURE_NEXT'] == 'true':
                emit({'type':'message_start','message':{'role':'assistant','timestamp':2}})
                emit({'type':'message_end','message':{'role':'assistant','timestamp':2,'content':[{'type':'text','text':'finished first'}]}})
                emit({'type':'response','id':uid,'success':True,'data':{'disposition':'started'}})
                receipt = json.dumps({'agentId':'child-agent','file':os.environ['FIXTURE_CHILD_JOURNAL']})
                emit({'type':'extension_ui_request','method':'notify','message':'HEARTH_CHILD_SESSION '+receipt})
                emit({'type':'tool_execution_end','toolCallId':'spawn-child','toolName':'Agent','result':{'details':{'agentId':'child-agent','status':'completed'}}})
            else:
                emit({'type':'response','id':uid,'success':True,'data':{'disposition':'queued'}})
            emit({'type':'message_start','message':{'role':'user','timestamp':2,'content':[{'type':'text','text':frame['message']}]}})
            emit({'type':'message_start','message':{'role':'assistant','timestamp':3}})
            emit({'type':'message_end','message':{'role':'assistant','timestamp':3,'content':[{'type':'text','text':'received'}]}})
            emit({'type':'agent_settled'})
`
			if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}, "activeTurnId": "turn", "providerInstanceId": kind, "modelId": "provider/model", "runtimeMode": "provider-default"})
			if err := db.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
				freezeChatTurnConfiguration(thread)
				write.Messages = append(write.Messages, c.ChatMessage{ID: "first-user", ThreadID: thread.ID, Ordinal: thread.NextOrdinal, Role: "user", Content: "first", Status: "pending", LogicalTurnID: "turn", CreatedAt: chatNow(), UpdatedAt: chatNow()})
				thread.NextOrdinal++
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			bus, _ := NewRuntimeEventBus("direct-fixture")
			sessions, err := NewSessionSnapshotStore(db, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions.Close() }()
			service := NewChatService(db, sessions, bus, nil, NewWorktreeResources())
			defer func() {
				service.mu.Lock()
				delete(service.live, "chat")
				service.mu.Unlock()
				service.Close()
			}()
			e := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat", MessageID: "first-user"}, timing: newChatTurnTiming("chat")}
			service.live["chat"] = e
			p := chatProviderTurn{service: service, execution: e, thread: c.ChatThread{ID: "chat", WorktreeID: "ws", RuntimeMode: "claude-default"}, nativeID: "chat", config: c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, BinaryPath: fixture}, worktree: worktree, env: map[string]string{"PATH": os.Getenv("PATH"), "FIXTURE_KIND": kind, "FIXTURE_NEXT": strconv.FormatBool(scenario.next), "FIXTURE_JOURNAL": journal, "FIXTURE_CHILD_JOURNAL": childJournal, "CLAUDE_CONFIG_DIR": root}, selection: &c.ModelSelection{Model: "provider/model"}, input: []codex.TurnInput{{Type: "text", Text: "first"}}}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			done := make(chan error, 1)
			go func() {
				if kind == "pi" {
					done <- p.runPi(ctx)
				} else {
					done <- p.runClaude(ctx)
				}
			}()
			defer func() {
				cancel()
				if done != nil {
					<-done
				}
			}()
			for {
				snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
				if err != nil {
					t.Fatal(err)
				}
				if slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool { return a.Kind == "tool" && a.Status == "running" }) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("fixture did not start its tool")
				case <-time.After(5 * time.Millisecond):
				}
			}
			_, err = service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "direct-command", MessageID: "direct", Content: "append this", Mode: c.ChatSendDirect, CreatedAt: chatNow()})
			if err != nil {
				t.Fatal(err)
			}
			err = <-done
			done = nil
			if !errors.Is(err, errChatTurnComplete) {
				t.Fatalf("Provider did not settle: %v", err)
			}
			if scenario.next {
				items := service.direct["chat"]
				if len(items) != 1 || items[0].process == nil {
					t.Fatalf("%s lost its already-running process", kind)
				}
				defer items[0].process.close()
				const next = "next-turn"
				nextID := next
				if err := db.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
					model := "provider/new-model"
					thread.ModelID, thread.InteractionMode = &model, "plan"
					beginDirectTurnConfiguration(thread, true)
					thread.Status, thread.ActiveTurnID = "running", &nextID
					thread.LatestTurn = &c.ChatLatestTurn{TurnID: next, State: "running"}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				configured, err := db.ReadChatSnapshot("chat", 25, nil)
				if err != nil {
					t.Fatal(err)
				}
				effective := directAdoptedThread(configured.Thread)
				if effective.ModelID == nil || *effective.ModelID != "provider/model" || effective.InteractionMode == "plan" {
					t.Fatalf("already-started Provider turn lost its actual configuration: %+v", effective)
				}
				if configured.Thread.ModelID == nil || *configured.Thread.ModelID != "provider/new-model" || configured.Thread.InteractionMode != "plan" {
					t.Fatal("adopting an existing turn discarded the next-turn selection")
				}
				delete(service.direct, "chat")
				adopt := chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: next, input: items[0].input, directProcess: items[0].process, timing: newChatTurnTiming("chat")}, thread: effective, nativeID: p.nativeID, resume: "session", config: p.config, env: p.env, worktree: p.worktree, selection: p.selection}
				if kind == "pi" {
					if items[0].process.pi == nil {
						t.Fatal("Pi did not retain the process it started the next turn in")
					}
					adopt.resume = journal
					err = adopt.runPi(ctx)
				} else {
					if items[0].process.claude == nil {
						t.Fatal("Claude did not retain the process it started the next turn in")
					}
					err = adopt.runClaude(ctx)
				}
				if !errors.Is(err, errChatTurnComplete) {
					t.Fatalf("already submitted message did not finish its own turn: %v", err)
				}
				snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
				if err != nil {
					t.Fatal(err)
				}
				if len(snapshot.Messages) != 4 || snapshot.Messages[1].ID != "direct" ||
					snapshot.Messages[1].Status != "done" || snapshot.Messages[1].LogicalTurnID != next ||
					snapshot.Messages[3].Content != "received" || snapshot.Messages[3].LogicalTurnID != next {
					t.Fatalf("already started next turn was misattributed: %+v", snapshot.Messages)
				}
				if kind == "pi" {
					if len(snapshot.Agents) != 1 {
						t.Fatalf("adopted turn did not publish its child Agent: %+v", snapshot.Agents)
					}
					child, err := service.agentDetail(t.Context(), snapshot.Agents[0], snapshot.Agents, chatAgentRequest{})
					if err != nil {
						t.Fatal(err)
					}
					if len(child.Messages) != 1 || child.Messages[0].Content != "cross-worktree child output" || child.Messages[0].TurnID != next ||
						!slices.ContainsFunc(child.Activities, func(a c.ChatActivity) bool { return a.Kind == "tool" && a.Title == "read" && a.Status == "done" }) {
						t.Fatalf("adopted Pi turn lost the cross-worktree child message or tool result: %+v", child)
					}
				}
				return
			}
			snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Messages) != 3 || snapshot.Messages[1].ID != "direct" ||
				snapshot.Messages[1].LogicalTurnID != "turn" || snapshot.Messages[1].Status != "done" ||
				snapshot.Messages[2].Content != "received" || snapshot.Messages[2].LogicalTurnID != "turn" ||
				!slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool {
					return a.Kind == "tool" && a.Status == "done" && a.Ordinal < snapshot.Messages[1].Ordinal
				}) {
				t.Fatalf("pickup or tool ownership was lost: %+v, %+v", snapshot.Messages, snapshot.Activities)
			}
		})
	}
}
