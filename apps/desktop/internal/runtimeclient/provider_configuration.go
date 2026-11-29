package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// UpdateProviderSettings does not retry mutations: a disconnected response may
// follow a committed configuration change and completed session disposal.
func (client *Client) UpdateProviderSettings(ctx context.Context, patch c.ProviderSettingsPatch) (*c.ProviderSettingsEntry, error) {
	raw, err := client.providerConfigurationRequest(ctx, "provider.update", c.ProviderConfigurationUpdateParams{Patch: patch})
	if err != nil {
		return nil, err
	}
	return c.ParseProviderSettingsEntry(raw)
}
func (client *Client) DeleteProviderSettings(ctx context.Context, instanceID string) (*c.ProviderConfigurationDeleteResult, error) {
	raw, err := client.providerConfigurationRequest(ctx, "provider.delete", c.ProviderConfigurationDeleteParams{InstanceID: instanceID})
	if err != nil {
		return nil, err
	}
	return c.ParseProviderConfigurationDeleteResult(raw)
}
func (client *Client) providerConfigurationRequest(ctx context.Context, method string, input any) (json.RawMessage, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderConfigurationRequest(method, raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, method, value, &result); err != nil {
		return nil, err
	}
	return result, nil
}
func (owner *Connection) UpdateProviderSettings(ctx context.Context, patch c.ProviderSettingsPatch) (*c.ProviderSettingsEntry, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateProviderSettings(ctx, patch)
}
func (owner *Connection) DeleteProviderSettings(ctx context.Context, instanceID string) (*c.ProviderConfigurationDeleteResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.DeleteProviderSettings(ctx, instanceID)
}
