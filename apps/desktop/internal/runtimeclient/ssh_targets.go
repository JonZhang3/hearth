package runtimeclient

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) sshTargetRequest(ctx context.Context, method string, input any) (json.RawMessage, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	if _, err = c.ParseSSHTargetParams(method, raw); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	err = client.Request(ctx, method, input, &result)
	return result, err
}
func (client *Client) ListSSHTargets(ctx context.Context) ([]c.SSHTarget, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.list", struct{}{})
	if err != nil {
		return nil, err
	}
	return c.ParseSSHTargetList(raw)
}
func (client *Client) AddSSHTarget(ctx context.Context, target c.SSHTargetFields) (*c.SSHTarget, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.add", map[string]any{"target": target})
	if err != nil {
		return nil, err
	}
	return c.ParseSSHTarget(raw)
}
func (client *Client) UpdateSSHTarget(ctx context.Context, id string, patch c.SSHTargetUpdate) (*c.SSHTarget, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.update", map[string]any{"id": id, "patch": patch})
	if err != nil {
		return nil, err
	}
	return c.ParseSSHTarget(raw)
}
func (client *Client) RemoveSSHTarget(ctx context.Context, id string) (bool, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.remove", map[string]string{"id": id})
	if err != nil {
		return false, err
	}
	result, err := c.ParseSSHTargetRemoveResult(raw)
	return result.Removed, err
}
func (client *Client) ListSSHConfigHosts(ctx context.Context, query string) (*c.SSHConfigHostListResult, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.listConfigHosts", map[string]string{"query": query})
	if err != nil {
		return nil, err
	}
	return c.ParseSSHConfigHostListResult(raw)
}
func (client *Client) ImportSSHConfig(ctx context.Context, aliases []string) (c.SSHTargetImportResult, error) {
	input := map[string]any{}
	if aliases != nil {
		input["aliases"] = aliases
	}
	raw, err := client.sshTargetRequest(ctx, "sshTarget.importConfig", input)
	if err != nil {
		return c.SSHTargetImportResult{}, err
	}
	return c.ParseSSHTargetImportResult(raw)
}
func (client *Client) ResolveSSHTarget(ctx context.Context, id string) (*c.SSHResolvedConfig, error) {
	raw, err := client.sshTargetRequest(ctx, "sshTarget.resolve", map[string]string{"id": id})
	if err != nil {
		return nil, err
	}
	return c.ParseSSHResolvedConfig(raw)
}

func (owner *Connection) ListSSHTargets(ctx context.Context) ([]c.SSHTarget, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListSSHTargets(ctx)
}
func (owner *Connection) AddSSHTarget(ctx context.Context, target c.SSHTargetFields) (*c.SSHTarget, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.AddSSHTarget(ctx, target)
}
func (owner *Connection) UpdateSSHTarget(ctx context.Context, id string, patch c.SSHTargetUpdate) (*c.SSHTarget, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.UpdateSSHTarget(ctx, id, patch)
}
func (owner *Connection) RemoveSSHTarget(ctx context.Context, id string) (bool, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return false, err
	}
	return client.RemoveSSHTarget(ctx, id)
}
func (owner *Connection) ListSSHConfigHosts(ctx context.Context, query string) (*c.SSHConfigHostListResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListSSHConfigHosts(ctx, query)
}
func (owner *Connection) ImportSSHConfig(ctx context.Context, aliases []string) (c.SSHTargetImportResult, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return c.SSHTargetImportResult{}, err
	}
	return client.ImportSSHConfig(ctx, aliases)
}
func (owner *Connection) ResolveSSHTarget(ctx context.Context, id string) (*c.SSHResolvedConfig, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ResolveSSHTarget(ctx, id)
}
