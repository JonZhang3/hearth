package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// Canceling a Chat at an approval must leave its neighbor's MCP authority and stream intact.
func TestOpenCodeLiveConcurrentTurns(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in real local server and loopback model")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	home, dir := t.TempDir(), t.TempDir()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "work")
	bus, _ := NewRuntimeEventBus("shared")
	s := &ChatService{events: bus, storage: db, resources: NewWorktreeResources(), remoteBrowserTools: true}
	defer s.openCodeHosts.stop("")
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", BinaryPath: binary}
	calls := make(chan string, 1)
	finishBeta := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content any
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad JSON", 400)
			return
		}
		side := ""
		for _, m := range body.Messages {
			if m.Role == "user" {
				content := fmt.Sprint(m.Content)
				if strings.Contains(content, "CHECK_ALPHA") {
					side = "alpha"
				}
				if strings.Contains(content, "CHECK_BETA") {
					side = "beta"
				}
			}
		}
		if side == "" {
			http.Error(w, "missing fixture prompt", 400)
			return
		}
		last := body.Messages[len(body.Messages)-1]
		delta := map[string]any{"role": "assistant", "content": "finished " + side}
		finish := "stop"
		if last.Role != "tool" && len(body.Tools) > 0 {
			scope := strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceOID, []byte(side)).String(), "-", "")
			name := openCodeAgentPrefix + scope + "_list_agents"
			browserName := openCodeBrowserPrefix + scope + "_browser_tabs"
			var readerPresent, browserPresent bool
			for _, tool := range body.Tools {
				readerPresent = readerPresent || tool.Function.Name == name
				browserPresent = browserPresent || tool.Function.Name == browserName
				if strings.HasPrefix(tool.Function.Name, openCodeBrowserPrefix) && !strings.HasPrefix(tool.Function.Name, openCodeBrowserPrefix+scope+"_") {
					t.Errorf("foreign browser tool was advertised to %s: %s", side, tool.Function.Name)
				}
			}
			if !readerPresent || !browserPresent {
				t.Errorf("missing owned tools for %s: agents=%t, browser=%t", side, readerPresent, browserPresent)
			}
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_" + side, "type": "function", "function": map[string]string{"name": name, "arguments": "{}"}}}}
			finish = "tool_calls"
		} else if last.Role == "tool" {
			select {
			case calls <- fmt.Sprintf("%s %v", side, last.Content):
			case <-r.Context().Done():
				return
			}
			select {
			case <-finishBeta:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}, map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
			raw, _ := json.Marshal(map[string]any{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1, "model": "mock", "choices": []any{choice}})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	alphaTools := "hearth_agents_" + strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceOID, []byte("alpha")).String(), "-", "")
	settings := map[string]any{
		"provider": map[string]any{
			"fixture": map[string]any{
				"npm":     "@ai-sdk/openai-compatible",
				"name":    "fixture",
				"options": map[string]string{"baseURL": model.URL + "/v1", "apiKey": "fixture"},
				"models":  map[string]any{"mock": map[string]any{"name": "mock", "tool_call": true}},
			},
		},
		"mcp":        map[string]any{"hearth_agents_custom": map[string]any{"type": "remote", "url": model.URL + "/mcp", "enabled": false}},
		"permission": map[string]string{alphaTools + "_list_agents": "ask"},
	}
	raw, _ := json.Marshal(settings)
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_CONFIG_CONTENT": string(raw)}
	ctx, stop := context.WithTimeout(t.Context(), 45*time.Second)
	defer stop()
	start := func(id string) (*chatProviderTurn, context.CancelFunc, chan error) {
		seedSQLiteThread(t, db, "work", id, map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": id, "state": "running", "requestedAt": chatNow()}})
		seedSQLiteThread(t, db, "work", id+"-child", map[string]any{"createdBy": "agent", "parentThreadId": id})
		turnCtx, cancel := context.WithCancel(ctx)
		launch, err := s.prepareAgentLaunch(turnCtx, cfg, dir, env, nil, c.ChatThread{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		p := &chatProviderTurn{sharedAgent: launch.openCodeAgent, sharedBrowser: launch.openCodeBrowser, service: s, execution: &chatExecution{logicalTurn: id, input: c.ChatSendInput{ThreadID: id}, started: make(chan struct{})}, thread: c.ChatThread{ID: id, WorktreeID: "work"}, config: cfg, worktree: dir, env: env, nativeID: id, selection: &c.ModelSelection{Model: "fixture/mock"}, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
		p.input = append(p.input, codex.TurnInput{Type: "text", Text: "CHECK_" + strings.ToUpper(id)})
		done := make(chan error, 1)
		go func() { defer launch.cleanup(); done <- p.runOpenCode(turnCtx) }()
		return p, cancel, done
	}
	a, cancelA, doneA := start("alpha")
	defer cancelA()
	for {
		a.mu.Lock()
		pending := len(a.replies)
		a.mu.Unlock()
		if pending > 0 {
			break
		}
		select {
		case err := <-doneA:
			t.Fatalf("A ended before approval: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	_, cancelB, doneB := start("beta")
	defer cancelB()
	select {
	case v := <-calls:
		if !strings.Contains(v, "beta-child") || strings.Contains(v, "alpha-child") {
			t.Fatal(v)
		}
	case err := <-doneB:
		t.Fatalf("B ended before tool result: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	menu, err := s.composerProviderMCPStatus(ctx, cfg, env, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(menu, func(row c.ChatComposerMCPServer) bool { return row.Name == "hearth_agents_custom" }) {
		t.Fatalf("user MCP server missing: %v", menu)
	}
	for _, row := range menu {
		if isOpenCodeAgentEndpoint(row.Name) {
			t.Fatalf("private endpoint in composer: %s", row.Name)
		}
	}
	cancelA()
	if err := <-doneA; err == nil || errors.Is(err, errChatTurnComplete) {
		t.Fatalf("A unexpectedly completed: %v", err)
	}
	close(finishBeta)
	if err := <-doneB; err != nil && !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
}

// Two Worktrees may use one real server only if its directory-scoped APIs
// still read each project's own files and settings.
func TestOpenCodeSharedServerResolvesEachWorktree(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in local OpenCode and loopback check")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	home := t.TempDir()
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_DISABLE_AUTOUPDATE": "1"}
	cfg := c.ProviderInstanceConfig{InstanceID: "local", Kind: "opencode", DisplayName: "OpenCode", BinaryPath: binary}
	service := &ChatService{resources: NewWorktreeResources()}
	defer service.openCodeHosts.stop("")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	type lease struct {
		request openCodeRequest
		release func()
		err     error
	}
	dirs := []string{t.TempDir(), t.TempDir()}
	results := make([]chan lease, len(dirs))
	for i, dir := range dirs {
		name := fmt.Sprintf("project%d", i)
		if err := os.WriteFile(filepath.Join(dir, "marker.txt"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(fmt.Sprintf(`{"username":%q}`, name)), 0600); err != nil {
			t.Fatal(err)
		}
		results[i] = make(chan lease, 1)
		go func() {
			request, release, err := service.openCodeWorktree(ctx, cfg, dir, env)
			results[i] <- lease{request, release, err}
		}()
	}
	var leases []lease
	for i, result := range results {
		l := <-result
		if l.err != nil {
			t.Fatal(l.err)
		}
		leases = append(leases, l)
		defer l.release()
		var file struct{ Content string }
		var config struct{ Username string }
		if _, err := l.request(ctx, "GET", "/file/content?path=marker.txt", nil, &file); err != nil {
			t.Fatal(err)
		}
		if _, err := l.request(ctx, "GET", "/config", nil, &config); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("project%d", i)
		if file.Content != want || config.Username != want {
			t.Fatalf("directory %d: file=%q username=%q", i, file.Content, config.Username)
		}
	}
	pid := func() int {
		service.resources.mu.Lock()
		defer service.resources.mu.Unlock()
		if len(service.resources.processes) != 1 {
			t.Fatalf("expected one shared PID, got %d", len(service.resources.processes))
		}
		for _, p := range service.resources.processes {
			return p.pid()
		}
		return 0
	}
	before := pid()
	if err := os.WriteFile(filepath.Join(dirs[0], "opencode.json"), []byte(`{"username":"changed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	_, release, err := service.openCodeWorktree(waiting, cfg, dirs[0], env)
	stop()
	if err == nil {
		release()
		t.Fatal("project config change bypassed active readers")
	}
	if pid() != before {
		t.Fatal("restarted with live readers")
	}
	leases[0].release() // The other project is still active.
	call, release, err := service.openCodeWorktree(ctx, cfg, dirs[0], env)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var changed struct{ Username string }
	if _, err := call(ctx, "GET", "/config", nil, &changed); err != nil || changed.Username != "changed" || pid() != before {
		t.Fatalf("directory refresh affected another project or returned stale configuration: %q, %v", changed.Username, err)
	}
	// A launch-level change must wait for both directory leases and reap the
	// original PID before the replacement handles an operation.
	changedEnv := maps.Clone(env)
	changedEnv["OPENCODE_CONFIG_CONTENT"] = `{"logLevel":"WARN"}`
	waiting, stop = context.WithTimeout(ctx, 100*time.Millisecond)
	_, unexpected, err := service.openCodeWorktree(waiting, cfg, dirs[1], changedEnv)
	stop()
	if err == nil {
		unexpected()
		t.Fatal("global reconfiguration bypassed live turns")
	}
	release()
	leases[1].release()
	_, replacement, err := service.openCodeWorktree(ctx, cfg, dirs[1], changedEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement()
	if pid() == before {
		t.Fatal("global configuration still uses the old PID")
	}
	if _, ok := ownProviderPIDs.Load(before); ok {
		t.Fatal("old PID outlived replacement")
	}
	otherEnv := maps.Clone(changedEnv)
	otherEnv["XDG_DATA_HOME"] = t.TempDir()
	_, other, err := service.openCodeWorktree(ctx, cfg, dirs[0], otherEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer other()
	service.resources.mu.Lock()
	count := len(service.resources.processes)
	service.resources.mu.Unlock()
	if count != 2 {
		t.Fatalf("expected independent credential stores to own two processes, got %d", count)
	}

}

// Revoking an instance or shutting down during startup must reap the child,
// including when the first request has already stopped waiting for readiness.
func TestOpenCodeShutdownOwnsStartingChild(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" || runtime.GOOS == "windows" {
		t.Skip("opt-in local child process")
	}
	for _, revoke := range []string{"instance", "runtime"} {
		t.Run(revoke, func(t *testing.T) {
			home := t.TempDir()
			binary := filepath.Join(home, "fixture")
			if err := os.WriteFile(binary, []byte("#!/bin/sh\necho $$ > child.pid\nexec /bin/sleep 30\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", BinaryPath: binary}
			service := &ChatService{resources: NewWorktreeResources()}
			defer service.openCodeHosts.stop("")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, release, err := service.openCodeWorktree(ctx, cfg, home, map[string]string{"HOME": home})
				if release != nil {
					release()
				}
				done <- err
			}()
			var pid int
			for pid == 0 && ctx.Err() == nil {
				raw, _ := os.ReadFile(filepath.Join(home, "child.pid"))
				pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
				if pid == 0 {
					time.Sleep(10 * time.Millisecond)
				}
			}
			if pid <= 0 {
				t.Fatal("child did not start")
			}
			instance := ""
			if revoke == "instance" {
				instance = cfg.InstanceID
			}
			service.openCodeHosts.stop(instance)
			if err := <-done; err == nil {
				t.Fatal("revoked child was published")
			}
			if _, ok := ownProviderPIDs.Load(pid); ok {
				t.Fatal("revoked process retained")
			}
			if out, _ := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "pid=").Output(); len(strings.TrimSpace(string(out))) != 0 {
				t.Fatal("revoked process still running")
			}
		})
	}
}

// A free-quota refusal is terminal even when the provider schedules a retry.
func TestOpenCodeFreeQuotaStopsSessionAndPublishesFailure(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in real OpenCode and loopback model")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprint(w, `{"error":{"message":"Free usage limit reached. Free models work in OpenCode","type":"rate_limit_error"}}`)
	}))
	defer model.Close()
	home := t.TempDir()
	settings := fmt.Sprintf(`{"provider":{"fixture":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":%q,"apiKey":"fixture"},"models":{"mock":{"name":"mock"}}}}}`, model.URL+"/v1")
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_CONFIG_CONTENT": settings}
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", BinaryPath: binary}
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "work")
	seedSQLiteThread(t, db, "work", "chat", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("quota")
	s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	defer s.openCodeHosts.stop("")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	execution := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}, started: make(chan struct{})}
	p := chatProviderTurn{service: s, execution: execution, thread: c.ChatThread{ID: "chat", WorktreeID: "work"}, config: cfg, worktree: home, env: env, nativeID: "chat", selection: &c.ModelSelection{Model: "fixture/mock"}, input: []codex.TurnInput{{Type: "text", Text: "test"}}}
	err = p.runOpenCode(ctx)
	if !errors.Is(err, errOpenCodeFreeUsageLimit) {
		t.Fatalf("quota did not stop the turn: %v", err)
	}
	s.finishExecution(execution, "chat", err)
	snap, err := db.ReadChatSnapshot("chat", 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Thread.Status != "failed" || snap.Thread.ActiveTurnID != nil || !slices.ContainsFunc(snap.Activities, func(a c.ChatActivity) bool {
		return a.EventType == "turn.failed" && a.Payload["reason"] == c.ChatFailureOpenCodeFreeUsageLimit
	}) {
		t.Fatal("failure reason missing from Chat timeline")
	}
	call, release, err := s.openCodeWorktree(ctx, cfg, home, env)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var statuses map[string]map[string]any
	if _, err := call(ctx, "GET", "/session/status", nil, &statuses); err != nil {
		t.Fatal(err)
	}
	if status := statuses[p.boundSessionID]; status != nil && status["type"] != "idle" {
		t.Fatalf("OpenCode continued after the quota failure: %v", status["type"])
	}
}

// Project-owned names survive a shared host replacement, and existing readers
// keep their process until they release it.
func TestOpenCodeWorktreeManagedAliasConflict(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in local OpenCode and MCP check")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	home := t.TempDir()
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", BinaryPath: binary, Enabled: true, DisplayName: "OpenCode"}
	mcp := mcpFixture(t, home, cfg)
	managed := `[mcp.servers.fixture]
name = "fixture"
url = "http://127.0.0.1:1/managed"
providers = { opencode = false }
`
	if err := os.WriteFile(mcp.configPath, []byte(managed), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ChatService{mcp: mcp, resources: NewWorktreeResources()}
	defer service.openCodeHosts.stop("")
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_DISABLE_AUTOUPDATE": "1"}
	ctx, stop := context.WithTimeout(t.Context(), 60*time.Second)
	defer stop()
	alias := managedMcpAlias("fixture")
	dirs := []string{t.TempDir(), t.TempDir()}
	const userURL = "http://127.0.0.1:1/user"
	names := []string{alias + "_2", alias}
	for i, dir := range dirs {
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(fmt.Sprintf(`{"mcp":{%q:{"type":"remote","url":%q,"enabled":false}}}`, names[i], userURL)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var old <-chan struct{}
	first, releaseFirst, err := service.acquireOpenCodeWorktree(ctx, cfg, dirs[0], env, &old)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()
	verify := func(request openCodeRequest, user, managed string) string {
		t.Helper()
		var config struct {
			MCP map[string]struct{ URL string }
		}
		if _, err := request(ctx, "GET", "/config", nil, &config); err != nil {
			t.Fatal(err)
		}
		if config.MCP[user].URL != userURL {
			t.Fatalf("project endpoint %s overwritten", user)
		}
		url := config.MCP[managed].URL
		if url == "" || url == userURL {
			t.Fatalf("managed endpoint %s unavailable", managed)
		}
		return url
	}
	verify(first, names[0], alias)
	type lease struct {
		request openCodeRequest
		release func()
		done    <-chan struct{}
		err     error
	}
	next := make(chan lease, 1)
	go func() {
		var l lease
		l.request, l.release, l.err = service.acquireOpenCodeWorktree(ctx, cfg, dirs[1], env, &l.done)
		next <- l
	}()
	for {
		service.openCodeHosts.mu.Lock()
		retiring := false
		for _, h := range service.openCodeHosts.hosts {
			retiring = retiring || h.retiring
		}
		service.openCodeHosts.mu.Unlock()
		if retiring {
			break
		}
		select {
		case l := <-next:
			if l.release != nil {
				l.release()
			}
			t.Fatalf("conflict bypassed active reader: %v", l.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	verify(first, names[0], alias)
	releaseFirst()
	second := <-next
	if second.err != nil {
		t.Fatal(second.err)
	}
	defer second.release()
	select {
	case <-old:
	default:
		t.Fatal("replacement overlapped original server")
	}
	managedURL := verify(second.request, names[1], alias+"_3")
	var reused <-chan struct{}
	again, release, err := service.acquireOpenCodeWorktree(ctx, cfg, dirs[0], env, &reused)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if reused != second.done || verify(again, names[0], alias+"_3") != managedURL {
		t.Fatal("Worktrees did not share the replacement host and binding")
	}
}

// A failed command and a successful image read must keep their own outcomes after import.
func TestOpenCodeNativeToolOutcomesSurviveImport(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in OpenCode with a loopback model")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	home, root := t.TempDir(), t.TempDir()
	img, err := os.Create(filepath.Join(root, "sample.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(img, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	if err = img.Close(); err != nil {
		t.Fatal(err)
	}
	var step atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		delta := map[string]any{"role": "assistant", "content": "Finished checking."}
		finish := "stop"
		var req struct {
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		n := int32(0)
		if slices.ContainsFunc(req.Tools, func(x struct{ Function struct{ Name string } }) bool { return x.Function.Name == "bash" }) {
			n = step.Add(1)
		}
		if n > 0 && n <= 2 {
			name, args := "bash", map[string]any{"command": "echo fixture-output; exit 7", "description": "Check exit status"}
			if n == 2 {
				name, args = "read", map[string]any{"filePath": filepath.Join(root, "sample.png")}
			}
			input, _ := json.Marshal(args)
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": name, "type": "function", "function": map[string]string{"name": name, "arguments": string(input)}}}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}, map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
			raw, _ := json.Marshal(map[string]any{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "model": "mock", "created": 1, "choices": []any{choice}})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	settings := fmt.Sprintf(`{"permission":"allow","provider":{"fixture":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":%q,"apiKey":"fixture"},"models":{"mock":{"name":"mock","tool_call":true,"modalities":{"input":["text","image"],"output":["text"]}}}}}}`, model.URL+"/v1")
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_CONFIG_CONTENT": settings}
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", BinaryPath: binary}
	db, dbPath := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "work")
	seedSQLiteThread(t, db, "work", "chat", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("media")
	s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
	defer s.openCodeHosts.stop("")
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	p := chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: "turn", turnRoot: root, input: c.ChatSendInput{ThreadID: "chat"}, started: make(chan struct{})}, thread: c.ChatThread{ID: "chat", WorktreeID: "work", AutoAcceptPermissions: true}, config: cfg, worktree: root, env: env, nativeID: "chat", selection: &c.ModelSelection{Model: "fixture/mock"}, input: []codex.TurnInput{{Type: "text", Text: "Check the command and image"}}}
	if err = p.runOpenCode(ctx); !errors.Is(err, errChatTurnComplete) && err != nil {
		t.Fatal(err)
	}
	check := func(as []c.ChatActivity, stored bool) {
		t.Helper()
		var calls []string
		for _, a := range as {
			if a.Tool == nil {
				continue
			}
			calls = append(calls, a.Title)
			switch a.Title {
			case "bash":
				if a.Status != "failed" || a.Payload["exitCode"] != float64(7) || !strings.Contains(a.Detail, "fixture-output") {
					t.Fatalf("lost command outcome: %+v", a)
				}
			case "read":
				if a.Status != "done" || !slices.ContainsFunc(a.Tool.Results, func(b c.ChatToolResult) bool {
					return b.Kind == "image" && (b.Image != nil || !stored && strings.HasPrefix(b.URI, "data:image/"))
				}) {
					t.Fatalf("lost image result: %+v", a)
				}
			}
		}
		if !slices.Equal(calls, []string{"bash", "read"}) {
			t.Fatalf("unexpected tool order: %v", calls)
		}
	}
	snap, err := db.ReadChatSnapshot("chat", 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(snap.Activities, true)
	adapter, err := s.openOpenCodeHistory(ctx, cfg, env, root)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.close()
	h, err := adapter.read(ctx, historySession{id: p.boundSessionID, cursor: p.boundSessionID})
	if err != nil {
		t.Fatal(err)
	}
	check(h.activities, false)
	// Reconcile the same native turn in a fresh projection, as after a lost SSE acknowledgement.
	read, release, err := s.openCodeWorktree(ctx, cfg, root, env)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(h.messages) == 0 {
		t.Fatal("empty native transcript")
	}
	seedSQLiteThread(t, db, "work", "recover", map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": "local", "state": "running", "requestedAt": chatNow()}})
	recovery := chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: "local", turnRoot: root, input: c.ChatSendInput{ThreadID: "recover"}}, thread: c.ChatThread{ID: "recover"}, worktree: root, nativeID: "recover", boundSessionID: p.boundSessionID, config: cfg}
	settled, err := recovery.recoverOpenCodeMessages(ctx, read, p.boundSessionID, h.messages[0].TurnID, map[string][sha256.Size]byte{}, func() error { return nil })
	if !settled || (err != nil && !errors.Is(err, errChatTurnComplete)) {
		t.Fatalf("recovery did not settle: %v", err)
	}
	recovered, err := db.ReadChatSnapshot("recover", 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(recovered.Activities, true)
	reopened, err := OpenSQLiteStorage(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	snap, err = reopened.ReadChatSnapshot("chat", 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(snap.Activities, true)
}
