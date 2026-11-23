package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type SSHTargetStorage interface {
	ListSSHTargets() ([]c.SSHTarget, error)
	GetSSHTarget(string) (*c.SSHTarget, error)
	SaveSSHTarget(c.SSHTarget) (*c.SSHTarget, error)
	HasSSHProjectBindings(string) (bool, error)
	DeleteSSHTarget(string) (bool, error)
}

// SSHTargetManager owns durable profiles. Config import/resolution and managed
// identity overlays belong here as their original dependencies are migrated.
// Connection and passwordless removal guards remain the caller's responsibility.
type SSHTargetManager struct {
	mu               sync.Mutex
	storage          SSHTargetStorage
	now              func() time.Time
	identityResolver func(c.SSHTarget, *c.SSHResolvedConfig) (string, error)
}

func NewSSHTargetManager(storage SSHTargetStorage) *SSHTargetManager {
	if storage == nil {
		panic("SSH targets require storage")
	}
	return &SSHTargetManager{storage: storage, now: time.Now}
}
func (m *SSHTargetManager) List() ([]c.SSHTarget, error) { return m.storage.ListSSHTargets() }
func (m *SSHTargetManager) Require(id string) (*c.SSHTarget, error) {
	value, err := m.storage.GetSSHTarget(id)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, sshPromptError("SSH_TARGET_NOT_FOUND", "SSH target "+id+" does not exist.")
	}
	return value, nil
}
func (m *SSHTargetManager) Add(input c.SSHTargetFields) (*c.SSHTarget, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	input, err = c.ParseSSHTargetCreate(raw)
	if err != nil {
		return nil, err
	}
	now := m.now().UTC().Format("2006-01-02T15:04:05.000Z")
	return m.storage.SaveSSHTarget(c.SSHTarget{SSHTargetFields: input, ID: uuid.NewString(), CreatedAt: now, UpdatedAt: now})
}
func (m *SSHTargetManager) Update(id string, patch c.SSHTargetUpdate) (*c.SSHTarget, error) {
	if id == "" {
		return nil, sshPromptError("INVALID_PARAMS", "SSH connection profile is required")
	}
	// Original synchronous read/merge/save is atomic relative to other updates.
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.updateLocked(id, patch)
}
func (m *SSHTargetManager) updateLocked(id string, patch c.SSHTargetUpdate) (*c.SSHTarget, error) {
	current, err := m.Require(id)
	if err != nil {
		return nil, err
	}
	value, err := patch.Apply(*current, m.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return nil, err
	}
	return m.storage.SaveSSHTarget(*value)
}
func (m *SSHTargetManager) Remove(id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bound, err := m.storage.HasSSHProjectBindings(id)
	if err != nil {
		return false, err
	}
	if bound {
		return false, sshPromptError("SSH_TARGET_REMOVE_BLOCKED", "Unbind the Project workspaces before removing this SSH target.")
	}
	return m.storage.DeleteSSHTarget(id)
}

// SetIdentityResolver installs the Runtime-only overlay after resolving the
// actual destination; managed private-key paths never alter durable profiles.
func (m *SSHTargetManager) SetIdentityResolver(resolve func(c.SSHTarget, *c.SSHResolvedConfig) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.identityResolver = resolve
}
func (m *SSHTargetManager) ResolveExecutionTarget(ctx context.Context, id string) (SSHExecutionTarget, *c.SSHResolvedConfig, error) {
	target, err := m.Require(id)
	if err != nil {
		return SSHExecutionTarget{}, nil, err
	}
	execution := SSHExecutionTarget{Target: *target}
	config, err := ResolveSSHTarget(ctx, execution)
	if err != nil {
		return SSHExecutionTarget{}, nil, err
	}
	m.mu.Lock()
	resolve := m.identityResolver
	m.mu.Unlock()
	if resolve != nil {
		execution.ManagedIdentityFile, err = resolve(*target, config)
		if err != nil {
			return SSHExecutionTarget{}, nil, err
		}
	}
	return execution, config, nil
}
func (m *SSHTargetManager) Resolve(ctx context.Context, id string) (*c.SSHResolvedConfig, error) {
	_, config, err := m.ResolveExecutionTarget(ctx, id)
	return config, err
}
func (m *SSHTargetManager) ExecutionTarget(ctx context.Context, id string) (SSHExecutionTarget, error) {
	target, _, err := m.ResolveExecutionTarget(ctx, id)
	return target, err
}
