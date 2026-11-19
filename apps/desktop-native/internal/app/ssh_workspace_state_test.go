package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestSSHReconnectKeepsOtherHostErrorsAndCheckingOwnership(t *testing.T) {
	s := NewSSHWorkspaceState(func(key string) string { return "localized:" + key })
	receive := func(event c.SSHConnectionEvent) {
		t.Helper()
		if err := s.Receive(event); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{{"workspace-a", "host-a"}, {"workspace-b", "host-b"}} {
		s.SetChecking(pair[0], true)
		receive(c.SSHConnectionEvent{Type: "ssh.workspace.status", WorkspaceID: pair[0], ConnectionProfileID: pair[1], Error: &c.SSHError{Code: "REMOTE_HANDSHAKE_TIMEOUT", Message: "timeout"}})
	}
	receive(c.SSHConnectionEvent{Type: "ssh.connection", State: &c.SSHConnectionState{ConnectionProfileID: "host-a", Generation: "00000000-0000-0000-0000-000000000000", Status: "connected"}})
	snapshot := s.Snapshot()
	if _, exists := snapshot.WorkspaceErrors["workspace-a"]; exists {
		t.Fatal("reconnected host retains its error")
	}
	if snapshot.WorkspaceErrors["workspace-b"].Error.Message != "localized:ssh.relayMessages.REMOTE_HANDSHAKE_TIMEOUT" {
		t.Fatal("reconnection cleared or changed another host's failure")
	}
	if !snapshot.CheckingWorkspaces["workspace-a"] || !snapshot.CheckingWorkspaces["workspace-b"] {
		t.Fatal("connection event incorrectly completed workspace checks")
	}
	checking := false
	receive(c.SSHConnectionEvent{Type: "ssh.workspace.status", WorkspaceID: "workspace-b", ConnectionProfileID: "host-b", Checking: &checking})
	if len(s.Snapshot().WorkspaceErrors) != 0 || s.Snapshot().CheckingWorkspaces["workspace-b"] {
		t.Fatal("successful workspace status did not clear its error/check")
	}
	if !s.Snapshot().CheckingWorkspaces["workspace-a"] {
		t.Fatal("workspace status cleared unrelated check")
	}
}

func TestSSHAuthenticationOverlappingOperationsRetainPermissionUntilLastExit(t *testing.T) {
	s := NewSSHWorkspaceState(func(key string) string { return key })
	release := s.BeginAuthentication([]string{"a", "a", "b"})
	failure := errors.New("authentication canceled")
	_, err := WithSSHAuthentication(s, []string{"a"}, func() (int, error) {
		if got := s.Snapshot().AuthenticationHosts; got["a"] != 2 || got["b"] != 1 {
			t.Fatal("host claims were not deduplicated per operation")
		}
		release()
		release()
		if got := s.Snapshot().AuthenticationHosts; got["a"] != 1 || got["b"] != 0 {
			t.Fatal("completed operation revoked another operation's authentication permission")
		}
		return 0, failure
	})
	if !errors.Is(err, failure) || len(s.Snapshot().AuthenticationHosts) != 0 {
		t.Fatal("failed operation leaked authentication permission or lost its failure")
	}
}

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

func TestSSHAuthenticationClosesCannotBeResurrectedByInitialRead(t *testing.T) {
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
	prompt := c.SSHPrompt{ID: "12345678-1234-4234-8234-123456789abc", Generation: "12345678-1234-4234-8234-123456789abc", ConnectionProfileID: "host-a", Kind: "password", Message: "Password"}
	s.SetScope("host-a", nil)
	s.Mount()
	defer s.Unmount()
	read := <-f.reads
	f.receive(c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: prompt.ID})
	drain()
	read <- sshPromptRead{prompts: []c.SSHPrompt{prompt}}
	drain()
	if s.Snapshot().Prompt != nil {
		t.Fatal("initial read resurrected closed authentication")
	}
	f.receive(c.SSHConnectionEvent{Type: "ssh.prompt", Prompt: &prompt})
	drain()
	s.SetValue("secret-a")
	s.Answer(true)
	call := <-f.answers
	if call.input.ID != prompt.ID || call.input.Generation != prompt.Generation || call.input.Value == nil || *call.input.Value != "secret-a" {
		t.Fatal("answer lost prompt identity or secret")
	}
	f.receive(c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: prompt.ID})
	drain()
	next := prompt
	next.ID = "22345678-1234-4234-8234-123456789abc"
	f.receive(c.SSHConnectionEvent{Type: "ssh.prompt", Prompt: &next})
	drain()
	s.SetValue("secret-b")
	call.done <- errors.New("old prompt expired")
	drain()
	view := s.Snapshot()
	if view.Prompt.ID != next.ID || view.Error != "" || view.Value != "secret-b" || view.Busy {
		t.Fatal("old answer completion changed the replacement prompt")
	}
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
