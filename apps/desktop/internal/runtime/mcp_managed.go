package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type mcpManagedRecord struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Config         c.McpConfig       `json:"config"`
	Providers      map[string]bool   `json:"providers"`
	Revision       string            `json:"revision"`
	OAuthClient    *c.McpOAuthClient `json:"oauthClient,omitempty"`
	Verified       bool              `json:"connectionVerified,omitempty"`
	OAuth          *mcpOAuthSession  `json:"oauth,omitempty"`
	AuthGeneration string            `json:"authGeneration,omitempty"`
}

type mcpAuthJob struct {
	id     string
	cancel context.CancelFunc
}

func (s *McpSettings) SetVault(vault func(string, string) (string, error)) { s.vault = vault }

func (s *McpSettings) SetAuthChanged(publish func(c.McpAuthorizationResult)) { s.authChanged = publish }

func (s *McpSettings) emitMcpState(record mcpManagedRecord) {
	if s.authChanged == nil {
		s.changed()
		return
	}
	s.authChanged(c.McpAuthorizationResult{ManagedID: record.ID, Name: record.Name, State: s.mcpState(record)})
}

func (s *McpSettings) Close() {
	s.mu.Lock()
	s.closed = true
	s.scheduleMcpExpiry()
	for _, job := range s.authJobs {
		job.cancel()
	}
	clear(s.authJobs)
	clear(s.editors)
	s.mu.Unlock()
	if s.proxy != nil {
		s.proxy.close()
	}
	s.workers.Wait()
}

func (s *McpSettings) readManaged(ctx context.Context) error {
	if s.managedLoaded {
		return s.managedErr
	}
	s.storage.mu.Lock()
	rows, err := s.storage.conn.QueryContext(ctx, "SELECT id,encrypted FROM managed_mcp")
	if err != nil {
		s.storage.mu.Unlock()
		return err
	}
	records := map[string]string{}
	for rows.Next() {
		var id, sealed string
		if err = rows.Scan(&id, &sealed); err != nil {
			break
		}
		records[id] = sealed
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	s.storage.mu.Unlock()
	if err != nil {
		return err
	}
	for id, sealed := range records {
		if _, known := s.managed[id]; known || s.unreadable[id] {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.vault == nil || len(s.managed)+len(s.unreadable) >= 128 || len(sealed) > 350000 {
			s.managedErr = mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
			s.unreadable[id] = true
			continue
		}
		raw, err := s.vault("decrypt", sealed)
		var record mcpManagedRecord
		if err != nil || json.Unmarshal([]byte(raw), &record) != nil || record.ID != id || record.Config.Type != "http" || len(record.Providers) == 0 || len(raw) > 256<<10 || s.managedBytes+len(raw) > 8<<20 {
			s.managedErr = mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
			s.unreadable[id] = true
			continue
		}
		s.managed[id] = record
		s.managedSizes[id] = len(raw)
		s.managedBytes += len(raw)
	}
	s.managedLoaded = true
	return s.managedErr
}

func (s *McpSettings) saveManaged(ctx context.Context, record mcpManagedRecord) error {
	if s.vault == nil || s.unreadable[record.ID] {
		return mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(raw) > 256<<10 || s.managedBytes-s.managedSizes[record.ID]+len(raw) > 8<<20 {
		return mcpError("MCP_LIMIT_EXCEEDED")
	}
	sealed, err := s.vault("encrypt", string(raw))
	if err != nil {
		return mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	s.storage.mu.Lock()
	_, err = s.storage.conn.ExecContext(ctx, `INSERT INTO managed_mcp(id,encrypted) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET encrypted=excluded.encrypted`, record.ID, sealed)
	s.storage.mu.Unlock()
	if err == nil {
		s.managed[record.ID] = record
		s.managedBytes += len(raw) - s.managedSizes[record.ID]
		s.managedSizes[record.ID] = len(raw)
	}
	return err
}

func (s *McpSettings) deleteManaged(ctx context.Context, id string) error {
	s.storage.mu.Lock()
	_, err := s.storage.conn.ExecContext(ctx, "DELETE FROM managed_mcp WHERE id=?", id)
	s.storage.mu.Unlock()
	if err == nil {
		s.cancelMcpAuth(id)
		if s.proxy != nil {
			s.proxy.removeRecord(id)
		}
		delete(s.managed, id)
		s.managedBytes -= s.managedSizes[id]
		delete(s.managedSizes, id)
		delete(s.authStates, id)
	}
	return err
}

func (s *McpSettings) managedRecord(provider, name string) (mcpManagedRecord, bool) {
	for _, record := range s.managed {
		if _, ok := record.Providers[provider]; ok && record.Name == name {
			return record, true
		}
	}
	return mcpManagedRecord{}, false
}

func (s *McpSettings) mcpState(record mcpManagedRecord) string {
	if s.authJobs[record.ID].id != "" {
		return "authorizing"
	}
	if state := s.authStates[record.ID]; state != "" {
		return state
	}
	if record.OAuth != nil && record.OAuth.Token != nil {
		return "authorized"
	}
	if record.Verified {
		return "configured"
	}
	return "unauthorized"
}

func (s *McpSettings) mergeManaged(ctx context.Context, view c.McpInventory) c.McpInventory {
	if err := s.readManaged(ctx); err != nil && view.NativeError == "" {
		view.NativeError = mcpErrorCode(err)
	}
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		enabled, ok := record.Providers[view.ProviderID]
		if !ok {
			continue
		}
		view.Servers = slices.DeleteFunc(view.Servers, func(item c.McpServer) bool { return item.Name == record.Name })
		view.Servers = append(view.Servers, c.McpServer{Name: record.Name, Transport: "http", Endpoint: redactMcpURL(record.Config.URL), Enabled: enabled,
			GroupID: record.ID, ManagedID: record.ID, AuthState: s.mcpState(record)})
	}
	return view
}

func readMcpOAuthClient(raw json.RawMessage) (*c.McpOAuthClient, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var client c.McpOAuthClient
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &client) != nil || json.Unmarshal(raw, &fields) != nil {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	for key, value := range fields {
		if (key != "clientId" && key != "clientSecret" && key != "scope") || string(value) == "null" {
			return nil, mcpError("MCP_FORM_INVALID")
		}
	}
	client.ClientID = strings.TrimSpace(client.ClientID)
	if client.ClientID == "" || len(client.ClientID) > 4096 || len(client.ClientSecret) > 16384 || len(client.Scope) > 4096 {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	return &client, nil
}

func (s *McpSettings) addManaged(ctx context.Context, native mcpNativeConfig, in mcpSettingsInput) (c.McpInventory, error) {
	empty := c.McpInventory{}
	if native.config.Kind == "opencode" && native.config.ServerURL != nil {
		return empty, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	if in.AssociationOnly {
		return empty, mcpError("MCP_ASSOCIATION_FAILED")
	}
	_ = s.readManaged(ctx)
	config, err := decodeMcpConfig(in.Config, "")
	if err != nil {
		return empty, err
	}
	if config.Type != "http" {
		return empty, mcpError("MCP_FIELDS_UNSUPPORTED")
	}
	oauth, err := readMcpOAuthClient(in.OAuthClient)
	if err != nil {
		return empty, err
	}
	id := in.GroupID
	if id == "" {
		id = uuid.NewString()
	}
	record, exists := s.managed[id]
	if existing, found := s.managedRecord(in.ProviderID, in.Name); found && existing.ID != id {
		return empty, mcpError("MCP_NAME_EXISTS")
	}
	if exists && (record.Name != in.Name || !mcpConfigEquals(record.Config, config) || !mcpSameOAuth(record.OAuthClient, oauth)) {
		return empty, mcpError("MCP_EDIT_CONFLICT")
	}
	if !exists {
		if len(s.managed)+len(s.unreadable) >= 128 {
			return empty, mcpError("MCP_LIMIT_EXCEEDED")
		}
		record = mcpManagedRecord{ID: id, Name: in.Name, Config: config, OAuthClient: oauth, Providers: map[string]bool{}, Revision: uuid.NewString()}
	}
	if err := s.checkMcpAlias(in.ProviderID, in.Name, id); err != nil {
		return empty, err
	}
	record.Providers = maps.Clone(record.Providers)
	record.Providers[in.ProviderID] = true
	if err := s.saveManaged(ctx, record); err != nil {
		return empty, err
	}
	s.changed()
	return s.managedInventory(ctx, native), nil
}

func mcpSameOAuth(a, b *c.McpOAuthClient) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *McpSettings) checkMcpAlias(provider, name, id string) error {
	alias := managedMcpAlias(name)
	for _, record := range s.managed {
		if _, ok := record.Providers[provider]; !ok || record.ID == id {
			continue
		}
		other := managedMcpAlias(record.Name)
		if record.Name == name || other == alias || other == name || record.Name == alias {
			return mcpError("MCP_NAME_EXISTS")
		}
	}
	return nil
}

func (s *McpSettings) managedInventory(ctx context.Context, native mcpNativeConfig) c.McpInventory {
	entries, err := native.read(ctx)
	view := s.inventory(ctx, native, entries)
	if err != nil {
		view.NativeError = mcpErrorCode(err)
	}
	return view
}

func (s *McpSettings) managedSnapshot(record mcpManagedRecord) (c.McpEditSnapshot, error) {
	if len(s.editors) >= 20 {
		return c.McpEditSnapshot{}, mcpError("MCP_LIMIT_EXCEEDED")
	}
	snapshot := c.McpEditSnapshot{EditID: uuid.NewString(), Name: record.Name, GroupID: record.ID, ManagedID: record.ID,
		Config: &record.Config, OAuthClient: record.OAuthClient, AuthState: s.mcpState(record), Members: []c.McpEditMember{}}
	for _, id := range slices.Sorted(maps.Keys(record.Providers)) {
		native, err := s.native(id)
		if err != nil {
			continue
		}
		member := mcpEditMember(native, record.Name, nil)
		member.Revision = record.Revision
		snapshot.Members = append(snapshot.Members, member)
	}
	s.editors[snapshot.EditID] = mcpEditor{snapshot: snapshot, expires: time.Now().Add(30 * time.Minute)}
	return snapshot, nil
}

func (s *McpSettings) adoptManaged(ctx context.Context, in mcpSettingsInput) (any, error) {
	_ = s.readManaged(ctx)
	existing := s.editors[in.EditID]
	native, err := s.native(in.ProviderID)
	if err != nil {
		return nil, err
	}
	for _, one := range s.editors {
		if one.snapshot.ManagedID != "" {
			continue
		}
		for _, member := range one.snapshot.Members {
			if member.ProviderID == in.ProviderID && member.Name == in.Name && member.Target == native.target {
				existing = one
				break
			}
		}
	}
	if existing.snapshot.EditID == "" {
		snapshot, err := s.editRead(ctx, in)
		if err != nil {
			return nil, err
		}
		defer delete(s.editors, snapshot.EditID)
		existing.snapshot = snapshot
	}
	snapshot := existing.snapshot
	if snapshot.Config == nil || snapshot.Config.Type != "http" || snapshot.ManagedID != "" {
		return nil, mcpError("MCP_FIELDS_UNSUPPORTED")
	}
	if len(s.managed)+len(s.unreadable) >= 128 {
		return nil, mcpError("MCP_LIMIT_EXCEEDED")
	}
	id := snapshot.GroupID
	if id == "" {
		id = uuid.NewString()
	}
	if _, ok := s.managed[id]; ok {
		return nil, mcpError("MCP_EDIT_CONFLICT")
	}
	providers := map[string]bool{}
	for _, member := range snapshot.Members {
		native, err := s.native(member.ProviderID)
		if err != nil || native.target != member.Target || native.config.Kind == "opencode" && native.config.ServerURL != nil {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		list, err := native.read(ctx)
		if err != nil || list[member.Name] == nil || mcpFingerprint(list[member.Name]) != member.Revision {
			return nil, mcpError("MCP_EDIT_CONFLICT")
		}
		if err := s.checkMcpAlias(member.ProviderID, snapshot.Name, id); err != nil {
			return nil, err
		}
		providers[member.ProviderID] = mcpServerEnabled(list[member.Name])
	}
	record := mcpManagedRecord{ID: id, Name: snapshot.Name, Config: *snapshot.Config, Providers: providers, Revision: uuid.NewString()}
	if err := s.saveManaged(ctx, record); err != nil {
		return nil, err
	}
	delete(s.editors, snapshot.EditID)
	s.changed()
	return s.managedSnapshot(record)
}

func (s *McpSettings) editManaged(ctx context.Context, method string, in mcpSettingsInput, snapshot c.McpEditSnapshot) (c.McpEditResult, error) {
	result := c.McpEditResult{}
	record, ok := s.managed[snapshot.ManagedID]
	if !ok || len(snapshot.Members) == 0 || snapshot.Members[0].Revision != record.Revision {
		return result, mcpError("MCP_EDIT_CONFLICT")
	}
	if method == "provider.mcp.remove" {
		if err := s.deleteManaged(ctx, record.ID); err != nil {
			return result, err
		}
	} else {
		config, err := decodeMcpConfig(in.Config, "")
		if err != nil {
			return result, err
		}
		if config.Type != "http" {
			return result, mcpError("MCP_TRANSPORT_IMMUTABLE")
		}
		client, err := readMcpOAuthClient(in.OAuthClient)
		if err != nil {
			return result, err
		}
		record.OAuth, record.Verified, record.AuthGeneration = nil, false, uuid.NewString()
		record.Config, record.OAuthClient, record.Revision = config, client, uuid.NewString()
		if err = s.saveManaged(ctx, record); err != nil {
			return result, err
		}
		s.cancelMcpAuth(record.ID)
		delete(s.authStates, record.ID)
		if s.proxy != nil {
			s.proxy.removeRecord(record.ID)
		}
	}
	delete(s.editors, in.EditID)
	result = c.McpEditResult{OperationID: uuid.NewString(), Complete: true, Members: snapshot.Members, Inventories: []c.McpInventory{}}
	for i := range result.Members {
		member := &result.Members[i]
		member.Status = "saved"
		if native, err := s.native(member.ProviderID); err == nil {
			result.Inventories = append(result.Inventories, s.managedInventory(ctx, native))
		}
	}
	s.changed()
	return result, nil
}

func (s *McpSettings) DetachProvider(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	for _, record := range s.managed {
		if _, ok := record.Providers[id]; !ok {
			continue
		}
		record.Providers = maps.Clone(record.Providers)
		delete(record.Providers, id)
		if len(record.Providers) == 0 {
			if err := s.deleteManaged(ctx, record.ID); err != nil {
				return err
			}
		} else {
			record.Revision = uuid.NewString()
			if err := s.saveManaged(ctx, record); err != nil {
				return err
			}
			if s.proxy != nil {
				s.proxy.removeProvider(record.ID, id)
			}
		}
	}
	for key := range s.unrecorded {
		if key.ProviderID == id {
			delete(s.unrecorded, key)
		}
	}
	for editID, editor := range s.editors {
		if slices.ContainsFunc(editor.snapshot.Members, func(member c.McpEditMember) bool { return member.ProviderID == id }) {
			delete(s.editors, editID)
		}
	}
	s.scheduleMcpExpiry()
	operations, err := s.operations(ctx)
	if err != nil {
		return err
	}
	for _, op := range operations {
		if !slices.ContainsFunc(op.Members, func(member c.McpEditMember) bool { return member.ProviderID == id }) {
			continue
		}
		op.Members = slices.DeleteFunc(op.Members, func(member c.McpEditMember) bool {
			if member.ProviderID != id {
				return false
			}
			delete(op.After, mcpOperationKey(member))
			return true
		})
		complete := !slices.ContainsFunc(op.Members, func(member c.McpEditMember) bool { return member.Status != "saved" }) || !op.Remove && len(op.After) == 0
		if err := s.saveOperation(ctx, op, complete); err != nil {
			return err
		}
	}

	s.changed()
	return nil
}

func managedMcpAlias(name string) string {
	readable := mcpAliasInvalid.ReplaceAllString(name, "_")
	if len(readable) <= 48 && readable == name && name != "" {
		return "hearth_managed_" + name
	}
	if len(readable) > 39 {
		readable = readable[:39]
	}
	if readable == "" {
		readable = "server"
	}
	return "hearth_managed_" + readable + "_" + mcpFingerprint(json.RawMessage(name))[:8]
}
