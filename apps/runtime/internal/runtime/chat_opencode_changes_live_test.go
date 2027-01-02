package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// The changes card shows the agent's own edits with exact counts, in a session that begins in
// OpenCode 1 and goes on in OpenCode 2, for both line ends.
func TestOpenCodeLiveTurnChanges(t *testing.T) {
	old, current := os.Getenv("HEARTH_TEST_OPENCODE_1"), os.Getenv("HEARTH_TEST_OPENCODE_2")
	if old == "" || current == "" {
		t.Skip("opt-in: the paths of an OpenCode 1 and an OpenCode 2 program")
	}
	for _, convert := range []string{"true", "false"} {
		t.Run("autocrlf "+convert, func(t *testing.T) { testOpenCodeTurnChanges(t, old, current, convert) })
	}
}

func testOpenCodeTurnChanges(t *testing.T, old, current, convert string) {
	home, root := t.TempDir(), canonicalProjectPath(t.TempDir())
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content any
			}
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) == 0 {
			http.Error(w, "invalid request", 400)
			return
		}
		last := body.Messages[len(body.Messages)-1]
		text := fmt.Sprint(last.Content)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(delta map[string]any, finish any) {
			raw, _ := json.Marshal(map[string]any{"id": "x", "object": "chat.completion.chunk", "model": "mock", "created": 1, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
			w.(http.Flusher).Flush()
		}
		call := func(name, file string, args map[string]any) {
			args["path"], args["filePath"] = file, filepath.Join(root, file)
			input, _ := json.Marshal(args)
			send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_" + uuid.NewString(), "type": "function", "function": map[string]string{"name": name, "arguments": string(input)}}}}, nil)
			send(map[string]any{}, "tool_calls")
		}
		has := func(word string) bool { return last.Role == "user" && strings.Contains(text, word) }
		switch {
		case has("DO_NEW"):
			call("write", "written.txt", map[string]any{"content": "hello\n"})
		case has("DO_OVER_LF"):
			call("write", "lf.txt", map[string]any{"content": "over\nwritten\n"})
		case has("DO_OVER_CRLF"):
			call("write", "crlf.txt", map[string]any{"content": "over\r\nwritten\r\n"})
		case has("DO_OVER_TO_LF"):
			call("write", "crlf.txt", map[string]any{"content": "over\nwritten\n"})
		case has("DO_EDIT_LF"):
			call("edit", "lf.txt", map[string]any{"oldString": "two", "newString": "2"})
		case has("DO_EDIT_CRLF"):
			call("edit", "crlf.txt", map[string]any{"oldString": "two", "newString": "2"})
		default:
			send(map[string]any{"role": "assistant", "content": "answer to " + strings.Trim(text, "[]")}, nil)
			send(map[string]any{}, "stop")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	settings := fmt.Sprintf(`{"provider":{"fixture":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":%q,"apiKey":"fixture"},"models":{"mock":{"name":"mock","tool_call":true}}}}}`, model.URL+"/v1")
	// Nothing of the real user folder is read or written.
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" && !strings.HasPrefix(strings.ToUpper(name), "OPENCODE") {
			env[strings.ToUpper(name)] = value
		}
	}
	for name, folder := range map[string]string{"HOME": "", "USERPROFILE": "", "APPDATA": "roaming", "LOCALAPPDATA": "local", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache", "XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state"} {
		env[name] = filepath.Join(home, folder)
	}
	env["OPENCODE_DISABLE_AUTOUPDATE"], env["OPENCODE_DISABLE_MODELS_FETCH"], env["OPENCODE_CONFIG_CONTENT"] = "1", "1", settings

	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "work")
	bus, _ := NewRuntimeEventBus("turns")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=a", "-c", "user.email=a@b", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	reset := func() {
		_ = os.Remove(filepath.Join(root, "written.txt"))
		for name, text := range map[string]string{"lf.txt": "one\ntwo\n", "crlf.txt": "one\r\ntwo\r\n"} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	reset()
	git("init", "-q")
	git("config", "core.autocrlf", convert)
	git("add", ".")
	git("commit", "-qm", "one")

	session := ""
	turn := func(s *ChatService, binary, text, want string) {
		id := "chat-" + uuid.NewString()
		seedSQLiteThread(t, db, "work", id, map[string]any{"status": "running", "latestTurn": map[string]string{"turnId": id, "state": "running", "requestedAt": chatNow()}})
		p := &chatProviderTurn{service: s, execution: &chatExecution{logicalTurn: id, turnRoot: root, input: c.ChatSendInput{ThreadID: id, Content: text}}, thread: c.ChatThread{ID: id, WorktreeID: "work"}, config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "fixture", BinaryPath: binary}, worktree: root, env: env, nativeID: id, resume: session, selection: &c.ModelSelection{Model: "fixture/mock"}, input: []codex.TurnInput{{Type: "text", Text: text}}, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
		turnCtx, stop := context.WithTimeout(ctx, 40*time.Second)
		defer stop()
		if err := p.runOpenCode(turnCtx); err != nil && !errors.Is(err, errChatTurnComplete) {
			t.Fatalf("%s: %v", text, err)
		}
		session = p.boundSessionID
		snap, err := db.ReadChatSnapshot(id, 50, nil)
		if err != nil {
			t.Fatal(err)
		}
		count := 0.0
		for _, a := range snap.Activities {
			if a.IsTurnDiff() {
				count, _ = a.Payload["fileCount"].(float64)
			}
		}
		files, _, err := db.readStoredTurnEvidence(ctx, "work", c.GitDiffSource{ThreadID: id, TurnID: new(id)}, true)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, file := range files {
			got += file.Path
			if file.Additions != nil && file.Deletions != nil {
				got += fmt.Sprintf(" +%d -%d", *file.Additions, *file.Deletions)
			}
			got += " " + file.State
		}
		if count == 0 {
			got = "no card"
		}
		if got != want {
			t.Errorf("%s: %q, want %q; stored %d", text, got, want, len(files))
			for _, file := range files {
				raw, _ := json.Marshal(file)
				t.Logf("stored %s", raw)
			}
			return
		}
		t.Logf("ok %-22s %s", text, got)
	}
	stage := func(name, binary string, first func(func(string, string))) {
		s := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
		defer func() { s.openCodeHosts.stop("") }()
		say := func(text, want string) {
			if name == "v1" { // 1.19.6 can hang when it answers again after it overwrote a file.
				s.openCodeHosts.stop("")
				s = &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			}
			turn(s, binary, name+" "+text, want)
		}
		first(say)
		reset()
		say("DO_NEW", "written.txt +1 -0 text")
		say("DO_OVER_LF", "lf.txt +2 -2 text")
		reset()
		say("DO_OVER_CRLF", "crlf.txt +2 -2 text")
		reset()
		say("DO_OVER_TO_LF", "crlf.txt +2 -2 text")
		reset()
		say("DO_EDIT_LF", "lf.txt +1 -1 text")
		say("DO_EDIT_CRLF", "crlf.txt +1 -1 text")
	}
	stage("v1", old, func(say func(string, string)) { say("hi", "no card") })
	// What a pull changes between two turns is not the agent's.
	for i := range 5 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("pulled%d.txt", i)), []byte("pulled\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-qm", "two")
	stage("v2", current, func(say func(string, string)) {
		say("hi", "no card")
		say("hi again", "no card")
	})
}
