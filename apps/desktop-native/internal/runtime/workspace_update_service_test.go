package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
	"time"
)

type workspaceUpdateRouterFixture func(context.Context, c.Request) (*c.Workspace, bool, error)

func (f workspaceUpdateRouterFixture) RouteWorkspaceUpdate(ctx context.Context, request c.Request) (*c.Workspace, bool, error) {
	return f(ctx, request)
}

// Renaming a Workspace must preserve checkout/history ownership and route remote
// writes before touching its local mirror. Invalid labels cannot mutate storage.
func TestWorkspaceRenamePreservesOwnership(t *testing.T) {
	storage, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, storage, "workspace")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	seedSQLiteThread(t, storage, "workspace", "history", map[string]any{"messageCount": 3})
	router := workspaceUpdateRouterFixture(func(context.Context, c.Request) (*c.Workspace, bool, error) { return nil, false, nil })
	service := NewWorkspaceUpdateService(storage, router, &KeyedOperationQueue{})
	renamed, err := service.Handle(context.Background(), c.Request{Method: "workspace.update", Params: json.RawMessage(`{"workspaceId":"workspace","displayName":"  新名称  "}`)})
	if err != nil || renamed.DisplayName == nil || *renamed.DisplayName == nil || **renamed.DisplayName != "新名称" || renamed.Path != "/project/workspace" || renamed.ID != "workspace" {
		t.Fatal(renamed, err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE workspace_id='workspace'`) != 1 {
		t.Fatal("rename replaced history owner")
	}
	if _, err := service.Handle(context.Background(), c.Request{Method: "workspace.update", Params: json.RawMessage(`{"workspaceId":"workspace","displayName":"   "}`)}); err == nil {
		t.Fatal("blank name accepted")
	}
	saved, _ := storage.GetWorkspace("workspace")
	if **saved.DisplayName != "新名称" {
		t.Fatal("invalid request changed name")
	}
	failure := errors.New("remote disconnected")
	service.router = workspaceUpdateRouterFixture(func(context.Context, c.Request) (*c.Workspace, bool, error) { return nil, true, failure })
	if _, err := service.Handle(context.Background(), c.Request{Method: "workspace.update", Params: json.RawMessage(`{"workspaceId":"workspace","displayName":"remote"}`)}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	saved, _ = storage.GetWorkspace("workspace")
	if **saved.DisplayName != "新名称" {
		t.Fatal("remote failure fell through to local write")
	}
	host := "remote-host"
	binding.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}
	raw, _ = json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	service.router = router
	_, err = service.Handle(context.Background(), c.Request{Method: "workspace.update", Params: json.RawMessage(`{"workspaceId":"workspace","displayName":"unsafe fallback"}`)})
	requireSSHCode(t, err, "REMOTE_EXECUTION_REQUIRED")
}

// A failed Project operation must release later work, while a blocked Project
// must not stall unrelated Projects or allow its own mutations to overlap.
func TestKeyedProjectOperationsIsolateOwners(t *testing.T) {
	queue := &KeyedOperationQueue{}
	entered, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	failure := errors.New("first operation failed")
	go func() {
		_, err := queue.Run("project", func() (any, error) { close(entered); <-release; return nil, failure })
		first <- err
	}()
	<-entered
	second := make(chan struct{})
	go func() {
		if _, err := queue.Run("project", func() (any, error) { close(second); return nil, nil }); err != nil {
			t.Error(err)
		}
	}()
	independent := make(chan struct{})
	go func() {
		if _, err := queue.Run("other", func() (any, error) { close(independent); return nil, nil }); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-independent:
	case <-time.After(time.Second):
		t.Fatal("independent owner blocked")
	}
	select {
	case <-second:
		t.Fatal("same-owner operations overlapped")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-first; !errors.Is(err, failure) {
		t.Fatal(err)
	}
	select {
	case <-second:
	case <-time.After(time.Second):
		t.Fatal("failed operation poisoned queue")
	}
}
