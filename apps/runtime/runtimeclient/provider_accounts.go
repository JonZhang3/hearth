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
	checked, err := checkInput(input, c.ParseProviderAccountSelectionInput)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerAccountTimeout)
	defer cancel()
	return requestParsed(ctx, client, "provider.accounts.select", checked, c.ParseProviderAccountState)
}

// RemoveProviderAccount does not replay uncertain deletions after reconnect.
func (client *Client) RemoveProviderAccount(ctx context.Context, input c.ProviderAccountTargetInput) (*c.ProviderAccountState, error) {
	checked, err := checkInput(input, c.ParseProviderAccountTargetInput)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, providerAccountTimeout)
	defer cancel()
	return requestParsed(ctx, client, "provider.accounts.remove", checked, c.ParseProviderAccountState)
}

// AddProviderAccount keeps the original 620-second login deadline and never
// retries a request whose durable outcome is unknown after disconnection.
func (client *Client) AddProviderAccount(ctx context.Context, input c.ProviderAccountAddInput) (*c.ProviderAccountLoginResult, error) {
	checked, err := checkInput(input, c.ParseProviderAccountAddInput)
	if err != nil {
		return nil, err
	}
	return client.requestAccountLogin(ctx, "provider.accounts.add", checked)
}
func (client *Client) ReauthenticateProviderAccount(ctx context.Context, input c.ProviderAccountTargetInput) (*c.ProviderAccountLoginResult, error) {
	checked, err := checkInput(input, c.ParseProviderAccountTargetInput)
	if err != nil {
		return nil, err
	}
	return client.requestAccountLogin(ctx, "provider.accounts.reauthenticate", checked)
}
func (client *Client) requestAccountLogin(ctx context.Context, method string, input any) (*c.ProviderAccountLoginResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 620*time.Second)
	defer cancel()
	return requestParsed(ctx, client, method, input, c.ParseProviderAccountLoginResult)
}
func (client *Client) ProviderAccountLoginProgress(ctx context.Context, input c.ProviderAccountMutationInput) (*c.ProviderAccountLoginProgress, error) {
	result, err := client.requestAccountLoginControl(ctx, "provider.accounts.loginProgress", input)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginProgress(result)
}
func (client *Client) requestAccountLoginControl(ctx context.Context, method string, input c.ProviderAccountMutationInput) (json.RawMessage, error) {
	checked, err := checkInput(input, c.ParseProviderAccountMutationInput)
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
	checked, err := checkInput(input, c.ParseProviderAccountProjectInput)
	if err != nil {
		return nil, err
	}
	return requestParsed(ctx, client, "provider.accounts.setProject", checked, c.ParseProviderAccountState)
}
