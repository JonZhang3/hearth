package runtime

import (
	"context"
	"net/http"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The first use of a project waits while OpenCode installs what its plugins
// need. A caller that gives up leaves the wait to the next one, which would
// otherwise run into the short limits of ordinary requests.
func TestOpenCodeProjectWaitsUntilLoaded(t *testing.T) {
	loaded := make(chan struct{})
	conn := openCodeConnection{request: func(ctx context.Context, _, path string, _, _ any) (*http.Response, error) {
		if path != "/config" {
			t.Errorf("unexpected request %s", path)
		}
		select {
		case <-loaded:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	pool := &openCodeHosts{}
	host := &openCodeHost{done: make(chan struct{}), projects: map[string]*openCodeProject{}}
	cwd := t.TempDir()
	lease := func(ctx context.Context) error {
		release, err := pool.projectLease(ctx, openCodeHostKey{}, host, c.ProviderInstanceConfig{}, cwd, nil, conn)
		if err == nil {
			release()
		}
		return err
	}

	prewarm, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := lease(prewarm); err == nil {
		t.Fatal("a project still loading was taken for loaded")
	}

	stages := make(chan string, 4)
	turn := context.WithValue(t.Context(), chatTurnStageKey{}, func(stage string) { stages <- stage })
	result := make(chan error, 1)
	go func() { result <- lease(turn) }()
	if stage := <-stages; stage != c.ChatTurnStageLoading {
		t.Fatalf("stage %q while loading", stage)
	}
	select {
	case err := <-result:
		t.Fatalf("did not wait for the project: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(loaded)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeLoadEndsAtItsLimit(t *testing.T) {
	limit := openCodeLoadTimeout
	openCodeLoadTimeout = 10 * time.Millisecond
	defer func() { openCodeLoadTimeout = limit }()
	conn := openCodeConnection{request: func(ctx context.Context, _, _ string, _, _ any) (*http.Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if err := conn.loadProject(t.Context()); err == nil {
		t.Fatal("a server that never loads was accepted")
	}
}
