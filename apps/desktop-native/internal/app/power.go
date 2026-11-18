package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SleepAssertion reports actual ownership; a no-op release callback cannot
// masquerade as an OS assertion. The desktop host owns it beyond Settings views.
type SleepAssertion interface {
	Start() error
	Stop() error
	Active() bool
}

// LidInhibitor preserves asynchronous logind acknowledgement and error states.
type LidInhibitor interface {
	Start()
	Stop()
	ResetFailure()
	Status() c.PowerRequest
}

type powerClock struct {
	now   func() time.Time
	after func(time.Duration, func()) func()
}

// PowerService follows the original host's policy, persistence ordering and
// retry ownership. All transitions and OS resources are serialized here.
type PowerService struct {
	mu                   sync.Mutex
	preferences          c.PowerPreferences
	platform             string
	blocker              SleepAssertion
	lid                  LidInhibitor
	persist              func(c.PowerPreferences) error
	changed              func()
	clock                powerClock
	count                int
	revision             uint64
	sleep                c.PowerRequest
	syncFailed, disposed bool
	retryAt              time.Time
	retry                func()
}

func ReadPowerPreferences(path string) c.PowerPreferences {
	raw, err := os.ReadFile(path)
	if err == nil {
		if preferences, err := c.ParsePowerPreferences(raw); err == nil {
			return *preferences
		}
	}
	return c.PowerPreferences{}
}

// WritePowerPreferences atomically commits both flags before OS policy changes.
func WritePowerPreferences(path string, value c.PowerPreferences) error {
	if !filepath.IsAbs(path) {
		return errors.New("absolute power preference path required")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".power-preferences-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(raw); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func NewPowerService(preferences c.PowerPreferences, platform string, blocker SleepAssertion, lid LidInhibitor, persist func(c.PowerPreferences) error, changed func()) *PowerService {
	return newPowerService(preferences, platform, blocker, lid, persist, changed, powerClock{now: time.Now, after: func(delay time.Duration, fn func()) func() {
		timer := time.AfterFunc(delay, fn)
		return func() { timer.Stop() }
	}})
}
func newPowerService(preferences c.PowerPreferences, platform string, blocker SleepAssertion, lid LidInhibitor, persist func(c.PowerPreferences) error, changed func(), clock powerClock) *PowerService {
	state := "off"
	if preferences.PreventSleep {
		state = "waiting"
	}
	return &PowerService{preferences: preferences, platform: platform, blocker: blocker, lid: lid, persist: persist, changed: changed, clock: clock, sleep: c.PowerRequest{State: state}}
}
func clonePowerRequest(value c.PowerRequest) c.PowerRequest {
	if value.Error != nil {
		reason := *value.Error
		value.Error = &reason
	}
	return value
}

func powerFailure(reason string) c.PowerRequest {
	return c.PowerRequest{State: "failed", Error: &reason}
}

func (p *PowerService) Status() c.PowerStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statusLocked()
}
func (p *PowerService) statusLocked() c.PowerStatus {
	sleep := p.sleep
	if p.preferences.PreventSleep && p.syncFailed && sleep.State != "failed" {
		sleep = powerFailure("sync")
	}
	lid := c.PowerRequest{State: "unsupported"}
	if p.platform == "linux" {
		switch {
		case !p.preferences.PreventSleep || !p.preferences.KeepAwakeOnLidClose:
			lid.State = "off"
		case p.syncFailed:
			lid = powerFailure("sync")
		case p.count == 0:
			lid.State = "waiting"
		default:
			lid = p.lid.Status()
		}
	}
	return c.PowerStatus{Revision: p.revision, Preferences: p.preferences, Platform: p.platform, WorkingAgentCount: p.count, Sleep: clonePowerRequest(sleep), Lid: clonePowerRequest(lid)}
}

func (p *PowerService) Update(patch c.PowerPreferencesPatch) (c.PowerStatus, error) {
	p.mu.Lock()
	if p.disposed {
		p.mu.Unlock()
		return c.PowerStatus{}, errors.New("power owner is closed")
	}
	next := p.preferences
	if patch.PreventSleep != nil {
		next.PreventSleep = *patch.PreventSleep
	}
	if patch.KeepAwakeOnLidClose != nil {
		next.KeepAwakeOnLidClose = *patch.KeepAwakeOnLidClose
	}
	if err := p.persist(next); err != nil {
		status := p.statusLocked()
		p.mu.Unlock()
		return status, err
	}
	p.preferences = next
	p.retryAt = time.Time{}
	if p.lid != nil {
		p.lid.ResetFailure()
	}
	p.reconcileLocked()
	status := p.statusLocked()
	p.mu.Unlock()
	p.notify()
	return status, nil
}
func (p *PowerService) SetWorkingCount(count int, failed bool) {
	p.mu.Lock()
	if p.disposed {
		p.mu.Unlock()
		return
	}
	p.count = max(0, count)
	p.syncFailed = failed
	p.reconcileLocked()
	p.mu.Unlock()
	p.notify()
}

// Reconcile verifies ownership after resume and retries transient OS failures.
func (p *PowerService) Reconcile() {
	p.mu.Lock()
	if p.disposed {
		p.mu.Unlock()
		return
	}
	p.reconcileLocked()
	p.mu.Unlock()
	p.notify()
}
func (p *PowerService) reconcileLocked() {
	wanted := p.preferences.PreventSleep && p.count > 0
	var err error
	if wanted {
		if !p.blocker.Active() {
			if p.clock.now().Before(p.retryAt) {
				err = errors.New("waiting for power assertion retry")
			} else {
				err = p.blocker.Start()
			}
		}
		if err == nil && !p.blocker.Active() {
			err = errors.New("OS did not retain the assertion")
		}
		if err == nil {
			p.sleep = c.PowerRequest{State: "requested"}
		}
	} else {
		err = p.blocker.Stop()
		if err == nil && p.blocker.Active() {
			err = errors.New("OS did not release the assertion")
		}
		if err == nil {
			state := "off"
			if p.preferences.PreventSleep {
				state = "waiting"
			}
			p.sleep = c.PowerRequest{State: state}
		}
	}
	if err != nil {
		if !p.clock.now().Before(p.retryAt) {
			p.retryAt = p.clock.now().Add(30 * time.Second)
		}
		reason := "service"
		if !wanted {
			reason = "release"
		}
		p.sleep = powerFailure(reason)
	}
	if p.lid != nil {
		if wanted && p.preferences.KeepAwakeOnLidClose && p.platform == "linux" {
			p.lid.Start()
		} else {
			p.lid.Stop()
		}
	}
	lidFailed := false
	if p.lid != nil {
		lid := p.lid.Status()
		lidFailed = lid.State == "failed" && lid.Error != nil && *lid.Error == "service"
	}
	if p.sleep.State != "failed" && !lidFailed && p.retry != nil {
		p.retry()
		p.retry = nil
	}
	p.revision++
	if !p.disposed && p.retry == nil && (p.sleep.State == "failed" || lidFailed) {
		p.retry = p.clock.after(30*time.Second, func() { p.mu.Lock(); p.retry = nil; p.mu.Unlock(); p.Reconcile() })
	}
}
func (p *PowerService) notify() {
	if p.changed != nil {
		p.changed()
	}
}

// LidChanged is called after an asynchronous acquisition, release or failure.
func (p *PowerService) LidChanged() {
	p.mu.Lock()
	if p.disposed {
		p.mu.Unlock()
		return
	}
	p.revision++
	status := p.lid.Status()
	if status.State == "failed" && status.Error != nil && *status.Error == "service" && p.retry == nil {
		p.retry = p.clock.after(30*time.Second, func() { p.mu.Lock(); p.retry = nil; p.mu.Unlock(); p.Reconcile() })
	}
	p.mu.Unlock()
	p.notify()
}
func (p *PowerService) Close() {
	p.mu.Lock()
	if p.disposed {
		p.mu.Unlock()
		return
	}
	p.count = 0
	p.reconcileLocked()
	p.disposed = true
	if p.retry != nil {
		p.retry()
		p.retry = nil
	}
	if p.lid != nil {
		p.lid.Stop()
	}
	p.mu.Unlock()
}
