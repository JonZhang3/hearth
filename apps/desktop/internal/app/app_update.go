package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type ApplicationUpdateRelease struct{ Version, ReleaseURL string }

// PreparedApplicationUpdate cannot replace installed files before CommitInstall.
type PreparedApplicationUpdate interface {
	Install(context.Context) error
	Close() error
}
type ApplicationUpdateClient interface {
	Check(context.Context) (*ApplicationUpdateRelease, error)
	Prepare(context.Context, func(c.AppUpdateProgress), func()) (PreparedApplicationUpdate, error)
	Close()
}
type ApplicationUpdateOptions struct {
	CurrentVersion, Mode string
	LastCheckedAt        *int64
	CreateClient         func() ApplicationUpdateClient
	Changed              func(c.AppUpdateSnapshot)
	RequestInstall       func() error
	OpenRelease          func(string) error
	PersistLastCheckedAt func(int64) error
	CheckTimeout         time.Duration
}

// ApplicationUpdates owns checks, preparation and installation independently of
// Settings and the business Runtime. Its commit follows the host's close barrier.
type ApplicationUpdates struct {
	commitMu          sync.Mutex
	committed         bool
	mu                sync.Mutex
	options           ApplicationUpdateOptions
	state             c.AppUpdateSnapshot
	client            ApplicationUpdateClient
	prepared          PreparedApplicationUpdate
	ctx               context.Context
	cancel            context.CancelFunc
	generation        uint64
	disposed, started bool
	checking          *applicationUpdateCheck
	retries           uint
	timer             *time.Timer
	nextCheck         time.Time
}

type applicationUpdateCheck struct {
	done   chan struct{}
	result c.AppUpdateSnapshot
}

func NewApplicationUpdates(options ApplicationUpdateOptions) *ApplicationUpdates {
	if options.Mode != "automatic" && options.Mode != "manual" && options.Mode != "disabled" {
		panic("invalid application update mode")
	}
	if options.CreateClient == nil || options.Changed == nil || options.RequestInstall == nil || options.OpenRelease == nil || options.PersistLastCheckedAt == nil {
		panic("application updates require their real host effects")
	}
	if options.CheckTimeout <= 0 {
		options.CheckTimeout = 45 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &ApplicationUpdates{options: options, state: cloneAppUpdate(c.AppUpdateSnapshot{CurrentVersion: options.CurrentVersion, Mode: options.Mode, Phase: "idle", LastCheckedAt: options.LastCheckedAt}), ctx: ctx, cancel: cancel}
}

func cloneAppUpdate(snapshot c.AppUpdateSnapshot) c.AppUpdateSnapshot {
	if snapshot.Progress != nil {
		v := *snapshot.Progress
		snapshot.Progress = &v
	}
	if snapshot.Error != nil {
		v := *snapshot.Error
		snapshot.Error = &v
		if v.RetryAction != nil {
			action := *v.RetryAction
			snapshot.Error.RetryAction = &action
		}
	}
	if snapshot.Version != nil {
		v := *snapshot.Version
		snapshot.Version = &v
	}
	if snapshot.ReleaseURL != nil {
		v := *snapshot.ReleaseURL
		snapshot.ReleaseURL = &v
	}
	if snapshot.LastCheckedAt != nil {
		v := *snapshot.LastCheckedAt
		snapshot.LastCheckedAt = &v
	}
	return snapshot
}
func (service *ApplicationUpdates) Snapshot() c.AppUpdateSnapshot {
	service.mu.Lock()
	defer service.mu.Unlock()
	return cloneAppUpdate(service.state)
}
func (service *ApplicationUpdates) changedLocked() func() {
	service.state.Sequence++
	snapshot := cloneAppUpdate(service.state)
	return func() { service.options.Changed(snapshot) }
}
func (service *ApplicationUpdates) scheduleLocked(delay time.Duration) {
	if service.timer != nil {
		service.timer.Stop()
	}
	if service.disposed || service.state.Mode == "disabled" {
		return
	}
	service.nextCheck = time.Now().Add(delay)
	service.timer = time.AfterFunc(delay, func() {
		service.mu.Lock()
		if service.checking != nil {
			service.scheduleLocked(time.Hour)
			service.mu.Unlock()
			return
		}
		service.mu.Unlock()
		service.Check()
	})
}
func (service *ApplicationUpdates) Start() {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.started || service.disposed || service.state.Mode == "disabled" {
		return
	}
	service.started = true
	service.scheduleLocked(0)
}
func (service *ApplicationUpdates) Wake() {
	service.mu.Lock()
	due := !service.disposed && service.checking == nil && !time.Now().Before(service.nextCheck)
	service.mu.Unlock()
	if due {
		go service.Check()
	}
}
func (service *ApplicationUpdates) failLocked(code string, failure error, retry string) {
	service.state.Phase = "error"
	var action *string
	if retry != "" {
		action = &retry
	}
	service.state.Error = &c.AppUpdateError{Code: code, Message: failure.Error(), RetryAction: action}
}

// Check returns the result of the check it starts or joins. A canceled or
// unavailable check returns an empty snapshot.
func (service *ApplicationUpdates) Check() c.AppUpdateSnapshot {
	service.mu.Lock()
	if pending := service.checking; pending != nil {
		service.mu.Unlock()
		select {
		case <-pending.done:
			return cloneAppUpdate(pending.result)
		case <-service.ctx.Done():
			return c.AppUpdateSnapshot{}
		}
	}
	state := service.state
	if service.disposed || state.Mode == "disabled" || state.Phase == "available" || state.Phase == "downloading" || state.Phase == "preparing" || state.Phase == "ready" || state.Phase == "installing" || state.Phase == "error" && (state.Error == nil || state.Error.RetryAction == nil || *state.Error.RetryAction != "check") {
		service.mu.Unlock()
		return c.AppUpdateSnapshot{}
	}
	pending := &applicationUpdateCheck{done: make(chan struct{})}
	service.checking = pending
	defer func() {
		service.mu.Lock()
		service.checking = nil
		close(pending.done)
		service.mu.Unlock()
	}()
	service.generation++
	generation := service.generation
	service.state.Phase, service.state.Error, service.state.Version, service.state.ReleaseURL, service.state.Progress = "checking", nil, nil, nil, nil
	if service.client == nil {
		service.client = service.options.CreateClient()
	}
	client := service.client
	notify := service.changedLocked()
	service.mu.Unlock()
	notify()
	ctx, cancel := context.WithTimeout(service.ctx, service.options.CheckTimeout)
	defer cancel()
	type result struct {
		release *ApplicationUpdateRelease
		err     error
	}
	completion := make(chan result, 1)
	go func() { release, err := client.Check(ctx); completion <- result{release, err} }()
	var outcome result
	select {
	case outcome = <-completion:
	case <-ctx.Done():
		outcome.err = ctx.Err()
		if errors.Is(outcome.err, context.DeadlineExceeded) {
			outcome.err = errors.New("Update check timed out.")
		}
	}
	service.mu.Lock()
	if service.disposed || service.generation != generation {
		service.mu.Unlock()
		return c.AppUpdateSnapshot{}
	}
	if outcome.err != nil {
		service.client = nil
		service.failLocked("check", outcome.err, "check")
		delay := time.Hour * time.Duration(1<<min(service.retries, 3))
		service.retries++
		service.scheduleLocked(min(delay, 6*time.Hour))
	} else {
		service.retries = 0
		checked := time.Now().UnixMilli()
		service.state.LastCheckedAt = &checked
		service.state.Phase = "up-to-date"
		if outcome.release != nil {
			service.state.Phase = "available"
			version, releaseURL := outcome.release.Version, outcome.release.ReleaseURL
			service.state.Version = &version
			if releaseURL != "" {
				service.state.ReleaseURL = &releaseURL
			}
		}
		service.scheduleLocked(24 * time.Hour)
	}
	notify = service.changedLocked()
	pending.result = cloneAppUpdate(service.state)
	checked := service.state.LastCheckedAt
	service.mu.Unlock()
	if outcome.err != nil {
		client.Close()
	} else if checked != nil {
		if err := service.options.PersistLastCheckedAt(*checked); err != nil {
			log.Printf("Could not persist update check time: %v", err)
		}
	}
	notify()
	return cloneAppUpdate(pending.result)
}

func (service *ApplicationUpdates) Download() {
	service.mu.Lock()
	state := service.state
	if service.disposed || state.Version == nil || (state.Phase != "available" && (state.Phase != "error" || state.Error == nil || state.Error.RetryAction == nil || *state.Error.RetryAction != "download")) {
		service.mu.Unlock()
		return
	}
	if state.Mode == "manual" {
		service.mu.Unlock()
		if state.ReleaseURL != nil {
			if err := service.options.OpenRelease(*state.ReleaseURL); err != nil {
				service.mu.Lock()
				if service.disposed {
					service.mu.Unlock()
					return
				}
				service.failLocked("download", err, "download")
				notify := service.changedLocked()
				service.mu.Unlock()
				notify()
			}
		}
		return
	}
	if state.Mode != "automatic" || service.client == nil {
		service.mu.Unlock()
		return
	}
	service.generation++
	generation, client := service.generation, service.client
	service.state.Phase, service.state.Progress, service.state.Error = "downloading", nil, nil
	notify := service.changedLocked()
	service.mu.Unlock()
	notify()
	change := func(progress *c.AppUpdateProgress) {
		service.mu.Lock()
		if service.disposed || service.generation != generation {
			service.mu.Unlock()
			return
		}
		if progress == nil {
			service.state.Phase = "preparing"
		} else {
			service.state.Phase = "downloading"
			copy := *progress
			service.state.Progress = &copy
		}
		notify := service.changedLocked()
		service.mu.Unlock()
		notify()
	}
	prepared, err := client.Prepare(service.ctx, func(progress c.AppUpdateProgress) { change(&progress) }, func() { change(nil) })
	if err == nil && prepared == nil {
		err = errors.New("update preparation returned no installable application")
	}
	service.mu.Lock()
	if service.disposed || service.generation != generation {
		service.mu.Unlock()
		if prepared != nil {
			_ = prepared.Close()
		}
		return
	}
	if err != nil {
		if service.state.Phase == "preparing" {
			service.failLocked("prepare", err, "")
		} else {
			service.failLocked("download", err, "download")
		}
	} else {
		service.prepared = prepared
		service.state.Phase, service.state.Error = "ready", nil
	}
	notify = service.changedLocked()
	service.mu.Unlock()
	if err != nil && prepared != nil {
		_ = prepared.Close()
	}
	notify()
}

func (service *ApplicationUpdates) Install() {
	service.mu.Lock()
	state := service.state
	if service.disposed || (state.Phase != "ready" && (state.Phase != "error" || state.Error == nil || state.Error.RetryAction == nil || *state.Error.RetryAction != "install")) {
		service.mu.Unlock()
		return
	}
	service.state.Phase, service.state.Error = "installing", nil
	notify := service.changedLocked()
	service.mu.Unlock()
	notify()
	if err := service.options.RequestInstall(); err != nil {
		service.AbortInstall(err)
	}
}

// AbortInstall preserves the prepared update when the close barrier is canceled.
func (service *ApplicationUpdates) AbortInstall(failure error) {
	service.mu.Lock()
	if service.disposed || service.state.Phase != "installing" {
		service.mu.Unlock()
		return
	}
	if failure != nil {
		service.failLocked("renderer-unavailable", failure, "install")
	} else {
		service.state.Phase, service.state.Error = "ready", nil
	}
	notify := service.changedLocked()
	service.mu.Unlock()
	notify()
}

// CommitInstall is called only after the host has flushed drafts and stopped its
// Runtime. Preparing an update or requesting a close does not authorize commit.
func (service *ApplicationUpdates) CommitInstall(ctx context.Context) (bool, error) {
	service.commitMu.Lock()
	defer service.commitMu.Unlock()
	service.mu.Lock()
	if service.committed {
		service.mu.Unlock()
		return true, nil
	}
	if service.disposed || service.prepared == nil || service.state.Phase != "ready" && service.state.Phase != "installing" {
		service.mu.Unlock()
		return false, nil
	}
	prepared := service.prepared
	service.mu.Unlock()
	installContext, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(service.ctx, cancel)
	defer stop()
	defer cancel()
	if err := prepared.Install(installContext); err != nil {
		service.mu.Lock()
		if service.disposed {
			service.mu.Unlock()
			return false, err
		}
		service.failLocked("restart-required", err, "")
		notify := service.changedLocked()
		service.mu.Unlock()
		notify()
		return false, err
	}
	service.mu.Lock()
	service.committed = true
	service.mu.Unlock()
	return true, nil
}

func (service *ApplicationUpdates) Close() {
	// Interrupt an in-flight commit before waiting for its file ownership.
	service.cancel()
	service.commitMu.Lock()
	defer service.commitMu.Unlock()
	service.mu.Lock()
	if service.disposed {
		service.mu.Unlock()
		return
	}
	service.disposed = true
	service.generation++
	service.cancel()
	if service.timer != nil {
		service.timer.Stop()
	}
	client, prepared := service.client, service.prepared
	service.client, service.prepared = nil, nil
	service.mu.Unlock()
	if client != nil {
		client.Close()
	}
	if prepared != nil {
		_ = prepared.Close()
	}
}
