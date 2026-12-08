package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestRemoteRetryPreservesReceiptsForUncertainSideEffects(t *testing.T) {
	for _, test := range []struct {
		name    string
		reason  error
		unknown bool
	}{
		{"transport loss", &c.RuntimeError{Code: "SSH_CONNECTION_LOST"}, true},
		{"request canceled", &c.RuntimeError{Code: "REMOTE_REQUEST_CANCELED"}, true},
		{"unknown outcome", &c.RuntimeError{Code: "REMOTE_OUTCOME_UNKNOWN"}, true},
		{"unclassified failure", errors.New("socket closed"), true},
		{"known rejection", &c.RuntimeError{Code: "PERMISSION_DENIED", Message: "SSH_CONNECTION_LOST: nested diagnostic"}, false},
		{"legacy formatted transport error", errors.New("request failed: SSH_CONNECTION_LOST: disconnected"), true},
		{"legacy known rejection", errors.New("PERMISSION_DENIED: forbidden"), false},
		{"wrapped rejection", fmt.Errorf("request: %w", &c.RuntimeError{Code: "PERMISSION_DENIED"}), false},
		{"empty structured code remains unknown", &c.RuntimeError{Message: "PERMISSION_DENIED: diagnostic"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := IsRemoteOperationOutcomeUnknown(test.reason); got != test.unknown {
				t.Fatalf("receipt retention=%v, want %v", got, test.unknown)
			}
		})
	}
}

type sshPromptRead struct {
	prompts []c.SSHPrompt
	err     error
}
type sshPromptAnswerCall struct {
	input c.SSHPromptAnswer
	done  chan error
}
type sshAuthenticationFake struct {
	reads   chan chan sshPromptRead
	answers chan sshPromptAnswerCall
	receive func(c.SSHConnectionEvent)
}

func (f *sshAuthenticationFake) ListSSHPrompts(context.Context) ([]c.SSHPrompt, error) {
	done := make(chan sshPromptRead, 1)
	f.reads <- done
	result := <-done
	return result.prompts, result.err
}
func (f *sshAuthenticationFake) AnswerSSHPrompt(_ context.Context, input c.SSHPromptAnswer) error {
	done := make(chan error, 1)
	f.answers <- sshPromptAnswerCall{input, done}
	return <-done
}
func (f *sshAuthenticationFake) OnSSHConnectionEvent(receive func(c.SSHConnectionEvent)) func() {
	f.receive = receive
	return func() { f.receive = nil }
}

func TestSSHAuthenticationPriorityAndSecretLifetime(t *testing.T) {
	f := &sshAuthenticationFake{reads: make(chan chan sshPromptRead, 1), answers: make(chan sshPromptAnswerCall, 1)}
	queue := make(chan func(), 16)
	s := NewSSHAuthenticationController(context.Background(), f, func(fn func()) { queue <- fn }, func() {}, func(err error, _ string) string { return err.Error() })
	drain := func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
		case <-time.After(time.Second):
			t.Fatal("missing dispatch")
		}
	}
	a := c.SSHPrompt{ID: "12345678-1234-4234-8234-123456789abc", Generation: "12345678-1234-4234-8234-123456789abc", ConnectionProfileID: "a", Kind: "password"}
	b := a
	b.ID = "22345678-1234-4234-8234-123456789abc"
	b.ConnectionProfileID = "b"
	b.Kind = "host-key"
	s.SetScope("a", map[string]int{"b": 1})
	s.Mount()
	defer s.Unmount()
	read := <-f.reads
	// Live data wins over stale initial results for the same ID.
	b.Message = "live"
	f.receive(c.SSHConnectionEvent{Type: "ssh.prompt", Prompt: &b})
	drain()
	b.Message = "stale"
	read <- sshPromptRead{prompts: []c.SSHPrompt{a, b}}
	drain()
	if view := s.Snapshot(); view.Prompt.ID != b.ID || view.Prompt.Message != "live" {
		t.Fatal("explicit host or live prompt lost priority")
	}
	s.SetValue("must-not-send")
	s.Answer(true)
	call := <-f.answers
	if call.input.Value != nil {
		t.Fatal("host key answer carried a secret")
	}
	call.done <- nil
	drain()
	if view := s.Snapshot(); !view.Busy || view.Value != "" {
		t.Fatal("success must clear secret and wait for closed event")
	}
	s.SetScope("a", nil)
	s.SetValue("keep-for-retry")
	s.Answer(true)
	call = <-f.answers
	call.done <- errors.New("retry")
	drain()
	if view := s.Snapshot(); view.Busy || view.Error != "retry" || view.Value != "keep-for-retry" {
		t.Fatal("failed answer lost retry input")
	}
	s.Answer(false)
	call = <-f.answers
	if call.input.Accepted || call.input.Value != nil {
		t.Fatal("cancellation sent secret or acceptance")
	}
	call.done <- nil
	drain()
}
