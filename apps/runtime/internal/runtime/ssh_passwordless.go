package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// Each record retains the original destination and exact public key for recovery,
// even if authentication is canceled after the remote file has been modified.
type sshKeyRecord struct {
	c.SSHPasswordlessAuthorization
	Target                                 c.SSHTarget
	Config                                 c.SSHResolvedConfig
	PublicKey, AuthorizationPath, Platform string
	UpdatedAt                              int64
}

type SSHPasswordless struct {
	mu           sync.Mutex
	root, helper string
	targets      *SSHTargetManager
	connections  *SSHConnectionManager
	records      map[string]sshKeyRecord
	operations   map[string]context.CancelFunc
	wg           sync.WaitGroup
	closed       bool
	loadErr      error
}

func NewSSHPasswordless(root, helper string, targets *SSHTargetManager, connections *SSHConnectionManager) *SSHPasswordless {
	m := &SSHPasswordless{root: root, helper: helper, targets: targets, connections: connections, records: map[string]sshKeyRecord{}, operations: map[string]context.CancelFunc{}}
	m.loadErr = m.load()
	if m.loadErr != nil {
		clear(m.records)
	}
	targets.SetIdentityResolver(m.identity)
	return m
}

// An unreadable key store disables key management while ordinary SSH remains available.
func (m *SSHPasswordless) load() error {
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := uuid.Parse(e.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.root, e.Name(), "record.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var record sshKeyRecord
		if err = json.Unmarshal(data, &record); err != nil {
			return err
		}
		if record.ID != e.Name() || record.ConnectionProfileID != record.Target.ID {
			return errors.New("invalid managed SSH key record")
		}
		if record.OperationID != nil {
			record.OperationID, record.Phase, record.Enabled = nil, nil, false
			if record.Status == "revoking" {
				record.Status = "revoke-failed"
			} else {
				record.Status = "failed"
			}
			record.Error = &c.SSHError{Code: "SSH_PASSWORDLESS_CANCELED", Message: "SSH key operation interrupted."}
			if err = m.save(record); err != nil {
				return err
			}
		} else {
			m.records[record.ID] = record
		}
	}
	return nil
}
func (m *SSHPasswordless) identity(target c.SSHTarget, config *c.SSHResolvedConfig) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.records {
		if r.ConnectionProfileID == target.ID && r.Enabled && r.Status == "configured" && r.matches(target, *config) {
			path := filepath.Join(m.root, r.ID, "identity")
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				return "", sshPromptError("SSH_PASSWORDLESS_KEY_MISSING", "The managed SSH identity is unavailable. Disable or revoke this authorization.")
			}
			return path, nil
		}
	}
	return "", nil
}
func (r sshKeyRecord) matches(t c.SSHTarget, cfg c.SSHResolvedConfig) bool {
	user := t.Username
	if cfg.User != nil {
		user = *cfg.User
	}
	return r.Target.Source == t.Source && reflect.DeepEqual(r.Target.ConfigHost, t.ConfigHost) && reflect.DeepEqual(r.Config.HostKeyAlias, cfg.HostKeyAlias) && r.Host == cfg.Hostname && r.Port == cfg.Port && r.Username == user
}
func (m *SSHPasswordless) listLocked() []c.SSHPasswordlessAuthorization {
	result := make([]c.SSHPasswordlessAuthorization, 0, len(m.records))
	for _, r := range m.records {
		result = append(result, r.SSHPasswordlessAuthorization)
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := m.records[result[i].ID], m.records[result[j].ID]
		if a.UpdatedAt == b.UpdatedAt {
			return a.ID < b.ID
		}
		return a.UpdatedAt < b.UpdatedAt
	})
	return result
}
func (m *SSHPasswordless) List() ([]c.SSHPasswordlessAuthorization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listLocked(), m.loadErr
}
func (m *SSHPasswordless) queueLocked() (func(), error) {
	event := c.SSHConnectionEvent{Type: "ssh.passwordless", Authorizations: m.listLocked()}
	_, drain, err := m.connections.events.queue(c.RuntimeEvent{Type: event.Type, SSH: &event})
	return drain, err
}
func (m *SSHPasswordless) save(r sshKeyRecord) error {
	m.mu.Lock()
	var drain func()
	defer func() {
		m.mu.Unlock()
		if drain != nil {
			drain()
		}
	}()
	dir := filepath.Join(m.root, r.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".record-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	r.UpdatedAt = time.Now().UnixNano()
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, "record.json")); err != nil {
		return err
	}
	m.records[r.ID] = r
	m.refreshLocked(r.ConnectionProfileID)
	drain, err = m.queueLocked()
	return err
}
func (m *SSHPasswordless) remove(r sshKeyRecord) error {
	m.mu.Lock()
	var err error
	var drain func()
	defer func() {
		m.mu.Unlock()
		if drain != nil {
			drain()
		}
	}()
	// Keep the recovery record if any private key material could not be removed.
	dir := filepath.Join(m.root, r.ID)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if e.Name() != "record.json" {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	delete(m.records, r.ID)
	m.refreshLocked(r.ConnectionProfileID)
	drain, err = m.queueLocked()
	return err
}
func (m *SSHPasswordless) refreshLocked(id string) {
	m.connections.updateManagedIdentity(id, func(target c.SSHTarget, cfg c.SSHResolvedConfig) string {
		for _, r := range m.records {
			if r.ConnectionProfileID == id && r.Enabled && r.Status == "configured" && r.matches(target, cfg) {
				return filepath.Join(m.root, r.ID, "identity")
			}
		}
		return ""
	})
}
func (m *SSHPasswordless) Cancel(operation string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.records {
		id := r.ConnectionProfileID
		if r.OperationID != nil && *r.OperationID == operation && m.operations[id] != nil {
			m.operations[id]()
			return
		}
	}
}
func (m *SSHPasswordless) Close() {
	m.mu.Lock()
	m.closed = true
	for _, cancel := range m.operations {
		cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// Reserve serializes profile edits/removal and key operations for this host.
func (m *SSHPasswordless) Reserve(id string, cancel context.CancelFunc) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	if _, busy := m.operations[id]; m.closed || busy {
		return nil, sshPromptError("SSH_PASSWORDLESS_BUSY", "An SSH key operation is in progress.")
	}
	m.operations[id] = cancel
	m.wg.Add(1)
	return func() { m.mu.Lock(); delete(m.operations, id); m.mu.Unlock(); m.wg.Done() }, nil
}
func (m *SSHPasswordless) ForgetReserved(id string) error {
	for _, r := range m.forHost(id) {
		if err := m.remove(r); err != nil {
			return err
		}
	}
	return nil
}
func (m *SSHPasswordless) forHost(id string) []sshKeyRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	var records []sshKeyRecord
	for _, r := range m.records {
		if r.ConnectionProfileID == id {
			records = append(records, r)
		}
	}
	return records
}
func (m *SSHPasswordless) Run(ctx context.Context, id, action, authorizationID string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	release, err := m.Reserve(id, cancel)
	if err != nil {
		return err
	}
	defer release()
	records := m.forHost(id)
	var r sshKeyRecord
	target, err := m.targets.Require(id)
	if err != nil {
		return err
	}
	var config *c.SSHResolvedConfig
	switch action {
	case "revoke":
		for _, entry := range records {
			if entry.ID == authorizationID {
				r = entry
				break
			}
		}
		if r.ID == "" {
			return sshPromptError("SSH_PASSWORDLESS_NOT_FOUND", "The selected SSH authorization is no longer present.")
		}
	case "configure", "disable":
		if action == "configure" {
			config, err = ResolveSSHTarget(ctx, SSHExecutionTarget{Target: *target})
			if err != nil {
				return err
			}
		}
		for _, entry := range records {
			if config != nil && entry.matches(*target, *config) {
				r = entry
				continue
			}
			if entry.Enabled {
				entry.Enabled = false
				if entry.Status == "configured" {
					entry.Status = "disabled"
				}
				if err = m.save(entry); err != nil {
					return err
				}
			}
		}
		if action == "disable" {
			return nil
		}
		cfg := config
		if r.ID == "" {

			user := target.Username
			if cfg.User != nil {
				user = *cfg.User
			}
			r.SSHPasswordlessAuthorization = c.SSHPasswordlessAuthorization{ID: uuid.NewString(), ConnectionProfileID: id, Host: cfg.Hostname, Port: cfg.Port, Username: user}
		}
		r.Target, r.Config = *target, *cfg
	default:
		return errors.New("unknown SSH key action")
	}
	op, phase := uuid.NewString(), "tools"
	r.OperationID, r.Phase, r.Error, r.Enabled = &op, &phase, nil, false
	r.Status = "configuring"
	if action == "revoke" {
		r.Status = "revoking"
	}
	if err = m.save(r); err != nil {
		return err
	}
	err = m.runKey(ctx, &r, action)
	if err == nil && action == "revoke" {
		err = m.remove(r)
		if err == nil {
			return nil
		}
	}
	if canceled := errors.Is(ctx.Err(), context.Canceled) || isSSHCode(err, "SSH_AUTHENTICATION_CANCELED"); err != nil && canceled && action == "configure" && !r.RemoteMayContainKey {
		// The host was never changed, so nothing failed and nothing needs revoking.
		return errors.Join(m.remove(r), sshPromptError("SSH_PASSWORDLESS_CANCELED", "The SSH key operation was canceled."))
	}
	r.OperationID, r.Phase = nil, nil
	if err == nil {
		r.Status, r.Enabled = "configured", true
	} else {
		r.Status = "failed"
		if action == "revoke" {
			r.Status = "revoke-failed"
		}
		code := "SSH_PASSWORDLESS_FAILED"
		var reason *c.RuntimeError
		if ctx.Err() != nil || errors.As(err, &reason) && reason.Code == "SSH_AUTHENTICATION_CANCELED" {
			code = "SSH_PASSWORDLESS_CANCELED"
		}
		r.Error = &c.SSHError{Code: code, Message: "The SSH key operation did not complete."}
	}
	return errors.Join(err, m.save(r))
}
