package runtimeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// ReportProviderBackgroundActivity accepts the host's aggregate window activity,
// matching Main's detached-window override; one view's focus is not sufficient.
func (client *Client) ReportProviderBackgroundActivity(ctx context.Context, activity c.ProviderBackgroundActivity) error {
	return client.providerBackgroundRequest(ctx, "provider.backgroundActivity.report", activity)
}

// UpdateProviderHostPower is for the native host's power/lock event owner only.
func (client *Client) UpdateProviderHostPower(ctx context.Context, host c.ProviderHostPowerState) error {
	if client.supervisor != nil {
		return client.supervisor.connection.UpdateProviderHostPower(ctx, host)
	}
	return client.providerBackgroundRequest(ctx, "provider.hostPower.update", host)
}
func (client *Client) providerBackgroundRequest(ctx context.Context, method string, input any) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	value, err := c.ParseProviderBackgroundRequest(method, raw)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, method, value, &result); err != nil {
		return err
	}
	if !bytes.Equal(bytes.TrimSpace(result), []byte("null")) {
		return errors.New("Provider background response must be null")
	}
	return nil
}
func (owner *Connection) ReportProviderBackgroundActivity(ctx context.Context, activity c.ProviderBackgroundActivity) error {
	client, err := owner.Require(ctx)
	if err != nil {
		return err
	}
	return client.ReportProviderBackgroundActivity(ctx, activity)
}

// UpdateProviderHostPower stores the host's current state and sends only to the
// currently bound client. Ready replays the latest value, never queued reports.
func (owner *Connection) UpdateProviderHostPower(ctx context.Context, host c.ProviderHostPowerState) error {
	raw, err := json.Marshal(host)
	if err != nil {
		return err
	}
	validated, err := c.ParseProviderHostPowerState(raw)
	if err != nil {
		return err
	}
	owner.mu.Lock()
	if owner.closed {
		owner.mu.Unlock()
		return nil
	}
	owner.hostPower = validated
	client := owner.client
	if client == nil {
		owner.mu.Unlock()
		return nil
	}
	wait, err := client.beginHostPower(ctx, *validated)
	owner.mu.Unlock()
	if err != nil {
		return err
	}
	return wait()
}

func (client *Client) beginHostPower(ctx context.Context, host c.ProviderHostPowerState) (func() error, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	wait, err := client.beginRequest(ctx, "provider.hostPower.update", host)
	if err != nil {
		cancel()
		return nil, err
	}
	return func() error {
		defer cancel()
		var response json.RawMessage
		if err := wait(&response); err != nil {
			return err
		}
		if !bytes.Equal(bytes.TrimSpace(response), []byte("null")) {
			return errors.New("Provider background response must be null")
		}
		return nil
	}, nil
}
