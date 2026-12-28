package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// providerTextTask is a text request made for a Chat beside its Turns. It never
// gains ownership of the Chat's process.
type providerTextTask struct {
	provider, account string
	cancel            context.CancelFunc
	done              chan struct{}
}

// textTasksLocked lists the text requests that may still run.
func (s *ChatService) textTasksLocked() iter.Seq[*providerTextTask] {
	return func(yield func(*providerTextTask) bool) {
		for _, task := range s.titles {
			if !yield(task) {
				return
			}
		}
		for _, suggestion := range s.suggestions {
			if suggestion.task != nil && !yield(suggestion.task) {
				return
			}
		}
	}
}

// providerTextRequest is one answer from a model without tools, in a session of
// its own that nothing keeps.
type providerTextRequest struct {
	name           string // What it is for.
	selection      c.ModelSelection
	account        **string // The account to use; nil is the one new work in worktree starts on.
	worktree       string
	system, prompt string
	schema         map[string]any // The answer's form, where the Provider can enforce one.
	shared         bool           // Use the app-server that runs the account's Codex Chats, if any does.
}

func (s *ChatService) generateProviderText(ctx context.Context, task *providerTextTask, request providerTextRequest) (string, error) {
	s.mu.Lock()
	task.provider, task.account = request.selection.InstanceID, ""
	s.mu.Unlock()
	view, err := s.registry.Capture()
	if err != nil {
		return "", err
	}
	config, err := s.registry.Config(request.selection.InstanceID)
	if err != nil || config == nil || !config.Enabled {
		return "", err
	}
	selection := view.resolveChatLaunch(request.selection, config.Kind)
	if selection == nil {
		return "", nil
	}
	cwd, err := os.MkdirTemp("", "hearth-"+request.name+"-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(cwd) }()
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	var overrides map[string]*string
	if s.accounts != nil {
		// Account removal inspects tasks under this same lock, so a
		// request cannot pick up credentials unnoticed during teardown.
		s.mu.Lock()
		execution, err := s.accounts.ResolveIn(request.worktree, *config, request.account)
		if err == nil && execution.AccountID != nil {
			task.account = *execution.AccountID
		}
		s.mu.Unlock()
		if err != nil {
			return "", err
		}
		config, overrides = &execution.Config, execution.EnvironmentOverrides
	}
	env, err := BuildProviderEnvironment(*config, environmentMap(), overrides, home, cwd)
	if err != nil {
		return "", err
	}
	if _, account := overrides["PI_CODING_AGENT_DIR"]; config.Kind == "pi" && !account {
		env["PI_CODING_AGENT_DIR"] = providerPiAgentDir(*config, home, cwd)
	}
	switch config.Kind {
	case "codex":
		if request.shared {
			var account *string
			if task.account != "" {
				account = &task.account
			}
			if host := s.runningCodexHost(config.InstanceID, account); host != nil {
				return sharedCodexText(ctx, host, *selection, cwd, request)
			}
		}
		return startCodexText(ctx, *config, *selection, cwd, env, request)
	case "claude", "pi":
		return generateCLIText(ctx, *config, selection, cwd, env, request)
	case "opencode":
		return s.generateOpenCodeText(ctx, *config, selection, cwd, env, request)
	case "antigravity":
		return generateAntigravityText(ctx, *config, selection, s.storage.path, env, home, request.system+"\n\n"+request.prompt)
	case "grok":
		return generateGrokText(ctx, *config, selection, s.storage.path, env, request.system, request.prompt)
	}
	return "", nil
}

func generateCLIText(ctx context.Context, config c.ProviderInstanceConfig, selection *c.ModelSelection, cwd string, env map[string]string, request providerTextRequest) (string, error) {
	if config.Kind == "pi" {
		env["NO_COLOR"] = "1"
		return runProviderTextCommand(ctx, config.BinaryPath, cwd, env, append(piTextArguments(selection), "--system-prompt", request.system), request.prompt)
	}
	settings := map[string]any{"disableAllHooks": true, "fastMode": core.GetFastMode(selection) != ""}
	effort := core.GetReasoningEffort(selection)
	if effort == "ultracode" {
		settings["ultracode"], effort = true, "xhigh"
	}
	if effort == "off" && !core.GetReasoningAuto(selection) {
		settings["alwaysThinkingEnabled"] = false
	}
	raw, _ := json.Marshal(settings)
	args := []string{"-p", "--output-format", "text", "--model", selection.Model, "--no-session-persistence",
		"--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "user",
		"--settings", string(raw), "--disable-slash-commands", "--permission-mode", "dontAsk",
		"--system-prompt", request.system}
	if effort != "" && effort != "off" {
		args = append(args, "--effort", effort)
	}
	return runProviderTextCommand(ctx, config.BinaryPath, cwd, env, args, request.prompt)
}

func (service *ChatService) generateOpenCodeText(ctx context.Context, config c.ProviderInstanceConfig, selection *c.ModelSelection, cwd string, env map[string]string, request providerTextRequest) (string, error) {
	provider, model, ok := strings.Cut(selection.Model, "/")
	if !ok || provider == "" || model == "" {
		return "", errors.New("Invalid OpenCode text model")
	}
	// Keep the server lease alive through the cleanup request even after a
	// foreground timeout. Cleanup has its own short deadline.
	lease, cancel := context.WithTimeout(context.WithoutCancel(ctx), 70*time.Second)
	defer cancel()
	conn, closeServer, err := service.openCodeWorktree(lease, config, cwd, env)
	if err != nil {
		return "", err
	}
	defer closeServer()
	if conn.v2 {
		text, err := conn.generate(ctx, request.system+"\n\n"+request.prompt, openCodeModelRef{ProviderID: provider, ID: model, Variant: core.GetModelVariant(selection)})
		if len(text) > 8192 {
			return "", errors.New("Text response exceeds limit")
		}
		return text, err
	}
	call := conn.request
	var session struct{ ID string }
	denied := []map[string]string{{"permission": "*", "pattern": "*", "action": "deny"}}
	if _, err := call(ctx, "POST", "/session", map[string]any{"title": "Hearth " + request.name + " generation", "permission": denied}, &session); err != nil {
		return "", err
	}
	if session.ID == "" || strings.ContainsAny(session.ID, "/\\?#%") {
		return "", errors.New("Invalid OpenCode text session")
	}
	path := "/session/" + session.ID
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if ctx.Err() != nil {
			_, _ = call(cleanup, "POST", path+"/abort", nil, nil)
		}
		_, _ = call(cleanup, "DELETE", path, nil, nil)
	}()
	var tools []string
	if _, err := call(ctx, "GET", "/experimental/tool/ids", nil, &tools); err != nil {
		return "", err
	}
	if tools == nil {
		return "", errors.New("Cannot isolate OpenCode text tools")
	}
	disabled := make(map[string]bool, len(tools))
	for _, tool := range tools {
		disabled[tool] = false
	}
	input := map[string]any{
		"model": map[string]string{"providerID": provider, "modelID": model}, "tools": disabled,
		"system": request.system,
		"parts":  []map[string]string{{"type": "text", "text": request.prompt}},
	}
	if variant := core.GetModelVariant(selection); variant != "" {
		input["variant"] = variant
	}
	var response struct{ Parts []struct{ Type, Text string } }
	if _, err := call(ctx, "POST", path+"/message", input, &response); err != nil {
		return "", err
	}
	var answer strings.Builder
	for _, part := range response.Parts {
		if part.Type == "text" {
			if answer.Len()+len(part.Text) > 8192 {
				return "", errors.New("Text response exceeds limit")
			}
			answer.WriteString(part.Text)
		}
	}
	return answer.String(), nil
}

// antigravityTextAgent is an Antigravity agent without its usual instructions,
// tools and MCP servers.
const antigravityTextAgent = `---
name: hearth-text
description: Answers one request of Hearth with text.
subagent: false
tools: []
inheritMcp: false
excludeDefaultComponents: true
---
# Instructions

Answer the request with text alone. Do not use tools.
`

// generateAntigravityText asks Antigravity in print mode, and deletes the session
// it saves for each request. The folder next to the storage that it runs in is
// always the same, because Antigravity remembers every folder it ran in.
func generateAntigravityText(ctx context.Context, config c.ProviderInstanceConfig, selection *c.ModelSelection, storage string, env map[string]string, home, prompt string) (string, error) {
	if len(prompt) > antigravityPromptLimit {
		return "", errors.New("Text request exceeds Antigravity's limit")
	}
	cwd := filepath.Join(filepath.Dir(storage), "antigravity", "text")
	if err := writeChangedFile(filepath.Join(cwd, ".agents", "agents", "hearth-text.md"), antigravityTextAgent); err != nil {
		return "", err
	}
	args := append(slices.Clone(config.LaunchArgs), "--agent", "hearth-text", "--disable-slash-commands", "--model", selection.Model,
		"--input-format", "stream-json", "--output-format", "stream-json")
	if effort := core.GetReasoningEffort(selection); effort != "" {
		args = append(args, "--effort", effort)
	}
	message := mcpJSON(map[string]any{"event": "user", "message": map[string]string{"role": "user", "content": prompt}})
	output, err := runProviderTextOutput(ctx, config.BinaryPath, cwd, env, args, message+"\n")
	var session, answer string
	for line := range strings.Lines(output) {
		var event struct {
			Event          string
			ConversationID string `json:"conversation_id"`
			Result         struct{ Status, Response string }
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch event.Event {
		case "init":
			session = event.ConversationID
		case "result":
			if event.Result.Status == "SUCCESS" {
				answer = event.Result.Response
			}
		}
	}
	// Also one of a request given up, which names its session first.
	discardAntigravitySession(config, cwd, env, home, session)
	switch {
	case err != nil:
		return "", err
	case strings.TrimSpace(answer) == "":
		return "", errors.New("Antigravity did not answer the text request")
	case len(answer) > 8192:
		return "", errors.New("Text response exceeds limit")
	}
	return answer, nil
}

// piTextArguments run Pi for one answer without tools, a session or the user's
// extensions.
func piTextArguments(selection *c.ModelSelection) []string {
	args := []string{"--print", "--no-session", "--no-tools", "--no-extensions", "--no-skills", "--no-context-files", "--mode", "text", "--model", selection.Model}
	if effort := core.GetReasoningEffort(selection); effort != "" {
		args = append(args, "--thinking", effort)
	}
	return args
}

// startCodexText asks an app-server of its own.
func startCodexText(ctx context.Context, config c.ProviderInstanceConfig, selection c.ModelSelection, cwd string, env map[string]string, request providerTextRequest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	err := providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(binary providers.Launch) error {
		var err error
		client, err = codex.Start(binary, cwd, entries, nil)
		return err
	})
	if err != nil {
		return "", err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	if err := client.Initialize(ctx); err != nil {
		return "", err
	}
	request.shared = false
	return codexText(ctx, client, selection, cwd, request, func(string) (<-chan codex.Message, error) { return client.Events(), nil })
}

// sharedCodexText asks the account's running app-server, which needs no start.
func sharedCodexText(ctx context.Context, h *codexHost, selection c.ModelSelection, cwd string, request providerTextRequest) (string, error) {
	var started string
	var subscription *codex.Subscription
	defer func() {
		if started == "" {
			h.release()
			return
		}
		go func() {
			defer h.release()
			h.unload(started) // This also ends a turn given up.
			if subscription != nil {
				subscription.Close()
			}
		}()
	}()
	return codexText(ctx, h.host.Client(), selection, cwd, request, func(thread string) (<-chan codex.Message, error) {
		started = thread
		var err error
		if subscription, err = h.host.SubscribeAlone(thread); err != nil {
			return nil, err
		}
		return subscription.Events(), nil
	})
}

// codexText runs the request on an ephemeral, read-only thread with the user's
// MCP servers, skills, hooks and shell tools disabled.
func codexText(ctx context.Context, client *codex.Client, selection c.ModelSelection, cwd string, request providerTextRequest, subscribe func(thread string) (<-chan codex.Message, error)) (string, error) {
	call := func(method string, params, result any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !request.shared {
			return client.Request(ctx, method, params, result)
		}
		// Chats share this connection, which a write given up halfway would end,
		// so a request once begun gets its answer.
		request, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return client.Request(request, method, params, result)
	}
	var effective struct {
		Config *struct {
			MCPServers map[string]json.RawMessage `json:"mcp_servers"`
		}
	}
	if err := call("config/read", map[string]string{"cwd": cwd}, &effective); err != nil {
		return "", err
	}
	if effective.Config == nil {
		return "", errors.New("Cannot isolate the text request")
	}
	mcp := map[string]any{}
	for name := range effective.Config.MCPServers {
		mcp[name] = map[string]bool{"enabled": false}
	}
	flags := map[string]any{"mcp_servers": mcp, "web_search": "disabled", "default_permissions": ":read-only", "cloud.skills.enabled": false, "skills.include_instructions": false, "tools.experimental_request_user_input.enabled": false, "tools.update_plan.enabled": false}
	for _, feature := range strings.Fields("apps code_mode code_mode_only context_management current_time_reminder deferred_executor enable_fanout goals hooks image_generation memories multi_agent multi_agent_v2 plugins request_permissions_tool shell_snapshot shell_tool standalone_web_search token_budget tool_suggest unified_exec view_image") {
		flags["features."+feature] = false
	}
	var started struct {
		Thread  struct{ ID string }
		Sandbox struct{ Type string }
	}
	if err := call("thread/start", map[string]any{
		"model": selection.Model, "cwd": cwd, "ephemeral": true, "approvalPolicy": "never", "sandbox": "read-only",
		"baseInstructions":      request.system,
		"developerInstructions": "", "runtimeWorkspaceRoots": []any{}, "environments": []any{}, "dynamicTools": []any{}, "selectedCapabilityRoots": []any{}, "config": flags,
	}, &started); err != nil {
		return "", err
	}
	if started.Thread.ID == "" {
		return "", errors.New("Provider thread identity required")
	}
	// The subscriber cleans the thread up, also when it is refused below.
	events, err := subscribe(started.Thread.ID)
	if err != nil {
		return "", err
	}
	if started.Sandbox.Type != "readOnly" {
		return "", errors.New("A text request requires read-only permissions")
	}
	params := map[string]any{"threadId": started.Thread.ID, "input": []any{map[string]any{"type": "text", "text": request.prompt, "text_elements": []any{}}}}
	if request.schema != nil {
		params["outputSchema"] = request.schema
	}
	if effort := core.GetReasoningEffort(&selection); effort != "" {
		params["effort"] = effort
	}
	if tier := core.GetFastMode(&selection); tier != "" {
		params["serviceTier"] = tier
	}
	var startedTurn codex.TurnResult
	if err := call("turn/start", params, &startedTurn); err != nil {
		return "", err
	}
	var answer string
	for {
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_ = client.InterruptTurn(stop, started.Thread.ID, startedTurn.Turn.ID)
			return "", ctx.Err()
		case event, ok := <-events:
			if !ok {
				return "", errors.New("Provider closed the text request")
			}
			if len(event.ID) > 0 {
				_ = client.Respond(context.WithoutCancel(ctx), event.ID, nil, &codex.RPCError{Code: -32600, Message: "Text requests are non-interactive."})
				continue
			}
			var response struct {
				ThreadID, TurnID string
				Item             struct{ Type, Text string }
				Turn             struct{ ID, Status string }
			}
			if json.Unmarshal(event.Params, &response) != nil || response.ThreadID != started.Thread.ID {
				continue
			}
			switch {
			case event.Method == "item/completed" && response.TurnID == startedTurn.Turn.ID && response.Item.Type == "agentMessage":
				answer = response.Item.Text
				if len(answer) > 8192 {
					return "", errors.New("Text response exceeds limit")
				}
			case event.Method == "turn/completed" && response.Turn.ID == startedTurn.Turn.ID:
				if response.Turn.Status != "completed" {
					return "", errors.New("Text turn did not complete")
				}
				return answer, nil
			}
		}
	}
}
