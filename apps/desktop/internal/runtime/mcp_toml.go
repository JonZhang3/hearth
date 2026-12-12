package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

type hearthMcpServer struct {
	NativeName string            `toml:"native_name,omitempty"`
	Name       string            `toml:"name,omitempty"`
	URL        string            `toml:"url"`
	Bearer     string            `toml:"bearer_token_env_var,omitempty"`
	Headers    map[string]string `toml:"http_headers,omitempty"`
	EnvHeaders map[string]string `toml:"env_http_headers,omitempty"`
	Providers  map[string]bool   `toml:"providers,inline"`
	OAuth      *hearthMcpOAuth   `toml:"oauth,omitempty"`
}

type hearthMcpOAuth struct {
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret,omitempty"`
	Scope        string `toml:"scope,omitempty"`
}

func hearthMcpEntry(record mcpManagedRecord) hearthMcpServer {
	entry := hearthMcpServer{Name: record.Name, NativeName: record.NativeName, URL: record.Config.URL, Bearer: record.Config.Bearer,
		Headers: record.Config.Headers, EnvHeaders: record.Config.EnvHeads, Providers: record.Providers}
	if entry.Name == record.ID {
		entry.Name = ""
	}
	return entry
}

func (s *McpSettings) managedConfigError(reason string) error {
	return &c.RuntimeError{Code: "MCP_HEARTH_CONFIG_INVALID", Message: s.configPath + " — " + reason}
}

func (s *McpSettings) parseManagedConfig(raw []byte) (map[string]mcpManagedRecord, error) {
	var root map[string]any
	if err := toml.Unmarshal(raw, &root); err != nil {
		var syntax *toml.DecodeError
		if errors.As(err, &syntax) {
			line, column := syntax.Position()
			return nil, s.managedConfigError(fmt.Sprintf("invalid TOML at line %d, column %d", line, column))
		}
		return nil, s.managedConfigError("invalid TOML")
	}
	records := map[string]mcpManagedRecord{}
	value, exists := root["mcp"]
	if !exists {
		return records, nil
	}
	section, ok := value.(map[string]any)
	if !ok {
		return nil, s.managedConfigError("mcp must be a table")
	}
	servers, exists := section["servers"]
	if !exists {
		return records, nil
	}
	table, ok := servers.(map[string]any)
	if !ok || len(table) > 128 {
		return nil, s.managedConfigError("mcp.servers must be a table with at most 128 entries")
	}
	names := map[string]map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(table)) {
		fields, ok := table[id].(map[string]any)
		if !ok || !mcpNamePattern.MatchString(id) {
			return nil, s.managedConfigError("invalid service identifier or table in mcp.servers")
		}
		bad := func(reason string) error { return s.managedConfigError("mcp.servers." + id + " — " + reason) }
		data, err := toml.Marshal(fields)
		if err != nil || len(data) > 256<<10 {
			return nil, bad("entry exceeds the configuration limit")
		}
		var entry hearthMcpServer
		if err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&entry); err != nil {
			return nil, bad("unknown field or incorrect field type")
		}
		if entry.Name == "" {
			entry.Name = id
		}
		if !mcpNamePattern.MatchString(entry.Name) || entry.NativeName != "" && !mcpNamePattern.MatchString(entry.NativeName) || !mcpAddressUsable(entry.URL) || len(entry.Providers) == 0 {
			return nil, bad("a valid name, HTTP URL and at least one Provider are required")
		}
		config, _ := json.Marshal(c.McpConfig{Type: "http", URL: entry.URL, Headers: entry.Headers, EnvHeads: entry.EnvHeaders, Bearer: entry.Bearer})
		cfg, err := decodeMcpConfig(config, "")
		if err != nil {
			return nil, bad("invalid HTTP headers or environment variable references")
		}
		record := mcpManagedRecord{ID: id, Name: entry.Name, NativeName: entry.NativeName, Config: cfg, Providers: entry.Providers}
		if entry.OAuth != nil {
			client, _ := json.Marshal(c.McpOAuthClient{ClientID: entry.OAuth.ClientID, ClientSecret: entry.OAuth.ClientSecret, Scope: entry.OAuth.Scope})
			if record.OAuthClient, err = readMcpOAuthClient(client); err != nil {
				return nil, bad("invalid OAuth client configuration")
			}
		}
		for provider := range record.Providers {
			if provider == "" || len(provider) > 256 || names[provider][record.Name] || names[provider][record.providerName()] {
				return nil, bad("invalid Provider identifier or duplicate service name for a Provider")
			}
			if names[provider] == nil {
				names[provider] = map[string]bool{}
			}
			names[provider][record.Name] = true
			names[provider][record.providerName()] = true
		}
		normalized, _ := json.Marshal(hearthMcpEntry(record))
		record.Revision = hearthMcpDigest(normalized)
		record.AuthGeneration = mcpAuthIdentity(record)
		records[id] = record
	}
	return records, nil
}

func editHearthMcpEntry(raw []byte, id string, entry *hearthMcpServer) ([]byte, error) {
	if entry == nil {
		return hearthconfig.EditTable(raw, []string{"mcp", "servers", id}, nil)
	}
	return hearthconfig.EditTable(raw, []string{"mcp", "servers", id}, *entry)
}

func (s *McpSettings) writeManagedEntry(ctx context.Context, id, expected string, entry *hearthMcpServer) error {
	if err := s.readManaged(ctx); err != nil {
		return err
	}
	if s.managed[id].Revision != expected {
		return mcpError("MCP_EDIT_CONFLICT")
	}
	data, err := editHearthMcpEntry(s.configRaw, id, entry)
	if err != nil {
		return s.managedConfigError("cannot safely update the MCP entry")
	}
	records, err := s.parseManagedConfig(data)
	if err != nil {
		return err
	}
	if err = mcpConfigWriteError(hearthconfig.Write(s.configPath, s.configRaw, data)); err != nil {
		return err
	}
	return s.applyManagedConfig(ctx, data, records)
}

// mcpConfigWriteError reports a shared configuration write failure in MCP terms.
func mcpConfigWriteError(err error) error {
	switch {
	case errors.Is(err, hearthconfig.ErrConflict):
		return mcpError("MCP_EDIT_CONFLICT")
	case errors.Is(err, hearthconfig.ErrTooLarge):
		return mcpError("MCP_LIMIT_EXCEEDED")
	}
	return err
}

func hearthMcpDigest(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
