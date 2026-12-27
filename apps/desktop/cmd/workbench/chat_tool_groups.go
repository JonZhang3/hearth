package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type chatToolIdentity struct {
	integration chatToolIntegration
	name        string
	browserStep string
	computerUse bool
	title       string
}

type chatToolIntegration struct {
	name    string
	browser bool
}

func chatToolIdentityFor(a c.ChatActivity) chatToolIdentity {
	item := chatToolPayload(a)
	if a.BrowserTool != "" {
		return chatToolIdentity{
			integration: chatToolIntegration{browser: true},
			name:        a.BrowserTool,
			browserStep: chatBrowserToolStep(a.BrowserTool, item, a.Payload),
		}
	}
	integration := toolText(item["server"], item["serverName"], item["namespace"], a.Payload["server"], a.Payload["namespace"])
	integration = strings.TrimPrefix(integration, "mcp__")
	name := toolText(item["tool"], item["toolName"], a.Payload["toolName"])
	switch item["type"] {
	case "tool", "mcpToolCall", "dynamicToolCall":
		name = toolText(name, item["name"], item["command"], a.Title)
	case "commandExecution":
		name = "Shell"
	}
	if qualified, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(qualified, "__"); ok && tool != "" {
			integration, name = toolText(integration, server), tool
		}
	}
	// OpenCode exposes the worktree-level server and tool names as one field.
	if integration == "" {
		if server, tool := splitPluginTool(name); tool != "" {
			integration, name = server, tool
		}
		if qualified, ok := strings.CutPrefix(name, "hearth_agents_"); ok {
			if id, tool, ok := strings.Cut(qualified, "_"); ok && id != "" && tool != "" {
				integration, name = "hearth_agents_"+id, tool
			}
		}
	}
	if name == "codemode" && integration == "" {
		integration = chatScriptServer(a.Payload)
	}
	if integration == "cua_repl" {
		// Computer-use steps belong to the surrounding work, not to an MCP group.
		var title string
		if name == "js" {
			args := chatToolArguments(item, a.Payload)
			title = strings.Join(strings.Fields(toolText(args["title"])), " ")
			if strings.EqualFold(title, name) {
				title = ""
			}
			if runes := []rune(title); len(runes) > 80 {
				title = strings.TrimRightFunc(string(runes[:79]), unicode.IsSpace) + "…"
			}
		}
		return chatToolIdentity{name: name, computerUse: true, title: title}
	}
	return chatToolIdentity{integration: chatToolIntegration{name: integration}, name: name}
}

// chatScriptServer is the MCP server from Hearth that a script of Pi's calls. It
// is empty if the script also uses another one.
func chatScriptServer(payload map[string]any) string {
	nested, _ := payload["nestedTools"].(map[string]any)
	var found string
	for _, value := range nested {
		call, _ := value.(map[string]any)
		server, _, _ := strings.Cut(strings.TrimPrefix(toolText(call["name"]), "mcp__"), "__")
		if chatServerLabel(server) == server || found != "" && found != server {
			return ""
		}
		found = server
	}
	return found
}

// chatAgentToolNames are the tools a Chat uses to run its Agents.
var chatAgentToolNames = []string{"create_agent", "send_agent_input", "list_agents", "manage_agent"}

// chatAgentToolCall reports a call to the Agent tools that succeeded or is
// still running. The Agent rows show what it did; a failure keeps its row,
// since no Agent row records it.
func chatAgentToolCall(a *c.ChatActivity) bool {
	if a.Kind != "tool" || a.Status == "failed" {
		return false
	}
	tool := chatToolIdentityFor(*a)
	if !slices.Contains(chatAgentToolNames, tool.name) {
		return false
	}
	integration := tool.integration.name
	return strings.HasPrefix(integration, "hearth_agents") || strings.HasPrefix(integration, "hearth-agents")
}

func (tool chatToolIdentity) label(tr i18n.Translator) string {
	if tool.browserStep != "" {
		return tr.ChatBrowserToolStep(tool.browserStep)
	}
	if tool.computerUse {
		if tool.name == "js_reset" {
			return tr.ChatResponseResetComputerUse()
		}
		return toolText(tool.title, tr.ChatResponseComputerUse())
	}
	return readableChatToolName(strings.TrimPrefix(tool.name, managedServerPrefix))
}

func chatToolArguments(item, payload map[string]any) map[string]any {
	for _, value := range []any{item["arguments"], item["input"], payload["arguments"], payload["input"]} {
		switch argument := value.(type) {
		case map[string]any:
			if argument != nil {
				return argument
			}
		case string:
			var input map[string]any
			if json.Unmarshal([]byte(argument), &input) == nil && input != nil {
				return input
			}
		}
	}
	return nil
}

func chatBrowserToolStep(name string, item, payload map[string]any) string {
	input := chatToolArguments(item, payload)
	action := toolText(input["action"])
	switch name {
	case "browser_tabs":
		if action == "close" {
			return "close"
		}
		return "tabs"
	case "browser_open":
		switch action {
		case "new", "back", "forward", "reload":
			return action
		default:
			return "navigate"
		}
	case "browser_observe":
		switch format := toolText(input["format"]); format {
		case "screenshot", "dialog", "text":
			return format
		default:
			return "read"
		}
	case "browser_act":
		switch action {
		case "click", "hover", "type", "fill", "press", "scroll", "check", "uncheck", "select", "accept_dialog", "cancel_dialog", "fill_dialog":
			return action
		default:
			return "interact"
		}
	case "browser_inspect":
		switch action {
		case "set_viewport":
			return "viewport"
		case "reset_viewport":
			return "reset_viewport"
		default:
			return "inspect"
		}
	case "browser_files":
		switch action {
		case "upload", "download":
			return action
		default:
			return "files"
		}
	default:
		return ""
	}
}

func chatIntegrationLabel(name string) string {
	if strings.HasPrefix(name, "hearth_agents_") {
		return "Hearth Agents"
	}
	if label := chatServerLabel(name); label != name {
		return label
	}
	return readableChatToolName(name)
}

const (
	// pluginServerPrefix and the plugin's ID begin the name that agents know a
	// plugin's MCP server by. It keeps the server apart from the user's own.
	pluginServerPrefix = "hearth_"
	// managedServerPrefix does the same for the servers of the MCP settings.
	managedServerPrefix = "hearth_managed_"
)

var (
	// managedServerHash ends the name of such a server if the user's name for it
	// has characters that agents do not allow.
	managedServerHash = regexp.MustCompile(`_[0-9a-f]{8}$`)
	// servedName is a name that starts with Hearth's prefix, within a text.
	servedName = regexp.MustCompile(`\b(?:mcp__)?hearth_[A-Za-z0-9_-]+`)
)

// chatServerLabel is what the user knows an MCP server by. name is the one the
// agent uses, and stays for a server that is not from Hearth.
func chatServerLabel(name string) string {
	if managed, ok := strings.CutPrefix(name, managedServerPrefix); ok && managed != "" {
		return managedServerHash.ReplaceAllString(managed, "")
	}
	for _, service := range plugins.Services() {
		account, ok := strings.CutPrefix(name, pluginServerPrefix+service.ID)
		if ok && account == "" {
			return service.Name
		}
		if ok && account[0] == '_' {
			return service.Name + " (" + strings.ReplaceAll(account[1:], "_", " ") + ")"
		}
	}
	return name
}

// splitPluginTool splits the name of a plugin's tool where an agent joins it to
// the server's with a single "_". An account in it stays with the tool.
func splitPluginTool(name string) (server, tool string) {
	for _, service := range plugins.Services() {
		server := pluginServerPrefix + service.ID
		if tool, ok := strings.CutPrefix(name, server+"_"); ok {
			return server, tool
		}
	}
	return "", ""
}

// chatNamedToolLabel names the tool on the first line of a text, as in
// "GitHub: get_me". Everything else, such as a command, stays as it is.
func chatNamedToolLabel(details string) string {
	name, rest, _ := strings.Cut(details, "\n")
	if servedName.FindString(name) != name || name == "" {
		return details
	}
	server, tool, ok := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
	if !ok {
		server, tool = splitPluginTool(name)
	}
	label := chatServerLabel(server)
	if tool == "" || label == server {
		return details
	}
	return strings.TrimSpace(label + ": " + tool + "\n" + rest)
}

// chatApprovalRequestLabel names the server that an agent's question is about.
func chatApprovalRequestLabel(request string) string {
	name := servedName.FindString(request)
	return strings.Replace(request, name, chatServerLabel(name), 1)
}

func readableChatToolName(name string) string {
	var separated strings.Builder
	var previous rune
	for _, current := range name {
		if unicode.IsLower(previous) && unicode.IsUpper(current) {
			separated.WriteByte(' ')
		}
		separated.WriteRune(current)
		previous = current
	}
	words := strings.FieldsFunc(separated.String(), func(r rune) bool { return r == '_' || r == '-' || unicode.IsSpace(r) })
	if len(words) == 0 {
		return name
	}
	first := []rune(words[0])
	first[0] = unicode.ToUpper(first[0])
	words[0] = string(first)
	return strings.Join(words, " ")
}
