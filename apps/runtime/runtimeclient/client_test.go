package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	hearthruntime "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	"github.com/JonZhang3/hearth/internal/contracts"
)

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

// runtimeFixtureArg makes the re-executed test binary serve one fake Runtime
// instead of running tests. Each fixture returns its process exit code.
const runtimeFixtureArg = "hearth-runtime-fixture"

var runtimeFixtures = map[string]func(args []string) int{
	"directory":          directoryRuntimeFixture,
	"sidebar-events":     sidebarEventRuntimeFixture,
	"power-agents":       powerAgentRuntimeFixture,
	"provider-settings":  providerSettingsRuntimeFixture,
	"provider-host":      providerHostRuntimeFixture,
	"durable-account":    durableAccountRuntimeFixture,
	"ssh-authentication": sshAuthenticationRuntimeFixture,
	"ssh-connections":    sshConnectionRuntimeFixture,
	"owned-sleeper":      ownedSleeperFixture,
}

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == runtimeFixtureArg {
		if fixture, ok := runtimeFixtures[os.Args[2]]; ok {
			os.Exit(fixture(os.Args[3:]))
		}
		_, _ = fmt.Fprintln(os.Stderr, "unknown runtime fixture", os.Args[2])
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func runtimeFixtureCommand(mode string, args ...string) *exec.Cmd {
	return exec.Command(os.Args[0], append([]string{runtimeFixtureArg, mode}, args...)...)
}

func startRuntimeFixture(mode string, args ...string) (*Client, error) {
	cmd := runtimeFixtureCommand(mode, args...)
	leaveTerminal(cmd)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Wait closes the pipe of StdoutPipe, possibly before all of it is read.
	output, childOutput, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = childOutput
	process, err := startProcess(cmd)
	_ = childOutput.Close()
	if err != nil {
		_ = output.Close()
		return nil, err
	}
	client := newClient(input, output, process)
	client.requestStop = input.Close
	return client, nil
}

func requireRuntimeFixture(t *testing.T, mode string, args ...string) *Client {
	t.Helper()
	client, err := startRuntimeFixture(mode, args...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

// serveRuntimeFixture serves handler over stdio, publishing the events of bus when
// the fixture has some.
func serveRuntimeFixture(bus *hearthruntime.RuntimeEventBus, handler func(context.Context, contracts.Request) (any, error)) int {
	if bus == nil {
		bus, _ = hearthruntime.NewRuntimeEventBus("fixture")
		defer bus.Close()
	}
	if err := hearthruntime.ServeContextWithEvents(context.Background(), os.Stdin, os.Stdout, bus, handler); err != nil {
		return 2
	}
	return 0
}

// serveRawFrames lets a fixture write event frames before each response,
// including sequences and payloads a real event bus would never emit.
func serveRawFrames(handle func(request contracts.Request, emit func(any)) (any, error)) int {
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request contracts.Request
		if decoder.Decode(&request) != nil {
			return 0
		}
		result, err := handle(request, func(frame any) { _ = encoder.Encode(frame) })
		response := contracts.Response{Kind: "response", ID: request.ID, OK: err == nil}
		var failure *contracts.RuntimeError
		if errors.As(err, &failure) {
			response.Error = failure
		} else if err != nil {
			response.Error = &contracts.RuntimeError{Code: "FIXTURE_FAILED", Message: err.Error()}
		} else {
			response.Result, _ = json.Marshal(result)
		}
		_ = encoder.Encode(response)
	}
}

func directoryRuntimeFixture([]string) int {
	return serveRuntimeFixture(nil, func(_ context.Context, request contracts.Request) (any, error) {
		var input struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		path, err := filepath.EvalSymlinks(input.Path)
		return struct {
			Path string `json:"path"`
		}{path}, err
	})
}

// Concurrent views must receive their own directory results, and the desktop
// must reap its runtime instead of leaving a child behind after shutdown.
func TestRuntimeRequestOwnershipAndShutdown(t *testing.T) {
	c := requireRuntimeFixture(t, "directory")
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

func sidebarEventRuntimeFixture([]string) int {
	return serveRawFrames(func(request contracts.Request, emit func(any)) (any, error) {
		if request.Method == "fixture.emit" {
			for _, sequence := range []uint64{0, 0, 1, 0} {
				emit(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "child", Sequence: sequence, Event: contracts.RuntimeEvent{Type: "sidebar.changed"}})
			}
			emit(map[string]any{"kind": "event", "runtimeInstanceId": "child", "sequence": 99, "event": map[string]string{"type": "invalid"}})
			emit(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "child", Sequence: 2, Event: contracts.RuntimeEvent{Type: "sidebar.changed"}})
		}
		if request.Method == "fixture.invalid" {
			return json.RawMessage(`{"projectOrder":[],"pins":[{"target":{"kind":"worktree","id":"w"}}]}`), nil
		}
		return json.RawMessage(`{"projectOrder":["p"],"pins":[{"target":{"kind":"project","id":"w"}}]}`), nil
	})
}

// Restart notices belong to the application, not a disposable child. Recovery
// must route waiting reads and restart refresh to the new ready child, while late
// exits from the old child cannot replace that ownership.
func TestRuntimeConnectionMovesToReplacementWithoutReplayingRequests(t *testing.T) {
	first, second := requireRuntimeFixture(t, "sidebar-events"), requireRuntimeFixture(t, "sidebar-events")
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
	// Repeated, older and malformed event frames must not reach subscribers.
	delivered := make(chan uint64, 8)
	second.Subscribe(func(e contracts.RuntimeEventEnvelope) { delivered <- e.Sequence })
	if err := second.Request(ctx, "fixture.emit", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	for want := range uint64(3) {
		select {
		case got := <-delivered:
			if got != want {
				t.Fatalf("event %d delivered in place of %d", got, want)
			}
		case <-ctx.Done():
			t.Fatal("event dispatcher did not drain")
		}
	}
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

func powerAgentRuntimeFixture([]string) int {
	sequence := uint64(0)
	live := false
	threadSequence := int64(0)
	activity := "idle"
	fail := false
	summary := func() contracts.ChatSummary {
		return contracts.ChatSummary{Kind: "chat", WorktreeID: "worktree", ThreadID: "thread", Title: "Owned Agent", ExecutionLive: &live, Activity: activity, CreatedAt: "2026-11-10T00:00:00Z", UpdatedAt: "2026-11-10T00:00:00Z", SortAt: "2026-11-10T00:00:00Z", Sequence: &threadSequence}
	}
	return serveRawFrames(func(request contracts.Request, emit func(any)) (any, error) {
		switch request.Method {
		case "chatNavigation.getSnapshot":
			if fail {
				return nil, &contracts.RuntimeError{Code: "FIXTURE_UNAVAILABLE", Message: "snapshot unavailable"}
			}
			return contracts.ChatNavigationSnapshot{RuntimeInstanceID: "power-child", Sequence: sequence, Items: []contracts.ChatSummary{summary()}}, nil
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
			emit(contracts.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: "power-child", Sequence: sequence, Event: contracts.RuntimeEvent{Type: "chat.navigation.changed", ChatNavigation: &contracts.ChatNavigationEvent{Type: "chat.navigation.changed", EventID: fmt.Sprint(sequence), CreatedAt: "2026-11-10T00:00:00Z", Changes: []contracts.ChatNavigationChange{{Operation: "upsert", Summary: &item, Active: &active}}}}})
		case "fixture.fail":
			fail = true
		}
		return struct{}{}, nil
	})
}

// Device inhibition follows the owning Runtime across event gaps and failed
// snapshot reads. A persisted working flag without executionLive never owns it.
func TestPowerObserverReconcilesActivityGapsAndFailedSnapshots(t *testing.T) {
	client := requireRuntimeFixture(t, "power-agents")
	type update struct {
		count  int
		failed bool
	}
	updates := make(chan update, 64)
	refresh, stop := client.ObserveLiveChats(func(chats []contracts.ChatSummary, failed bool) { updates <- update{WorkingChats(chats), failed} })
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
		bus, err := hearthruntime.NewRuntimeEventBus("fixture")
		if err != nil {
			t.Fatal(err)
		}
		defer bus.Close()
		ran := make(chan struct{}, 1)
		done := make(chan error, 1)
		go func() {
			done <- hearthruntime.ServeContextWithEvents(t.Context(), requests, responses, bus, func(ctx context.Context, r contracts.Request) (any, error) {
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

// Canceling a file transfer must end it in the Runtime: the files would appear
// at their destination all the same.
func TestCanceledFileTransferEnds(t *testing.T) {
	for _, method := range []string{contracts.FileTransferDownloadMethod, contracts.FileTransferUploadMethod} {
		synctest.Test(t, func(t *testing.T) {
			requests, input := io.Pipe()
			output, responses := io.Pipe()
			defer func() { _ = input.Close(); _ = responses.Close() }()
			client := &Client{input: input, pending: make(map[string]chan reply), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
			client.writeGate <- struct{}{}
			defer client.fail(io.EOF)
			go func() { _ = client.read(output) }()
			bus, err := hearthruntime.NewRuntimeEventBus("fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer bus.Close()
			started, ended, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			go func() {
				done <- hearthruntime.ServeContextWithEvents(t.Context(), requests, responses, bus, func(ctx context.Context, _ contracts.Request) (any, error) {
					close(started)
					<-ctx.Done()
					close(ended)
					return nil, ctx.Err()
				})
			}()
			ctx, cancel := context.WithCancel(t.Context())
			go func() { _ = client.RequestWithIndependentWrite(ctx, method, nil, nil) }()
			<-started
			cancel()
			synctest.Wait()
			select {
			case <-ended:
			default:
				t.Fatalf("%s went on after it was canceled", method)
			}
			_ = input.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
