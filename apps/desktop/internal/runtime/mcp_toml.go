package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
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

func readHearthConfig(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("cannot read a regular configuration file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open the configuration file")
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, maxMcpDocument+1))
	if err != nil || len(raw) > maxMcpDocument {
		return nil, errors.New("cannot read the configuration file or it exceeds 8 MiB")
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, nil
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
		return editHearthConfigTable(raw, []string{"mcp", "servers", id}, nil)
	}
	return editHearthConfigTable(raw, []string{"mcp", "servers", id}, *entry)
}

// Replace only the target service expressions. Other tables and comments keep
// their original spelling and position in the file.
func editHearthConfigTable(raw []byte, prefix []string, entry any) ([]byte, error) {
	var parser unstable.Parser
	parser.Reset(raw)
	var scope []string
	var output bytes.Buffer
	last := 0
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable && node.Kind != unstable.KeyValue {
			continue
		}
		var keys []string
		var offset int
		iter := node.Key()
		for iter.Next() {
			key := iter.Node()
			if len(keys) == 0 {
				offset = int(key.Raw.Offset)
			}
			keys = append(keys, string(key.Data))
		}
		path := keys
		end := offset
		if node.Kind == unstable.KeyValue {
			path = append(slices.Clone(scope), keys...)
			end = int(node.Raw.Offset + node.Raw.Length)
			if len(path) < len(prefix) && slices.Equal(path, prefix[:len(path)]) {
				if value := node.Value(); value.Kind == unstable.InlineTable {
					return editInlineMcpTable(raw, int(value.Raw.Offset), end, path, prefix[len(path):], entry)
				}
				return nil, errors.New("mcp configuration must use tables")
			}
		} else {
			scope = keys
		}
		if len(path) < len(prefix) || !slices.Equal(path[:len(prefix)], prefix) {
			continue
		}
		start := bytes.LastIndexByte(raw[:offset], '\n') + 1
		if newline := bytes.IndexByte(raw[end:], '\n'); newline >= 0 {
			end += newline + 1
		} else {
			end = len(raw)
		}
		if last == 0 {
			output.Write(raw[:start])
		} else {
			appendHearthConfigSection(&output, raw[last:start])
		}
		last = end
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	if last == 0 {
		output.Write(raw)
	} else {
		appendHearthConfigSection(&output, raw[last:])
	}
	if entry != nil {
		value := entry
		for i := len(prefix) - 1; i >= 0; i-- {
			value = map[string]any{prefix[i]: value}
		}
		data, err := toml.Marshal(value)
		if err != nil {
			return nil, err
		}
		// The encoder can emit parent tables that already exist in the document.
		var generated unstable.Parser
		generated.Reset(data)
		section := -1
		for generated.NextExpression() {
			node := generated.Expression()
			if node.Kind != unstable.Table {
				continue
			}
			var keys []string
			iter := node.Key()
			for iter.Next() {
				keys = append(keys, string(iter.Node().Data))
			}
			if slices.Equal(keys, prefix) {
				iter = node.Key()
				iter.Next()
				section = bytes.LastIndexByte(data[:int(iter.Node().Raw.Offset)], '\n') + 1
				break
			}
		}
		if section < 0 {
			return nil, errors.New("cannot encode MCP service table " + strings.Join(prefix, "."))
		}
		appendHearthConfigSection(&output, data[section:])
	}
	return output.Bytes(), nil
}

// Keep one blank line at a splice while retaining the contents of both sections.
func appendHearthConfigSection(output *bytes.Buffer, section []byte) {
	raw := output.Bytes()
	for len(raw) > 0 {
		end := len(raw)
		if raw[end-1] == '\n' {
			end--
		}
		start := bytes.LastIndexByte(raw[:end], '\n') + 1
		if len(bytes.TrimSpace(raw[start:end])) != 0 {
			break
		}
		raw = raw[:start]
	}
	output.Truncate(len(raw))
	for {
		line, rest, found := bytes.Cut(section, []byte("\n"))
		if len(bytes.TrimSpace(line)) != 0 {
			break
		}
		if !found {
			return
		}
		section = rest
	}
	if output.Len() > 0 {
		if raw[len(raw)-1] != '\n' {
			output.WriteByte('\n')
		}
		output.WriteByte('\n')
	}
	output.Write(section)
}

// When the user wrote a whole group inline, replace only that inline value.
func editInlineMcpTable(raw []byte, start, end int, path, remaining []string, entry any) ([]byte, error) {
	var table map[string]any
	if err := toml.Unmarshal(raw, &table); err != nil {
		return nil, err
	}
	for _, key := range path {
		var ok bool
		if table, ok = table[key].(map[string]any); !ok {
			return nil, errors.New("invalid inline MCP table")
		}
	}
	parent := table
	for _, key := range remaining[:len(remaining)-1] {
		child, ok := parent[key].(map[string]any)
		if !ok {
			if _, exists := parent[key]; exists {
				return nil, errors.New("invalid inline MCP table")
			}
			child = map[string]any{}
			parent[key] = child
		}
		parent = child
	}
	key := remaining[len(remaining)-1]
	if entry == nil {
		delete(parent, key)
	} else {
		parent[key] = entry
	}
	var encoded bytes.Buffer
	if err := toml.NewEncoder(&encoded).SetTablesInline(true).Encode(map[string]any{"value": table}); err != nil {
		return nil, err
	}
	_, value, ok := bytes.Cut(encoded.Bytes(), []byte(" = "))
	if !ok {
		return nil, errors.New("cannot encode inline MCP table")
	}
	result := append(bytes.Clone(raw[:start]), bytes.TrimSpace(value)...)
	return append(result, raw[end:]...), nil
}

func writeHearthConfig(path string, expected, data []byte) error {
	if len(data) > maxMcpDocument {
		return mcpError("MCP_LIMIT_EXCEEDED")
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".hearth-config-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	latest, err := readHearthConfig(path)
	if err != nil || (latest == nil) != (expected == nil) || !bytes.Equal(latest, expected) {
		return mcpError("MCP_EDIT_CONFLICT")
	}
	if expected == nil {
		if err = os.Link(temp.Name(), path); errors.Is(err, os.ErrExist) {
			return mcpError("MCP_EDIT_CONFLICT")
		}
		return err
	}
	return os.Rename(temp.Name(), path)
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
	if err = writeHearthConfig(s.configPath, s.configRaw, data); err != nil {
		return err
	}
	return s.applyManagedConfig(ctx, data, records)
}

func hearthMcpDigest(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
