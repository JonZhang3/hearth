package runtime

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// SSHQuestion contains only presentation metadata, never a credential.
type SSHQuestion struct {
	Kind, Message          string
	Fingerprint, Algorithm *string
	Rejected               bool
	Changed                bool // The key replaces one trusted before.
}
type SSHAnswerResult struct {
	Value string
	Err   error
}
type pendingSSHQuestion struct {
	prompt c.SSHPrompt
	result chan SSHAnswerResult
	timer  *time.Timer
}

// SSHPromptManager owns memory-only authentication across connection generations
// and explicit operation scopes. The SSH connection manager must close a scope
// when its connection is replaced or detached; scopes never transfer ownership.
type SSHPromptManager struct {
	mu     sync.Mutex
	events *RuntimeEventBus
	closed bool
	// unattended is true while no desktop can show a question.
	unattended bool
	scopes     map[*SSHAuthenticationScope]bool
	pending    []*pendingSSHQuestion
	effects    effectQueue
}
type SSHAuthenticationScope struct {
	manager          *SSHPromptManager
	host, generation string
}

func NewSSHPromptManager(events *RuntimeEventBus) *SSHPromptManager {
	if events == nil {
		panic("SSH prompt manager requires Runtime events")
	}
	return &SSHPromptManager{events: events, scopes: map[*SSHAuthenticationScope]bool{}}
}
func (m *SSHPromptManager) NewScope(host string) (*SSHAuthenticationScope, error) {
	if host == "" {
		return nil, errors.New("SSH connection profile is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, sshPromptError("RUNTIME_CLOSED", "The SSH manager is closed.")
	}
	scope := &SSHAuthenticationScope{manager: m, host: host, generation: uuid.NewString()}
	m.scopes[scope] = true
	return scope, nil
}
func (s *SSHAuthenticationScope) Generation() string { return s.generation }
func sshPromptError(code, message string) error      { return &c.RuntimeError{Code: code, Message: message} }

// Ask returns a buffered, single-result future so a caller cannot block Runtime
// event delivery. Close cancels outstanding asks even if nobody awaits them.
func (s *SSHAuthenticationScope) Ask(question SSHQuestion) (<-chan SSHAnswerResult, error) {
	m := s.manager
	m.mu.Lock()
	if m.closed || !m.scopes[s] {
		m.mu.Unlock()
		return nil, sshPromptError("SSH_CONNECTION_STALE", "This SSH connection attempt is no longer current.")
	}
	if m.unattended {
		m.mu.Unlock()
		return nil, sshPromptError("SSH_AUTHENTICATION_CANCELED", "The SSH host asks a question. Open Hearth to answer it.")
	}
	if len(m.pending) >= 16 {
		m.mu.Unlock()
		return nil, sshPromptError("SSH_PROMPT_LIMIT", "Too many SSH authentication requests.")
	}
	prompt := c.SSHPrompt{ID: uuid.NewString(), ConnectionProfileID: s.host, Generation: s.generation, Kind: question.Kind, Message: question.Message, Fingerprint: question.Fingerprint, Algorithm: question.Algorithm, Rejected: question.Rejected, Changed: question.Changed}
	raw, err := json.Marshal(c.SSHConnectionEvent{Type: "ssh.prompt", Prompt: &prompt})
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	event, err := c.ParseSSHConnectionEvent(raw)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	pending := &pendingSSHQuestion{prompt: *event.Prompt, result: make(chan SSHAnswerResult, 1)}
	m.pending = append(m.pending, pending)
	pending.timer = time.AfterFunc(180*time.Second, func() { m.expire(pending) })
	m.effects.add(func() { m.publish(event) })
	m.mu.Unlock()
	m.drain()
	return pending.result, nil
}
func (m *SSHPromptManager) publish(event c.SSHConnectionEvent) {
	// Payloads are generated here and validated at admission. Failure is an internal
	// contract violation, not an authentication rejection that could permit retry.
	if _, err := m.events.Publish(c.RuntimeEvent{Type: event.Type, SSH: &event}); err != nil {
		panic(err)
	}
}

// drain preserves mutation/event order while allowing listeners to answer or
// inspect pending prompts synchronously without holding the manager lock.
func (m *SSHPromptManager) drain() { m.effects.deliver(&m.mu) }
func (m *SSHPromptManager) finishLocked(pending *pendingSSHQuestion, result SSHAnswerResult) {
	for i, entry := range m.pending {
		if entry == pending {
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			break
		}
	}
	pending.timer.Stop()
	m.effects.add(func() {
		m.publish(c.SSHConnectionEvent{Type: "ssh.prompt.closed", ID: pending.prompt.ID})
		pending.result <- result
		close(pending.result)
	})
}
func (m *SSHPromptManager) expire(pending *pendingSSHQuestion) {
	m.mu.Lock()
	for _, entry := range m.pending {
		if entry == pending {
			m.finishLocked(pending, SSHAnswerResult{Err: sshPromptError("SSH_AUTHENTICATION_TIMEOUT", "SSH authentication timed out.")})
			break
		}
	}
	m.mu.Unlock()
	m.drain()
}
func (m *SSHPromptManager) Answer(input c.SSHPromptAnswer) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	input, err = c.ParseSSHPromptAnswer(raw)
	if err != nil {
		return err
	}
	m.mu.Lock()
	var pending *pendingSSHQuestion
	for _, entry := range m.pending {
		if entry.prompt.ID == input.ID && entry.prompt.Generation == input.Generation {
			pending = entry
			break
		}
	}
	if pending == nil {
		m.mu.Unlock()
		return sshPromptError("SSH_PROMPT_EXPIRED", "This SSH authentication request has expired.")
	}
	result := SSHAnswerResult{}
	if !input.Accepted {
		result.Err = sshPromptError("SSH_AUTHENTICATION_CANCELED", "SSH authentication was canceled.")
	} else if pending.prompt.Kind == "host-key" {
		result.Value = "yes"
	} else if input.Value != nil {
		result.Value = *input.Value
	}
	m.finishLocked(pending, result)
	m.mu.Unlock()
	m.drain()
	return nil
}
func (m *SSHPromptManager) List() []c.SSHPrompt {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]c.SSHPrompt, 0, len(m.pending))
	for _, entry := range m.pending {
		prompt := entry.prompt
		if prompt.Fingerprint != nil {
			value := *prompt.Fingerprint
			prompt.Fingerprint = &value
		}
		if prompt.Algorithm != nil {
			value := *prompt.Algorithm
			prompt.Algorithm = &value
		}
		result = append(result, prompt)
	}
	return result
}
func (s *SSHAuthenticationScope) Close() {
	m := s.manager
	m.mu.Lock()
	delete(m.scopes, s)
	pending := append([]*pendingSSHQuestion(nil), m.pending...)
	for _, entry := range pending {
		if entry.prompt.Generation == s.generation {
			m.finishLocked(entry, SSHAnswerResult{Err: sshPromptError("SSH_AUTHENTICATION_CANCELED", "SSH connection detached.")})
		}
	}
	m.mu.Unlock()
	m.drain()
}

// SetAttended tells whether a desktop can show questions. Those that wait when
// the last one leaves are canceled, as nobody can answer them.
func (m *SSHPromptManager) SetAttended(attended bool) {
	m.mu.Lock()
	m.unattended = !attended
	if m.unattended {
		m.cancelPendingLocked()
	}
	m.mu.Unlock()
	m.drain()
}

func (m *SSHPromptManager) cancelPendingLocked() {
	for _, entry := range append([]*pendingSSHQuestion(nil), m.pending...) {
		m.finishLocked(entry, SSHAnswerResult{Err: sshPromptError("SSH_AUTHENTICATION_CANCELED", "SSH connection detached.")})
	}
}

func (m *SSHPromptManager) Close() {
	m.mu.Lock()
	m.closed = true
	clear(m.scopes)
	m.cancelPendingLocked()
	m.mu.Unlock()
	m.drain()
}
func (m *SSHPromptManager) Handle(request c.Request) (any, error) {
	switch request.Method {
	case "sshConnection.prompts":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return m.List(), nil
	case "sshConnection.answer":
		input, err := c.ParseSSHPromptAnswer(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, m.Answer(input)
	default:
		return nil, errors.New("unsupported SSH prompt method")
	}
}
