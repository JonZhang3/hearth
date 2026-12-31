package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// BrowserBridgeMode is the private subprocess entry through which an Antigravity
// Terminal reaches Hearth's browser. Alone it is an MCP server on standard input
// and output; followed by a tool and its arguments it calls that tool once.
const BrowserBridgeMode = "--browser"

// These variables of a Terminal tell the bridge where its browser is. They are
// missing where the bridge runs outside Hearth, as Antigravity remembers it for
// a conversation that began in one of Hearth's Terminals.
const (
	browserBridgeAddress = "HEARTH_BROWSER_ADDRESS"
	browserBridgeToken   = "HEARTH_BROWSER_TOKEN"
)

// antigravityBrowserServer names the bridge in Antigravity's Terminals. A Chat
// may open the same conversation, so its own server has another name.
const antigravityBrowserServer = "hearth_terminal_browser"

// RunBrowserBridge serves the browser tools over MCP, or calls the one that args
// name and prints its result.
func RunBrowserBridge(args []string) error {
	ctx := context.Background()
	if len(args) > 0 {
		text, err := runBrowserCommand(ctx, args[0], args[1:])
		if err == nil {
			fmt.Println(text)
		}
		return err
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "hearth-browser", Version: "1"}, &mcp.ServerOptions{
		// Outside Hearth it has no tools. Ending instead would show as an error.
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	if os.Getenv(browserBridgeAddress) != "" {
		for _, tool := range browserAgentTools(false) {
			definition := &mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.Schema}
			if hearthToolReads(tool.Name) {
				definition.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
			}
			server.AddTool(definition, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				result, err := callTerminalBrowser(ctx, tool.Name, request.Params.Arguments)
				if err != nil {
					return browserToolError(err.Error()), nil
				}
				return result, nil
			})
		}
	}
	return server.Run(ctx, &mcp.StdioTransport{})
}

// callTerminalBrowser calls a browser tool of the Terminal this process runs in.
func callTerminalBrowser(ctx context.Context, tool string, arguments any) (*mcp.CallToolResult, error) {
	address, token := os.Getenv(browserBridgeAddress), os.Getenv(browserBridgeToken)
	if address == "" || token == "" {
		return nil, errors.New("Hearth's browser is only available in a terminal of the Hearth app")
	}
	// The user's proxy must not see the page or the token.
	base := &http.Transport{}
	defer base.CloseIdleConnections()
	client := &http.Client{Transport: roundTripper(func(request *http.Request) (*http.Response, error) {
		request = request.Clone(request.Context())
		request.Header.Set("Authorization", "Bearer "+token)
		return base.RoundTrip(request)
	})}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "hearth", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: address, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, fmt.Errorf("Hearth's browser does not answer: %w", err)
	}
	defer func() { _ = session.Close() }()
	return session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
}

// runBrowserCommand calls a tool with arguments written as name=value and returns
// the text of its result.
func runBrowserCommand(ctx context.Context, name string, words []string) (string, error) {
	tools := browserAgentTools(false)
	index := slices.IndexFunc(tools, func(tool agentTool) bool { return tool.Name == name })
	if index < 0 {
		return "", fmt.Errorf("Unknown browser tool %q", name)
	}
	arguments, err := browserCommandArguments(tools[index], words)
	if err != nil {
		return "", err
	}
	result, err := callTerminalBrowser(ctx, name, arguments)
	if err != nil {
		return "", err
	}
	var text []string
	for _, content := range result.Content {
		if part, ok := content.(*mcp.TextContent); ok {
			text = append(text, part.Text)
		} else {
			text = append(text, "A command cannot return this image. Use format=snapshot or format=text, or the browser tools once you have them.")
		}
	}
	if result.IsError {
		return "", errors.New(strings.Join(text, "\n"))
	}
	return strings.Join(text, "\n"), nil
}

// browserCommandArguments reads words such as url=https://example.com. A shell may
// drop the quotes of JSON, so only the values that are no text are JSON.
func browserCommandArguments(tool agentTool, words []string) (map[string]any, error) {
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(mcpJSON(tool.Schema)), &schema); err != nil {
		return nil, err
	}
	arguments := map[string]any{}
	for _, word := range words {
		name, value, _ := strings.Cut(word, "=")
		property, known := schema.Properties[name]
		switch {
		case !known || !strings.Contains(word, "="):
			return nil, fmt.Errorf("%s does not take %q. Write its parameters as name=value", tool.Name, word)
		case property.Type == "string":
			arguments[name] = value
		case !json.Valid([]byte(value)):
			return nil, fmt.Errorf("%s of %s must be JSON (%s)", name, tool.Name, property.Type)
		default:
			arguments[name] = json.RawMessage(value)
		}
	}
	return arguments, nil
}

// browserBridgeCommand is how the shell of an agent starts the bridge.
func browserBridgeCommand(executable string) string {
	if runtime.GOOS == "windows" {
		// Antigravity runs commands in PowerShell.
		return "& '" + strings.ReplaceAll(executable, "'", "''") + "' " + BrowserBridgeMode
	}
	return posixQuote(executable) + " " + BrowserBridgeMode
}

// antigravityBrowserFiles are the settings that bring Hearth's browser to
// Antigravity's Terminals, by their path in the .agents folder that holds them.
//
// Its TUI starts the MCP servers of a folder with the first message and leaves
// their tools out of that whole turn, so for that turn the model gets a command.
func antigravityBrowserFiles(folder, executable string) map[string]string {
	eager := map[string]any{} // Without it the model must first read the definition of a tool.
	var guide strings.Builder
	command := browserBridgeCommand(executable)
	guide.WriteString("# Hearth Browser commands\n\nEach command calls one tool of Hearth Browser and prints its result:\n\n" +
		"    " + command + " browser_tabs\n    " + command + " browser_open action=new url=https://example.com\n\n" +
		"Write each parameter as name=value. Quote a value with spaces or characters that the shell reads. Objects, numbers and booleans are JSON.\n\n" +
		// Seen on macOS, where the sandbox does not let the command start.
		"The commands connect to the Hearth app on this computer, which a sandbox prevents. If your commands run in one, run these outside of it, with the user's approval where it is required.\n")
	for _, tool := range browserAgentTools(false) {
		eager[tool.Name] = map[string]bool{"eager": true}
		guide.WriteString("\n## " + tool.Name + "\n\n" + tool.Description + "\n\n    " + mcpJSON(tool.Schema) + "\n")
	}
	const guideFile = "hearth-browser.md"
	return map[string]string{
		guideFile: guide.String(),
		antigravityServersFile: mcpJSON(map[string]any{"mcpServers": map[string]any{
			antigravityBrowserServer: map[string]any{"command": executable, "args": []string{BrowserBridgeMode}, "tools": eager},
		}}),
		"rules/hearth-browser.md": "---\ntrigger: always_on\n---\n" +
			"This applies only in a terminal of the Hearth app, where the environment variable " + browserBridgeAddress + " is set. " +
			"The MCP server " + antigravityBrowserServer + " has browser tools. " + browserToolsInstruction + "\n\n" +
			"You do not have these tools yet while you answer the first message after the terminal started. If you need the browser then, do not ask the user to wait: read " + filepath.Join(folder, ".agents", guideFile) + " and run the commands it describes. Use the tools as soon as you have them.\n",
	}
}
