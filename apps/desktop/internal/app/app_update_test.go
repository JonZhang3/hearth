package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type updateClientFixture struct {
	check   func(context.Context) (*ApplicationUpdateRelease, error)
	prepare func(context.Context, func(c.AppUpdateProgress), func()) (PreparedApplicationUpdate, error)
}

func (client updateClientFixture) Check(ctx context.Context) (*ApplicationUpdateRelease, error) {
	return client.check(ctx)
}
func (client updateClientFixture) Prepare(ctx context.Context, progress func(c.AppUpdateProgress), preparing func()) (PreparedApplicationUpdate, error) {
	return client.prepare(ctx, progress, preparing)
}
func (updateClientFixture) Close() {}

type preparedFileUpdate struct{ path string }

func (prepared preparedFileUpdate) Install(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.WriteFile(prepared.path, []byte("new application"), 0600)
}
func (preparedFileUpdate) Close() error { return nil }

// A manual check must report the active automatic check's outcome without
// fetching the feed again or returning before that outcome is available.
func TestApplicationUpdateManualCheckJoinsAutomaticCheck(t *testing.T) {
	for _, scenario := range []struct {
		phase   string
		release *ApplicationUpdateRelease
		err     error
	}{
		{phase: "up-to-date"},
		{phase: "available", release: &ApplicationUpdateRelease{Version: "2.0.0"}},
		{phase: "error", err: errors.New("update feed unavailable")},
	} {
		t.Run(scenario.phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started, finish := make(chan struct{}), make(chan struct{})
				var checks atomic.Int32
				client := updateClientFixture{check: func(ctx context.Context) (*ApplicationUpdateRelease, error) {
					if checks.Add(1) == 1 {
						close(started)
					}
					select {
					case <-finish:
						return scenario.release, scenario.err
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}}
				owner := NewApplicationUpdates(ApplicationUpdateOptions{
					Mode: "automatic", CurrentVersion: "1.0.0", CreateClient: func() ApplicationUpdateClient { return client },
					Changed: func(c.AppUpdateSnapshot) {}, RequestInstall: func() error { return nil },
					OpenRelease: func(string) error { return nil }, PersistLastCheckedAt: func(int64) error { return nil },
				})
				defer owner.Close()
				owner.Start()
				<-started
				result := make(chan c.AppUpdateSnapshot, 1)
				go func() { result <- owner.Check() }()
				synctest.Wait()
				select {
				case got := <-result:
					t.Fatalf("manual check returned before the active check finished: %v", got.Phase)
				default:
				}
				close(finish)
				got := <-result
				synctest.Wait()
				if count := checks.Load(); got.Phase != scenario.phase || count != 1 {
					t.Fatalf("manual check got %q after %d fetches, want %q after one fetch", got.Phase, count, scenario.phase)
				}
				if scenario.release != nil && (got.Version == nil || *got.Version != scenario.release.Version) {
					t.Fatal("manual check lost the available update")
				}
				if scenario.err != nil && (got.Error == nil || got.Error.Message != scenario.err.Error()) {
					t.Fatal("manual check lost the check failure")
				}
			})
		})
	}
}

// Download completion and an install request must never overwrite the running
// application before dirty drafts and Runtime shutdown authorize CommitInstall.
func TestApplicationUpdatePreservesCloseBarrier(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application")
	if err := os.WriteFile(path, []byte("running application"), 0600); err != nil {
		t.Fatal(err)
	}
	client := updateClientFixture{
		check: func(context.Context) (*ApplicationUpdateRelease, error) {
			return &ApplicationUpdateRelease{Version: "2.0.0"}, nil
		},
		prepare: func(_ context.Context, progress func(c.AppUpdateProgress), preparing func()) (PreparedApplicationUpdate, error) {
			progress(c.AppUpdateProgress{Percent: 100, Transferred: 10, Total: 10})
			preparing()
			return preparedFileUpdate{path}, nil
		},
	}
	var checked int64
	owner := NewApplicationUpdates(ApplicationUpdateOptions{Mode: "automatic", CurrentVersion: "1.0.0", CreateClient: func() ApplicationUpdateClient { return client }, Changed: func(c.AppUpdateSnapshot) {}, RequestInstall: func() error { return nil }, OpenRelease: func(string) error { return nil }, PersistLastCheckedAt: func(v int64) error { checked = v; return nil }})
	defer owner.Close()
	owner.Check()
	owner.Download()
	owner.Install()
	if owner.Snapshot().Phase != "installing" || checked == 0 {
		t.Fatal("release did not reach the durable check and close barrier")
	}
	owner.AbortInstall(nil)
	if owner.Snapshot().Phase != "ready" {
		t.Fatal("canceling close discarded the prepared update")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "running application" {
		t.Fatal("download or canceled close replaced the running application")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if installed, err := owner.CommitInstall(ctx); err == nil || installed {
		t.Fatal("canceled shutdown authorized installation")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "running application" {
		t.Fatal("canceled installation changed the application")
	}
	owner.Close()
	// A later host lifetime may complete its own barrier and commit exactly once.
	owner = NewApplicationUpdates(ApplicationUpdateOptions{Mode: "automatic", CurrentVersion: "1.0.0", CreateClient: func() ApplicationUpdateClient { return client }, Changed: func(c.AppUpdateSnapshot) {}, RequestInstall: func() error { return nil }, OpenRelease: func(string) error { return nil }, PersistLastCheckedAt: func(int64) error { return nil }})
	defer owner.Close()
	owner.Check()
	owner.Download()
	owner.Install()
	if installed, err := owner.CommitInstall(context.Background()); err != nil || !installed {
		t.Fatal("completed close barrier could not install the prepared release", err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "new application" {
		t.Fatal("successful commit did not replace the installed application")
	}
	if err := os.WriteFile(path, []byte("post-install state"), 0600); err != nil {
		t.Fatal(err)
	}
	if installed, err := owner.CommitInstall(context.Background()); err != nil || !installed {
		t.Fatal("repeated shutdown lost installation outcome", err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "post-install state" {
		t.Fatal("repeated shutdown installed the same release twice")
	}
}

// A late check cannot resurrect an available release after the host disposed its
// owner, and failed checks cannot overwrite the last successful check timestamp.
func TestApplicationUpdateRejectsLateCheckAfterClose(t *testing.T) {
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	last := int64(100)
	client := updateClientFixture{check: func(context.Context) (*ApplicationUpdateRelease, error) {
		once.Do(func() { close(started) })
		<-release
		return &ApplicationUpdateRelease{Version: "2.0.0"}, nil
	}}
	owner := NewApplicationUpdates(ApplicationUpdateOptions{Mode: "automatic", CurrentVersion: "1.0.0", LastCheckedAt: &last, CreateClient: func() ApplicationUpdateClient { return client }, Changed: func(c.AppUpdateSnapshot) {}, RequestInstall: func() error { return errors.New("closed") }, OpenRelease: func(string) error { return nil }, PersistLastCheckedAt: func(int64) error { t.Error("disposed check persisted a result"); return nil }, CheckTimeout: time.Second})
	go func() { owner.Check(); close(done) }()
	<-started
	owner.Close()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("closed updater kept its caller blocked")
	}
	state := owner.Snapshot()
	if state.Version != nil || state.LastCheckedAt == nil || *state.LastCheckedAt != 100 {
		t.Fatal("late release regained disposed update authority", state)
	}
}

// A failed transfer may retry the checked release, but an unpacking failure
// cannot expose an Install action for an application that was never prepared.
func TestApplicationUpdateFailureRetainsReleaseWithoutInstallAuthority(t *testing.T) {
	for _, unpackFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "transfer retry", true: "preparation failure"}[unpackFailure], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "application")
			if err := os.WriteFile(path, []byte("running application"), 0600); err != nil {
				t.Fatal(err)
			}
			fail := true
			client := updateClientFixture{check: func(context.Context) (*ApplicationUpdateRelease, error) {
				return &ApplicationUpdateRelease{Version: "2.0.0", ReleaseURL: "https://example.test/v2.0.0"}, nil
			}, prepare: func(_ context.Context, _ func(c.AppUpdateProgress), preparing func()) (PreparedApplicationUpdate, error) {
				if fail {
					if unpackFailure {
						preparing()
					}
					return nil, errors.New("download unavailable")
				}
				preparing()
				return preparedFileUpdate{path}, nil
			}}
			owner := NewApplicationUpdates(ApplicationUpdateOptions{Mode: "automatic", CurrentVersion: "1.0.0", CreateClient: func() ApplicationUpdateClient { return client }, Changed: func(c.AppUpdateSnapshot) {}, RequestInstall: func() error { return nil }, OpenRelease: func(string) error { return nil }, PersistLastCheckedAt: func(int64) error { return nil }})
			defer owner.Close()
			owner.Check()
			owner.Download()
			state := owner.Snapshot()
			if state.Phase != "error" || state.Version == nil || *state.Version != "2.0.0" || state.ReleaseURL == nil {
				t.Fatal("failed transfer lost the selected release", state)
			}
			if installed, err := owner.CommitInstall(context.Background()); installed || err != nil {
				t.Fatal("failed preparation granted install authority", err)
			}
			if unpackFailure {
				if state.Action() != "" {
					t.Fatal("failed unpacking offered a retry or install action", state)
				}
			} else {
				if state.Action() != "download" {
					t.Fatal("network failure lost its recovery action", state)
				}
				fail = false
				owner.Download()
				if owner.Snapshot().Phase != "ready" {
					t.Fatal("retry could not prepare the original release")
				}
			}
			if raw, _ := os.ReadFile(path); string(raw) != "running application" {
				t.Fatal("error or retry bypassed the close barrier")
			}
		})
	}
}
