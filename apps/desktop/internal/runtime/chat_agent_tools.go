package runtime

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type agentTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"parameters"`
	method      string
}

func agentTools() []agentTool {
	var tools []agentTool
	add := func(name, method, description string, fields ...string) {
		props := map[string]any{}
		for _, f := range fields {
			props[f] = map[string]any{"type": "string", "minLength": 1}
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(fields) > 0 {
			schema["required"] = fields
		}
		tools = append(tools, agentTool{name, description, schema, method})
	}
	add("create_agent", "create", "Create a managed child agent for a focused task. The child runs independently and reports completion back to this conversation, so do not poll it with list_agents or ask it to report.", "title", "prompt")
	add("send_agent_input", "prompt", "Queue additional instructions for a managed child agent. Its result is reported back to this conversation when it finishes.", "agent_id", "prompt")
	add("list_agents", "list", "List this conversation's agents and their status.")
	add("manage_agent", "action", "Cancel, detach or archive a managed child agent.", "agent_id", "action")
	return tools
}

// hearthAgentsServer names the MCP server of these tools where its name stays
// the same from launch to launch.
const hearthAgentsServer = "hearth_agents"

// errAgentToolFailed marks a tool error the model should read as the result.
var errAgentToolFailed = errors.New("agent tool failed")

// callAgentTool runs one agent tool for the parent Chat and returns its text
// output. The parent comes from the Chat that offered the tool, never from
// the Provider's arguments.
func (s *ChatService) callAgentTool(ctx context.Context, parent string, t agentTool, arguments json.RawMessage) (string, error) {
	if t.Name == "read_thread" {
		return s.readThreadTool(ctx, parent, arguments)
	}
	var fields struct {
		Title, Prompt, Action string
		AgentID               string `json:"agent_id"`
	}
	if err := json.Unmarshal(arguments, &fields); err != nil {
		return "", err
	}
	q, _ := json.Marshal(chatAgentRequest{ParentThreadID: parent, Title: fields.Title, Prompt: fields.Prompt, ThreadID: fields.AgentID, Action: fields.Action})
	result, err := s.handleAgent(ctx, c.Request{ID: uuid.NewString(), Method: "chat.agents." + t.method, Params: q})
	if err != nil {
		return err.Error(), errAgentToolFailed
	}
	data, err := json.Marshal(result)
	return string(data), err
}

func (launch mcpLaunch) browserServerName(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, source mcpNameSource) (string, error) {
	names := launch.nativeNames
	if names == nil {
		probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		native, err := source.read(probeCtx, cfg, cwd, env, args)
		if err != nil {
			return "", err
		}
		names = &native
	}
	return launch.freeBrowserName(*names), nil
}

func (launch mcpLaunch) freeBrowserName(names mcpNativeNames) string {
	return launch.freeServerName(c.HearthBrowserMCPServer, names)
}

// freeServerName is base, with a number if a server that the launch or the
// Provider's own settings name already has it.
func (launch mcpLaunch) freeServerName(base string, names mcpNativeNames) string {
	name := base
	for suffix := 2; ; suffix++ {
		if _, bound := launch.expected[name]; !bound && !names.taken(name) && (launch.nativeNames == nil || !launch.nativeNames.taken(name)) {
			return name
		}
		name = fmt.Sprintf("%s_%d", base, suffix)
	}
}

// Each listener belongs to one Chat execution. The provider cannot select the
// parent, worktree, account or permissions by supplying tool arguments.
func (s *ChatService) prepareAgentLaunch(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, thread c.ChatThread) (mcpLaunch, error) {
	return s.prepareNamedAgentLaunch(ctx, cfg, cwd, env, args, thread, nil)
}

func (s *ChatService) prepareNamedAgentLaunch(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, thread c.ChatThread, source mcpNameSource) (mcpLaunch, error) {
	parent, side := thread.ID, thread.IsSideChat()
	launch := mcpLaunch{arguments: args, cleanup: func() {}}
	var err error
	if side && cfg.Kind == "claude" {
		launch.arguments = nil // Only the isolated reader MCP server may be loaded.
	} else if cfg.Kind != "opencode" || cfg.ServerURL != nil {
		launch, err = s.mcp.prepareLaunchScoped(ctx, cfg, cwd, env, args, nil, mcpLaunchScope{threadID: thread.ID}, source)
		if err != nil {
			return launch, err
		}
		if err = s.skills.applyDisabled(ctx, cfg, cwd, env, &launch); err != nil {
			launch.cleanup()
			return launch, err
		}
	}
	if cfg.Kind == "opencode" {
		launch.openCodeAgent = &openCodeAgentBinding{}
	}
	launch.browserPolicy = s.browserPolicy(thread)
	browserName := c.HearthBrowserMCPServer
	if launch.browserPolicy == browserRoutingInstruction && (cfg.Kind == "codex" || cfg.Kind == "claude" || cfg.Kind == "antigravity") {
		browserName, err = launch.browserServerName(ctx, cfg, cwd, env, args, source)
		if err != nil {
			if ctx.Err() != nil {
				launch.cleanup()
				return launch, ctx.Err()
			}
			// Without the configured names, a fixed registration could replace a user server.
			log.Printf("Hearth Browser MCP name discovery failed for %s: %v", cfg.Kind, err)
			launch.browserPolicy = browserUnavailableInstruction
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		launch.cleanup()
		return launch, err
	}
	secret := uuid.NewString()
	url := "http://" + listener.Addr().String() + "/mcp"
	reader := threadReaderTool()
	if side && cfg.Kind == "claude" {
		reader.Description += " " + sideReadInstruction(*thread.ParentThreadID)
	} else if side && cfg.Kind == "codex" {
		reader.Description += " Parent threadId: " + *thread.ParentThreadID + "."
	}
	tools := []agentTool{reader}
	if !side && cfg.Kind != "codex" {
		tools = append(tools, agentTools()...)
	}

	browserURL := "http://" + listener.Addr().String() + "/browser"
	var browserTools []agentTool
	if launch.browserPolicy == browserRoutingInstruction {
		browserTools = browserAgentTools(s.browserHost != nil && !s.remoteBrowserTools)
		launch.browserSource.tools = make(map[string]bool, len(browserTools))
		for _, tool := range browserTools {
			launch.browserSource.tools[tool.Name] = true
		}
		if cfg.Kind == "opencode" {
			launch.openCodeBrowser = &openCodeAgentBinding{browserTools: launch.browserSource.tools}
		}
	}
	agentHandler := chatToolMCPHandler("hearth-agents", "", tools, launch.openCodeAgent, func(ctx context.Context, tool agentTool, args json.RawMessage) (*mcp.CallToolResult, error) {
		text, err := s.callAgentTool(ctx, parent, tool, args)
		if err != nil && !errors.Is(err, errAgentToolFailed) {
			return nil, err
		}
		return &mcp.CallToolResult{IsError: err != nil, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
	})
	var browserHandler http.Handler
	if len(browserTools) > 0 {
		browserHandler = chatToolMCPHandler(browserName, launch.browserPolicy, browserTools, launch.openCodeBrowser, func(ctx context.Context, tool agentTool, args json.RawMessage) (*mcp.CallToolResult, error) {
			return s.callChatBrowser(ctx, thread, tool.Name, args), nil
		})
	}
	h := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		switch {
		case r.URL.Path == "/mcp":
			agentHandler.ServeHTTP(w, r)
		case r.URL.Path == "/browser" && browserHandler != nil:
			browserHandler.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})}
	old := launch.cleanup
	var dir string
	launch.cleanup = func() {
		if err := h.Close(); err != nil {
			log.Printf("Close agent tool server: %v", err)
		}
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("Close agent tool listener: %v", err)
		}
		old()
		if dir != "" {
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("Remove agent tool directory: %v", err)
			}
		}
	}
	auth := map[string]string{"Authorization": "Bearer " + secret}
	name := "hearth_agents_" + uuid.NewString()[:8]
	switch cfg.Kind {
	case "codex":
		if launch.codexConfig == nil {
			launch.codexConfig = map[string]any{}
		}
		launch.codexConfig["mcp_servers."+name] = map[string]any{"enabled": true, "url": url, "http_headers": auth}
		if launch.expected == nil {
			launch.expected = map[string]mcpLaunchEndpoint{}
		}
		launch.expected[name] = mcpLaunchEndpoint{address: url, enabled: true, builtIn: true}
		if len(browserTools) > 0 {
			launch.codexConfig["mcp_servers."+browserName] = map[string]any{"enabled": true, "url": browserURL, "http_headers": auth}
			launch.expected[browserName] = mcpLaunchEndpoint{address: browserURL, enabled: true, builtIn: true, browserTools: launch.browserSource.tools}
			launch.browserSource.server = browserName
		}
	case "claude":
		// A resumed side chat remembers tool names across process launches.
		if side {
			name = "hearth_side_" + strings.ReplaceAll(parent, "-", "")
		}
		launch.agentServer = name
		servers := map[string]any{name: map[string]any{"type": "http", "url": url, "headers": auth}}
		if len(browserTools) > 0 {
			servers[browserName] = map[string]any{"type": "http", "url": browserURL, "headers": auth}
			launch.browserSource.server = browserName
		}
		launch.arguments = append(launch.arguments, "--mcp-config", mcpJSON(map[string]any{"mcpServers": servers}))
	case "opencode":
		binding := launch.openCodeAgent
		scope := strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceOID, []byte(parent)).String(), "-", "")
		binding.name = openCodeAgentPrefix + scope
		binding.config = map[string]any{"type": "remote", "url": url, "headers": auth, "oauth": false, "enabled": true}
		if browser := launch.openCodeBrowser; browser != nil {
			browser.name = openCodeBrowserPrefix + scope
			browser.config = map[string]any{"type": "remote", "url": browserURL, "headers": auth, "oauth": false, "enabled": true}
		}
	case "pi":
		dir, err = os.MkdirTemp("", "hearth-chat-agents-*")
		if err == nil {
			path := filepath.Join(dir, "agents.mjs")
			script := "const tools=" + mcpJSON(append(tools, browserTools...)) + ";const url=" + mcpJSON(url) + ";const browserURL=" + mcpJSON(browserURL) + ";const auth=" + mcpJSON(auth) + ";" + `
export default function(pi) {
 // The in-process extension's children share the parent CLI lifetime. Drain
 // them before Pi settles, and report transcript paths from its own registry.
 let service;
 const reported = new Map();
 function children(ctx) {
  const records = service?.listAgents() ?? [];
  for (const child of records) {
   const detail = JSON.stringify({agentId:child.id,file:child.outputFile,status:child.status});
   if (child.outputFile && reported.get(child.id) !== detail) {
    reported.set(child.id, detail);
    ctx.ui.notify("HEARTH_CHILD_SESSION " + detail, "info");
   }
  }
  return records;
 }
 pi.on("session_start", () => { service = globalThis[Symbol.for("@gotgenes/pi-subagents:service")]; });
 pi.on("tool_result", (event, ctx) => {
  if (service && event.details?.status === "background") ctx.ui.notify("HEARTH_CHILD_DRAIN", "info");
  children(ctx);
 });
 pi.on("agent_end", async (_event, ctx) => {
  // A child can ask its parent for input. Let queued follow-ups run.
  while (children(ctx).some(child => child.isBackground && ["queued","running"].includes(child.status)) && !ctx.hasPendingMessages()) {
   await new Promise(resolve => setTimeout(resolve, 250));
  }
 });
 for (const tool of tools) pi.registerTool({...tool, label:tool.name,
  async execute(id,args,signal) {
   const res=await fetch(tool.name.startsWith("browser_")?browserURL:url,{method:"POST",signal,headers:{...auth,"Content-Type":"application/json","Accept":"application/json, text/event-stream"},body:JSON.stringify({jsonrpc:"2.0",id,method:"tools/call",params:{name:tool.name,arguments:args}})});
   if (!res.ok) throw new Error("Agent request failed ("+res.status+")");
   const msg=await res.json(); if(msg.error)throw new Error(msg.error.message);
   if(msg.result.isError)throw new Error(msg.result.content[0].text);
   return {content:msg.result.content,details:{}};
  }});
}`
			err = os.WriteFile(path, []byte(script), 0600)
			launch.arguments = append(launch.arguments, "--extension", path)
		}
	case "antigravity":
		// A resumed session finds the tools of its earlier turns under the same name.
		taken, _ := antigravityServerNames(cfg, cwd, env)
		name = launch.freeServerName(hearthAgentsServer, mcpNativeNames{configured: taken})
		launch.acpServers, launch.acpOwn = append(launch.acpServers, acpServer(name, url, auth)), []string{name}
		if len(browserTools) > 0 {
			launch.acpServers, launch.acpOwn = append(launch.acpServers, acpServer(browserName, browserURL, auth)), append(launch.acpOwn, browserName)
			launch.browserSource.server = browserName
		}
	default:
		err = errors.New("Unsupported Chat Provider")
	}
	if err != nil {
		launch.cleanup()
		return launch, err
	}
	go func() {
		if err := h.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("Serve agent tools: %v", err)
		}
	}()
	return launch, nil
}

// Each route publishes only its own tools while using the Chat's existing dispatch authority.
func chatToolMCPHandler(name, instructions string, tools []agentTool, binding *openCodeAgentBinding, call func(context.Context, agentTool, json.RawMessage) (*mcp.CallToolResult, error)) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1"}, &mcp.ServerOptions{Instructions: instructions})
	for _, t := range tools {
		tool := &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.Schema}
		switch t.Name {
		case "browser_tabs":
			tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
		case "read_thread":
			closedWorld := false
			tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld}
		}
		server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if binding != nil {
				if err := binding.claim(ctx, t.Name, req.Params.Meta, req.Params.Arguments); err != nil {
					return nil, err
				}
			}
			return call(ctx, t, req.Params.Arguments)
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	if binding == nil {
		return handler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			binding.reached.Store(true)
		}
		handler.ServeHTTP(w, r)
	})
}
