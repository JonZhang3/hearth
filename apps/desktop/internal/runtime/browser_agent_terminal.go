package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
)

// terminalBrowserName picks a name none of the user's own servers take, since
// registering theirs again would replace it for the session.
func (launch mcpLaunch) terminalBrowserName(ctx context.Context, config c.ProviderInstanceConfig, cwd, home string, env map[string]string) string {
	names, err := terminalServerNames(ctx, config, cwd, home, env, launch.arguments)
	if err != nil {
		log.Printf("Hearth Browser MCP name discovery failed for a %s Terminal: %v", config.Kind, err)
		return c.HearthBrowserMCPServer + "_" + uuid.NewString()[:8]
	}
	return launch.freeBrowserName(names)
}

// terminalServerNames reads the Provider's settings files. Its CLI can list
// the servers too, but takes seconds that every Terminal would wait for. Only
// Grok's answers at once.
func terminalServerNames(ctx context.Context, config c.ProviderInstanceConfig, cwd, home string, env map[string]string, args []string) (mcpNativeNames, error) {
	switch config.Kind {
	case "grok":
		servers, err := grokServers(ctx, config, cwd, env)
		return mcpNativeNames{configured: servers}, err
	case "claude":
		servers, err := readMcpClaudeServers(cwd, env, args)
		return mcpNativeNames{configured: servers}, err
	case "opencode":
		return mcpNativeNames{configured: openCode2Servers(home, cwd, env)}, nil
	case "codex":
		root := codexHome(env, home)
		names := mcpNativeNames{configured: mcpEntries{}, plugins: codexPluginServers(root)}
		files := []string{"/etc/codex/config.toml", filepath.Join(root, "config.toml")}
		for dir := cwd; ; dir = filepath.Dir(dir) {
			files = append(files, filepath.Join(dir, ".codex", "config.toml"))
			if filepath.Dir(dir) == dir {
				break
			}
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return names, err
			}
			var settings struct {
				Servers map[string]any `toml:"mcp_servers"`
			}
			if err := toml.Unmarshal(raw, &settings); err != nil {
				return names, errors.New("Invalid Codex settings")
			}
			for name := range settings.Servers {
				names.configured[name] = json.RawMessage("{}")
			}
		}
		return names, nil
	}
	return mcpNativeNames{}, nil
}

func (s *TerminalService) attachTerminalBrowser(ctx context.Context, launch *mcpLaunch, config c.ProviderInstanceConfig, cwd, home string, env map[string]string, key terminalKey) error {
	if s.chats == nil || s.chats.browserHost == nil || (config.Kind == "antigravity" && antigravityElsewhere(launch.arguments)) || (config.Kind == "grok" && !launch.grokPlugins) ||
		(config.Kind == "opencode" && (config.ServerURL != nil || slices.Contains(launch.arguments, "attach"))) {
		return nil
	}
	owner := "terminal:" + uuid.NewString()
	tools := browserAgentTools(false)
	session, err := s.chats.toolServer.open()
	if err != nil {
		return err
	}
	address, auth := session.address("browser"), session.headers()
	name := launch.terminalBrowserName(ctx, config, cwd, home, env)
	server := mcp.NewServer(&mcp.Implementation{Name: "hearth-browser", Version: "1"}, &mcp.ServerOptions{Instructions: terminalBrowserInstruction})
	for _, tool := range tools {
		server.AddTool(&mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.Schema}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			// The browser opens in the view that shows the Terminal, which
			// may belong to another Worktree than the one it runs in.
			call, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			call, detach := session.callContext(call)
			defer detach()
			return dispatchBrowserTool(call, func(ctx context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
				// Resolve the view after dispatch names the internal tool, so
				// browser_tabs lists the user's tabs in that view.
				s.chats.sessions.mu.Lock()
				holder, _, loadErr := s.chats.sessions.terminalViewLocked(key.tab, "")
				if holder != nil {
					req.WorktreeID = holder.WorktreeID
					localBrowserRequest(holder, &req)
				}
				s.chats.sessions.mu.Unlock()
				if loadErr != nil || holder == nil || session.ctx.Err() != nil {
					return c.BrowserAgentResult{Error: "The Terminal Agent is unavailable"}
				}
				return s.chats.browserHost(ctx, req)
			}, c.BrowserAgentRequest{Owner: owner, Tool: tool.Name, Arguments: request.Params.Arguments}), nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	session.serve("browser", http.MaxBytesHandler(handler, 128<<10))
	var dir string
	old := launch.cleanup
	launch.cleanup = sync.OnceFunc(func() {
		session.close()
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
		old()
		// Release the desktop binding even when no turn is currently calling it.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.chats.browserHost(ctx, c.BrowserAgentRequest{Owner: owner, Tool: "release"})
	})
	switch config.Kind {
	case "codex":
		launch.codex = append(launch.codex, "mcp_servers."+name+"={url="+mcpJSON(address)+",bearer_token_env_var="+mcpJSON(launch.codexSecret(session.secret))+"}")
	case "claude":
		if err := launch.addClaudeServers(s.storage.agentLaunchDirectory(), map[string]any{
			name: map[string]any{"type": "http", "url": address, "headers": auth},
		}); err != nil {
			return err
		}
	case "opencode":
		server := map[string]any{"type": "remote", "url": address, "headers": auth, "oauth": false, "enabled": true}
		if launch.openCode2 {
			server["codemode"] = false
		}
		inline, err := patchMcpDocument(openCodeInlineConfig(env), true, "mcp", name, json.RawMessage(mcpJSON(server)))
		if err != nil {
			return errors.New("Invalid OpenCode inline configuration")
		}
		env["OPENCODE_CONFIG_CONTENT"] = string(inline)
	case "pi":
		dir, err = os.MkdirTemp("", "hearth-terminal-browser-*")
		if err != nil {
			return err
		}
		path := filepath.Join(dir, "browser.mjs")
		if err := os.WriteFile(path, []byte(browserPiExtension(tools, address, auth)), 0600); err != nil {
			return err
		}
		launch.arguments = append(launch.arguments, "--extension", path)
	case "antigravity":
		// The folder that attachLaunch adds starts the bridge, which reads these.
		env[browserBridgeAddress], env[browserBridgeToken] = address, session.secret
	case "grok":
		launch.acpServers = append(launch.acpServers, acpServer(name, address, auth))
	default:
		return errors.New("Unsupported Terminal Provider")
	}
	return nil
}

func browserPiExtension(tools []agentTool, address string, auth map[string]string) string {
	return "const tools=" + mcpJSON(tools) + ";const url=" + mcpJSON(address) + ";const auth=" + mcpJSON(auth) + ";" + `
export default function(pi) {
 for (const tool of tools) pi.registerTool({...tool, label:tool.name,
  async execute(id,args,signal) {
   const res=await fetch(url,{method:"POST",signal,headers:{...auth,"Content-Type":"application/json","Accept":"application/json, text/event-stream"},body:JSON.stringify({jsonrpc:"2.0",id,method:"tools/call",params:{name:tool.name,arguments:args}})});
   if (!res.ok) throw new Error("Browser request failed ("+res.status+")");
   const msg=await res.json();
   if(msg.error)throw new Error(msg.error.message);
   if(msg.result.isError)throw new Error(msg.result.content[0].text);
   return {content:msg.result.content,details:{}};
  }});
}`
}
