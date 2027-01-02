package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
	"github.com/JonZhang3/hearth/internal/plugins"
	"github.com/google/uuid"
)

type mcpManagedRecord struct {
	ID             string
	Name           string
	NativeName     string
	Config         c.McpConfig
	Providers      map[string]bool
	Revision       string
	OAuthClient    *c.McpOAuthClient
	Verified       bool
	OAuth          *mcpOAuthSession
	OAuthChallenge *mcpOAuthChallenge
	AuthGeneration string
	// Plugin is the service plugin the server belongs to. Every local Provider
	// has it while the user is signed in, and it is not in config.toml.
	Plugin string
	// Alias is the name agents see a plugin's server under. Account is whose
	// server it is, if the plugin has several.
	Alias, Account string
	// ReadOnly tells that the service has to refuse every change.
	ReadOnly bool
	// Service is that of the plugin, and Own are the agents' own servers for it
	// that the user kept.
	Service plugins.Service
	Own     []c.ServiceDuplicate
	// Tools are those of the plugin, with what the user allows.
	Tools servicePluginTools
	// Hearthmate is the role the server belongs to, see hearthmate_mcp.go. Only
	// launches for the role get it.
	Hearthmate string
	hearthmateMcpRecord
}

// optional tells that an agent starts without the server if it can't have it.
func (record mcpManagedRecord) optional() bool {
	return record.Plugin != "" || record.Hearthmate != ""
}

// needsPermission reports whether a call needed more than the user granted when
// signing in to a plugin's service. The sign-in itself is good.
func (record mcpManagedRecord) needsPermission() bool {
	return record.Plugin != "" && record.OAuth != nil && record.OAuthChallenge != nil && record.OAuthChallenge.status == http.StatusForbidden
}

// provider reports whether a Provider has the server, and has it turned on.
func (record mcpManagedRecord) provider(id string) (enabled, ok bool) {
	if record.Hearthmate != "" {
		return true, true // Its role decides, whatever Provider it works with.
	}
	if record.Plugin != "" {
		return record.OAuth != nil, record.OAuth != nil
	}
	enabled, ok = record.Providers[id]
	return enabled, ok
}

// alias is the name an agent sees the server under.
func (record mcpManagedRecord) alias() string {
	if record.Plugin != "" {
		return record.Alias
	}
	return managedMcpAlias(record.Name)
}

// providerName retains the native entry an adopted service replaces. A plugin
// replaces none.
func (record mcpManagedRecord) providerName() string {
	if record.Plugin != "" {
		return ""
	}
	if record.NativeName != "" {
		return record.NativeName
	}
	return record.Name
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
	s.authChanged(c.McpAuthorizationResult{ManagedID: record.ID, Name: record.Name, State: s.mcpState(record), HearthmateID: record.Hearthmate})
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
	for _, record := range s.connections {
		// Without its sign-in the plugin asks the user to sign in again.
		_ = s.loadManagedAuth(ctx, &record)
		s.managed[record.ID] = record
	}
	s.connections = nil
	raw, err := hearthconfig.Read(s.configPath)
	if err != nil {
		s.managedErr = s.managedConfigError(err.Error())
		return s.managedErr
	}
	if (raw == nil) == (s.configRaw == nil) && bytes.Equal(raw, s.configRaw) {
		s.managedLoaded = true
		s.managedErr = nil
		return nil
	}
	records, err := s.parseManagedConfig(raw)
	if err != nil {
		s.managedErr = err
		return err
	}
	raw, records, err = s.migrateManagedClients(ctx, raw, records)
	if err != nil {
		s.managedErr = err
		return err
	}
	return s.applyManagedConfig(ctx, raw, records)
}

// Seal legacy client credentials before removing them from the configuration.
func (s *McpSettings) migrateManagedClients(ctx context.Context, raw []byte, records map[string]mcpManagedRecord) ([]byte, map[string]mcpManagedRecord, error) {
	data := raw
	for _, id := range slices.Sorted(maps.Keys(records)) {
		record := records[id]
		if record.OAuthClient == nil {
			continue
		}
		if err := s.loadManagedAuth(ctx, &record); err != nil {
			return nil, nil, err
		}
		if err := s.persistManagedAuth(ctx, record); err != nil {
			return nil, nil, err
		}
		records[id] = record
		entry := hearthMcpEntry(record)
		var err error
		data, err = editHearthMcpEntry(data, id, &entry)
		if err != nil {
			return nil, nil, s.managedConfigError("cannot remove legacy OAuth client credentials")
		}
	}
	if bytes.Equal(data, raw) {
		return raw, records, nil
	}
	migrated, err := s.parseManagedConfig(data)
	if err != nil {
		return nil, nil, err
	}
	if err = mcpConfigWriteError(hearthconfig.Write(s.configPath, raw, data)); err != nil {
		return nil, nil, err
	}
	for id, legacy := range records {
		if legacy.OAuthClient != nil {
			legacy.Revision = migrated[id].Revision
			migrated[id] = legacy
		}
	}
	return data, migrated, nil
}

func (s *McpSettings) applyManagedConfig(ctx context.Context, raw []byte, records map[string]mcpManagedRecord) error {
	var authorizationChanges []mcpManagedRecord
	for id, record := range s.managed {
		if record.optional() {
			records[id] = record // It is not the configuration's to remove.
		}
	}
	for id, record := range records {
		previous, ok := s.managed[id]
		if ok && s.proxy != nil {
			for provider := range previous.Providers {
				if _, stillAssociated := record.Providers[provider]; !stillAssociated {
					s.proxy.removeProvider(id, provider)
				}
			}
		}
		if record.OAuthClient != nil {
			s.cancelMcpAuth(id)
			delete(s.authStates, id)
			authorizationChanges = append(authorizationChanges, record)
		} else if ok && mcpAuthIdentity(previous) == mcpAuthIdentity(record) {
			record.OAuthClient, record.OAuth, record.Verified, record.AuthGeneration = previous.OAuthClient, previous.OAuth, previous.Verified, previous.AuthGeneration
			record.OAuthChallenge = previous.OAuthChallenge
		} else {
			s.cancelMcpAuth(id)
			delete(s.authStates, id)
			if ok {
				s.discardManagedAuth(ctx, id)
			} else {
				_ = s.loadManagedAuth(ctx, &record)
			}
			authorizationChanges = append(authorizationChanges, record)
		}
		records[id] = record
	}
	for id := range s.managed {
		if _, ok := records[id]; !ok {
			s.cancelMcpAuth(id)
			if s.proxy != nil {
				s.proxy.removeRecord(id)
			}
			delete(s.authStates, id)
			s.discardManagedAuth(ctx, id)
		}
	}
	previous := s.managed
	s.configRaw, s.managed, s.managedLoaded, s.managedErr = raw, records, true, nil
	if s.authChanged != nil {
		for _, record := range authorizationChanges {
			s.emitMcpState(record)
		}
		for id := range previous {
			if _, ok := records[id]; !ok {
				s.authChanged(c.McpAuthorizationResult{ManagedID: id, State: "removed"})
			}
		}
	}
	return nil
}

// Only the authorization state lives in the encrypted store.
type mcpManagedAuth struct {
	Identity   string            `json:"identity"`
	Generation string            `json:"generation"`
	Verified   bool              `json:"verified,omitempty"`
	OAuth      *mcpOAuthSession  `json:"oauth,omitempty"`
	Client     *c.McpOAuthClient `json:"client,omitempty"`
	// Secrets and Approved are for a server of a role.
	Secrets  map[string]string `json:"secrets,omitempty"`
	Approved string            `json:"approved,omitempty"`
}

func mcpAuthIdentity(record mcpManagedRecord) string {
	if record.Hearthmate != "" {
		// Its secrets must not go to another address that somebody writes into the
		// file. Other changes need the user's approval where they matter.
		raw, _ := json.Marshal([]string{record.ID, record.Config.Type, record.Config.URL})
		return hearthMcpDigest(raw)
	}
	raw, _ := json.Marshal([]any{record.ID, record.Config, nil})
	return hearthMcpDigest(raw)
}

func (s *McpSettings) loadManagedAuth(ctx context.Context, record *mcpManagedRecord) error {
	if s.vault == nil {
		return nil
	}
	var sealed string
	s.storage.mu.Lock()
	err := s.storage.conn.QueryRowContext(ctx, "SELECT encrypted FROM mcp_oauth_credentials WHERE id=?", record.ID).Scan(&sealed)
	s.storage.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := s.vault("decrypt", sealed)
	var state mcpManagedAuth
	if err != nil || json.Unmarshal([]byte(raw), &state) != nil {
		s.authStates[record.ID] = "failed"
		return mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	if record.OAuthClient != nil {
		// Old authorization records were bound to the client stored in TOML.
		legacy, _ := json.Marshal([]any{record.ID, record.Config, record.OAuthClient})
		if state.Identity == hearthMcpDigest(legacy) {
			state.Client = record.OAuthClient
			if state.OAuth != nil {
				state.OAuth.Client.ClientSecret = record.OAuthClient.ClientSecret
			}
		} else if state.Identity != mcpAuthIdentity(*record) || !core.SameValue(state.Client, record.OAuthClient) {
			return nil
		}
	} else if state.Identity != mcpAuthIdentity(*record) {
		s.discardManagedAuth(ctx, record.ID)
		return nil
	}
	record.OAuthClient = state.Client
	record.OAuth, record.Verified, record.AuthGeneration = state.OAuth, state.Verified, state.Generation
	record.Secrets, record.Approved = state.Secrets, state.Approved
	return nil
}

func (s *McpSettings) discardManagedAuth(ctx context.Context, id string) {
	s.storage.mu.Lock()
	_, err := s.storage.conn.ExecContext(ctx, "DELETE FROM mcp_oauth_credentials WHERE id=?", id)
	s.storage.mu.Unlock()
	if err != nil {
		log.Print("Could not remove superseded Hearth MCP authorization")
	}
}

func (s *McpSettings) saveManagedAuth(ctx context.Context, record mcpManagedRecord) error {
	if err := s.persistManagedAuth(ctx, record); err != nil {
		return err
	}
	s.managed[record.ID] = record
	return nil
}

func (s *McpSettings) persistManagedAuth(ctx context.Context, record mcpManagedRecord) error {
	if s.vault == nil {
		return mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	state := mcpManagedAuth{Identity: mcpAuthIdentity(record), Generation: record.AuthGeneration, Verified: record.Verified, OAuth: record.OAuth, Client: record.OAuthClient,
		Secrets: record.Secrets, Approved: record.Approved}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(raw) > 256<<10 {
		return mcpError("MCP_LIMIT_EXCEEDED")
	}
	sealed, err := s.vault("encrypt", string(raw))
	if err != nil {
		return mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
	}
	s.storage.mu.Lock()
	_, err = s.storage.conn.ExecContext(ctx, `INSERT INTO mcp_oauth_credentials(id,encrypted) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET encrypted=excluded.encrypted`, record.ID, sealed)
	s.storage.mu.Unlock()
	return err
}

func (s *McpSettings) saveManaged(ctx context.Context, record mcpManagedRecord) error {
	entry := hearthMcpEntry(record)
	return s.writeManagedEntry(ctx, record.ID, record.Revision, &entry)
}

func (s *McpSettings) deleteManaged(ctx context.Context, record mcpManagedRecord) error {
	return s.writeManagedEntry(ctx, record.ID, record.Revision, nil)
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
	if err := s.readManaged(ctx); err != nil {
		var configErr *c.RuntimeError
		if errors.As(err, &configErr) {
			view.ConfigError = configErr.Message
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		enabled, ok := record.Providers[view.ProviderID]
		if !ok {
			continue
		}
		view.Servers = slices.DeleteFunc(view.Servers, func(item c.McpServer) bool { return item.Name == record.Name || item.Name == record.providerName() })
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
		if string(value) == "null" {
			return nil, mcpError("MCP_FORM_INVALID")
		}
		switch key {
		case "clientId", "clientSecret", "scope", "callbackHost", "callbackPort":
		default:
			return nil, mcpError("MCP_FORM_INVALID")
		}
	}
	client.ClientID = strings.TrimSpace(client.ClientID)
	if client.ClientID == "" || len(client.ClientID) > 4096 || len(client.ClientSecret) > 16384 || len(client.Scope) > 4096 {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	if client.CallbackHost != "" && client.CallbackHost != "127.0.0.1" && client.CallbackHost != "localhost" {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	if client.CallbackPort < 0 || client.CallbackPort > 65535 {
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
	if err := s.readManaged(ctx); err != nil {
		return empty, err
	}
	config, err := decodeMcpConfig(in.Config, "")
	if err != nil {
		return empty, err
	}
	if config.Type != "http" {
		return empty, mcpError("MCP_FIELDS_UNSUPPORTED")
	}
	id := in.GroupID
	existing, found := s.managedRecord(in.ProviderID, in.Name)
	if id == "" {
		if found && mcpConfigEquals(existing.Config, config) {
			id = existing.ID
		} else {
			id = s.newManagedMcpID(in.Name)
		}
	}
	if found && existing.ID != id {
		return empty, mcpError("MCP_NAME_EXISTS")
	}
	if c.McpLoadsOwnServers(native.config.Kind) {
		// A Chat would have both servers of this name.
		if entries, err := native.read(ctx); err != nil {
			return empty, err
		} else if entries[in.Name] != nil {
			return empty, mcpError("MCP_NAME_EXISTS")
		}
	}
	record, exists := s.managed[id]
	if exists && (record.Name != in.Name || !mcpConfigEquals(record.Config, config)) {
		return empty, mcpError("MCP_EDIT_CONFLICT")
	}
	if !exists {
		if s.configuredCount() >= 128 {
			return empty, mcpError("MCP_LIMIT_EXCEEDED")
		}
		record = mcpManagedRecord{ID: id, Name: in.Name, Config: config, Providers: map[string]bool{}}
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

// configuredCount is the number of servers in config.toml.
func (s *McpSettings) configuredCount() int {
	count := 0
	for _, record := range s.managed {
		if !record.optional() {
			count++
		}
	}
	return count
}

// A service keeps its key when its display name changes. Use a suffix only
// when another managed service already owns the preferred key.
func (s *McpSettings) newManagedMcpID(name string) string {
	const maxIDLength = 128
	id := name
	for index := 2; s.managed[id].ID != ""; index++ {
		suffix := "-" + strconv.Itoa(index)
		id = name[:min(len(name), maxIDLength-len(suffix))] + suffix
	}
	return id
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
		Config: &record.Config, AuthState: s.mcpState(record), Members: []c.McpEditMember{}}
	for _, id := range slices.Sorted(maps.Keys(record.Providers)) {
		native, err := s.native(id)
		if err != nil {
			continue
		}
		member := mcpEditMember(native, record.Name, nil)
		member.Target = s.configPath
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
	if s.configuredCount() >= 128 {
		return nil, mcpError("MCP_LIMIT_EXCEEDED")
	}
	id := s.newManagedMcpID(snapshot.Name)
	providers := map[string]bool{}
	for _, member := range snapshot.Members {
		native, err := s.native(member.ProviderID)
		// Such an Agent would load its own entry next to Hearth's.
		if err != nil || native.target != member.Target || c.McpLoadsOwnServers(native.config.Kind) || native.config.Kind == "opencode" && native.config.ServerURL != nil {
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
	record := mcpManagedRecord{ID: id, Name: snapshot.Name, NativeName: snapshot.Name, Config: *snapshot.Config, Providers: providers}
	if err := s.saveManaged(ctx, record); err != nil {
		return nil, err
	}
	delete(s.editors, snapshot.EditID)
	s.changed()
	return s.managedSnapshot(s.managed[id])
}

func (s *McpSettings) editManaged(ctx context.Context, method string, in mcpSettingsInput, snapshot c.McpEditSnapshot) (c.McpEditResult, error) {
	result := c.McpEditResult{}
	if err := s.readManaged(ctx); err != nil {
		return result, err
	}
	record, ok := s.managed[snapshot.ManagedID]
	if !ok || len(snapshot.Members) == 0 || snapshot.Members[0].Revision != record.Revision {
		return result, mcpError("MCP_EDIT_CONFLICT")
	}
	if method == "provider.mcp.remove" {
		if err := s.deleteManaged(ctx, record); err != nil {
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
		if in.Name != "" {
			record.Name = in.Name
		}
		record.Config = config
		if err = s.saveManaged(ctx, record); err != nil {
			return result, err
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
			if err := s.deleteManaged(ctx, record); err != nil {
				return err
			}
		} else if err := s.saveManaged(ctx, record); err != nil {
			return err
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
