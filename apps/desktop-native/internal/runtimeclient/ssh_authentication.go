package runtimeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (client *Client) ListSSHPrompts(ctx context.Context) ([]c.SSHPrompt, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := client.Request(ctx, "sshConnection.prompts", struct{}{}, &raw); err != nil {
		return nil, err
	}
	return c.ParseSSHPrompts(raw)
}
func (client *Client) AnswerSSHPrompt(ctx context.Context, input c.SSHPromptAnswer) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	input, err = c.ParseSSHPromptAnswer(raw)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result json.RawMessage
	if err = client.Request(ctx, "sshConnection.answer", input, &result); err != nil {
		return err
	}
	if string(bytes.TrimSpace(result)) != "null" {
		return fmt.Errorf("invalid SSH answer result")
	}
	return nil
}
func (client *Client) OnSSHConnectionEvent(receive func(c.SSHConnectionEvent)) func() {
	return client.Subscribe(func(event c.RuntimeEventEnvelope) {
		if event.Event.SSH != nil {
			receive(*event.Event.SSH)
		}
	})
}

type sshConnectionListener struct {
	active  bool
	receive func(c.SSHConnectionEvent)
}

func (owner *Connection) OnSSHConnectionEvent(receive func(c.SSHConnectionEvent)) func() {
	if receive == nil {
		panic("SSH event listener is required")
	}
	listener := &sshConnectionListener{active: true, receive: receive}
	owner.mu.Lock()
	if !owner.closed {
		owner.ssh = append(owner.ssh, listener)
	}
	owner.mu.Unlock()
	return func() {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		listener.active = false
		owner.ssh = slices.DeleteFunc(owner.ssh, func(value *sshConnectionListener) bool { return value == listener })
	}
}
func (owner *Connection) notifySSH(expected *Client, event c.SSHConnectionEvent) {
	owner.mu.Lock()
	if owner.closed || owner.client != expected {
		owner.mu.Unlock()
		return
	}
	listeners := slices.Clone(owner.ssh)
	owner.mu.Unlock()
	for _, listener := range listeners {
		owner.mu.Lock()
		active := listener.active && !owner.closed && owner.client == expected
		owner.mu.Unlock()
		if active {
			listener.receive(event)
		}
	}
}
func (owner *Connection) ListSSHPrompts(ctx context.Context) ([]c.SSHPrompt, error) {
	client, err := owner.Require(ctx)
	if err != nil {
		return nil, err
	}
	return client.ListSSHPrompts(ctx)
}
func (owner *Connection) AnswerSSHPrompt(ctx context.Context, input c.SSHPromptAnswer) error {
	client, err := owner.Require(ctx)
	if err != nil {
		return err
	}
	return client.AnswerSSHPrompt(ctx, input)
}
