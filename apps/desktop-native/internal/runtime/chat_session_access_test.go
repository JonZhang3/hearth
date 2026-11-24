package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func TestPiHistoryWithOpaqueWriterRetainsDraft(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Pi process inspection uses ps")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "pi")
	if err := os.Symlink("/bin/sleep", binary); err != nil {
		t.Fatal(err)
	}
	process := exec.Command(binary, "30")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = process.Process.Kill(); _ = process.Wait() }()
	storage, _ := sqliteFixture(t)
	const workspace, instance, draft = "pi-workspace", "pi", "Text that must stay in the composer"
	thread := uuid.NewString()
	stamp := chatNow()
	seedSQLiteWorkspaces(t, storage, workspace)
	sqliteExec(t, storage, "UPDATE workspaces SET path=? WHERE id=?", root, workspace)
	host, _ := json.Marshal(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: root, VCS: "git",
		State: "ready", PathFlavor: "posix", CreatedAt: stamp, UpdatedAt: stamp})
	sqliteExec(t, storage, "UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'", string(host), root)
	config := c.ProviderInstanceConfig{InstanceID: instance, Kind: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: binary,
		LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage("{}")}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{config}, "en")
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteThread(t, storage, workspace, thread, map[string]any{"providerInstanceId": instance, "providerAccountId": nil, "draft": draft})
	session := chatNativeSession{ThreadID: thread, Provider: "pi", ProviderInstanceID: instance, ProviderAccountID: json.RawMessage("null"), CWD: root, UpdatedAt: stamp}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{Provider: "pi", ThreadID: filepath.Join(root, "session.jsonl")}
	if err := storage.writeChatNativeSession(&session); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO provider_history_imports(provider_instance_id,provider_account_id,native_session_id,thread_id,synchronized_at,native_updated_at)
		VALUES(?,'','pi-session',?,?,?)`, instance, thread, stamp, stamp)
	service := &ChatService{storage: storage, registry: registry}
	_, err = service.StartTurn(c.ChatSendInput{ThreadID: thread, CommandID: "send", MessageID: "message", Content: draft, CreatedAt: stamp})
	var rejected *c.RuntimeError
	if !errors.As(err, &rejected) || rejected.Code != "PROVIDER_SESSION_OCCUPIED" {
		t.Fatalf("expected write ownership rejection before dispatch, got %v", err)
	}
	snapshot, err := storage.ReadChatSnapshot(thread, 1, nil)
	if err != nil || snapshot.Thread.Draft != draft || len(snapshot.Messages) != 0 || len(snapshot.Thread.ComposerSubmissions) != 0 {
		t.Fatalf("blocking an unsafe resume lost the draft or accepted a send: %+v, %v", snapshot, err)
	}
}

// Another Codex client can archive (move the rollout to archived_sessions/) or
// delete a conversation. Reporting it as available would let a send resume a
// session the Provider no longer serves; only an archived one can be restored.
func TestCodexSessionAccessReportsExternallyArchivedOrDeletedConversation(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Codex rollout inspection uses lsof")
	}
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "11", "24")
	archived := filepath.Join(home, "archived_sessions")
	for _, dir := range []string{day, archived} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	active, child, stored := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, file := range []string{
		filepath.Join(day, "rollout-2026-11-24T10-00-00-"+active+".jsonl"),
		filepath.Join(day, "rollout-2026-11-24T10-00-00-"+uuid.NewString()+"_"+child+".jsonl"),
		filepath.Join(archived, "rollout-2026-11-24T09-00-00-"+stored+".jsonl"),
	} {
		if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config := c.ProviderInstanceConfig{Kind: "codex"}
	env := map[string]string{"CODEX_HOME": home}
	for id, expected := range map[string]string{active: "available", child: "available", stored: "archived", uuid.NewString(): "missing"} {
		session := chatNativeSession{CWD: home}
		session.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{Provider: "codex", ThreadID: id}
		if status := providerSessionAccess(context.Background(), session, config, env, home); status != expected {
			t.Fatalf("%s access = %s, want %s", id, status, expected)
		}
	}

	// A rollout the scan cannot read is not proof of deletion.
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "sessions", "linked")); err != nil {
		t.Fatal(err)
	}
	session := chatNativeSession{CWD: home}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{Provider: "codex", ThreadID: uuid.NewString()}
	if status := providerSessionAccess(context.Background(), session, config, env, home); status != "unknown" {
		t.Fatalf("an incomplete scan reported %s, want unknown", status)
	}

	// A cursor whose first turn failed before Codex replied may never have had a
	// transcript; only a Chat Codex has answered can be reported as deleted.
	storage, _ := sqliteFixture(t)
	thread := uuid.NewString()
	seedSQLiteWorkspaces(t, storage, "codex-workspace")
	seedSQLiteThread(t, storage, "codex-workspace", thread, map[string]any{"messageCount": 1})
	service := &ChatService{storage: storage}
	if status := service.confirmSessionAccess(thread, "missing"); status != "unknown" {
		t.Fatalf("an unanswered Chat was reported %s, want unknown", status)
	}
	sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES('reply',?,'{"role":"assistant","content":"done"}','now','now')`, thread)
	if status := service.confirmSessionAccess(thread, "missing"); status != "missing" {
		t.Fatalf("an answered Chat without a rollout was reported %s, want missing", status)
	}
}

// Inspection protects a conversation from another writer without obtaining a
// write lease or conflating a different conversation on the same OpenCode host.
func TestOpenCodeSessionAccessUsesExactConversationOwnership(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/session/status" || request.URL.Query().Get("directory") != root {
			t.Error("session access did not use the owning Workspace's read-only status endpoint")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"busy-session":{"type":"busy"},"resuming-session":{"type":"retry"}}`))
	}))
	defer server.Close()
	config := c.ProviderInstanceConfig{Kind: "opencode", ServerURL: &server.URL}
	for id, expected := range map[string]string{"busy-session": "occupied", "resuming-session": "occupied", "unrelated": "available"} {
		session := chatNativeSession{CWD: root}
		session.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{Provider: "opencode", ThreadID: id}
		if status := providerSessionAccess(context.Background(), session, config, nil, root); status != expected {
			t.Fatalf("%s ownership = %s, want %s", id, status, expected)
		}
	}
}

// Retrying a local server must verify its persisted session and keep the draft intact.
func TestLocalOpenCodeRetryAfterWriterReleases(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in local CLI and loopback check")
	}
	root := t.TempDir()
	id := uuid.NewString()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("directory") != root {
			http.Error(w, "unexpected workspace request", 400)
			return
		}
		switch r.URL.Path {
		case "/session/" + id:
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "directory": root})
		case "/session/status":
			_, _ = w.Write([]byte("{}"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binary := filepath.Join(root, "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 'opencode server listening "+server.URL+"'\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, db, "ws")
	sqliteExec(t, db, "UPDATE workspaces SET path=? WHERE id='ws'", root)
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", Enabled: true, BinaryPath: binary, DisplayName: "OpenCode", LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage("{}")}
	if err := db.UpsertProvider(cfg); err != nil {
		t.Fatal(err)
	}
	registry, err := NewProviderRegistryState(db, []c.ProviderInstanceConfig{cfg}, "en")
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"providerInstanceId": "opencode", "composerBlock": "active-writer", "draft": "retry me"})
	session := chatNativeSession{ThreadID: "chat", Provider: "opencode", ProviderInstanceID: "opencode", CWD: root, UpdatedAt: chatNow()}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"opencode", id}
	if err := db.writeChatNativeSession(&session); err != nil {
		t.Fatal(err)
	}
	bus, _ := NewRuntimeEventBus("local-writer")
	s := &ChatService{storage: db, registry: registry, events: bus}
	lease, err := acquireChatWriter(session, cfg)
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.retryChatWriter(t.Context(), "chat")
	closeErr := lease.Close()
	if err != nil || closeErr != nil || blocked.Thread.ComposerBlock != "active-writer" {
		t.Fatal("retry bypassed current writer", err, closeErr)
	}
	ready, err := s.retryChatWriter(t.Context(), "chat")
	if err != nil || ready.Thread.ComposerBlock != "" || ready.Thread.Draft != "retry me" || len(ready.Messages) != 0 {
		t.Fatal("retry did not recover original draft", err)
	}
}

// A second runtime must not write a newly discoverable session during its first prompt.
func TestFirstLocalOpenCodeTurnOwnsPublishedCursor(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in local OpenCode protocol fixture")
	}
	root, id := t.TempDir(), uuid.NewString()
	atPrompt, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
		case "/event":
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/session/" + id + "/prompt_async":
			close(atPrompt)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			http.Error(w, "end fixture", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binary := filepath.Join(root, "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 'opencode server listening "+server.URL+"'\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", nil)
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", BinaryPath: binary}
	p := chatProviderTurn{service: &ChatService{storage: db, resources: NewWorkspaceResources()}, execution: &chatExecution{}, thread: c.ChatThread{ID: "root", WorkspaceID: "ws"}, config: cfg, workspace: root, env: environmentMap(), selection: &c.ModelSelection{Model: "test/model"}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.runOpenCode(ctx) }()
	select {
	case <-atPrompt:
	case err := <-done:
		t.Fatalf("did not dispatch: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	session, err := db.readChatNativeSession("root")
	if err != nil || session == nil || session.ResumeCursor.ThreadID != id {
		t.Fatal("cursor not published", err)
	}
	other, err := acquireChatWriter(*session, cfg)
	if other != nil {
		_ = other.Close()
	}
	if !chatWriterConflict(err) {
		t.Error("another writer entered the first turn", err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("fixture did not reject prompt")
	}
	other, err = acquireChatWriter(*session, cfg)
	if err != nil {
		t.Fatal("writer leaked after teardown", err)
	}
	_ = other.Close()
}

// A stream retry must not issue another prompt or duplicate a delivered delta.
func TestOpenCodeResubscriptionPreservesPromptAndDeltaOwnership(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/event" || r.URL.Query().Get("directory") != root {
			t.Errorf("changed request ownership: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Last-Event-ID") {
		case "":
			_, _ = io.WriteString(w, "id: 1\ndata: first\n\ndata: interrupted")
		case "1":
			_, _ = io.WriteString(w, "id: 1\ndata: first\n\nid: 2\ndata: next\n\n")
		default:
			t.Error("unrelated event cursor")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request, closeWorkspace, err := openCodeWorkspace(ctx, c.ProviderInstanceConfig{ServerURL: &server.URL}, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWorkspace()
	initial, err := request(ctx, http.MethodGet, "/event", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for event, err := range openCodeEvents(ctx, initial, request, nil) {
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
		if event == "next" {
			break
		}
	}
	if !slices.Equal(events, []string{"first", "next"}) {
		t.Fatal(events)
	}
}

// Shared MCP credentials identify the server, not a Chat. Neither an
// overlapping foreign invocation nor a replay may execute an owner's action.
func TestOpenCodeAgentCallRequiresOwnedRunningPart(t *testing.T) {
	b := openCodeAgentBinding{name: "hearth_agents_owner"}
	active := map[string]map[string]string{"owner": {"type": "busy"}, "other": {"type": "busy"}}
	foreignTool := "hearth_agents_other_list_agents"
	parent := "previous"
	request := func(_ context.Context, method, path string, _ any, result any) (*http.Response, error) {
		if method != http.MethodGet {
			t.Fatalf("unexpected mutation %s", method)
		}
		var value any = active
		if path != "/session/status" {
			id := "owner"
			tool := b.name + "_list_agents"
			if path == "/session/other/message?limit=1" {
				id, tool = "other", foreignTool
			} else if path != "/session/owner/message?limit=1" {
				t.Fatal(path)
			}
			info := map[string]string{"id": "msg", "role": "assistant", "parentID": parent, "sessionID": id}
			part := map[string]any{"id": "part", "type": "tool", "sessionID": id, "messageID": "msg", "tool": tool, "state": map[string]any{"status": "running", "input": map[string]string{}}}
			value = []any{map[string]any{"info": info, "parts": []any{part}}}
		}
		raw, _ := json.Marshal(value)
		return nil, json.Unmarshal(raw, result)
	}
	b.bind(request, "owner", "current")
	call := func() error { return b.claim(t.Context(), "list_agents", json.RawMessage("{}")) }
	if call() == nil {
		t.Fatal("accepted an earlier turn")
	}
	parent = "current"
	foreignTool = b.name + "_list_agents"
	if call() == nil {
		t.Fatal("accepted an ambiguous shared-server call")
	}
	foreignTool = "hearth_agents_other_list_agents"
	if err := call(); err != nil {
		t.Fatal(err)
	}
	if call() == nil {
		t.Fatal("replayed consumed action")
	}
	b.revoke()
	if call() == nil {
		t.Fatal("accepted call after release")
	}
}

// Reconnecting a shared tool endpoint must not turn an explicit session
// denial into approval or discard the user's policy for another tool.
func TestOpenCodeAgentScopePreservesSessionRestrictions(t *testing.T) {
	const name = "hearth_agents_0123456789abcdef0123456789abcdef"
	original := []map[string]string{
		{"permission": name + "_create_agent", "pattern": "protected", "action": "deny"},
	}
	current := slices.Clone(original)
	request := func(ctx context.Context, method, path string, input, output any) (*http.Response, error) {
		if method == http.MethodGet {
			data, _ := json.Marshal(map[string]any{"id": "session", "permission": current})
			return nil, json.Unmarshal(data, output)
		}
		current = append(current, input.(map[string]any)["permission"].([]map[string]string)...)
		return nil, nil
	}
	// Drop the first binding without cleanup, as if the Runtime exited.
	orphan := &openCodeAgentBinding{name: name}
	if err := orphan.scopeSession(t.Context(), request, "session", false, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current, original) {
		t.Fatal("MCP outage changed persistent session policy")
	}
	firstScopeSize := 0
	for range 2 {
		b := &openCodeAgentBinding{name: name}
		if err := b.scopeSession(t.Context(), request, "session", true, []string{name, "hearth_agents_foreign", "other"}); err != nil {
			t.Fatal(err)
		}
		// OpenCode evaluates Agent policy first, followed by session rules.
		action := func(tool, input string) string {
			result := "allow"
			agent := []map[string]string{{"permission": name + "_*", "pattern": "*", "action": "ask"}}
			for _, rule := range append(agent, current...) {
				matchesTool, _ := path.Match(rule["permission"], tool)
				matchesInput, _ := path.Match(rule["pattern"], input)
				if matchesTool && matchesInput {
					result = rule["action"]
				}
			}
			return result
		}
		if action(name+"_list_agents", "*") != "ask" || action(name+"_create_agent", "protected") != "deny" ||
			action("hearth_agents_0123456789abcdef0123456789abcdee_list_agents", "*") != "deny" || action("hearth_agents_foreign_list_agents", "*") != "deny" || action("other_list_agents", "*") != "allow" {
			t.Fatalf("binding changed effective Agent or session policy: %v", current)
		}
		if firstScopeSize != 0 && len(current) != firstScopeSize {
			t.Fatal("reconnect duplicated session rules")
		}
		firstScopeSize = len(current)
	}
	userDeny := map[string]string{"permission": "hearth_agents_*", "pattern": "*", "action": "deny"}
	current = append(current, userDeny)
	before := slices.Clone(current)
	restarted := &openCodeAgentBinding{name: name}
	if err := restarted.scopeSession(t.Context(), request, "session", true, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(current, before) {
		t.Fatal("reconnect changed a user-owned deny")
	}

}

// An MCP outage is optional for Chat. Some proxies also disallow session
// policy writes, so neither failure may grant tools or suppress the prompt.
func TestOpenCodeChatDispatchesWhenMCPRegistrationIsForbidden(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in local OpenCode protocol fixture")
	}
	id := uuid.NewString()
	prompt := make(chan struct{}, 1)
	registration := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
		case "/event":
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/mcp":
			registration <- struct{}{}
			http.Error(w, "forbidden", http.StatusForbidden)
		case "/session/" + id + "/prompt_async":
			prompt <- struct{}{}
			http.Error(w, "end fixture", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", nil)
	b := &openCodeAgentBinding{name: "hearth_agents_test"}
	url := server.URL
	p := chatProviderTurn{sharedAgent: b, service: &ChatService{storage: db, resources: NewWorkspaceResources()}, execution: &chatExecution{}, thread: c.ChatThread{ID: "root", WorkspaceID: "ws"}, config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "test", ServerURL: &url}, workspace: t.TempDir(), selection: &c.ModelSelection{Model: "test/model"}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := p.runOpenCode(ctx)
	if len(prompt) != 1 || len(registration) != 1 || b.request != nil {
		t.Fatal("MCP refusal did not degrade to ordinary Chat", err)
	}
}

// A command that finished while disconnected must acknowledge the original
// user message and release an edit waiting for its version to start.
func TestOpenCodeRecoveredCommandAcknowledgesDispatch(t *testing.T) {
	db, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", map[string]any{
		"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()},
		"composerSubmissions": []c.ChatComposerSubmission{{CommandID: "cmd", MessageID: "user", Status: "starting"}},
	})
	err := db.mutateChat("root", func(thread *c.ChatThread, write *chatWrite) error {
		write.Messages = append(write.Messages, c.ChatMessage{ID: "user", ThreadID: thread.ID, Role: "user", Status: "pending", Content: "/review"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	bus, _ := NewRuntimeEventBus("command")
	e := &chatExecution{logicalTurn: "turn", started: make(chan struct{}), input: c.ChatSendInput{ThreadID: "root", CommandID: "cmd", MessageID: "user"}}
	p := chatProviderTurn{service: &ChatService{storage: db, events: bus}, execution: e, thread: c.ChatThread{ID: "root"}, config: c.ProviderInstanceConfig{Kind: "opencode"}, nativeID: "session"}
	request := func(ctx context.Context, method, path string, input, output any) (*http.Response, error) {
		return &http.Response{}, json.Unmarshal([]byte(`[{"info":{"id":"outbound","role":"user","sessionID":"session"}},{"info":{"id":"reply","parentID":"outbound","role":"assistant","sessionID":"session","time":{"completed":1},"finish":"stop"}}]`), output)
	}
	settled, err := p.recoverOpenCodeMessages(t.Context(), request, "session", "outbound", nil, p.started)
	if !errors.Is(err, errChatTurnComplete) || !settled {
		t.Fatal("command did not settle", err)
	}
	snap, err := db.ReadChatSnapshot("root", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	thread, err := db.chatThreadLocked("root")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Messages) != 1 || snap.Messages[0].Status != "done" || len(thread.ComposerSubmissions) != 1 || !thread.ComposerSubmissions[0].Dispatched {
		t.Fatal("recovered command left pending input", snap)
	}
	select {
	case <-e.started:
	default:
		t.Fatal("edit still waiting for an accepted command")
	}
}
