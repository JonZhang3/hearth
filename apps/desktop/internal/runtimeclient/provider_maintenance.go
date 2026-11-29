package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// PrepareProviderMaintenance only requests a preview; the native window owner
// must obtain confirmation before passing its resolution to Execute.
func (client *Client) PrepareProviderMaintenance(ctx context.Context, input c.ProviderMaintenancePrepareInput) (*c.ProviderMaintenancePreview, error) {
	raw, err := client.providerMaintenanceRequest(ctx, "provider.maintenance.prepare", c.ProviderMaintenancePrepareParams{Input: input}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderMaintenancePreview(raw)
}

// ExecuteProviderMaintenance preserves Main's 610-second request deadline. It
// never retries: a timeout does not establish whether the installer finished.
func (client *Client) ExecuteProviderMaintenance(ctx context.Context, resolutionID string) (*c.ProviderMaintenanceResult, error) {
	raw, err := client.providerMaintenanceRequest(ctx, "provider.maintenance.execute", c.ProviderMaintenanceExecuteParams{ResolutionID: resolutionID}, 610*time.Second)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderMaintenanceResult(raw)
}
func (client *Client) providerMaintenanceRequest(ctx context.Context, method string, input any, timeout time.Duration) (json.RawMessage, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderMaintenanceRequest(method, raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result json.RawMessage
	err = client.Request(ctx, method, value, &result)
	return result, err
}
func (owner *Connection) PrepareProviderMaintenance(ctx context.Context, input c.ProviderMaintenancePrepareInput) (*c.ProviderMaintenancePreview, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.PrepareProviderMaintenance(ctx, input)
}
func (owner *Connection) ExecuteProviderMaintenance(ctx context.Context, resolutionID string) (*c.ProviderMaintenanceResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ExecuteProviderMaintenance(ctx, resolutionID)
}
