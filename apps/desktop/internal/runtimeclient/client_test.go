package runtimeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	hearthruntime "github.com/JonZhang3/hearth/apps/desktop/internal/runtime"
	"github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The production binding supplies the complete controller API, including restart.
var _ app.SidebarPreferencesAPI = (*Connection)(nil)
var _ app.WorktreeRestoreAPI = (*Connection)(nil)

func TestRuntimeWriteKeepsWaitingAfterDispatchDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests, input := io.Pipe()
		output, responses := io.Pipe()
		defer func() {
			_ = requests.Close()
			_ = input.Close()
			_ = output.Close()
			_ = responses.Close()
		}()
		client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
		client.writeGate <- struct{}{}
		defer client.fail(io.EOF)
		go func() { _ = client.read(output) }()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- client.RequestWrite(ctx, "git.commit", struct{}{}, nil) }()
		var request contracts.Request
		if err := json.NewDecoder(requests).Decode(&request); err != nil {
			t.Fatal(err)
		}
		<-ctx.Done()
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("the desktop got a completion before the Runtime replied: %v", err)
		default:
		}
		if err := json.NewEncoder(responses).Encode(contracts.Response{Kind: "response", ID: request.ID, OK: true}); err != nil {
			t.Fatal(err)
		}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	})
}

func TestCanceledWorktreePreviewClosesLateRuntimeGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests, input := io.Pipe()
		output, responses := io.Pipe()
		defer func() {
			_ = requests.Close()
			_ = output.Close()
			_ = responses.Close()
		}()
		client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
		client.writeGate <- struct{}{}
		defer client.fail(io.EOF)
		go func() { _ = client.read(output) }()
		decoder, encoder := json.NewDecoder(requests), json.NewEncoder(responses)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			var preview contracts.FilePreviewResource
			done <- client.Request(ctx, contracts.FilePreviewOpenMethod, contracts.FileRequest{
				WorktreeID: "worktree", RelativePath: "image.png", OwnerID: "image-owner",
			}, &preview)
		}()
		var open, cancelFrame contracts.Request
		if err := decoder.Decode(&open); err != nil {
			t.Fatal(err)
		}
		<-ctx.Done()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("opening canceled image returned %v", err)
			}
		default:
			t.Fatal("canceled image still occupies the loading slot")
		}
		if err := decoder.Decode(&cancelFrame); err != nil || cancelFrame.Kind != "cancel" || cancelFrame.ID != open.ID {
			t.Fatalf("Runtime did not receive cancellation for this image: %+v, %v", cancelFrame, err)
		}
		const resourceID = "47319b5c-867e-42a5-8d98-72e83ba80eed"
		if err := encoder.Encode(contracts.Response{Kind: "response", ID: open.ID, OK: true,
			Result: json.RawMessage(`{"resourceId":"` + resourceID + `"}`)}); err != nil {
			t.Fatal(err)
		}
		var closeFrame contracts.Request
		if err := decoder.Decode(&closeFrame); err != nil {
			t.Fatal(err)
		}
		inputParams, err := contracts.ParseFileRequest(closeFrame.Method, closeFrame.Params)
		if err != nil || closeFrame.Method != "files.preview.close" || inputParams.ResourceID != resourceID || inputParams.OwnerID != "image-owner" {
			t.Fatalf("late image grant was not closed by its owner: %+v, %v", closeFrame, err)
		}
		if err := encoder.Encode(contracts.Response{Kind: "response", ID: closeFrame.ID, OK: true}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-child" {
		return
	}
	if err := hearthruntime.ServeContext(context.Background(), os.Stdin, os.Stdout, func(_ context.Context, request contracts.Request) (any, error) {
		var input struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		path, err := hearthruntime.ResolveDirectory(input.Path)
		return struct {
			Path string `json:"path"`
		}{path}, err
	}); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Concurrent views must receive their own directory results, and the desktop
// must reap its runtime instead of leaving a child behind after shutdown.
func TestRuntimeRequestOwnershipAndShutdown(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := Start(executable, "-test.run=^TestRuntimeChild$", "--", "runtime-child")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	root := t.TempDir()
	var group sync.WaitGroup
	for _, name := range []string{"first", "second", "third"} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		group.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var got struct {
				Path string `json:"path"`
			}
			err := c.Request(ctx, "fixture.directory.resolve", map[string]string{"path": path}, &got)
			want, _ := filepath.EvalSymlinks(path)
			if err != nil || got.Path != want {
				t.Errorf("directory result=%q error=%v want=%q", got.Path, err, want)
			}
		})
	}
	group.Wait()
	var remoteErr *contracts.RuntimeError
	err = c.Request(context.Background(), "fixture.directory.resolve", map[string]string{"path": "relative"}, nil)
	if !errors.As(err, &remoteErr) || remoteErr.Code != "INVALID_DIRECTORY" {
		t.Fatalf("relative cwd must be rejected: %v", err)
	}
	c.Close()
	select {
	case <-c.done:
	default:
		t.Fatal("runtime still running")
	}
	if err := c.Request(context.Background(), "fixture.directory.resolve", map[string]string{"path": root}, nil); err == nil {
		t.Fatal("closed runtime accepted a request")
	}
}

type observedPipe struct {
	*io.PipeWriter
	started chan struct{}
	once    sync.Once
}

func (p *observedPipe) Write(data []byte) (int, error) {
	p.once.Do(func() { close(p.started) })
	return p.PipeWriter.Write(data)
}

// A stalled child must not trap a UI request past cancellation. Interrupting a
// partial JSON frame must invalidate the connection rather than corrupt a retry.
func TestStalledRuntimeWriteCancellation(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	input := &observedPipe{PipeWriter: writer, started: make(chan struct{})}
	c := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
	c.writeGate <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	completed := make(chan error, 1)
	go func() { completed <- c.Request(ctx, "chat.draft.update", map[string]string{"draft": "unsaved"}, nil) }()
	select {
	case <-input.started:
	case <-time.After(5 * time.Second):
		t.Fatal("write not started")
	}
	cancel()
	select {
	case err := <-completed:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stalled write ignored cancellation")
	}
	if err := c.Request(context.Background(), "project.list", struct{}{}, nil); err == nil {
		t.Fatal("partially written connection reused")
	}
	select {
	case <-c.writeGate:
	case <-time.After(5 * time.Second):
		t.Fatal("writer leaked after cancellation")
	}
}

func TestCancelingDownloadDuringRequestWritePreservesRuntimeConnection(t *testing.T) {
	for _, method := range []string{contracts.FilePreviewOpenMethod, contracts.FilePreviewReadMethod} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests, input := io.Pipe()
				output, responses := io.Pipe()
				defer requests.Close()
				defer output.Close()
				defer responses.Close()
				client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
				client.writeGate <- struct{}{}
				defer client.fail(io.EOF)
				go func() { _ = client.read(output) }()

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan error, 1)
				go func() {
					result <- client.RequestWithIndependentWrite(ctx, method, contracts.FileRequest{OwnerID: "download:fixture"}, nil)
				}()
				prefix := make([]byte, 8)
				if _, err := io.ReadFull(requests, prefix); err != nil {
					t.Fatal(err)
				}
				cancel()
				synctest.Wait()
				select {
				case <-client.stopped:
					t.Fatal("canceling the download corrupted the shared frame stream")
				default:
				}

				decoder := json.NewDecoder(io.MultiReader(bytes.NewReader(prefix), requests))
				encoder := json.NewEncoder(responses)
				var transfer, cancelRequest contracts.Request
				if err := decoder.Decode(&transfer); err != nil || transfer.Method != method {
					t.Fatalf("the Runtime did not receive the entire frame: %+v, %v", transfer, err)
				}
				if err := <-result; !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled download returned %v", err)
				}
				if err := decoder.Decode(&cancelRequest); err != nil || cancelRequest.Kind != "cancel" || cancelRequest.ID != transfer.ID {
					t.Fatalf("the Runtime did not receive cancellation for the download: %+v, %v", cancelRequest, err)
				}

				if method == contracts.FilePreviewOpenMethod {
					const resourceID = "47319b5c-867e-42a5-8d98-72e83ba80eed"
					if err := encoder.Encode(contracts.Response{Kind: "response", ID: transfer.ID, OK: true,
						Result: json.RawMessage(`{"resourceId":"` + resourceID + `"}`)}); err != nil {
						t.Fatal(err)
					}
					var cleanup contracts.Request
					if err := decoder.Decode(&cleanup); err != nil {
						t.Fatal(err)
					}
					params, err := contracts.ParseFileRequest(cleanup.Method, cleanup.Params)
					if err != nil || cleanup.Method != "files.preview.close" || params.OwnerID != "download:fixture" || params.ResourceID != resourceID {
						t.Fatalf("canceled download left an open grant: %+v, %v", cleanup, err)
					}
					if err := encoder.Encode(contracts.Response{Kind: "response", ID: cleanup.ID, OK: true}); err != nil {
						t.Fatal(err)
					}
				}

				other := make(chan error, 1)
				go func() { other <- client.Request(t.Context(), "project.list", struct{}{}, nil) }()
				var request contracts.Request
				if err := decoder.Decode(&request); err != nil || request.Method != "project.list" {
					t.Fatalf("unrelated request lost its shared connection: %+v, %v", request, err)
				}
				if err := encoder.Encode(contracts.Response{Kind: "response", ID: request.ID, OK: true}); err != nil {
					t.Fatal(err)
				}
				if err := <-other; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestDownloadFrameHasIndependentTransportDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests, input := io.Pipe()
		defer requests.Close()
		client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
		client.writeGate <- struct{}{}
		defer client.fail(io.EOF)

		result := make(chan error, 1)
		go func() {
			result <- client.RequestWithIndependentWrite(t.Context(), contracts.FilePreviewReadMethod, struct{}{}, nil)
		}()
		if _, err := io.ReadFull(requests, make([]byte, 8)); err != nil {
			t.Fatal(err)
		}
		// Stop reading mid-frame. The transport must fail even without caller cancellation.
		if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a stalled download write returned %v", err)
		}
		select {
		case <-client.stopped:
		default:
			t.Fatal("transport with a truncated frame was left reusable")
		}
	})
}

func TestRuntimeEventChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-event-child" {
		return
	}
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request contracts.Request
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		if request.Method == "fixture.emit" {
			for _, sequence := range []uint64{0, 0, 1, 0} {
				_ = encoder.Encode(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "child", Sequence: sequence, Event: contracts.RuntimeEvent{Type: "sidebar.changed"}})
			}
			_ = encoder.Encode(map[string]any{"kind": "event", "runtimeInstanceId": "child", "sequence": 99, "event": map[string]string{"type": "invalid"}})
			_ = encoder.Encode(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "child", Sequence: 2, Event: contracts.RuntimeEvent{Type: "sidebar.changed"}})
		}
		result := json.RawMessage(`{"projectOrder":["p"],"pins":[{"target":{"kind":"project","id":"w"}}]}`)
		if request.Method == "fixture.invalid" {
			result = json.RawMessage(`{"projectOrder":[],"pins":[{"target":{"kind":"worktree","id":"w"}}]}`)
		}
		_ = encoder.Encode(contracts.Response{Kind: "response", ID: request.ID, OK: true, Result: result})
	}
}

// Event-triggered reads must not block response intake; stale or invalid events
// must not suppress a later valid invalidation, and malformed results must leave
// the consumer's last accepted preferences intact.
func TestRuntimeEventsCanRefreshAcrossProcessBoundary(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestRuntimeEventChild$", "--", "runtime-event-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	received := make(chan uint64, 8)
	failures := make(chan error, 8)
	unsubscribe := client.Subscribe(func(event contracts.RuntimeEventEnvelope) {
		value, err := client.GetSidebarState(ctx)
		if err != nil {
			failures <- err
			return
		}
		if len(value.Pins) != 1 || value.Pins[0].Target.ID != "w" {
			failures <- errors.New("refresh lost committed pin")
			return
		}
		received <- event.Sequence
	})
	if err := client.Request(ctx, "fixture.emit", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []uint64{0, 1, 2} {
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("event order %d, want %d", got, want)
			}
		case err := <-failures:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal("event refresh deadlocked")
		}
	}
	unsubscribe()
	original := contracts.SidebarState{ProjectOrder: []string{"keep"}, Pins: []contracts.SidebarPin{}}
	if err := client.Request(ctx, "fixture.invalid", struct{}{}, &original); err == nil {
		t.Fatal("malformed state accepted")
	}
	if len(original.ProjectOrder) != 1 || original.ProjectOrder[0] != "keep" {
		t.Fatal("failed response destroyed accepted preferences")
	}
	// A response after malformed data proves only that request failed, not the
	// transport or unrelated pending requests.
	if _, err := client.GetSidebarState(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case extra := <-received:
		t.Fatalf("duplicate invalidation: %d", extra)
	case err := <-failures:
		t.Fatal(err)
	default:
	}
}

func TestRuntimeSidebarChild(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-2] != "runtime-sidebar-child" {
		return
	}
	storage, err := hearthruntime.OpenSQLiteStorage(os.Args[len(os.Args)-1])
	if err != nil {
		os.Exit(2)
	}
	bus, _ := hearthruntime.NewRuntimeEventBus("sqlite-runtime")
	service := hearthruntime.NewSidebarService(storage, bus)
	err = hearthruntime.ServeContextWithEvents(context.Background(), os.Stdin, os.Stdout, bus, func(_ context.Context, request contracts.Request) (any, error) {
		if request.Method == "project.list" {
			return hearthruntime.HandleProjectList(storage, request)
		}
		return service.Handle(request)
	})
	bus.Close()
	closeErr := storage.Close()
	if err != nil || closeErr != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// A real SQLite-backed child must deliver mutation invalidation and its readable
// authoritative snapshot over the same connection used by the native Sidebar.
func TestSidebarAPIUsesRuntimeEventTransport(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestRuntimeSidebarChild$", "--", "runtime-sidebar-child", filepath.Join(t.TempDir(), "runtime.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	completed := make(chan error, 1)
	projects, err := client.ListProjects(ctx)
	if err != nil || projects == nil || len(projects) != 0 {
		t.Fatal("typed project list failed", projects, err)
	}
	if err := client.Request(ctx, "project.list", nil, nil); err == nil {
		t.Fatal("null project-list input accepted")
	}
	dispose := client.OnSidebarChanged(func() {
		state, err := client.GetSidebarState(ctx)
		if err == nil && (len(state.Pins) != 0 || len(state.ProjectOrder) != 0) {
			err = errors.New("unexpected preferences")
		}
		completed <- err
	})
	defer dispose()
	// Unpin after deletion is deliberately idempotent in the original storage.
	state, err := client.PinSidebarItem(ctx, contracts.SidebarPinInput{Target: contracts.SidebarTarget{Kind: "project", ID: "already-deleted"}, Pinned: false})
	if err != nil || len(state.Pins) != 0 {
		t.Fatal("idempotent unpin failed", err)
	}
	select {
	case err := <-completed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no post-commit invalidation")
	}
}

// UI subscriptions belong to the application, not a disposable child. Recovery
// must route waiting reads and restart refresh to the new ready child, while late
// exits and invalidations from the old child cannot replace that ownership.
func TestRuntimeConnectionRebindsSidebarWithoutReplayingRequests(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Client {
		t.Helper()
		client, err := Start(executable, "-test.run=^TestRuntimeEventChild$", "--", "runtime-event-child")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		return client
	}
	first, second := start(), start()
	owner := NewConnection()
	defer owner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The binding accepts only a supervisor-confirmed ready client. Here an actual
	// request verifies each fixture is serving before simulating that notification.
	if _, err := first.GetSidebarState(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := second.GetSidebarState(ctx); err != nil {
		t.Fatal(err)
	}
	restarts := make(chan *Client, 4)
	disposeRestart := owner.OnRuntimeRestart(func() {
		client, err := owner.Require(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		restarts <- client
	})
	defer disposeRestart()
	changes := make(chan struct{}, 8)
	disposeSidebar := owner.OnSidebarChanged(func() { changes <- struct{}{} })
	if err := owner.Ready(first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarts:
		t.Fatal("initial readiness reported as recovery")
	default:
	}
	owner.Disconnect(first)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := owner.Require(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled waiter affected recovery", err)
	}
	waiting := make(chan *Client, 1)
	go func() {
		client, err := owner.Require(ctx)
		if err != nil {
			t.Error(err)
		}
		waiting <- client
	}()
	if err := owner.Ready(second); err != nil {
		t.Fatal(err)
	}
	select {
	case client := <-waiting:
		if client != second {
			t.Fatal("waiter returned stale client")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case client := <-restarts:
		if client != second {
			t.Fatal("restart callback saw stale client")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	owner.Disconnect(first)
	if client, err := owner.Require(ctx); err != nil || client != second {
		t.Fatal("old exit cleared replacement", err)
	}
	firstDrained, secondDrained := make(chan struct{}, 1), make(chan struct{}, 1)
	first.Subscribe(func(e contracts.RuntimeEventEnvelope) {
		if e.Sequence == 2 {
			firstDrained <- struct{}{}
		}
	})
	second.Subscribe(func(e contracts.RuntimeEventEnvelope) {
		if e.Sequence == 2 {
			secondDrained <- struct{}{}
		}
	})
	if err := first.Request(ctx, "fixture.emit", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := second.Request(ctx, "fixture.emit", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case <-changes:
		case <-ctx.Done():
			t.Fatal("replacement subscription not rebound")
		}
	}
	for _, drained := range []chan struct{}{firstDrained, secondDrained} {
		select {
		case <-drained:
		case <-ctx.Done():
			t.Fatal("event dispatcher did not drain")
		}
	}
	select {
	case <-changes:
		t.Fatal("old child forwarded a stale invalidation")
	default:
	}
	disposeSidebar()
	first.Close()
	if client, err := owner.Require(ctx); err != nil || client != second {
		t.Fatal("late child shutdown invalidated replacement", err)
	}
	owner.Close()
	if _, err := owner.Require(ctx); err == nil {
		t.Fatal("closed owner admitted work")
	}
	// The connection owner must not bypass Main's dirty-draft shutdown decision.
	if _, err := second.GetSidebarState(ctx); err != nil {
		t.Fatal("binding cleanup terminated Runtime", err)
	}
}

func TestRuntimePowerAgentChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "power-agent-child" {
		return
	}
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	sequence := uint64(0)
	live := false
	threadSequence := int64(0)
	activity := "idle"
	fail := false
	summary := func() contracts.WorktreeAgentSummary {
		return contracts.WorktreeAgentSummary{Kind: "chat", WorktreeID: "worktree", ThreadID: "thread", Title: "Owned Agent", ExecutionLive: &live, Activity: activity, CreatedAt: "2026-11-10T00:00:00Z", UpdatedAt: "2026-11-10T00:00:00Z", SortAt: "2026-11-10T00:00:00Z", Sequence: &threadSequence}
	}
	for {
		var request contracts.Request
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		var result any = struct{}{}
		switch request.Method {
		case "worktreeSession.agentSnapshot":
			if fail {
				_ = encoder.Encode(contracts.Response{Kind: "response", ID: request.ID, OK: false, Error: &contracts.RuntimeError{Code: "FIXTURE_UNAVAILABLE", Message: "snapshot unavailable"}})
				continue
			}
			result = contracts.AgentNavigationSnapshot{RuntimeInstanceID: "power-child", Sequence: sequence, Items: []contracts.WorktreeAgentSummary{summary()}}
		case "fixture.start", "fixture.wait", "fixture.gap", "fixture.recover":
			sequence++
			threadSequence++
			switch request.Method {
			case "fixture.start":
				live = true
				activity = "connecting"
			case "fixture.wait":
				activity = "waiting-permission"
			case "fixture.gap":
				sequence++
				live = false
				activity = "working"
			case "fixture.recover":
				fail = false
				live = true
				activity = "working"
			}
			item := summary()
			active := true
			_ = encoder.Encode(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "power-child", Sequence: sequence, Event: contracts.RuntimeEvent{Type: "agent.navigation.changed", AgentNavigation: &contracts.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: fmt.Sprint(sequence), CreatedAt: "2026-11-10T00:00:00Z", Changes: []contracts.AgentNavigationChange{{Operation: "upsert", Summary: &item, Active: &active}}}}})
		case "fixture.fail":
			fail = true
		}
		raw, _ := json.Marshal(result)
		_ = encoder.Encode(contracts.Response{Kind: "response", ID: request.ID, OK: true, Result: raw})
	}
}

// Device inhibition follows the owning Runtime across event gaps and failed
// snapshot reads. A persisted working flag without executionLive never owns it.
func TestPowerObserverReconcilesActivityGapsAndFailedSnapshots(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestRuntimePowerAgentChild$", "--", "power-agent-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	type update struct {
		count  int
		failed bool
	}
	updates := make(chan update, 64)
	refresh, stop := client.ObservePowerAgents(func(count int, failed bool) { updates <- update{count, failed} })
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	await := func(count int, failed bool) {
		t.Helper()
		for {
			select {
			case got := <-updates:
				if got == (update{count, failed}) {
					return
				}
			case <-ctx.Done():
				t.Fatalf("power ownership did not become count=%d failed=%t", count, failed)
			}
		}
	}
	request := func(method string) {
		t.Helper()
		if err := client.Request(ctx, method, struct{}{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	await(0, false)
	request("fixture.start")
	await(1, false)
	request("fixture.wait")
	await(0, false)
	request("fixture.gap")
	await(0, false)
	request("fixture.fail")
	refresh()
	await(0, true)
	request("fixture.recover")
	refresh()
	await(1, false)
	stop()
	await(0, false)
}

// Even with all execution slots occupied, cancelling a queued cell must prevent
// its code from starting. Exercise the desktop-to-Runtime cancellation frame.
func TestNotebookRPCAbandonsQueuedExecution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests, input := io.Pipe()
		output, responses := io.Pipe()
		defer func() { _ = input.Close(); _ = responses.Close() }()
		client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
		client.writeGate <- struct{}{}
		defer client.fail(io.EOF)
		go func() { _ = client.read(output) }()
		release := make(chan struct{})
		started := make(chan struct{}, 32)
		ran := make(chan struct{}, 1)
		done := make(chan error, 1)
		go func() {
			done <- hearthruntime.ServeContext(t.Context(), requests, responses, func(ctx context.Context, r contracts.Request) (any, error) {
				if r.Method == contracts.FileRunNotebookCell {
					ran <- struct{}{}
					return nil, nil
				}
				started <- struct{}{}
				<-release
				return nil, nil
			})
		}()
		for range 32 {
			go func() { _ = client.Request(t.Context(), "block", nil, nil) }()
			<-started
		}
		ctx, cancel := context.WithCancel(t.Context())
		reply, err := client.beginRequest(ctx, contracts.FileRunNotebookCell, nil)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		cancel()
		if err := reply(nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		synctest.Wait()
		close(release)
		_ = input.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		select {
		case <-ran:
			t.Fatal("cancelled queued cell ran")
		default:
		}
	})
}
