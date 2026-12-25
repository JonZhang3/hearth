package runtime

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/net/http/httpguts"
)

var mcpNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$`)
var mcpAliasInvalid = regexp.MustCompile(`[^A-Za-z0-9_-]`)
var mcpEnvPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func mcpError(code string) error { return &c.RuntimeError{Code: code, Message: code} }

func decodeMcpConfig(raw json.RawMessage, kind string) (c.McpConfig, error) {
	var config c.McpConfig
	var fields map[string]json.RawMessage
	bad := mcpError("MCP_FORM_INVALID")
	if json.Unmarshal(raw, &config) != nil || json.Unmarshal(raw, &fields) != nil {
		return config, bad
	}
	allowed := map[string]bool{"type": true}
	// Antigravity takes the values in its settings literally. A command gets the
	// whole environment of Antigravity, so it needs no names of variables.
	if !c.McpSupportsVariableNames(kind) && (config.EnvVars != nil && len(*config.EnvVars) > 0 || len(config.EnvHeads) > 0 || config.Bearer != "") {
		return config, mcpError("MCP_FIELDS_UNSUPPORTED")
	}
	switch config.Type {
	case "stdio":
		for _, key := range []string{"command", "args", "env", "envVars", "cwd"} {
			allowed[key] = true
		}
		config.Command = strings.TrimSpace(config.Command)
		config.Cwd = strings.TrimSpace(config.Cwd)
		if config.Command == "" || len(config.Command) > 4096 || len(config.Cwd) > 4096 || len(config.Args) > 128 {
			return config, bad
		}
		for _, arg := range config.Args {
			if len(arg) > 16384 || strings.ContainsRune(arg, 0) {
				return config, bad
			}
		}
		if strings.ContainsRune(config.Command, 0) || strings.ContainsRune(config.Cwd, 0) || fields["cwd"] != nil && config.Cwd == "" {
			return config, bad
		}
		if config.EnvVars != nil {
			seen := map[string]bool{}
			if len(*config.EnvVars) > 128 {
				return config, bad
			}
			for index, name := range *config.EnvVars {
				name = strings.TrimSpace(name)
				_, literal := config.Env[name]
				if !mcpEnvPattern.MatchString(name) || literal || seen[name] {
					return config, bad
				}
				(*config.EnvVars)[index], seen[name] = name, true
			}
			slices.Sort(*config.EnvVars)
		}
		for key, value := range config.Env {
			if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
				return config, bad
			}
		}
		if config.Cwd != "" && kind != "" && !c.McpSupportsWorkingDirectory(kind, nil) {
			return config, mcpError("MCP_FIELDS_UNSUPPORTED")
		}
		if config.Args == nil {
			config.Args = []string{}
		}
	case "http":
		for _, key := range []string{"url", "headers", "envHeaders", "bearerTokenEnvVar"} {
			allowed[key] = true
		}
		address, err := url.Parse(config.URL)
		if err != nil || address.Hostname() == "" || address.Scheme != "http" && address.Scheme != "https" {
			return config, bad
		}
		seen := map[string]bool{}
		if fields["bearerTokenEnvVar"] != nil {
			config.Bearer = strings.TrimSpace(config.Bearer)
			if !mcpEnvPattern.MatchString(config.Bearer) {
				return config, bad
			}
			if kind != "" {
				seen["authorization"] = true
			}
		}
		for _, refs := range []bool{false, true} {
			if kind == "" {
				clear(seen)
			}
			values := config.Headers
			if refs {
				values = config.EnvHeads
			}
			for name, value := range values {
				key := strings.ToLower(name)
				if !httpguts.ValidHeaderFieldName(name) || seen[key] || strings.ContainsAny(value, "\r\n\x00") {
					return config, bad
				}
				if refs {
					value = strings.TrimSpace(value)
					if !mcpEnvPattern.MatchString(value) {
						return config, bad
					}
					values[name] = value
				}
				seen[key] = true
			}
		}
	default:
		return config, bad
	}
	for key, value := range fields {
		if !allowed[key] || string(value) == "null" {
			return config, bad
		}
	}
	return config, nil
}

func nativeMcpVariableReference(name, kind string) string {
	if kind == "opencode" {
		return "{env:" + name + "}"
	}
	return "${" + name + "}"
}

func nativeMcpEntry(config c.McpConfig, kind string) map[string]any {
	entry := map[string]any{}
	if config.Type == "stdio" {
		env := config.Env
		if config.EnvVars != nil && len(*config.EnvVars) > 0 {
			if kind == "codex" {
				entry["env_vars"] = *config.EnvVars
			} else {
				env = make(map[string]string, len(config.Env)+len(*config.EnvVars))
				maps.Copy(env, config.Env)
				for _, name := range *config.EnvVars {
					env[name] = nativeMcpVariableReference(name, kind)
				}
			}
		}
		if kind == "opencode" {
			entry["type"] = "local"
			entry["command"] = append([]string{config.Command}, config.Args...)
			if len(env) > 0 {
				entry["environment"] = env
			}
			if config.Cwd != "" {
				entry["cwd"] = config.Cwd
			}
			return entry
		}
		if kind != "codex" {
			entry["type"] = "stdio"
		}
		entry["command"], entry["args"] = config.Command, config.Args
		if len(env) > 0 {
			entry["env"] = env
		}
		if config.Cwd != "" {
			entry["cwd"] = config.Cwd
		}
		return entry
	}
	entry["url"] = config.URL
	if kind == "codex" {
		if len(config.Headers) > 0 {
			entry["http_headers"] = config.Headers
		}
		if len(config.EnvHeads) > 0 {
			entry["env_http_headers"] = config.EnvHeads
		}
		if config.Bearer != "" {
			entry["bearer_token_env_var"] = config.Bearer
		}
		return entry
	}
	entry["type"] = "http"
	if kind == "opencode" {
		entry["type"] = "remote"
	}
	headers := map[string]string{}
	for name, value := range config.Headers {
		headers[name] = value
	}
	for name, value := range config.EnvHeads {
		headers[name] = nativeMcpVariableReference(value, kind)
	}
	if config.Bearer != "" {
		headers["Authorization"] = "Bearer " + nativeMcpVariableReference(config.Bearer, kind)
	}
	if len(headers) > 0 {
		entry["headers"] = headers
	}
	return entry
}

func mcpPortableEntry(raw json.RawMessage, kind string) (*c.McpConfig, string) {
	var entry map[string]json.RawMessage
	if json.Unmarshal(raw, &entry) != nil {
		return nil, "unknown"
	}
	var typ string
	_ = json.Unmarshal(entry["type"], &typ)
	if typ == "sse" {
		return nil, typ
	}
	fields := map[string]json.RawMessage{}
	var headers map[string]string
	if entry["url"] != nil {
		if typ != "" && typ != "http" && typ != "remote" && typ != "streamable-http" {
			return nil, "unknown"
		}
		typ = "http"
		fields["url"] = entry["url"]
		if kind == "codex" {
			for from, to := range map[string]string{"http_headers": "headers", "env_http_headers": "envHeaders", "bearer_token_env_var": "bearerTokenEnvVar"} {
				if entry[from] != nil {
					fields[to] = entry[from]
				}
			}
		} else if entry["headers"] != nil && json.Unmarshal(entry["headers"], &headers) != nil {
			return nil, typ
		}
	} else if entry["command"] != nil {
		if typ != "" && typ != "stdio" && typ != "local" {
			return nil, "unknown"
		}
		typ = "stdio"
		if kind == "opencode" {
			var command []string
			if json.Unmarshal(entry["command"], &command) != nil || len(command) == 0 {
				return nil, typ
			}
			fields["command"], _ = json.Marshal(command[0])
			fields["args"], _ = json.Marshal(command[1:])
			if entry["environment"] != nil {
				fields["env"] = entry["environment"]
			}
			if entry["cwd"] != nil {
				fields["cwd"] = entry["cwd"]
			}
		} else {
			for _, name := range []string{"command", "args", "env", "cwd"} {
				if entry[name] != nil {
					fields[name] = entry[name]
				}
			}
			if entry["env_vars"] != nil {
				fields["envVars"] = entry["env_vars"]
			}
		}
	} else {
		return nil, "unknown"
	}
	fields["type"], _ = json.Marshal(typ)
	data, _ := json.Marshal(fields)
	value, err := decodeMcpConfig(data, kind)
	if err != nil {
		return nil, typ
	}
	if typ == "stdio" && kind != "codex" {
		c.PromoteMcpEnvVars(&value, kind)
		if value.EnvVars != nil {
			slices.Sort(*value.EnvVars)
		}
	}
	c.PromoteMcpHeaders(&value, headers, kind)
	if len(headers) > 0 {
		portable, _ := json.Marshal(value)
		if value, err = decodeMcpConfig(portable, kind); err != nil {
			return nil, typ
		}
	}
	return &value, typ
}

func redactMcpURL(value string) string {
	address, err := url.Parse(value)
	if err != nil || address.Host == "" || address.Scheme != "http" && address.Scheme != "https" {
		return ""
	}
	address.User, address.RawQuery, address.ForceQuery, address.Fragment, address.RawFragment = nil, "", false, "", ""
	if address.Path == "" {
		address.Path = "/"
	}
	return address.String()
}
