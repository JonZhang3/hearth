package runtimeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// SSHInteractiveTimeout allows time for host trust, authentication and Relay deployment.
const SSHInteractiveTimeout = 15 * time.Minute

func (client *Client) ListSSHConnections(ctx context.Context) ([]c.SSHConnectionState, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := client.Request(ctx, "sshConnection.list", struct{}{}, &raw); err != nil {
		return nil, err
	}
	return c.ParseSSHConnectionStates(raw)
}
func (client *Client) ConnectSSH(ctx context.Context, id string) (*c.SSHConnectionState, error) {
	return client.connectSSH(ctx, "sshConnection.connect", id)
}

// TrustSSHHostKey connects a host whose key changed, once the person confirms
// the new key.
func (client *Client) TrustSSHHostKey(ctx context.Context, id string) (*c.SSHConnectionState, error) {
	return client.connectSSH(ctx, "sshConnection.trust", id)
}
func (client *Client) connectSSH(ctx context.Context, method, id string) (*c.SSHConnectionState, error) {
	input := struct {
		ID string `json:"id"`
	}{id}
	data, _ := json.Marshal(input)
	if _, err := c.ParseSSHConnectionID(data); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, SSHInteractiveTimeout)
	defer cancel()
	var raw json.RawMessage
	if err := client.Request(ctx, method, input, &raw); err != nil {
		return nil, err
	}
	return c.ParseSSHConnectionState(raw)
}
func (client *Client) DisconnectSSH(ctx context.Context, id string) error {
	input := struct {
		ID string `json:"id"`
	}{id}
	data, _ := json.Marshal(input)
	if _, err := c.ParseSSHConnectionID(data); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := client.Request(ctx, "sshConnection.disconnect", input, &raw); err != nil {
		return err
	}
	if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("invalid SSH disconnect result")
	}
	return nil
}
func (owner *Connection) ListSSHConnections(ctx context.Context) ([]c.SSHConnectionState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListSSHConnections(ctx)
}
func (owner *Connection) ConnectSSH(ctx context.Context, id string) (*c.SSHConnectionState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ConnectSSH(ctx, id)
}
func (owner *Connection) TrustSSHHostKey(ctx context.Context, id string) (*c.SSHConnectionState, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.TrustSSHHostKey(ctx, id)
}
func (owner *Connection) DisconnectSSH(ctx context.Context, id string) error {
	client, err := owner.Require(ctx)
	if err != nil {
		return err
	}
	return client.DisconnectSSH(ctx, id)
}
