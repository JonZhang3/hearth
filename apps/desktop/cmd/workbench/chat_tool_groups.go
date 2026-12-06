package main

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type chatToolIdentity struct {
	integration chatToolIntegration
	name        string
	browserStep string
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
		if qualified, ok := strings.CutPrefix(name, "hearth_agents_"); ok {
			if id, tool, ok := strings.Cut(qualified, "_"); ok && id != "" && tool != "" {
				integration, name = "hearth_agents_"+id, tool
			}
		}
	}
	return chatToolIdentity{integration: chatToolIntegration{name: integration}, name: name}
}

func (tool chatToolIdentity) label(tr i18n.Translator) string {
	if tool.browserStep != "" {
		return tr.ChatBrowserToolStep(tool.browserStep)
	}
	return readableChatToolName(tool.name)
}

func chatBrowserToolStep(name string, item, payload map[string]any) string {
	var input map[string]any
	for _, value := range []any{item["arguments"], item["input"], payload["input"]} {
		switch argument := value.(type) {
		case map[string]any:
			input = argument
		case string:
			_ = json.Unmarshal([]byte(argument), &input)
		}
		if input != nil {
			break
		}
	}
	action := toolText(input["action"])
	switch name {
	case "browser_tabs":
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
		case "screenshot", "dialog":
			return format
		default:
			return "read"
		}
	case "browser_act":
		switch action {
		case "click", "type", "fill", "press", "scroll", "check", "uncheck", "select", "accept_dialog", "cancel_dialog", "fill_dialog":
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
	return readableChatToolName(name)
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
