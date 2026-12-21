package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
)

// Hearth gives each Provider it starts the hooks that report its activity,
// in that launch's arguments or environment. A Provider's own configuration
// stays the user's, so a CLI started from a plain shell reports nothing.

// codexSessionFlags is the source Codex names for hooks set with --config.
const codexSessionFlags = "/<session-flags>/config.toml"

// codexLaunchEvents name the session of a Codex Terminal and say what its
// agent answered or asks for. The TUI reports its activity in its output
// (codexStatusOSC); these events do not change it.
var codexLaunchEvents = [][2]string{{"SessionStart", "session_start"}, {"PermissionRequest", "permission_request"}, {"Stop", "stop"}}

// attachLaunch adds the hooks to one Terminal's Provider launch. It must run
// after every other change to the launch's arguments and environment.
func (h *AgentHooks) attachLaunch(kind, cwd string, launch *mcpLaunch, env map[string]string) error {
	if !h.active() {
		return nil
	}
	if h.keepsInstalled(kind) {
		return nil
	}
	switch kind {
	case "codex":
		script, err := h.commandScript(kind)
		if err != nil {
			return err
		}
		launch.codex = append(launch.codex, codexHookOverrides(hookCommand(script))...)
	case "claude":
		script, err := h.commandScript(kind)
		if err != nil {
			return err
		}
		if err := launch.editClaudeSettings(cwd, env, func(settings map[string]any) { addClaudeHooks(settings, hookCommand(script)) }); err != nil {
			// Claude refuses settings it cannot read as well, and says why.
			log.Printf("Terminal status hooks skipped: %v", err)
		}
	case "opencode":
		return h.attachOpenCode(env, launch.openCode2)
	case "pi":
		path, err := h.pluginAsset(filepath.Join("pi", hookMarker+".ts"), nativePiExtension)
		if err != nil {
			return err
		}
		launch.arguments = append(launch.arguments, "--extension", path)
	}
	return nil
}

// keepsInstalled tells whether the Provider still has this installation's old
// global hooks, through which its Terminals report instead.
func (h *AgentHooks) keepsInstalled(kind string) bool {
	h.installMu.Lock()
	defer h.installMu.Unlock()
	return h.installed[kind]
}

// commandScript is the script Claude and Codex hooks run. Codex trusts a hook
// by its command, so the script keeps one path.
func (h *AgentHooks) commandScript(kind string) (string, error) {
	filename := nativeCommandFilename(kind)
	path := filepath.Join(h.root, filename)
	h.installMu.Lock()
	defer h.installMu.Unlock()
	return path, reconcileHookAsset(path, nativeCommandMarker(filename), []byte(nativeCommandScript(kind)))
}

func (h *AgentHooks) pluginAsset(name string, plugin []byte) (string, error) {
	path := filepath.Join(h.root, name)
	h.installMu.Lock()
	defer h.installMu.Unlock()
	return path, reconcileHookAsset(path, "// "+hookMarker+"\n", bytes.Join([][]byte{plugin, hookSpoolWriter}, []byte("\n")))
}

// attachOpenCode adds the plugin to the configuration OpenCode reads from its
// environment, which it merges with the user's own files. OpenCode 2 loads a
// package directory by its server.js; 1.x loads the file.
func (h *AgentHooks) attachOpenCode(env map[string]string, v2 bool) error {
	if h.keepsInstalled("opencode") {
		return nil
	}
	plugin, err := h.pluginAsset(filepath.Join("opencode", hookMarker, "server.js"), nativeOpenCodePlugin)
	if err != nil {
		return err
	}
	inline := maskMcpJSONC(openCodeInlineConfig(env))
	if strings.TrimSpace(string(inline)) == "null" { // It reads as no settings.
		inline = []byte("{}")
	}
	// Keep the order: OpenCode applies permission rules as they are written.
	config, err := parseOrderedObject(inline)
	if err != nil {
		return nil // OpenCode refuses it too.
	}
	key, entry := "plugin", json.RawMessage(mcpJSON(plugin))
	if v2 {
		key, entry = "plugins", json.RawMessage(mcpJSON(map[string]string{"package": filepath.Dir(plugin)}))
	}
	var plugins []json.RawMessage
	if listed, ok := config.values[key]; ok && string(listed) != "null" && json.Unmarshal(listed, &plugins) != nil {
		return nil
	}
	config.setValue(key, append(plugins, entry))
	raw, err := config.MarshalJSON()
	if err != nil {
		return err
	}
	env["OPENCODE_CONFIG_CONTENT"] = string(raw)
	return nil
}

// codexHookOverrides are the --config values that register and trust one
// command for codexLaunchEvents, without writing Codex's own files.
func codexHookOverrides(command string) []string {
	overrides := make([]string, 0, len(codexLaunchEvents)+1)
	trust := make([]string, 0, len(codexLaunchEvents))
	for _, event := range codexLaunchEvents {
		overrides = append(overrides, fmt.Sprintf("hooks.%s=[{hooks=[{type=\"command\",command=%s,timeout=10}]}]", event[0], mcpJSON(command)))
		key := fmt.Sprintf("%s:%s:0:0", codexSessionFlags, event[1])
		trust = append(trust, fmt.Sprintf("%s={trusted_hash=%s}", mcpJSON(key), mcpJSON(nativeCodexTrustHash(event[1], command, 10))))
	}
	// A dotted key would split the source path at its file extension.
	return append(overrides, "hooks.state={"+strings.Join(trust, ",")+"}")
}

// addClaudeHooks adds the hook command to the events Claude reports, after
// the hooks the user's settings already have. Hooks of a shape Claude would
// refuse are left as they are, so Claude says why.
func addClaudeHooks(settings map[string]any, command string) {
	hooks, ok := settings["hooks"].(map[string]any)
	if settings["hooks"] == nil {
		hooks, ok = map[string]any{}, true
	}
	if !ok {
		return
	}
	for _, event := range nativeClaudeEvents {
		if _, ok := hooks[event].([]any); hooks[event] != nil && !ok {
			return
		}
	}
	for _, event := range nativeClaudeEvents {
		entries, _ := hooks[event].([]any)
		hooks[event] = append(entries, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": 10}}})
	}
	settings["hooks"] = hooks
}
