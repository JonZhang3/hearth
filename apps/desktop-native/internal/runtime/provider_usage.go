package runtime

import (
	"context"
	"encoding/json"
	"errors"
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

const providerUsageInterval = 15 * time.Minute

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
	running         map[providerUsageKey]*providerUsageFetch
	completed       map[providerUsageKey]providerResetCompletion
}

func NewProviderUsage(ctx context.Context, storage *SQLiteStorage, accounts *ProviderAccountRuntime, events *RuntimeEventBus, policy *ProviderBackgroundPolicy) *ProviderUsage {
	lifetime, cancel := context.WithCancel(ctx)
	return &ProviderUsage{ctx: lifetime, cancel: cancel, storage: storage, accounts: accounts, events: events, policy: policy,
		http:       &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		collectors: make(chan struct{}, 4), cache: map[providerUsageKey]c.ProviderAccountUsage{}, running: map[providerUsageKey]*providerUsageFetch{}, completed: map[providerUsageKey]providerResetCompletion{}}
}

func (s *ProviderUsage) Start() {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	s.worker(func() {
		_, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{}, providerUsageInterval)
		tick := time.NewTicker(providerUsageInterval)
		defer tick.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-tick.C:
				if s.policy.ShouldRefresh() {
					_, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{}, providerUsageInterval)
				}
			}
		}
	})
}

func (s *ProviderUsage) Started() bool { return s.started.Load() }
func (s *ProviderUsage) ReportActivity(_ c.ProviderBackgroundActivity) error {
	active := s.policy.ShouldRefresh()
	if !s.active.Swap(active) && active {
		s.worker(func() { _, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{}, 5*time.Minute) })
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

func (s *ProviderUsage) RefreshAccount(instance string, account *string) error {
	_, err := s.refresh(s.ctx, c.ProviderUsageRefresh{ProviderInstanceID: &instance, AccountID: &account}, 0)
	return err
}

func (s *ProviderUsage) RefreshInstance(instance string) error {
	_, err := s.refresh(s.ctx, c.ProviderUsageRefresh{ProviderInstanceID: &instance}, 0)
	return err
}

func (s *ProviderUsage) RefreshAllAccounts(instance string) error {
	s.Invalidate(instance)
	_, err := s.refresh(s.ctx, c.ProviderUsageRefresh{ProviderInstanceID: &instance, AllAccounts: true}, 0)
	return err
}

// Invalidate drops results from queries that began with an older configuration
// or older credentials. Waiting callers still receive their task completion.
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
	maps.DeleteFunc(s.cache, func(key providerUsageKey, _ c.ProviderAccountUsage) bool { return key.instance == instance })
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
		s.worker(func() { _, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{}, providerUsageInterval) })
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
		if !config.Enabled || (config.Kind != "codex" && config.Kind != "claude") ||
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
	if !s.targetStillOwned(target) {
		return nil
	}
	if cached && time.Since(previous.UpdatedAt) < age {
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
		select {
		case s.collectors <- struct{}{}:
			value = s.fetch(fetchContext, target)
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
		if current := s.cache[target.key]; current.Status == "ok" && current.UpdatedAt.After(now) {
			if value.PlanType != nil {
				current.PlanType = value.PlanType
			}
			if value.ResetCredits != nil {
				current.ResetCredits = withQuotaOffer(*value.ResetCredits, current.Session, current.Weekly)
			}
			value = current
		}
		s.publish(value)
	})
	return task.done
}

// publish requires the quota mutex so event order matches cache order.
func (s *ProviderUsage) publish(value c.ProviderAccountUsage) {
	s.cache[providerQuotaKey(value.ProviderInstanceID, value.AccountID)] = value
	_, _ = s.events.Publish(c.RuntimeEvent{Type: "provider.accountUsage.updated", ProviderUsage: &value})
}

func (s *ProviderUsage) ingestCodexLimits(config c.ProviderInstanceConfig, account *string, raw json.RawMessage) {
	if s == nil {
		return
	}
	var params struct{ RateLimits map[string]any }
	if json.Unmarshal(raw, &params) != nil || params.RateLimits == nil {
		return
	}
	session, weekly := codexQuotaWindows(params.RateLimits)
	if session == nil && weekly == nil {
		return
	}
	key := providerQuotaKey(config.InstanceID, account)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.targetStillOwned(providerUsageTarget{key, config, account}) {
		return
	}
	value := s.cache[key]
	value.ProviderInstanceID, value.Provider, value.AccountID = key.instance, config.Kind, account
	value.Session, value.Weekly = session, weekly
	value.Status, value.UpdatedAt, value.Error = "ok", time.Now().UTC(), nil
	if value.ResetCredits != nil {
		value.ResetCredits = withQuotaOffer(*value.ResetCredits, session, weekly)
	}
	s.publish(value)
}

func (s *ProviderUsage) refreshAfterClaudeTurn(instance string, account *string) {
	if s == nil {
		return
	}
	s.worker(func() {
		_, _ = s.refresh(s.ctx, c.ProviderUsageRefresh{ProviderInstanceID: &instance, AccountID: &account}, 30*time.Second)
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

func (s *ProviderUsage) fetch(parent context.Context, target providerUsageTarget) c.ProviderAccountUsage {
	value := c.ProviderAccountUsage{ProviderInstanceID: target.key.instance, Provider: target.config.Kind, AccountID: target.account, UpdatedAt: time.Now().UTC(), Status: "ok"}
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	execution, err := s.accounts.ResolveExecution(target.config, &target.account)
	if err == nil {
		switch target.config.Kind {
		case "codex":
			err = s.readCodexUsage(ctx, execution, &value)
		case "claude":
			err = s.readClaudeUsage(ctx, execution, &value)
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
	return value
}

var errProviderUsageUnavailable = errors.New("Provider account quota is unavailable.")
