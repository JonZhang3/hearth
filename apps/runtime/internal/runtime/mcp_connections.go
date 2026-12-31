package runtime

import (
	"context"
	"fmt"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// AttachConnections gives the MCP servers of the service plugins the user
// added. Their sign-ins load with the first use, as each needs the vault.
func (s *McpSettings) AttachConnections(records []mcpManagedRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connections = records
}

// signIn asks the user to sign in to the record's service in the browser. The
// caller decides whether to keep the result.
func (s *McpSettings) signIn(ctx context.Context, record mcpManagedRecord) (*mcpOAuthSession, error) {
	if s.vault == nil {
		return nil, mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	session, state := s.fetchMcpAuthorization(ctx, record)
	if session == nil {
		return nil, fmt.Errorf("sign-in ended as %q", state)
	}
	return session, nil
}

// saveConnection keeps a sign-in and gives the server to the agents.
func (s *McpSettings) saveConnection(ctx context.Context, record mcpManagedRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	if s.closed {
		return mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	// Agents that run already go on with the new sign-in.
	record.AuthGeneration = s.managed[record.ID].AuthGeneration
	record.Verified = true
	if err := s.saveManagedAuth(ctx, record); err != nil {
		return err
	}
	s.cancelMcpAuth(record.ID)
	delete(s.authStates, record.ID)
	s.emitMcpState(record)
	return nil
}

// signOutConnection forgets the sign-in and stops the server's tools in every
// Chat at once. It returns the sign-in, which the service still accepts.
func (s *McpSettings) signOutConnection(ctx context.Context, id string) (*mcpOAuthSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	record, ok := s.managed[id]
	if !ok {
		return nil, nil
	}
	session := record.OAuth
	s.cancelMcpAuth(id)
	record.OAuth, record.OAuthChallenge, record.Verified, record.AuthGeneration = nil, nil, false, uuid.NewString()
	if err := s.saveManagedAuth(ctx, record); err != nil {
		return nil, err
	}
	if s.proxy != nil {
		s.proxy.removeRecord(id)
	}
	delete(s.authStates, id)
	s.emitMcpState(record)
	return session, nil
}

// removeConnection signs out and deletes the server. It returns the sign-in,
// which the service still accepts.
func (s *McpSettings) removeConnection(ctx context.Context, id string) *mcpOAuthSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	session := s.managed[id].OAuth
	s.cancelMcpAuth(id)
	delete(s.managed, id)
	delete(s.authStates, id)
	if s.proxy != nil {
		s.proxy.removeRecord(id)
	}
	s.discardManagedAuth(ctx, id)
	if s.authChanged != nil {
		s.authChanged(c.McpAuthorizationResult{ManagedID: id, State: "removed"})
	}
	return session
}

// configureConnections changes what the service and the user allow, also for
// running agents, and from their next launch what the servers are called and
// which agents use their own server for the service.
func (s *McpSettings) configureConnections(ctx context.Context, servers []mcpManagedRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	for _, server := range servers {
		if record, ok := s.managed[server.ID]; ok {
			record.Name, record.Account, record.Alias = server.Name, server.Account, server.Alias
			record.ReadOnly, record.Own, record.Tools = server.ReadOnly, server.Own, server.Tools
			record.Service, record.Config.URL = server.Service, server.Config.URL
			s.managed[server.ID] = record
		}
	}
}

// expireConnection notes that the service no longer accepts token, unless the
// server has a newer one by now.
func (s *McpSettings) expireConnection(id, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.managed[id]
	if !ok || record.OAuth == nil || record.OAuth.Token.AccessToken != token || s.authStates[id] == "required" {
		return
	}
	s.authStates[id] = "required"
	s.emitMcpState(record)
}

// connection returns the server of a plugin, and the state of its sign-in.
func (s *McpSettings) connection(ctx context.Context, id string) (mcpManagedRecord, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	record, ok := s.managed[id]
	if !ok {
		return record, ""
	}
	return record, s.mcpState(record)
}
