package runtime

import (
	"bytes"
	"errors"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

type hearthNativeMcpServer struct {
	Type       string            `toml:"type"`
	Command    string            `toml:"command,omitempty"`
	Args       []string          `toml:"args,omitempty"`
	Cwd        string            `toml:"cwd,omitempty"`
	Env        map[string]string `toml:"env,omitempty"`
	EnvVars    []string          `toml:"env_vars,omitempty"`
	URL        string            `toml:"url,omitempty"`
	Bearer     string            `toml:"bearer_token_env_var,omitempty"`
	Headers    map[string]string `toml:"http_headers,omitempty"`
	EnvHeaders map[string]string `toml:"env_http_headers,omitempty"`
	Enabled    bool              `toml:"enabled"`
}

func hearthNativeEntry(config c.McpConfig, enabled bool) hearthNativeMcpServer {
	entry := hearthNativeMcpServer{
		Type: config.Type, Command: config.Command, Args: config.Args, Cwd: config.Cwd,
		Env: config.Env, URL: config.URL, Bearer: config.Bearer, Headers: config.Headers,
		EnvHeaders: config.EnvHeads, Enabled: enabled,
	}
	if config.EnvVars != nil {
		entry.EnvVars = *config.EnvVars
	}
	return entry
}

// updateNativeMcpCopy is called under the settings lock. Native transports keep
// using their own configurations, while Hearth retains the portable settings.
func (s *McpSettings) updateNativeMcpCopy(name, provider string, update func(map[string]any) any) error {
	const retryLimit = 3
	for attempt := 0; attempt < retryLimit; attempt++ {
		raw, err := hearthconfig.Read(s.configPath)
		if err != nil {
			return s.managedConfigError("cannot read the configuration file")
		}
		var root map[string]any
		if err := toml.Unmarshal(raw, &root); err != nil {
			return s.managedConfigError("invalid TOML")
		}
		keys := []string{"mcp", "native_servers", name, provider}
		table := root
		for _, key := range keys {
			value, exists := table[key]
			table, _ = value.(map[string]any)
			if exists && table == nil {
				return s.managedConfigError("mcp.native_servers entries must be tables")
			}
		}
		entry := update(table)
		if table == nil && entry == nil {
			return nil
		}
		data, err := hearthconfig.EditTable(raw, keys, entry)
		if err != nil || len(data) > maxMcpDocument || toml.Unmarshal(data, &root) != nil {
			return s.managedConfigError("cannot safely update the native MCP entry")
		}
		if bytes.Equal(raw, data) {
			return nil
		}
		if err = hearthconfig.Write(s.configPath, raw, data); !errors.Is(err, hearthconfig.ErrConflict) {
			return mcpConfigWriteError(err)
		}
	}
	return mcpError("MCP_EDIT_CONFLICT")
}
