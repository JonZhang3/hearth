package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"time"
)

// providerProbeTimeout ends the check of a CLI that hangs. The first start of a CLI may
// unpack its own runtime, which takes one kind of Grok 12 seconds on a small Windows PC.
const providerProbeTimeout = 30 * time.Second

// ProviderProbeAdapter is an immutable identity for one configured/account-bound
// adapter. Replacement must allocate a new handle even when instance IDs match.
type ProviderProbeAdapter struct {
	InstanceID   string
	MetadataOnly bool
	Checking     func() c.ProviderSnapshot
	Probe        func(context.Context) (c.ProviderSnapshot, error)
}
type providerProbeTask struct {
	adapter                       *ProviderProbeAdapter
	generation, adapterGeneration uint64
	cancel                        context.CancelCauseFunc
	done                          chan struct{}
	snapshot                      c.ProviderSnapshot
	err                           error
}
type providerProbeSlot struct {
	authority                          *ProviderProbeAdapter
	adapterGeneration, probeGeneration uint64
	maintaining                        bool
	task                               *providerProbeTask
}

// ProviderProbeTasks owns coalescing, deadlines and commit admission. Previous
// and Commit execute under its lock and must not reenter this owner. Commit must
// perform the original ordered registry/storage updates; it is never optional.
// Publish external events after returning from this owner to avoid lock reentry.
type ProviderProbeTasks struct {
	mu       sync.Mutex
	slots    map[string]*providerProbeSlot
	timeout  time.Duration
	previous func(string) *c.ProviderSnapshot
	commit   func(*ProviderProbeAdapter, uint64, c.ProviderSnapshot) (c.ProviderSnapshot, func(), error)
}

func NewProviderProbeTasks(timeout time.Duration, previous func(string) *c.ProviderSnapshot, commit func(*ProviderProbeAdapter, uint64, c.ProviderSnapshot) (c.ProviderSnapshot, error)) *ProviderProbeTasks {
	if commit == nil {
		panic("probe tasks require commit owner")
	}
	return newProviderProbeTasks(timeout, previous, func(adapter *ProviderProbeAdapter, generation uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, func(), error) {
		value, err := commit(adapter, generation, snapshot)
		return value, nil, err
	})
}

func newProviderProbeTasks(timeout time.Duration, previous func(string) *c.ProviderSnapshot, commit func(*ProviderProbeAdapter, uint64, c.ProviderSnapshot) (c.ProviderSnapshot, func(), error)) *ProviderProbeTasks {
	if previous == nil || commit == nil {
		panic("probe tasks require snapshot and commit owners")
	}
	if timeout <= 0 {
		timeout = providerProbeTimeout
	}
	return &ProviderProbeTasks{slots: map[string]*providerProbeSlot{}, timeout: timeout, previous: previous, commit: commit}
}
func (p *ProviderProbeTasks) slot(id string) *providerProbeSlot {
	slot := p.slots[id]
	if slot == nil {
		slot = &providerProbeSlot{}
		p.slots[id] = slot
	}
	return slot
}

// ReplaceAuthority revokes the previous adapter/account's commit authority and
// advances its generation. The registry must select the actual active account.
func (p *ProviderProbeTasks) ReplaceAuthority(id string, adapter *ProviderProbeAdapter) uint64 {
	if adapter != nil && (adapter.InstanceID != id || adapter.Probe == nil || adapter.Checking == nil) {
		panic("invalid probe adapter identity")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot(id)
	p.invalidate(slot)
	slot.authority = adapter
	slot.adapterGeneration++
	return slot.adapterGeneration
}
func (p *ProviderProbeTasks) invalidate(slot *providerProbeSlot) {
	if slot.task != nil {
		slot.task.cancel(errors.New("Provider configuration changed."))
	}
	slot.probeGeneration++
	slot.task = nil
}
func (p *ProviderProbeTasks) Invalidate(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalidate(p.slot(id))
}

// BeginMaintenance atomically suppresses new probes and revokes old results.
// Separate lock acquisitions would let a concurrent completion commit between
// setting the maintenance flag and advancing the probe generation.
func (p *ProviderProbeTasks) BeginMaintenance(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot(id)
	slot.maintaining = true
	p.invalidate(slot)
}

func (p *ProviderProbeTasks) SetMaintaining(id string, value bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slot(id).maintaining = value
}

// Probe detaches a canceled waiter without canceling a task shared by other
// callers. Explicit invalidation and the task deadline own adapter cancellation.
// ProviderProbeAwaiter waits for an already-admitted shared probe. Canceling a
// waiter never cancels the shared task or restores invalidated authority.
type ProviderProbeAwaiter func(context.Context) (c.ProviderSnapshot, error)

func (p *ProviderProbeTasks) Probe(ctx context.Context, adapter *ProviderProbeAdapter) (c.ProviderSnapshot, error) {
	return p.Begin(adapter)(ctx)
}

// Begin admits/coalesces a probe synchronously before returning its waiter. This
// lets the background scheduler close admission before invalidating during Stop.
func (p *ProviderProbeTasks) Begin(adapter *ProviderProbeAdapter) ProviderProbeAwaiter {
	if adapter == nil || adapter.Probe == nil || adapter.Checking == nil {
		panic("probe adapter required")
	}
	p.mu.Lock()
	slot := p.slot(adapter.InstanceID)
	if slot.maintaining {
		snapshot := p.previous(adapter.InstanceID)
		if snapshot != nil {
			result := *snapshot
			p.mu.Unlock()
			return func(context.Context) (c.ProviderSnapshot, error) { return result, nil }
		}
		result := adapter.Checking()
		p.mu.Unlock()
		return func(context.Context) (c.ProviderSnapshot, error) { return result, nil }
	}
	if slot.adapterGeneration == 0 {
		slot.adapterGeneration = 1
	}
	task := slot.task
	if task == nil || task.adapter != adapter {
		slot.probeGeneration++
		taskCtx, cancel := context.WithCancelCause(context.Background())
		task = &providerProbeTask{adapter: adapter, generation: slot.probeGeneration, adapterGeneration: slot.adapterGeneration, cancel: cancel, done: make(chan struct{})}
		slot.task = task
		go p.run(taskCtx, task)
	}
	p.mu.Unlock()
	return func(ctx context.Context) (c.ProviderSnapshot, error) {
		select {
		case <-task.done:
			return task.snapshot, task.err
		case <-ctx.Done():
			return c.ProviderSnapshot{}, ctx.Err()
		}
	}
}

func (p *ProviderProbeTasks) run(ctx context.Context, task *providerProbeTask) {
	type result struct {
		snapshot c.ProviderSnapshot
		err      error
	}
	completed := make(chan result, 1)
	timer := time.AfterFunc(p.timeout, func() { task.cancel(errors.New("Provider probe timed out.")) })
	go func() { snapshot, err := task.adapter.Probe(ctx); completed <- result{snapshot, err} }()
	var outcome result
	select {
	case outcome = <-completed:
	case <-ctx.Done():
		outcome.err = context.Cause(ctx)
	}
	timer.Stop()
	task.cancel(nil)
	p.mu.Lock()
	if outcome.err != nil {
		outcome.snapshot = ProviderProbeFailureSnapshot(task.adapter.Checking(), p.previous(task.adapter.InstanceID), outcome.err.Error())
	}
	var publish func()
	slot := p.slot(task.adapter.InstanceID)
	if slot.authority == task.adapter && slot.probeGeneration == task.generation && slot.adapterGeneration == task.adapterGeneration {
		outcome.snapshot, publish, task.err = p.commit(task.adapter, task.adapterGeneration, outcome.snapshot)
	}
	task.snapshot = outcome.snapshot
	if slot.task == task {
		slot.task = nil
	}
	p.mu.Unlock()
	if publish != nil {
		publish()
	}
	close(task.done)
}
