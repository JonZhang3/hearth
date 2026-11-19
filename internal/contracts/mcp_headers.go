package contracts

import (
	"regexp"
	"strings"
)

var mcpHeaderVariable = regexp.MustCompile(`^(?:\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\{env:([A-Za-z_][A-Za-z0-9_]*)\})$`)

// PromoteMcpHeaders preserves literal headers and promotes exact Provider environment references.
func PromoteMcpHeaders(config *McpConfig, headers map[string]string, kind string) {
	for name, value := range headers {
		bearer := strings.EqualFold(name, "Authorization") && strings.HasPrefix(value, "Bearer ")
		candidate := value
		if bearer {
			candidate = strings.TrimPrefix(value, "Bearer ")
		}
		match := mcpHeaderVariable.FindStringSubmatch(candidate)
		variable := ""
		if match != nil && kind != "codex" {
			switch kind {
			case "opencode":
				variable = match[2]
			case "":
				variable = match[1] + match[2]
			default:
				variable = match[1]
			}
		}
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
