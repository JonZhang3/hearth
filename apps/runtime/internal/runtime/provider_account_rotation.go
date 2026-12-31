package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// providerAccountCooldown is how long an account that reached its limit
// waits when the Provider does not say when the limit resets.
const providerAccountCooldown = 5 * time.Hour

func (r *ProviderAccountRuntime) accountConfig(instance string) (c.ProviderInstanceConfig, error) {
	configs, err := r.storage.ListProviders()
	if err != nil {
		return c.ProviderInstanceConfig{}, err
	}
	for _, config := range configs {
		if config.InstanceID == instance {
			if _, ok := providerAccountLayoutOf(config.Kind); !ok {
				return c.ProviderInstanceConfig{}, unsupportedAccounts()
			}
			return config, nil
		}
	}
	return c.ProviderInstanceConfig{}, errors.New("Provider instance does not exist.")
}

// rename names an account in Hearth; the name its sign-in gives it stays.
func (r *ProviderAccountRuntime) rename(input c.ProviderAccountRenameInput) (*c.ProviderAccountState, error) {
	value, err := r.queue.Run(input.ProviderInstanceID, func() (any, error) {
		config, err := r.accountConfig(input.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		r.executions.mu.Lock()
		account, err := r.storage.GetProviderAccount(input.AccountID)
		removing := r.executions.removing[input.AccountID]
		r.executions.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if account == nil || removing || account.Summary.ProviderInstanceID != input.ProviderInstanceID {
			return nil, errors.New("Provider account does not exist.")
		}
		if input.Name == nil && account.Summary.Email == "" && config.Kind != "pi" && !c.ProviderSharesLogin(config.Kind) {
			// Nothing else names an account that signed in with an API key.
			return r.snapshots.Snapshot(config)
		}
		account.Summary.Name = input.Name
		if _, err := r.storage.SaveProviderAccount(*account); err != nil {
			return nil, err
		}
		return r.snapshots.Snapshot(config)
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProviderAccountState), nil
}

// arrange stores the order switching tries accounts in and which it skips.
// It names every account of the instance, the Provider's own sign-in
// included, so no account is left out of the order by a stale list.
func (r *ProviderAccountRuntime) arrange(input c.ProviderAccountRotationInput) (*c.ProviderAccountState, error) {
	value, err := r.queue.Run(input.ProviderInstanceID, func() (any, error) {
		config, err := r.accountConfig(input.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		accounts, err := r.storage.ListProviderAccounts(input.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		expected := map[string]bool{"": true}
		for _, account := range accounts {
			expected[account.Summary.AccountID] = true
		}
		if len(input.Entries) != len(expected) {
			return nil, errors.New("Provider accounts changed. Try again.")
		}
		for _, entry := range input.Entries {
			key := ""
			if entry.AccountID != nil {
				key = *entry.AccountID
			}
			if !expected[key] {
				return nil, errors.New("Provider accounts changed. Try again.")
			}
		}
		r.rotationMu.Lock()
		err = r.storage.SaveProviderAccountArrangement(input.ProviderInstanceID, input.Entries)
		r.rotationMu.Unlock()
		if err != nil {
			return nil, err
		}
		return r.snapshots.Snapshot(config)
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProviderAccountState), nil
}

// ProviderAccountLimit is what reaching an account's limit did.
type ProviderAccountLimit struct {
	// Switched is set when the instance moved to Next, which new work and
	// the work that reached the limit continue on.
	Switched bool
	Next     *string
	// Exhausted is set when switching found no account to move to;
	// EarliestReset is then when the first one can be used again.
	Exhausted     bool
	EarliestReset *string
}

// LimitReached records that account reached its usage limit until resetsAt,
// or for providerAccountCooldown when the Provider gave no time. With
// automatic switching it finds the next account in the rotation that is
// signed in, not paused, and not waiting for its own limit: work that reached
// the limit continues there, and so does new work if the limited account was
// the default. Switching never moves back on its own. backend is the model
// provider the work ran on, which an account of Pi must be signed in to.
//
// A sign-in holds the instance's queue for as long as the person takes, and
// failed work waits here to say what happens next, so this never joins it.
func (r *ProviderAccountRuntime) LimitReached(instance string, account *string, resetsAt *string, backend string) (ProviderAccountLimit, error) {
	config, err := r.accountConfig(instance)
	if err != nil {
		return ProviderAccountLimit{}, err
	}
	if config.Kind == "pi" && backend != "" && !r.holdsBackend(config, account, backend) {
		// The model's key comes from Pi's own settings or the environment,
		// which every account shares: the limit is not the account's.
		return ProviderAccountLimit{}, nil
	}
	now := time.Now().UTC()
	key := rotationKey(account)
	changed, err := r.coolDown(instance, key, resetsAt, now)
	if err != nil {
		return ProviderAccountLimit{}, err
	}
	var limit ProviderAccountLimit
	moved := false
	if config.AutomaticAccountSwitching() && r.rotates(config, account) {
		if limit, err = r.next(config, key, now, backend); err != nil {
			return ProviderAccountLimit{}, err
		}
		if limit.Switched {
			if moved, err = r.executions.moveSelection(instance, account, limit.Next); err != nil {
				return ProviderAccountLimit{}, err
			}
		}
	}
	if moved {
		r.selection.refreshSelected(instance, limit.Next)
	}
	if changed || moved {
		r.changed(instance)
	}
	return limit, nil
}

// UsageExhausted records an account whose usage reading shows no room. reached
// is set when the reading saw the room run out: new work then moves on as it
// does for LimitReached. An account that was already out of room when it
// became the default stays, since the person may have more than its windows show.
func (r *ProviderAccountRuntime) UsageExhausted(instance string, account *string, resetsAt *string, reached bool) error {
	if reached {
		_, err := r.LimitReached(instance, account, resetsAt, "")
		return err
	}
	if _, err := r.accountConfig(instance); err != nil {
		return err
	}
	changed, err := r.coolDown(instance, rotationKey(account), resetsAt, time.Now().UTC())
	if changed && err == nil {
		r.changed(instance)
	}
	return err
}

// coolDown records when an account that reached its limit can be used again,
// and reports whether that changed.
func (r *ProviderAccountRuntime) coolDown(instance, key string, resetsAt *string, now time.Time) (bool, error) {
	r.rotationMu.Lock()
	defer r.rotationMu.Unlock()
	rows, err := r.storage.ListProviderAccountRotation(instance)
	if err != nil {
		return false, err
	}
	until, known := now.Add(providerAccountCooldown), false
	if resetsAt != nil {
		if at, err := time.Parse(time.RFC3339Nano, *resetsAt); err == nil && at.After(now) {
			until, known = at.UTC(), true
		}
	}
	text := until.Format("2006-01-02T15:04:05.000Z")
	placed := false
	for _, row := range rows {
		if row.key != key {
			continue
		}
		placed = true
		if row.cooldownUntil == nil {
			continue
		}
		// A limit seen again keeps the time it was first given, unless the
		// Provider now says when it ends. A time that has passed belonged to
		// an earlier limit.
		if at, err := time.Parse(time.RFC3339Nano, *row.cooldownUntil); !known && err == nil && at.After(now) || *row.cooldownUntil == text {
			return false, nil
		}
	}
	if !placed {
		// A stored row places its account in the rotation, so an account
		// limited before the order was ever arranged first fixes the order it
		// has, or it would move to the front.
		accounts, err := r.storage.ListProviderAccounts(instance)
		if err != nil {
			return false, err
		}
		order := providerAccountRotation(rows, accounts, now)
		entries := make([]c.ProviderAccountArrangement, len(order))
		for i, entry := range order {
			entries[i] = c.ProviderAccountArrangement{AccountID: entry.AccountID, Paused: entry.Paused}
		}
		if err := r.storage.SaveProviderAccountArrangement(instance, entries); err != nil {
			return false, err
		}
	}
	return true, r.storage.SaveProviderAccountCooldown(instance, key, &text)
}

// LimitLifted lets an account be used again before the time its limit was
// recorded to end, as when the Provider reports room or it signed in anew.
func (r *ProviderAccountRuntime) LimitLifted(instance string, account *string) error {
	key := rotationKey(account)
	r.rotationMu.Lock()
	rows, err := r.storage.ListProviderAccountRotation(instance)
	waiting := slices.ContainsFunc(rows, func(row providerAccountRotationRow) bool { return row.key == key && row.cooldownUntil != nil })
	if err == nil && waiting {
		err = r.storage.SaveProviderAccountCooldown(instance, key, nil)
	}
	r.rotationMu.Unlock()
	if err == nil && waiting {
		r.changed(instance)
	}
	return err
}

// holdsBackend reports a Pi account signed in to a model provider.
func (r *ProviderAccountRuntime) holdsBackend(config c.ProviderInstanceConfig, account *string, backend string) bool {
	path := providerPiAgentDir(config, r.executions.home, r.executions.cwd)
	if account != nil {
		stored, err := r.storage.GetProviderAccount(*account)
		if err != nil || stored == nil {
			return false
		}
		path = stored.AuthPath
	}
	return slices.Contains(readPiBackends(filepath.Join(path, "auth.json")), backend)
}

// changed tells the desktop an instance's accounts changed without a request
// of its own.
func (r *ProviderAccountRuntime) changed(instance string) {
	if r.onChange != nil {
		r.onChange(instance)
	}
}

// rotates reports an account whose limit switching can work around. Claude
// that runs on a key or a backend of its environment does not run on an
// account: its work stays where the person sent it. An account ignores those
// it only inherits.
func (r *ProviderAccountRuntime) rotates(config c.ProviderInstanceConfig, account *string) bool {
	if config.Kind != "claude" {
		// A shared sign-in belongs to everything on the computer: only the
		// person changes it.
		return !c.ProviderSharesLogin(config.Kind)
	}
	names, inherited := claudeBackendVariables, map[string]string(nil)
	if account == nil {
		names, inherited = append([]string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}, names...), r.executions.environment()
	}
	return !slices.ContainsFunc(names, func(name string) bool { return providerVariableConfigured(name, config, inherited) })
}

// next finds the account after from in the rotation that can work now. A Pi
// account can only when it is signed in to backend, if one is given.
func (r *ProviderAccountRuntime) next(config c.ProviderInstanceConfig, from string, now time.Time, backend string) (ProviderAccountLimit, error) {
	accounts, err := r.storage.ListProviderAccounts(config.InstanceID)
	if err != nil {
		return ProviderAccountLimit{}, err
	}
	rows, err := r.storage.ListProviderAccountRotation(config.InstanceID)
	if err != nil {
		return ProviderAccountLimit{}, err
	}
	order := providerAccountRotation(rows, accounts, now)
	start := slices.IndexFunc(order, func(entry c.ProviderAccountRotationEntry) bool { return rotationKey(entry.AccountID) == from })
	layout, _ := providerAccountLayoutOf(config.Kind)
	paths := map[string]string{}
	for _, account := range accounts {
		paths[account.Summary.AccountID] = account.AuthPath
	}
	var earliest *string
	for step := 1; step < len(order); step++ {
		entry := order[(start+step+len(order))%len(order)]
		if entry.Paused {
			continue
		}
		if entry.CooldownUntil != nil {
			if earliest == nil || *entry.CooldownUntil < *earliest {
				value := *entry.CooldownUntil
				earliest = &value
			}
			continue
		}
		key := rotationKey(entry.AccountID)
		r.executions.mu.Lock()
		removing := key != "" && r.executions.removing[key]
		r.executions.mu.Unlock()
		if removing || !r.signedIn(config, layout, key, paths[key]) {
			continue
		}
		if config.Kind == "pi" && backend != "" && !r.holdsBackend(config, entry.AccountID, backend) {
			continue
		}
		if key != "" {
			if _, err := AssertOwnedProviderAccountPath(r.executions.root, config, key, paths[key]); err != nil {
				continue
			}
		}
		return ProviderAccountLimit{Switched: true, Next: entry.AccountID}, nil
	}
	for _, entry := range order {
		if rotationKey(entry.AccountID) == from && entry.CooldownUntil != nil && (earliest == nil || *entry.CooldownUntil < *earliest) {
			value := *entry.CooldownUntil
			earliest = &value
		}
	}
	return ProviderAccountLimit{Exhausted: true, EarliestReset: earliest}, nil
}

func (r *ProviderAccountRuntime) signedIn(config c.ProviderInstanceConfig, layout providerAccountLayout, key, path string) bool {
	if key == "" {
		system, err := r.executions.ReadSystemAccount(config, r.removal.keychain)
		return err == nil && system.AuthStatus == "authenticated"
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	return layout.signedIn(r.executions, path)
}

func rotationKey(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

// ProviderUsageExhausted reports usage that leaves an account no room to
// work, and when the last window that ran out ends, if known. A window whose
// end has passed since the reading counts as empty, and a reading kept after
// a failed one tells nothing new.
func ProviderUsageExhausted(value c.ProviderAccountUsage, now time.Time) (*string, bool) {
	if value.Status != "ok" || value.Error != nil {
		return nil, false
	}
	var resets *time.Time
	exhausted := false
	for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
		if window == nil || window.UsedPercent < 100 || window.ResetsAt != nil && !window.ResetsAt.After(now) {
			continue
		}
		exhausted = true
		if window.ResetsAt != nil && (resets == nil || window.ResetsAt.After(*resets)) {
			resets = window.ResetsAt
		}
	}
	if !exhausted || resets == nil {
		return nil, exhausted
	}
	text := resets.UTC().Format(time.RFC3339Nano)
	return &text, true
}
