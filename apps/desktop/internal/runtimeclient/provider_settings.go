package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) GetProviderApplicationSettings(ctx context.Context) (*c.ProviderApplicationSettings, error) {
	return client.providerApplicationSettingsRequest(ctx, "provider.applicationSettings.get", struct{}{})
}
func (client *Client) UpdateProviderApplicationSettings(ctx context.Context, patch c.ProviderApplicationSettingsPatch) (*c.ProviderApplicationSettings, error) {
	return client.providerApplicationSettingsRequest(ctx, "provider.applicationSettings.update", c.ProviderApplicationSettingsUpdateInput{Patch: patch})
}
func (client *Client) providerApplicationSettingsRequest(ctx context.Context, method string, input any) (*c.ProviderApplicationSettings, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	normalized, err := c.ParseProviderApplicationSettingsRequest(method, raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, method, normalized, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderApplicationSettings(result)
}
func (owner *Connection) GetProviderApplicationSettings(ctx context.Context) (*c.ProviderApplicationSettings, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetProviderApplicationSettings(ctx)
}
func (owner *Connection) UpdateProviderApplicationSettings(ctx context.Context, patch c.ProviderApplicationSettingsPatch) (*c.ProviderApplicationSettings, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateProviderApplicationSettings(ctx, patch)
}

// ListProviders returns the complete validated settings list in Runtime order.
// Malformed entries fail the whole read instead of silently hiding an account.
func (client *Client) ListProviders(ctx context.Context) ([]c.ProviderSettingsEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, "provider.list", struct{}{}, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderSettingsList(result)
}
func (owner *Connection) ListProviders(ctx context.Context) ([]c.ProviderSettingsEntry, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListProviders(ctx)
}

// RefreshProviders waits for Runtime readiness and release discovery, then
// validates the complete settings list even when refreshing a single instance.
func (client *Client) RefreshProviders(ctx context.Context, instanceID *string) ([]c.ProviderSettingsEntry, error) {
	raw, err := json.Marshal(c.ProviderRefreshParams{InstanceID: instanceID})
	if err != nil {
		return nil, err
	}
	input, err := c.ParseProviderRefreshRequest("provider.refresh", raw)
	if err != nil {
		return nil, err
	}
	// Runtime checks the Agents in turn, and each may take 30 seconds.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, "provider.refresh", input, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderSettingsList(result)
}
func (owner *Connection) RefreshProviders(ctx context.Context, instanceID *string) ([]c.ProviderSettingsEntry, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.RefreshProviders(ctx, instanceID)
}
