package runtimeclient

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Starting a second Runtime before the first exits risks concurrent SQLite and
// Provider ownership. A failed flush leaves the current owner available for retry.
func TestManagedRestartWaitsForOwnedChildBeforeReplacement(t *testing.T) {
	exited := make(chan struct{})
	trace := []string{}
	saveError := errors.New("write failed")
	child := &RestartChild{PID: 42, Exited: exited, Stop: func() error { trace = append(trace, "stop"); close(exited); return nil }}
	options := RestartOptions{Child: child,
		PrepareForceKill: func(context.Context) error { trace = append(trace, "capture"); return nil },
		Flush:            func(context.Context) error { trace = append(trace, "flush"); return saveError },
		Owns:             func(c *RestartChild) bool { return c == child },
		ForceKill:        func(context.Context, int) error { t.Error("forced healthy exit"); return nil },
		Quitting:         func() bool { return false },
		Start: func() error {
			select {
			case <-exited:
			default:
				t.Fatal("overlapping Runtime owners")
			}
			trace = append(trace, "start")
			return nil
		},
		Ready: func(context.Context) (string, error) { trace = append(trace, "ready"); return "replacement", nil },
	}
	if _, err := RestartManagedRuntime(context.Background(), options); !errors.Is(err, saveError) {
		t.Fatalf("restart did not return the persistence failure: %v", err)
	}
	if !slices.Equal(trace, []string{"capture", "flush"}) {
		t.Fatalf("restart stopped the only owner of unflushed state: %v", trace)
	}
	trace, saveError = nil, nil
	busy := errors.New("provider maintenance in progress")
	options.BeforeStop = func() error { trace = append(trace, "check"); return busy }
	if _, err := RestartManagedRuntime(context.Background(), options); !errors.Is(err, busy) ||
		!slices.Equal(trace, []string{"capture", "flush", "check"}) {
		t.Fatalf("restart stopped the child despite the final maintenance check: %v, %v", trace, err)
	}
	trace = nil
	options.BeforeStop = nil
	result, err := RestartManagedRuntime(context.Background(), options)
	if err != nil || result.RuntimeInstanceID != "replacement" {
		t.Fatal(result, err)
	}
	if !slices.Equal(trace, []string{"capture", "flush", "stop", "start", "ready"}) {
		t.Fatal(trace)
	}
}

// Forced shutdown must target the captured, still-owned child; a failed force
// or unobserved exit must never authorize a replacement to open the same data.
func TestManagedRestartForceAndLostOwnership(t *testing.T) {
	for _, scenario := range []string{"forced", "force-failed", "still-alive", "ownership-lost"} {
		t.Run(scenario, func(t *testing.T) {
			exited := make(chan struct{})
			owned := true
			started, forced := false, false
			zero := time.Duration(0)
			child := &RestartChild{PID: 99, Exited: exited}
			child.Stop = func() error {
				if scenario == "ownership-lost" {
					owned = false
				}
				return nil
			}
			options := RestartOptions{Child: child, Flush: func(context.Context) error { return nil }, Owns: func(*RestartChild) bool { return owned },
				ForceKill: func(_ context.Context, pid int) error {
					forced = true
					if pid != 99 {
						t.Fatal("wrong child")
					}
					if scenario == "force-failed" {
						return errors.New("force failed")
					}
					if scenario == "forced" {
						close(exited)
					}
					return nil
				},
				Quitting: func() bool { return false }, Start: func() error { started = true; return nil }, Ready: func(context.Context) (string, error) { return "new", nil }, GracefulTimeout: &zero, ForceTimeout: &zero}
			_, err := RestartManagedRuntime(context.Background(), options)
			if scenario == "forced" {
				if err != nil || !started || !forced {
					t.Fatal("owned force did not complete", err)
				}
			} else {
				if err == nil || started {
					t.Fatal("replacement started without exit", err)
				}
			}
			if scenario == "ownership-lost" && forced {
				t.Fatal("killed a child no longer owned")
			}
		})
	}
}

// Application shutdown racing replacement readiness must not report restart as
// complete; parent cancellation must not launch a replacement either.
func TestManagedRestartShutdownAndCanceledFlush(t *testing.T) {
	for _, late := range []bool{false, true} {
		quitting := !late
		started := false
		options := RestartOptions{Quitting: func() bool { return quitting }, Start: func() error { started = true; return nil }, Ready: func(context.Context) (string, error) { quitting = true; return "new", nil }}
		_, err := RestartManagedRuntime(context.Background(), options)
		if err == nil || started != late {
			t.Fatal("shutdown reported a successful restart", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	options := RestartOptions{Child: &RestartChild{PID: 1, Exited: make(chan struct{}), Stop: func() error { t.Error("stop after cancellation"); return nil }},
		Flush: func(context.Context) error { cancel(); return nil }, Owns: func(*RestartChild) bool { return true }, ForceKill: func(context.Context, int) error { t.Error("force after cancellation"); return nil },
		Quitting: func() bool { return false }, Start: func() error { t.Error("start after cancellation"); return nil }, Ready: func(context.Context) (string, error) { return "", nil }}
	if _, err := RestartManagedRuntime(ctx, options); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// A hung flush cannot keep resource recovery pending forever. Its late result
// cannot trigger a second shutdown or replacement after the bounded attempt.
func TestManagedRestartBoundsHungFlush(t *testing.T) {
	exited, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() { close(release); <-finished }()
	child := &RestartChild{PID: 7, Exited: exited, Stop: func() error { close(exited); return nil }}
	options := RestartOptions{Child: child, Flush: func(context.Context) error { defer close(finished); <-release; return nil }, Owns: func(*RestartChild) bool { return true }, ForceKill: func(context.Context, int) error { return errors.New("unexpected force") }, Quitting: func() bool { return false }, Start: func() error { return nil }, Ready: func(context.Context) (string, error) { return "recovered", nil }}
	result, err := restartManagedRuntime(context.Background(), options, time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || result.RuntimeInstanceID != "" {
		t.Fatal(result, err)
	}
	select {
	case <-exited:
		t.Fatal("timed-out flush stopped a Runtime with unconfirmed persistence")
	default:
	}
	// The work is intentionally still pending; test cleanup releases it.
	select {
	case <-finished:
		t.Fatal("hung flush unexpectedly finished")
	default:
	}
}

// Two views requesting restart share one accepted lifecycle operation. A
// conflicting terminate request cannot destroy the resources being recovered,
// and canceling one view's wait must not cancel that shared recovery.
func TestResourceManagementCoalescesWithoutConflictingTermination(t *testing.T) {
	var queue ResourceManagementQueue
	entered, release := make(chan struct{}), make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		result, err := queue.Run(context.Background(), ResourceRestart, func() (any, error) { close(entered); <-release; return "replacement", nil })
		if err == nil && result != "replacement" {
			err = errors.New("lost shared result")
		}
		firstDone <- err
	}()
	<-entered
	if _, err := queue.Run(context.Background(), ResourceTerminate, func() (any, error) { t.Error("termination interrupted restart"); return nil, nil }); err == nil {
		t.Fatal("conflicting terminate accepted")
	}
	canceled, cancel := context.WithCancel(context.Background())
	canceledWait := &observedManagementWait{Context: canceled, waiting: make(chan struct{})}
	cancelDone := make(chan error, 1)
	go func() {
		_, err := queue.Run(canceledWait, ResourceRestart, func() (any, error) { t.Error("duplicate recovery started"); return nil, nil })
		cancelDone <- err
	}()
	<-canceledWait.waiting
	cancel()
	if err := <-cancelDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	joining := &observedManagementWait{Context: context.Background(), waiting: make(chan struct{})}
	joined := make(chan error, 1)
	go func() {
		result, err := queue.Run(joining, ResourceRestart, func() (any, error) { return nil, errors.New("duplicate restart") })
		if err == nil && result != "replacement" {
			err = errors.New("wrong shared result")
		}
		joined <- err
	}()
	<-joining.waiting
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	failure := errors.New("management failed")
	if _, err := queue.Run(context.Background(), ResourceTerminate, func() (any, error) { return nil, failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if result, err := queue.Run(context.Background(), ResourceRestart, func() (any, error) { return "retry", nil }); err != nil || result != "retry" {
		t.Fatal("failed action retained ownership", err)
	}
}

// Observes that Run reached its wait, after accepting or joining the operation.
// This avoids sleep-based assumptions about goroutine scheduling.
type observedManagementWait struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *observedManagementWait) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

// Background descendants remain owned after reparenting, but a reused PID or an
// older process with a stale parent PID must never become a shutdown target.
func TestRuntimeForceKillPreservesCreationIdentity(t *testing.T) {
	row := func(pid, parent int, start string) ProcessIdentity {
		return ProcessIdentity{PID: pid, ParentPID: parent, StartedAt: start}
	}
	rows := []ProcessIdentity{row(1, 0, "100000000000000000001"), row(2, 1, "100000000000000000002"), row(3, 2, "100000000000000000003"), row(4, 1, "100000000000000000004"), row(9, 0, "9")}
	killed := []int{}
	stop, err := PrepareRuntimeForceKill(context.Background(), 1, func(context.Context) ([]ProcessIdentity, error) { return rows, nil }, func(pid int) error { killed = append(killed, pid); return nil })
	if err != nil {
		t.Fatal(err)
	}
	rows = []ProcessIdentity{row(1, 0, "100000000000000000001"), row(3, 0, "100000000000000000003"), row(4, 0, "replacement"), row(5, 1, "100000000000000000005"), row(6, 1, "100000000000000000000"), row(9, 0, "9")}
	if err := stop(context.Background(), func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(killed, []int{5, 3, 1}) {
		t.Fatalf("wrong owned tree: %v", killed)
	}
}

// Ambiguous samples, PID reuse, lost ownership and failed verification cannot
// authorize blind signals. An initial failed capture still requires a good sweep.
func TestRuntimeForceKillRequiresFreshUnambiguousOwnership(t *testing.T) {
	for _, scenario := range []string{"reused-root", "duplicate-root", "duplicate-child", "failed-read", "lost-owner", "failed-capture"} {
		t.Run(scenario, func(t *testing.T) {
			rows := []ProcessIdentity{{1, 0, "1"}, {2, 1, "2"}}
			failed := scenario == "failed-capture"
			killed := []int{}
			stop, err := PrepareRuntimeForceKill(context.Background(), 1, func(context.Context) ([]ProcessIdentity, error) {
				if failed {
					return nil, errors.New("sampling failed")
				}
				return rows, nil
			}, func(pid int) error { killed = append(killed, pid); return nil })
			if err != nil {
				t.Fatal(err)
			}
			failed = false
			switch scenario {
			case "reused-root":
				rows[0].StartedAt = "replacement"
			case "duplicate-root":
				rows = append(rows, rows[0])
			case "duplicate-child":
				rows = append(rows, rows[1])
			case "failed-read":
				failed = true
			}
			err = stop(context.Background(), func() bool { return scenario != "lost-owner" })
			switch scenario {
			case "duplicate-child":
				if err != nil || !slices.Equal(killed, []int{1}) {
					t.Fatal("ambiguous child killed", killed, err)
				}
			case "failed-capture":
				if err != nil || !slices.Equal(killed, []int{2, 1}) {
					t.Fatal("fresh verification did not establish tree", killed, err)
				}
			case "lost-owner":
				if err != nil || len(killed) != 0 {
					t.Fatal("lost ownership still signaled", killed, err)
				}
			default:
				if err == nil || len(killed) != 0 {
					t.Fatal("unsafe signals after failed verification", killed, err)
				}
			}
		})
	}
}

// Formatted Unix times need chronological order, not lexical order. A vanished
// descendant is benign; a permission failure must stop cleanup before root kill.
func TestRuntimeForceKillUnixTimesAndSignalFailures(t *testing.T) {
	for _, permissionDenied := range []bool{false, true} {
		rows := []ProcessIdentity{{1, 0, "Mon Dec 31 23:59:58 2018"}, {2, 1, "Tue Jan 1 00:00:00 2019"}, {3, 1, "Mon Dec 31 23:59:57 2018"}}
		killed := []int{}
		stop, err := PrepareRuntimeForceKill(context.Background(), 1, func(context.Context) ([]ProcessIdentity, error) { return rows, nil }, func(pid int) error {
			killed = append(killed, pid)
			if pid == 2 {
				if permissionDenied {
					return syscall.EPERM
				}
				return syscall.ESRCH
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = stop(context.Background(), func() bool { return true })
		if permissionDenied {
			if !errors.Is(err, syscall.EPERM) || !slices.Equal(killed, []int{2}) {
				t.Fatal(killed, err)
			}
		} else if err != nil || !slices.Equal(killed, []int{2, 1}) {
			t.Fatal(killed, err)
		}
	}
}

func TestRuntimeOwnedSleeper(t *testing.T) {
	if os.Args[len(os.Args)-1] != "native-owned-sleeper" {
		return
	}
	for {
		time.Sleep(time.Hour)
	}
}

// A real owned process must be found through OS creation identity and terminated
// through the same verified force path; cleanup never targets a user's process.
func TestRuntimeSystemForceKillOwnedProcess(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestRuntimeOwnedSleeper$", "--", "native-owned-sleeper")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill() }()
	var owned atomic.Bool
	owned.Store(true)
	exited := make(chan error, 1)
	go func() { err := child.Wait(); owned.Store(false); exited <- err }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := ReadProcessIdentities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.PID == child.Process.Pid && row.ParentPID == os.Getpid() && row.StartedAt != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("owned process missing from OS identity sweep")
	}
	stop, err := PrepareSystemRuntimeForceKill(ctx, child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := stop(ctx, owned.Load); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err == nil {
			t.Fatal("sleeper exited without forced shutdown")
		}
	case <-ctx.Done():
		t.Fatal("owned process survived verified force stop")
	}
}
