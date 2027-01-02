package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type McpSettings struct {
	registry      *ProviderRegistryState
	accounts      *ProviderAccountExecutions
	storage       *SQLiteStorage
	home          string
	environment   func() map[string]string
	changed       func()
	mu            sync.Mutex
	editors       map[string]mcpEditor
	unrecorded    map[mcpMemberKey]mcpAssociation
	vault         func(string, string) (string, error)
	managedLoaded bool
	managedErr    error
	managed       map[string]mcpManagedRecord
	authJobs      map[string]mcpAuthJob
	authStates    map[string]string
	proxy         *mcpProxy
	workers       sync.WaitGroup
	authChanged   func(c.McpAuthorizationResult)
	configPath    string
	configRaw     []byte
	editorExpiry  *time.Timer
	closed        bool
	// connections are those of the service plugins that readManaged has not
	// loaded yet.
	connections []mcpManagedRecord
	// hearthmates is what the files of the roles held when they were last read, by role.
	hearthmates map[string]hearthmateMcpText
	// reported holds the state of each server of a role that a Chat was told it lacks.
	reported map[string]string
	// askTool lets the user decide about one call of a plugin's tool.
	askTool func(context.Context, mcpToolCall) bool
	// usedTool hears of each call of a plugin's tool that goes to the service.
	usedTool func(mcpToolCall)
}

type mcpEditor struct {
	snapshot c.McpEditSnapshot
	expires  time.Time
}

type mcpMemberKey struct{ ProviderID, Target, Name string }
type mcpAssociation struct{ Group, Fingerprint string }

type mcpSettingsInput struct {
	ProviderID      string          `json:"providerInstanceId"`
	Name            string          `json:"name"`
	Config          json.RawMessage `json:"config"`
	GroupID         string          `json:"groupId"`
	Enabled         *bool           `json:"enabled"`
	EditID          string          `json:"editId"`
	OperationID     string          `json:"operationId"`
	Management      string          `json:"management"`
	AssociationOnly bool            `json:"associationOnly"`
	ManagedID       string          `json:"managedId"`
	Action          string          `json:"action"`
	OAuthClient     json.RawMessage `json:"oauthClient"`
}

func NewMcpSettings(registry *ProviderRegistryState, storage *SQLiteStorage, home string, environment func() map[string]string, changed func()) *McpSettings {
	return &McpSettings{registry: registry, storage: storage, home: home, environment: environment, changed: changed,
		editors: map[string]mcpEditor{}, configPath: filepath.Join(filepath.Dir(storage.path), "config.toml"), managed: map[string]mcpManagedRecord{}, authJobs: map[string]mcpAuthJob{}, authStates: map[string]string{}, unrecorded: map[mcpMemberKey]mcpAssociation{},
		hearthmates: map[string]hearthmateMcpText{}, reported: map[string]string{}}
}

func (s *McpSettings) defaultWorkingDirectory() string {
	return filepath.Join(filepath.Dir(s.configPath), "mcps")
}

// AttachAccounts lets inventory probes use the same active account as new chats.
func (s *McpSettings) AttachAccounts(accounts *ProviderAccountExecutions) {
	s.accounts = accounts
}

func (s *McpSettings) Handle(ctx context.Context, request c.Request) (any, error) {
	if len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil || host.Kind != "local" {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
	}
	var in mcpSettingsInput
	decoder := json.NewDecoder(bytes.NewReader(request.Params))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil || len(request.Params) > 1<<20 {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	if in.OAuthClient != nil && (request.Method != "provider.mcp.authorize" || in.Action != "start") {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	// All mutations and snapshot acquisition serialize across instances sharing a file.
	// Independent inventory reads can use the Provider concurrently.
	if request.Method == "provider.mcp.list" {
		native, err := s.native(in.ProviderID)
		if err != nil {
			return nil, err
		}
		entries, err := native.read(ctx)
		var connectors []c.McpAccountConnector
		var accountErr error
		if native.config.Kind == "claude" {
			connectors, accountErr = s.claudeAccountConnectors(ctx, native)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		view := s.inventory(ctx, native, entries)
		view.AccountConnectors = connectors
		view.AccountConnectorsUnavailable = accountErr != nil
		if err != nil {
			if len(view.Servers) == 0 && len(connectors) == 0 && view.ConfigError == "" && accountErr == nil {
				return nil, mcpSafeError(err)
			}
			view.NativeError = mcpErrorCode(err)
		}
		return view, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	s.mcpExpireEditors()
	defer s.scheduleMcpExpiry()
	var result any
	var err error
	switch request.Method {
	case "provider.mcp.authorize":
		result, err = s.authorizeManaged(ctx, in)
	case "provider.mcp.adopt":
		result, err = s.adoptManaged(ctx, in)
	case "provider.mcp.add", "provider.mcp.setEnabled":
		result, err = s.mutateOne(ctx, request.Method, in)
	case "provider.mcp.editRead":
		result, err = s.editRead(ctx, in)
	case "provider.mcp.editRelease":
		delete(s.editors, in.EditID)
		return map[string]bool{"released": true}, nil
	case "provider.mcp.editUpdate", "provider.mcp.remove", "provider.mcp.editRetry":
		result, err = s.edit(ctx, request.Method, in)
	default:
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	return result, mcpSafeError(err)
}

// Raw command output and native config errors can contain credentials.
func mcpSafeError(err error) error {
	if err == nil {
		return nil
	}
	var value *c.RuntimeError
	if errors.As(err, &value) && strings.HasPrefix(value.Code, "MCP_") {
		return value
	}
	return mcpError("MCP_OPERATION_FAILED")
}

func mcpFingerprint(raw json.RawMessage) string {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) == nil && value != nil {
		delete(value, "enabled")
		if kind, _ := value["type"].(string); slices.Contains([]string{"stdio", "local", "http", "remote", "streamable-http"}, kind) {
			delete(value, "type")
		}
		if argv, ok := value["command"].([]any); ok && len(argv) > 0 {
			value["command"], value["args"] = argv[0], argv[1:]
		}
		_, codex := value["http_headers"]
		for from, to := range map[string]string{"environment": "env", "env_vars": "envVars", "http_headers": "headers", "env_http_headers": "envHeaders", "bearer_token_env_var": "bearerTokenEnvVar"} {
			if field, ok := value[from]; ok {
				value[to] = field
				delete(value, from)
			}
		}
		if headers, ok := value["headers"].(map[string]any); ok {
			parsed := map[string]string{}
			for name, item := range headers {
				if text, ok := item.(string); ok {
					parsed[name] = text
				}
			}
			if len(parsed) == len(headers) {
				var config c.McpConfig
				kind := ""
				if codex {
					kind = "codex"
				}
				c.PromoteMcpHeaders(&config, parsed, kind)
				delete(value, "headers")
				if config.Bearer != "" {
					value["bearerTokenEnvVar"] = config.Bearer
				}
				if config.Headers != nil {
					value["headers"] = mcpLowerHeaders(config.Headers)
				}
				env := mcpLowerHeaders(config.EnvHeads)
				if native, ok := value["envHeaders"].(map[string]any); ok {
					for name, item := range native {
						env[strings.ToLower(name)] = item
					}
				}
				if len(env) > 0 {
					value["envHeaders"] = env
				}
			}
		}
		for _, key := range []string{"env", "headers", "envHeaders", "args", "envVars"} {
			switch item := value[key].(type) {
			case map[string]any:
				if len(item) == 0 {
					delete(value, key)
				}
			case []any:
				if len(item) == 0 {
					delete(value, key)
				}
			}
		}
		var canonical bytes.Buffer
		encoder := json.NewEncoder(&canonical)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(value) == nil {
			raw = bytes.TrimSuffix(canonical.Bytes(), []byte{'\n'})
		}
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func mcpLowerHeaders(src map[string]string) map[string]any {
	values := map[string]any{}
	for name, value := range src {
		values[strings.ToLower(name)] = value
	}
	return values
}

func mcpServerEnabled(raw json.RawMessage) bool {
	var entry struct{ Enabled *bool }
	_ = json.Unmarshal(raw, &entry)
	return entry.Enabled == nil || *entry.Enabled
}

func (s *McpSettings) associations(ctx context.Context, providerID, target string) (map[string]mcpAssociation, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	rows, err := s.storage.conn.QueryContext(ctx, "SELECT name, group_id, COALESCE(fingerprint, '') FROM mcp_associations WHERE provider_instance_id=? AND target=?", providerID, target)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := map[string]mcpAssociation{}
	for rows.Next() {
		var name string
		var a mcpAssociation
		if err = rows.Scan(&name, &a.Group, &a.Fingerprint); err != nil {
			return nil, err
		}
		result[name] = a
	}
	return result, rows.Err()
}

func (s *McpSettings) saveAssociation(ctx context.Context, key mcpMemberKey, a mcpAssociation) error {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	if a.Group == "" {
		_, err := s.storage.conn.ExecContext(ctx, "DELETE FROM mcp_associations WHERE provider_instance_id=? AND target=? AND name=?", key.ProviderID, key.Target, key.Name)
		return err
	}
	_, err := s.storage.conn.ExecContext(ctx, `INSERT INTO mcp_associations(provider_instance_id,target,name,group_id,fingerprint) VALUES(?,?,?,?,?)
		ON CONFLICT(provider_instance_id,target,name) DO UPDATE SET group_id=excluded.group_id,fingerprint=excluded.fingerprint`, key.ProviderID, key.Target, key.Name, a.Group, a.Fingerprint)
	return err
}

func (s *McpSettings) inventory(ctx context.Context, native mcpNativeConfig, entries mcpEntries) c.McpInventory {
	id := native.config.InstanceID
	view := c.McpInventory{ProviderID: id, Target: native.target, CanToggle: native.config.Kind != "claude", Servers: []c.McpServer{}}
	links, err := s.associations(ctx, id, native.target)
	view.AssociationError = err != nil
	pendingNames := map[string]bool{}
	if operations, err := s.operations(ctx); err == nil {
		for _, operation := range operations {
			for _, member := range operation.Members {
				if member.ProviderID == id && member.Target == native.target {
					pendingNames[member.Name] = true
				}
			}
		}
	}

	for _, name := range slices.Sorted(maps.Keys(entries)) {
		raw := entries[name]
		var detail struct {
			Type, URL string
			Command   json.RawMessage
		}
		_ = json.Unmarshal(raw, &detail)
		item := c.McpServer{Name: name, Enabled: mcpServerEnabled(raw), Transport: "unknown", Pending: pendingNames[name]}
		switch {
		case detail.Type == "sse":
			item.Transport, item.Endpoint = "sse", redactMcpURL(detail.URL)
		case detail.URL != "":
			item.Transport, item.Endpoint = "http", redactMcpURL(detail.URL)
		case json.Unmarshal(detail.Command, &item.Endpoint) == nil && item.Endpoint != "":
			item.Transport = "stdio"
		default:
			var args []string
			if json.Unmarshal(detail.Command, &args) == nil && len(args) > 0 {
				item.Transport, item.Endpoint = "stdio", args[0]
			}
		}
		a := links[name]
		if a.Fingerprint == "" || a.Fingerprint == mcpFingerprint(raw) {
			item.GroupID = a.Group
		}
		if pending := s.unrecorded[mcpMemberKey{id, native.target, name}]; pending.Group != "" && pending.Fingerprint == mcpFingerprint(raw) {
			item.GroupID, item.Pending = pending.Group, true
		}
		view.Servers = append(view.Servers, item)
	}
	return s.mergeManaged(ctx, view)
}

func (s *McpSettings) mutateOne(ctx context.Context, method string, in mcpSettingsInput) (any, error) {
	native, err := s.native(in.ProviderID)
	if err != nil {
		return nil, err
	}
	if in.Name == "" || len(in.Name) > 256 {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	key := mcpMemberKey{in.ProviderID, native.target, in.Name}
	links, err := s.associations(ctx, key.ProviderID, key.Target)
	if err != nil {
		return nil, mcpError("MCP_ASSOCIATION_FAILED")
	}

	_ = s.readManaged(ctx)
	if method == "provider.mcp.setEnabled" {
		record, managed := s.managedRecord(in.ProviderID, in.Name)
		if in.ManagedID != "" && (!managed || record.ID != in.ManagedID) {
			return nil, mcpError("MCP_EDIT_CONFLICT")
		}
		if managed {
			if in.Enabled == nil {
				return nil, mcpError("MCP_FORM_INVALID")
			}
			record.Providers = maps.Clone(record.Providers)
			record.Providers[in.ProviderID] = *in.Enabled
			if err = s.saveManaged(ctx, record); err != nil {
				return nil, err
			}
			s.changed()
			return s.managedInventory(ctx, native), nil
		}
		if in.Enabled == nil || native.config.Kind == "codex" && !mcpNamePattern.MatchString(in.Name) {
			return nil, mcpError("MCP_FORM_INVALID")
		}
		entries, err := native.mutate(ctx, in.Name, "toggle", "", func(current json.RawMessage) (json.RawMessage, error) {
			var fields mcpEntries
			if json.Unmarshal(current, &fields) != nil || fields == nil {
				return nil, mcpError("MCP_CONFIG_INVALID")
			}
			fields["enabled"], _ = json.Marshal(*in.Enabled)
			return json.Marshal(fields)
		})
		if err != nil {
			return nil, err
		}
		if a := links[in.Name]; a.Group != "" {
			a.Fingerprint = mcpFingerprint(entries[in.Name])
			if s.saveAssociation(ctx, key, a) != nil {
				s.unrecorded[key] = a
			}
		}
		if err := s.updateNativeMcpCopy(in.Name, in.ProviderID, func(entry map[string]any) any {
			if entry == nil {
				return nil
			}
			entry["enabled"] = *in.Enabled
			return entry
		}); err != nil {
			return nil, err
		}
		s.changed()
		return s.inventory(ctx, native, entries), nil
	}
	if !mcpNamePattern.MatchString(in.Name) || in.GroupID != "" && ((in.Management != "hearth" && !mcpUUID(in.GroupID)) || !mcpNamePattern.MatchString(in.GroupID)) {
		return nil, mcpError("MCP_FORM_INVALID")
	}
	// Terminal Agents register Hearth Browser under this name for every Provider.
	if in.Name == c.HearthBrowserMCPServer || (native.config.Kind == "claude" || c.McpLoadsOwnServers(native.config.Kind)) && in.Name == hearthAgentsServer || native.config.Kind == "opencode" && strings.HasPrefix(in.Name, "hearth-agents-") {
		return nil, mcpError("MCP_NAME_RESERVED")
	}
	if in.Management == "hearth" {
		return s.addManaged(ctx, native, in)
	}
	if in.Management != "" && in.Management != "native" || in.OAuthClient != nil {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	config, err := decodeMcpConfig(in.Config, native.config.Kind)
	if err != nil {
		return nil, err
	}
	if config.Type == "stdio" {
		supportsCwd := c.McpSupportsWorkingDirectory(native.config.Kind, native.config.ServerURL)
		if config.Cwd != "" && !supportsCwd {
			return nil, mcpError("MCP_FIELDS_UNSUPPORTED")
		}
		if config.Cwd == "" && supportsCwd {
			config.Cwd = s.defaultWorkingDirectory()
		}
		if config.Cwd != "" {
			config.Cwd = ExpandProviderHome(config.Cwd, native.home, native.home)
			if !in.AssociationOnly {
				if err := os.MkdirAll(config.Cwd, 0755); err != nil {
					return nil, err
				}
			}
		}
	}
	entry, _ := json.Marshal(nativeMcpEntry(config, native.config.Kind))
	var entries mcpEntries
	if in.AssociationOnly || in.GroupID != "" && links[in.Name].Group == in.GroupID {
		entries, err = native.read(ctx)
		if err != nil {
			return nil, err
		}
	}
	if in.AssociationOnly {
		pending, linked := s.unrecorded[key], links[in.Name]
		existing := entries[in.Name]
		match := func(a mcpAssociation) bool {
			return in.GroupID != "" && a.Group == in.GroupID && a.Fingerprint == mcpFingerprint(existing)
		}
		if existing == nil || !match(pending) && !match(linked) {
			return nil, mcpError("MCP_ASSOCIATION_FAILED")
		}
	} else if existing := entries[in.Name]; existing == nil || links[in.Name].Fingerprint != mcpFingerprint(existing) {
		entries, err = native.mutate(ctx, in.Name, "add", "", func(json.RawMessage) (json.RawMessage, error) { return entry, nil })
		if err != nil {
			return nil, err
		}
	}
	copyErr := s.updateNativeMcpCopy(in.Name, in.ProviderID, func(map[string]any) any {
		return hearthNativeEntry(config, mcpServerEnabled(entries[in.Name]))
	})
	if in.GroupID != "" {
		association := mcpAssociation{in.GroupID, mcpFingerprint(entries[in.Name])}
		if err := s.saveAssociation(ctx, key, association); err != nil || copyErr != nil {
			s.unrecorded[key] = association
		} else {
			delete(s.unrecorded, key)
		}
	} else if copyErr != nil {
		return nil, copyErr
	}
	s.changed()
	return s.inventory(ctx, native, entries), nil
}

func mcpConfigEquals(a, b c.McpConfig) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

func mcpUUID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == strings.ToLower(id)
}

func (s *McpSettings) mcpExpireEditors() {
	now := time.Now()
	for id, editor := range s.editors {
		if !now.Before(editor.expires) {
			delete(s.editors, id)
		}
	}
}

func (s *McpSettings) scheduleMcpExpiry() {
	if s.editorExpiry != nil {
		s.editorExpiry.Stop()
		s.editorExpiry = nil
	}
	if s.closed || len(s.editors) == 0 {
		return
	}
	var next time.Time
	for _, editor := range s.editors {
		if next.IsZero() || editor.expires.Before(next) {
			next = editor.expires
		}
	}
	s.editorExpiry = time.AfterFunc(time.Until(next), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.mcpExpireEditors()
		s.scheduleMcpExpiry()
	})
}

// launchRevisions lists the managed MCP servers a launch of this Provider
// instance includes, with their revisions.
func (s *McpSettings) launchRevisions(instanceID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return []string{"closed"}
	}
	if err := s.readManaged(context.Background()); err != nil && !s.managedLoaded {
		return []string{"invalid"}
	}
	var result []string
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		if enabled, ok := record.provider(instanceID); ok && record.Hearthmate == "" {
			entry := hearthMcpEntry(record)
			entry.Providers = map[string]bool{instanceID: enabled}
			raw, _ := json.Marshal(entry)
			result = append(result, id+"@"+hearthMcpDigest(raw)+"@"+record.AuthGeneration+strconv.FormatBool(record.ReadOnly)+record.Alias)
		}
	}
	return result
}
