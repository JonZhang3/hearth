package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Hearth gives each Provider it starts the hooks that report its activity,
// in that launch's arguments or environment. A Provider's own configuration
// stays the user's, so a CLI started from a plain shell reports nothing.

// codexSessionFlags is the source Codex names for hooks set with --config. On
// Windows it places that name on drive C, wherever Windows itself is.
func codexSessionFlags() string {
	if runtime.GOOS == "windows" {
		return `C:\<session-flags>\config.toml`
	}
	return "/<session-flags>/config.toml"
}

// codexLaunchEvents name the session of a Codex Terminal and say what its
// agent answered or asks for. The TUI reports its activity in its output
// (terminalStatusOSC); these events do not change it.
var codexLaunchEvents = [][2]string{{"SessionStart", "session_start"}, {"PermissionRequest", "permission_request"}, {"Stop", "stop"}}

// attachLaunch adds the hooks to one Terminal's Provider launch. It must run
// after every other change to the launch's arguments and environment.
func (h *AgentHooks) attachLaunch(kind, cwd string, launch *mcpLaunch, env map[string]string) error {
	if !h.active() {
		return nil
	}
	switch kind {
	case "codex":
		command, err := h.codexCommand()
		if err != nil {
			return err
		}
		launch.codex = append(launch.codex, codexHookOverrides(command)...)
	case "claude":
		hook, err := h.claudeHook()
		if err != nil {
			return err
		}
		if err := launch.editClaudeSettings(cwd, env, func(settings map[string]any) { addClaudeHooks(settings, hook) }); err != nil {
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
	case "antigravity":
		folder, err := h.antigravityFolder()
		if err != nil {
			return err
		}
		launch.arguments = append(slices.Clone(launch.arguments), "--add-dir", folder)
		// It asks the terminal first whether it takes reports, which gets no answer.
		env["AGY_CLI_OSC7501"] = "on"
	case "grok":
		// Hooks would make it ask whether the user trusts the folder. It takes an
		// ID for a new session instead, and answers in its output.
		launch.arguments = nameGrokSession(launch.arguments)
		if runtime.GOOS == "windows" {
			// There it does not ask whether the terminal takes its reports, and an
			// answer would not reach it. It reports to a terminal that sets this.
			env["REX_BLOCK"] = "hearth"
		}
	}
	return nil
}

// antigravityFolder holds the hooks and the browser of Antigravity's Terminals. It
// has no launch setting for hooks or MCP servers, but reads those of each folder in
// its workspace. The folder is the same for all Terminals, so it holds no secret. Its TUI
// reports its activity in its output (terminalStatusOSC); the hooks name its
// session. SessionStart runs only for a new one, with its first message, so Stop
// names one that the user resumed.
//
// A session remembers the folder, also outside Hearth, where the hook and
// the browser do nothing.
func (h *AgentHooks) antigravityFolder() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	var command string
	if runtime.GOOS == "windows" {
		command = `@"` + executable + `" ` + AgentHookMode + " antigravity"
	} else {
		script, err := h.commandScript("antigravity")
		if err != nil {
			return "", err
		}
		command = hookCommand(script)
	}
	hook := []any{map[string]any{"type": "command", "command": command, "timeout": 10}}
	folder := filepath.Join(h.root, "antigravity")
	files := antigravityBrowserFiles(folder, executable)
	files["hooks.json"] = mcpJSON(map[string]any{hookMarker: map[string]any{"SessionStart": hook, "Stop": hook}})
	files["rules/hearth.md"] = antigravityFolderRule(folder)
	h.installMu.Lock()
	defer h.installMu.Unlock()
	for name, content := range files {
		if err := writeChangedFile(filepath.Join(folder, ".agents", filepath.FromSlash(name)), content); err != nil {
			return "", err
		}
	}
	return folder, nil
}

// claudeHook is the hook each event of a Claude launch runs. Claude passes a
// command without arguments to Git Bash or PowerShell, and starts one with
// arguments itself.
func (h *AgentHooks) claudeHook() (map[string]any, error) {
	hook := map[string]any{"type": "command", "timeout": 10}
	if runtime.GOOS == "windows" {
		executable, err := os.Executable()
		hook["command"], hook["args"] = executable, []any{AgentHookMode, "claude"}
		return hook, err
	}
	script, err := h.commandScript("claude")
	hook["command"] = hookCommand(script)
	return hook, err
}

func (h *AgentHooks) codexCommand() (string, error) {
	if runtime.GOOS == "windows" {
		executable, err := os.Executable()
		return codexWindowsCommand(executable), err
	}
	script, err := h.commandScript("codex")
	return hookCommand(script), err
}

// codexWindowsCommand spells the hook for both shells Codex may run it in.
// PowerShell cannot start a quoted path without an operator that cmd refuses,
// so cmd starts it: `--%` passes the rest on as written, and cmd ignores it.
// The `@` keeps cmd from removing the quotes.
func codexWindowsCommand(executable string) string {
	return windowsSystemProgram("cmd.exe") + ` --% /d /v:off /c @"` + executable + `" ` + AgentHookMode + " codex"
}

// commandScript is the script Claude and Codex hooks run outside Windows. Codex
// trusts a hook by its command, so the script keeps one path.
func (h *AgentHooks) commandScript(kind string) (string, error) {
	path := filepath.Join(h.root, nativeCommandFilename(kind))
	h.installMu.Lock()
	defer h.installMu.Unlock()
	return path, reconcileHookAsset(path, nativeCommandMarker, []byte(nativeCommandScript(kind)))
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
		key := fmt.Sprintf("%s:%s:0:0", codexSessionFlags(), event[1])
		trust = append(trust, fmt.Sprintf("%s={trusted_hash=%s}", mcpJSON(key), mcpJSON(nativeCodexTrustHash(event[1], command, 10))))
	}
	// A dotted key would split the source path at its file extension.
	return append(overrides, "hooks.state={"+strings.Join(trust, ",")+"}")
}

// addClaudeHooks adds hook to the events Claude reports, after the hooks the
// user's settings already have. Hooks of a shape Claude would refuse are left
// as they are, so Claude says why.
func addClaudeHooks(settings map[string]any, hook map[string]any) {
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
		hooks[event] = append(entries, map[string]any{"hooks": []any{hook}})
	}
	settings["hooks"] = hooks
}
