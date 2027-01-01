package runtime

import (
	"runtime"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// terminalLaunchAdditions lists, in launch order, what launchProviderTerminal
// adds to a Provider's own launch, so Settings can preview the whole command.
// Change it with the step it names: McpSettings.prepareLaunch (mcp),
// SkillCatalog.applyDisabled (skills), attachTerminalBrowser (browser),
// attachLaunch (status), registerPane (session).
func terminalLaunchAdditions(kind string, openCode2 bool) []c.TerminalLaunchAddition {
	add := func(purpose, placement, text string, optional bool) c.TerminalLaunchAddition {
		return c.TerminalLaunchAddition{Purpose: purpose, Placement: placement, Text: text, Optional: optional}
	}
	additions := []c.TerminalLaunchAddition{
		add("session", "env", terminalTabVariable+"=…", false),
		add("session", "env", hookPrefix+"ENDPOINT=…", false),
		add("session", "env", hookPrefix+"TOKEN=…", false),
		add("session", "env", hookPrefix+"SPOOL_DIR=…", false),
	}
	browser := c.HearthBrowserMCPServer
	switch kind {
	case "codex":
		additions = append(additions,
			add("mcp", "arg", "--config mcp_servers.<name>={enabled=…,url=…,bearer_token_env_var=…}", true),
			add("mcp", "env", "HEARTH_MCP_TOKEN_<n>=…", true),
			add("mcp", "arg", "--config apps.<id>.enabled=false", true),
			add("skills", "arg", "--config skills.config=[…]", true),
			add("browser", "arg", "--config mcp_servers."+browser+"={url=…,bearer_token_env_var=…}", false),
			add("browser", "env", "HEARTH_MCP_TOKEN_<n>=…", false))
		for _, event := range codexLaunchEvents {
			additions = append(additions, add("status", "arg", "--config hooks."+event[0]+"=[…]", false))
		}
		additions = append(additions, add("status", "arg", "--config hooks.state={…}", false))
	case "claude":
		additions = append(additions,
			add("mcp", "arg", "--mcp-config …", true),
			add("skills", "arg", "--plugin-dir …", true),
			add("browser", "arg", "--mcp-config …", false),
			// Skills and hooks join the user's own --settings, which Claude reads once.
			add("status", "arg", "--settings {…}", false))
	case "opencode":
		if openCode2 {
			additions = append(additions, add("standalone", "prefix", "--standalone", false))
		}
		additions = append(additions, add("config", "env", "OPENCODE_CONFIG_CONTENT={…}", false))
	case "pi":
		additions = append(additions,
			add("mcp", "arg", "--extension … --no-mcp", true),
			add("skills", "arg", "--extension …", true),
			add("skills", "arg", "--skill …", true),
			add("browser", "arg", "--extension …", false),
			add("status", "arg", "--extension …", false))
	case "antigravity":
		additions = append(additions,
			// Only version 1.6.0 and later have a shared server to stay away from.
			add("standalone", "prefix", "--no-server", true),
			add("skills", "arg", "--add-dir …", true),
			add("browser", "env", browserBridgeAddress+"=…", false),
			add("browser", "env", browserBridgeToken+"=…", false),
			add("status", "arg", "--add-dir …", false),
			add("status", "env", "AGY_CLI_OSC7501=on", false))
	case "grok":
		additions = append(additions,
			add("skills", "arg", "--rules …", true),
			// Its unified build takes no MCP servers for one launch.
			add("browser", "arg", "--plugin-dir …", true),
			add("status", "arg", "--session-id …", false))
		if runtime.GOOS == "windows" {
			additions = append(additions, add("status", "env", "REX_BLOCK=hearth", false))
		}
	default:
		return nil
	}
	return additions
}
