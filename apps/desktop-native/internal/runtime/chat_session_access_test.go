package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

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
