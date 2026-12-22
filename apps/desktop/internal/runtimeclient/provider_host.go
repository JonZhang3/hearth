package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// RequestHostProvider preserves Main's explicit host envelope and extended
// host-operation timeout. The transport never retries against another host.
func (client *Client) RequestHostProvider(ctx context.Context, host c.ExecutionHost, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(host)
	if err != nil {
		return nil, err
	}
	host, err = c.ParseExecutionHost(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(host)
	if err != nil {
		return nil, err
	}
	// REMOTE_PROVIDER_LOGIN_TIMEOUT_MS + 120_000 in original Main.
	ctx, cancel := context.WithTimeout(ctx, 740*time.Second)
	defer cancel()
	wait, err := client.beginHostRequest(ctx, method, params, raw)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	if err = wait(&result); err != nil {
		return nil, err
	}
	return result, nil
}
func (client *Client) ListHostProviders(ctx context.Context, host c.ExecutionHost) ([]c.ProviderSettingsEntry, error) {
	raw, err := client.RequestHostProvider(ctx, host, "provider.list", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseProviderSettingsList(raw)
}
func (client *Client) ListHostProviderAccounts(ctx context.Context, host c.ExecutionHost) ([]c.ProviderAccountState, error) {
	raw, err := client.RequestHostProvider(ctx, host, "provider.accounts.list", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountList(raw)
}
func (owner *Connection) ListHostProviders(ctx context.Context, host c.ExecutionHost) ([]c.ProviderSettingsEntry, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListHostProviders(ctx, host)
}
func (owner *Connection) ListHostProviderAccounts(ctx context.Context, host c.ExecutionHost) ([]c.ProviderAccountState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListHostProviderAccounts(ctx, host)
}

// SelectHostProviderAccount retains the explicit host on a mutation. Neither
// transport loss nor remote failure permits retrying against the local Runtime.
func (client *Client) SelectHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountSelectionInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountSelectionInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.select", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}
func (owner *Connection) SelectHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountSelectionInput) (*c.ProviderAccountState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.SelectHostProviderAccount(ctx, host, input)
}

// RemoveHostProviderAccount keeps deletion scoped to its explicit execution host.
func (client *Client) RemoveHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountTargetInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountTargetInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.remove", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}
func (owner *Connection) RemoveHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountTargetInput) (*c.ProviderAccountState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.RemoveHostProviderAccount(ctx, host, input)
}

// Host-scoped login operations never replay against another host after failure.

func (client *Client) AddHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountAddInput) (*c.ProviderAccountLoginResult, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountAddInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.add", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginResult(result)
}
func (owner *Connection) AddHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountAddInput) (*c.ProviderAccountLoginResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.AddHostProviderAccount(ctx, host, input)
}

func (client *Client) ReauthenticateHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountTargetInput) (*c.ProviderAccountLoginResult, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountTargetInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.reauthenticate", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginResult(result)
}
func (owner *Connection) ReauthenticateHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountTargetInput) (*c.ProviderAccountLoginResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ReauthenticateHostProviderAccount(ctx, host, input)
}

func (client *Client) CancelHostProviderAccountLogin(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountMutationInput) (*c.ProviderAccountCancelResult, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountMutationInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.cancelAdd", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountCancelResult(result)
}
func (owner *Connection) CancelHostProviderAccountLogin(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountMutationInput) (*c.ProviderAccountCancelResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.CancelHostProviderAccountLogin(ctx, host, input)
}

func (client *Client) HostProviderAccountLoginProgress(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountMutationInput) (*c.ProviderAccountLoginProgress, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountMutationInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.loginProgress", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountLoginProgress(result)
}
func (owner *Connection) HostProviderAccountLoginProgress(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountMutationInput) (*c.ProviderAccountLoginProgress, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.HostProviderAccountLoginProgress(ctx, host, input)
}

func (client *Client) SendHostProviderAccountLoginInput(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountLoginInput) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	checked, err := c.ParseProviderAccountLoginInput(raw)
	if err != nil {
		return err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.loginInput", checked)
	if err != nil {
		return err
	}
	_, err = c.ParseMigratedRelayResult("provider.accounts.loginInput", result)
	return err
}
func (owner *Connection) SendHostProviderAccountLoginInput(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountLoginInput) error {
	client, err := owner.Require(ctx)
	if err != nil {
		return err
	}
	return client.SendHostProviderAccountLoginInput(ctx, host, input)
}

// RenameHostProviderAccount names an account on its explicit execution host.
func (client *Client) RenameHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountRenameInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountRenameInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.rename", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}
func (owner *Connection) RenameHostProviderAccount(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountRenameInput) (*c.ProviderAccountState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.RenameHostProviderAccount(ctx, host, input)
}

// ArrangeHostProviderAccounts stores the order switching tries an instance's
// accounts in, and which it skips, on its explicit execution host.
func (client *Client) ArrangeHostProviderAccounts(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountRotationInput) (*c.ProviderAccountState, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderAccountRotationInput(raw)
	if err != nil {
		return nil, err
	}
	result, err := client.RequestHostProvider(ctx, host, "provider.accounts.arrange", checked)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderAccountState(result)
}
func (owner *Connection) ArrangeHostProviderAccounts(ctx context.Context, host c.ExecutionHost, input c.ProviderAccountRotationInput) (*c.ProviderAccountState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ArrangeHostProviderAccounts(ctx, host, input)
}
