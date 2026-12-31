package runtimeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
