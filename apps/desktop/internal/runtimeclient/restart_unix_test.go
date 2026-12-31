//go:build darwin || linux

package runtimeclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	hearthruntime "github.com/JonZhang3/hearth/apps/desktop/internal/runtime"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/ownership"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func init() {
	runtimeFixtures["managed"] = managedRuntimeFixture
	runtimeFixtures["interrupted-desktop"] = interruptedDesktopFixture
	runtimeFixtures["program-owner"] = programOwnerFixture
	runtimeFixtures["owned-tree-root"] = ownedTreeRootFixture
	runtimeFixtures["owned-tree-middle"] = ownedTreeMiddleFixture
}

// This is a protocol fixture with real storage and process ownership, not an
// application entry. No Terminal, Provider or UI subsystem is represented here.
func managedRuntimeFixture(args []string) int {
	root := args[0]
	if _, err := os.Stat(filepath.Join(root, "storage-unavailable")); err == nil {
		return c.RuntimeExitStorageUnavailable
	}
	gate := filepath.Join(root, "startup-gate")
	if _, err := os.Stat(gate); err == nil {
		if err := os.WriteFile(filepath.Join(root, "startup-pid"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			return 8
		}
		for err == nil {
			time.Sleep(10 * time.Millisecond)
			_, err = os.Stat(gate)
		}
	}
	lock, err := ownership.Acquire(root)
	if err != nil {
		return 2
	}
	storage, err := hearthruntime.OpenSQLiteStorage(filepath.Join(root, "hearth.sqlite3"))
	if err != nil {
		return 3
	}
	sessions, err := hearthruntime.NewChatViewStore(storage, func(error) { os.Exit(4) })
	if err != nil {
		return 5
	}
	// Model the original fixture's Main-owned signal boundary without changing
	// signal handling of the parent test process.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	sessionAPI := hearthruntime.NewSessionService(sessions, &hearthruntime.RetiredTerminalTabs{})
	var hostPower c.ProviderHostPowerState
	var powerMu sync.Mutex
	bus, err := hearthruntime.NewRuntimeEventBus("fixture")
	if err != nil {
		return 6
	}
	defer bus.Close()
	err = hearthruntime.ServeContextWithEvents(ctx, os.Stdin, os.Stdout, bus, func(_ context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "provider.hostPower.update":
			power, err := c.ParseProviderHostPowerState(request.Params)
			if err != nil {
				return nil, err
			}
			powerMu.Lock()
			hostPower = *power
			powerMu.Unlock()
			return nil, nil
		case "fixture.host-power":
			powerMu.Lock()
			power := hostPower
			powerMu.Unlock()
			return power, nil
		case "fixture.ready":
			return strconv.Itoa(os.Getpid()), nil
		case "runtime.ready":
			return RestartResult{RuntimeInstanceID: strconv.Itoa(os.Getpid())}, nil
		case "runtime.restartCheck":
			if _, err := os.Stat(filepath.Join(root, "terminal-pending")); err == nil {
				return nil, &c.RuntimeError{Code: "TERMINAL_RESTART_BLOCKED", Message: "Terminal termination is still pending."}
			}
			return nil, nil
		case "project.list":
			return storage.ListProjects()
		case "fixture.exit-after-write":
			if err := os.WriteFile(filepath.Join(root, "accepted-once"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
				return nil, err
			}
			os.Exit(0)
			return nil, errors.New("fixture did not exit")
		case "runtime.flush":
			if _, err := os.Stat(filepath.Join(root, "fail-flush")); err == nil {
				return nil, errors.New("injected Runtime persistence failure")
			}
			return nil, sessions.Flush()
		default:
			return sessionAPI.Handle(request)
		}
	})
	stop()
	signal.Stop(interrupt)
	if err != nil && !errors.Is(err, context.Canceled) {
		return 6
	}
	if sessions.Close() != nil || storage.Close() != nil || lock.Close() != nil {
		return 7
	}
	return 0
}

// interruptedDesktopFixture leads a process group, like a desktop started from
// a shell, and gets the Ctrl-C that the terminal sends to the whole group.
func interruptedDesktopFixture([]string) int {
	hearthruntime.SurviveSignals(os.Interrupt)
	client, err := startRuntimeFixture("program-owner")
	if err != nil {
		return 3
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Request(ctx, "fixture.start", struct{}{}, nil); err != nil {
		return 4
	}
	if err := syscall.Kill(0, syscall.SIGINT); err != nil {
		return 5
	}
	if err := client.Request(ctx, "fixture.running", struct{}{}, nil); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 6
	}
	return 0
}

func programOwnerFixture([]string) int {
	hearthruntime.SurviveSignals(os.Interrupt)
	program, ended := exec.Command("/bin/sleep", "60"), make(chan error, 1)
	defer func() {
		if program.Process != nil {
			_ = program.Process.Kill()
		}
	}()
	return serveRuntimeFixture(nil, func(_ context.Context, request c.Request) (any, error) {
		if request.Method == "fixture.start" {
			if err := program.Start(); err != nil {
				return nil, err
			}
			go func() { ended <- program.Wait() }()
			return nil, nil
		}
		select {
		case err := <-ended:
			return nil, fmt.Errorf("the Runtime's program ended: %v", err)
		case <-time.After(300 * time.Millisecond):
			return nil, nil
		}
	})
}

// Ctrl-C in the terminal Hearth was started from must not cut off the work of
// the Runtime, such as an installer: the Runtime ends it in its own order.
func TestInterruptingTheDesktopLeavesTheRuntimesProgramsToIt(t *testing.T) {
	t.Parallel()
	desktop := runtimeFixtureCommand("interrupted-desktop")
	desktop.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if output, err := desktop.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestSupervisedResourceRestartReplacesOnlyItsOwnedRuntime(t *testing.T) {
	unrelated, err := startRuntimeFixture("managed", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer unrelated.Close()
	root := t.TempDir()
	client, err := startSupervisedClient(func() (*Client, error) { return startRuntimeFixture("managed", root) }, fastSupervisorTiming)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	notified := make(chan struct{}, 1)
	defer client.OnRuntimeRecovered(func() { notified <- struct{}{} })()
	var before RestartResult
	if err := client.Request(ctx, "runtime.ready", struct{}{}, &before); err != nil {
		t.Fatal(err)
	}
	application, err := client.GetApplicationSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	application.CurrentView = "standalone-chat"
	if _, err = client.UpdateApplicationSession(ctx, application); err != nil {
		t.Fatal(err)
	}
	failure := filepath.Join(root, "fail-flush")
	if err := os.WriteFile(failure, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RestartRuntime(ctx, nil); err == nil {
		t.Fatal("a failed Runtime flush was reported as a successful restart")
	}
	var stillRunning RestartResult
	if err := client.Request(ctx, "runtime.ready", struct{}{}, &stillRunning); err != nil || stillRunning != before {
		t.Fatalf("a failed flush stopped the original Runtime: old=%+v current=%+v err=%v", before, stillRunning, err)
	}
	if err := os.Remove(failure); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(root, "terminal-pending")
	if err := os.WriteFile(pending, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var blocked *c.RuntimeError
	if _, err := client.RestartRuntime(ctx, nil); !errors.As(err, &blocked) || blocked.Code != "TERMINAL_RESTART_BLOCKED" {
		t.Fatalf("restart did not reject the pending terminal: %v", err)
	}
	if err := client.Request(ctx, "runtime.ready", struct{}{}, &stillRunning); err != nil || stillRunning != before {
		t.Fatalf("a pending terminal lost its Runtime: old=%+v current=%+v err=%v", before, stillRunning, err)
	}
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	after, err := client.RestartRuntime(ctx, nil)
	if err != nil || after.RuntimeInstanceID == before.RuntimeInstanceID || after.RuntimeInstanceID == "" {
		t.Fatalf("restart left the old Runtime running: %+v, %v", after, err)
	}
	select {
	case <-notified:
	case <-ctx.Done():
		t.Fatal("desktop recovery subscriptions were not notified")
	}
	if state, err := client.GetApplicationSession(ctx); err != nil || state.CurrentView != "standalone-chat" {
		t.Fatalf("replacement lost unflushed navigation: %+v, %v", state, err)
	}
	if err := unrelated.Request(ctx, "runtime.ready", struct{}{}, &before); err != nil {
		t.Fatalf("restart disturbed another Runtime: %v", err)
	}
}

// A crash after accepting a mutation must not dispatch that mutation to the
// next child. The same desktop client still needs to read the durable state.
func TestSupervisedRuntimeRecoversNavigationWithoutReplayingMutation(t *testing.T) {
	root := t.TempDir()
	client, err := startSupervisedClient(func() (*Client, error) {
		return startRuntimeFixture("managed", root)
	}, fastSupervisorTiming)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	recovered := make(chan struct{}, 1)
	defer client.OnRuntimeRecovered(func() { recovered <- struct{}{} })()
	var oldPID string
	if err := client.Request(ctx, "fixture.ready", struct{}{}, &oldPID); err != nil {
		t.Fatal(err)
	}
	application, err := client.GetApplicationSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	application.CurrentView = "standalone-chat"
	if _, err := client.UpdateApplicationSession(ctx, application); err != nil {
		t.Fatal(err)
	}
	if err := client.Request(ctx, "runtime.flush", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	power := c.ProviderHostPowerState{Locked: true, LowPower: true, ThermalState: "fair"}
	if err := client.UpdateProviderHostPower(ctx, power); err != nil {
		t.Fatal(err)
	}
	if err := client.Request(ctx, "fixture.exit-after-write", struct{}{}, nil); err == nil {
		t.Fatal("an unacknowledged mutation was reported successful")
	}
	select {
	case <-recovered:
	case <-ctx.Done():
		t.Fatal("replacement was never ready")
	}
	var newPID string
	if err := client.Request(ctx, "fixture.ready", struct{}{}, &newPID); err != nil || newPID == oldPID {
		t.Fatal("request did not reach the replacement", newPID, err)
	}
	restored, err := client.GetApplicationSession(ctx)
	if err != nil || restored.CurrentView != "standalone-chat" {
		t.Fatal("replacement lost committed navigation", restored, err)
	}
	if recorded, err := os.ReadFile(filepath.Join(root, "accepted-once")); err != nil || string(recorded) != oldPID {
		t.Fatal("mutation was replayed by the replacement", string(recorded), err)
	}
	var restoredPower c.ProviderHostPowerState
	if err := client.Request(ctx, "fixture.host-power", struct{}{}, &restoredPower); err != nil || restoredPower != power {
		t.Fatal("replacement did not restore the current host power constraints", restoredPower, err)
	}
}

// A slow startup may take longer than an ordinary RPC wait without losing the
// process or requiring a second start.
func TestSupervisedRuntimeWaitsForSlowStartup(t *testing.T) {
	root := t.TempDir()
	gate := filepath.Join(root, "startup-gate")
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(gate) }()
	type result struct {
		client *Client
		err    error
	}
	// Hold the child past the 2s request frame deadline but inside its
	// readiness budget: only the readiness timeout may end the wait. The rest of
	// the budget is for creating the database, about 1s under the race detector.
	timing := supervisorTiming{readiness: 10 * time.Second, firstRetry: time.Second, maxRetry: 30 * time.Second}
	hold := 3 * time.Second
	started := make(chan result)
	testDone := make(chan struct{})
	defer close(testDone)
	go func() {
		client, err := startSupervisedClient(func() (*Client, error) {
			return startRuntimeFixture("managed", root)
		}, timing)
		select {
		case started <- result{client, err}:
		case <-testDone:
			if client != nil {
				client.Close()
			}
		}
	}()
	pidPath := filepath.Join(root, "startup-pid")
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	var pid []byte
	for len(pid) == 0 {
		pid, _ = os.ReadFile(pidPath)
		select {
		case run := <-started:
			if run.client != nil {
				run.client.Close()
			}
			t.Fatalf("startup returned before the fixture could respond: %v", run.err)
		case <-ctx.Done():
			t.Fatal("Runtime did not reach the startup gate")
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case run := <-started:
		if run.client != nil {
			run.client.Close()
		}
		t.Fatalf("supervisor stopped waiting for a healthy child: %v", run.err)
	case <-time.After(hold):
	}
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	select {
	case run := <-started:
		if run.err != nil {
			t.Fatal(run.err)
		}
		defer run.client.Close()
		var ready RestartResult
		if err := run.client.Request(ctx, "runtime.ready", struct{}{}, &ready); err != nil || ready.RuntimeInstanceID != string(pid) {
			t.Fatalf("slow startup did not preserve the original child: %v, %v", ready, err)
		}
	case <-ctx.Done():
		t.Fatal("the original child did not become ready")
	}
}

// A child that never acknowledges readiness must be reaped, and the
// supervisor should still be able to start a usable replacement.
func TestSupervisedRuntimeReapsUnresponsiveReplacementAndRetries(t *testing.T) {
	root := t.TempDir()
	gate := filepath.Join(root, "startup-gate")
	children := make(chan *Client, 4)
	attempt := 0
	client, err := startSupervisedClient(func() (*Client, error) {
		attempt++
		switch attempt {
		case 2:
			if err := os.WriteFile(gate, nil, 0600); err != nil {
				return nil, err
			}
		case 3:
			if err := os.Remove(gate); err != nil {
				return nil, err
			}
		}
		child, err := startRuntimeFixture("managed", root)
		if err == nil && attempt <= 3 {
			children <- child
		}
		return child, err
	}, supervisorTiming{readiness: 2 * time.Second, firstRetry: 50 * time.Millisecond, maxRetry: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	defer func() { _ = os.Remove(gate) }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	old := <-children
	if err := old.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	replacement, err := client.supervisor.connection.requireReplacement(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	stalled, restarted := <-children, <-children
	if replacement != restarted || stalled == replacement {
		t.Fatal("supervisor published an unready process")
	}
	select {
	case <-stalled.done:
	default:
		t.Fatal("the stalled process was still running after recovery")
	}
}

// A failed replacement may report temporary storage failure, but repairing the
// directory must bring the same desktop client back without restarting it.
func TestSupervisedRuntimeRetriesTemporaryStorageFailure(t *testing.T) {
	root := t.TempDir()
	client, err := startSupervisedClient(func() (*Client, error) {
		return startRuntimeFixture("managed", root)
	}, fastSupervisorTiming)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	old, err := client.supervisor.connection.Require(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recovered := make(chan struct{}, 1)
	defer client.OnRuntimeRecovered(func() { recovered <- struct{}{} })()
	block := filepath.Join(root, "storage-unavailable")
	if err := os.WriteFile(block, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := old.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.supervisor.connection.requireReplacement(ctx, old); err == nil {
		t.Fatal("unavailable storage was reported ready")
	} else {
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != "STORAGE_UNAVAILABLE" || !failure.Retryable {
			t.Fatalf("temporary startup failure was lost: %v", err)
		}
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	select {
	case <-recovered:
	case <-ctx.Done():
		t.Fatal("desktop did not reconnect after repairing storage")
	}
	var ready RestartResult
	if err := client.Request(ctx, "runtime.ready", struct{}{}, &ready); err != nil || ready.RuntimeInstanceID == strconv.Itoa(old.cmd.Process.Pid) {
		t.Fatalf("the repaired child never accepted desktop requests: %v, %v", ready, err)
	}
}

// A replacement must acquire the same data-root lock only after the old process
// exits, and see navigation flushed before shutdown. SIGINT cannot tear down the
// old Runtime behind Main's unsaved-content confirmation boundary.
func TestManagedRestartRealProcessPreservesFlushedStorage(t *testing.T) {
	root := t.TempDir()
	start := func() (*Client, error) { return startRuntimeFixture("managed", root) }
	first, err := start()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var oldID string
	if err := first.Request(ctx, "fixture.ready", struct{}{}, &oldID); err != nil {
		t.Fatal(err)
	}
	if err := first.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	application, err := first.GetApplicationSession(ctx)
	if err != nil {
		t.Fatal("SIGINT ended Main-owned Runtime", err)
	}
	application.CurrentView = "standalone-chat"
	if _, err := first.UpdateApplicationSession(ctx, application); err != nil {
		t.Fatal(err)
	}
	captured, err := first.CaptureRestartChild()
	if err != nil {
		t.Fatal(err)
	}
	var force func(context.Context, func() bool) error
	var replacement *Client
	defer func() {
		if replacement != nil {
			replacement.Close()
		}
	}()
	result, err := RestartManagedRuntime(ctx, RestartOptions{
		Child: captured, Owns: func(child *RestartChild) bool { return child == captured }, Quitting: func() bool { return false },
		PrepareForceKill: func(ctx context.Context) error {
			var err error
			force, err = PrepareSystemRuntimeForceKill(ctx, captured.PID)
			return err
		},
		Flush: func(ctx context.Context) error { return first.Request(ctx, "runtime.flush", struct{}{}, nil) },
		ForceKill: func(ctx context.Context, pid int) error {
			t.Error("healthy shutdown required force")
			return force(ctx, func() bool { return pid == captured.PID })
		},
		Start: func() error {
			select {
			case <-captured.Exited:
			default:
				return errors.New("replacement started before reaping old Runtime")
			}
			var err error
			replacement, err = start()
			return err
		},
		Ready: func(ctx context.Context) (string, error) {
			var id string
			err := replacement.Request(ctx, "fixture.ready", struct{}{}, &id)
			return id, err
		},
	})
	if err != nil || result.RuntimeInstanceID == "" || result.RuntimeInstanceID == oldID {
		t.Fatal("replacement readiness failed", result, err)
	}
	restored, err := replacement.GetApplicationSession(ctx)
	if err != nil || restored == nil || restored.CurrentView != "standalone-chat" {
		t.Fatal("restart lost flushed navigation", restored, err)
	}
}

func ownedTreeMiddleFixture([]string) int {
	child := runtimeFixtureCommand("owned-sleeper")
	if child.Start() != nil {
		return 3
	}
	fmt.Println(child.Process.Pid)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func ownedTreeRootFixture([]string) int {
	middle := runtimeFixtureCommand("owned-tree-middle")
	control, err := middle.StdinPipe()
	if err != nil {
		return 4
	}
	output, err := middle.StdoutPipe()
	if err != nil || middle.Start() != nil {
		return 5
	}
	scanner := bufio.NewScanner(output)
	if !scanner.Scan() {
		return 6
	}
	fmt.Println(scanner.Text())
	commands := bufio.NewScanner(os.Stdin)
	if !commands.Scan() {
		return 7
	}
	_ = control.Close()
	if middle.Wait() != nil {
		return 8
	}
	fmt.Println("detached")
	for {
		time.Sleep(time.Hour)
	}
}

// A service captured before graceful shutdown may become reparented. The fresh
// sweep must still remove that exact service lifetime without touching any new
// process that later reuses its PID.
func TestSystemForceKillFindsRealReparentedDescendant(t *testing.T) {
	root := runtimeFixtureCommand("owned-tree-root")
	input, err := root.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := root.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	defer func() { _ = root.Process.Kill(); _ = root.Wait() }()
	lines := make(chan string, 2)
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	next := func() string {
		t.Helper()
		select {
		case value, ok := <-lines:
			if !ok {
				t.Fatal("tree fixture exited")
			}
			return value
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ""
		}
	}
	servicePID, err := strconv.Atoi(next())
	if err != nil {
		t.Fatal(err)
	}
	before, err := ReadProcessIdentities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var serviceIdentity ProcessIdentity
	for _, row := range before {
		if row.PID == servicePID {
			serviceIdentity = row
		}
	}
	if serviceIdentity.StartedAt == "" {
		t.Fatal("service not present before capture")
	}
	// Cleanup is also identity guarded, including failure paths after reparenting.
	defer func() {
		rows, err := ReadProcessIdentities(context.Background())
		if err != nil {
			return
		}
		for _, row := range rows {
			if row.PID == servicePID && row.StartedAt == serviceIdentity.StartedAt {
				process, err := os.FindProcess(servicePID)
				if err == nil {
					_ = process.Kill()
					_ = process.Release()
				}
			}
		}
	}()
	stop, err := PrepareSystemRuntimeForceKill(ctx, root.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(input, "detach"); err != nil {
		t.Fatal(err)
	}
	if next() != "detached" {
		t.Fatal("middle process did not exit")
	}
	after, err := ReadProcessIdentities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	detached := false
	for _, row := range after {
		if row.PID == servicePID && row.StartedAt == serviceIdentity.StartedAt && row.ParentPID != serviceIdentity.ParentPID {
			detached = true
		}
	}
	if !detached {
		t.Fatal("fixture did not actually reparent its service")
	}
	if err := stop(ctx, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := root.Wait(); err == nil {
		t.Fatal("root did not receive forced termination")
	}
	for {
		rows, err := ReadProcessIdentities(ctx)
		if err != nil {
			t.Fatal(err)
		}
		alive := false
		for _, row := range rows {
			if row.PID == servicePID && row.StartedAt == serviceIdentity.StartedAt {
				alive = true
			}
		}
		if !alive {
			break
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("reparented service survived force cleanup")
		}
	}
}

// fastSupervisorTiming keeps the production readiness budget but retries
// replacements quickly, so recovery tests do not wait on real backoff.
var fastSupervisorTiming = supervisorTiming{readiness: runtimeReadinessTimeout, firstRetry: 50 * time.Millisecond, maxRetry: 200 * time.Millisecond}
