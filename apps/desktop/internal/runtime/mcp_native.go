package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type mcpEntries map[string]json.RawMessage

type mcpNativeConfig struct {
	config c.ProviderInstanceConfig
	home   string
	env    map[string]string
	target string
}

func (s *McpSettings) native(id string) (mcpNativeConfig, error) {
	config, err := s.registry.Config(id)
	if err != nil || config == nil || !config.Enabled {
		return mcpNativeConfig{}, mcpError("MCP_PROVIDER_MISSING")
	}
	env, err := BuildProviderEnvironment(*config, s.environment(), nil, s.home, s.home)
	if err != nil {
		return mcpNativeConfig{}, mcpError("MCP_ENV_MISSING")
	}
	home := providerHome(config.Kind, env, s.home)
	native := mcpNativeConfig{config: *config, home: home, env: env}
	switch config.Kind {
	case "codex":
		path := mcpFirst(env["CODEX_HOME"], filepath.Join(home, ".codex"))
		if config.HomePath != nil && *config.HomePath != "" {
			path = *config.HomePath
		}
		native.target = filepath.Join(ExpandProviderHome(path, home, home), "config.toml")
		env["CODEX_HOME"] = filepath.Dir(native.target)
	case "claude":
		dir := env["CLAUDE_CONFIG_DIR"]
		if !filepath.IsAbs(dir) {
			dir = home
		}
		native.target = filepath.Join(dir, ".claude.json")
	case "pi":
		dir := filepath.Join(home, ".pi", "agent")
		if config.AgentDir != nil {
			dir = ExpandProviderHome(*config.AgentDir, home, home)
		}
		native.target = filepath.Join(dir, "mcp.json")
	case "opencode":
		if config.ServerURL != nil {
			native.target = redactMcpURL(*config.ServerURL)
		} else {
			env["XDG_CONFIG_HOME"] = mcpFirst(env["XDG_CONFIG_HOME"], filepath.Join(home, ".config"))
			native.target = filepath.Join(env["XDG_CONFIG_HOME"], "opencode")
		}
	case "antigravity":
		dir := antigravityConfigDirectory(*config, env, s.home)
		if dir == "" {
			return mcpNativeConfig{}, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		native.target = filepath.Join(dir, antigravityServersFile)
	case "grok":
		native.target = filepath.Join(grokDirectory(env, s.home, s.home), "config.toml")
	default:
		return mcpNativeConfig{}, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	return native, nil
}

// accountNative is native with the account the user signed in with in Hearth.
func (s *McpSettings) accountNative(native mcpNativeConfig) (mcpNativeConfig, error) {
	if s.accounts == nil {
		return native, nil
	}
	active, err := s.accounts.Resolve(native.config, nil)
	if err != nil {
		return native, err
	}
	native.config = active.Config
	native.env, err = BuildProviderEnvironment(native.config, s.environment(), active.EnvironmentOverrides, s.home, native.home)
	return native, err
}

func mcpFirst(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func (n mcpNativeConfig) codex(ctx context.Context, action func(*codex.Client, mcpEntries, string) error) error {
	env := probeEnvironmentEntries(n.env)
	var client *codex.Client
	err := providers.LaunchProviderProcess(n.config.BinaryPath, n.home, env, func(path providers.Launch) error {
		var err error
		client, err = codex.Start(path, n.home, env, nil)
		return err
	})
	if err != nil {
		return err
	}
	return actionWithMcpCodex(ctx, client, action)
}

func actionWithMcpCodex(ctx context.Context, client *codex.Client, action func(*codex.Client, mcpEntries, string) error) error {
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	go func() {
		for range client.Events() {
		}
	}()
	if err := client.Initialize(ctx); err != nil {
		return err
	}
	var result struct {
		Layers []struct {
			Name struct {
				Type    string
				Profile string
			}
			Config struct {
				Entries mcpEntries `json:"mcp_servers"`
			}
			Version string
		}
	}
	if err := client.Request(ctx, "config/read", map[string]bool{"includeLayers": true}, &result); err != nil {
		return err
	}
	for _, layer := range result.Layers {
		if layer.Name.Type == "user" && layer.Name.Profile == "" {
			entries := layer.Config.Entries
			if entries == nil {
				entries = mcpEntries{}
			}
			return action(client, entries, layer.Version)
		}
	}
	return mcpError("MCP_INTERFACE_UNAVAILABLE")
}

// command runs the Provider's CLI to change its settings.
func (n mcpNativeConfig) command(ctx context.Context, args ...string) error {
	env := probeEnvironmentEntries(n.env)
	return providers.LaunchProviderProcess(n.config.BinaryPath, n.home, env, func(path providers.Launch) error {
		cmd := path.Command(ctx, args...)
		cmd.Dir, cmd.Env = n.home, env
		return runCommandTree(cmd)
	})
}

func (n mcpNativeConfig) read(ctx context.Context) (mcpEntries, error) {
	var entries mcpEntries
	var err error
	switch n.config.Kind {
	case "codex":
		if _, statErr := os.Stat(filepath.Dir(n.target)); errors.Is(statErr, os.ErrNotExist) {
			return mcpEntries{}, nil
		}
		err = n.codex(ctx, func(_ *codex.Client, values mcpEntries, _ string) error {
			entries = values
			return nil
		})
	case "opencode":
		err = n.openCode(ctx, func(_ openCodeRequest, values mcpEntries, _ []mcpDocument) error {
			entries = values
			return nil
		})
	default:
		var doc mcpDocument
		doc, err = n.document()
		entries = doc.entries
	}
	return entries, err
}

// document reads the settings file of a Provider that keeps its servers in the
// "mcpServers" group of one.
func (n mcpNativeConfig) document() (mcpDocument, error) {
	if n.config.Kind == "grok" {
		return readGrokDocument(n.target)
	}
	doc, err := readMcpDocument(n.target, "mcpServers", false)
	if n.config.Kind == "antigravity" {
		doc.antigravity = true
		for name, entry := range doc.entries {
			doc.entries[name] = readAntigravityServer(entry)
		}
	}
	return doc, err
}

// mutate checks the revision against freshly read data before modifying the current owner.
func (n mcpNativeConfig) mutate(ctx context.Context, name, mode, revision string, transform func(json.RawMessage) (json.RawMessage, error)) (mcpEntries, error) {
	update := func(entries mcpEntries) (json.RawMessage, error) {
		current := entries[name]
		if mode == "add" {
			if current != nil {
				return nil, mcpError("MCP_NAME_EXISTS")
			}
			if n.config.Kind == "pi" {
				canonical := strings.ReplaceAll(name, "-", "_")
				for other := range entries {
					if canonical == strings.ReplaceAll(other, "-", "_") {
						return nil, mcpError("MCP_NAME_EXISTS")
					}
				}
			}
		} else if current == nil && mode != "remove" || current != nil && revision != "" && mcpFingerprint(current) != revision {
			return nil, mcpError("MCP_EDIT_CONFLICT")
		}
		return transform(current)
	}
	var result mcpEntries
	var err error
	switch n.config.Kind {
	case "codex":
		if mode == "add" {
			if err := os.MkdirAll(filepath.Dir(n.target), 0700); err != nil {
				return nil, err
			}
		}
		err = n.codex(ctx, func(client *codex.Client, entries mcpEntries, version string) error {
			next, err := update(entries)
			if err != nil {
				return err
			}
			params := map[string]any{"reloadUserConfig": false}
			if version != "" {
				params["expectedVersion"] = version
			}
			if mode == "add" || mode == "toggle" {
				entries[name] = next
				params["edits"] = []any{map[string]any{"keyPath": "mcp_servers." + name, "value": next, "mergeStrategy": "replace"}}
			} else {
				if next == nil {
					delete(entries, name)
				} else {
					entries[name] = next
				}
				params["edits"] = []any{map[string]any{"keyPath": "mcp_servers", "value": entries, "mergeStrategy": "replace"}}
			}
			result = entries
			return client.Request(ctx, "config/batchWrite", params, nil)
		})
	case "opencode":
		err = n.openCode(ctx, func(request openCodeRequest, entries mcpEntries, docs []mcpDocument) error {
			next, err := update(entries)
			if err != nil {
				return err
			}
			switch mode {
			case "add", "toggle":
				if n.config.ServerURL != nil && request == nil {
					return mcpError("MCP_INTERFACE_UNAVAILABLE")
				}
				if n.config.ServerURL != nil {
					patch := next
					if mode == "toggle" {
						// The server may return expanded references. Patch only the
						// switch so those values never replace the stored references.
						var fields mcpEntries
						if err = json.Unmarshal(next, &fields); err != nil {
							return err
						}
						patch, _ = json.Marshal(mcpEntries{"enabled": fields["enabled"]})
					}
					_, err = request(ctx, http.MethodPatch, "/global/config", map[string]any{"mcp": mcpEntries{name: patch}}, nil)
				} else {
					// Add to the preferred document. Toggle only the highest layer
					// defining this server, preserving inherited fields in their owners.
					doc := docs[len(docs)-1]
					value := next
					if mode == "toggle" {
						for i := len(docs) - 1; i >= 0; i-- {
							if entry := docs[i].entries[name]; entry != nil {
								doc = docs[i]
								value, err = transform(entry)
								if err != nil {
									return err
								}
								break
							}
						}
					}
					err = doc.write(name, value)
				}
			default:
				if n.config.ServerURL != nil {
					return mcpError("MCP_INTERFACE_UNAVAILABLE")
				}
				var owners []mcpDocument
				for _, doc := range docs {
					if doc.entries[name] != nil {
						owners = append(owners, doc)
					}
				}
				if len(owners) == 0 && entries[name] != nil || mode == "edit" && len(owners) != 1 {
					return mcpError("MCP_INTERFACE_UNAVAILABLE")
				}
				if mode == "edit" && mcpFingerprint(owners[0].entries[name]) != revision {
					return mcpError("MCP_EDIT_CONFLICT")
				}
				for _, doc := range owners {
					if err = doc.write(name, next); err != nil {
						return err
					}
				}
			}
			if err != nil {
				return err
			}
			if next == nil {
				delete(entries, name)
			} else {
				entries[name] = next
			}
			result = entries
			return nil
		})
	default:
		doc, readErr := n.document()
		if readErr != nil {
			return nil, readErr
		}
		next, updateErr := update(doc.entries)
		if updateErr != nil {
			return nil, updateErr
		}
		switch {
		case n.config.Kind == "claude" && mode == "add":
			err = n.command(ctx, "mcp", "add-json", "--scope", "user", name, string(next))
		case n.config.Kind == "claude" && mode == "remove" && doc.entries[name] != nil:
			err = n.command(ctx, "mcp", "remove", "--scope", "user", name)
		case n.config.Kind == "claude" && mode == "toggle":
			err = mcpError("MCP_INTERFACE_UNAVAILABLE")
		case mode == "toggle" && slices.Contains(doc.off, name) && mcpServerEnabled(next):
			err = n.command(ctx, "mcp", "enable", name) // Takes it off the list as well.
		default:
			err = doc.write(name, next)
		}
		if next == nil {
			delete(doc.entries, name)
		} else {
			doc.entries[name] = next
		}
		result = doc.entries
	}
	return result, err
}

func (n mcpNativeConfig) openCode(ctx context.Context, action func(openCodeRequest, mcpEntries, []mcpDocument) error) error {
	if n.config.ServerURL != nil {
		conn, close, err := openCodeWorktree(ctx, n.config, n.home, n.env)
		if err != nil {
			return err
		}
		defer close()
		if conn.v2 {
			entries, err := conn.configuredServers(ctx)
			if err != nil {
				return err
			}
			// Its settings can be read but not written from outside.
			return action(nil, entries, nil)
		}
		request := conn.request
		var result struct{ MCP mcpEntries }
		if _, err = request(ctx, http.MethodGet, "/global/config", nil, &result); err != nil {
			return err
		}
		if result.MCP == nil {
			result.MCP = mcpEntries{}
		}
		return action(request, result.MCP, nil)
	}
	// Local settings belong to native files. The running server also contains
	// ephemeral Hearth MCP credentials and must never be used as the write source.
	var docs []mcpDocument
	raw := mcpEntries{}
	for _, file := range []string{"config.json", "opencode.json", "opencode.jsonc"} {
		doc, err := readMcpDocument(filepath.Join(n.target, file), "mcp", true)
		if err != nil {
			return err
		}
		if doc.raw == nil {
			continue
		}
		docs = append(docs, doc)
		for name, entry := range doc.entries {
			var before, after mcpEntries
			if json.Unmarshal(raw[name], &before) == nil && before != nil && json.Unmarshal(entry, &after) == nil && after != nil {
				for key, value := range after {
					before[key] = value
				}
				entry, _ = json.Marshal(before)
			}
			raw[name] = entry
		}
	}
	if len(docs) == 0 {
		docs = append(docs, mcpDocument{path: filepath.Join(n.target, "opencode.json"), key: "mcp", entries: mcpEntries{}, jsonc: true})
	}
	return action(nil, raw, docs)
}

type mcpDocument struct {
	path, key string
	raw       []byte
	entries   mcpEntries
	jsonc     bool
	// native names the entries in OpenCode 2's own "mcp.servers" and
	// "providers" groups.
	native map[string]bool
	// antigravity tells that the entries are translated from Antigravity's form.
	antigravity bool
	// toml tells that the file is one of TOML, whose servers read as JSON.
	toml bool
	// off names the servers that a list in Grok's file turns off.
	off []string
}

// openCodeServerEntries reads the "mcp" settings of OpenCode. 1.x lists the
// servers there. 2.x reads those too, and puts its own, which win, in a group
// named "servers" that says "disabled" instead of "enabled".
func openCodeServerEntries(group mcpEntries) (mcpEntries, map[string]bool) {
	entries, native := mcpEntries{}, map[string]bool{}
	for name, raw := range group {
		var entry struct{ Type string }
		typed := json.Unmarshal(raw, &entry) == nil && entry.Type != ""
		switch {
		case name == "timeout" && !typed:
		case name == "servers" && !typed:
			var servers map[string]map[string]json.RawMessage
			_ = json.Unmarshal(raw, &servers)
			for name := range servers {
				native[name] = true
			}
		default:
			entries[name] = raw
		}
	}
	if len(native) > 0 {
		var servers map[string]map[string]json.RawMessage
		_ = json.Unmarshal(group["servers"], &servers)
		for name, server := range servers {
			if disabled, ok := server["disabled"]; ok {
				var off bool
				_ = json.Unmarshal(disabled, &off)
				delete(server, "disabled")
				server["enabled"], _ = json.Marshal(!off)
			}
			entries[name], _ = json.Marshal(server)
		}
	}
	return entries, native
}

// patch sets one entry where the document keeps it.
func (d mcpDocument) patch(data []byte, name string, value json.RawMessage) ([]byte, error) {
	if !d.native[name] {
		return patchMcpDocument(data, d.jsonc, d.key, name, value)
	}
	if value == nil && (d.key == "provider" || name != "servers" && name != "timeout") {
		// An older entry of the name would take the place of the removed one.
		var err error
		if data, err = patchMcpDocument(data, d.jsonc, d.key, name, nil); err != nil {
			return nil, err
		}
	}
	if d.key == "provider" {
		return patchMcpDocument(data, d.jsonc, "providers", name, value)
	}
	if value != nil {
		var server mcpEntries
		if err := json.Unmarshal(value, &server); err != nil {
			return nil, err
		}
		if enabled, ok := server["enabled"]; ok {
			var on bool
			_ = json.Unmarshal(enabled, &on)
			delete(server, "enabled")
			if !on {
				server["disabled"] = json.RawMessage("true")
			}
		}
		value, _ = json.Marshal(server)
	}
	masked := data
	if d.jsonc {
		masked = maskMcpJSONC(data)
	}
	root, _, err := mcpObjectSpans(masked)
	if err != nil {
		return nil, err
	}
	for _, group := range root {
		if group.name != d.key {
			continue
		}
		inner, err := patchMcpDocument(data[group.value:group.end], d.jsonc, "servers", name, value)
		if err != nil {
			return nil, err
		}
		result := append(bytes.Clone(data[:group.value]), inner...)
		return validateMcpPatch(append(result, data[group.end:]...), d.jsonc)
	}
	return data, nil
}

const maxMcpDocument = 8 << 20

func readMcpDocument(path, key string, jsonc bool) (mcpDocument, error) {
	doc := mcpDocument{path: path, key: key, entries: mcpEntries{}, jsonc: jsonc}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(path); err == nil {
			return doc, mcpError("MCP_CONFIG_INVALID")
		}
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	doc.raw, err = io.ReadAll(io.LimitReader(file, maxMcpDocument+1))
	if err != nil || len(doc.raw) > maxMcpDocument {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	if len(bytes.TrimSpace(doc.raw)) == 0 {
		// Antigravity creates its file without content.
		doc.raw = []byte("{}")
	}
	data := doc.raw
	if jsonc {
		data = maskMcpJSONC(data)
	}
	var fields mcpEntries
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	if fields[key] != nil && (json.Unmarshal(fields[key], &doc.entries) != nil || doc.entries == nil) {
		return doc, mcpError("MCP_CONFIG_INVALID")
	}
	switch key {
	case "mcp":
		doc.entries, doc.native = openCodeServerEntries(doc.entries)
	case "provider":
		var native mcpEntries
		if fields["providers"] != nil && json.Unmarshal(fields["providers"], &native) != nil {
			return doc, mcpError("MCP_CONFIG_INVALID")
		}
		doc.native = map[string]bool{}
		for name, entry := range native {
			doc.entries[name], doc.native[name] = entry, true
		}
	}
	return doc, nil
}

func (d mcpDocument) write(name string, next json.RawMessage) error {
	return d.writeAll(mcpEdit{name, next})
}

// mcpEdit sets one entry of a document; a nil value removes it.
type mcpEdit struct {
	name  string
	value json.RawMessage
}

// writeAll applies edits in order and saves the result in one write, so a
// conflict leaves the file as it was read.
func (d mcpDocument) writeAll(edits ...mcpEdit) error {
	if d.toml {
		return d.writeTOML(edits)
	}
	var data []byte
	var err error
	if d.antigravity {
		edits = slices.Clone(edits)
		for i := range edits {
			edits[i].value = writeAntigravityServer(edits[i].value)
		}
	}
	if d.raw == nil {
		entries := mcpEntries{}
		for _, edit := range edits {
			if edit.value == nil {
				delete(entries, edit.name)
			} else {
				entries[edit.name] = edit.value
			}
		}
		if len(entries) == 0 {
			return nil
		}
		data, err = json.MarshalIndent(map[string]any{d.key: entries}, "", "  ")
		data = append(data, '\n')
	} else {
		data = d.raw
		for _, edit := range edits {
			if data, err = d.patch(data, edit.name, edit.value); err != nil {
				break
			}
		}
	}
	if err != nil {
		return err
	}
	if bytes.Equal(d.raw, data) {
		return nil
	}
	path := d.path
	if d.raw != nil {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return mcpError("MCP_EDIT_CONFLICT")
		}
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".hearth-mcp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if info, statErr := os.Stat(path); statErr == nil {
		err = temp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	latest, err := readMcpDocument(d.path, d.key, d.jsonc)
	if err != nil || !bytes.Equal(latest.raw, d.raw) {
		return mcpError("MCP_EDIT_CONFLICT")
	}
	if d.raw == nil {
		if err := os.Link(temp.Name(), path); errors.Is(err, os.ErrExist) {
			return mcpError("MCP_EDIT_CONFLICT")
		} else {
			return err
		}
	}
	if resolved, err := filepath.EvalSymlinks(d.path); err != nil || resolved != path {
		return mcpError("MCP_EDIT_CONFLICT")
	}
	return os.Rename(temp.Name(), path)
}
