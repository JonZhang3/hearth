package runtime

import (
	"context"
	"errors"
	"io"
	"slices"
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
	// automatic is an attempt the manager started by itself. It asks nobody
	// for credentials, unless a caller joins it.
	automatic bool
	// recovering keeps redialing after a connection dropped on its own, until
	// it is back, someone disconnects it, or it needs a person.
	recovering bool
	attempts   int
	redial     *time.Timer
	redialed   chan struct{} // Closed once the wait for the next attempt ends.
	// lookup names the host in known_hosts, and changed is the key of it or of
	// a jump host that is no longer the trusted one.
	lookup  string
	changed *sshHostKeyChange
	// renews is the refusal this attempt follows, once a person asked to trust
	// the new key.
	renews *sshManagedConnection
}

// sshRedialDelays spaces the attempts to restore a dropped connection. The
// last one repeats.
var sshRedialDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second}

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
	restored    func(string)
	redials     []time.Duration
	answers     time.Duration // How long Wake waits for a host to answer.
	renewal     SSHHostKeyRenewal
}

func NewSSHConnectionManager(targets SSHConnectionTargets, events *RuntimeEventBus, trustPath string, connector SSHTransportConnector) *SSHConnectionManager {
	if targets == nil || events == nil || connector == nil {
		panic("SSH connections require targets, events and a transport connector")
	}
	return &SSHConnectionManager{targets: targets, events: events, trustPath: trustPath, connector: connector, prompts: NewSSHPromptManager(events), redials: sshRedialDelays, answers: 10 * time.Second, connections: map[string]*sshManagedConnection{}}
}

// OnRestored receives each host whose dropped connection the manager brought
// back. Set it before the first connection.
func (m *SSHConnectionManager) OnRestored(receive func(string)) { m.restored = receive }

// RenewHostKeysWith sets how a changed host key is confirmed. Set it before the
// first connection.
func (m *SSHConnectionManager) RenewHostKeysWith(renewal SSHHostKeyRenewal) { m.renewal = renewal }

// AskWhile cancels every question once desktop, the stream its requests come
// on, ends. Nobody can answer then, and the Runtime exits only after the
// requests it accepted settle.
func (m *SSHConnectionManager) AskWhile(desktop io.ReadCloser) io.ReadCloser {
	return sshAskingInput{desktop, m.prompts.Close}
}

type sshAskingInput struct {
	io.ReadCloser
	ended func()
}

func (i sshAskingInput) Read(p []byte) (int, error) {
	n, err := i.ReadCloser.Read(p)
	if err != nil {
		i.ended()
	}
	return n, err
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
	for {
		state, err := m.join(ctx, id, nil, nil)
		// The automatic attempt this call joined had already given up on asking.
		if !isSSHCode(err, sshAuthenticationRequired) {
			return state, err
		}
	}
}

// TrustChangedKey connects a host that was refused because its key changed. The
// person confirms the key it presents now before that key replaces the old one.
func (m *SSHConnectionManager) TrustChangedKey(ctx context.Context, id string) (c.SSHConnectionState, error) {
	m.mu.Lock()
	refused := m.connections[id]
	if refused == nil || refused.state.Status != "error" || refused.changed == nil || m.renewal == nil {
		refused = nil
	}
	m.mu.Unlock()
	if refused == nil {
		return m.Connect(ctx, id)
	}
	return m.join(ctx, id, nil, refused)
}

// Await returns the host's transport, waiting for a connection in progress. It
// connects a host nobody has connected yet, but never one that someone
// disconnected or that failed, so a page polling in the background cannot. Nor
// does it hurry a dropped host's redials or have them ask for a sign-in.
func (m *SSHConnectionManager) Await(ctx context.Context, id string) (SSHTransport, error) {
	for {
		m.mu.Lock()
		conn := m.connections[id]
		if conn == nil {
			m.mu.Unlock()
			if _, err := m.Connect(ctx, id); err != nil {
				return nil, err
			}
			continue
		}
		var settled <-chan struct{}
		if conn.connecting {
			settled = conn.done
		} else if conn.state.Status == "connecting" {
			settled = conn.redialed
		}
		m.mu.Unlock()
		if settled == nil {
			return m.RequireTransport(id)
		}
		select {
		case <-settled:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

const sshAuthenticationRequired = "SSH_AUTHENTICATION_REQUIRED"

func isSSHCode(err error, codes ...string) bool {
	var failure *c.RuntimeError
	return errors.As(err, &failure) && slices.Contains(codes, failure.Code)
}

// retryableSSHFailure reports failures that time or the network can repair.
func retryableSSHFailure(err error) bool {
	return isSSHCode(err, "SSH_CONNECTION_FAILED", "SSH_CONNECTION_LOST", "SSH_CONNECTION_STALE",
		"SSH_HOST_UNRESOLVED", "SSH_CONNECTION_REFUSED", "SSH_HOST_UNREACHABLE")
}

// join shares the attempt in progress or starts one. The manager's own attempts
// name the dropped connection they redial, and end once it is no longer waiting
// for them: someone may disconnect the host just as its redial comes due.
func (m *SSHConnectionManager) join(ctx context.Context, id string, redials, renews *sshManagedConnection) (c.SSHConnectionState, error) {
	automatic := redials != nil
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
	if automatic && (!m.currentLocked(redials) || redials.state.Status != "connecting") {
		m.mu.Unlock()
		return c.SSHConnectionState{}, staleSSHConnection()
	}
	if conn != nil && conn.connecting {
		conn.automatic = conn.automatic && automatic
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
	previous := conn
	conn = &sshManagedConnection{ctx: attempt, cancel: cancel, scope: scope, connecting: true, automatic: automatic, renews: renews, done: make(chan struct{}), state: c.SSHConnectionState{ConnectionProfileID: id, Generation: scope.Generation(), Status: "connecting"}}
	if previous == nil {
		m.order = append(m.order, id)
	} else if previous.recovering && previous.state.Status == "connecting" {
		conn.recovering, conn.attempts = true, previous.attempts+1
		previous.stopRedialLocked()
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
		switch {
		case conn.recovering && retryableSSHFailure(err):
			// Still connecting. Publishing each failed attempt would only flicker.
			m.redialLaterLocked(conn)
		case code == "SSH_AUTHENTICATION_CANCELED" && conn.renews != nil && conn.changed == nil:
			// Not trusting the new key leaves the host refused as before.
			conn.changed = conn.renews.changed
			conn.state.Status = "error"
			conn.state.Error = conn.renews.state.Error
			m.publishLocked(conn)
		case code == "SSH_AUTHENTICATION_CANCELED" || code == sshAuthenticationRequired:
			// Declining to sign in is a choice, not a failure.
			conn.state.Status = "disconnected"
			m.publishLocked(conn)
		default:
			conn.state.Status = "error"
			conn.state.Error = &c.SSHError{Code: code, Message: message}
			if code == c.SSHKeyUnprotected {
				conn.state.Error.KeyFile, _ = runtimeErr.Details["file"].(string)
				conn.state.Error.KeyAccount, _ = runtimeErr.Details["account"].(string)
			}
			if change := (*sshHostKeyChange)(nil); errors.As(err, &change) {
				if !strings.EqualFold(change.name, conn.lookup) {
					conn.state.Error.JumpHost = change.name
				}
				if change.renewable(m.trustPath) {
					conn.changed = change
				} else {
					conn.state.Error.KnownHosts = strings.ToValidUTF8(change.file, "\uFFFD")
				}
			}
			m.publishLocked(conn)
		}
	}
	if err == nil && conn.recovering && m.currentLocked(conn) {
		conn.recovering, conn.attempts = false, 0
		if m.restored != nil {
			id := conn.state.ConnectionProfileID
			m.effects = append(m.effects, func() { m.restored(id) })
		}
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

func (m *SSHConnectionManager) redialLaterLocked(conn *sshManagedConnection) {
	conn.recovering = true
	delay := m.redials[min(conn.attempts, len(m.redials)-1)]
	conn.redialed = make(chan struct{})
	conn.redial = time.AfterFunc(delay, func() {
		<-conn.done // The failed attempt settles first, or this one would join it.
		_, _ = m.join(conn.ctx, conn.state.ConnectionProfileID, conn, nil)
	})
}

// Wake brings hosts back after this computer slept. Dropped hosts are redialed
// at once rather than at the end of their delay. A connection may have died
// unnoticed, so each has to answer soon or is redialed too.
func (m *SSHConnectionManager) Wake() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, conn := range m.connections {
		switch {
		case !m.currentLocked(conn):
		case conn.redial != nil:
			conn.attempts = 0
			if conn.redial.Stop() {
				conn.redial.Reset(0)
			}
		case conn.connecting:
			conn.attempts = 0
		case conn.state.Status == "connected":
			// Without a shared sign-in there is no connection to have died, and
			// asking would sign in once more.
			if transport, ok := conn.transport.(*OpenSSHTransport); !ok || transport.sharesSignIn() {
				go m.requireAnswer(conn)
			}
		}
	}
}

func (m *SSHConnectionManager) requireAnswer(conn *sshManagedConnection) {
	ctx, cancel := context.WithTimeout(conn.ctx, m.answers)
	defer cancel()
	// Any answer will do: a host may refuse one more channel and be well.
	_ = probeSSHConnection(ctx, conn.transport)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		conn.transport.Close()
	}
}

// stopRedialLocked ends the wait for the next attempt, if there is one.
func (conn *sshManagedConnection) stopRedialLocked() {
	if conn.redial != nil {
		conn.redial.Stop()
		close(conn.redialed)
		conn.redial = nil
	}
}
func (m *SSHConnectionManager) establish(conn *sshManagedConnection) error {
	target, config, err := m.targets.ResolveExecutionTarget(conn.ctx, conn.state.ConnectionProfileID)
	if err != nil {
		return err
	}
	if err = m.current(conn); err != nil {
		return err
	}
	conn.lookup = sshHostLookup(config)
	ask := func(ctx context.Context, q SSHQuestion) (string, error) {
		if err := m.current(conn); err != nil {
			return "", err
		}
		m.mu.Lock()
		automatic := conn.automatic
		m.mu.Unlock()
		if automatic {
			return "", sshPromptError(sshAuthenticationRequired, "Connect the SSH host again to sign in.")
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
	}
	if conn.renews != nil {
		if err := m.renewal(conn.ctx, target, *config, m.trustPath, conn.renews.changed.name, ask); err != nil {
			return err
		}
		if err := m.current(conn); err != nil {
			return err
		}
		conn.renews = nil // The new key is trusted, whatever the sign-in brings.
	}
	transport, err := m.connector(conn.ctx, target, *config, m.trustPath, ask)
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
			// The host went away by itself, so bring it back.
			conn.state.Status = "connecting"
			conn.state.Transport = nil
			m.redialLaterLocked(conn)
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
		return nil, &c.RuntimeError{Code: "SSH_CONNECTION_REQUIRED", Message: "Connect the SSH target before accessing its worktrees.", Retryable: true}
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
	conn.stopRedialLocked()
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
