package runtime

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *TerminalService) attachTerminalBrowser(launch *mcpLaunch, config c.ProviderInstanceConfig, env map[string]string, key terminalKey) error {
	if s.chats == nil || s.chats.browserHost == nil ||
		(config.Kind == "opencode" && (config.ServerURL != nil || slices.Contains(launch.arguments, "attach"))) {
		return nil
	}
	owner := "terminal:" + uuid.NewString()
	tools := browserAgentTools(false)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	secret := uuid.NewString()
	address := "http://" + listener.Addr().String() + "/mcp"
	auth := map[string]string{"Authorization": "Bearer " + secret}
	name := c.HearthBrowserMCPServer
	server := mcp.NewServer(&mcp.Implementation{Name: "hearth-browser", Version: "1"}, &mcp.ServerOptions{Instructions: terminalBrowserInstruction})
	lifetime, stop := context.WithCancel(context.Background())
	for _, tool := range tools {
		server.AddTool(&mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.Schema}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			// The browser opens in the view that shows the Terminal, which
			// may belong to another Worktree than the one it runs in.
			call, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			detach := context.AfterFunc(lifetime, cancel)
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
				if loadErr != nil || holder == nil || lifetime.Err() != nil {
					return c.BrowserAgentResult{Error: "The Terminal Agent is unavailable"}
				}
				return s.chats.browserHost(ctx, req)
			}, c.BrowserAgentRequest{Owner: owner, Tool: tool.Name, Arguments: request.Params.Arguments}), nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	httpServer := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(auth["Authorization"])) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		handler.ServeHTTP(w, r)
	})}
	var dir string
	old := launch.cleanup
	launch.cleanup = sync.OnceFunc(func() {
		stop()
		_ = httpServer.Close()
		_ = listener.Close()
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
		launch.codex = append(launch.codex, "mcp_servers."+name+"={url="+mcpJSON(address)+",http_headers={Authorization="+mcpJSON(auth["Authorization"])+"}}")
	case "claude":
		launch.arguments = append(launch.arguments, "--mcp-config", mcpJSON(map[string]any{"mcpServers": map[string]any{
			name: map[string]any{"type": "http", "url": address, "headers": auth},
		}}))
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
	default:
		return errors.New("Unsupported Terminal Provider")
	}
	go func() { _ = httpServer.Serve(listener) }()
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
