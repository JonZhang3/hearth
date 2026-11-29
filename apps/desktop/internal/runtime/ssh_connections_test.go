package runtime

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type connectionTestTargets struct {
	entered, release chan struct{}
	once             sync.Once
}

func (t *connectionTestTargets) Require(id string) (*c.SSHTarget, error) {
	return &c.SSHTarget{ID: id}, nil
}
func (t *connectionTestTargets) ResolveExecutionTarget(ctx context.Context, id string) (SSHExecutionTarget, *c.SSHResolvedConfig, error) {
	if t.entered != nil {
		t.once.Do(func() { close(t.entered) })
		<-t.release
	}
	return SSHExecutionTarget{}, &c.SSHResolvedConfig{}, nil
}

type connectionTestTransport struct {
	mu       sync.Mutex
	closed   bool
	listener func()
	kind     string
	exec     func(string) (SSHChannel, error)
}

func (t *connectionTestTransport) Kind() string                            { return t.kind }
func (t *connectionTestTransport) Exec(command string) (SSHChannel, error) { return t.exec(command) }
func (t *connectionTestTransport) Forward(string, int) (SSHChannel, error) {
	return nil, errors.New("unused")
}
func (t *connectionTestTransport) OnClose(listener func()) func() {
	t.mu.Lock()
	t.listener = listener
	t.mu.Unlock()
	return func() {}
}
func (t *connectionTestTransport) Close() {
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

type connectionProbeChannel struct{ *strings.Reader }

func (c *connectionProbeChannel) Write(p []byte) (int, error) { return len(p), nil }
func (c *connectionProbeChannel) CloseWrite() error           { return nil }
func (c *connectionProbeChannel) Wait() error                 { return nil }
func (c *connectionProbeChannel) Close() error                { return nil }

var _ io.ReadWriteCloser = (*connectionProbeChannel)(nil)

// Concurrent callers share a generation; an RPC caller abandoning its wait must
// not abort another caller's connection or allow target removal while connecting.
func TestSSHConnectionSharedAttemptAndOwnership(t *testing.T) {
	t.Parallel()
	events, _ := NewRuntimeEventBus("connections")
	targets := &connectionTestTargets{entered: make(chan struct{}), release: make(chan struct{})}
	var calls atomic.Int32
	transport := &connectionTestTransport{kind: "ssh2"}
	manager := NewSSHConnectionManager(targets, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		calls.Add(1)
		return transport, nil
	})
	defer manager.Close()
	id := uuid.NewString()
	release, err := manager.ReserveProfileEdit(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Connect(t.Context(), id); err == nil {
		t.Fatal("connection started while its profile was being edited")
	}
	release()
	first := make(chan error, 1)
	go func() { _, err := manager.Connect(context.Background(), id); first <- err }()
	<-targets.entered
	generation := manager.List()[0].Generation
	if manager.AssertRemovable(id) == nil {
		t.Fatal("connecting target removable")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := manager.Connect(canceled, id); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(targets.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	state, err := manager.Connect(context.Background(), id)
	if err != nil || state.Generation != generation || calls.Load() != 1 {
		t.Fatalf("shared attempt lost: %#v %v", state, err)
	}
	if _, err := manager.RequireTransport(id); err != nil {
		t.Fatal(err)
	}
	transport.Close()
	if manager.List()[0].Status != "disconnected" {
		t.Fatal("transport close left worktree connected")
	}
	if _, err := manager.RequireTransport(id); err == nil {
		t.Fatal("disconnected transport exposed")
	}
}

// A connector may complete after disconnect. Its returned transport must close
// and must never publish a connected state for the detached generation.
func TestSSHConnectionLateTransportCannotRevive(t *testing.T) {
	t.Parallel()
	events, _ := NewRuntimeEventBus("connections")
	entered, release := make(chan struct{}), make(chan struct{})
	transport := &connectionTestTransport{kind: "ssh2"}
	manager := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		close(entered)
		<-release
		return transport, nil
	})
	defer manager.Close()
	id := uuid.NewString()
	done := make(chan error, 1)
	go func() { _, err := manager.Connect(context.Background(), id); done <- err }()
	<-entered
	manager.Disconnect(id)
	close(release)
	if err := <-done; err == nil {
		t.Fatal("detached attempt succeeded")
	}
	if manager.List()[0].Status != "disconnected" || !transport.closed {
		t.Fatal("late transport retained")
	}
	if err := manager.AssertRemovable(id); err != nil {
		t.Fatal(err)
	}
}

// OpenSSH is lazy. Merely constructing a transport must not claim that the
// target authenticated: require a complete sentinel line and successful EOF.
func TestSSHConnectionProbeBeforeConnected(t *testing.T) {
	t.Parallel()
	for _, valid := range []bool{true, false} {
		events, _ := NewRuntimeEventBus("connections")
		transport := &connectionTestTransport{kind: "openssh", exec: func(command string) (SSHChannel, error) {
			sentinel := strings.TrimPrefix(command, "echo ")
			if !valid {
				sentinel = "prefix" + sentinel
			}
			return &connectionProbeChannel{strings.NewReader("banner\r\n" + sentinel + "\r\n")}, nil
		}}
		manager := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
			return transport, nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		state, err := manager.Connect(ctx, uuid.NewString())
		cancel()
		if valid {
			if err != nil || state.Status != "connected" {
				t.Fatal(state, err)
			}
		} else if err == nil || manager.List()[0].Status != "error" {
			t.Fatal("invalid probe accepted")
		}
		manager.Close()
	}
}

// Shutdown owns explicit-operation prompts as well as worktree connections;
// credentials must never be accepted into a closed Runtime generation.
func TestSSHConnectionShutdownCancelsOperationPrompts(t *testing.T) {
	t.Parallel()
	events, _ := NewRuntimeEventBus("connections")
	manager := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		return nil, errors.New("unused")
	})
	scope, err := manager.AuthenticationScope(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	future, err := scope.Ask(SSHQuestion{Kind: "password", Message: "Password:"})
	if err != nil {
		t.Fatal(err)
	}
	prompt := manager.ListPrompts()[0]
	manager.Close()
	requireSSHCode(t, awaitSSH(t, future).Err, "SSH_AUTHENTICATION_CANCELED")
	if len(manager.ListPrompts()) != 0 {
		t.Fatal("shutdown retained credentials request")
	}
	requireSSHCode(t, manager.Answer(c.SSHPromptAnswer{ID: prompt.ID, Generation: prompt.Generation, Accepted: true}), "SSH_PROMPT_EXPIRED")
	_, err = manager.AuthenticationScope(uuid.NewString())
	requireSSHCode(t, err, "RUNTIME_CLOSED")
}

type remoteHostTestConnector func(context.Context, string) error

func (f remoteHostTestConnector) ConnectHost(ctx context.Context, id string) error { return f(ctx, id) }

// Authentication alone cannot fulfill connect RPC: worktree attachment must
// finish first, and its failure must propagate without falsifying transport state.
func TestSSHConnectionRPCWaitsForWorktreeAttachment(t *testing.T) {
	t.Parallel()
	events, _ := NewRuntimeEventBus("connections")
	manager := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		return &connectionTestTransport{kind: "ssh2"}, nil
	})
	defer manager.Close()
	entered, release := make(chan string, 1), make(chan struct{})
	failure := errors.New("worktree relay unavailable")
	service := NewSSHConnectionService(manager, remoteHostTestConnector(func(_ context.Context, id string) error { entered <- id; <-release; return failure }))
	id := uuid.NewString()
	params := []byte(`{"id":"` + id + `"}`)
	done := make(chan error, 1)
	go func() {
		_, err := service.Handle(context.Background(), c.Request{Method: "sshConnection.connect", Params: params})
		done <- err
	}()
	if host := <-entered; host != id {
		t.Fatal("attached wrong host")
	}
	select {
	case err := <-done:
		t.Fatal("connect returned before worktree attachment:", err)
	default:
	}
	close(release)
	if err := <-done; !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if manager.List()[0].Status != "connected" {
		t.Fatal("worktree failure misrepresented authenticated transport")
	}
	if _, err := service.Handle(context.Background(), c.Request{Method: "sshConnection.disconnect", Params: []byte(`{"id":""}`)}); err == nil {
		t.Fatal("invalid disconnect accepted")
	}
	if manager.List()[0].Status != "connected" {
		t.Fatal("invalid request mutated state")
	}
	if _, err := service.Handle(context.Background(), c.Request{Method: "sshConnection.disconnect", Params: params}); err != nil {
		t.Fatal(err)
	}
	if manager.List()[0].Status != "disconnected" {
		t.Fatal("disconnect did not reach owner")
	}
}
