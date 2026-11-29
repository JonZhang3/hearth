package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Title requests must neither resume a user's OpenCode conversation nor leave
// a helper that can execute tools or accumulate in the conversation history.
func TestOpenCodeTitleOwnsAndCleansOnlyItsToolDeniedSession(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	for _, failed := range []bool{false, true} {
		name := "success"
		if failed {
			name = "message failure"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			var mu sync.Mutex
			created, deleted := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if request.URL.Query().Get("directory") != root {
					t.Error("helper requested a directory outside its isolated worktree")
				}
				switch request.Method + " " + request.URL.Path {
				case "POST /session":
					var input struct {
						Permission []struct{ Permission, Pattern, Action string }
					}
					if err := json.NewDecoder(request.Body).Decode(&input); err != nil || len(input.Permission) != 1 ||
						input.Permission[0].Permission != "*" || input.Permission[0].Pattern != "*" || input.Permission[0].Action != "deny" {
						t.Error("helper session did not deny all tools", err)
					}
					created++
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "isolated-helper"})
				case "GET /experimental/tool/ids":
					_ = json.NewEncoder(w).Encode([]string{"bash", "read"})
				case "POST /session/isolated-helper/message":
					var input struct {
						Tools map[string]bool
						Parts []struct{ Type, Text string }
					}
					if err := json.NewDecoder(request.Body).Decode(&input); err != nil || len(input.Tools) != 2 || input.Tools["read"] || input.Tools["bash"] ||
						len(input.Parts) != 1 || input.Parts[0].Text != "Isolated title data" {
						t.Error("title request did not isolate the text or tools", err)
					}
					if failed {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"parts": []map[string]string{
						{"type": "text", "text": "Fixture title"},
					}})
				case "DELETE /session/isolated-helper":
					deleted++
				default:
					t.Errorf("unexpected title call %s %s", request.Method, request.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := (&ChatService{}).generateOpenCodeNativeTitle(ctx, c.ProviderInstanceConfig{Kind: "opencode", ServerURL: &server.URL}, &c.ModelSelection{Model: "local/mock"}, root, map[string]string{}, "Isolated title data")
			if failed && err == nil || !failed && (err != nil || result != "Fixture title") {
				t.Fatal("unexpected title result", result, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if created != 1 || deleted != 1 {
				t.Fatal("isolated helper was not cleaned up", created, deleted)
			}
		})
	}
}
