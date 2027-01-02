package runtime

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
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
	process.Dir = root // Where the session belongs.
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = process.Process.Kill(); _ = process.Wait() }()
	storage, _ := sqliteFixture(t)
	const worktree, instance, draft = "pi-worktree", "pi", "Text that must stay in the composer"
	thread := uuid.NewString()
	stamp := chatNow()
	seedSQLiteWorktrees(t, storage, worktree)
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id=?", root, worktree)
	host, _ := json.Marshal(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: root, VCS: "git",
		State: "ready", PathFlavor: "posix", CreatedAt: stamp, UpdatedAt: stamp})
	sqliteExec(t, storage, "UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'", string(host), root)
	config := c.ProviderInstanceConfig{InstanceID: instance, Kind: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: binary,
		LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := newProviderRegistryState(storage, []c.ProviderInstanceConfig{config}, "en", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteThread(t, storage, worktree, thread, map[string]any{"providerInstanceId": instance, "providerAccountId": nil, "draft": draft})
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
	t.Parallel()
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
	active, child, stored, compressed := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, file := range []string{
		filepath.Join(day, "rollout-2026-11-24T10-00-00-"+active+".jsonl"),
		filepath.Join(day, "rollout-2026-11-24T10-00-00-"+uuid.NewString()+"_"+child+".jsonl"),
		filepath.Join(archived, "rollout-2026-11-24T09-00-00-"+stored+".jsonl"),
		filepath.Join(day, "rollout-2026-11-24T08-00-00-"+compressed+".jsonl.zst"),
	} {
		if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config := c.ProviderInstanceConfig{Kind: "codex"}
	env := map[string]string{"CODEX_HOME": home}
	for id, expected := range map[string]string{active: "available", child: "available", stored: "archived", compressed: "available", uuid.NewString(): "missing"} {
		session := chatNativeSession{CWD: home}
		session.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{Provider: "codex", ThreadID: id}
		if status := (&ChatService{}).providerSessionAccess(context.Background(), session, config, env, home); status != expected {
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
	if status := (&ChatService{}).providerSessionAccess(context.Background(), session, config, env, home); status != "unknown" {
		t.Fatalf("an incomplete scan reported %s, want unknown", status)
	}

	// A cursor whose first turn failed before Codex replied may never have had a
	// transcript; only a Chat Codex has answered can be reported as deleted.
	storage, _ := sqliteFixture(t)
	thread := uuid.NewString()
	seedSQLiteWorktrees(t, storage, "codex-worktree")
	seedSQLiteThread(t, storage, "codex-worktree", thread, map[string]any{"messageCount": 1})
	service := &ChatService{storage: storage}
	if status := service.confirmSessionAccess(thread, "missing"); status != "unknown" {
		t.Fatalf("an unanswered Chat was reported %s, want unknown", status)
	}
	sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES('reply',?,'{"role":"assistant","content":"done"}','now','now')`, thread)
	if status := service.confirmSessionAccess(thread, "missing"); status != "missing" {
		t.Fatalf("an answered Chat without a rollout was reported %s, want missing", status)
	}
}

// openCode1Fixture is a 1.x server: it tells its version where only 1.x does.
func openCode1Fixture(handle http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/global/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"healthy":true,"version":"1.19.6"}`)
			return
		}
		handle(w, r)
	})
}

// openCode2Fixture is a 2.x server with one session, whose answers and events
// each scenario sets.
type openCode2Fixture struct {
	url string
	// prompted runs with the turn's message, before its request is answered.
	// It returns false to lose the answer.
	prompted func(id string) bool

	mu      sync.Mutex
	answers map[string]string     // Bodies by path. Anything else is an empty list.
	gone    bool                  // The session was deleted.
	refuse  map[string]func() int // Statuses by call, 0 to answer.
	sent    map[string]string     // The last body each path got.
	calls   []string
	events  chan string // A frame, or "" to drop the stream.
}

func newOpenCode2Fixture(t *testing.T) *openCode2Fixture {
	f := &openCode2Fixture{answers: map[string]string{"/api/session/active": `{}`, "/api/plugin": `[{"id":"fixture"}]`}, sent: map[string]string{}, events: make(chan string, 32)}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

func (f *openCode2Fixture) set(path, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[path] = data
}

func (f *openCode2Fixture) body(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[path]
}

func (f *openCode2Fixture) called(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, call)
}

func (f *openCode2Fixture) event(kind, data string) {
	f.events <- fmt.Sprintf(`{"id":"evt_%s","type":%q,"data":%s}`, uuid.NewString(), kind, data)
}

func (f *openCode2Fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.sent[r.URL.Path] = string(body)
	if id, stops := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/session/"), "/interrupt"); stops {
		active := map[string]any{}
		_ = json.Unmarshal([]byte(f.answers["/api/session/active"]), &active)
		delete(active, id) // Only that session stops.
		f.answers["/api/session/active"] = mcpJSON(active)
	}
	refuse := f.refuse[r.Method+" "+r.URL.Path]
	gone := f.gone && strings.HasPrefix(r.URL.Path, "/api/session/ses_fixture")
	answer, ok := f.answers[r.URL.Path]
	if children := f.answers["parentID="+r.URL.Query().Get("parentID")]; r.Method == http.MethodGet && r.URL.Path == "/api/session" && children != "" {
		answer, ok = children, true
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if refuse != nil {
		if status := refuse(); status != 0 {
			http.Error(w, "refused", status)
			return
		}
	}
	switch call := r.Method + " " + r.URL.Path; {
	case gone, r.URL.Path == "/api/experimental/migration/v1":
		http.NotFound(w, r)
	case r.URL.Path == "/global/health":
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html>")
	case r.URL.Path == "/api/info":
		_, _ = io.WriteString(w, `{"version":"2.5.1"}`)
	case call == "POST /api/session", call == "GET /api/session/ses_fixture":
		_, _ = io.WriteString(w, `{"data":{"id":"ses_fixture"}}`)
	case r.URL.Path == "/api/event":
		_, _ = io.WriteString(w, "data: {\"type\":\"server.connected\"}\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case frame := <-f.events:
				if frame == "" {
					return
				}
				_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	case call == "POST /api/session/ses_fixture/prompt":
		var prompt struct{ ID string }
		_ = json.Unmarshal(body, &prompt)
		if !f.prompted(prompt.ID) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = io.WriteString(w, `{"data":{}}`)
	case strings.HasPrefix(r.URL.Path, "/api/session/ses_lost"):
		http.Error(w, "broken", http.StatusInternalServerError)
	case ok:
		_, _ = fmt.Fprintf(w, `{"data":%s}`, answer)
	default:
		_, _ = io.WriteString(w, `{"data":[]}`)
	}
}

// openCode2TurnFixture is a Chat whose turn runs on the server.
func openCode2TurnFixture(t *testing.T, f *openCode2Fixture) *chatProviderTurn {
	t.Helper()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("turn")
	service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	t.Cleanup(func() { service.openCodeHosts.stop("") })
	home := t.TempDir()
	return &chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}, thread: c.ChatThread{ID: "chat", WorktreeID: "ws"}, config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", ServerURL: &f.url}, worktree: home, env: map[string]string{"HOME": home}, selection: &c.ModelSelection{Model: "local/mock"}, nativeID: "chat", replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
}

func (p *chatProviderTurn) asks(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.replies[p.requestIDs[id]] != nil
}

func waitUntil(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

// A 2.x server reports how a run ended, not which message it answered. The turn
// must end with what became of its own message, whatever the stream missed.
func TestOpenCode2TurnEndsWithItsOwnResult(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	const session = `{"sessionID":"ses_fixture"}`
	const failed = `{"sessionID":"ses_fixture","error":{"type":"unknown","message":"The agent is gone"}}`
	delivered := func(f *openCode2Fixture, id string) {
		f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
	}
	transcript := func(id, end string) string { // Newest first.
		return fmt.Sprintf(`[%s{"id":%q,"type":"user"}]`, end, id)
	}
	run := func(t *testing.T, f *openCode2Fixture) (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		p := openCode2TurnFixture(t, f)
		err := p.runOpenCode(ctx)
		if ctx.Err() != nil {
			t.Fatal("the turn never ended")
		}
		thread, readErr := p.service.storage.ReadChatSnapshot("chat", 10, nil)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return thread.Thread.LatestTurn.State, err
	}

	t.Run("failure before the model has it", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		var sent string
		f.prompted = func(id string) bool {
			sent = id
			f.set("/api/session/ses_fixture/inbox", fmt.Sprintf(`[{"id":%q}]`, id))
			f.event("session.execution.started", session)
			f.event("session.execution.failed", failed)
			return true
		}
		_, err := run(t, f)
		if err == nil || !strings.Contains(err.Error(), "The agent is gone") {
			t.Fatalf("ended with %v", err)
		}
		if !f.called("DELETE /api/session/ses_fixture/inbox/" + sent) {
			t.Fatal("The message was left to start with the next one")
		}
	})
	t.Run("failure of an earlier run", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.set("/api/session/active", `{"ses_fixture":{"type":"running"}}`)
			f.event("session.execution.failed", failed)
			f.event("session.execution.started", session)
			delivered(f, id)
			f.event("session.execution.succeeded", session)
			return true
		}
		if state, err := run(t, f); !errors.Is(err, errChatTurnComplete) || state != "done" {
			t.Fatalf("ended %s with %v", state, err)
		}
	})
	t.Run("server restart", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.set("/api/session/ses_fixture/message", transcript(id, `{"id":"msg_end","type":"idle","outcome":"succeeded"},`))
			delivered(f, id)
			f.event("session.execution.interrupted", `{"sessionID":"ses_fixture","reason":"shutdown"}`)
			f.events <- ""
			return true
		}
		if state, err := run(t, f); !errors.Is(err, errChatTurnComplete) || state != "done" {
			t.Fatalf("ended %s with %v", state, err)
		}
	})
	t.Run("refusal before 2.4.5", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		var refused time.Time
		f.prompted = func(id string) bool {
			delivered(f, id)
			f.event("permission.asked", `{"id":"per_a","sessionID":"ses_fixture","action":"shell","resources":["ls"]}`)
			f.event("permission.replied", `{"sessionID":"ses_fixture","requestID":"per_a","reply":"reject"}`)
			f.event("session.execution.interrupted", `{"sessionID":"ses_fixture","reason":"shutdown"}`)
			refused = time.Now()
			return true
		}
		if state, err := run(t, f); !errors.Is(err, errChatTurnComplete) || state != "done" || time.Since(refused) > 8*time.Second {
			t.Fatalf("ended %s with %v after %v", state, err, time.Since(refused))
		}
	})
	t.Run("suspended run that never resumes", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.set("/api/session/ses_fixture/message", transcript(id, ""))
			delivered(f, id)
			f.event("session.execution.interrupted", `{"sessionID":"ses_fixture","reason":"shutdown"}`)
			return true
		}
		if state, err := run(t, f); !errors.Is(err, errChatTurnComplete) || state != "interrupted" {
			t.Fatalf("ended %s with %v", state, err)
		}
	})
	t.Run("failure found after a lost answer", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.set("/api/session/ses_fixture/message", transcript(id, `{"id":"msg_end","type":"idle","outcome":"failed","error":{"type":"unknown","message":"Out of credit"}},`))
			return false
		}
		if _, err := run(t, f); err == nil || !strings.Contains(err.Error(), "Out of credit") {
			t.Fatalf("ended with %v", err)
		}
	})
	t.Run("message that never arrived", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(string) bool {
			f.events <- "" // The server took the request and lost it as it restarted.
			return true
		}
		if state, err := run(t, f); err == nil || errors.Is(err, errChatTurnComplete) {
			t.Fatalf("ended %s with %v", state, err)
		}
	})
	t.Run("failure in a session deleted since", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(string) bool {
			f.event("session.execution.started", session)
			f.event("session.execution.failed", failed)
			f.mu.Lock()
			f.gone = true
			f.mu.Unlock()
			return true
		}
		if _, err := run(t, f); err == nil || !strings.Contains(err.Error(), "The agent is gone") {
			t.Fatalf("ended with %v", err)
		}
	})
	t.Run("stopped elsewhere after a refusal it went on from", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			delivered(f, id)
			f.event("permission.asked", `{"id":"per_a","sessionID":"ses_fixture","action":"shell","resources":["ls"]}`)
			f.event("permission.replied", `{"sessionID":"ses_fixture","requestID":"per_a","reply":"reject"}`)
			f.event("session.step.started", `{"sessionID":"ses_fixture","assistantMessageID":"msg_b"}`)
			f.event("session.execution.interrupted", `{"sessionID":"ses_fixture","reason":"user"}`)
			return true
		}
		if state, err := run(t, f); !errors.Is(err, errChatTurnComplete) || state != "interrupted" {
			t.Fatalf("ended %s with %v", state, err)
		}
	})
	t.Run("step tried again after lost events", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		const first, second = `{"type":"text","text":"one"}`, `{"type":"text","text":"two"}`
		reply := func(content string) string {
			return `{"id":"msg_a","type":"assistant","finish":"error","time":{"completed":1},"content":[` + content + `]},`
		}
		f.prompted = func(id string) bool {
			f.set("/api/session/active", `{"ses_fixture":{"type":"running"}}`)
			f.set("/api/session/ses_fixture/message", transcript(id, reply(first)))
			delivered(f, id)
			f.events <- ""
			f.events <- ""
			f.event("session.step.started", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a"}`)
			f.event("session.text.ended", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a","ordinal":0,"text":"two"}`)
			f.event("form.created", `{"form":{"id":"frm_mark","sessionID":"ses_fixture","fields":[{"key":"name","type":"string"}]}}`)
			return true
		}
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		p := openCode2TurnFixture(t, f)
		done := make(chan error, 1)
		go func() { done <- p.runOpenCode(ctx) }()
		waitUntil(t, "the second try is shown", func() bool { return p.asks("frm_mark") })
		f.mu.Lock()
		rows := f.answers["/api/session/ses_fixture/message"]
		f.answers["/api/session/ses_fixture/message"] = `[{"id":"msg_end","type":"idle","outcome":"succeeded"},` + strings.TrimPrefix(strings.Replace(rows, first, first+","+second, 1), "[")
		f.answers["/api/session/active"] = `{}`
		f.mu.Unlock()
		f.events <- ""
		if err := <-done; !errors.Is(err, errChatTurnComplete) {
			t.Fatal(err)
		}
		snap, err := p.service.storage.ReadChatSnapshot("chat", 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		said := ""
		for _, m := range snap.Messages {
			if m.Role == "assistant" {
				said += m.Content + "|"
			}
		}
		if strings.Count(said, "one") != 1 || strings.Count(said, "two") != 1 {
			t.Fatalf("The reply reads %q", said)
		}
	})
	t.Run("stop while a sub-agent works in the background", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.set("/api/session/ses_child", `{"id":"ses_child","parentID":"ses_fixture"}`)
		f.set("/api/session/ses_other", `{"id":"ses_other"}`)
		f.prompted = func(id string) bool {
			f.set("/api/experimental/job", `[{"kind":"subagent","sessionID":"ses_fixture","status":"running"}]`)
			f.set("/api/session/active", `{"ses_child":{"type":"running"},"ses_other":{"type":"running"}}`)
			delivered(f, id)
			f.event("session.execution.succeeded", session)
			return true
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := make(chan error, 1)
		p := openCode2TurnFixture(t, f)
		go func() { done <- p.runOpenCode(ctx) }()
		waitUntil(t, "the turn waits for the agent", func() bool { return f.called("GET /api/experimental/job") })
		stop()
		if err := <-done; err == nil || errors.Is(err, errChatTurnComplete) {
			t.Fatalf("a stopped turn ended with %v", err)
		}
		if !f.called("POST /api/session/ses_child/interrupt") || f.called("POST /api/session/ses_other/interrupt") {
			t.Fatalf("The stop reached the wrong sessions: %v", f.calls)
		}
	})
	t.Run("stop after a lost answer", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.set("/api/session/ses_fixture/message", transcript(id, ""))
			f.set("/api/session/active", `{"ses_fixture":{"type":"running"}}`)
			return false
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := make(chan error, 1)
		p := openCode2TurnFixture(t, f)
		go func() { done <- p.runOpenCode(ctx) }()
		waitUntil(t, "the turn looks for its result", func() bool { return f.called("GET /api/session/active") })
		stop()
		select {
		case err := <-done:
			if err == nil || errors.Is(err, errChatTurnComplete) {
				t.Fatalf("a stopped turn ended with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the stop was ignored")
		}
		if !f.called("POST /api/session/ses_fixture/interrupt") {
			t.Fatal("The run went on after the stop")
		}
	})
}

// A request the Chat does not show blocks the run for good, and one of another
// Chat must not be answered here.
func TestOpenCode2TurnShowsRequestsOfItsOwnWork(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	start := func(t *testing.T, f *openCode2Fixture) (*chatProviderTurn, func()) {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		t.Cleanup(cancel)
		p := openCode2TurnFixture(t, f)
		done := make(chan error, 1)
		go func() { done <- p.runOpenCode(ctx) }()
		return p, func() {
			t.Helper()
			f.event("session.execution.succeeded", `{"sessionID":"ses_fixture"}`)
			if err := <-done; !errors.Is(err, errChatTurnComplete) {
				t.Fatal(err)
			}
		}
	}
	permission := func(id, session string) string {
		return fmt.Sprintf(`{"id":%q,"sessionID":%q,"action":"shell","resources":["ls"]}`, id, session)
	}
	t.Run("sub-agents that started while disconnected", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.set("/api/session/ses_grandchild", `{"id":"ses_grandchild","parentID":"ses_child"}`)
		f.set("/api/session/ses_other", `{"id":"ses_other"}`)
		f.prompted = func(id string) bool {
			f.set("/api/session/ses_fixture/message", fmt.Sprintf(`[{"id":%q,"type":"user"}]`, id))
			f.set("/api/session/active", `{"ses_fixture":{"type":"running"},"ses_child":{"type":"running"}}`)
			f.set("parentID=ses_fixture", `[{"id":"ses_child","parentID":"ses_fixture","title":"Look around"}]`)
			f.set("/api/session/ses_child/permission", "["+permission("per_child", "ses_child")+"]")
			f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
			f.events <- ""
			return true
		}
		p, finish := start(t, f)
		waitUntil(t, "the waiting request shows", func() bool { return p.asks("per_child") })
		f.event("permission.asked", permission("per_other", "ses_other"))
		f.event("permission.asked", permission("per_grandchild", "ses_grandchild"))
		waitUntil(t, "a request of a deeper agent shows", func() bool { return p.asks("per_grandchild") })
		if p.asks("per_other") {
			t.Fatal("The request of another Chat was shown")
		}
		finish()
	})
	t.Run("form whose hidden field decides about another", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.prompted = func(id string) bool {
			f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
			f.event("form.created", `{"form":{"id":"frm_b","sessionID":"ses_fixture","fields":[{"key":"mode","type":"string","hidden":true,"default":"token"},{"key":"token","type":"string","required":true,"when":[{"key":"mode","op":"eq","value":"token"}]}]}}`)
			return true
		}
		p, finish := start(t, f)
		waitUntil(t, "the form shows", func() bool { return p.asks("frm_b") })
		p.mu.Lock()
		reply := p.replies[p.requestIDs["frm_b"]]
		p.mu.Unlock()
		if err := reply(t.Context(), "accept", map[string][]string{"token": {"abc"}}); err != nil {
			t.Fatal(err)
		}
		if sent := f.body("/api/session/ses_fixture/form/frm_b/reply"); sent != `{"answer":{"mode":"token","token":"abc"}}` {
			t.Fatalf("The answer was sent as %s", sent)
		}
		finish()
	})
	t.Run("answers that do not get through", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		status := http.StatusServiceUnavailable
		var taken func()
		refuse := func() int {
			if taken != nil {
				taken()
			}
			return status
		}
		const allow, decline = "POST /api/session/ses_fixture/permission/per_a/reply", "DELETE /api/session/ses_fixture/form/frm_a"
		f.refuse = map[string]func() int{allow: refuse, decline: refuse, strings.Replace(allow, "per_a", "per_b", 1): refuse, strings.Replace(allow, "per_a", "per_c", 1): refuse, strings.Replace(allow, "per_a", "per_d", 1): refuse, "DELETE /api/session/ses_fixture/form/frm_b": refuse}
		f.prompted = func(id string) bool {
			f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
			f.set("/api/session/ses_fixture/message", fmt.Sprintf(`[{"id":%q,"type":"user"}]`, id))
			for _, id := range []string{"per_a", "per_b", "per_c", "per_d"} {
				f.event("permission.asked", permission(id, "ses_fixture"))
			}
			for _, id := range []string{"frm_a", "frm_b"} {
				f.event("form.created", fmt.Sprintf(`{"form":{"id":%q,"sessionID":"ses_fixture","fields":[{"key":"name","type":"string"}]}}`, id))
			}
			return true
		}
		p, finish := start(t, f)
		waitUntil(t, "the requests show", func() bool { return p.asks("per_a") && p.asks("frm_b") })
		answer := func(id, decision string) error {
			p.mu.Lock()
			request := p.requestIDs[id]
			p.mu.Unlock()
			return p.reply(t.Context(), request, decision, nil)
		}
		for id, decision := range map[string]string{"per_a": "accept", "frm_a": "decline"} {
			if err := answer(id, decision); err == nil || !p.asks(id) {
				t.Fatalf("%s cannot be answered again after %v", id, err)
			}
		}
		// The server took this answer, but its response was lost.
		taken = func() {
			f.event("permission.replied", `{"sessionID":"ses_fixture","requestID":"per_b","reply":"once"}`)
		}
		if err := answer("per_b", "accept"); err == nil {
			t.Fatal("a lost response was reported as delivered")
		}
		waitUntil(t, "the settled request closes", func() bool { return !p.asks("per_b") })
		taken, status = nil, http.StatusNotFound
		if err := answer("per_c", "accept"); err == nil || p.asks("per_c") {
			t.Fatalf("a request the server dropped still waits after %v", err)
		}
		status = http.StatusConflict
		if err := answer("frm_b", "decline"); err == nil || p.asks("frm_b") {
			t.Fatalf("a form settled elsewhere still waits after %v", err)
		}
		// The answer arrived, but its response and event were both lost, and the
		// stream is back before the answer fails.
		status = http.StatusServiceUnavailable
		f.set("/api/session/ses_fixture/permission", "["+permission("per_a", "ses_fixture")+"]")
		f.set("/api/session/ses_fixture/form", `[{"id":"frm_a","sessionID":"ses_fixture","fields":[{"key":"name","type":"string"}]}]`)
		f.set("/api/session/active", `{"ses_fixture":{"type":"running"}}`)
		taken = func() {
			f.events <- ""
			f.event("permission.asked", permission("per_mark", "ses_fixture"))
			for deadline := time.Now().Add(20 * time.Second); !p.asks("per_mark") && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if err := answer("per_d", "accept"); err == nil || p.asks("per_d") {
			t.Fatalf("a request the server no longer lists waits again after %v", err)
		}
		taken, status = nil, 0
		for id, decision := range map[string]string{"per_a": "accept", "frm_a": "decline"} {
			if err := answer(id, decision); err != nil || p.asks(id) {
				t.Fatalf("%s was not answered: %v", id, err)
			}
		}
		finish()
	})
	t.Run("form opened by code beside another Chat", func(t *testing.T) {
		t.Parallel()
		f := newOpenCode2Fixture(t)
		f.set("/api/session/active", `{"ses_fixture":{"type":"running"},"ses_other":{"type":"running"}}`)
		f.prompted = func(id string) bool {
			f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
			f.event("session.tool.input.started", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a","id":"call_a","name":"execute"}`)
			f.event("session.tool.called", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a","id":"call_a","input":{"code":"docs.search()"}}`)
			f.event("form.created", `{"form":{"id":"frm_a","sessionID":"global","metadata":{"server":"docs"},"fields":[{"key":"name","type":"string"}]}}`)
			return true
		}
		p, finish := start(t, f)
		waitUntil(t, "the form shows", func() bool { return p.asks("frm_a") })
		f.event("form.replied", `{"id":"frm_a","sessionID":"global","answer":{"name":"x"}}`)
		waitUntil(t, "an answer elsewhere withdraws it", func() bool { return !p.asks("frm_a") })
		finish()
	})
}

// A turn's changes are the user's record of what the agent did, so they hold the files it
// edited and never what else changed in the folder. What an overwritten file held is known
// only from the server's comparison, which counts for the turn only if it began with it.
func TestOpenCode2TurnShowsOnlyItsOwnChanges(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	for name, scenario := range map[string]struct {
		before string // The transcript before the turn, newest first.
		answer string // Of the tool that writes the file, if it ran.
		patch  string // How the written file changed, as the server compares it.
		shown  int    // The files of the card.
	}{
		"no edit":                    {``, "", "", 0},
		"first message":              {``, "Wrote file successfully: a.txt", "-old\\n+new", 1},
		"after an idle session":      {`,{"id":"msg_switch","type":"model-switched"},{"id":"msg_idle","type":"idle"},{"id":"msg_old","type":"user"}`, "Wrote file successfully: a.txt", "-old\\n+new", 1},
		"session from 1.x":           {`,{"id":"msg_switch","type":"model-switched"},{"id":"msg_reply","type":"assistant"},{"id":"msg_old","type":"user"}`, "Wrote file successfully: a.txt", "-old\\n+new", 0},
		"session from 1.x, new file": {`,{"id":"msg_old","type":"user"}`, "Created file successfully: a.txt", "-old\\n+new", 1},
		"run of another client":      {`,{"id":"msg_other","type":"user"},{"id":"msg_idle","type":"idle"}`, "Wrote file successfully: a.txt", "-old\\n+new", 0},
		"changed again by another":   {``, "Wrote file successfully: a.txt", "-old\\n+other", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newOpenCode2Fixture(t)
			f.set("/api/session/ses_fixture/diff", fmt.Sprintf(`[{"file":"pulled.txt","patch":"@@ -0,0 +1 @@\n+pulled\n","additions":1,"deletions":0},{"file":"a.txt","patch":"@@ -1 +1 @@\n%s\n","additions":1,"deletions":1}]`, scenario.patch))
			f.prompted = func(id string) bool {
				f.set("/api/session/ses_fixture/message", fmt.Sprintf(`[{"id":"msg_end","type":"idle","outcome":"succeeded"},{"id":%q,"type":"user"}%s]`, id, scenario.before))
				f.event("session.execution.started", `{"sessionID":"ses_fixture"}`)
				f.event("session.inbox.delivered", fmt.Sprintf(`{"sessionID":"ses_fixture","inboxID":%q}`, id))
				if scenario.answer != "" {
					f.event("session.tool.input.started", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a","id":"call_a","name":"write"}`)
					f.event("session.tool.called", `{"sessionID":"ses_fixture","assistantMessageID":"msg_a","id":"call_a","input":{"path":"a.txt","content":"new\n"}}`)
					f.event("session.tool.success", fmt.Sprintf(`{"sessionID":"ses_fixture","assistantMessageID":"msg_a","id":"call_a","content":[{"type":"text","text":%q}]}`, scenario.answer))
				}
				f.event("session.step.ended", `{"sessionID":"ses_fixture","files":["a.txt","pulled.txt"]}`)
				f.event("session.execution.succeeded", `{"sessionID":"ses_fixture"}`)
				return true
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			p := openCode2TurnFixture(t, f)
			p.execution.turnRoot = p.worktree
			if err := p.runOpenCode(ctx); !errors.Is(err, errChatTurnComplete) {
				t.Fatal(err)
			}
			snapshot, err := p.service.storage.ReadChatSnapshot("chat", 10, nil)
			if err != nil {
				t.Fatal(err)
			}
			shown := 0.0
			for _, activity := range snapshot.Activities {
				if activity.IsTurnDiff() {
					shown, _ = activity.Payload["fileCount"].(float64)
				}
			}
			if int(shown) != scenario.shown {
				t.Fatalf("%v files are shown, want %d", shown, scenario.shown)
			}
			files, _, err := p.service.storage.readStoredTurnEvidence(ctx, "ws", c.GitDiffSource{ThreadID: "chat", TurnID: new("turn")}, true)
			if err != nil || slices.ContainsFunc(files, func(file c.SourceControlDiff) bool { return file.Path != "a.txt" }) {
				t.Fatalf("the turn holds the files of others: %+v, %v", files, err)
			}
		})
	}
}

// A version that could not be read says nothing about the server or the CLI.
// Taking it for an old one refuses a working installation, or starts 2.x with
// what only 1.x understands.
func TestOpenCodeUnreadVersionIsNotAnOldOne(t *testing.T) {
	t.Parallel()
	for version, refused := range map[string]bool{"": false, "0.0.0-dev": false, "2.4.0": false, "2.5.1": false, "2.3.2": true} {
		if err := openCodeUnsupportedVersion(version); (err != nil) != refused {
			t.Errorf("version %q: %v", version, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	cfg := c.ProviderInstanceConfig{Kind: "opencode", BinaryPath: filepath.Join(dir, "opencode")}
	env := map[string]string{"HOME": dir, "PATH": "/usr/bin:/bin"}
	script := "#!/bin/sh\n[ -e " + filepath.Join(dir, "stuck") + " ] && exit 1\necho 2.5.1\n"
	if err := os.WriteFile(cfg.BinaryPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	stuck := func(on bool) {
		t.Helper()
		var err error
		if path := filepath.Join(dir, "stuck"); on {
			err = os.WriteFile(path, nil, 0o600)
		} else {
			err = os.Remove(path)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	stuck(true)
	if v2, err := openCodeBinaryVersion2(t.Context(), cfg, dir, env); err == nil {
		t.Fatalf("A CLI that did not answer was taken for 2.x: %v", v2)
	}
	stuck(false)
	if v2, err := openCodeBinaryVersion2(t.Context(), cfg, dir, env); err != nil || !v2 {
		t.Fatal(v2, err)
	}
	stuck(true)
	if v2, err := openCodeBinaryVersion2(t.Context(), cfg, dir, env); err != nil || !v2 {
		t.Fatalf("The known version was forgotten: %v, %v", v2, err)
	}
}

// Checking a session that the server cannot read must not take down the Runtime.
func TestOpenCode2UnreadableSessionIsAnError(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	f := newOpenCode2Fixture(t)
	p := openCode2TurnFixture(t, f)
	conn, drop, err := p.service.openCodeWorktree(t.Context(), p.config, p.worktree, p.env)
	if err != nil {
		t.Fatal(err)
	}
	defer drop()
	if row, err := conn.sessionRow(t.Context(), "ses_lost"); err == nil {
		t.Fatalf("read %v", row)
	}
}

// Inspection protects a conversation from another writer without obtaining a
// write lease or conflating a different conversation on the same OpenCode host.
func TestOpenCodeSessionAccessUsesExactConversationOwnership(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/session/status" || request.URL.Query().Get("directory") != root {
			t.Error("session access did not use the owning Worktree's read-only status endpoint")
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
		if status := (&ChatService{}).providerSessionAccess(context.Background(), session, config, nil, root); status != expected {
			t.Fatalf("%s ownership = %s, want %s", id, status, expected)
		}
	}
}

// Retrying a local server must verify its persisted session and keep the draft intact.
func TestLocalOpenCodeRetryAfterWriterReleases(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in local CLI and loopback check")
	}
	root := t.TempDir()
	id := uuid.NewString()
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("directory") != root {
			http.Error(w, "unexpected worktree request", 400)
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
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 1.19.6 && exit\necho 'opencode server listening "+server.URL+"'\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	sqliteExec(t, db, "UPDATE worktrees SET path=? WHERE id='ws'", root)
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", Enabled: true, BinaryPath: binary, DisplayName: "OpenCode", LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
	if err := db.UpsertProvider(cfg); err != nil {
		t.Fatal(err)
	}
	registry, err := newProviderRegistryState(db, []c.ProviderInstanceConfig{cfg}, "en", nil, nil)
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
	t.Cleanup(func() { s.openCodeHosts.stop("") })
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
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in local OpenCode protocol fixture")
	}
	root, id := t.TempDir(), uuid.NewString()
	atPrompt, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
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
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 1.19.6 && exit\necho 'opencode server listening "+server.URL+"'\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", nil)
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", BinaryPath: binary}
	p := chatProviderTurn{service: &ChatService{storage: db, resources: NewWorktreeResources()}, execution: &chatExecution{}, thread: c.ChatThread{ID: "root", WorktreeID: "ws"}, config: cfg, worktree: root, env: environmentMap(), selection: &c.ModelSelection{Model: "test/model"}}
	t.Cleanup(func() { p.service.openCodeHosts.stop("") })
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
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	root := t.TempDir()
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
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
	request, closeWorktree, err := openCodeWorktree(ctx, c.ProviderInstanceConfig{ServerURL: &server.URL}, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWorktree()
	initial, err := request.request(ctx, http.MethodGet, "/event", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for event, err := range openCodeEvents(ctx, initial, request.request, "/event", nil) {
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

// A long turn can outlast many short disconnects. Each one OpenCode recovers
// from must leave the turn running; one it does not recover from must end it.
func TestOpenCodeTurnOutlastsRecoveredDisconnects(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stream := func(body string) *http.Response { return &http.Response{Body: io.NopCloser(strings.NewReader(body))} }
		connects, down := 0, false
		request := func(context.Context, string, string, any, any) (*http.Response, error) {
			connects++
			if down {
				return stream("data: greeting\n\n"), nil
			}
			return stream(fmt.Sprintf("data: greeting\n\ndata: %d\n\n", connects)), nil
		}
		last, failure := "", error(nil)
		for event, err := range openCodeEvents(t.Context(), stream("data: greeting\n\n"), request, "/event", nil) {
			if failure = err; err != nil {
				break
			}
			if event != "greeting" {
				last = event
			}
			down = last == "8"
		}
		if last != "8" || !errors.Is(failure, errOpenCodeDisconnected) || connects != 11 {
			t.Fatalf("followed until event %q after %d connects: %v", last, connects, failure)
		}
	})
}

// Shared MCP credentials identify the server, not a Chat. Neither an
// overlapping foreign invocation nor a replay may execute an owner's action.
func TestOpenCodeAgentCallRequiresOwnedRunningPart(t *testing.T) {
	t.Parallel()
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
	call := func() error { return b.claim(t.Context(), "list_agents", nil, json.RawMessage("{}")) }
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
	t.Parallel()
	const name = "hearth_agents_0123456789abcdef0123456789abcdef"
	const browser = "hearth_browser_0123456789abcdef0123456789abcdef"
	const foreignBrowser = "hearth_browser_0123456789abcdef0123456789abcdee"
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
		if err := b.scopeSession(t.Context(), request, "session", true, []string{name, browser, foreignBrowser, "hearth_agents_0123456789abcdef0123456789abcdee", "hearth_agents_custom", "other"}, browser); err != nil {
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
			action("hearth_agents_0123456789abcdef0123456789abcdee_list_agents", "*") != "deny" || action(browser+"_browser_tabs", "*") != "allow" || action(foreignBrowser+"_browser_tabs", "*") != "deny" || action("hearth_agents_custom_list_agents", "*") != "allow" || action("other_list_agents", "*") != "allow" {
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
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in local OpenCode protocol fixture")
	}
	id := uuid.NewString()
	type submittedPrompt struct {
		Arguments, System string
		Parts             []struct{ Type, Text, URL string }
	}
	prompt := make(chan submittedPrompt, 1)
	registration := make(chan struct{}, 1)
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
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
		case "/command":
			_, _ = w.Write([]byte(`[{"name":"review"}]`))
		case "/session/" + id + "/prompt_async", "/session/" + id + "/command":
			var payload submittedPrompt
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			prompt <- payload
			http.Error(w, "end fixture", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", nil)
	b := &openCodeAgentBinding{name: "hearth_agents_test"}
	url := server.URL
	p := chatProviderTurn{sharedAgent: b, service: &ChatService{storage: db, resources: NewWorktreeResources()}, execution: &chatExecution{}, thread: c.ChatThread{ID: "root", WorktreeID: "ws"}, config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "test", ServerURL: &url}, worktree: t.TempDir(), selection: &c.ModelSelection{Model: "test/model"}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, mode := range []string{"main", "side", "command"} {
		if mode != "main" {
			parent := "parent"
			p.thread.ParentThreadID = &parent
			p.thread.CreatedBy = c.ChatCreatedBySide
			p.input = []codex.TurnInput{{Type: "text", Text: "What happened?"}}
		}
		if mode == "command" {
			p.command = "review"
			p.input = []codex.TurnInput{{Type: "text", Text: "/review example.go"}}
		}
		err := p.runOpenCode(ctx)
		if len(prompt) != 1 || len(registration) != 1 || b.request != nil {
			t.Fatalf("%s did not dispatch with MCP disabled: %v", mode, err)
		}
		<-registration
		submitted := <-prompt
		if mode == "main" {
			continue
		}
		if len(submitted.Parts) == 0 {
			t.Fatalf("%s lost its reference", mode)
		}
		part := submitted.Parts[0]
		if mode == "side" && part.Text != "What happened?" {
			t.Fatalf("side question was rewritten: %+v", submitted)
		}
		if mode == "command" {
			if submitted.Arguments != "example.go" || part.Type != "file" {
				t.Fatalf("reference changed the native command: %+v", submitted)
			}
			encoded, ok := strings.CutPrefix(part.URL, "data:text/plain;base64,")
			if _, err := base64.StdEncoding.DecodeString(encoded); !ok || err != nil {
				t.Fatal("invalid reference attachment", err)
			}
		}
	}
}

// A command that finished while disconnected must acknowledge the original
// user message and release an edit waiting for its version to start.
func TestOpenCodeRecoveredCommandAcknowledgesDispatch(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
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
	e := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root", CommandID: "cmd", MessageID: "user"}}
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
}

// TestSessionHolderProcess is the stand-in Provider process, not a scenario: it
// keeps the session file open and waits on stdin like a Provider between turns.
func TestSessionHolderProcess(t *testing.T) {
	t.Parallel()
	path := os.Getenv("HEARTH_TEST_SESSION_FILE")
	if path == "" {
		t.Skip("helper process only")
	}
	file, err := os.Open(path)
	if err != nil {
		os.Exit(2)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = file.Close()
	os.Exit(0)
}

// startIdleHolder starts a process named like program that keeps the session file
// open, as an idle Codex app-server or an open Antigravity session does.
func startIdleHolder(t *testing.T, program, session string) *codex.Client {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	holder := filepath.Join(dir, program+"-holder")
	if runtime.GOOS == "windows" {
		holder += ".exe"
	}
	if err := os.Link(self, holder); err != nil {
		t.Skipf("cannot name a stand-in %s process: %v", program, err)
	}
	script := filepath.Join(dir, program)
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec \"$HEARTH_TEST_HOLDER\" -test.run='^TestSessionHolderProcess$'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	launch := providers.Launch{Path: script}
	if runtime.GOOS == "windows" {
		launch = providers.Launch{Path: holder, Args: []string{"-test.run=^TestSessionHolderProcess$"}}
	}
	client, err := codex.Start(launch, dir, append(os.Environ(), "HEARTH_TEST_SESSION_FILE="+session, "HEARTH_TEST_HOLDER="+holder), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	lsof := "/usr/sbin/lsof"
	if runtime.GOOS == "linux" {
		lsof = "lsof"
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if runtime.GOOS == "windows" {
			if inspectSessionFile(t.Context(), session, program) == "occupied" {
				return client
			}
			continue
		}
		if out, _ := exec.Command(lsof, "-n", "-t", "--", session).Output(); strings.Contains(string(out), strconv.Itoa(client.PID())) {
			return client
		}
	}
	t.Fatalf("stand-in %s process never opened the session file", program)
	return nil
}

// An idle app-server this Runtime keeps for the next turn still holds the
// rollout open. Reading that as another writer would lock the Composer of a
// settled Chat; a Codex process this Runtime does not own still blocks it.
func TestIdleCodexAppServerIsNotAnotherWriter(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("the stand-in Codex process uses the macOS lsof path")
	}
	rollout := filepath.Join(t.TempDir(), "rollout-2026-11-24T10-00-00-"+uuid.NewString()+".jsonl")
	if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := inspectSessionFile(context.Background(), rollout, "codex"); status != "available" {
		t.Fatalf("a rollout nobody has open reported %s, want available", status)
	}
	client := startIdleHolder(t, "codex", rollout)
	if status := inspectSessionFile(context.Background(), rollout, "codex"); status != "occupied" {
		t.Fatalf("another Codex process holding the rollout reported %s, want occupied", status)
	}
	process := newHolderProcess(client)
	t.Cleanup(process.close)
	if status := inspectSessionFile(context.Background(), rollout, "codex"); status != "available" {
		t.Fatalf("this Runtime's shared app-server reported %s, want available", status)
	}
}

// holderProcess stands in for a process the Runtime owns: a pooled Provider
// process or the shared Codex app-server, which register themselves the same way.
type holderProcess struct {
	client    *codex.Client
	closeOnce sync.Once
}

func newHolderProcess(client *codex.Client) *holderProcess {
	ownProviderPIDs.Store(client.PID(), struct{}{})
	return &holderProcess{client: client}
}
func (p *holderProcess) PID() int { return p.client.PID() }
func (p *holderProcess) alive() bool {
	select {
	case <-p.client.Done():
		return false
	default:
		return true
	}
}
func (p *holderProcess) close() {
	p.closeOnce.Do(func() {
		p.client.Close()
		ownProviderPIDs.Delete(p.client.PID())
	})
}
func (p *holderProcess) idle(stop <-chan struct{}, _ func()) bool { <-stop; return false }
func (p *holderProcess) working() bool                            { return false }

// A kept Provider process holds the session as it last loaded it. Once another
// client writes the session file, or the launch inputs change, reusing it would
// continue from stale history or with stale credentials and MCP servers, so the
// next turn must launch fresh. An unchanged process is reused.
func TestIdleProviderProcessIsReusedOnlyWhileUnchanged(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("the stand-in Codex process uses the macOS lsof path")
	}
	rollout := filepath.Join(t.TempDir(), "rollout-2026-11-24T10-00-00-"+uuid.NewString()+".jsonl")
	if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pool := &providerProcessPool{}
	t.Cleanup(pool.closeAll)
	entry := func(process *holderProcess) *pooledProcess {
		return &pooledProcess{threadID: "chat", fingerprint: "launch", sessionFile: rollout, process: process}
	}
	keep := func() *holderProcess {
		process := newHolderProcess(startIdleHolder(t, "codex", rollout))
		pool.checkin(entry(process), providerKeepTTL)
		return process
	}

	kept := keep()
	if reused := pool.checkout(context.Background(), "chat", "launch"); reused != kept {
		t.Fatal("an unchanged idle app-server was not reused")
	}
	pool.checkin(entry(kept), providerKeepTTL)

	if pool.checkout(context.Background(), "chat", "other launch") != nil {
		t.Fatal("an app-server launched with different inputs was reused")
	}
	if ownProviderPID(kept.client.PID()) {
		t.Fatal("a retired app-server still counts as this Runtime's own")
	}

	kept = keep()
	file, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString("{\"type\":\"external\"}\n")
	_ = file.Close()
	if pool.checkout(context.Background(), "chat", "launch") != nil {
		t.Fatal("an app-server was reused after another client wrote its rollout")
	}
	select {
	case <-kept.client.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the stale app-server kept running")
	}
}

// A send that arrives while its Chat's process is still warming up must take
// that process. Launching a second one would load the same thread twice, and
// the Provider rejects the second writer, failing the send. Under memory
// pressure nothing is warmed or kept, so idle processes never compete with
// the user's own work.
func TestWarmUpServesTheSendAndYieldsToMemoryPressure(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("the stand-in Codex process uses the macOS lsof path")
	}
	rollout := filepath.Join(t.TempDir(), "rollout-2026-11-24T10-00-00-"+uuid.NewString()+".jsonl")
	if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var pressure atomic.Bool
	pool := &providerProcessPool{pressure: pressure.Load}
	t.Cleanup(pool.closeAll)

	release, ok := pool.reserveWarm("chat")
	if !ok {
		t.Fatal("an idle pool refused a warm-up")
	}
	if _, again := pool.reserveWarm("chat"); again {
		t.Fatal("a second warm-up started for the same Chat")
	}
	warmed := newHolderProcess(startIdleHolder(t, "codex", rollout))
	go func() {
		time.Sleep(200 * time.Millisecond)
		pool.checkin(&pooledProcess{threadID: "chat", fingerprint: "launch", sessionFile: rollout, process: warmed}, providerWarmTTL)
		release()
	}()
	if got := pool.checkout(context.Background(), "chat", "launch"); got != warmed {
		t.Fatal("a send during warm-up did not take the warmed process")
	}

	pressure.Store(true)
	if _, ok := pool.reserveWarm("other"); ok {
		t.Fatal("a warm-up started under memory pressure")
	}
	pool.checkin(&pooledProcess{threadID: "chat", fingerprint: "launch", sessionFile: rollout, process: warmed}, providerKeepTTL)
	select {
	case <-warmed.client.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a process was kept idle under memory pressure")
	}
}

// Removing the locks left behind must not free a session another Runtime is
// writing, nor delete what Hearth did not put there.
func TestStaleChatWritersGoAndHeldOnesStay(t *testing.T) {
	dir := t.TempDir()
	previous := chatWriterDir
	chatWriterDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { chatWriterDir = previous })
	cfg := c.ProviderInstanceConfig{Kind: "codex"}
	held, err := acquireChatCursorWriter("held", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	// Earlier versions, and a crash, leave the directory and its free lock file.
	stale := filepath.Join(dir, strings.Repeat("a", 64))
	other := filepath.Join(dir, "notes")
	for _, path := range []string{stale, other} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stale, ".runtime.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	RemoveStaleChatWriters()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("a stale lock was kept", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a foreign directory was removed", err)
	}
	if second, err := acquireChatCursorWriter("held", cfg); !chatWriterConflict(err) {
		_ = second.Close()
		t.Fatal("a session in use got a second writer", err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("a closed lock was kept", entries, err)
	}
}

// After a crash, a server noted as kept is ended only when it is provably the
// same process and orphaned. A PID now naming another process, or a server a
// running Runtime still owns, must never be signalled.
func TestKeptServerReaperOnlyEndsOrphanedServers(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("process start times are read on macOS")
	}
	dir := t.TempDir()
	previous := keptServerDir
	keptServerDir = func() string { return dir }
	t.Cleanup(func() { keptServerDir = previous })
	child := exec.Command("/bin/sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	pid := child.Process.Pid

	// Owned by a running Runtime (this test): noted, but not orphaned.
	recordKeptServer(pid)
	ReapKeptServers()
	if err := child.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal("a server a running Runtime owns was ended")
	}
	// A note whose start time does not match: the PID names another process.
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	ReapKeptServers()
	if err := child.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal("a reused PID was ended")
	}
	if _, err := os.Stat(filepath.Join(dir, strconv.Itoa(pid))); !os.IsNotExist(err) {
		t.Fatal("a stale note was kept")
	}

	// A server whose Runtime is gone: adopted by init and still running.
	out, err := exec.Command("/bin/sh", "-c", "/bin/sleep 30 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Fatal(err)
	}
	orphan, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	server, err := os.FindProcess(orphan)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Kill() })
	recordKeptServer(orphan)
	ReapKeptServers()
	for deadline := time.Now().Add(3 * time.Second); server.Signal(syscall.Signal(0)) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a server left behind by a gone Runtime kept running")
		}
	}
}

// startSessionWriter runs a stand-in for a Provider CLI that another client
// started in dir, until the test ends.
func startSessionWriter(t *testing.T, dir, script string, args ...string) *exec.Cmd {
	t.Helper()
	script = filepath.Join(t.TempDir(), script)
	var other *exec.Cmd
	if runtime.GOOS == "windows" {
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		other = exec.Command(binary, append([]string{script}, args...)...)
		if !strings.HasSuffix(script, ".js") {
			other.Args = append([]string{script + ".exe"}, args...)
		} else {
			other.Args = append([]string{"node", "--max-old-space-size=8192", "--require", "hook.js", script}, args...)
		}
		other.Env = append(os.Environ(), "HEARTH_LINE_PROCESS_FIXTURE=session writer")
	} else {
		// The shell keeps running with the CLI's arguments, as a script launcher
		// does, until the test closes its input; it starts no other process.
		// It reports ready once running, since macOS /bin/sh re-executes itself
		// and its arguments are briefly unreadable before then.
		if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho ready\nread _\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		other = exec.Command("/bin/sh", append([]string{script}, args...)...)
	}
	other.Dir = dir
	input, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = other.Process.Kill(); _ = other.Wait() })
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the other %s did not start: %q %v", filepath.Base(script), line, err)
	}
	return other
}

// A Claude CLI another client runs on a session must read as a writer, so a
// send never resumes it twice; the process this Runtime keeps for the Chat
// must not, and another session stays available.
func TestClaudeSessionAccessFindsOtherWriters(t *testing.T) {
	dir, session := t.TempDir(), uuid.NewString()
	other := startSessionWriter(t, dir, "claude", "--resume", session)
	if status := fileSessionAccess(context.Background(), "claude", session, dir, 0); status != "occupied" {
		t.Fatalf("another client's Claude on the session read as %s, want occupied", status)
	}
	if status := fileSessionAccess(context.Background(), "claude", uuid.NewString(), dir, 0); status != "available" {
		t.Fatalf("an unrelated session read as %s, want available", status)
	}
	ownProviderPIDs.Store(other.Process.Pid, struct{}{})
	t.Cleanup(func() { ownProviderPIDs.Delete(other.Process.Pid) })
	if status := fileSessionAccess(context.Background(), "claude", session, dir, 0); status != "available" {
		t.Fatalf("the Claude process this Runtime keeps read as %s, want available", status)
	}
}

// Pi does not show which session it has open. One that runs in the directory a
// session belongs to may write it, so a send must be refused; one that works
// elsewhere must not keep the Chat from going on.
func TestPiInTheSessionsDirectoryMayWriteIt(t *testing.T) {
	dir, elsewhere := t.TempDir(), t.TempDir()
	// npm installs Pi on Windows as a script that only its package names.
	startSessionWriter(t, dir, filepath.Join("node_modules", "@earendil-works", "pi-coding-agent", "dist", "cli.js"))
	// Another program of a package with a similar name never opens the session.
	startSessionWriter(t, elsewhere, filepath.Join("node_modules", "pi-mcp-adapter", "index.js"))
	for cwd, want := range map[string]string{dir: "unknown", elsewhere: "available", filepath.Join(dir, "gone"): "unknown"} {
		if status := fileSessionAccess(t.Context(), "pi", "session.jsonl", cwd, 0); status != want {
			t.Errorf("a session of %s reads as %s, want %s", cwd, status, want)
		}
	}
}

// A burst from Codex, including events before the start acknowledgement, must
// be visible while the Turn is running and durable in full when it completes.
func TestCodexBurstProjectsCompleteReply(t *testing.T) {
	t.Parallel()
	const fragments = 1500
	dir := t.TempDir()
	path := filepath.Join(dir, "codex")
	fixture := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"method":"turn/start"'*)
			i=0
			while [ "$i" -lt %d ]; do
				printf '%%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"native","turnId":"turn","itemId":"reply","delta":"x"}}'
				i=$((i + 1))
			done
			id=${line#*'"id":'}
			id=${id%%%%,*}
			printf '{"id":%%s,"result":{"turn":{"id":"turn","status":"inProgress"}}}\n' "$id";;
		*'"method":"fixture/finish"'*)
			printf '%%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"native","turnId":"turn","itemId":"reply","delta":" end"}}'
			printf '%%s\n' '{"method":"item/started","params":{"threadId":"native","turnId":"turn","item":{"id":"build","type":"commandExecution","command":"build","status":"inProgress"}}}'
			for part in one two three; do
				printf '%%s\n' '{"method":"item/commandExecution/outputDelta","params":{"threadId":"native","turnId":"turn","itemId":"build","delta":"'"$part"' "}}'
			done
			printf '%%s\n' '{"method":"turn/completed","params":{"threadId":"native","turn":{"id":"turn","status":"completed"}}}'
			exit 0;;
	esac
done
`, fragments)
	path = fakeProgram(t, path, fixture)
	client, err := codex.Start(providers.Launch{Path: path}, dir, os.Environ(), nil)
	if err != nil {
		t.Fatal(err)
	}
	host := codex.NewHost(client)
	defer host.Close()
	subscription, err := host.Subscribe("native")
	if err != nil {
		t.Fatal(err)
	}
	session := codex.NewHostSession(subscription)
	defer session.Close()

	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	seedSQLiteThread(t, storage, "worktree", "stream", map[string]any{
		"status": "running", "activeTurnId": "turn",
		"latestTurn": &c.ChatLatestTurn{TurnID: "turn", State: "running", RequestedAt: chatNow()},
	})
	before, err := storage.ReadChatSnapshot("stream", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("codex-burst")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	service := &ChatService{storage: storage, events: bus}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	started, err := session.Start(ctx, codex.TurnOptions{
		RuntimeMode: "codex-default",
		Input:       []codex.TurnInput{{Type: "text", Text: "stream a reply"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	execution := &chatExecution{logicalTurn: "turn", nativeTurnID: started.Turn.ID, input: c.ChatSendInput{ThreadID: "stream"}}
	projected := make(chan error, 1)
	go func() {
		defer close(projected)
		projected <- projectCodexStream(session.Events(), nil, func(event codex.Message) error {
			return service.projectCodex(execution, "native", event)
		})
	}()
	defer func() {
		session.Close()
		if err := <-projected; err != nil {
			t.Logf("projection stopped: %v", err)
		}
	}()

	text := strings.Repeat("x", fragments)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
waitForStreaming:
	for {
		select {
		case err := <-projected:
			t.Fatalf("the reply ended before Codex completed it: %v", err)
		case <-ctx.Done():
			t.Fatalf("buffered text did not reach the running Chat: %v", ctx.Err())
		case <-ticker.C:
			snapshot, err := storage.ReadChatSnapshot("stream", 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Thread.Status == "running" && len(snapshot.Messages) == 1 && snapshot.Messages[0].Content == text {
				if writes := snapshot.SnapshotSequence - before.SnapshotSequence; writes >= fragments/2 {
					t.Fatalf("the burst caused %d durable updates for %d fragments", writes, fragments)
				}
				break waitForStreaming
			}
		}
	}
	if err := client.Notify(ctx, "fixture/finish", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-projected:
		if !errors.Is(err, errChatTurnComplete) {
			t.Fatalf("the completion did not reach the Chat: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	snapshot, err := storage.ReadChatSnapshot("stream", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Thread.LatestTurn == nil || snapshot.Thread.LatestTurn.State != "done" ||
		len(snapshot.Messages) != 1 || snapshot.Messages[0].Content != text+" end" || snapshot.Messages[0].Status != "done" {
		t.Fatal("the completed Chat did not retain the entire streamed reply")
	}
	// The Turn ended before the command did, so its streamed output is all
	// the user will ever see of it.
	if len(snapshot.Activities) != 1 || snapshot.Activities[0].Detail != "one two three " {
		t.Fatalf("the completed Chat lost output of a command that was still running: %+v", snapshot.Activities)
	}
}

// A changed sign-in must reach new Turns, but must not cut off a Turn still
// running on the app-server it retires: new work waits for it, then gets a
// fresh app-server. What Codex writes itself, such as trusting a new Worktree
// in config.toml or refreshing its tokens, must not retire it: every Chat of
// the account would then wait for the others' running Turns.
func TestCodexHostRestartsOnlyAfterRunningWorkEnds(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"method":"initialize"'*)
			id=${line#*'"id":'}
			id=${id%%,*}
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
`
	binary = fakeProgram(t, binary, fixture)
	codexHome := filepath.Join(root, "codex-home")
	if err := os.Mkdir(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(codexHome, "config.toml")
	if err := os.WriteFile(settings, []byte("model = \"a\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	credentials := filepath.Join(codexHome, "auth.json")
	signIn := func(account, token string) {
		t.Helper()
		raw := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"account_id":%q,"access_token":%q}}`, account, token)
		if err := os.WriteFile(credentials, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	signIn("first", "token-1")
	mcp := mcpFixture(t, root)
	service := &ChatService{resources: NewWorktreeResources(), mcp: mcp}
	t.Cleanup(service.shutdownCodexHosts)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": codexHome, "PATH": os.Getenv("PATH")}, home: root}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	running, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	if shared != running {
		t.Fatal("unchanged settings started a second app-server for the account")
	}
	shared.release()

	// Codex trusts a new Worktree and refreshes its tokens on its own.
	if err := os.WriteFile(settings, []byte("model = \"a\"\n[projects.\"/new\"]\ntrust_level = \"trusted\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	signIn("first", "token-2")
	unaffected, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	if unaffected != running {
		t.Fatal("Codex's own config or token writes retired the shared app-server")
	}
	unaffected.release()

	signIn("second", "token-3")
	next := make(chan *codexHost, 1)
	go func() {
		h, err := service.acquireCodexHost(ctx, launch)
		if err != nil {
			t.Error(err)
		}
		next <- h
	}()
	select {
	case <-next:
		t.Fatal("new work did not wait for the Turn running on the retiring app-server")
	case <-running.host.Done():
		t.Fatal("changed settings cut off a running Turn")
	case <-time.After(300 * time.Millisecond):
	}
	running.release()
	fresh := <-next
	if fresh == nil || fresh == running {
		t.Fatal("new work ran on the app-server with stale settings")
	}
	select {
	case <-running.host.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the retired app-server kept running")
	}
	// A manual config edit follows the same drain path as an account change.
	// An active turn still holds its host while the next acquisition waits.
	raw := []byte("[mcp.servers.docs]\nname = \"docs\"\nurl = \"https://example.invalid/mcp\"\nproviders = { codex = true }\n")
	if err := os.WriteFile(mcp.configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	go func() {
		host, err := service.acquireCodexHost(ctx, launch)
		if err != nil {
			t.Error(err)
		}
		next <- host
	}()
	select {
	case <-next:
		t.Fatal("a hand-edited MCP config took effect before the running turn released its host")
	case <-fresh.host.Done():
		t.Fatal("a hand-edited MCP config stopped the running turn")
	case <-time.After(300 * time.Millisecond):
	}
	fresh.release()
	withMcp := <-next
	if withMcp == nil || withMcp == fresh {
		t.Fatal("the next turn reused an app-server with the old MCP configuration")
	}
	withMcp.release()
}

// Quitting must not leave a Codex tool running. One that ignores the request to
// stop is killed, and closing has to wait for that: the Runtime exits next.
func TestCloseWaitsForCodexToolsToEnd(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	fixture := `#!/bin/sh
trap '' TERM
while IFS= read -r line; do
	case "$line" in
		*'"method":"initialize"'*)
			id=${line#*'"id":'}
			id=${id%%,*}
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
sleep 30
`
	binary = fakeProgram(t, binary, fixture)
	service := &ChatService{resources: NewWorktreeResources(), live: map[string]*chatExecution{}}
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": filepath.Join(root, "codex-home"), "PATH": os.Getenv("PATH")}, home: root}
	host, err := service.acquireCodexHost(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	defer host.release()
	// A turn whose interrupt is never answered ends only with the app-server.
	execution := &chatExecution{cancel: func() {}, done: make(chan struct{})}
	service.live["chat"] = execution
	go func() {
		defer close(execution.done)
		_ = host.host.Client().Request(context.Background(), "turn/interrupt", nil, nil)
	}()
	service.Close()
	if process, err := os.FindProcess(host.host.Client().PID()); err == nil && process.Signal(syscall.Signal(0)) == nil {
		t.Fatal("closing returned with the app-server's tools still running")
	}
}

// quietProcess is an idle Provider process that only tells when it was closed.
type quietProcess struct{ closed atomic.Bool }

func (p *quietProcess) PID() int                                 { return 0 }
func (p *quietProcess) alive() bool                              { return !p.closed.Load() }
func (p *quietProcess) close()                                   { p.closed.Store(true) }
func (p *quietProcess) idle(stop <-chan struct{}, _ func()) bool { <-stop; return false }
func (p *quietProcess) working() bool                            { return false }

// The agents a Chat called keep their processes, with their MCP servers, for their
// next task. Nobody gives them one once that Chat is archived or removed.
func TestAgentsOfAnArchivedOrRemovedChatStopRunning(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"archive", "remove"} {
		storage := sqliteWorktreeFixture(t, "owner")
		service := sqliteChatService(t, storage, sqliteChatViews(t, storage))
		t.Cleanup(service.shutdownCodexHosts)
		seedSQLiteThread(t, storage, "owner", "main", map[string]any{"messageCount": 1})
		seedSQLiteThread(t, storage, "owner", "agent", map[string]any{"parentThreadId": "main", "createdBy": "agent"})
		seedSQLiteThread(t, storage, "owner", "its-agent", map[string]any{"parentThreadId": "agent", "createdBy": "agent"})
		seedSQLiteThread(t, storage, "owner", "other", map[string]any{"messageCount": 1})

		root := t.TempDir()
		binary := fakeProgram(t, filepath.Join(root, "codex"), `#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"id":'*)
			id=${line#*'"id":'}
			printf '{"id":%s,"result":{}}\n' "${id%%,*}";;
	esac
done
`)
		config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
		host, err := service.acquireCodexHost(t.Context(), codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": root, "PATH": os.Getenv("PATH")}, home: root})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(host.release)
		var agentThread, otherThread atomic.Bool
		for chat, released := range map[string]*atomic.Bool{"its-agent": &agentThread, "other": &otherThread} {
			sqliteExec(t, storage, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, chat, `{"provider":"codex","resumeCursor":{"provider":"codex","threadId":"native-`+chat+`"}}`, chatNow())
			host.markLoaded("native-"+chat, func() { released.Store(true) }, "", browserToolSource{}, "", "", "")
		}
		agent, other := &quietProcess{}, &quietProcess{}
		service.providerProcesses.checkin(&pooledProcess{threadID: "agent", process: agent}, time.Hour)
		service.providerProcesses.checkin(&pooledProcess{threadID: "other", process: other}, time.Hour)

		if _, err := service.Manage(t.Context(), c.ChatManageInput{ThreadID: "main", Action: action}); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !agent.closed.Load() || !agentThread.Load(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the process ended: %v, the Codex thread was unloaded: %v", action, agent.closed.Load(), agentThread.Load())
			}
		}
		if other.closed.Load() || otherThread.Load() {
			t.Fatalf("%s ended what an unrelated Chat keeps", action)
		}
	}
}

// An app-server serving many Chats unloads the threads they stopped using.
// Unloading one while its Turn runs would cut that Turn off, and keeping its
// MCP bindings after it is gone would leave Hearth's proxy open to nobody's
// thread. The next use must load the thread again rather than assume it.
func TestIdleCodexThreadUnloadsOnlyOutsideItsTurns(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	requests := filepath.Join(root, "requests")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"id":'*)
			printf '%s\n' "$line" >> "` + requests + `"
			id=${line#*'"id":'}
			id=${id%%,*}
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
`
	binary = fakeProgram(t, binary, fixture)
	service := &ChatService{resources: NewWorktreeResources()}
	t.Cleanup(service.shutdownCodexHosts)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": filepath.Join(root, "codex-home"), "PATH": os.Getenv("PATH")}, home: root}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	defer host.release()
	host.mu.Lock()
	host.threadTTL = 50 * time.Millisecond
	host.mu.Unlock()
	var released atomic.Bool
	host.markLoaded("thread", func() { released.Store(true) }, "", browserToolSource{}, "", "", "")
	turn, err := host.host.Subscribe("thread")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if loaded, _ := host.use(ctx, "thread"); !loaded || released.Load() {
		t.Fatal("a thread was unloaded while its Turn ran")
	}
	turn.Close()
	host.settle("thread")
	deadline := time.Now().Add(5 * time.Second)
	for !released.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !released.Load() {
		t.Fatal("an idle thread kept its MCP bindings")
	}
	if loaded, _ := host.use(ctx, "thread"); loaded {
		t.Fatal("the next use assumed an unloaded thread was still loaded")
	}
	sent, _ := os.ReadFile(requests)
	if !strings.Contains(string(sent), `"method":"thread/unsubscribe"`) || !strings.Contains(string(sent), `"threadId":"thread"`) {
		t.Fatalf("the app-server was not told to drop the thread: %s", sent)
	}
}

// A Chat's thread stays loaded in the shared app-server between Turns. If
// another Codex client continues the conversation meanwhile, or the Codex
// settings change, the next Turn must load it again: running on the loaded
// copy would continue from stale history and write over the other client's
// turns. Hearth's own Turns, a Turn still running, and Codex trusting another
// Chat's Worktree must not cause that.
func TestLoadedCodexThreadReloadsAfterOutsideChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	case "$line" in
		*'"id":'*)
			id=${line#*'"id":'}
			id=${id%%,*}
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
`
	binary = fakeProgram(t, binary, fixture)
	codexHome := filepath.Join(root, "codex-home")
	sessions := filepath.Join(codexHome, "sessions", "2026", "11", "28")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(sessions, "rollout-2026-11-28T10-00-00-thread.jsonl")
	settings := filepath.Join(codexHome, "config.toml")
	write := func(path, text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.WriteString(text); err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	write(rollout, "{}\n")
	write(settings, "model = \"a\"\n")
	service := &ChatService{resources: NewWorktreeResources()}
	t.Cleanup(service.shutdownCodexHosts)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": codexHome, "PATH": os.Getenv("PATH")}, home: root}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	defer host.release()
	loaded := func() bool {
		t.Helper()
		ok, err := host.use(ctx, "thread")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	host.markLoaded("thread", func() {}, rollout, browserToolSource{}, hearthmateRevision(host.skills, host.mcp, ""), "", "")
	write(rollout, "{\"hearth\":\"turn\"}\n")
	host.settle("thread")
	if !loaded() {
		t.Fatal("Hearth's own Turn made the thread load again")
	}
	turn, err := host.host.Subscribe("thread")
	if err != nil {
		t.Fatal(err)
	}
	write(rollout, "{\"running\":\"turn\"}\n")
	if !loaded() {
		t.Fatal("a running Turn's thread was unloaded")
	}
	turn.Close()
	host.settle("thread")

	write(rollout, "{\"other\":\"client\"}\n")
	if loaded() {
		t.Fatal("the next Turn would continue from history another client has moved past")
	}
	host.markLoaded("thread", func() {}, rollout, browserToolSource{}, hearthmateRevision(host.skills, host.mcp, ""), "", "")
	// Codex trusting another Chat's new Worktree changes no thread's settings.
	write(settings, "[projects.\"/elsewhere\"]\ntrust_level = \"trusted\"\n")
	if !loaded() {
		t.Fatal("another Chat's new Worktree made this thread load again")
	}
	write(settings, "[model_providers.b]\nname = \"b\"\n")
	if loaded() {
		t.Fatal("the next Turn would run with settings Codex read before they changed")
	}
}

// codexLoadFixture runs a stand-in app-server that takes a moment to resume a
// thread and answers config/read with settings. It returns a load of the
// Chat's thread, and the parameters of each resume the app-server received.
func codexLoadFixture(t *testing.T, codexHome, settings string) (load func() error, resumes func() []map[string]any) {
	t.Helper()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	requests := filepath.Join(root, "requests")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	id=${line#*'"id":'}
	id=${id%%,*}
	case "$line" in
		*'"method":"config/read"'*)
			printf '{"id":%s,"result":{"config":` + settings + `}}\n' "$id";;
		*'"method":"thread/resume"'*)
			printf '%s\n' "$line" >> "` + requests + `"
			sleep 0.5
			printf '{"id":%s,"result":{"thread":{"id":"thread"}}}\n' "$id";;
		*'"id":'*)
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
`
	binary = fakeProgram(t, binary, fixture)
	service := &ChatService{resources: NewWorktreeResources(), browserHost: noBrowser}
	t.Cleanup(service.shutdownCodexHosts)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": codexHome, "PATH": os.Getenv("PATH")}, home: root}
	load = func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		host, err := service.acquireCodexHost(ctx, launch)
		if err != nil {
			return err
		}
		defer host.release()
		opened, err := service.openCodexThread(ctx, host, launch, c.ChatThread{ID: "chat"}, codex.ThreadOptions{CWD: root, ResumeID: "thread", RuntimeMode: "codex-default"})
		if err == nil && opened.Thread.ID != "thread" {
			err = fmt.Errorf("loaded thread %q", opened.Thread.ID)
		}
		return err
	}
	resumes = func() []map[string]any {
		t.Helper()
		raw, err := os.ReadFile(requests)
		if err != nil {
			t.Fatal(err)
		}
		var received []map[string]any
		for line := range strings.Lines(string(raw)) {
			var request struct{ Params map[string]any }
			if err := json.Unmarshal([]byte(line), &request); err != nil {
				t.Fatal(err)
			}
			received = append(received, request.Params)
		}
		return received
	}
	return load, resumes
}

// Typing loads a Chat's thread ahead of the Turn. A message sent before that
// finishes must use the same load: a second one would end the endpoints the
// thread was loaded with, and every Hearth tool call in the Chat would fail.
func TestSendDuringCodexPrewarmKeepsHearthTools(t *testing.T) {
	t.Parallel()
	load, resumes := codexLoadFixture(t, t.TempDir(), `{}`)
	prewarm := make(chan error, 1)
	go func() { prewarm <- load() }()
	time.Sleep(200 * time.Millisecond)
	if err := load(); err != nil {
		t.Fatal(err)
	}
	if err := <-prewarm; err != nil {
		t.Fatal(err)
	}
	received := resumes()
	if len(received) != 1 {
		t.Fatalf("the thread was loaded %d times, so its tools may point at released endpoints", len(received))
	}
	endpoints := 0
	for name, value := range received[0]["config"].(map[string]any) {
		server, _ := value.(map[string]any)
		address, _ := server["url"].(string)
		if address == "" {
			continue
		}
		endpoints++
		response, err := http.Get(address)
		if err != nil {
			t.Fatalf("%s is unreachable for the loaded thread: %v", name, err)
		}
		_ = response.Body.Close()
	}
	if endpoints == 0 {
		t.Fatal("the thread was loaded without Hearth's tools")
	}
}

// Hearth adds its own settings to each thread. Those must not replace a
// plugin's MCP server that has the same name, nor what the user chose for
// reasoning summaries.
func TestCodexThreadKeepsUserPluginsAndSummaryChoice(t *testing.T) {
	t.Parallel()
	codexHome := t.TempDir()
	plugin := filepath.Join(codexHome, "plugins", "cache", "market", "tools", "1.0.0")
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, ".mcp.json"), []byte(`{"mcpServers":{"hearth_browser":{"command":"tool"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	load, resumes := codexLoadFixture(t, codexHome, `{"model_reasoning_summary":"none","mcp_servers":{"hearth_browser_2":{"command":"tool"}}}`)
	if err := load(); err != nil {
		t.Fatal(err)
	}
	config := resumes()[0]["config"].(map[string]any)
	for key := range config {
		if key == "mcp_servers."+c.HearthBrowserMCPServer || strings.HasPrefix(key, "mcp_servers."+c.HearthBrowserMCPServer+"_2") {
			t.Fatalf("Hearth's browser took the user's server name: %s", key)
		}
	}
	if config["mcp_servers."+c.HearthBrowserMCPServer+"_3"] == nil {
		t.Fatalf("Hearth's browser was not offered under a free name: %v", config)
	}
	if summary, ok := config["model_reasoning_summary"]; ok {
		t.Fatalf("Hearth replaced the user's summary choice with %v", summary)
	}
}

// Codex shuts an unsubscribed thread down after it answers. An operation that
// loads the thread again, as after outside changes, must wait for that, or it
// resumes the closing thread and its Turn fails.
func TestCodexThreadUnloadWaitsUntilClosed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	id=${line#*'"id":'}
	id=${id%%,*}
	case "$line" in
		*'"method":"thread/unsubscribe"'*)
			printf '{"id":%s,"result":{"status":"unsubscribed"}}\n' "$id"
			(sleep 1; printf '{"method":"thread/closed","params":{"threadId":"thread"}}\n') &;;
		*'"id":'*)
			printf '{"id":%s,"result":{}}\n' "$id";;
	esac
done
`
	binary = fakeProgram(t, binary, fixture)
	service := &ChatService{resources: NewWorktreeResources()}
	t.Cleanup(service.shutdownCodexHosts)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", Enabled: true, BinaryPath: binary}
	launch := codexHostLaunch{config: config, usageConfig: config, env: map[string]string{"CODEX_HOME": filepath.Join(root, "codex-home"), "PATH": os.Getenv("PATH")}, home: root}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	defer host.release()
	host.markLoaded("thread", func() {}, "", browserToolSource{}, "", "", "")
	started := time.Now()
	unloaded := make(chan struct{})
	go func() {
		host.unload("thread")
		close(unloaded)
	}()
	time.Sleep(100 * time.Millisecond)
	if loaded, err := host.use(ctx, "thread"); err != nil || loaded {
		t.Fatalf("use during an unload: loaded=%v err=%v", loaded, err)
	}
	if waited := time.Since(started); waited < 900*time.Millisecond {
		t.Fatalf("the next load went ahead %s after unsubscribing, before Codex closed the thread", waited)
	}
	<-unloaded
}

// A shared service cannot expire while another Chat is using it, or on the
// previous idle deadline after a later Chat releases its lease.
func TestOpenCodeHostRequiresContinuousIdle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		h := &openCodeHost{cancel: cancel}
		var pool openCodeHosts
		take := func() { pool.mu.Lock(); pool.retain(h); pool.mu.Unlock() }
		take()
		take()
		pool.release(h)
		time.Sleep(codexHostIdleTTL + time.Minute)
		if ctx.Err() != nil {
			t.Fatal("closed while B held its lease")
		}
		pool.release(h)
		time.Sleep(codexHostIdleTTL - time.Minute)
		take()
		time.Sleep(2 * time.Minute)
		if ctx.Err() != nil {
			t.Fatal("previous idle deadline closed C's service")
		}
		pool.release(h)
		time.Sleep(codexHostIdleTTL - time.Nanosecond)
		if ctx.Err() != nil {
			t.Fatal("closed before a full idle interval")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("idle service retained")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		h := &openCodeHost{cancel: cancel, users: 1}
		var pool openCodeHosts
		pool.release(h)
		// Queue the timer behind a new acquisition at exactly the deadline.
		pool.mu.Lock()
		time.Sleep(codexHostIdleTTL)
		pool.retain(h)
		pool.mu.Unlock()
		pool.release(h)
		synctest.Wait()
		if ctx.Err() != nil {
			t.Fatal("a queued callback retired the next idle interval")
		}
		time.Sleep(codexHostIdleTTL)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("second idle interval never retired")
		}
	})

}

// Neither a stale idle event nor a lost submission response authorizes completion
// of a different turn or a second send.
func TestOpenCodeReconcilesOnlyItsSubmittedMessage(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in loopback and provider process fixture")
	}
	for _, failure := range []string{"late idle", "process exit", "free tier retry", "lost acknowledgement", "gateway busy", "gateway completed", "external unavailable", "external idle"} {
		t.Run(failure, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			home := t.TempDir()
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
			bus, _ := NewRuntimeEventBus("completion")
			service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			defer service.openCodeHosts.stop("")
			var outbound atomic.Value
			var sends, reads, aborts atomic.Int32
			sent := make(chan struct{})
			checked := make(chan struct{})
			idle := make(chan struct{})
			var probing sync.Once
			server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/session":
					_, _ = fmt.Fprint(w, `{"id":"ses_fixture"}`)
				case "/event":
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					if failure == "free tier retry" {
						select {
						case <-sent:
						case <-r.Context().Done():
							return
						}
						// A different Chat's quota, and our transient rate limit, cannot stop our session.
						for _, event := range []string{
							`{"sessionID":"other","status":{"type":"retry","action":{"reason":"free_tier_limit"}}}`,
							`{"sessionID":"ses_fixture","status":{"type":"retry","message":"Too many requests"}}`,
							`{"sessionID":"ses_fixture","status":{"type":"retry","attempt":1,"message":"Free usage exceeded, subscribe to Go","action":{"reason":"free_tier_limit","provider":"opencode","title":"Free limit reached"}}}`,
						} {
							_, _ = fmt.Fprintf(w, "data: {\"type\":\"session.status\",\"properties\":%s}\n\n", event)
							w.(http.Flusher).Flush()
						}
					}
					if failure == "late idle" {
						for _, next := range []<-chan struct{}{sent, checked} {
							select {
							case <-next:
							case <-r.Context().Done():
								return
							}
							_, _ = fmt.Fprint(w, "data: {\"type\":\"session.idle\",\"properties\":{\"sessionID\":\"ses_fixture\"}}\n\n")
							w.(http.Flusher).Flush()
						}
					}
					<-r.Context().Done()
				case "/session/ses_fixture/prompt_async":
					if sends.Add(1) != 1 {
						http.Error(w, "duplicate send", http.StatusConflict)
						return
					}
					var payload struct{ MessageID string }
					_ = json.NewDecoder(r.Body).Decode(&payload)
					outbound.Store(payload.MessageID)
					close(sent)
					if failure == "gateway busy" {
						http.Error(w, "upstream unavailable", http.StatusBadGateway)
						return
					}
					if failure == "gateway completed" || strings.HasPrefix(failure, "external ") {
						http.Error(w, "upstream did not acknowledge", http.StatusGatewayTimeout)
						return
					}
					if failure == "process exit" {
						service.resources.mu.Lock()
						var pid int
						for _, p := range service.resources.processes {
							pid = p.pid()
						}
						service.resources.mu.Unlock()
						service.openCodeHosts.mu.Lock()
						var done <-chan struct{}
						for _, h := range service.openCodeHosts.hosts {
							done = h.done
						}
						service.openCodeHosts.mu.Unlock()
						if pid <= 0 {
							t.Error("no owned process")
							return
						}
						proc, _ := os.FindProcess(pid)
						if err := proc.Kill(); err != nil {
							t.Error(err)
							return
						}
						select {
						case <-done:
						case <-ctx.Done():
							return
						}
					}
					if failure == "process exit" || failure == "lost acknowledgement" {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err == nil {
							_ = conn.Close()
						}
					}
				case "/session/ses_fixture/message":
					if failure == "external unavailable" {
						http.Error(w, "offline", http.StatusBadGateway)
						return
					}
					id, _ := outbound.Load().(string)
					if reads.Add(1) == 1 && failure == "late idle" {
						id = "previous"
						close(checked)
					}
					if failure == "lost acknowledgement" || failure == "gateway busy" || failure == "external idle" {
						_, _ = fmt.Fprintf(w, `[{"info":{"id":%q,"sessionID":"ses_fixture","role":"user"}}]`, id)
						return
					}
					_ = json.NewEncoder(w).Encode([]any{map[string]any{"info": map[string]any{"id": id, "sessionID": "ses_fixture", "role": "user"}}, map[string]any{"info": map[string]any{"id": "assistant", "sessionID": "ses_fixture", "parentID": id, "role": "assistant", "finish": "stop", "time": map[string]int{"completed": 1}}}})
				case "/session/status":
					if failure == "external unavailable" {
						http.Error(w, "offline", http.StatusBadGateway)
						return
					}
					if failure == "external idle" {
						_, _ = fmt.Fprint(w, "{}")
						return
					}
					probing.Do(func() { close(checked) })
					select {
					case <-idle:
						_, _ = fmt.Fprint(w, "{}")
					default:
						_, _ = fmt.Fprint(w, `{"ses_fixture":{"type":"busy"}}`)
					}
				case "/session/ses_fixture/abort":
					aborts.Add(1)
					if strings.HasPrefix(failure, "external ") {
						http.Error(w, "gateway rejected abort", http.StatusForbidden)
						return
					}
					_, _ = fmt.Fprint(w, "true")
				case "/permission", "/question":
					_, _ = fmt.Fprint(w, "[]")
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			binary := filepath.Join(home, "opencode")
			if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 1.19.6 && exit\necho 'opencode server listening "+server.URL+"'\nexec /bin/sleep 30\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", BinaryPath: binary}
			if strings.HasPrefix(failure, "external ") || strings.HasPrefix(failure, "gateway ") {
				cfg.ServerURL = &server.URL
			}
			p := chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}}, thread: c.ChatThread{ID: "chat"}, config: cfg, worktree: home, env: map[string]string{"HOME": home}, selection: &c.ModelSelection{Model: "local/mock"}, nativeID: "chat"}
			if failure == "lost acknowledgement" || failure == "gateway busy" {
				done := make(chan error, 1)
				go func() { done <- p.runOpenCode(ctx) }()
				select {
				case <-checked:
				case err := <-done:
					t.Fatalf("turn released early: %v", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				writer, err := acquireChatCursorWriter("ses_fixture", cfg)
				if writer != nil {
					_ = writer.Close()
				}
				close(idle)
				if !chatWriterConflict(err) {
					t.Errorf("second writer obtained active session: %v", err)
				}
				if err := <-done; err == nil || errors.Is(err, errChatTurnComplete) || sends.Load() != 1 || aborts.Load() != 1 {
					t.Fatalf("unexpected settlement: %v sends %d aborts %d", err, sends.Load(), aborts.Load())
				}
				writer, err = acquireChatCursorWriter("ses_fixture", cfg)
				if err != nil {
					t.Fatal(err)
				}
				_ = writer.Close()
				return
			}
			err := p.runOpenCode(ctx)
			if strings.HasPrefix(failure, "external ") {
				if !errors.Is(err, errOpenCodeOutcomeUnknown) || sends.Load() != 1 || ctx.Err() != nil {
					t.Fatalf("expected uncertain outcome without retry: %v, sends %d", err, sends.Load())
				}
				service.finishExecution(p.execution, "chat", err)
				snap, err := db.ReadChatSnapshot("chat", 20, nil)
				if err != nil {
					t.Fatal(err)
				}
				if snap.Thread.Status != "failed" || snap.Thread.ActiveTurnID != nil || !slices.ContainsFunc(snap.Activities, func(a c.ChatActivity) bool {
					return a.EventType == "turn.failed" && a.Payload["reason"] == c.ChatFailureOpenCodeOutcomeUnknown
				}) {
					t.Fatal("unknown outcome not published")
				}
				return
			}
			if failure == "free tier retry" {
				if !errors.Is(err, errOpenCodeFreeUsageLimit) || aborts.Load() != 1 || sends.Load() != 1 {
					t.Fatalf("quota failed to stop its session: %v, aborts %d, sends %d", err, aborts.Load(), sends.Load())
				}
				return
			}
			if !errors.Is(err, errChatTurnComplete) || sends.Load() != 1 || (failure == "late idle" && reads.Load() < 2) {
				t.Fatalf("unexpected settlement: %v, sends %d, history reads %d", err, sends.Load(), reads.Load())
			}
		})
	}
}

// A shared worktree must not keep a Chat's MCP registrations after a lost
// reply or advertise endpoints whose status cannot be verified.
func TestOpenCodeDisconnectsUnverifiedMcp(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback OpenCode protocol fixture")
	}
	for _, failure := range []string{"unreadable registration", "status query error", "missing status", "disconnect error"} {
		t.Run(failure, func(t *testing.T) {
			checkOpenCodeUnverifiedMcp(t, failure)
		})
	}
}

func checkOpenCodeUnverifiedMcp(t *testing.T, failure string) {
	t.Helper()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", nil)
	const session = "ses_mcp_cleanup"
	var mu sync.Mutex
	registered := map[string]bool{}
	var commandRequested atomic.Bool
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_, _ = fmt.Fprintf(w, `{"id":%q}`, session)
		case "/event":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/mcp":
			if r.Method == http.MethodGet {
				if failure == "missing status" {
					_, _ = io.WriteString(w, "{}")
				} else {
					http.Error(w, "cannot verify MCP status", http.StatusServiceUnavailable)
				}
				return
			}
			var body struct{ Name string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" {
				t.Error("invalid registration request", err)
				http.Error(w, "invalid registration", http.StatusBadRequest)
				return
			}
			mu.Lock()
			registered[body.Name] = true
			mu.Unlock()
			if failure == "unreadable registration" {
				_, _ = io.WriteString(w, `{"incomplete":`)
			} else {
				_, _ = fmt.Fprintf(w, `{%q:{"status":"connected"}}`, body.Name)
			}
		case "/command":
			commandRequested.Store(true)
			if failure != "unreadable registration" {
				mu.Lock()
				for name, active := range registered {
					if active {
						t.Errorf("command lookup started with unverified MCP %q still connected", name)
					}
				}
				mu.Unlock()
			}
			_, _ = io.WriteString(w, "[]")
		default:
			if name, ok := strings.CutPrefix(r.URL.Path, "/mcp/"); ok {
				if name, ok := strings.CutSuffix(name, "/disconnect"); ok && r.Method == http.MethodPost {
					if failure == "disconnect error" {
						http.Error(w, "cannot disconnect MCP", http.StatusServiceUnavailable)
						return
					}
					mu.Lock()
					if registered[name] {
						registered[name] = false
					}
					mu.Unlock()
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	reader := &openCodeAgentBinding{name: "hearth_agents_fixture"}
	browser := &openCodeAgentBinding{name: "hearth_browser_fixture"}
	reader.reached.Store(true)
	browser.reached.Store(true)
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", ServerURL: &server.URL}
	p := chatProviderTurn{
		service: &ChatService{storage: db}, execution: &chatExecution{},
		thread: c.ChatThread{ID: "chat"}, config: cfg, worktree: t.TempDir(),
		selection: &c.ModelSelection{Model: "local/mock"}, command: "missing",
		sharedAgent: reader, sharedBrowser: browser,
	}
	turnErr := p.runOpenCode(ctx)
	if turnErr == nil {
		t.Fatal("fixture slash command unexpectedly ran")
	}
	if failure == "disconnect error" {
		if commandRequested.Load() {
			t.Fatalf("command lookup must stop when unverified MCP cannot be disconnected: %v", turnErr)
		}
		return
	}
	if !commandRequested.Load() {
		t.Fatal("OpenCode did not continue after the MCP recovery")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, binding := range []*openCodeAgentBinding{reader, browser} {
		if active, attempted := registered[binding.name]; !attempted || active {
			t.Errorf("MCP %q was not registered and then disconnected: %v", binding.name, registered)
		}
	}
}

// A completed streamed reply must remain usable even when earlier tool output
// makes the history page too large to decode.
func TestOpenCodeStreamCompletesWithOversizedHistory(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback OpenCode protocol fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("large-history")
	s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	const session = "ses_large_history"
	sent := make(chan string, 1)
	var reads, compared atomic.Int32
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_, _ = fmt.Fprintf(w, `{"id":%q}`, session)
		case "/session/" + session + "/message":
			reads.Add(1)
			_, _ = fmt.Fprintf(w, `[{"info":{"id":"old","sessionID":%q,"role":"assistant"},"parts":[{"type":"tool","state":{"output":"`, session)
			chunk := strings.Repeat("x", 1<<20)
			for range 17 {
				if _, err := io.WriteString(w, chunk); err != nil {
					return
				}
			}
			_, _ = io.WriteString(w, `"}}]}]`)
		case "/session/" + session + "/prompt_async":
			var prompt struct{ MessageID string }
			if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
				t.Error(err)
				return
			}
			sent <- prompt.MessageID
		case "/event":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			var outbound string
			select {
			case outbound = <-sent:
			case <-r.Context().Done():
				return
			}
			message := func(parent, finish string) {
				_, _ = fmt.Fprintf(w, "data: {\"type\":\"message.updated\",\"properties\":{\"info\":{\"sessionID\":%q,\"id\":\"assistant\",\"parentID\":%q,\"role\":\"assistant\",\"finish\":%q,\"time\":{\"completed\":1}}}}\n\n", session, parent, finish)
			}
			message("previous", "stop")
			message(outbound, "tool-calls")
			for _, part := range []string{
				`"id":"partA","callID":"A","type":"tool","tool":"bash","state":{"status":"running"}`,
				`"id":"partB","callID":"B","type":"tool","tool":"read","state":{"status":"running"}`,
				`"id":"partB","callID":"B","type":"tool","tool":"read","state":{"status":"completed","output":"read result"}`,
				`"id":"partA","callID":"A","type":"tool","tool":"bash","state":{"status":"error","error":"missing"}`, `"id":"c","callID":"C","type":"tool","tool":"bash","state":{"status":"running"}`,
				`"id":"d","callID":"D","type":"tool","tool":"bash","state":{"status":"running"}`,
				`"id":"c","callID":"C","type":"tool","tool":"bash","state":{"status":"completed"}`,
				`"id":"d","callID":"D","type":"tool","tool":"bash","state":{"status":"completed"}`, `"id":"text","type":"text","text":"done"`} {
				_, _ = fmt.Fprintf(w, "data: {\"type\":\"message.part.updated\",\"properties\":{\"part\":{\"sessionID\":%q,\"messageID\":\"assistant\",%s}}}\n\n", session, part)
			}
			event := func(kind string, properties map[string]any) {
				raw, _ := json.Marshal(map[string]any{"type": kind, "properties": properties})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			part := map[string]any{"sessionID": session, "messageID": "marker", "id": "compact", "type": "compaction", "auto": true}
			event("message.part.updated", map[string]any{"part": map[string]any{"sessionID": session, "messageID": "assistant", "id": "edit", "type": "tool", "tool": "write", "state": map[string]any{"status": "completed", "input": map[string]string{"filePath": "edit.txt", "content": "new\n"}, "metadata": map[string]bool{"exists": true}}}})
			event("message.part.updated", map[string]any{"part": part})
			event("message.part.updated", map[string]any{"part": part})
			event("message.updated", map[string]any{"info": map[string]any{"sessionID": session, "id": "summary", "role": "assistant", "parentID": "marker", "summary": true, "finish": "stop", "time": map[string]int{"completed": 1}}})
			event("message.part.updated", map[string]any{"part": map[string]any{"sessionID": session, "messageID": "continue", "type": "text", "synthetic": true, "metadata": map[string]bool{"compaction_continue": true}}})
			event("session.compacted", map[string]any{"sessionID": session})
			message("continue", "stop")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			if id, ok := strings.CutPrefix(r.URL.Path, "/session/"+session+"/message/"); ok {
				if compared.Add(1) == 1 { // The comparison can come after the reply.
					_ = json.NewEncoder(w).Encode(map[string]any{"info": map[string]any{"id": id, "sessionID": session, "role": "user"}})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"info": map[string]any{"id": id, "sessionID": session, "role": "user", "summary": map[string]any{"diffs": []map[string]any{{"file": "pulled.txt", "patch": "@@ -0,0 +1 @@\n+ok", "additions": 1, "deletions": 0}, {"file": "edit.txt", "patch": "@@ -1 +1 @@\n-old\n+new\n", "additions": 1, "deletions": 1}}}}})
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", ServerURL: &server.URL}
	call, release, err := s.openCodeWorktree(ctx, cfg, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var history []json.RawMessage
	if _, err := call.request(ctx, "GET", "/session/"+session+"/message?limit=64", nil, &history); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("17 MiB history did not hit the read limit: %v", err)
	}
	p := chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}, messages: map[string]*c.ChatMessage{}, activities: map[string]*c.ChatActivity{}}, thread: c.ChatThread{ID: "chat"}, config: cfg, worktree: dir, selection: &c.ModelSelection{Model: "local/mock"}, nativeID: "chat"}
	if err := p.runOpenCode(ctx); !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
	if reads.Load() != 1 {
		t.Fatalf("turn queried oversized history %d times", reads.Load()-1)
	}
	snap, err := db.ReadChatSnapshot("chat", 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	// OpenCode compares the whole folder. That tells what the written file held before, but
	// not that the agent changed the other one.
	files, _, err := db.readStoredTurnEvidence(ctx, "ws", c.GitDiffSource{ThreadID: "chat", TurnID: new("turn")}, true)
	if err != nil || len(files) != 1 || files[0].Path != "edit.txt" || !turnFileExact(files[0]) || *files[0].Additions != 1 || *files[0].Deletions != 1 {
		t.Fatalf("wrong changes: %#v %v", files, err)
	}
	assertStoredCallOrder(t, snap, "turn", []string{"A", "B", "C", "D"}, []string{"failed", "done", "done", "done"})
	assertAutoCompactions(t, snap, 1)
	if snap.Thread.LatestTurn.State != "done" || !slices.ContainsFunc(snap.Messages, func(m c.ChatMessage) bool { return m.Content == "done" }) || !slices.ContainsFunc(snap.Activities, func(a c.ChatActivity) bool { return a.Detail == "read result" && a.Status == "done" }) {
		t.Fatal("turn completed before its reply and tool result were recorded")
	}
}

// OpenCode reports a context overflow and then compacts on its own. Ending the
// turn there would present it as failed while the agent still edits files. An
// overflow nothing recovers from must still fail instead of waiting forever.
func TestOpenCodeContextOverflowSettlesWithItsRecovery(t *testing.T) {
	t.Parallel()
	for _, recovers := range []bool{true, false} {
		t.Run(fmt.Sprintf("recovers=%t", recovers), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
			bus, _ := NewRuntimeEventBus("overflow")
			s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			sent := make(chan string, 1)
			server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/session":
					_, _ = fmt.Fprint(w, `{"id":"owned"}`)
				case "/session/status":
					_, _ = fmt.Fprint(w, `{}`)
				case "/session/owned/message", "/permission", "/question":
					_, _ = fmt.Fprint(w, `[]`)
				case "/session/owned/prompt_async":
					var prompt struct{ MessageID string }
					if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
						t.Error(err)
					}
					sent <- prompt.MessageID
				case "/event":
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
					var outbound string
					select {
					case outbound = <-sent:
					case <-r.Context().Done():
						return
					}
					event := func(kind string, properties map[string]any) {
						properties["sessionID"] = "owned"
						raw, _ := json.Marshal(map[string]any{"type": kind, "properties": properties})
						_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
					}
					info := func(id, role, parent string, fields map[string]any) {
						fields["id"], fields["role"], fields["parentID"], fields["sessionID"] = id, role, parent, "owned"
						event("message.updated", map[string]any{"info": fields})
					}
					info("cut", "assistant", outbound, map[string]any{})
					event("session.error", map[string]any{"error": map[string]any{"name": "ContextOverflowError", "data": map[string]string{"message": "prompt is too long"}}})
					if recovers {
						done := map[string]int{"completed": 1}
						event("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "owned", "messageID": "marker", "id": "compact", "type": "compaction", "auto": true, "overflow": true}})
						info("summary", "assistant", "marker", map[string]any{"summary": true, "finish": "stop", "time": done})
						event("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "owned", "messageID": "continue", "type": "text", "synthetic": true, "metadata": map[string]bool{"compaction_continue": true}}})
						event("session.compacted", map[string]any{})
						info("reply", "assistant", "continue", map[string]any{})
						event("message.part.updated", map[string]any{"part": map[string]any{"sessionID": "owned", "messageID": "reply", "id": "text", "type": "text", "text": "recovered"}})
						info("reply", "assistant", "continue", map[string]any{"finish": "stop", "time": done})
					} else {
						event("session.idle", map[string]any{})
					}
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", ServerURL: &server.URL}
			p := chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}, messages: map[string]*c.ChatMessage{}, activities: map[string]*c.ChatActivity{}}, thread: c.ChatThread{ID: "chat"}, config: cfg, worktree: t.TempDir(), selection: &c.ModelSelection{Model: "local/mock"}, nativeID: "chat"}
			err := p.runOpenCode(ctx)
			if !recovers {
				if err == nil || !strings.Contains(err.Error(), "prompt is too long") {
					t.Fatalf("unrecovered overflow settled as %v", err)
				}
				return
			}
			if !errors.Is(err, errChatTurnComplete) {
				t.Fatal(err)
			}
			snap, err := db.ReadChatSnapshot("chat", 20, nil)
			if err != nil || snap.Thread.LatestTurn.State != "done" || !slices.ContainsFunc(snap.Messages, func(m c.ChatMessage) bool { return m.Content == "recovered" }) {
				t.Fatalf("the reply after compaction was lost: %+v %v", snap, err)
			}
		})
	}
}

// Declining a request ends OpenCode's run without a closing reply, so the Chat
// would show the agent working forever. A session still working after a tool
// step must keep its turn, or the rest of its work would go unrecorded.
func TestOpenCodeDeclinedRequestEndsTurnOnceAtRest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("declined")
	s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	sent, probed := make(chan string, 1), make(chan struct{})
	var outbound atomic.Value
	var declined atomic.Bool
	var probe sync.Once
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_, _ = fmt.Fprint(w, `{"id":"owned"}`)
		case "/session/status":
			if declined.Load() {
				_, _ = fmt.Fprint(w, `{}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"owned":{"type":"busy"}}`)
			if outbound.Load() != nil {
				probe.Do(func() { close(probed) })
			}
		case "/session/owned/message":
			id, _ := outbound.Load().(string)
			if id == "" {
				_, _ = fmt.Fprint(w, `[]`)
				return
			}
			text := "first step"
			if declined.Load() {
				text = "declined step"
			}
			_ = json.NewEncoder(w).Encode([]any{
				map[string]any{"info": map[string]any{"id": id, "sessionID": "owned", "role": "user"}},
				map[string]any{"info": map[string]any{"id": "step", "sessionID": "owned", "parentID": id, "role": "assistant", "finish": "tool-calls", "time": map[string]int{"completed": 1}},
					"parts": []any{map[string]any{"id": "text", "type": "text", "sessionID": "owned", "messageID": "step", "text": text}}},
			})
		case "/permission", "/question":
			_, _ = fmt.Fprint(w, `[]`)
		case "/session/owned/prompt_async":
			var prompt struct{ MessageID string }
			if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
				t.Error(err)
			}
			outbound.Store(prompt.MessageID)
			sent <- prompt.MessageID
		case "/event":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			idle := func(next <-chan struct{}) bool {
				select {
				case <-next:
				case <-r.Context().Done():
					return false
				}
				_, _ = fmt.Fprint(w, "data: {\"type\":\"session.idle\",\"properties\":{\"sessionID\":\"owned\"}}\n\n")
				w.(http.Flusher).Flush()
				return true
			}
			select {
			case <-sent:
			case <-r.Context().Done():
				return
			}
			ready := make(chan struct{})
			close(ready)
			if !idle(ready) { // A late idle of an earlier run.
				return
			}
			select {
			case <-probed:
			case <-r.Context().Done():
				return
			}
			declined.Store(true)
			if idle(ready) {
				<-r.Context().Done()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", ServerURL: &server.URL}
	p := chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}, messages: map[string]*c.ChatMessage{}, activities: map[string]*c.ChatActivity{}}, thread: c.ChatThread{ID: "chat"}, config: cfg, worktree: t.TempDir(), selection: &c.ModelSelection{Model: "local/mock"}, nativeID: "chat"}
	if err := p.runOpenCode(ctx); !errors.Is(err, errChatTurnComplete) {
		t.Fatalf("declined turn settled as %v", err)
	}
	snap, err := db.ReadChatSnapshot("chat", 20, nil)
	if err != nil || snap.Thread.LatestTurn.State != "done" || !slices.ContainsFunc(snap.Messages, func(m c.ChatMessage) bool { return m.Content == "declined step" }) {
		t.Fatalf("turn ended while its session was working: %+v %v", snap, err)
	}
}

// Persisted overflow recovery owns the provider replay, even when the summary
// completed before any of the continuation's SSE events reached Hearth.
func TestOpenCodeRecoveryKeepsOverflowReplayWithOriginalTurn(t *testing.T) {
	t.Parallel()
	for _, finish := range []bool{false, true} {
		t.Run(fmt.Sprintf("finished=%t", finish), func(t *testing.T) {
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "local-turn", "state": "running"}})
			bus, _ := NewRuntimeEventBus("overflow-recovery")
			service := &ChatService{storage: db, events: bus}
			turn := chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: "local-turn", input: c.ChatSendInput{ThreadID: "chat", Content: "inspect"}}, thread: c.ChatThread{ID: "chat"}, config: c.ProviderInstanceConfig{Kind: "opencode"}, nativeID: "chat", boundSessionID: "session"}
			row := func(id, role, parent string, fields map[string]any, parts ...map[string]any) openCodeMessage {
				info := map[string]any{"id": id, "role": role, "sessionID": "session", "agent": "build"}
				if parent != "" {
					info["parentID"] = parent
				}
				for k, v := range fields {
					info[k] = v
				}
				for i, part := range parts {
					part["sessionID"] = "session"
					part["messageID"] = id
					part["id"] = fmt.Sprintf("%s-part-%d", id, i)
				}
				return openCodeMessage{Info: info, Parts: parts}
			}
			text := func(value string) map[string]any { return map[string]any{"type": "text", "text": value} }
			done := map[string]any{"finish": "stop", "time": map[string]any{"completed": float64(1)}}
			reply := map[string]any{}
			if finish {
				reply = done
			}
			rows := []openCodeMessage{
				row("outbound", "user", "", nil, text("inspect"), map[string]any{"type": "file", "mime": "image/png", "filename": "fixture.png", "url": "data:image/png;base64,fixture"}),
				row("compact", "user", "", nil, map[string]any{"type": "compaction", "auto": true, "overflow": true}),
				row("summary", "assistant", "compact", map[string]any{"summary": true, "finish": "stop", "time": done["time"]}, text("internal summary")),
				row("replayed", "user", "", nil, text("inspect"), text("[Attached image/png: fixture.png]")),
				row("resumed-answer", "assistant", "replayed", reply, text("recovered answer")),
				// A distinct user turn with the same text and part shape must not replace the response.
				row("later-prompt", "user", "", nil, text("inspect"), text("[Attached image/png: fixture.png]")),
				row("later-answer", "assistant", "later-prompt", done, text("other turn")),
			}
			request := func(_ context.Context, method, path string, _ any, result any) (*http.Response, error) {
				if method != "GET" || !strings.HasPrefix(path, "/session/session/message?") {
					t.Fatalf("unexpected request: %s %s", method, path)
				}
				*result.(*[]openCodeMessage) = rows
				return &http.Response{}, nil
			}
			settled, err := turn.recoverOpenCodeMessages(t.Context(), request, "session", "outbound", map[string][sha256.Size]byte{}, func() error { return nil })
			if settled != finish || finish && !errors.Is(err, errChatTurnComplete) || !finish && err != nil {
				t.Fatalf("unexpected completion: settled=%v err=%v", settled, err)
			}
			snap, err := db.ReadChatSnapshot("chat", 20, nil)
			if err != nil {
				t.Fatal(err)
			}
			if turn.openCodeContinuation != "replayed" || len(snap.Messages) != 1 || snap.Messages[0].Content != "recovered answer" {
				t.Fatalf("recovery lost or misattributed the original answer: %+v", snap.Messages)
			}
			assertAutoCompactions(t, snap, 1)
		})
	}
}

// An assistant finishing the first prompt cannot close the turn while an
// additional prompt has been admitted to the same OpenCode session.
func TestOpenCodeDirectReplySurvivesEarlierAssistantCompletion(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in local OpenCode protocol fixture")
	}
	type submitted struct {
		MessageID string              `json:"messageID"`
		Parts     []map[string]string `json:"parts"`
	}
	post := make(chan submitted, 2)
	events := make(chan map[string]any, 12)
	var rowsMu sync.Mutex
	var rows []openCodeMessage
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "session"})
		case "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			for {
				select {
				case event := <-events:
					data, _ := json.Marshal(event)
					_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		case "/session/session/prompt_async":
			var prompt submitted
			if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
				t.Error(err)
			}
			post <- prompt
			w.WriteHeader(http.StatusNoContent)
		case "/session/session/message":
			rowsMu.Lock()
			defer rowsMu.Unlock()
			_ = json.NewEncoder(w).Encode(rows)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}, "activeTurnId": "turn", "providerInstanceId": "opencode", "modelId": "provider/model"})
	bus, _ := NewRuntimeEventBus("fixture")
	sessions, err := NewChatViewStore(db, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	service := NewChatService(db, sessions, bus, nil, NewWorktreeResources())
	e := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat", MessageID: "first-user"}, timing: newChatTurnTiming("chat")}
	service.live["chat"] = e
	url := server.URL
	p := chatProviderTurn{service: service, execution: e, thread: c.ChatThread{ID: "chat", WorktreeID: "ws"}, nativeID: "chat", config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", ServerURL: &url}, worktree: t.TempDir(), selection: &c.ModelSelection{Model: "provider/model"}, input: []codex.TurnInput{{Type: "text", Text: "first"}}}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	done := make(chan error, 1)
	go func() { done <- p.runOpenCode(ctx) }()
	defer func() {
		cancel()
		if done != nil {
			if err := <-done; err != nil {
				t.Logf("OpenCode turn stopped: %v", err)
			}
		}
	}()
	receive := func() submitted {
		t.Helper()
		select {
		case prompt := <-post:
			return prompt
		case <-ctx.Done():
			t.Fatal("OpenCode did not receive the prompt")
			return submitted{}
		}
	}
	first := receive()
	if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "direct-command", MessageID: "direct", Content: "append this", Mode: c.ChatSendDirect, CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	extra := receive()
	if extra.MessageID == first.MessageID || len(extra.Parts) != 1 || extra.Parts[0]["text"] != "append this" {
		t.Fatalf("additional OpenCode prompt lost identity or content: %+v", extra)
	}
	firstUser := map[string]any{"id": first.MessageID, "role": "user", "sessionID": "session"}
	firstReply := map[string]any{"id": "reply-before", "role": "assistant", "sessionID": "session", "parentID": first.MessageID, "finish": "stop", "time": map[string]int{"completed": 1}}
	secondUser := map[string]any{"id": extra.MessageID, "role": "user", "sessionID": "session"}
	secondReply := map[string]any{"id": "reply-after", "role": "assistant", "sessionID": "session", "parentID": extra.MessageID, "finish": "stop", "time": map[string]int{"completed": 2}}
	part := map[string]any{"id": "text", "type": "text", "messageID": "reply-after", "sessionID": "session", "text": "received"}
	rowsMu.Lock()
	rows = []openCodeMessage{{Info: firstUser}, {Info: firstReply}, {Info: secondUser}, {Info: secondReply, Parts: []map[string]any{part}}}
	rowsMu.Unlock()
	for _, message := range []map[string]any{firstUser, firstReply, secondUser, secondReply} {
		events <- map[string]any{"type": "message.updated", "properties": map[string]any{"info": message}}
	}
	events <- map[string]any{"type": "message.part.updated", "properties": map[string]any{"part": part}}
	events <- map[string]any{"type": "session.idle", "properties": map[string]any{"sessionID": "session"}}
	err = <-done
	done = nil
	if !errors.Is(err, errChatTurnComplete) {
		t.Fatalf("OpenCode did not settle: %v", err)
	}
	snapshot, err := db.ReadChatSnapshot("chat", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Messages) != 2 || snapshot.Messages[0].ID != "direct" || snapshot.Messages[0].Status != "done" ||
		snapshot.Messages[1].Content != "received" || snapshot.Messages[1].LogicalTurnID != "turn" {
		t.Fatalf("OpenCode lost the additional input or reply: %+v", snapshot.Messages)
	}
}

// Removing a Chat whose session was deleted discards an archive that never
// settled; keeping it would leave a Chat the user can neither use nor remove.
func TestDeletedSessionRemovesChatWithUnsettledArchive(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Codex rollout inspection uses lsof")
	}
	root, home := t.TempDir(), t.TempDir()
	for _, dir := range []string{"sessions", "archived_sessions"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	storage := sqliteWorktreeFixture(t, "worktree")
	stamp := chatNow()
	host, _ := json.Marshal(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: root, VCS: "git",
		State: "ready", PathFlavor: "posix", CreatedAt: stamp, UpdatedAt: stamp})
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='worktree'", root)
	sqliteExec(t, storage, "UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'", string(host), root)
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: "codex", HomePath: &home,
		LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := newProviderRegistryState(storage, []c.ProviderInstanceConfig{config}, "en", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	thread := uuid.NewString()
	seedSQLiteThread(t, storage, "worktree", thread, map[string]any{"messageCount": 1, "providerInstanceId": "codex", "providerAccountId": nil,
		"archiveOperation": map[string]bool{"archived": true, "nativeDone": true}})
	sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES('reply',?,'{"role":"assistant","content":"done"}','now','now')`, thread)
	session := chatNativeSession{ThreadID: thread, Provider: "codex", ProviderInstanceID: "codex", ProviderAccountID: json.RawMessage("null"), CWD: root, UpdatedAt: stamp}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{Provider: "codex", ThreadID: uuid.NewString()}
	if err := storage.writeChatNativeSession(&session); err != nil {
		t.Fatal(err)
	}
	service := sqliteChatServiceWith(t, storage, sqliteChatViews(t, storage), registry, NewWorktreeResources())
	result, err := service.Manage(t.Context(), c.ChatManageInput{ThreadID: thread, Action: c.ChatMirrorRemove})
	if err != nil || !slices.Equal(result.ClosedThreadIDs, []string{thread}) {
		t.Fatalf("the Chat of a deleted session was not removed: %+v, %v", result, err)
	}
}
