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
