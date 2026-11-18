package runtimeclient

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type sshRPCTargets struct{}

func (sshRPCTargets) Require(id string) (*c.SSHTarget, error) { return &c.SSHTarget{ID: id}, nil }
func (sshRPCTargets) ResolveExecutionTarget(context.Context, string) (r.SSHExecutionTarget, *c.SSHResolvedConfig, error) {
	return r.SSHExecutionTarget{}, &c.SSHResolvedConfig{}, nil
}

type sshRPCTransport struct {
	mu       sync.Mutex
	listener func()
	closed   bool
}

func (*sshRPCTransport) Kind() string                              { return "ssh2" }
func (*sshRPCTransport) Exec(string) (r.SSHChannel, error)         { return nil, errors.New("unused") }
func (*sshRPCTransport) Forward(string, int) (r.SSHChannel, error) { return nil, errors.New("unused") }
func (t *sshRPCTransport) OnClose(listener func()) func() {
	t.mu.Lock()
	t.listener = listener
	t.mu.Unlock()
	return func() {}
}
func (t *sshRPCTransport) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	listener := t.listener
	t.mu.Unlock()
	if listener != nil {
		listener()
	}
}

type sshRPCHosts struct{}

func (sshRPCHosts) ConnectHost(_ context.Context, id string) error {
	if id == "relay-fails" {
		return &c.RuntimeError{Code: "SSH_CONNECTION_LOST", Message: "Relay unavailable"}
	}
	return nil
}
func TestSSHConnectionRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-ssh-connections-child" {
		return
	}
	bus, _ := r.NewRuntimeEventBus("ssh-connections-child")
	manager := r.NewSSHConnectionManager(sshRPCTargets{}, bus, "unused", func(context.Context, r.SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, r.SSHQuestion) (string, error)) (r.SSHTransport, error) {
		return &sshRPCTransport{}, nil
	})
	service := r.NewSSHConnectionService(manager, sshRPCHosts{})
	err := r.ServeContextWithEvents(context.Background(), os.Stdin, os.Stdout, bus, service.Handle)
	manager.Close()
	bus.Close()
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// The typed process boundary must preserve one generation across repeated
// connects, detach on request, and propagate attachment errors as RPC failures.
func TestSSHConnectionRPCStateOwnership(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestSSHConnectionRuntimeChild$", "--", "runtime-ssh-connections-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	initial, err := client.ListSSHConnections(ctx)
	if err != nil || len(initial) != 0 {
		t.Fatal(initial, err)
	}
	first, err := client.ConnectSSH(ctx, "host")
	if err != nil {
		t.Fatal(err)
	}
	again, err := client.ConnectSSH(ctx, "host")
	if err != nil || first.Generation != again.Generation || again.Status != "connected" {
		t.Fatal(again, err)
	}
	if err = client.DisconnectSSH(ctx, "host"); err != nil {
		t.Fatal(err)
	}
	states, err := client.ListSSHConnections(ctx)
	if err != nil || len(states) != 1 || states[0].Status != "disconnected" {
		t.Fatal(states, err)
	}
	next, err := client.ConnectSSH(ctx, "host")
	if err != nil || next.Generation == first.Generation {
		t.Fatal("reconnect reused detached generation", err)
	}
	if _, err = client.ConnectSSH(ctx, "relay-fails"); err == nil {
		t.Fatal("workspace attachment failure hidden")
	}
	states, err = client.ListSSHConnections(ctx)
	if err != nil || len(states) != 2 || states[1].Status != "connected" {
		t.Fatal("transport state overwritten by attachment failure", states, err)
	}
}
