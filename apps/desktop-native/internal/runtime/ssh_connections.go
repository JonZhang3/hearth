package runtime

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// SSHChannel owns one remote process or direct-tcpip stream.
type SSHChannel interface {
	io.ReadWriteCloser
	CloseWrite() error
	Wait() error
}
type SSHTransport interface {
	Kind() string
	Exec(string) (SSHChannel, error)
	Forward(string, int) (SSHChannel, error)
	Close()
	OnClose(func()) func()
}
type SSHConnectionTargets interface {
	Require(string) (*c.SSHTarget, error)
	ResolveExecutionTarget(context.Context, string) (SSHExecutionTarget, *c.SSHResolvedConfig, error)
}
type SSHTransportConnector func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error)
type sshManagedConnection struct {
	state      c.SSHConnectionState
	ctx        context.Context
	cancel     context.CancelFunc
	scope      *SSHAuthenticationScope
	transport  SSHTransport
	connecting bool
	done       chan struct{}
	result     c.SSHConnectionState
	err        error
}

// SSHConnectionManager owns generations independently of callers. Canceling an
// RPC wait does not cancel another caller's shared connection attempt.
type SSHConnectionManager struct {
	mu          sync.Mutex
	targets     SSHConnectionTargets
	events      *RuntimeEventBus
	prompts     *SSHPromptManager
	connector   SSHTransportConnector
	trustPath   string
	closed      bool
	editing     map[string]bool
	connections map[string]*sshManagedConnection
	order       []string
	effects     []func()
	delivering  bool
}

func NewSSHConnectionManager(targets SSHConnectionTargets, events *RuntimeEventBus, trustPath string, connector SSHTransportConnector) *SSHConnectionManager {
	if targets == nil || events == nil || connector == nil {
		panic("SSH connections require targets, events and a transport connector")
	}
	return &SSHConnectionManager{targets: targets, events: events, trustPath: trustPath, connector: connector, prompts: NewSSHPromptManager(events), connections: map[string]*sshManagedConnection{}}
}
func copySSHState(state c.SSHConnectionState) c.SSHConnectionState {
	if state.Error != nil {
		value := *state.Error
		state.Error = &value
	}
	if state.Transport != nil {
		value := *state.Transport
		state.Transport = &value
	}
	return state
}
func (m *SSHConnectionManager) publishLocked(conn *sshManagedConnection) {
	state := copySSHState(conn.state)
	m.effects = append(m.effects, func() {
		event := c.SSHConnectionEvent{Type: "ssh.connection", State: &state}
		if _, err := m.events.Publish(c.RuntimeEvent{Type: event.Type, SSH: &event}); err != nil {
			panic(err)
		}
	})
}

// Drain outside the lock so synchronous event listeners may disconnect safely.
func (m *SSHConnectionManager) drain() {
	m.mu.Lock()
	if m.delivering {
		m.mu.Unlock()
		return
	}
	m.delivering = true
	for len(m.effects) > 0 {
		effect := m.effects[0]
		m.effects[0] = nil
		m.effects = m.effects[1:]
		m.mu.Unlock()
		effect()
		m.mu.Lock()
	}
	m.delivering = false
	m.mu.Unlock()
}
func (m *SSHConnectionManager) currentLocked(conn *sshManagedConnection) bool {
	return !m.closed && m.connections[conn.state.ConnectionProfileID] == conn && conn.state.Status != "disconnected"
}
func staleSSHConnection() error {
	return sshPromptError("SSH_CONNECTION_STALE", "This SSH connection attempt is no longer current.")
}
func (m *SSHConnectionManager) current(conn *sshManagedConnection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.currentLocked(conn) {
		return staleSSHConnection()
	}
	return nil
}
func (m *SSHConnectionManager) List() []c.SSHConnectionState {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []c.SSHConnectionState{}
	for _, id := range m.order {
		result = append(result, copySSHState(m.connections[id].state))
	}
	return result
}
func (m *SSHConnectionManager) ListPrompts() []c.SSHPrompt { return m.prompts.List() }
func (m *SSHConnectionManager) Answer(answer c.SSHPromptAnswer) error {
	return m.prompts.Answer(answer)
}
func (m *SSHConnectionManager) Label(id string) (string, error) {
	target, err := m.targets.Require(id)
	if err != nil {
		return "", err
	}
	return target.Label, nil
}
func (m *SSHConnectionManager) AuthenticationScope(id string) (*SSHAuthenticationScope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, sshPromptError("RUNTIME_CLOSED", "The SSH manager is closed.")
	}
	return m.prompts.NewScope(id)
}
func (m *SSHConnectionManager) Connect(ctx context.Context, id string) (c.SSHConnectionState, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return c.SSHConnectionState{}, sshPromptError("RUNTIME_CLOSED", "The SSH connection manager is closed.")
	}
	if m.editing[id] {
		m.mu.Unlock()
		return c.SSHConnectionState{}, sshPromptError("SSH_TARGET_REMOVE_BLOCKED", "The SSH target is being updated.")
	}
	conn := m.connections[id]
	if conn != nil && conn.connecting {
		m.mu.Unlock()
		return awaitSSHConnection(ctx, conn)
	}
	if conn != nil && conn.state.Status == "connected" {
		state := copySSHState(conn.state)
		m.mu.Unlock()
		return state, nil
	}
	if _, err := m.targets.Require(id); err != nil {
		m.mu.Unlock()
		return c.SSHConnectionState{}, err
	}
	scope, err := m.prompts.NewScope(id)
	if err != nil {
		m.mu.Unlock()
		return c.SSHConnectionState{}, err
	}
	attempt, cancel := context.WithCancel(context.Background())
	conn = &sshManagedConnection{ctx: attempt, cancel: cancel, scope: scope, connecting: true, done: make(chan struct{}), state: c.SSHConnectionState{ConnectionProfileID: id, Generation: scope.Generation(), Status: "connecting"}}
	if m.connections[id] == nil {
		m.order = append(m.order, id)
	}
	m.connections[id] = conn
	m.publishLocked(conn)
	m.mu.Unlock()
	m.drain()
	go m.connect(conn)
	return awaitSSHConnection(ctx, conn)
}
func awaitSSHConnection(ctx context.Context, conn *sshManagedConnection) (c.SSHConnectionState, error) {
	select {
	case <-ctx.Done():
		return c.SSHConnectionState{}, ctx.Err()
	case <-conn.done:
		return copySSHState(conn.result), conn.err
	}
}
func (m *SSHConnectionManager) connect(conn *sshManagedConnection) {
	err := m.establish(conn)
	if err != nil {
		m.mu.Lock()
		transport := conn.transport
		m.mu.Unlock()
		if transport != nil {
			transport.Close()
		}
		conn.scope.Close()
	}
	m.mu.Lock()
	if err != nil && m.currentLocked(conn) {
		code := "RUNTIME_INTERNAL_ERROR"
		message := err.Error()
		var runtimeErr *c.RuntimeError
		if errors.As(err, &runtimeErr) {
			code = runtimeErr.Code
			message = runtimeErr.Message
		}
		conn.state.Status = "error"
		conn.state.Error = &c.SSHError{Code: code, Message: message}
		m.publishLocked(conn)
	}
	// Publish the state before resolving shared callers, as the original Promise
	// does. Queue settlement too when a reentrant event is already draining.
	m.effects = append(m.effects, func() {
		m.mu.Lock()
		conn.result = copySSHState(conn.state)
		conn.err = err
		conn.connecting = false
		close(conn.done)
		m.mu.Unlock()
	})
	m.mu.Unlock()
	m.drain()
}
func (m *SSHConnectionManager) establish(conn *sshManagedConnection) error {
	target, config, err := m.targets.ResolveExecutionTarget(conn.ctx, conn.state.ConnectionProfileID)
	if err != nil {
		return err
	}
	if err = m.current(conn); err != nil {
		return err
	}
	transport, err := m.connector(conn.ctx, target, *config, m.trustPath, func(ctx context.Context, q SSHQuestion) (string, error) {
		if err := m.current(conn); err != nil {
			return "", err
		}
		result, err := conn.scope.Ask(q)
		if err != nil {
			return "", err
		}
		select {
		case answer := <-result:
			return answer.Value, answer.Err
		case <-ctx.Done():
			return "", ctx.Err()
		case <-conn.ctx.Done():
			return "", staleSSHConnection()
		}
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	if !m.currentLocked(conn) {
		m.mu.Unlock()
		transport.Close()
		return staleSSHConnection()
	}
	conn.transport = transport
	m.mu.Unlock()
	transport.OnClose(func() {
		m.mu.Lock()
		if m.currentLocked(conn) && conn.state.Status == "connected" {
			conn.state.Status = "disconnected"
			m.publishLocked(conn)
			m.effects = append(m.effects, conn.scope.Close)
		}
		m.mu.Unlock()
		m.drain()
	})
	if transport.Kind() == "openssh" {
		if err := probeSSHConnection(conn.ctx, transport); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.currentLocked(conn) {
		return staleSSHConnection()
	}
	kind := transport.Kind()
	conn.state.Status = "connected"
	conn.state.Transport = &kind
	m.publishLocked(conn)
	return nil
}
func probeSSHConnection(ctx context.Context, transport SSHTransport) error {
	sentinel := "hearth-" + uuid.NewString()
	channel, err := transport.Exec("echo " + sentinel)
	if err != nil {
		return err
	}
	defer func() { _ = channel.Close() }()
	timer := time.NewTimer(180 * time.Second)
	defer timer.Stop()
	done := make(chan error, 1)
	go func() {
		output := ""
		buffer := make([]byte, 4096)
		for {
			n, err := channel.Read(buffer)
			output += strings.ToValidUTF8(string(buffer[:n]), "�")
			if len(utf16.Encode([]rune(output))) > 64*1024 {
				done <- errors.New("SSH probe exceeds its output limit.")
				return
			}
			if err != nil {
				if err != io.EOF {
					done <- err
					return
				}
				for _, line := range strings.Split(output, "\n") {
					if strings.TrimSuffix(line, "\r") == sentinel {
						done <- nil
						return
					}
				}
				done <- sshPromptError("SSH_CONNECTION_FAILED", "SSH did not complete its connection probe.")
				return
			}
		}
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return staleSSHConnection()
	case <-timer.C:
		return sshPromptError("SSH_AUTHENTICATION_TIMEOUT", "SSH authentication timed out.")
	}
}
func (m *SSHConnectionManager) RequireTransport(id string) (SSHTransport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	conn := m.connections[id]
	if conn == nil || conn.state.Status != "connected" || conn.transport == nil {
		return nil, &c.RuntimeError{Code: "SSH_CONNECTION_REQUIRED", Message: "Connect the SSH target before accessing its workspaces.", Retryable: true}
	}
	return conn.transport, nil
}

// ReserveProfileEdit excludes connection admission until the profile change is committed.
func (m *SSHConnectionManager) ReserveProfileEdit(id string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.assertRemovableLocked(id); err != nil {
		return nil, err
	}
	if m.editing == nil {
		m.editing = make(map[string]bool)
	}
	m.editing[id] = true
	return func() { m.mu.Lock(); delete(m.editing, id); m.mu.Unlock() }, nil
}
func (m *SSHConnectionManager) AssertRemovable(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.assertRemovableLocked(id)
}
func (m *SSHConnectionManager) assertRemovableLocked(id string) error {
	if m.editing[id] {
		return sshPromptError("SSH_TARGET_REMOVE_BLOCKED", "The SSH target is being updated.")
	}
	conn := m.connections[id]
	if conn != nil && (conn.state.Status == "connecting" || conn.state.Status == "connected") {
		return sshPromptError("SSH_TARGET_REMOVE_BLOCKED", "Disconnect the SSH target before removing it.")
	}
	return nil
}
func (m *SSHConnectionManager) disconnectLocked(conn *sshManagedConnection) {
	conn.state.Status = "disconnected"
	conn.cancel()
	m.publishLocked(conn)
	transport := conn.transport
	m.effects = append(m.effects, func() {
		conn.scope.Close()
		if transport != nil {
			transport.Close()
		}
	})
}
func (m *SSHConnectionManager) Disconnect(id string) {
	m.mu.Lock()
	if conn := m.connections[id]; conn != nil {
		m.disconnectLocked(conn)
	}
	m.mu.Unlock()
	m.drain()
}
func (m *SSHConnectionManager) updateManagedIdentity(id string, resolve func(c.SSHTarget, c.SSHResolvedConfig) string) {
	m.mu.Lock()
	var transport SSHTransport
	if conn := m.connections[id]; conn != nil {
		transport = conn.transport
	}
	m.mu.Unlock()
	if updater, ok := transport.(*OpenSSHTransport); ok {
		updater.updateManagedIdentity(resolve)
	}
}
func (m *SSHConnectionManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, id := range m.order {
		m.disconnectLocked(m.connections[id])
	}
	m.effects = append(m.effects, m.prompts.Close)
	m.mu.Unlock()
	m.drain()
}
