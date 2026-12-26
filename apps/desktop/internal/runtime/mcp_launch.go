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

	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type mcpLaunch struct {
	openCodeAgent   *openCodeAgentBinding
	openCodeBrowser *openCodeAgentBinding
	arguments       []string
	codex           []string
	// codexConfig holds the same overrides as codex, keyed for a thread's
	// config in a shared app-server.
	codexConfig   map[string]any
	cleanup       func()
	expected      map[string]mcpLaunchEndpoint
	nativeNames   *mcpNativeNames
	browserPolicy string
	browserSource browserToolSource
	skills        string // The disabledRevision it applies.
	openCode2     bool   // The CLI to launch is OpenCode 2.
	managed       []string
	// acpServers are the MCP servers for the sessions of an Agent Client Protocol CLI.
	acpServers []map[string]any
	// acpOwn names those of them that are Hearth's.
	acpOwn []string
}

type mcpLaunchEndpoint struct {
	address      string
	enabled      bool
	builtIn      bool
	plugin       bool // A Chat goes on without it.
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
			if !expected.plugin && (requireBuiltIn || !expected.builtIn) {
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
		if expected.plugin {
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

// mcpNameSource reads the names of a Provider's own servers. Where it is nil,
// the Provider's CLI lists them.
type mcpNameSource func() (mcpNativeNames, error)

// mcpNativeNames holds the names a Provider's own MCP servers take.
type mcpNativeNames struct {
	// configured servers have a full entry in the Provider's settings, so a
	// launch can turn one off by name.
	configured map[string]bool
	// plugins may supply these. Codex rejects settings that only turn one
	// off, so a launch just leaves their names alone.
	plugins map[string]bool
}

func (names mcpNativeNames) taken(name string) bool {
	return names.configured[name] || names.plugins[name]
}

func (source mcpNameSource) read(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) (mcpNativeNames, error) {
	if source != nil {
		return source()
	}
	configured, err := mcpLaunchNames(ctx, cfg, cwd, env, args)
	return mcpNativeNames{configured: configured}, err
}

// prepareLaunchScoped adds the managed MCP servers to a launch. One the user set
// up has to work, or the launch fails. Those of plugins are left out instead, so
// that a plugin never keeps a Chat from starting.
func (s *McpSettings) prepareLaunchScoped(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, reserved map[string]bool, scope mcpLaunchScope, source mcpNameSource) (mcpLaunch, error) {
	if s == nil || !s.hasPlugins() || cfg.Kind == "opencode" && cfg.ServerURL != nil {
		return s.prepareLaunchWith(parent, cfg, cwd, env, args, reserved, scope, source, false)
	}
	attempt := maps.Clone(env)
	launch, err := s.prepareLaunchWith(parent, cfg, cwd, attempt, args, reserved, scope, source, true)
	if err == nil {
		maps.Copy(env, attempt)
		return launch, nil
	}
	if parent.Err() != nil {
		return launch, err
	}
	launch.cleanup()
	launch, without := s.prepareLaunchWith(parent, cfg, cwd, env, args, reserved, scope, source, false)
	if without == nil {
		log.Printf("Start %s without the tools of plugins: %v", cfg.Kind, mcpSafeError(err))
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

func (s *McpSettings) prepareLaunchWith(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string, reserved map[string]bool, scope mcpLaunchScope, source mcpNameSource, withPlugins bool) (mcpLaunch, error) {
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
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		if _, ok := record.provider(cfg.InstanceID); ok && (withPlugins || record.Plugin == "") {
			if !mcpAddressUsable(record.Config.URL) || s.checkMcpAlias(cfg.InstanceID, record.Name, record.ID) != nil {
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
			return mcpNativeNames{configured: openCode2ServerNames(mcpFirst(env["HOME"], s.home), cwd, env)}, nil
		}
	}
	native, err := source.read(ctx, cfg, cwd, env, args)
	if err != nil {
		return launch, err
	}
	launch.nativeNames = &native
	names := native.configured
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
		}
	}()
	occupied := map[string]bool{}
	maps.Copy(occupied, names)
	maps.Copy(occupied, native.plugins)
	maps.Copy(occupied, reserved)
	allocateMcpAliases(bindings, occupied)
	launch.expected = map[string]mcpLaunchEndpoint{}
	var directory string
	switch cfg.Kind {
	case "codex":
		for _, record := range records {
			item := bindings[record.ID]
			if launch.codexConfig == nil {
				launch.codexConfig = map[string]any{}
			}
			if names[item.name] {
				launch.codex = append(launch.codex, "mcp_servers."+item.name+".enabled=false")
				launch.codexConfig["mcp_servers."+item.name+".enabled"] = false
				launch.expected[item.name] = mcpLaunchEndpoint{}
			}
			enabled, _ := record.provider(cfg.InstanceID)
			launch.expected[item.alias] = mcpLaunchEndpoint{address: item.address, enabled: enabled, plugin: record.Plugin != ""}
			launch.codex = append(launch.codex, fmt.Sprintf("mcp_servers.%s={enabled=%t,url=%s,http_headers={Authorization=%s}}",
				item.alias, enabled, mcpJSON(item.address), mcpJSON("Bearer "+item.secret)))
			launch.codexConfig["mcp_servers."+item.alias] = map[string]any{"enabled": enabled, "url": item.address, "http_headers": map[string]string{"Authorization": "Bearer " + item.secret}}
		}
	case "claude":
		servers := map[string]any{}
		blocked := []map[string]string{}
		for _, item := range bindings {
			servers[item.alias] = map[string]any{"type": "http", "url": item.address, "headers": mcpSessionHeaders(item)}
			if item.name != "" {
				blocked = append(blocked, map[string]string{"serverName": item.name})
			}
		}
		launch.arguments = append(launch.arguments, "--mcp-config", mcpJSON(map[string]any{"mcpServers": servers}))
		err = launch.editClaudeSettings(cwd, env, func(settings map[string]any) {
			old, _ := settings["deniedMcpServers"].([]any)
			for _, entry := range blocked {
				old = append(old, entry)
			}
			settings["deniedMcpServers"] = old
		})
		if err != nil {
			return launch, err
		}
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
		for _, record := range records {
			item := bindings[record.ID]
			enabled, _ := record.provider(cfg.InstanceID)
			launch.expected[item.alias] = mcpLaunchEndpoint{address: item.address, enabled: enabled, plugin: record.Plugin != ""}
			set(item.alias, map[string]any{"type": "remote", "url": item.address, "headers": mcpSessionHeaders(item), "oauth": false, "enabled": enabled})
			if item.name == "" {
				continue // It replaces no entry of the user's.
			}
			launch.managed = append(launch.managed, item.name)
			var old map[string]any
			if json.Unmarshal(existing.MCP[item.name], &old) != nil || old == nil {
				old = map[string]any{}
			}
			taken := names[item.name] || reserved[item.name]
			if launch.openCode2 && old["type"] == nil {
				// 2.x replaces a server's whole entry, and drops one that
				// only turns it off.
				old = map[string]any{"type": "remote", "url": item.address}
			}
			old["enabled"] = false
			if !launch.openCode2 || taken {
				set(item.name, old)
			}
			if names[item.name] || launch.openCode2 && taken {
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
	case "antigravity":
		for _, record := range records {
			if enabled, _ := record.provider(cfg.InstanceID); enabled {
				item := bindings[record.ID]
				launch.acpServers = append(launch.acpServers, acpServer(item.alias, item.address, mcpSessionHeaders(item)))
			}
		}
	case "pi":
		var extension string
		directory, extension, err = writePiMcpExtension(cfg, cwd, env, records, bindings)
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

func mcpLaunchNames(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) (map[string]bool, error) {
	names := map[string]bool{}
	var command []string
	switch cfg.Kind {
	case "pi":
		return names, nil
	case "claude":
		return readMcpClaudeNames(cwd, env, args)
	case "antigravity":
		return antigravityServerNames(cfg, cwd, env)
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
		var entries []struct{ Name string }
		if json.Unmarshal(output, &entries) != nil || entries == nil {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		for _, entry := range entries {
			names[entry.Name] = true
		}
	} else {
		var config struct{ MCP mcpEntries }
		if json.Unmarshal(output, &config) != nil {
			return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
		}
		for name := range config.MCP {
			names[name] = true
		}
	}
	return names, nil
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
		if file, err = filepath.EvalSymlinks(file); err != nil {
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

func readMcpClaudeNames(cwd string, env map[string]string, args []string) (map[string]bool, error) {
	names := map[string]bool{}
	add := func(config map[string]any) {
		servers, _ := config["mcpServers"].(map[string]any)
		for key := range servers {
			names[key] = true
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
		add(config)
		projects, _ := config["projects"].(map[string]any)
		for _, project := range projects {
			raw, _ := project.(map[string]any)
			add(raw)
		}
	}
	for path := cwd; ; path = filepath.Dir(path) {
		if config, err := readMcpClaudeJSON(filepath.Join(path, ".mcp.json"), home, cwd, true); err == nil {
			add(config)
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
			add(config)
		}
	}
	return names, nil
}

func writePiMcpExtension(cfg c.ProviderInstanceConfig, cwd string, env map[string]string, records []mcpManagedRecord, bindings map[string]mcpSessionBinding) (string, string, error) {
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
	agentDir := env["PI_CODING_AGENT_DIR"]
	if agentDir == "" {
		agentDir = filepath.Join(env["HOME"], ".pi", "agent")
	}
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
		entries = append(entries, map[string]any{"name": b.name, "alias": b.preferred, "url": b.address, "headers": mcpSessionHeaders(b), "enabled": enabled})
	}
	script := fmt.Sprintf(`
import { createMcpExtension } from %s;
import { loadMcpConfig } from %s;
import { McpOAuthCredentialStore } from %s;
import { FileAuthStorageBackend } from %s;
const agentDir = %s;
const bindings = %s;
export default createMcpExtension({
  loadConfig(ctx) {
    const loaded = loadMcpConfig({ agentDir, cwd: ctx.cwd, projectTrusted: ctx.isProjectTrusted() });
    const used = new Set([...loaded.servers.map(server => server.name), ...bindings.map(b => b.name)]);
    const preferred = new Set(bindings.map(b => b.alias));
    return { ...loaded, servers: [
      ...loaded.servers.filter(server => !bindings.some(b => b.name === server.name)),
      ...bindings.sort((a,b) => a.name < b.name ? -1 : 1).map(b => {
        let name = b.alias;
        for (let i = 2; used.has(name); i++) {
          const suffix = '_' + i;
          name = b.alias.slice(0, 64 - suffix.length) + suffix;
          if (preferred.has(name)) used.add(name);
        }
        used.add(name);
        return { name, config: { type: 'http', url: b.url, headers: b.headers, enabled: b.enabled }, source: 'Hearth', scope: 'extension' };
      }),
    ]};
  },
  credentials: new McpOAuthCredentialStore(new FileAuthStorageBackend(%s), agentDir),
  logPath: %s,
});
`, mcp, loader, oauth, credentialStore, mcpJSON(agentDir), mcpJSON(entries), mcpJSON(filepath.Join(agentDir, "mcp-auth.json")), mcpJSON(filepath.Join(agentDir, "mcp.log")))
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

// codexPluginServers names the MCP servers that plugins installed in a Codex
// home declare. It includes plugins that are turned off, as avoiding one name
// too many costs nothing. Codex itself cannot load a plugin whose files are
// unreadable, so those are skipped.
func codexPluginServers(home string) map[string]bool {
	names := map[string]bool{}
	add := func(servers map[string]any) {
		for name := range servers {
			names[name] = true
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
		if servers, ok := document["mcpServers"].(map[string]any); ok {
			document = servers
		}
		add(document)
	}
	// Plugins are kept as cache/<marketplace>/<plugin>/<version>.
	cache := filepath.Join(home, "plugins", "cache")
	roots, _ := fs.Glob(os.DirFS(cache), "*/*/*")
	for _, root := range roots {
		root = filepath.Join(cache, root)
		addFile(filepath.Join(root, ".mcp.json"))
		switch servers := read(filepath.Join(root, ".codex-plugin", "plugin.json"))["mcpServers"].(type) {
		case string:
			if filepath.IsLocal(servers) {
				addFile(filepath.Join(root, servers))
			}
		case map[string]any:
			add(servers)
		}
	}
	return names
}
