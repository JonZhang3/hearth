package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
	"time"
)

type worktreeUpdateRouterFixture func(context.Context, c.Request) (*c.Worktree, bool, error)

func (f worktreeUpdateRouterFixture) RouteWorktreeUpdate(ctx context.Context, request c.Request) (*c.Worktree, bool, error) {
	return f(ctx, request)
}

// Renaming a Worktree must preserve checkout/history ownership and route remote
// writes before touching its local mirror. Invalid labels cannot mutate storage.
func TestWorktreeRenamePreservesOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	seedSQLiteThread(t, storage, "worktree", "history", map[string]any{"messageCount": 3})
	router := worktreeUpdateRouterFixture(func(context.Context, c.Request) (*c.Worktree, bool, error) { return nil, false, nil })
	service := NewWorktreeUpdateService(storage, router, &KeyedOperationQueue{})
	renamed, err := service.Handle(context.Background(), c.Request{Method: "worktree.update", Params: json.RawMessage(`{"worktreeId":"worktree","displayName":"  新名称  "}`)})
	if err != nil || renamed.DisplayName == nil || *renamed.DisplayName == nil || **renamed.DisplayName != "新名称" || renamed.Path != "/project/worktree" || renamed.ID != "worktree" {
		t.Fatal(renamed, err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE chat.worktree_id='worktree'`) != 1 {
		t.Fatal("rename replaced history owner")
	}
	if _, err := service.Handle(context.Background(), c.Request{Method: "worktree.update", Params: json.RawMessage(`{"worktreeId":"worktree","displayName":"   "}`)}); err == nil {
		t.Fatal("blank name accepted")
	}
	saved, _ := storage.GetWorktree("worktree")
	if **saved.DisplayName != "新名称" {
		t.Fatal("invalid request changed name")
	}
	// A Project folder goes by its directory. A name that an older version gave its main
	// checkout can't be changed any more, so it must not be shown anywhere.
	sqliteExec(t, storage, `UPDATE worktrees SET is_main_worktree=1 WHERE id='worktree'`)
	saved, _ = storage.GetWorktree("worktree")
	projects, err := storage.ListProjects()
	if err != nil || *saved.DisplayName != nil || *projects[0].Worktrees[0].DisplayName != nil {
		t.Fatal("old name of a Project folder shown", saved, projects, err)
	}
	sqliteExec(t, storage, `UPDATE worktrees SET is_main_worktree=0 WHERE id='worktree'`)
	failure := errors.New("remote disconnected")
	service.router = worktreeUpdateRouterFixture(func(context.Context, c.Request) (*c.Worktree, bool, error) { return nil, true, failure })
	if _, err := service.Handle(context.Background(), c.Request{Method: "worktree.update", Params: json.RawMessage(`{"worktreeId":"worktree","displayName":"remote"}`)}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	saved, _ = storage.GetWorktree("worktree")
	if **saved.DisplayName != "新名称" {
		t.Fatal("remote failure fell through to local write")
	}
	host := "remote-host"
	binding.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}
	raw, _ = json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	service.router = router
	_, err = service.Handle(context.Background(), c.Request{Method: "worktree.update", Params: json.RawMessage(`{"worktreeId":"worktree","displayName":"unsafe fallback"}`)})
	requireSSHCode(t, err, "REMOTE_EXECUTION_REQUIRED")
}

// A failed Project operation must release later work, while a blocked Project
// must not stall unrelated Projects or allow its own mutations to overlap.
func TestKeyedProjectOperationsIsolateOwners(t *testing.T) {
	t.Parallel()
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
