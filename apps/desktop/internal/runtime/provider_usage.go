package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	providerUsageInterval = 15 * time.Minute
	// providerUsageLowInterval polls faster once a window is close to its limit,
	// where a stale reading is most likely to surprise the user.
	providerUsageLowInterval = 5 * time.Minute
	// providerUsageResetGrace lets the Provider publish the next window before
	// the post-reset refresh reads it.
	providerUsageResetGrace = 30 * time.Second
)

type providerUsageKey struct{ instance, account string }
type providerUsageTarget struct {
	key     providerUsageKey
	config  c.ProviderInstanceConfig
	account *string
}
type providerUsageFetch struct {
	done   chan struct{}
	cancel context.CancelFunc
}

// ProviderUsage gathers quota against explicit, validated account ownership and
// keeps provider requests outside the foreground Runtime request loop.
type ProviderUsage struct {
	ctx             context.Context
	cancel          context.CancelFunc
	storage         *SQLiteStorage
	accounts        *ProviderAccountRuntime
	events          *RuntimeEventBus
	http            *http.Client
	collectors      chan struct{}
	mu              sync.Mutex
	started, active atomic.Bool
	policy          *ProviderBackgroundPolicy
	workers         sync.WaitGroup
	closed          bool
	cache           map[providerUsageKey]c.ProviderAccountUsage
	codexLimits     map[providerUsageKey]map[string]any // What Codex last reported, as it did.
	changed         chan struct{}                       // wakes the scheduler after the cache changes
	running         map[providerUsageKey]*providerUsageFetch
	completed       map[providerUsageKey]providerResetCompletion
	// selected holds accounts that became the default since their last
	// reading, whose next one may show room that ran out before that.
	selected map[providerUsageKey]bool
}

func NewProviderUsage(ctx context.Context, storage *SQLiteStorage, accounts *ProviderAccountRuntime, events *RuntimeEventBus, policy *ProviderBackgroundPolicy) *ProviderUsage {
	lifetime, cancel := context.WithCancel(ctx)
	return &ProviderUsage{ctx: lifetime, cancel: cancel, storage: storage, accounts: accounts, events: events, policy: policy,
		http:       &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		collectors: make(chan struct{}, 4), changed: make(chan struct{}, 1), cache: map[providerUsageKey]c.ProviderAccountUsage{}, codexLimits: map[providerUsageKey]map[string]any{}, running: map[providerUsageKey]*providerUsageFetch{}, completed: map[providerUsageKey]providerResetCompletion{}, selected: map[providerUsageKey]bool{}}
}

func (s *ProviderUsage) Start() {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	s.worker(func() {
		// Readings live in memory only, so a new Runtime has none. This one read
		// happens even with automatic refresh off, or the desktop would show no
		// usage until the user opens the usage panel.
		_, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{}, providerUsageInterval)
		timer := time.NewTimer(0)
		defer timer.Stop()
		// Read the active accounts from storage only when the timer fires; cache
		// changes reuse them, since Codex can publish many readings per turn.
		keys := s.activeUsageKeys()
		for {
			interval, wait := s.schedule(keys, time.Now())
			timer.Reset(wait)
			select {
			case <-s.ctx.Done():
				return
			case <-s.changed:
				// A new reading may move the next reset or cross the low threshold.
				timer.Stop()
			case <-timer.C:
				if s.policy.ShouldRefresh() {
					// Leave slack so a timer firing on schedule never skips a due entry.
					_ = s.autoRefresh(c.ProviderUsageRefresh{}, interval-providerUsageResetGrace)
				}
				keys = s.activeUsageKeys()
			}
		}
	})
}

// activeUsageKeys lists the accounts the periodic refresh targets.
func (s *ProviderUsage) activeUsageKeys() []providerUsageKey {
	targets, _ := s.targets(c.ProviderUsageRefresh{})
	keys := make([]providerUsageKey, len(targets))
	for i, target := range targets {
		keys[i] = target.key
	}
	return keys
}

// schedule returns the polling interval for the active accounts and how long to
// wait before the next refresh: the interval, or sooner when a window resets.
// The interval shortens while any active window is close to its limit.
func (s *ProviderUsage) schedule(keys []providerUsageKey, now time.Time) (time.Duration, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	interval := providerUsageInterval
	wait := interval
	for _, key := range keys {
		value, ok := s.cache[key]
		if !ok || value.Status != "ok" {
			continue
		}
		for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
			if window == nil || window.ResetsAt == nil || !window.ResetsAt.After(now) {
				continue
			}
			if window.Low() {
				interval = providerUsageLowInterval
			}
			wait = min(wait, window.ResetsAt.Sub(now)+providerUsageResetGrace)
		}
	}
	return interval, min(wait, interval)
}

// providerUsageExpired reports a reading with a window that has already reset,
// so its percentages no longer describe the current window.
func providerUsageExpired(value c.ProviderAccountUsage, now time.Time) bool {
	for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
		if window != nil && window.ResetsAt != nil && !window.ResetsAt.After(now) {
			return true
		}
	}
	return false
}

func (s *ProviderUsage) Started() bool { return s.started.Load() }
func (s *ProviderUsage) ReportActivity(_ c.ProviderBackgroundActivity) error {
	active := s.policy.ShouldRefresh()
	if !s.active.Swap(active) && active {
		s.worker(func() { _ = s.autoRefresh(c.ProviderUsageRefresh{}, 5*time.Minute) })
	}
	return nil
}

func (s *ProviderUsage) worker(work func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.workers.Go(work)
	}
}

func (s *ProviderUsage) Close() {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.workers.Wait()
}

// autoRefresh is the entry point of every read the user did not ask for, except
// the first one of Start. Turning them off leaves that one, opening the usage
// panel and its buttons.
func (s *ProviderUsage) autoRefresh(input c.ProviderUsageRefresh, age time.Duration) error {
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil || !settings.AutoRefreshUsage {
		return err
	}
	_, err = s.refresh(s.ctx, input, age)
	return err
}

// RefreshActive reads the active accounts whose reading is due. Start makes the
// first read itself, and an SSH host, which shows no usage, never starts.
func (s *ProviderUsage) RefreshActive() {
	if !s.Started() {
		return
	}
	s.worker(func() { _ = s.autoRefresh(c.ProviderUsageRefresh{}, providerUsageInterval) })
}

func (s *ProviderUsage) RefreshAccount(instance string, account *string) error {
	s.mu.Lock()
	s.selected[providerQuotaKey(instance, account)] = true
	s.mu.Unlock()
	return s.autoRefresh(c.ProviderUsageRefresh{ProviderInstanceID: &instance, AccountID: &account}, 0)
}

func (s *ProviderUsage) RefreshInstance(instance string) error {
	return s.autoRefresh(c.ProviderUsageRefresh{ProviderInstanceID: &instance}, 0)
}

func (s *ProviderUsage) RefreshAllAccounts(instance string) error {
	s.Invalidate(instance)
	return s.autoRefresh(c.ProviderUsageRefresh{ProviderInstanceID: &instance, AllAccounts: true}, 0)
}

// Invalidate drops results from queries that began with an older configuration
// or older credentials, and tells the desktop to drop them, since no new read
// may follow. Waiting callers still receive their task completion.
func (s *ProviderUsage) Invalidate(instance string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.running, func(key providerUsageKey, task *providerUsageFetch) bool {
		if key.instance != instance {
			return false
		}
		task.cancel()
		return true
	})
	maps.DeleteFunc(s.cache, func(key providerUsageKey, value c.ProviderAccountUsage) bool {
		if key.instance != instance {
			return false
		}
		_, _ = s.events.Publish(c.RuntimeEvent{Type: "provider.accountUsage.updated", ProviderUsage: &c.ProviderAccountUsage{
			ProviderInstanceID: value.ProviderInstanceID, Provider: value.Provider, AccountID: value.AccountID, Status: c.ProviderUsageUnread, UpdatedAt: time.Now().UTC()}})
		return true
	})
	maps.DeleteFunc(s.codexLimits, func(key providerUsageKey, _ map[string]any) bool { return key.instance == instance })
}

// RemoveAccount stops collection against a credential before the account owner
// deletes it. A late result cannot recreate a deleted account's cache entry.
func (s *ProviderUsage) RemoveAccount(instance, account string) {
	key := providerUsageKey{instance: instance, account: account}
	s.mu.Lock()
	defer s.mu.Unlock()
	if task := s.running[key]; task != nil {
		task.cancel()
		delete(s.running, key)
	}
	delete(s.cache, key)
	delete(s.codexLimits, key)
	delete(s.completed, key)
}

func (s *ProviderUsage) Handle(ctx context.Context, request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind != "local" {
			return nil, errors.New("Remote Provider usage is unavailable.")
		}
	}
	switch request.Method {
	case "provider.accounts.usage.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		s.RefreshActive()
		return s.values()
	case "provider.accounts.usage.refresh":
		input, err := c.ParseProviderUsageRefresh(request.Params)
		if err != nil {
			return nil, err
		}
		return s.refresh(ctx, input, 0)
	case "provider.accounts.usage.consumeCodexReset":
		input, err := c.ParseCodexResetCreditInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.consume(ctx, input)
	}
	return nil, errors.New("Unsupported Provider usage request.")
}

func providerQuotaKey(instance string, account *string) providerUsageKey {
	key := providerUsageKey{instance: instance}
	if account != nil {
		key.account = *account
	}
	return key
}

func (s *ProviderUsage) targets(input c.ProviderUsageRefresh) ([]providerUsageTarget, error) {
	configs, err := s.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	targets := []providerUsageTarget{}
	for _, config := range configs {
		if !config.Enabled || !c.ProviderReportsUsage(config.Kind) ||
			(input.ProviderInstanceID != nil && *input.ProviderInstanceID != config.InstanceID) {
			continue
		}
		var ids []*string
		switch {
		case input.AllAccounts:
			accounts, err := s.storage.ListProviderAccounts(config.InstanceID)
			if err != nil {
				return nil, err
			}
			ids = []*string{nil}
			for _, account := range accounts {
				ids = append(ids, &account.Summary.AccountID)
			}
		case input.AccountID != nil:
			ids = []*string{*input.AccountID}
		default:
			account, err := s.accounts.executions.ActiveAccountID(config.InstanceID)
			if err != nil {
				return nil, err
			}
			ids = []*string{account}
		}
		for _, account := range ids {
			targets = append(targets, providerUsageTarget{providerQuotaKey(config.InstanceID, account), config, account})
		}
	}
	return targets, nil
}

func (s *ProviderUsage) values() ([]c.ProviderAccountUsage, error) {
	targets, err := s.targets(c.ProviderUsageRefresh{AllAccounts: true})
	if err != nil {
		return nil, err
	}
	available := make(map[providerUsageKey]bool, len(targets))
	for _, target := range targets {
		available[target.key] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.completed, func(key providerUsageKey, _ providerResetCompletion) bool { return !available[key] })
	maps.DeleteFunc(s.cache, func(key providerUsageKey, _ c.ProviderAccountUsage) bool { return !available[key] })
	maps.DeleteFunc(s.codexLimits, func(key providerUsageKey, _ map[string]any) bool { return !available[key] })
	values := make([]c.ProviderAccountUsage, 0, len(s.cache))
	for _, target := range targets {
		if value, ok := s.cache[target.key]; ok {
			values = append(values, value)
		}
	}
	return values, nil
}

func (s *ProviderUsage) refresh(ctx context.Context, input c.ProviderUsageRefresh, age time.Duration) ([]c.ProviderAccountUsage, error) {
	targets, err := s.targets(input)
	if err != nil {
		return nil, err
	}
	work := make([]<-chan struct{}, 0, len(targets))
	for _, target := range targets {
		if done := s.beginFetch(target, age); done != nil {
			work = append(work, done)
		}
	}
	for _, done := range work {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
	}
	return s.values()
}

func (s *ProviderUsage) beginFetch(target providerUsageTarget, age time.Duration) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if current := s.running[target.key]; current != nil {
		return current.done
	}
	previous, cached := s.cache[target.key]
	if !s.targetStillOwned(target) || !s.targetSignedIn(target) {
		return nil
	}
	if cached && time.Since(previous.UpdatedAt) < age && !providerUsageExpired(previous, time.Now()) {
		return nil
	}
	fetchContext, cancel := context.WithCancel(s.ctx)
	task := &providerUsageFetch{done: make(chan struct{}), cancel: cancel}
	now := time.Now().UTC()
	s.running[target.key] = task
	fetching := previous
	if fetching.Status != "ok" {
		fetching = c.ProviderAccountUsage{ProviderInstanceID: target.key.instance, Provider: target.config.Kind, AccountID: target.account, Error: previous.Error}
	}
	fetching.Status, fetching.UpdatedAt = "fetching", now
	s.publish(fetching)
	s.workers.Go(func() {
		defer cancel()
		var value c.ProviderAccountUsage
		var limits map[string]any
		var transient bool
		select {
		case s.collectors <- struct{}{}:
			value, limits, transient = s.fetch(fetchContext, target)
			<-s.collectors
		case <-fetchContext.Done():
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		defer close(task.done)
		if s.running[target.key] != task {
			return
		}
		delete(s.running, target.key)
		if s.closed || s.ctx.Err() != nil || !s.targetStillOwned(target) {
			return
		}
		if !s.targetSignedIn(target) {
			// The CLI changed accounts meanwhile, so the reading may be the other's.
			if previous.Status == "ok" {
				s.publish(previous)
			} else {
				delete(s.cache, target.key)
			}
			return
		}
		// A transient failure keeps the last good reading on screen. Its old
		// timestamp keeps it due, so the next poll retries it.
		if transient && previous.Status == "ok" {
			kept := previous
			kept.Error = value.Error
			value = kept
		}
		if current := s.cache[target.key]; current.Status == "ok" && current.UpdatedAt.After(now) {
			if value.PlanType != nil {
				current.PlanType = value.PlanType
			}
			if value.ResetCredits != nil {
				current.ResetCredits = withQuotaOffer(*value.ResetCredits, current.Session, current.Weekly)
			}
			value = current
		} else if limits != nil {
			s.codexLimits[target.key] = limits
		}
		s.publish(value)
	})
	return task.done
}

// publish requires the quota mutex so event order matches cache order.
func (s *ProviderUsage) publish(value c.ProviderAccountUsage) {
	key := providerQuotaKey(value.ProviderInstanceID, value.AccountID)
	previous := s.cache[key]
	s.cache[key] = value
	_, _ = s.events.Publish(c.RuntimeEvent{Type: "provider.accountUsage.updated", ProviderUsage: &value})
	now := time.Now()
	resets, exhausted := ProviderUsageExhausted(value, now)
	reached := providerUsageHadRoom(previous, now) && !s.selected[key]
	if value.Status == "ok" && value.Error == nil {
		delete(s.selected, key)
	}
	if exhausted && s.accounts != nil {
		// An account found out of room waits before switching reaches it,
		// and with automatic switching the default moves on before new work
		// fails there.
		go func() {
			if err := s.accounts.UsageExhausted(value.ProviderInstanceID, value.AccountID, resets, reached); err != nil && !errors.Is(err, errUnsupportedAccounts) {
				log.Printf("Provider account limit was not recorded: %v", err)
			}
		}()
	} else if value.Status == "ok" && value.Error == nil && s.accounts != nil && providerUsageFull(previous) && !providerUsageFull(value) {
		// The windows that had run out have room again, as after a reset
		// credit. Room alone does not lift a limit: a Turn can reach one these
		// windows do not show.
		go func() {
			if err := s.accounts.LimitLifted(value.ProviderInstanceID, value.AccountID); err != nil {
				log.Printf("Provider account limit was not cleared: %v", err)
			}
		}()
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// providerUsageFull reports a window with no room left.
func providerUsageFull(value c.ProviderAccountUsage) bool {
	return slices.ContainsFunc([]*c.ProviderUsageWindow{value.Session, value.Weekly}, func(window *c.ProviderUsageWindow) bool {
		return window != nil && window.UsedPercent >= 100
	})
}

// providerUsageHadRoom reports a reading whose windows all had room left.
func providerUsageHadRoom(value c.ProviderAccountUsage, now time.Time) bool {
	value.Status, value.Error = "ok", nil
	_, exhausted := ProviderUsageExhausted(value, now)
	return (value.Session != nil || value.Weekly != nil) && !exhausted
}

func (s *ProviderUsage) ingestCodexLimits(config c.ProviderInstanceConfig, account *string, raw json.RawMessage) {
	if s == nil {
		return
	}
	var params struct{ RateLimits map[string]any }
	if json.Unmarshal(raw, &params) != nil || params.RateLimits == nil {
		return
	}
	// Some models have limits of their own, which are not the account's.
	if id := chatProviderString(params.RateLimits, "limitId"); id != "" && id != "codex" {
		return
	}
	key := providerQuotaKey(config.InstanceID, account)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.targetStillOwned(providerUsageTarget{key, config, account}) {
		return
	}
	limits := mergeCodexLimits(s.codexLimits[key], params.RateLimits)
	session, weekly := codexQuotaWindows(limits)
	if session == nil && weekly == nil {
		return
	}
	s.codexLimits[key] = limits
	value := s.cache[key]
	value.ProviderInstanceID, value.Provider, value.AccountID = key.instance, config.Kind, account
	value.Session, value.Weekly = session, weekly
	value.Status, value.UpdatedAt, value.Error = "ok", time.Now().UTC(), nil
	if value.ResetCredits != nil {
		value.ResetCredits = withQuotaOffer(*value.ResetCredits, session, weekly)
	}
	s.publish(value)
}

// limitsReset tells when an account that used up its limits can go on. It is
// zero when that is not known.
func (s *ProviderUsage) limitsReset(instance string, account *string) time.Time {
	var resets time.Time
	if s == nil {
		return resets
	}
	s.mu.Lock()
	value := s.cache[providerQuotaKey(instance, account)]
	s.mu.Unlock()
	for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
		if window == nil || window.UsedPercent < 100 {
			continue
		}
		if window.ResetsAt == nil {
			return time.Time{}
		}
		if window.ResetsAt.After(resets) {
			resets = *window.ResetsAt
		}
	}
	return resets
}

// refreshAfterTurn reads the account again once a Turn has used some of its
// limits, for the Providers that do not report them in the Turn.
func (s *ProviderUsage) refreshAfterTurn(instance string, account *string) {
	// An SSH host never starts its scheduler, and nothing there shows usage.
	if s == nil || !s.Started() {
		return
	}
	s.worker(func() {
		_ = s.autoRefresh(c.ProviderUsageRefresh{ProviderInstanceID: &instance, AccountID: &account}, 30*time.Second)
	})
}

func (s *ProviderUsage) targetStillOwned(target providerUsageTarget) bool {
	configs, err := s.storage.ListProviders()
	if err != nil || !slices.ContainsFunc(configs, func(config c.ProviderInstanceConfig) bool {
		return config.Enabled && config.InstanceID == target.key.instance && reflect.DeepEqual(config, target.config)
	}) {
		return false
	}
	if target.account == nil {
		return true
	}
	account, err := s.storage.GetProviderAccount(*target.account)
	return err == nil && account != nil && account.Summary.ProviderInstanceID == target.key.instance
}

// targetSignedIn reports an account whose usage can be read. Where the CLI has one
// sign-in, only the account it is signed in to has a new reading; the others keep
// their last one.
func (s *ProviderUsage) targetSignedIn(target providerUsageTarget) bool {
	if !c.ProviderSharesLogin(target.config.Kind) {
		return true
	}
	active, err := s.accounts.executions.ActiveAccountID(target.config.InstanceID)
	return err == nil && rotationKey(active) == rotationKey(target.account)
}

// fetch reads one account's quota, with the limits as Codex reported them, and
// tells whether a failure was transient.
func (s *ProviderUsage) fetch(parent context.Context, target providerUsageTarget) (c.ProviderAccountUsage, map[string]any, bool) {
	value := c.ProviderAccountUsage{ProviderInstanceID: target.key.instance, Provider: target.config.Kind, AccountID: target.account, UpdatedAt: time.Now().UTC(), Status: "ok"}
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	var limits map[string]any
	execution, err := s.accounts.ResolveExecution(target.config, &target.account)
	if err == nil {
		switch target.config.Kind {
		case "codex":
			limits, err = s.readCodexUsage(ctx, execution, &value)
		case "claude":
			err = s.readClaudeUsage(ctx, execution, &value)
		case "antigravity":
			err = s.readAntigravityUsage(ctx, execution, &value)
		case "grok":
			err = s.readGrokUsage(ctx, execution, &value)
		}
	}
	if err != nil {
		value.Status = "error"
		if errors.Is(err, errProviderUsageUnavailable) {
			value.Status = "unavailable"
		}
		message := strings.TrimSpace(err.Error())
		value.Error = &message
	}
	return value, limits, err != nil && providerUsageTransient(err)
}

var errProviderUsageUnavailable = errors.New("Provider account quota is unavailable.")
