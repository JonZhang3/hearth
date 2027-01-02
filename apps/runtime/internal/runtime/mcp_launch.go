package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/plugins"
	"github.com/google/uuid"
	"github.com/pelletier/go-toml/v2"
)

type mcpLaunch struct {
	openCodeAgent   *openCodeAgentBinding
	openCodeBrowser *openCodeAgentBinding
	arguments       []string
	// codex holds a Terminal's --config overrides. Arguments are public, so
	// their secrets are in codexSecrets, by the variable that carries each.
	codex        []string
	codexSecrets map[string]string
	// codexConfig holds the same overrides as codex, keyed for a thread's
	// config in a shared app-server.
	codexConfig map[string]any
	cleanup     func()
	expected    map[string]mcpLaunchEndpoint
	nativeNames *mcpNativeNames
	// agentServer names Hearth's own chat tools for a CLI whose approval
	// requests carry only that name.
	agentServer   string
	role          string // What roleInstructions gives for the Chat.
	context       string // What agentContext gives for the Chat.
	browserSource browserToolSource
	openCode2     bool // The CLI to launch is OpenCode 2.
	managed       []string
	// services are those of the plugins whose tools it gets, and replaced the
	// user's own servers for them, which it turns off.
	services []plugins.Service
	replaced mcpEntries
	// withoutPlugins tells that the tools of plugins had to be left out, with the servers
	// of a role.
	withoutPlugins bool
	// acpServers are the MCP servers for the sessions of an Agent Client Protocol CLI.
	acpServers []map[string]any
	// grokPlugins tells that this Grok takes MCP servers from a plugin for one launch.
	grokPlugins bool
	// acpOwn names those of them that are Hearth's.
	acpOwn []string
	// rules are instructions for the model of a CLI that takes them as text.
	rules []string
}

// instructions are what the model is told besides the messages; see chat_agent_context.go.
func (launch mcpLaunch) instructions() string {
	return joinInstructions(launch.role, launch.context)
}

// joinInstructions puts the parts that say something into one text.
func joinInstructions(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), "\n\n")
}

type mcpLaunchEndpoint struct {
	address      string
	enabled      bool
	builtIn      bool
	optional     bool // A Chat goes on without it.
	browserTools map[string]bool
}

// verifyCodexThread checks that a thread in a shared app-server sees the MCP
// servers this launch configured for it: each enabled or disabled as
// expected, and each managed one at its Hearth proxy endpoint. Ordinary turns
// can proceed without built-in tools, while creating a side chat needs its reader.
func (launch *mcpLaunch) verifyCodexThread(ctx context.Context, client *codex.Client, thread string, requireBuiltIn bool) error {
	for _, alias := range slices.Sorted(maps.Keys(launch.expected)) {
		expected := launch.expected[alias]
		if err := expected.verifyCodexStatus(ctx, client, thread, alias); err != nil {
			if alias == launch.browserSource.server {
				launch.browserSource = browserToolSource{}
			}
			log.Printf("MCP verification failed for Codex thread %s, server %q: %v", thread, alias, err)
			if !expected.optional && (requireBuiltIn || !expected.builtIn) {
				return mcpError("MCP_INTERFACE_UNAVAILABLE")
			}
		}
	}
	return nil
}

func (expected mcpLaunchEndpoint) verifyCodexStatus(ctx context.Context, client *codex.Client, thread, alias string) error {
	var page struct {
		Data []struct {
			Name          string
			HTTPOrigin    *string `json:"httpOrigin"`
			RuntimeStatus *string `json:"runtimeStatus"`
			Tools         map[string]json.RawMessage
		}
	}
	if err := client.Request(ctx, "mcpServerStatus/list", map[string]string{"threadId": thread, "serverName": alias, "detail": "toolsAndAuthOnly"}, &page); err != nil {
		return codexRequestError("mcpServerStatus/list", err)
	}
	found := false
	for _, row := range page.Data {
		if row.Name != alias {
			continue
		}
		found = true
		disabled := row.RuntimeStatus != nil && *row.RuntimeStatus == "disabled"
		if disabled == expected.enabled {
			return fmt.Errorf("unexpected enablement (expected enabled=%t, reported disabled=%t)", expected.enabled, disabled)
		}
		if expected.address != "" {
			address, err := url.Parse(expected.address)
			if err != nil {
				return errors.New("invalid configured MCP endpoint")
			}
			if row.HTTPOrigin == nil {
				return errors.New("Codex did not report an HTTP origin")
			}
			if *row.HTTPOrigin != address.Scheme+"://"+address.Host {
				return errors.New("reported HTTP origin does not match the Hearth endpoint")
			}
		}
		if missing := missingBrowserTools(expected.browserTools, row.Tools); len(missing) != 0 {
			log.Printf("Hearth Browser unavailable for Codex thread %s: missing tools %s", thread, strings.Join(missing, ", "))
		}
	}
	if !found {
		return errors.New("server missing from the Codex MCP status response")
	}
	return nil
}

// codexRequestError describes a failed request without the Provider's own
// text, which can include endpoint URLs or credentials.
func codexRequestError(method string, err error) error {
	var rpcErr *codex.RPCError
	if errors.As(err, &rpcErr) {
		return fmt.Errorf("%s returned RPC error %d", method, rpcErr.Code)
	}
	return fmt.Errorf("%s failed: %w", method, err)
}

func missingBrowserTools(expected map[string]bool, tools map[string]json.RawMessage) []string {
	var missing []string
	for name := range expected {
		if _, ok := tools[name]; !ok {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return missing
}

func (launch mcpLaunch) verifyEndpoints(servers mcpEntries) error {
	for alias, expected := range launch.expected {
		if expected.optional {
			continue
		}
		entry := servers[alias]
		if entry == nil || mcpServerEnabled(entry) != expected.enabled {
			return mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		if expected.address != "" {
			var config struct{ URL string }
			if json.Unmarshal(entry, &config) != nil || config.URL != expected.address {
				return mcpError("MCP_INTERFACE_UNAVAILABLE")
			}
		}
	}
	return nil
}

func (s *McpSettings) prepareLaunch(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) (mcpLaunch, error) {
	return s.prepareLaunchScoped(parent, cfg, cwd, env, args, nil, mcpLaunchScope{}, nil)
}

type mcpLaunchScope struct {
	threadID       string
	sharedProvider bool // OpenCode loads MCP before a particular Chat uses its server.
}

// mcpNameSource reads a Provider's own servers. Where it is nil,
// the Provider's CLI lists them.
type mcpNameSource func() (mcpNativeNames, error)

// mcpNativeNames holds a Provider's own MCP servers by the names they take.
type mcpNativeNames struct {
	// configured servers have a full entry in the Provider's settings, so a
	// launch can turn one off by name.
	configured mcpEntries
	// plugins may supply these. Codex rejects settings that only turn one
	// off, so a launch just leaves their names alone.
	plugins mcpEntries
}

func (names mcpNativeNames) taken(name string) bool {
	return names.configured[name] != nil || names.plugins[name] != nil
}

func (source mcpNameSource) read(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) (mcpNativeNames, error) {
	if source != nil {
		return source()
	}
	configured, err := mcpLaunchServers(ctx, cfg, cwd, env, args)
	return mcpNativeNames{configured: configured}, err
}

// prepareLaunchScoped adds the managed MCP servers to a launch. One the user set
// up has to work, or the launch fails. Those of plugins and of the role are left out
// instead, so that they never keep a Chat from starting.
func (s *McpSettings) prepareLaunchScoped(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, reserved mcpEntries, scope mcpLaunchScope, source mcpNameSource) (mcpLaunch, error) {
	external := cfg.Kind == "opencode" && cfg.ServerURL != nil
	if external && s != nil {
		s.hearthmateServersLaunched(parent, cfg, scope, false)
	}
	if s == nil || external || cfg.Hearthmate == "" && !s.hasPlugins() {
		return s.prepareLaunchWith(parent, cfg, cwd, env, args, reserved, scope, source, false)
	}
	attempt := maps.Clone(env)
	launch, err := s.prepareLaunchWith(parent, cfg, cwd, attempt, args, reserved, scope, source, true)
	if err == nil {
		maps.Copy(env, attempt)
		s.hearthmateServersLaunched(parent, cfg, scope, true)
		return launch, nil
	}
	if parent.Err() != nil {
		return launch, err
	}
	launch.cleanup()
	launch, without := s.prepareLaunchWith(parent, cfg, cwd, env, args, reserved, scope, source, false)
	if without == nil {
		launch.withoutPlugins = true
		log.Printf("Start %s without the tools of plugins and the role: %v", cfg.Kind, mcpSafeError(err))
		s.hearthmateServersLaunched(parent, cfg, scope, false)
	}
	return launch, without
}

func (s *McpSettings) hasPlugins() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.connections) > 0 {
		return true
	}
	for _, record := range s.managed {
		if record.Plugin != "" {
			return true
		}
	}
	return false
}

func (s *McpSettings) prepareLaunchWith(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, reserved mcpEntries, scope mcpLaunchScope, source mcpNameSource, withOptional bool) (mcpLaunch, error) {
	launch := mcpLaunch{arguments: slices.Clone(args), cleanup: func() {}}
	var err error
	if launch.openCode2, err = openCodeBinaryVersion2(parent, cfg, cwd, env); err != nil {
		return launch, err
	}
	if s == nil {
		return launch, nil
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return launch, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}

	if err := s.readManaged(ctx); err != nil && !s.managedLoaded {
		s.mu.Unlock()
		return launch, err
	}
	var records []mcpManagedRecord
	// own are the servers of the role by name. They take the place of the user's.
	own := map[string]bool{}
	if withOptional {
		for _, record := range s.hearthmateServers(ctx, cfg.Hearthmate) {
			own[record.Name], records = true, append(records, record)
		}
	}
	var displaced []string // What the agent calls those of the user's that it knows too.
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		if _, ok := record.provider(cfg.InstanceID); ok && record.Hearthmate == "" && (withOptional || record.Plugin == "") {
			if record.Plugin == "" && own[record.Name] {
				displaced = append(displaced, record.providerName())
				continue
			}
			// A plugin's name is only shown: agents know its server by an alias that
			// no server of the user's has.
			taken := record.Plugin == "" && s.checkMcpAlias(cfg.InstanceID, record.Name, record.ID) != nil
			if !mcpAddressUsable(record.Config.URL) || taken {
				s.mu.Unlock()
				return launch, mcpError("MCP_CONFIG_INVALID")
			}
			records = append(records, record)
		}
	}
	s.mu.Unlock()
	if len(records) == 0 {
		return launch, nil
	}
	if cfg.Kind == "opencode" && (cfg.ServerURL != nil || slices.Contains(args, "attach")) {
		return launch, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	if launch.openCode2 {
		source = func() (mcpNativeNames, error) {
			return mcpNativeNames{configured: openCode2Servers(mcpFirst(env["HOME"], s.home), cwd, env)}, nil
		}
	}
	native, err := source.read(ctx, cfg, cwd, env, args)
	if err != nil {
		return launch, err
	}
	launch.nativeNames = &native
	names := native.configured
	for _, name := range displaced {
		if !own[name] && names[name] != nil {
			if launch.replaced == nil {
				launch.replaced = mcpEntries{}
			}
			launch.replaced[name] = names[name]
		}
	}
	records = s.chooseServiceServers(&launch, cfg, env, records, native, reserved)
	if len(records) == 0 {
		return launch, nil
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if mcpAliasInvalid.MatchString(name) {
			for _, record := range records {
				if record.providerName() == name && cfg.Kind == "codex" {
					return launch, mcpError("MCP_CONFIG_INVALID")
				}
			}
		}
	}
	key := uuid.NewString()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return launch, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}

	for _, record := range records {
		current, ok := s.managed[record.ID]
		if _, present := current.provider(cfg.InstanceID); !ok || !present || current.Revision != record.Revision {
			s.mu.Unlock()
			return launch, mcpError("MCP_EDIT_CONFLICT")
		}
	}
	if s.proxy == nil {
		s.proxy, err = newMcpProxy(s)
		if err != nil {
			s.mu.Unlock()
			return launch, err
		}
	}
	proxy := s.proxy
	bindings, err := proxy.add(key, cfg.InstanceID, scope, records, env)
	s.mu.Unlock()
	if err != nil {
		return launch, err
	}
	defer func() {
		if err != nil {
			proxy.release(key)
			launch.cleanup()
		}
	}()
	occupied := map[string]bool{}
	for _, servers := range []mcpEntries{names, native.plugins, reserved} {
		for name := range servers {
			occupied[name] = true
		}
	}
	allocateMcpAliases(bindings, occupied)
	if err = s.hearthmateCommands(&launch, records, bindings, env); err != nil {
		return launch, err
	}
	launch.expected = map[string]mcpLaunchEndpoint{}
	var directory string
	switch cfg.Kind {
	case "codex":
		launch.codexConfig = map[string]any{}
		for _, name := range slices.Sorted(maps.Keys(launch.replaced)) {
			// The whole entry also turns off a server that a Codex plugin brings.
			address, command := mcpEntryTarget(launch.replaced[name])
			key, target := "url", address
			if address == "" {
				key, target = "command", command[0]
			}
			launch.codex = append(launch.codex, fmt.Sprintf("mcp_servers.%s={enabled=false,%s=%s}", name, key, mcpJSON(target)))
			launch.codexConfig["mcp_servers."+name] = map[string]any{"enabled": false, key: target}
			launch.expected[name] = mcpLaunchEndpoint{optional: true}
		}
		for _, service := range launch.services {
			// Turning off an app that Codex does not have changes nothing.
			for _, id := range codexServiceApps(codexHome(env, s.home), service) {
				launch.codex = append(launch.codex, "apps."+id+".enabled=false")
				launch.codexConfig["apps."+id+".enabled"] = false
			}
		}
		for _, record := range records {
			item := bindings[record.ID]
			if names[item.name] != nil {
				launch.codex = append(launch.codex, "mcp_servers."+item.name+".enabled=false")
				launch.codexConfig["mcp_servers."+item.name+".enabled"] = false
				launch.expected[item.name] = mcpLaunchEndpoint{}
			}
			if item.command != nil {
				// Installing it may come first. Its state is not checked, as it may
				// still start then.
				launch.codexConfig["mcp_servers."+item.alias] = map[string]any{"command": item.command[0], "args": item.command[1:],
					"startup_timeout_sec": mcpCommandPatience.Seconds()}
				continue
			}
			enabled, _ := record.provider(cfg.InstanceID)
			launch.expected[item.alias] = mcpLaunchEndpoint{address: item.address, enabled: enabled, optional: record.optional()}
			entry := map[string]any{"enabled": enabled, "url": item.address, "http_headers": map[string]string{"Authorization": "Bearer " + item.secret}}
			extra := ""
			if record.Plugin != "" {
				// A call may wait for the user.
				entry["tool_timeout_sec"] = mcpToolPatience.Seconds()
				extra = fmt.Sprintf(",tool_timeout_sec=%d", int(mcpToolPatience.Seconds()))
				rules, text := map[string]any{}, []string{}
				for _, tool := range record.Tools.unprompted() {
					rules[tool] = map[string]string{"approval_mode": "approve"}
					text = append(text, mcpJSON(tool)+`={approval_mode="approve"}`)
				}
				if len(rules) > 0 {
					entry["tools"] = rules
					extra += ",tools={" + strings.Join(text, ",") + "}"
				}
			}
			launch.codex = append(launch.codex, fmt.Sprintf("mcp_servers.%s={enabled=%t,url=%s,bearer_token_env_var=%s%s}",
				item.alias, enabled, mcpJSON(item.address), mcpJSON(launch.codexSecret(item.secret)), extra))
			launch.codexConfig["mcp_servers."+item.alias] = entry
		}
		proxy.noteUnprompted(key)
	case "claude":
		servers := map[string]any{}
		blocked := []map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(launch.replaced)) {
			blocked = append(blocked, map[string]string{"serverName": name})
		}
		for _, service := range launch.services {
			// Connectors of the Claude account and servers of Claude's plugins
			// are in no file that a launch reads.
			blocked = append(blocked, map[string]string{"serverUrl": service.Origin() + "/*"}, map[string]string{"serverName": claudeConnectorPrefix + service.Name})
		}
		for _, item := range bindings {
			if item.command != nil {
				servers[item.alias] = map[string]any{"type": "stdio", "command": item.command[0], "args": item.command[1:]}
			} else {
				servers[item.alias] = map[string]any{"type": "http", "url": item.address, "headers": mcpSessionHeaders(item)}
			}
			if item.name != "" {
				blocked = append(blocked, map[string]string{"serverName": item.name})
			}
		}
		if err = launch.addClaudeServers(s.storage.agentLaunchDirectory(), servers); err != nil {
			return launch, err
		}
		err = launch.editClaudeSettings(cwd, env, func(settings map[string]any) {
			old, _ := settings["deniedMcpServers"].([]any)
			for _, entry := range blocked {
				old = append(old, entry)
			}
			settings["deniedMcpServers"] = old
			permissions, _ := settings["permissions"].(map[string]any)
			if permissions == nil {
				permissions = map[string]any{}
			}
			allow, _ := permissions["allow"].([]any)
			for _, record := range records {
				for _, tool := range record.Tools.unprompted() {
					allow = append(allow, claudeToolName(bindings[record.ID].alias, tool))
				}
			}
			if len(allow) > 0 {
				permissions["allow"] = allow
				settings["permissions"] = permissions
			}
		})
		if err != nil {
			return launch, err
		}
		proxy.noteUnprompted(key)
	case "opencode":
		inline := openCodeInlineConfig(env)
		var existing struct{ MCP mcpEntries }
		if json.Unmarshal(maskMcpJSONC(inline), &existing) != nil {
			err = mcpError("MCP_CONFIG_INVALID")
			return launch, err
		}
		document := mcpDocument{key: "mcp", jsonc: true}
		if launch.openCode2 {
			// It prefers the entry in its own group, so change a server there.
			existing.MCP, document.native = openCodeServerEntries(existing.MCP)
		}
		set := func(name string, value map[string]any) {
			if err == nil {
				inline, err = document.patch(inline, name, json.RawMessage(mcpJSON(value)))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(launch.replaced)) {
			address, command := mcpEntryTarget(launch.replaced[name])
			off := map[string]any{"type": "remote", "url": address, "enabled": false}
			if address == "" {
				off = map[string]any{"type": "local", "command": command, "enabled": false}
			}
			set(name, off)
			launch.expected[name] = mcpLaunchEndpoint{optional: true}
		}
		for _, record := range records {
			item := bindings[record.ID]
			enabled, _ := record.provider(cfg.InstanceID)
			if item.command != nil {
				set(item.alias, map[string]any{"type": "local", "command": item.command, "enabled": true, "timeout": mcpCommandPatience.Milliseconds()})
			} else {
				launch.expected[item.alias] = mcpLaunchEndpoint{address: item.address, enabled: enabled, optional: record.optional()}
				set(item.alias, map[string]any{"type": "remote", "url": item.address, "headers": mcpSessionHeaders(item), "oauth": false, "enabled": enabled})
			}
			if item.name == "" {
				continue // It replaces no entry of the user's.
			}
			launch.managed = append(launch.managed, item.name)
			var old map[string]any
			if json.Unmarshal(existing.MCP[item.name], &old) != nil || old == nil {
				old = map[string]any{}
			}
			taken := names[item.name] != nil || reserved[item.name] != nil
			if launch.openCode2 && old["type"] == nil {
				// 2.x replaces a server's whole entry, and drops one that
				// only turns it off.
				old = map[string]any{"type": "remote", "url": mcpFirst(item.address, "http://127.0.0.1")}
			}
			old["enabled"] = false
			if !launch.openCode2 || taken {
				set(item.name, old)
			}
			if names[item.name] != nil || launch.openCode2 && taken {
				launch.expected[item.name] = mcpLaunchEndpoint{}
			}
		}
		if err != nil {
			return launch, err
		}
		env["OPENCODE_CONFIG_CONTENT"] = string(inline)
		if launch.openCode2 {
			break // Its server tells the effective settings once it runs.
		}
		var effective struct{ MCP mcpEntries }
		raw, probeErr := probeMcpConfig(ctx, cfg, cwd, env, []string{"debug", "config"})
		if probeErr != nil || json.Unmarshal(raw, &effective) != nil {
			err = mcpError("MCP_INTERFACE_UNAVAILABLE")
			return launch, err
		}
		if err = launch.verifyEndpoints(effective.MCP); err != nil {
			return launch, err
		}
	case "antigravity", "grok":
		for _, record := range records {
			if enabled, _ := record.provider(cfg.InstanceID); enabled {
				item := bindings[record.ID]
				if item.command != nil {
					launch.acpServers = append(launch.acpServers, map[string]any{"name": item.alias, "command": item.command[0], "args": item.command[1:], "env": []any{}})
					continue
				}
				launch.acpServers = append(launch.acpServers, acpServer(item.alias, item.address, mcpSessionHeaders(item)))
			}
		}
	case "pi":
		var extension string
		directory, extension, err = writePiMcpExtension(cfg, cwd, env, records, bindings, slices.Sorted(maps.Keys(launch.replaced)))
		if err != nil {
			return launch, err
		}
		launch.arguments = append(launch.arguments, "--extension", extension, "--no-mcp")
	}
	old := launch.cleanup
	launch.cleanup = sync.OnceFunc(func() {
		old()
		proxy.release(key)
		if directory != "" {
			_ = os.RemoveAll(directory)
		}
	})
	return launch, nil
}

// mcpToolPatience is how long an agent that has a limit of its own waits for a
// call that the user has to answer.
const mcpToolPatience = 24 * time.Hour

// mcpCommandPatience is how long an agent waits for a server it starts itself, which
// npx, for one, downloads first.
const mcpCommandPatience = time.Minute

// Agents replace what a tool's name may not contain.
var mcpToolNameInvalid = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// claudeToolName is what Claude Code and Antigravity call a tool of an MCP server.
func claudeToolName(server, tool string) string {
	return mcpToolNameInvalid.ReplaceAllString("mcp__"+server+"__"+tool, "_")
}

// openCodeToolName is what OpenCode calls a tool of an MCP server.
func openCodeToolName(server, tool string) string {
	return mcpToolNameInvalid.ReplaceAllString(server+"_"+tool, "_")
}

// unprompted reports whether an agent's question about a tool needs no answer
// from the user: they allowed it, or the proxy asks them. naming tells how the
// agent forms the tool's name.
func (s *McpSettings) unprompted(name string, naming func(server, tool string) string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, record := range s.managed {
		if slices.ContainsFunc(record.Tools.unprompted(), func(tool string) bool { return naming(record.alias(), tool) == name }) {
			return true
		}
	}
	return false
}

func mcpSessionHeaders(item mcpSessionBinding) map[string]string {
	return map[string]string{"Authorization": "Bearer " + item.secret}
}
func mcpJSON(value any) string { raw, _ := json.Marshal(value); return string(raw) }

func allocateMcpAliases(bindings map[string]mcpSessionBinding, names map[string]bool) {
	occupied, preferred := maps.Clone(names), map[string]bool{}
	for _, item := range bindings {
		occupied[item.name] = true
		preferred[item.preferred] = true
	}
	for _, id := range slices.Sorted(maps.Keys(bindings)) {
		item := bindings[id]
		base := item.preferred
		item.alias = base
		for suffix := 2; occupied[item.alias]; suffix++ {
			tail := fmt.Sprintf("_%d", suffix)
			item.alias = base[:min(len(base), 64-len(tail))] + tail
			if preferred[item.alias] {
				occupied[item.alias] = true
			}
		}
		occupied[item.alias] = true
		bindings[id] = item
	}
}

// mcpLaunchServers lists the MCP servers a Provider has of its own in cwd, with
// the settings that every Provider names alike.
func mcpLaunchServers(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) (mcpEntries, error) {
	servers := mcpEntries{}
	var command []string
	switch cfg.Kind {
	case "pi":
		return piServers(cwd, env), nil
	case "claude":
		return readMcpClaudeServers(cwd, env, args)
	case "antigravity":
		return antigravityServers(cfg, cwd, env)
	case "grok":
		return grokServers(ctx, cfg, cwd, env)
	case "codex":
		command = []string{"mcp", "list", "--json"}
	case "opencode":
		command = []string{"debug", "config"}
	}
	output, err := probeMcpConfig(ctx, cfg, cwd, env, command)
	if err != nil {
		return nil, err
	}
	if cfg.Kind == "codex" {
		var entries []struct {
			Name      string
			Enabled   *bool
			Transport struct {
				URL     string   `json:"url,omitempty"`
				Command string   `json:"command,omitempty"`
				Args    []string `json:"args,omitempty"`
			}
		}
		if json.Unmarshal(output, &entries) != nil || entries == nil {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		for _, entry := range entries {
			servers[entry.Name] = json.RawMessage(mcpJSON(map[string]any{"enabled": entry.Enabled == nil || *entry.Enabled,
				"url": entry.Transport.URL, "command": entry.Transport.Command, "args": entry.Transport.Args}))
		}
	} else {
		var config struct{ MCP mcpEntries }
		if json.Unmarshal(output, &config) != nil {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		maps.Copy(servers, config.MCP)
	}
	return servers, nil
}

func probeMcpConfig(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) ([]byte, error) {
	entries := probeEnvironmentEntries(env)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var data []byte
	err := providers.LaunchProviderProcess(cfg.BinaryPath, cwd, entries, func(binary providers.Launch) error {
		cmd := binary.Command(ctx, args...)
		cmd.Dir, cmd.Env, cmd.Stderr = cwd, entries, io.Discard
		cmd.WaitDelay = time.Second
		reader, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err = startCommandTree(cmd); err != nil {
			_ = reader.Close()
			return err
		}
		defer releaseCommandTree(cmd)
		data, err = io.ReadAll(io.LimitReader(reader, maxMcpDocument+1))
		if len(data) > maxMcpDocument {
			cancel()
			err = errors.New("MCP output exceeds limit")
		}
		_ = reader.Close()
		return errors.Join(err, cmd.Wait())
	})
	if err != nil {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	return data, nil
}

// readMcpClaudeJSON reads value as JSON or as the path of a JSON file, which
// Claude resolves against the home directory or cwd.
func readMcpClaudeJSON(value, home, cwd string, missingOK bool) (map[string]any, error) {
	data := []byte(value)
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		path := ExpandProviderHome(value, home, cwd)
		file, err := os.Stat(path)
		if missingOK && os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		if err != nil || file.Size() > maxMcpDocument || !file.Mode().IsRegular() {
			return nil, mcpError("MCP_CONFIG_INVALID")
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, mcpError("MCP_CONFIG_INVALID")
		}
	}
	var result map[string]any
	if json.Unmarshal(data, &result) != nil || result == nil {
		return nil, mcpError("MCP_CONFIG_INVALID")
	}
	return result, nil
}

// addClaudeServers gives Claude more MCP servers.
func (launch *mcpLaunch) addClaudeServers(directory string, servers map[string]any) error {
	dir, err := launch.privateFiles(directory, "hearth-claude-mcp-*", map[string]any{"mcp.json": map[string]any{"mcpServers": servers}})
	if err == nil {
		launch.arguments = append(launch.arguments, "--mcp-config", filepath.Join(dir, "mcp.json"))
	}
	return err
}

// privateFiles writes JSON files to a new folder under directory, which goes when the
// launch ends. The headers of MCP servers hold secrets and arguments are public, so
// only such files may carry them.
func (launch *mcpLaunch) privateFiles(directory, pattern string, files map[string]any) (string, error) {
	if directory != "" {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return "", err
		}
	}
	dir, err := os.MkdirTemp(directory, pattern)
	if err != nil {
		return "", err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(mcpJSON(content)), 0600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	old := launch.cleanup
	launch.cleanup = func() {
		_ = os.RemoveAll(dir)
		old()
	}
	return dir, nil
}

// codexSecret keeps a secret for the environment of a Codex Terminal and
// returns the name of the variable that carries it.
func (launch *mcpLaunch) codexSecret(secret string) string {
	if launch.codexSecrets == nil {
		launch.codexSecrets = map[string]string{}
	}
	name := fmt.Sprintf("HEARTH_MCP_TOKEN_%d", len(launch.codexSecrets)+1)
	launch.codexSecrets[name] = secret
	return name
}

// editClaudeSettings changes the settings the arguments pass to Claude, which
// reads only the last --settings. Settings that came from a file stay in a
// private one, because they can hold secrets and arguments are public. Paths
// that Claude reads relative to that file keep their meaning.
func (launch *mcpLaunch) editClaudeSettings(cwd string, env map[string]string, edit func(map[string]any)) error {
	args, settings, file, err := readMcpClaudeSettings(launch.arguments, providerHome("claude", env, ""), cwd)
	if err != nil {
		return err
	}
	if file != "" {
		if file, err = realpath.Resolve(file); err != nil {
			return mcpError("MCP_CONFIG_INVALID")
		}
		anchorClaudeSettings(settings, filepath.Dir(file))
	}
	edit(settings)
	value := mcpJSON(settings)
	if file != "" {
		dir, err := os.MkdirTemp("", "hearth-claude-settings-*")
		if err != nil {
			return err
		}
		path := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
		value = path
		old := launch.cleanup
		launch.cleanup = func() {
			_ = os.RemoveAll(dir)
			old()
		}
	}
	launch.arguments = append(args, "--settings", value)
	return nil
}

// claudePathRule is a permission rule whose path starts at the directory of
// the settings file. Claude checks paths only in Read and Edit rules.
var claudePathRule = regexp.MustCompile(`^(Read|Edit)\(/(|[^/].*)\)$`)

// anchorClaudeSettings makes the paths that Claude resolves against the
// settings file's directory absolute, so that a copy elsewhere allows and
// denies the same files.
func anchorClaudeSettings(settings map[string]any, dir string) {
	// A rule writes an absolute path with two slashes, and a drive as /c/.
	// It is a pattern: a character that means something else there becomes "?".
	base := filepath.ToSlash(dir)
	if drive, rest, ok := strings.Cut(base, ":"); ok && len(drive) == 1 {
		base = "/" + strings.ToLower(drive) + rest
	}
	base = "/" + strings.TrimRight(strings.NewReplacer("[", "?", "]", "?", "*", "?", `\`, "?").Replace(base), "/")
	each := func(owner any, name string, change func(string) string) {
		group, _ := owner.(map[string]any)
		list, _ := group[name].([]any)
		for i, item := range list {
			if text, ok := item.(string); ok {
				list[i] = change(text)
			}
		}
	}
	for _, name := range []string{"allow", "ask", "deny"} {
		each(settings["permissions"], name, func(rule string) string {
			if match := claudePathRule.FindStringSubmatch(rule); match != nil {
				return match[1] + "(" + base + "/" + match[2] + ")"
			}
			return rule
		})
	}
	// Sandbox paths are relative unless they start with a slash or the home.
	absolute := func(path string) string {
		if path == "" || path[0] == '/' || path[0] == '~' || filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(dir, path)
	}
	sandbox, _ := settings["sandbox"].(map[string]any)
	for _, name := range []string{"allowRead", "denyRead", "allowWrite", "denyWrite"} {
		each(sandbox["filesystem"], name, absolute)
	}
	credentials, _ := sandbox["credentials"].(map[string]any)
	files, _ := credentials["files"].([]any)
	for _, item := range files {
		if file, ok := item.(map[string]any); ok {
			if path, ok := file["path"].(string); ok {
				file["path"] = absolute(path)
			}
		}
	}
}

// readMcpClaudeSettings takes the settings out of args. It also returns the
// file they came from, if any.
func readMcpClaudeSettings(args []string, home, cwd string) ([]string, map[string]any, string, error) {
	result := []string{}
	settings := map[string]any{}
	file := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value, inline := strings.CutPrefix(arg, "--settings=")
		if arg == "--settings" {
			i++
			if i == len(args) {
				return nil, nil, "", mcpError("MCP_CONFIG_INVALID")
			}
			value = args[i]
		} else if !inline {
			result = append(result, arg)
			continue
		}
		var err error
		settings, err = readMcpClaudeJSON(value, home, cwd, false)
		if err != nil {
			return nil, nil, "", err
		}
		file = ""
		if !strings.HasPrefix(strings.TrimSpace(value), "{") {
			file = ExpandProviderHome(value, home, cwd)
		}
	}
	return result, settings, file, nil
}

// readMcpClaudeServers reads the MCP servers of every settings file Claude uses
// in cwd. Those of other projects and those turned off in this one are there
// too, as not enabled.
func readMcpClaudeServers(cwd string, env map[string]string, args []string) (mcpEntries, error) {
	servers, off := mcpEntries{}, []string{}
	add := func(config map[string]any, enabled bool) {
		entries, _ := config["mcpServers"].(map[string]any)
		for name, value := range entries {
			entry, _ := value.(map[string]any)
			if entry == nil {
				entry = map[string]any{}
			}
			if !enabled {
				if servers[name] != nil {
					continue
				}
				entry["enabled"] = false
			}
			servers[name] = json.RawMessage(mcpJSON(entry))
		}
	}
	home := providerHome("claude", env, "")
	configDir := mcpFirst(env["CLAUDE_CONFIG_DIR"], home)
	managedDir := "/etc/claude-code"
	switch runtime.GOOS {
	case "darwin":
		managedDir = "/Library/Application Support/ClaudeCode"
	case "windows":
		managedDir = filepath.Join(mcpFirst(env["ProgramFiles"], `C:\Program Files`), "ClaudeCode")
	}
	for _, path := range []string{filepath.Join(configDir, ".claude.json"), filepath.Join(managedDir, "managed-mcp.json")} {
		config, err := readMcpClaudeJSON(path, home, cwd, true)
		if err != nil {
			return nil, err
		}
		add(config, true)
		projects, _ := config["projects"].(map[string]any)
		for path, project := range projects {
			raw, _ := project.(map[string]any)
			rel, err := filepath.Rel(filepath.FromSlash(path), cwd)
			present := err == nil && filepath.IsLocal(rel)
			add(raw, present)
			if names, _ := raw["disabledMcpServers"].([]any); present {
				for _, name := range names {
					if name, ok := name.(string); ok {
						off = append(off, name)
					}
				}
			}
		}
	}
	for path := cwd; ; path = filepath.Dir(path) {
		if config, err := readMcpClaudeJSON(filepath.Join(path, ".mcp.json"), home, cwd, true); err == nil {
			add(config, true)
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		var sources []string
		if value, ok := strings.CutPrefix(arg, "--mcp-config="); ok {
			sources = []string{value}
		} else if arg == "--mcp-config" {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				sources = append(sources, args[i])
			}
		}
		for _, source := range sources {
			config, err := readMcpClaudeJSON(source, home, cwd, false)
			if err != nil {
				return nil, err
			}
			add(config, true)
		}
	}
	for _, name := range off {
		if servers[name] != nil {
			servers[name] = json.RawMessage(`{"enabled":false}`)
		}
	}
	return servers, nil
}

func writePiMcpExtension(cfg c.ProviderInstanceConfig, cwd string, env map[string]string, records []mcpManagedRecord, bindings map[string]mcpSessionBinding, replaced []string) (string, string, error) {
	install := ""
	err := providers.LaunchProviderProcess(cfg.BinaryPath, cwd, probeEnvironmentEntries(env), func(binary providers.Launch) error {
		resolved, err := realpath.Resolve(binary.Program())
		if err != nil {
			return err
		}
		dir := filepath.Dir(resolved)
		for {
			data, err := os.ReadFile(filepath.Join(dir, "package.json"))
			var manifest struct{ Name, Version string }
			if err == nil && json.Unmarshal(data, &manifest) == nil && manifest.Name == "@earendil-works/pi-coding-agent" {
				if !mcpPiVersion.MatchString(manifest.Version) {
					return mcpError("MCP_INTERFACE_UNAVAILABLE")
				}
				install = dir
				return nil
			}
			if filepath.Dir(dir) == dir {
				break
			}
			dir = filepath.Dir(dir)
		}
		return mcpError("MCP_INTERFACE_UNAVAILABLE")
	})
	if err != nil {
		return "", "", err
	}
	agentDir := piAgentDir(env)
	module := func(path string) string {
		absolute := filepath.Join(install, path)
		if _, err := os.Stat(absolute); err != nil {
			return ""
		}
		filePath := filepath.ToSlash(absolute)
		if !strings.HasPrefix(filePath, "/") {
			filePath = "/" + filePath
		}
		return mcpJSON((&url.URL{Scheme: "file", Path: filePath}).String())
	}
	mcp, loader, oauth, credentialStore :=
		module("dist/extensions/mcp/index.js"), module("dist/extensions/mcp/config.js"),
		module("dist/extensions/mcp/oauth.js"), module("dist/core/auth-storage.js")
	if mcp == "" || loader == "" || oauth == "" || credentialStore == "" {
		return "", "", mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	var entries []map[string]any
	for _, record := range records {
		b := bindings[record.ID]
		enabled, _ := record.provider(cfg.InstanceID)
		config := map[string]any{"type": "http", "url": b.address, "headers": mcpSessionHeaders(b), "enabled": enabled}
		if b.command != nil {
			config = map[string]any{"command": b.command[0], "args": b.command[1:], "enabled": true, "timeout": mcpCommandPatience.Seconds()}
		}
		entry := map[string]any{"name": b.name, "alias": b.preferred, "config": config}
		if record.Plugin != "" {
			config["timeout"] = mcpToolPatience.Seconds() // A call may wait for the user.
		}
		entries = append(entries, entry)
	}
	script := fmt.Sprintf(`
import { createMcpExtension } from %s;
import { loadMcpConfig } from %s;
import { McpOAuthCredentialStore } from %s;
import { FileAuthStorageBackend } from %s;
const agentDir = %s;
const bindings = %s;
const replaced = new Set(%s);
export default createMcpExtension({
  loadConfig(ctx) {
    const loaded = loadMcpConfig({ agentDir, cwd: ctx.cwd, projectTrusted: ctx.isProjectTrusted() });
    const used = new Set([...loaded.servers.map(server => server.name), ...bindings.map(b => b.name)]);
    const preferred = new Set(bindings.map(b => b.alias));
    return { ...loaded, servers: [
      ...loaded.servers.filter(server => !replaced.has(server.name) && !bindings.some(b => b.name === server.name)),
      ...bindings.sort((a,b) => a.name < b.name ? -1 : 1).map(b => {
        let name = b.alias;
        for (let i = 2; used.has(name); i++) {
          const suffix = '_' + i;
          name = b.alias.slice(0, 64 - suffix.length) + suffix;
          if (preferred.has(name)) used.add(name);
        }
        used.add(name);
        return { name, config: b.config, source: 'Hearth', scope: 'extension' };
      }),
    ]};
  },
  credentials: new McpOAuthCredentialStore(new FileAuthStorageBackend(%s), agentDir),
  logPath: %s,
});
`, mcp, loader, oauth, credentialStore, mcpJSON(agentDir), mcpJSON(entries), mcpJSON(append([]string{}, replaced...)), mcpJSON(filepath.Join(agentDir, "mcp-auth.json")), mcpJSON(filepath.Join(agentDir, "mcp.log")))
	dir, err := os.MkdirTemp("", "hearth-mcp-")
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(dir, "mcp.mjs")
	if err = os.WriteFile(path, []byte(script), 0600); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, path, nil
}

var mcpPiVersion = regexp.MustCompile(`^(?:1\.(?:[2-9]|[1-9][0-9]+)|[2-9][0-9]*\.[0-9]+|1[0-9]+\.[0-9]+)\.[0-9]+`)

func piAgentDir(env map[string]string) string {
	return mcpFirst(env["PI_CODING_AGENT_DIR"], filepath.Join(env["HOME"], ".pi", "agent"))
}

// piServers lists the MCP servers of Pi. A file it cannot read has none for Pi
// either.
func piServers(cwd string, env map[string]string) mcpEntries {
	servers := mcpEntries{}
	for _, file := range []string{filepath.Join(piAgentDir(env), "mcp.json"), filepath.Join(cwd, ".pi", "mcp.json")} {
		doc, err := readMcpDocument(file, "mcpServers", false)
		if err != nil {
			continue
		}
		for name, entry := range doc.entries {
			// A project can turn off a server without repeating where it is.
			if address, command := mcpEntryTarget(entry); address == "" && len(command) == 0 && mcpServerEnabled(entry) && servers[name] != nil {
				continue
			}
			servers[name] = entry
		}
	}
	return servers
}

// codexPluginServers lists the MCP servers that plugins installed in a Codex
// home declare. Those of plugins that are turned off are there too, as not
// enabled: avoiding one name too many costs nothing. Codex itself cannot load a
// plugin whose files are unreadable, so those are skipped.
func codexPluginServers(home string) mcpEntries {
	servers := mcpEntries{}
	var settings struct {
		Plugins map[string]struct{ Enabled *bool }
	}
	if raw, err := os.ReadFile(filepath.Join(home, "config.toml")); err == nil {
		_ = toml.Unmarshal(raw, &settings)
	}
	// Plugins are kept as cache/<marketplace>/<plugin>/<version>.
	cache := filepath.Join(home, "plugins", "cache")
	roots, _ := fs.Glob(os.DirFS(cache), "*/*/*")
	for _, root := range roots {
		parts := strings.Split(root, "/")
		enabled := settings.Plugins[parts[1]+"@"+parts[0]].Enabled
		on := enabled == nil || *enabled
		add := func(entries map[string]any) {
			for name, value := range entries {
				entry, _ := value.(map[string]any)
				if entry == nil {
					entry = map[string]any{}
				}
				if !on {
					entry["enabled"] = false
				}
				servers[name] = json.RawMessage(mcpJSON(entry))
			}
		}
		read := func(path string) map[string]any {
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() > maxMcpDocument {
				return nil
			}
			raw, err := os.ReadFile(path)
			var document map[string]any
			if err != nil || json.Unmarshal(raw, &document) != nil {
				return nil
			}
			return document
		}
		addFile := func(path string) {
			document := read(path)
			if entries, ok := document["mcpServers"].(map[string]any); ok {
				document = entries
			}
			add(document)
		}
		dir := filepath.Join(cache, root)
		addFile(filepath.Join(dir, ".mcp.json"))
		switch entries := read(filepath.Join(dir, ".codex-plugin", "plugin.json"))["mcpServers"].(type) {
		case string:
			if filepath.IsLocal(entries) {
				addFile(filepath.Join(dir, entries))
			}
		case map[string]any:
			add(entries)
		}
	}
	return servers
}
