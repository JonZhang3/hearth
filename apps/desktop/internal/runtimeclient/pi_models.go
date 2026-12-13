package runtimeclient

import (
	"context"
	"encoding/json"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// GetPiModels reads the models.json of a local Pi instance.
func (client *Client) GetPiModels(ctx context.Context, instanceID string) (*c.PiModelsDocument, error) {
	return client.piModelsRequest(ctx, c.PiModelsGetMethod, c.PiModelsGetParams{InstanceID: instanceID})
}

// SavePiModels replaces the providers of models.json read at revision.
func (client *Client) SavePiModels(ctx context.Context, instanceID, revision string, providers []c.PiModelsProvider) (*c.PiModelsDocument, error) {
	if err := c.ValidatePiModelsProviders(providers); err != nil {
		return nil, err
	}
	return client.piModelsRequest(ctx, c.PiModelsSaveMethod, c.PiModelsSaveParams{InstanceID: instanceID, Revision: revision, Providers: providers})
}

// TestPiModels asks Pi to answer through provider without saving it. Pi may
// retry an unreachable server, so the wait outlasts the Runtime's own limit.
func (client *Client) TestPiModels(ctx context.Context, instanceID string, provider c.PiModelsProvider) (*c.PiModelsTestResult, error) {
	if err := c.ValidatePiModelsProviders([]c.PiModelsProvider{provider}); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var result c.PiModelsTestResult
	if err := client.Request(ctx, c.PiModelsTestMethod, c.PiModelsTestParams{InstanceID: instanceID, Provider: provider}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (client *Client) piModelsRequest(ctx context.Context, method string, input any) (*c.PiModelsDocument, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, method, input, &result); err != nil {
		return nil, err
	}
	var document c.PiModelsDocument
	if err := json.Unmarshal(result, &document); err != nil {
		return nil, err
	}
	return &document, nil
}

func (owner *Connection) GetPiModels(ctx context.Context, instanceID string) (*c.PiModelsDocument, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.GetPiModels(ctx, instanceID)
}

func (owner *Connection) SavePiModels(ctx context.Context, instanceID, revision string, providers []c.PiModelsProvider) (*c.PiModelsDocument, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.SavePiModels(ctx, instanceID, revision, providers)
}

func (owner *Connection) TestPiModels(ctx context.Context, instanceID string, provider c.PiModelsProvider) (*c.PiModelsTestResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.TestPiModels(ctx, instanceID, provider)
}
