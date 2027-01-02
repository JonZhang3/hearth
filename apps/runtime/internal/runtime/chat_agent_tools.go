package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	// Each field is a required text. optional describes the ones that aren't.
	add := func(name, method, description string, optional map[string]string, fields ...string) {
		props := map[string]any{}
		for _, f := range fields {
			props[f] = map[string]any{"type": "string", "minLength": 1}
		}
		for f, about := range optional {
			props[f] = map[string]any{"type": "string", "description": about}
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(fields) > 0 {
			schema["required"] = fields
		}
		tools = append(tools, agentTool{name, description, schema, method})
	}
	add("create_agent", "create", "Create a managed child agent for a focused task. First think of the agents that already work for this conversation: would what one of them learned there help with this task? If so, send it the task with send_agent_input instead, such as a change to its work, a question about it or the next step. Create a new one for an unrelated task, for work to do at the same time, or for a fresh look that earlier conclusions should not influence. You judge this, also when the user names a role or an agent; what the user says about it comes first. The child runs independently and its result comes to you in a message by itself after you end your reply. The task is then the child's: do not work on it yourself too, not even to check it meanwhile, unless the user asked for both. Go on only with work you did not hand over. If there is none, say briefly who has the task and end your reply: do not wait for the child, poll it with list_agents, read it with read_thread or ask it to report. It has not followed this conversation. Hearth adds what the user wrote, with the images and files of the current request, and the child can read this chat when it needs more. So write in the prompt what those do not tell: the goal, what the user decided that matters for the task, in the user's words, what you found out or tried already, the text the task is about if it is not in a file, such as what another agent reported, which files matter, and what to report back. By default it is the same agent and model as you. Pass agent and model, or the profile of a role the user set up, to give the task to another, when the user asks for one or their settings name it for this work. Children share your worktree unless you pass workspace.", map[string]string{
		"agent":   "ID of the agent, such as codex or claude. Defaults to the agent of this conversation, or the one that offers model.",
		"model":   "ID of the model. Defaults to the agent's own default.",
		"profile": "Name of a role from the user's settings, such as the user or the settings give it. The role brings its own agent, model and way of working, so don't pass agent, model or effort with it.",
		"effort":  "Reasoning effort, one of those list_agent_models names for the model.",
		"workspace": "Pass worktree to give the child a new branch and Git worktree of its own, made from your current commit without uncommitted changes. " +
			"Use it when children change files at the same time or try different versions. Tell the child to commit its work. Its result names the branch: you review and merge it.",
	}, "title", "prompt")
	add("list_agent_models", "models", "List the agents and models create_agent can use, and what the user finds them suited for, with the user's roles. Not needed when the user or their settings already named the model.", map[string]string{"query": "Only models whose ID or name contains this."})
	add("send_agent_input", "prompt", "Send a managed child agent a correction or another task. One at work gets it at once, in the middle of its work; one that is done starts again. Send it whatever changes the task, such as what the user decided since: the child does not notice that by itself. Hearth adds what the user wrote since your last message to it. Its result is reported back to this conversation when it finishes.", nil, "agent_id", "prompt")
	add("list_agents", "list", "List this conversation's agents, their models and status. An agent that is waiting needs an answer or approval from the user, who sees the request in this conversation.", nil)
	add("manage_agent", "action", "Cancel, detach or archive a managed child agent. Archiving also removes the worktree and branch made for it once nothing in them is unmerged or uncommitted.", nil, "agent_id", "action")
	add(prepareRepositoryTool, "repository", "Give another repository of the user's project a Git worktree of its own in this chat, before you first change anything in it. The new worktree takes the place of that folder, at the same path. One that has its worktree already stays as it is.", nil, "path")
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
		Title, Prompt, Action, Agent, Model, Effort, Profile, Workspace, Query, Path string
		AgentID                                                                      string `json:"agent_id"`
	}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &fields); err != nil {
			return "", err
		}
	}
	var result any
	var err error
	switch t.method {
	case "create":
		result, err = s.requestAgent(ctx, parent, agentChoice{fields.Agent, fields.Model, fields.Effort, fields.Profile}, fields.Title, fields.Prompt, fields.Workspace)
	case "repository":
		result, err = s.prepareRepository(ctx, parent, fields.Path)
	case "models":
		result, err = s.listAgentModels(parent, fields.Query)
	default:
		result, err = s.manageAgent(ctx, parent, t.method, fields.AgentID, fields.Prompt, fields.Action)
	}
	if err != nil {
		return err.Error(), errAgentToolFailed
	}
	data, err := json.Marshal(result)
	return string(data), err
}

// manageAgent lists a Chat's children for its agent, or has one of them, which the agent
// names by its short ID, do something.
func (s *ChatService) manageAgent(ctx context.Context, parent, method, id, prompt, action string) (any, error) {
	if method != "list" {
		s.storage.mu.Lock()
		agents, err := s.storage.chatAgentsLocked(parent)
		s.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(agents, func(a c.ChatAgent) bool { return a.Kind == "managed" && namesAgent(id, a.ID) })
		if index < 0 {
			return nil, fmt.Errorf("No agent of this conversation has the ID %q.%s", id, knownAgents(agents))
		}
		id = agents[index].ID
	}
	params, err := json.Marshal(chatAgentRequest{ParentThreadID: parent, Prompt: prompt, ThreadID: id, Action: action})
	if err != nil {
		return nil, err
	}
	result, err := s.handleAgent(ctx, c.Request{ID: uuid.NewString(), Method: "chat.agents." + method, Params: params})
	if err != nil {
		return nil, err
	}
	switch result := result.(type) {
	case []c.ChatAgent:
		views := make([]agentView, len(result))
		for i, agent := range result {
			views[i] = viewAgent(agent)
		}
		return views, nil
	case c.ChatAgent:
		return viewAgent(result), nil
	}
	return map[string]string{"agentId": shortAgentID(id), "status": "sent"}, nil
}

// agentView is what a parent's agent reads about a child. It leaves out what the user
// answers and what reaches the parent as a result, and Hearth's other IDs, which an agent
// takes for the child's.
type agentView struct {
	AgentID string `json:"agentId"`
	Title   string `json:"title"`
	// Profile is the name of the role the child works as, if any.
	Profile string `json:"profile,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
	Status  string `json:"status"`
	// ParentAgentID is there for a child of another child.
	ParentAgentID string `json:"parentAgentId,omitempty"`
	// Workspace is there for a child with a Worktree of its own: where it is, and later
	// also what the child left there.
	Workspace any `json:"workspace,omitempty"`
}

func viewAgent(agent c.ChatAgent) agentView {
	view := agentView{AgentID: shortAgentID(agent.ID), Title: agent.Title, Status: agent.Status}
	if agent.Profile != nil {
		view.Profile = agent.Profile.Name
	}
	if agent.ProviderInstanceID != nil {
		view.Agent = *agent.ProviderInstanceID
	}
	if agent.ModelID != nil {
		view.Model = *agent.ModelID
	}
	if agent.ParentAgentID != nil {
		view.ParentAgentID = shortAgentID(*agent.ParentAgentID)
	}
	if agent.Run != nil && agent.Run.Workspace != nil {
		view.Workspace = agent.Run.Workspace
	}
	return view
}

// shortAgentID is how agents name a child: the first group of its ID. Agents miscopy
// whole ones, and among the children of one Chat this is enough. An ID that isn't a UUID
// stays as it is.
func shortAgentID(id string) string {
	if uuid.Validate(id) != nil {
		return id
	}
	short, _, _ := strings.Cut(id, "-")
	return short
}

// namesAgent tells whether an agent means the child with this ID. It may still have the
// whole ID from earlier in the conversation, where only the first group counts.
func namesAgent(given, id string) bool {
	return given == id || given == shortAgentID(id) || strings.HasPrefix(given, shortAgentID(id)+"-")
}

// knownAgents lists the children a parent's agent can name, for one that got an ID wrong.
func knownAgents(agents []c.ChatAgent) string {
	var known []string
	for _, agent := range agents {
		if agent.Kind != "managed" {
			continue
		}
		name := agent.Title
		if agent.Profile != nil {
			name += ", " + agent.Profile.Name
		}
		known = append(known, fmt.Sprintf("%s (%s)", shortAgentID(agent.ID), name))
	}
	if len(known) == 0 {
		return " It has none."
	}
	return " It has " + strings.Join(known, ", ") + "."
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

// Each session of the tool server belongs to one Chat execution. The provider
// cannot select the parent, worktree, account or permissions by supplying tool
// arguments.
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
		config := cfg
		if side {
			config.Hearthmate = "" // It only asks about its parent, so it gets no servers of the role.
		}
		launch, err = s.mcp.prepareLaunchScoped(ctx, config, cwd, env, args, nil, mcpLaunchScope{threadID: thread.ID}, source)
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
	offersBrowser := s.offersBrowser(thread)
	launch.role = roleInstructions(thread)
	if !side {
		// The context has them, which an earlier session is told of when they change.
		launch.rules = nil
	}
	if launch.context, err = s.agentContext(ctx, cfg, env, thread, cwd); err != nil {
		launch.cleanup()
		return launch, err
	}
	browserName := c.HearthBrowserMCPServer
	if offersBrowser && (cfg.Kind == "codex" || cfg.Kind == "claude" || cfg.Kind == "antigravity" || cfg.Kind == "grok") {
		browserName, err = launch.browserServerName(ctx, cfg, cwd, env, args, source)
		if err != nil {
			if ctx.Err() != nil {
				launch.cleanup()
				return launch, ctx.Err()
			}
			// Without the configured names, a fixed registration could replace a user server.
			log.Printf("Hearth Browser MCP name discovery failed for %s: %v", cfg.Kind, err)
			offersBrowser = false
		}
	}
	session, err := s.toolServer.open()
	if err != nil {
		launch.cleanup()
		return launch, err
	}
	url, browserURL, auth := session.address("mcp"), session.address("browser"), session.headers()
	reader := threadReaderTool()
	if side && (cfg.Kind == "claude" || cfg.Kind == "codex") {
		// Their sessions keep the instructions they began with, and older ones lack the ID.
		reader.Description += " Parent threadId: " + *thread.ParentThreadID + "."
	}
	tools := []agentTool{reader}
	if !side && cfg.Kind != "codex" {
		tools = append(tools, agentTools()...)
	}

	var browserTools []agentTool
	if offersBrowser {
		browserTools = browserAgentTools(true)
		launch.browserSource.tools = make(map[string]bool, len(browserTools))
		for _, tool := range browserTools {
			launch.browserSource.tools[tool.Name] = true
		}
		if cfg.Kind == "opencode" {
			launch.openCodeBrowser = &openCodeAgentBinding{browserTools: launch.browserSource.tools}
		}
	}
	// These calls only change or read Chats, so one that has begun runs to its
	// end even if the session ends.
	session.serve("mcp", chatToolMCPHandler("hearth-agents", tools, launch.openCodeAgent, func(ctx context.Context, tool agentTool, args json.RawMessage) (*mcp.CallToolResult, error) {
		text, err := s.callAgentTool(ctx, parent, tool, args)
		if err != nil && !errors.Is(err, errAgentToolFailed) {
			return nil, err
		}
		return &mcp.CallToolResult{IsError: err != nil, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
	}))
	if len(browserTools) > 0 {
		session.serve("browser", chatToolMCPHandler(browserName, browserTools, launch.openCodeBrowser, func(ctx context.Context, tool agentTool, args json.RawMessage) (*mcp.CallToolResult, error) {
			call, cancel := session.callContext(ctx)
			defer cancel()
			return s.callChatBrowser(call, thread, tool.Name, args), nil
		}))
	}
	old := launch.cleanup
	var dir string
	launch.cleanup = func() {
		session.close()
		old()
		if dir != "" {
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("Remove agent tool directory: %v", err)
			}
		}
	}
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
		err = launch.addClaudeServers(s.storage.agentLaunchDirectory(), servers)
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
		var places agentPlaces
		if places, err = s.storage.agentPlaces(thread.WorktreeID, cwd); err != nil {
			break
		}
		dir, err = os.MkdirTemp("", "hearth-chat-agents-*")
		if err == nil {
			path := filepath.Join(dir, "agents.mjs")
			script := `import {readFileSync, statSync} from "node:fs"; import {homedir} from "node:os"; import {isAbsolute, relative, resolve} from "node:path";` +
				"const worktree=" + mcpJSON(places.root) + ";" +
				"const tools=" + mcpJSON(append(tools, browserTools...)) + ";const url=" + mcpJSON(url) + ";const browserURL=" + mcpJSON(browserURL) + ";const auth=" + mcpJSON(auth) + ";" + `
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
 async function call(id, name, args, signal) {
  const res=await fetch(name.startsWith("browser_")?browserURL:url,{method:"POST",signal,headers:{...auth,"Content-Type":"application/json","Accept":"application/json, text/event-stream"},body:JSON.stringify({jsonrpc:"2.0",id,method:"tools/call",params:{name,arguments:args}})});
  if (!res.ok) throw new Error("Agent request failed ("+res.status+")");
  const msg=await res.json(); if(msg.error)throw new Error(msg.error.message);
  if(msg.result.isError)throw new Error(msg.result.content[0].text);
  return {content:msg.result.content,details:{}};
 }
 function within(folder, path) {
  const rest = relative(folder, path);
  return rest !== ".." && !/^\.\.[\\/]/.test(rest) && !isAbsolute(rest);
 }
 // An edit in another repository of the Worktree must not reach the user's own through the
 // link that stands for it. Pi waits for this, and an error stops the edit.
 pi.on("tool_call", async (event, ctx) => {
  if (!worktree || !["edit","write"].includes(event.toolName) || typeof event.input.path !== "string") return;
  const path = resolve(ctx.cwd, event.input.path.replace(/^@/, "").replace(/^~(?=$|[\\/])/, homedir()));
  if (within(worktree, path) && !within(ctx.cwd, path)) await call(event.toolCallId, "prepare_repository", {path});
 });
 // Pi does not tell what a write replaces, so the file is read before the tool runs.
 // An error here would block the tool.
 pi.on("tool_call", (event, ctx) => {
  // Pi expands a path that begins with one of these signs.
  if (event.toolName !== "write" || /^[~@]/.test(event.input.path)) return;
  let text = "";
  try {
   const path = resolve(ctx.cwd, event.input.path);
   if (statSync(path).size > (2 << 20)) return; // Hearth reads lines up to 16 MB.
   text = new TextDecoder("utf-8", {fatal:true, ignoreBOM:true}).decode(readFileSync(path));
  } catch (error) {
   if (error?.code !== "ENOENT") return;
  }
  ctx.ui.notify("HEARTH_FILE_BEFORE " + JSON.stringify({id:event.toolCallId,text}), "info");
 });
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
  execute: (id, args, signal) => call(id, tool.name, args, signal)});
}`
			err = os.WriteFile(path, []byte(script), 0600)
			launch.arguments = append(launch.arguments, "--extension", path)
		}
	case "antigravity", "grok":
		// A resumed session finds the tools of its earlier turns under the same name.
		var taken mcpEntries
		if launch.nativeNames == nil {
			taken, _ = mcpLaunchServers(ctx, cfg, cwd, env, args)
		}
		name = launch.freeServerName(hearthAgentsServer, mcpNativeNames{configured: taken})
		launch.agentServer = name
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
	return launch, nil
}

// Each route publishes only its own tools while using the Chat's existing dispatch authority.
func chatToolMCPHandler(name string, tools []agentTool, binding *openCodeAgentBinding, call func(context.Context, agentTool, json.RawMessage) (*mcp.CallToolResult, error)) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "1"}, nil)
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
