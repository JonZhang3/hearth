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
