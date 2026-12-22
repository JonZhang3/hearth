package main

import (
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Accounts kept out of automatic switching still work: a Provider is only out
// of accounts once its default one waits for its limit too.
func TestProviderIsNotExhaustedWhileItsDefaultAccountWorks(t *testing.T) {
	t.Parallel()
	now := time.Now()
	until := now.Add(time.Hour).UTC().Format(time.RFC3339Nano)
	active, other := "active", "other"
	config := c.ProviderSettingsConfig{AccountSwitching: c.ProviderAccountSwitchingAutomatic}
	for _, test := range []struct {
		active, other *string // When each can work again.
		exhausted     bool
	}{{nil, nil, false}, {nil, &until, false}, {&until, nil, true}} {
		state := c.ProviderAccountState{ActiveAccountID: &active, Accounts: []c.ProviderManagedAccountSummary{{AccountID: active}, {AccountID: other}}, Rotation: []c.ProviderAccountRotationEntry{
			{AccountID: &active, Paused: true, CooldownUntil: test.active},
			{AccountID: &other, Paused: true, CooldownUntil: test.other},
			{Paused: true},
		}}
		if _, exhausted := providerAccountsExhausted(config, state, now); exhausted != test.exhausted {
			t.Fatalf("default waits %v, other waits %v: exhausted = %v", test.active != nil, test.other != nil, exhausted)
		}
	}
}
