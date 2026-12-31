package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// providerAccountTimeout covers a change of accounts, which Runtime answers after it
// checked the Agent again. That check alone may take 30 seconds.
const providerAccountTimeout = time.Minute

// SelectProviderAccount validates the original nullable selection and never
// retries a switch after transport failure; the durable outcome may be unknown.
func (client *Client) SelectProviderAccount(ctx context.Context, input c.ProviderAccountSelectionInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountSelectionInput(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerAccountTimeout)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, "provider.accounts.select", checked, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}

// RemoveProviderAccount does not replay uncertain deletions after reconnect.
func (client *Client) RemoveProviderAccount(ctx context.Context, input c.ProviderAccountTargetInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountTargetInput(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerAccountTimeout)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, "provider.accounts.remove", checked, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}

// AddProviderAccount keeps the original 620-second login deadline and never
// retries a request whose durable outcome is unknown after disconnection.
func (client *Client) AddProviderAccount(ctx context.Context, input c.ProviderAccountAddInput) (*c.ProviderAccountLoginResult, error) {
	raw, _ := json.Marshal(input)
	checked, err := c.ParseProviderAccountAddInput(raw)
	if err != nil {
		return nil, err
	}
	return client.requestAccountLogin(ctx, "provider.accounts.add", checked)
}
func (client *Client) ReauthenticateProviderAccount(ctx context.Context, input c.ProviderAccountTargetInput) (*c.ProviderAccountLoginResult, error) {
	raw, _ := json.Marshal(input)
	checked, err := c.ParseProviderAccountTargetInput(raw)
	if err != nil {
		return nil, err
	}
	return client.requestAccountLogin(ctx, "provider.accounts.reauthenticate", checked)
}
func (client *Client) requestAccountLogin(ctx context.Context, method string, input any) (*c.ProviderAccountLoginResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 620*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := client.Request(ctx, method, input, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginResult(result)
}
func (client *Client) ProviderAccountLoginProgress(ctx context.Context, input c.ProviderAccountMutationInput) (*c.ProviderAccountLoginProgress, error) {
	result, err := client.requestAccountLoginControl(ctx, "provider.accounts.loginProgress", input)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginProgress(result)
}
func (client *Client) requestAccountLoginControl(ctx context.Context, method string, input c.ProviderAccountMutationInput) (json.RawMessage, error) {
	raw, _ := json.Marshal(input)
	checked, err := c.ParseProviderAccountMutationInput(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	err = client.Request(ctx, method, checked, &result)
	return result, err
}

// SetProjectProviderAccount sets the account new work of a Project starts on,
// or lets the Project follow the instance's default again.
func (client *Client) SetProjectProviderAccount(ctx context.Context, input c.ProviderAccountProjectInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountProjectInput(raw)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	if err := client.Request(ctx, "provider.accounts.setProject", checked, &result); err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}
