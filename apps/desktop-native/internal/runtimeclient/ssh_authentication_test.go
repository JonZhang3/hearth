package runtimeclient

import (
	"context"
	"errors"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
	hearthruntime "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	"os"
	"testing"
	"time"
)

var _ app.SSHAuthenticationAPI = (*Connection)(nil)
var _ app.SSHAuthenticationAPI = (*Client)(nil)

// Replaced Runtime events must not close or replace authentication owned by the
// new Runtime, even when an old event callback was already queued.
func TestSSHConnectionRejectsReplacedRuntimeEvents(t *testing.T) {
	owner := NewConnection()
	defer owner.Close()
	old, current := &Client{}, &Client{}
	owner.client = current
	var received []string
	stop := owner.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) { received = append(received, event.ID) })
	owner.notifySSH(old, c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: "old"})
	owner.notifySSH(current, c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: "current"})
	stop()
	owner.notifySSH(current, c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: "unmounted"})
	if len(received) != 1 || received[0] != "current" {
		t.Fatalf("authentication event ownership lost: %v", received)
	}
}

func TestSSHAuthenticationRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-ssh-authentication-child" {
		return
	}
	bus, _ := hearthruntime.NewRuntimeEventBus("ssh-child")
	manager := hearthruntime.NewSSHPromptManager(bus)
	scope, _ := manager.NewScope("host")
	var answer <-chan hearthruntime.SSHAnswerResult
	err := hearthruntime.ServeContextWithEvents(context.Background(), os.Stdin, os.Stdout, bus, func(_ context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "fixture.ask":
			var err error
			answer, err = scope.Ask(hearthruntime.SSHQuestion{Kind: "password", Message: "Password"})
			return nil, err
		case "fixture.result":
			result := <-answer
			return result.Value, result.Err
		default:
			return manager.Handle(request)
		}
	})
	manager.Close()
	bus.Close()
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// The native typed client must preserve generation rejection and closed-event
// delivery across a real process boundary, without consuming the valid prompt.
func TestSSHAuthenticationRPCPreservesPromptOwnership(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestSSHAuthenticationRuntimeChild$", "--", "runtime-ssh-authentication-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events := make(chan c.SSHConnectionEvent, 4)
	stop := client.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) { events <- event })
	defer stop()
	var ignored any
	if err = client.Request(ctx, "fixture.ask", struct{}{}, &ignored); err != nil {
		t.Fatal(err)
	}
	var prompt *c.SSHPrompt
	select {
	case event := <-events:
		prompt = event.Prompt
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if prompt == nil {
		t.Fatal("missing authentication prompt")
	}
	err = client.AnswerSSHPrompt(ctx, c.SSHPromptAnswer{ID: prompt.ID, Generation: "00000000-0000-0000-0000-000000000000", Accepted: true})
	var runtimeError *c.RuntimeError
	if !errors.As(err, &runtimeError) || runtimeError.Code != "SSH_PROMPT_EXPIRED" {
		t.Fatalf("lost typed expiration: %v", err)
	}
	pending, err := client.ListSSHPrompts(ctx)
	if err != nil || len(pending) != 1 || pending[0].ID != prompt.ID {
		t.Fatal("invalid answer consumed the pending request")
	}
	secret := "isolated-test-secret"
	if err = client.AnswerSSHPrompt(ctx, c.SSHPromptAnswer{ID: prompt.ID, Generation: prompt.Generation, Accepted: true, Value: &secret}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event.Type != "ssh.prompt.closed" || event.ID != prompt.ID {
			t.Fatal("closed wrong prompt")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var result string
	if err = client.Request(ctx, "fixture.result", struct{}{}, &result); err != nil || result != secret {
		t.Fatalf("authentication result failed: %v", err)
	}
	pending, err = client.ListSSHPrompts(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatal("accepted prompt retained")
	}
}
