package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"golang.org/x/net/proxy"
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

// connectionTestManager returns a manager whose connector yields connect's result.
func connectionTestManager(targets SSHConnectionTargets, connect func() (SSHTransport, error)) *SSHConnectionManager {
	events, _ := NewRuntimeEventBus("connections")
	return NewSSHConnectionManager(targets, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		return connect()
	})
}

// Concurrent callers share a generation; an RPC caller abandoning its wait must
// not abort another caller's connection or allow target removal while connecting.
func TestSSHConnectionSharedAttemptAndOwnership(t *testing.T) {
	t.Parallel()
	targets := &connectionTestTargets{entered: make(chan struct{}), release: make(chan struct{})}
	var calls atomic.Int32
	transport := &connectionTestTransport{kind: "ssh2"}
	manager := connectionTestManager(targets, func() (SSHTransport, error) {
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
	if manager.List()[0].Status == "connected" {
		t.Fatal("transport close left worktree connected")
	}
	if _, err := manager.RequireTransport(id); err == nil {
		t.Fatal("disconnected transport exposed")
	}
}

// waitSSHStatus follows a connection the manager changes on its own.
func waitSSHStatus(t *testing.T, manager *SSHConnectionManager, status string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if manager.List()[0].Status == status {
			return
		}
	}
	t.Fatalf("connection stayed %q, want %q", manager.List()[0].Status, status)
}

// A dropped connection comes back by itself, also after failed attempts. It
// never asks for a password nobody is waiting to type, and never redials a
// host someone disconnected.
func TestDroppedSSHConnectionReturnsUnattended(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var dials int
	var current *connectionTestTransport
	outcome := func() error { return nil }
	events, _ := NewRuntimeEventBus("connections")
	manager := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(ctx context.Context, _ SSHExecutionTarget, _ c.SSHResolvedConfig, _ string, ask func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		mu.Lock()
		dials++
		fail := outcome
		mu.Unlock()
		if err := fail(); err != nil {
			if isSSHCode(err, "ASK") {
				_, err = ask(ctx, SSHQuestion{Kind: "password", Message: "Password:"})
			}
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		current = &connectionTestTransport{kind: "ssh2"}
		return current, nil
	})
	defer manager.Close()
	// The last delay is never reached: a host that came back starts over.
	manager.redials = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond, time.Hour}
	restored := make(chan string, 4)
	manager.OnRestored(func(id string) { restored <- id })
	drop := func(next func() error) {
		mu.Lock()
		outcome = next
		transport := current
		mu.Unlock()
		transport.Close()
	}
	id := uuid.NewString()
	if _, err := manager.Connect(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	failures := 0
	drop(func() error {
		if failures++; failures <= 3 {
			return sshPromptError("SSH_CONNECTION_FAILED", "unreachable")
		}
		return nil
	})
	select {
	case host := <-restored:
		if host != id {
			t.Fatal("restored another host")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the dropped connection never came back")
	}
	waitSSHStatus(t, manager, "connected")

	drop(func() error { return sshPromptError("ASK", "") })
	waitSSHStatus(t, manager, "disconnected")
	if len(manager.ListPrompts()) != 0 {
		t.Fatal("an unattended attempt asked for a password")
	}

	mu.Lock()
	outcome = func() error { return nil }
	mu.Unlock()
	if _, err := manager.Connect(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	drop(func() error { return sshPromptError("SSH_CONNECTION_FAILED", "unreachable") })
	waitSSHStatus(t, manager, "connecting")
	if !manager.List()[0].Recovering {
		t.Fatal("a lost connection reads like a first one")
	}
	manager.Disconnect(id)
	mu.Lock()
	before := dials
	mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if dials > before+1 || manager.List()[0].Status != "disconnected" {
		t.Fatalf("redialed a host after its user disconnected it: %d attempts", dials-before)
	}
}

// silentChannel is a channel of a connection that died without notice.
type silentChannel struct {
	connectionProbeChannel
	closed chan struct{}
	once   sync.Once
}

func (c *silentChannel) Read([]byte) (int, error) { <-c.closed; return 0, io.EOF }
func (c *silentChannel) Close() error             { c.once.Do(func() { close(c.closed) }); return nil }

// After this computer slept, its hosts come back without anyone waiting: one
// still being redialed, and one whose connection died unnoticed. A connection
// that survived keeps its Terminals, also when the host refuses the question,
// and a host someone disconnected stays so.
func TestWakingBringsDroppedHostsBack(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		exec  func(string) (SSHChannel, error)
		sleep func(*SSHConnectionManager, string, *connectionTestTransport)
		dials int32
		state string
	}{
		"waiting for a redial": {sleep: func(_ *SSHConnectionManager, _ string, transport *connectionTestTransport) { transport.Close() }, dials: 2, state: "connected"},
		"dead":                 {exec: func(string) (SSHChannel, error) { return &silentChannel{closed: make(chan struct{})}, nil }, dials: 2, state: "connected"},
		"alive": {exec: func(command string) (SSHChannel, error) {
			return &connectionProbeChannel{strings.NewReader(strings.TrimPrefix(command, "echo ") + "\n")}, nil
		}, dials: 1, state: "connected"},
		"refusing":     {exec: func(string) (SSHChannel, error) { return nil, errors.New("too many sessions") }, dials: 1, state: "connected"},
		"disconnected": {sleep: func(manager *SSHConnectionManager, id string, _ *connectionTestTransport) { manager.Disconnect(id) }, dials: 1, state: "disconnected"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var dials atomic.Int32
			first := &connectionTestTransport{kind: "ssh2", exec: test.exec}
			manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
				if dials.Add(1) == 1 {
					return first, nil
				}
				return &connectionTestTransport{kind: "ssh2"}, nil
			})
			defer manager.Close()
			manager.answers = 50 * time.Millisecond
			manager.redials = []time.Duration{time.Hour}
			if name == "dead" {
				manager.redials = []time.Duration{time.Millisecond}
			}
			id := uuid.NewString()
			if _, err := manager.Connect(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			if test.sleep != nil {
				test.sleep(manager, id, first)
			}
			manager.Wake()
			for deadline := time.Now().Add(5 * time.Second); dials.Load() < test.dials && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			if state := manager.List()[0].Status; dials.Load() != test.dials || state != test.state {
				t.Fatalf("after %d dials the host is %s, want %d and %s", dials.Load(), state, test.dials, test.state)
			}
		})
	}
}

// Once a person trusts a host's new key, changing their mind about the password
// only leaves the host disconnected. It must not claim that the key is still
// refused, which would have them trust it again.
func TestCancelingTheSignInKeepsTheTrustedKey(t *testing.T) {
	t.Parallel()
	canceled := sshPromptError("SSH_AUTHENTICATION_CANCELED", "canceled")
	changed := &sshHostKeyChange{error: sshPromptError("SSH_HOST_KEY_CHANGED", "changed"), name: "host", file: "unused"}
	var refusal error = changed
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) { return nil, refusal })
	defer manager.Close()
	declined := canceled
	manager.RenewHostKeysWith(func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, string, func(context.Context, SSHQuestion) (string, error)) error {
		return declined
	})
	id := uuid.NewString()
	_, err := manager.Connect(t.Context(), id)
	requireSSHCode(t, err, "SSH_HOST_KEY_CHANGED")

	_, err = manager.TrustChangedKey(t.Context(), id)
	requireSSHCode(t, err, "SSH_AUTHENTICATION_CANCELED")
	if state := manager.List()[0]; state.Status != "error" || state.Error == nil || state.Error.Code != "SSH_HOST_KEY_CHANGED" {
		t.Fatalf("a key nobody trusted no longer shows as changed: %+v", state)
	}

	declined, refusal = nil, canceled
	_, err = manager.TrustChangedKey(t.Context(), id)
	requireSSHCode(t, err, "SSH_AUTHENTICATION_CANCELED")
	if state := manager.List()[0]; state.Status != "disconnected" || state.Error != nil {
		t.Fatalf("the trusted key still shows as refused: %+v", state)
	}
}

// A page left open keeps asking for its host. While the host is away that must
// neither hurry the redials nor ask for a password nobody expects, and a redial
// that comes due as the person disconnects must not bring the host back.
func TestWaitingForADroppedSSHHostLeavesItsRedialsAlone(t *testing.T) {
	t.Parallel()
	var dials atomic.Int32
	var current atomic.Pointer[connectionTestTransport]
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
		dials.Add(1)
		current.Store(&connectionTestTransport{kind: "ssh2"})
		return current.Load(), nil
	})
	defer manager.Close()
	manager.redials = []time.Duration{time.Hour}
	id := uuid.NewString()
	if _, err := manager.Await(t.Context(), id); err != nil {
		t.Fatal("a page could not connect its host for the first time", err)
	}
	current.Load().Close()
	hurried, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := manager.Await(hurried, id); !errors.Is(err, context.DeadlineExceeded) || dials.Load() != 1 {
		t.Fatalf("a waiting page made the host be dialed %d times: %v", dials.Load()-1, err)
	}
	found := make(chan error, 1)
	go func() { _, err := manager.Await(t.Context(), id); found <- err }()
	manager.mu.Lock()
	dropped := manager.connections[id]
	manager.mu.Unlock()
	if _, err := manager.join(t.Context(), id, dropped, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-found; err != nil {
		t.Fatal("a waiting page did not get the host that came back", err)
	}

	current.Load().Close()
	manager.mu.Lock()
	dropped = manager.connections[id]
	manager.mu.Unlock()
	go func() { _, err := manager.Await(t.Context(), id); found <- err }()
	manager.Disconnect(id)
	if err := <-found; err == nil {
		t.Fatal("a page got a host its user disconnected")
	}
	if _, err := manager.join(t.Context(), id, dropped, nil); err == nil || dials.Load() != 2 || manager.List()[0].Status != "disconnected" {
		t.Fatal("a late redial brought back a host its user disconnected")
	}
}

// Opening a page again must work however many ports are forwarded already.
func TestSSHForwardIsReusedAtTheLimit(t *testing.T) {
	t.Parallel()
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
		return &connectionTestTransport{kind: "ssh2"}, nil
	})
	defer manager.Close()
	storage, _ := sqliteFixture(t)
	forwards := NewSSHForwards(manager, storage)
	defer forwards.Close()
	input := c.SSHForwardInput{ConnectionProfileID: uuid.NewString(), RemoteHost: "localhost", RemotePort: 1}
	first, err := forwards.Create(t.Context(), input)
	for err == nil && len(forwards.List()) < 32 {
		input.RemotePort++
		_, err = forwards.Create(t.Context(), input)
	}
	if err != nil {
		t.Fatal(err)
	}
	if again, err := forwards.Create(t.Context(), first.SSHForwardInput); err != nil || again.ID != first.ID {
		t.Fatal("a port that is already forwarded was refused", err)
	}
	input.RemotePort++
	if _, err := forwards.Create(t.Context(), input); !isSSHCode(err, "SSH_FORWARD_UNAVAILABLE") {
		t.Fatal("the limit on forwards was not kept", err)
	}
}

// A forward someone added leads to the same place at the same address after
// Hearth restarts. One made to open a page once does not come back, and neither
// does one that was removed.
func TestSavedSSHForwardsReturn(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	start := func() (*SSHConnectionManager, *SSHForwards) {
		manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
			return &connectionTestTransport{kind: "ssh2"}, nil
		})
		return manager, NewSSHForwards(manager, storage)
	}
	manager, forwards := start()
	host := uuid.NewString()
	create := func(port int, saved bool) c.SSHPortForward {
		t.Helper()
		forward, err := forwards.Create(t.Context(), c.SSHForwardInput{ConnectionProfileID: host, RemoteHost: "localhost", RemotePort: port, Saved: saved})
		if err != nil {
			t.Fatal(err)
		}
		return forward
	}
	once, removed := create(1, false), create(2, true)
	opened := create(3, false)
	kept := create(3, true)
	if kept.ID != opened.ID || !kept.Saved {
		t.Fatal("saving a forward that was open did not keep it", opened, kept)
	}
	if err := forwards.Remove(removed.ID); err != nil {
		t.Fatal(err)
	}
	forwards.Close()
	manager.Close()

	manager, forwards = start()
	if err := forwards.Restore(); err != nil {
		t.Fatal(err)
	}
	if list := forwards.List(); len(list) != 1 || list[0] != kept {
		t.Fatalf("after a restart the forwards were %v, not %v; %v was for one page", list, kept, once)
	}
	forwards.Close()

	// Another program may hold the port by then. The forward must not vanish or
	// move, and works once the port is free.
	taken, err := net.Listen("tcp4", fmt.Sprint("127.0.0.1:", kept.LocalPort))
	if err != nil {
		t.Fatal(err)
	}
	forwards = NewSSHForwards(manager, storage)
	defer manager.Close()
	defer forwards.Close()
	if err := forwards.Restore(); err != nil {
		t.Fatal(err)
	}
	if list := forwards.List(); len(list) != 1 || !list[0].Unavailable || list[0].LocalPort != kept.LocalPort {
		t.Fatal("a forward whose port is taken was not kept as unavailable", list)
	}
	// A page can be opened meanwhile, through any other port.
	other := create(3, false)
	if other.ID == kept.ID || other.LocalPort == kept.LocalPort {
		t.Fatal("a page was sent to a port that another program holds", other)
	}
	_ = taken.Close()
	again := kept.SSHForwardInput
	again.RequestedPort = kept.LocalPort
	if back, err := forwards.Create(t.Context(), again); err != nil || back != kept {
		t.Fatal("trying the forward again did not return it to its port", back, err)
	}
	if err := forwards.Remove(other.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := forwards.Create(t.Context(), kept.SSHForwardInput); err != nil || again != kept {
		t.Fatal("the forward did not return to its port", again, err)
	}
}

// forwardTestTransport answers each stream with the connection it belongs to
// and the destination it was asked for.
type forwardTestTransport struct {
	connectionTestTransport
	name string
}

func (t *forwardTestTransport) Forward(host string, port int) (SSHChannel, error) {
	return &connectionProbeChannel{strings.NewReader(fmt.Sprintf("%s %s:%d", t.name, host, port))}, nil
}

// An address given out for a port forward keeps leading to the same host and
// port after the connection drops or Hearth restarts, and to nothing once the
// person disconnected the host.
func TestSSHForwardOutlivesItsConnection(t *testing.T) {
	t.Parallel()
	var generation atomic.Int32
	var current atomic.Pointer[forwardTestTransport]
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
		transport := &forwardTestTransport{name: fmt.Sprint("connection-", generation.Add(1)), connectionTestTransport: connectionTestTransport{kind: "ssh2"}}
		current.Store(transport)
		return transport, nil
	})
	defer manager.Close()
	manager.redials = []time.Duration{time.Hour}
	storage, _ := sqliteFixture(t)
	forwards := NewSSHForwards(manager, storage)
	defer forwards.Close()
	id := uuid.NewString()
	// Hearth just started: nothing connected the host yet.
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	forward := c.SSHPortForward{ID: uuid.NewString(), LocalPort: reserved.Addr().(*net.TCPAddr).Port, SSHForwardInput: c.SSHForwardInput{ConnectionProfileID: id, RemoteHost: "127.0.0.1", RemotePort: 80, Saved: true}}
	_ = reserved.Close()
	if err := errors.Join(storage.SaveSSHForward(forward), forwards.Restore()); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		conn, err := net.Dial("tcp4", fmt.Sprint("127.0.0.1:", forward.LocalPort))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		body, _ := io.ReadAll(conn)
		return string(body)
	}
	if got := read(); got != "connection-1 127.0.0.1:80" {
		t.Fatalf("forward reached %q", got)
	}
	current.Load().Close()
	waiting := make(chan string, 1)
	go func() { waiting <- read() }()
	time.Sleep(20 * time.Millisecond)
	if _, err := manager.Connect(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if got := <-waiting; got != "connection-2 127.0.0.1:80" {
		t.Fatalf("after reconnecting, the forward reached %q", got)
	}

	// The gateway leads only to the host's own ports, and only the desktop
	// that holds its secret may use it.
	gateway, err := forwards.Gateway(id)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(secret, address string) (string, error) {
		dialer, err := proxy.SOCKS5("tcp4", fmt.Sprint("127.0.0.1:", gateway.Port), &proxy.Auth{User: c.SSHGatewayUser, Password: secret}, nil)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := dialer.Dial("tcp4", address)
		if err != nil {
			return "", err
		}
		defer func() { _ = conn.Close() }()
		body, _ := io.ReadAll(conn)
		return string(body), nil
	}
	if got, err := dial(gateway.Secret, "localhost:4180"); err != nil || got != "connection-2 localhost:4180" {
		t.Fatalf("the gateway reached %q, %v", got, err)
	}
	if _, err := dial("guess", "localhost:4180"); err == nil {
		t.Fatal("another program used the gateway")
	}
	if _, err := dial(gateway.Secret, "192.0.2.1:80"); err == nil {
		t.Fatal("the gateway reached beyond the host")
	}
	manager.Disconnect(id)
	if _, err := dial(gateway.Secret, "localhost:4180"); err == nil || manager.List()[0].Status != "disconnected" {
		t.Fatal("a page reconnected a host its user disconnected")
	}
	if got := read(); got != "" || manager.List()[0].Status != "disconnected" {
		t.Fatalf("a forward reached %q on a host its user disconnected", got)
	}
}

// A connector may complete after disconnect. Its returned transport must close
// and must never publish a connected state for the detached generation.
func TestSSHConnectionLateTransportCannotRevive(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	transport := &connectionTestTransport{kind: "ssh2"}
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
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
		transport := &connectionTestTransport{kind: "openssh", exec: func(command string) (SSHChannel, error) {
			sentinel := strings.TrimPrefix(command, "echo ")
			if !valid {
				sentinel = "prefix" + sentinel
			}
			return &connectionProbeChannel{strings.NewReader("banner\r\n" + sentinel + "\r\n")}, nil
		}}
		manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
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
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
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

// A Runtime whose desktop is gone must exit, or it keeps the data directory and
// Hearth cannot start again: nobody is left to answer what SSH asks.
func TestRuntimeExitsWhenItsDesktopEndsDuringAnSSHQuestion(t *testing.T) {
	t.Parallel()
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
		return nil, errors.New("unused")
	})
	defer manager.Close()
	input, desktop := io.Pipe()
	asked := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serveRequestsWithEvents(t.Context(), manager.AskWhile(input), io.Discard, func(context.Context, c.Request) (any, error) {
			scope, err := manager.AuthenticationScope(uuid.NewString())
			if err != nil {
				return nil, err
			}
			answer, err := scope.Ask(SSHQuestion{Kind: "password", Message: "Password:"})
			close(asked)
			if err != nil {
				return nil, err
			}
			return nil, (<-answer).Err
		}, nil)
	}()
	if _, err := io.WriteString(desktop, `{"kind":"request","id":"connect","method":"sshConnection.connect"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	<-asked
	_ = desktop.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the Runtime still waits for an answer")
	}
}

type remoteHostTestConnector func(context.Context, string) error

func (f remoteHostTestConnector) ConnectHost(ctx context.Context, id string) error { return f(ctx, id) }

// Authentication alone cannot fulfill connect RPC: worktree attachment must
// finish first, and its failure must propagate without falsifying transport state.
func TestSSHConnectionRPCWaitsForWorktreeAttachment(t *testing.T) {
	t.Parallel()
	manager := connectionTestManager(&connectionTestTargets{}, func() (SSHTransport, error) {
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
