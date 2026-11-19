package app

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"maps"
	"regexp"
	"strings"
	"sync"
)

type SSHWorkspaceError struct {
	ConnectionProfileID string
	Error               c.SSHError
}
type SSHWorkspaceSnapshot struct {
	Connections         map[string]c.SSHConnectionState
	WorkspaceErrors     map[string]SSHWorkspaceError
	CheckingWorkspaces  map[string]bool
	AuthenticationHosts map[string]int
}

// SSHWorkspaceState preserves the original host/workspace error ownership and
// explicit-operation authentication counts. It does not accept prompts or store
// credentials; prompt UI and SSH transport remain separate owners.
type SSHWorkspaceState struct {
	mu        sync.Mutex
	state     SSHWorkspaceSnapshot
	translate func(string) string
}

func NewSSHWorkspaceState(translate func(string) string) *SSHWorkspaceState {
	if translate == nil {
		panic("SSH state requires the active locale translator")
	}
	return &SSHWorkspaceState{translate: translate, state: SSHWorkspaceSnapshot{Connections: map[string]c.SSHConnectionState{}, WorkspaceErrors: map[string]SSHWorkspaceError{}, CheckingWorkspaces: map[string]bool{}, AuthenticationHosts: map[string]int{}}}
}
func (s *SSHWorkspaceState) Snapshot() SSHWorkspaceSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	copy := s.state
	copy.Connections = maps.Clone(copy.Connections)
	for id, state := range copy.Connections {
		if state.Error != nil {
			value := *state.Error
			state.Error = &value
		}
		if state.Transport != nil {
			value := *state.Transport
			state.Transport = &value
		}
		copy.Connections[id] = state
	}
	copy.WorkspaceErrors = maps.Clone(copy.WorkspaceErrors)
	copy.CheckingWorkspaces = maps.Clone(copy.CheckingWorkspaces)
	copy.AuthenticationHosts = maps.Clone(copy.AuthenticationHosts)
	return copy
}
func (s *SSHWorkspaceState) SetChecking(workspaceID string, checking bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if checking {
		s.state.CheckingWorkspaces[workspaceID] = true
	} else {
		delete(s.state.CheckingWorkspaces, workspaceID)
	}
}
func (s *SSHWorkspaceState) Receive(input c.SSHConnectionEvent) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	event, err := c.ParseSSHConnectionEvent(raw)
	if err != nil {
		return err
	}
	// Translation belongs to the active language at receipt time, as in the source.
	if event.Type == "ssh.workspace.status" && event.Error != nil {
		event.Error.Message = SSHErrorMessage(event.Error.Code, event.Error.Message, s.translate)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch event.Type {
	case "ssh.connection":
		state := *event.State
		s.state.Connections[state.ConnectionProfileID] = state
		if state.Status == "connected" {
			for id, value := range s.state.WorkspaceErrors {
				if value.ConnectionProfileID == state.ConnectionProfileID {
					delete(s.state.WorkspaceErrors, id)
				}
			}
		}
	case "ssh.workspace.status":
		if event.Error != nil {
			s.state.WorkspaceErrors[event.WorkspaceID] = SSHWorkspaceError{ConnectionProfileID: event.ConnectionProfileID, Error: *event.Error}
		} else {
			delete(s.state.WorkspaceErrors, event.WorkspaceID)
		}
		if event.Checking != nil {
			if *event.Checking {
				s.state.CheckingWorkspaces[event.WorkspaceID] = true
			} else {
				delete(s.state.CheckingWorkspaces, event.WorkspaceID)
			}
		}
	}
	return nil
}

// BeginAuthentication permits authentication UI only for the lifetime of an
// explicit operation. Overlapping operations retain their independent claims.
func (s *SSHWorkspaceState) BeginAuthentication(hostIDs []string) func() {
	unique := map[string]bool{}
	for _, id := range hostIDs {
		unique[id] = true
	}
	s.mu.Lock()
	for id := range unique {
		s.state.AuthenticationHosts[id]++
	}
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			for id := range unique {
				remaining := s.state.AuthenticationHosts[id] - 1
				if remaining > 0 {
					s.state.AuthenticationHosts[id] = remaining
				} else {
					delete(s.state.AuthenticationHosts, id)
				}
			}
		})
	}
}
func WithSSHAuthentication[T any](state *SSHWorkspaceState, hostIDs []string, operation func() (T, error)) (T, error) {
	release := state.BeginAuthentication(hostIDs)
	defer release()
	return operation()
}

var sshWorkspaceErrorPattern = regexp.MustCompile(`\b(?:SSH|REMOTE)_[A-Z0-9_]+\b`)

func (s *SSHWorkspaceState) IsWorkspaceError(message string) bool {
	if message == "" {
		return false
	}
	if sshWorkspaceErrorPattern.MatchString(message) {
		return true
	}
	snapshot := s.Snapshot()
	for _, state := range snapshot.Connections {
		if state.Error != nil && state.Error.Message != "" && strings.Contains(message, state.Error.Message) {
			return true
		}
	}
	for _, value := range snapshot.WorkspaceErrors {
		if value.Error.Message != "" && strings.Contains(message, value.Error.Message) {
			return true
		}
	}
	return false
}
func SSHErrorMessage(code, message string, translate func(string) string) string {
	for _, known := range []string{"REMOTE_SERVICE_UNRESPONSIVE", "REMOTE_RELAY_UPGRADE_PENDING", "REMOTE_RELAY_UPGRADE_REQUIRED", "REMOTE_HANDSHAKE_TIMEOUT"} {
		if code == known || strings.Contains(message, known) {
			return translate("ssh.relayMessages." + known)
		}
	}
	return message
}
