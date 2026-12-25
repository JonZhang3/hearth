package contracts

import (
	"regexp"
	"strings"
)

var mcpVariableReference = regexp.MustCompile(`^(?:\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\{env:([A-Za-z_][A-Za-z0-9_]*)\})$`)

func mcpReferencedVariable(value, kind string) string {
	match := mcpVariableReference.FindStringSubmatch(value)
	if match == nil {
		return ""
	}
	switch kind {
	case "codex", "antigravity": // Neither reads references in its settings.
		return ""
	case "opencode":
		return match[2]
	case "":
		return match[1] + match[2]
	default:
		return match[1]
	}
}

// PromoteMcpEnvVars restores same-name references to the portable name list.
// Aliases and compound native expressions remain in Env.
func PromoteMcpEnvVars(config *McpConfig, kind string) {
	for name, value := range config.Env {
		if mcpReferencedVariable(value, kind) != name || name == "" {
			continue
		}
		if config.EnvVars == nil {
			config.EnvVars = &[]string{}
		}
		*config.EnvVars = append(*config.EnvVars, name)
		delete(config.Env, name)
	}
}

// PromoteMcpHeaders preserves literal headers and promotes exact Provider environment references.
func PromoteMcpHeaders(config *McpConfig, headers map[string]string, kind string) {
	for name, value := range headers {
		bearer := strings.EqualFold(name, "Authorization") && strings.HasPrefix(value, "Bearer ")
		candidate := value
		if bearer {
			candidate = strings.TrimPrefix(value, "Bearer ")
		}
		variable := mcpReferencedVariable(candidate, kind)
		switch {
		case variable != "" && bearer:
			config.Bearer = variable
		case variable != "":
			if config.EnvHeads == nil {
				config.EnvHeads = map[string]string{}
			}
			config.EnvHeads[name] = variable
		default:
			if config.Headers == nil {
				config.Headers = map[string]string{}
			}
			config.Headers[name] = value
		}
	}
}
