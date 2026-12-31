package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	goruntime "runtime"
	"sync"
	"time"
)

const providerRefreshInterval = 5 * time.Minute

// ProviderBackgroundAdapter carries the immutable adapter identity used by
// Registry authority checks. Kind controls the original periodic OpenCode skip.
type ProviderBackgroundAdapter struct {
	Kind    string
	Adapter *ProviderProbeAdapter
}
type ProviderBackgroundRegistry struct {
	ListAdapters           func() []ProviderBackgroundAdapter
	IsAuthoritative        func(*ProviderProbeAdapter) bool
	BeginProbe             func(*ProviderProbeAdapter) ProviderProbeAwaiter
	GetApplicationSettings func() (*c.ProviderApplicationSettings, error)
	RefreshMaintenance     func() error
	StopBackground         func()
	BackgroundStopped      func() bool
}

// ProviderBackgroundScheduler owns the five-minute timer and one startup pass.
// Registry retains probe coalescing, persistence and event publication; callbacks
// must be concurrency-safe because periodic work may overlap slow discovery.
type ProviderBackgroundScheduler struct {
	mu        sync.Mutex
	registry  ProviderBackgroundRegistry
	policy    *ProviderBackgroundPolicy
	started   bool
	stopped   bool
	done      chan struct{}
	timerStop chan struct{}
}

func NewProviderBackgroundScheduler(registry ProviderBackgroundRegistry, policy *ProviderBackgroundPolicy) *ProviderBackgroundScheduler {
	if policy == nil || registry.ListAdapters == nil || registry.IsAuthoritative == nil || registry.BeginProbe == nil || registry.GetApplicationSettings == nil || registry.RefreshMaintenance == nil || registry.StopBackground == nil || registry.BackgroundStopped == nil {
		panic("Provider background scheduler requires all Registry owners")
	}
	return &ProviderBackgroundScheduler{registry: registry, policy: policy, timerStop: make(chan struct{})}
}

// Start returns the same completion channel for every call. The supplied context
// controls only startup, matching removal of the original abort listener when the
// initial pass settles. Host shutdown must call Stop explicitly after startup.
func (s *ProviderBackgroundScheduler) Start(ctx context.Context) <-chan struct{} {
	s.mu.Lock()
	if s.started {
		done := s.done
		s.mu.Unlock()
		return done
	}
	s.started = true
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()
	if ctx.Err() != nil {
		s.Stop()
	}
	if !s.isStopped() {
		go s.periodic()
	}
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
			select {
			case <-done:
				return
			default:
				s.Stop()
			}
		}
	}()
	go func() { defer close(done); s.startup() }()
	return done
}
func (s *ProviderBackgroundScheduler) isStopped() bool {
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	return stopped || s.registry.BackgroundStopped()
}
func (s *ProviderBackgroundScheduler) startup() {
	for _, entry := range s.registry.ListAdapters() {
		if s.isStopped() {
			return
		}
		if !s.registry.IsAuthoritative(entry.Adapter) {
			continue
		}
		wait := s.beginProbe(entry.Adapter)
		if wait == nil {
			return
		}
		if _, err := wait(context.Background()); err != nil {
			return
		}
		goruntime.Gosched()
	}
	if s.isStopped() {
		return
	}
	settings, err := s.registry.GetApplicationSettings()
	if err != nil {
		return
	}
	if settings.CheckForUpdates {
		_ = s.registry.RefreshMaintenance()
	}
}
func (s *ProviderBackgroundScheduler) periodic() {
	ticker := time.NewTicker(providerRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.timerStop:
			return
		case <-ticker.C:
			s.tick()
		}
	}
}
func (s *ProviderBackgroundScheduler) tick() {
	if s.isStopped() {
		return
	}
	if s.policy.ShouldRefresh() {
		// Capture the current adapters at each tick. The original periodic path uses
		// Registry probe admission directly, rather than startup's authority filter.
		for _, entry := range s.registry.ListAdapters() {
			if entry.Kind != "opencode" {
				wait := s.beginProbe(entry.Adapter)
				if wait != nil {
					go func() { _, _ = wait(context.Background()) }()
				}
			}
		}
	}
	settings, err := s.registry.GetApplicationSettings()
	if err == nil && settings.CheckForUpdates {
		go func() { _ = s.registry.RefreshMaintenance() }()
	}
}

// Stop removes the timer and revokes Registry probes. It does not dispose active
// Chat/Terminal sessions, clear settings, or wait for external CLIs to exit.
func (s *ProviderBackgroundScheduler) Stop() {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		close(s.timerStop)
	}
	s.mu.Unlock()
	s.registry.StopBackground()
}

// Begin and Stop share scheduler admission. Registry's BeginProbe must admit its
// task synchronously so Stop cannot invalidate before a queued goroutine starts it.
func (s *ProviderBackgroundScheduler) beginProbe(adapter *ProviderProbeAdapter) ProviderProbeAwaiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.registry.BackgroundStopped() {
		return nil
	}
	return s.registry.BeginProbe(adapter)
}
