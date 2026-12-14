package runtimeclient

import (
	"context"
	"encoding/json"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// GetOpenCodeProviders reads the Providers of a local OpenCode instance's
// global configuration.
func (client *Client) GetOpenCodeProviders(ctx context.Context, instanceID string) (*c.OpenCodeProvidersDocument, error) {
	return client.openCodeProvidersRequest(ctx, c.OpenCodeProvidersGetMethod, c.OpenCodeProvidersGetParams{InstanceID: instanceID})
}

// SaveOpenCodeProvider replaces the Provider editID of the configuration read
// at revision with provider, removes it when provider is nil, or adds provider
// when editID is empty.
func (client *Client) SaveOpenCodeProvider(ctx context.Context, instanceID, revision, editID string, provider *c.CustomProvider) (*c.OpenCodeProvidersDocument, error) {
	if provider != nil {
		if err := c.ValidateCustomProviders([]c.CustomProvider{*provider}); err != nil {
			return nil, err
		}
	}
	return client.openCodeProvidersRequest(ctx, c.OpenCodeProvidersSaveMethod, c.OpenCodeProvidersSaveParams{InstanceID: instanceID, Revision: revision, EditID: editID, Provider: provider})
}

// TestOpenCodeProvider asks OpenCode to answer through provider without
// saving it. The wait outlasts the Runtime's own limit.
func (client *Client) TestOpenCodeProvider(ctx context.Context, instanceID string, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
	if err := c.ValidateCustomProviders([]c.CustomProvider{provider}); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var result c.ProviderConnectionTestResult
	if err := client.Request(ctx, c.OpenCodeProvidersTestMethod, c.OpenCodeProvidersTestParams{InstanceID: instanceID, Provider: provider}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// OpenCodeProvidersCatalog lists the Providers the instance's OpenCode
// includes. OpenCode starts a server to answer, so the wait is long.
func (client *Client) OpenCodeProvidersCatalog(ctx context.Context, instanceID string) (*c.OpenCodeProvidersCatalog, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var result c.OpenCodeProvidersCatalog
	if err := client.Request(ctx, c.OpenCodeProvidersCatalogMethod, c.OpenCodeProvidersGetParams{InstanceID: instanceID}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (owner *Connection) OpenCodeProvidersCatalog(ctx context.Context, instanceID string) (*c.OpenCodeProvidersCatalog, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.OpenCodeProvidersCatalog(ctx, instanceID)
}

func (client *Client) openCodeProvidersRequest(ctx context.Context, method string, input any) (*c.OpenCodeProvidersDocument, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, method, input, &result); err != nil {
		return nil, err
	}
	var document c.OpenCodeProvidersDocument
	if err := json.Unmarshal(result, &document); err != nil {
		return nil, err
	}
	return &document, nil
}

func (owner *Connection) GetOpenCodeProviders(ctx context.Context, instanceID string) (*c.OpenCodeProvidersDocument, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetOpenCodeProviders(ctx, instanceID)
}

func (owner *Connection) SaveOpenCodeProvider(ctx context.Context, instanceID, revision, editID string, provider *c.CustomProvider) (*c.OpenCodeProvidersDocument, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.SaveOpenCodeProvider(ctx, instanceID, revision, editID, provider)
}

func (owner *Connection) TestOpenCodeProvider(ctx context.Context, instanceID string, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.TestOpenCodeProvider(ctx, instanceID, provider)
}
