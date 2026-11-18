package runtime

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
)

const nativeHookMarker = "hearth-native-agent-session"
const nativeHookCommandTag = " # " + nativeHookMarker

//go:embed assets/native-agent-opencode.js
var nativeOpenCodePlugin []byte

//go:embed assets/native-agent-pi.ts
var nativePiExtension []byte

func nativeHookTarget(kind string, env map[string]string, home, cwd string) nativeAgentHookTarget {
	var key, fallback string
	switch kind {
	case "codex":
		key, fallback = "CODEX_HOME", "~/.codex"
	case "claude":
		key, fallback = "CLAUDE_CONFIG_DIR", "~/.claude"
	case "opencode":
		key, fallback = "OPENCODE_CONFIG_DIR", "~/.config/opencode"
	case "pi":
		key, fallback = "PI_CODING_AGENT_DIR", "~/.pi/agent"
	}
	value := env[key]
	if value == "" {
		value = fallback
		if kind == "opencode" && env["XDG_CONFIG_HOME"] != "" {
			value = filepath.Join(env["XDG_CONFIG_HOME"], "opencode")
		}
	}
	return nativeAgentHookTarget{kind, filepath.Clean(ExpandProviderHome(value, home, cwd))}
}

// Discover uses the same resolved environments as Terminal launches. The
// system targets also cover agents invoked inside a normal shell.
func (h *NativeAgentHooks) Discover(storage *SQLiteStorage, home string) {
	h.discover = func() []nativeAgentHookTarget {
		source := environmentMap()
		var result []nativeAgentHookTarget
		for _, kind := range []string{"codex", "claude", "opencode", "pi"} {
			if _, err := providers.ResolveExecutable(kind, home, probeEnvironmentEntries(source)); err == nil {
				result = append(result, nativeHookTarget(kind, source, home, home))
			}
		}
		configs, _ := storage.ListProviders()
		for _, config := range configs {
			if !config.Enabled || !validNativeHookKind(config.Kind) {
				continue
			}
			env, err := BuildProviderTerminalEnvironment(config, source, nil, home, home)
			if err != nil {
				continue
			}
			if _, err = providers.ResolveExecutable(config.BinaryPath, home, probeEnvironmentEntries(env)); err != nil {
				continue
			}
			result = append(result, nativeHookTarget(config.Kind, env, home, home))
		}
		return result
	}
	// Include prior launch locations even when a Provider has been renamed,
	// disabled or removed since the last run.
	for _, path := range []string{
		filepath.Join(h.root, "targets.json"),
		filepath.Join(filepath.Dir(h.root), "native-agent-hooks", "targets.json"),
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var targets []nativeAgentHookTarget
		if json.Unmarshal(raw, &targets) == nil {
			for _, target := range targets {
				if validNativeHookKind(target.Kind) && filepath.IsAbs(target.Directory) {
					h.targets[target] = true
				}
			}
		}
	}
}

func (h *NativeAgentHooks) saveTargets() error {
	targets := make([]nativeAgentHookTarget, 0, len(h.targets))
	for target := range h.targets {
		targets = append(targets, target)
	}
	raw, err := json.Marshal(targets)
	if err != nil {
		return err
	}
	return writeNativeHookFile(filepath.Join(h.root, "targets.json"), raw)
}

func (h *NativeAgentHooks) reconcile(target nativeAgentHookTarget, enabled bool) error {
	switch target.Kind {
	case "opencode":
		return reconcileNativeHookAsset(filepath.Join(target.Directory, "plugins", nativeHookMarker+".js"), "// "+nativeHookMarker+"\n", nativeOpenCodePlugin, enabled)
	case "pi":
		return reconcileNativeHookAsset(filepath.Join(target.Directory, "extensions", nativeHookMarker+".ts"), "// "+nativeHookMarker+"\n", nativePiExtension, enabled)
	case "claude", "codex":
		return h.reconcileCommandHook(target, enabled)
	}
	return nil
}

func reconcileNativeHookAsset(path, marker string, data []byte, enabled bool) error {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		if enabled {
			return fmt.Errorf("Native hook path already belongs to another integration: %s", path)
		}
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := os.ReadFile(path)
	if err == nil && !bytes.HasPrefix(raw, []byte(marker)) {
		if enabled {
			return fmt.Errorf("Native hook path already belongs to another integration: %s", path)
		}
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !enabled {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return os.Remove(path)
	}
	if bytes.Equal(raw, data) {
		return nil
	}
	return writeNativeHookFile(path, data)
}

var nativeCodexEvents = [][2]string{{"SessionStart", "session_start"}, {"UserPromptSubmit", "user_prompt_submit"}, {"PermissionRequest", "permission_request"}, {"PreToolUse", "pre_tool_use"}, {"Stop", "stop"}}
var nativeClaudeEvents = []string{"SessionStart", "UserPromptSubmit", "PermissionRequest", "PreToolUse", "PostToolUse", "PostToolUseFailure", "SubagentStart", "SubagentStop", "Stop", "StopFailure", "SessionEnd"}

func (h *NativeAgentHooks) reconcileCommandHook(target nativeAgentHookTarget, enabled bool) error {
	configFile := "hooks.json"
	if target.Kind == "claude" {
		configFile = "settings.json"
	}
	path := filepath.Join(target.Directory, configFile)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	config := map[string]json.RawMessage{}
	if err == nil && (json.Unmarshal(raw, &config) != nil || config == nil) {
		return fmt.Errorf("Invalid agent hook configuration: %s", path)
	}
	hooks := map[string]json.RawMessage{}
	if field := config["hooks"]; field != nil && (json.Unmarshal(field, &hooks) != nil || hooks == nil) {
		return fmt.Errorf("Invalid agent hooks map: %s", path)
	}
	filename := "hearth-agent-session-" + target.Kind + ".sh"
	script := filepath.Join(h.root, filename)
	legacyFilename := nativeHookMarker + "-" + target.Kind + ".sh"
	legacyScript := filepath.Join(target.Directory, "native-agent-hooks", legacyFilename)
	command := nativeHookCommand(script) + nativeHookCommandTag
	marker := "#!/bin/sh\n# " + nativeHookMarker + "\n"
	if enabled {
		if err := reconcileNativeHookAsset(script, marker, []byte(nativeCommandScript(target.Kind)), true); err != nil {
			return err
		}
	}
	events := nativeClaudeEvents
	if target.Kind == "codex" {
		events = make([]string, 0, len(nativeCodexEvents))
		for _, event := range nativeCodexEvents {
			events = append(events, event[0])
		}
	}
	changed := false
	positions := map[string]int{}
	legacyHashes := map[string]map[string]bool{}
	for _, event := range events {
		var entries []json.RawMessage
		if value := hooks[event]; value != nil && json.Unmarshal(value, &entries) != nil {
			return fmt.Errorf("Invalid %s agent hook list in %s", event, path)
		}
		kept := make([]json.RawMessage, 0, len(entries)+1)
		removed := false
		for _, entry := range entries {
			var definition map[string]json.RawMessage
			var commands []json.RawMessage
			if json.Unmarshal(entry, &definition) != nil || json.Unmarshal(definition["hooks"], &commands) != nil {
				kept = append(kept, entry)
				continue
			}
			remaining := make([]json.RawMessage, 0, len(commands))
			for _, candidate := range commands {
				var row struct{ Command string }
				if json.Unmarshal(candidate, &row) == nil && (row.Command == command || isNativeHookCommand(row.Command, legacyFilename, filename)) {
					if target.Kind == "codex" && (!enabled || row.Command != command) {
						for _, codexEvent := range nativeCodexEvents {
							if codexEvent[0] == event {
								label := codexEvent[1]
								if legacyHashes[label] == nil {
									legacyHashes[label] = map[string]bool{}
								}
								legacyHashes[label][nativeCodexTrustHash(label, row.Command)] = true
								break
							}
						}
					}
					if _, registered := positions[event]; enabled && !registered && len(commands) == 1 && len(definition) == 1 {
						positions[event] = len(kept)
						remaining = append(remaining, commandHook(command))
						continue
					}
					removed = true
					continue
				}
				remaining = append(remaining, candidate)
			}
			if len(remaining) == len(commands) {
				if len(commands) == 1 && !bytes.Equal(remaining[0], commands[0]) {
					next, _ := json.Marshal(map[string][]json.RawMessage{"hooks": remaining})
					kept = append(kept, next)
				} else {
					kept = append(kept, entry)
				}
			} else if len(remaining) > 0 {
				definition["hooks"], _ = json.Marshal(remaining)
				next, _ := json.Marshal(definition)
				kept = append(kept, next)
			}
		}
		if _, registered := positions[event]; enabled && !registered {
			positions[event] = len(kept)
			entry, _ := json.Marshal(map[string][]json.RawMessage{"hooks": {commandHook(command)}})
			kept = append(kept, entry)
		}
		if !enabled && !removed {
			continue
		}
		next, _ := json.Marshal(kept)
		// Compare event entries before formatting the entire shared config.
		// A healthy registration should not rewrite user formatting on startup.
		var current bytes.Buffer
		if json.Compact(&current, hooks[event]) == nil && bytes.Equal(current.Bytes(), next) {
			continue
		}
		hooks[event] = next
		changed = true
	}
	if target.Kind == "codex" {
		if err := reconcileNativeCodexTrust(filepath.Join(target.Directory, "config.toml"), path, command, positions, legacyHashes); err != nil {
			return err
		}
	}
	if changed {
		config["hooks"], _ = json.Marshal(hooks)
		next, err := json.MarshalIndent(config, "", "  ")
		if err != nil {
			return err
		}
		next = append(next, '\n')
		if !bytes.Equal(next, raw) {
			if err := writeNativeHookFile(path, next); err != nil {
				return err
			}
		}
	}
	return reconcileNativeHookAsset(legacyScript, marker, nil, false)
}

func commandHook(command string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"type": "command", "command": command, "timeout": 10})
	return raw
}

func nativeHookCommand(path string) string {
	return "/bin/sh '" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
}

// Recognize both the shared script and the exact command format from older
// installations, including entries whose former installation was removed.
func isNativeHookCommand(command, legacyFilename, filename string) bool {
	command, tagged := strings.CutSuffix(command, nativeHookCommandTag)
	path, ok := strings.CutPrefix(command, "/bin/sh '")
	if !ok || !strings.HasSuffix(path, "'") {
		return false
	}
	path = strings.ReplaceAll(strings.TrimSuffix(path, "'"), "'\"'\"'", "'")
	dir := filepath.Base(filepath.Dir(path))
	if !filepath.IsAbs(path) || nativeHookCommand(path) != command {
		return false
	}
	if tagged {
		return dir == "agent-hooks" && filepath.Base(path) == filename
	}
	return (dir == "agent-hooks" || dir == "native-agent-hooks") && filepath.Base(path) == legacyFilename
}

func nativeCommandScript(kind string) string {
	reply := ""
	if kind == "claude" {
		reply = "printf '{}\\n'\n"
	}
	return "#!/bin/sh\n# " + nativeHookMarker + "\n" + reply +
		`[ -n "$HEARTH_NATIVE_AGENT_SESSION_TOKEN" ] || exit 0
[ -n "$HEARTH_NATIVE_AGENT_SESSION_ENDPOINT" ] || exit 0
command -p curl -q -fsS --noproxy '*' --connect-timeout 0.25 --max-time 1 -X POST "$HEARTH_NATIVE_AGENT_SESSION_ENDPOINT/hook/` + kind + `" -H 'Content-Type: application/json' -H "X-Hearth-Agent-Session-Token: $HEARTH_NATIVE_AGENT_SESSION_TOKEN" --data-binary @- >/dev/null 2>&1 || true
`
}

func nativeCodexTrustHash(event, command string) string {
	value := struct {
		Event string           `json:"event_name"`
		Hooks []map[string]any `json:"hooks"`
	}{event, []map[string]any{{"async": false, "command": command, "timeout": 10, "type": "command"}}}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	hash := sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n")))
	return "sha256:" + hex.EncodeToString(hash[:])
}

// Only replace this runtime's delimited trust blocks. Other TOML is retained
// including user trust records. The Codex feature flag follows the source.
func reconcileNativeCodexTrust(path, hooksPath, command string, positions map[string]int, legacyHashes map[string]map[string]bool) error {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	content := stripNativeCodexTrustBlocks(string(raw))
	content = removeNativeCodexLegacyTrust(content, hooksPath, legacyHashes)
	if len(positions) > 0 {
		content = enableNativeCodexHooksFeature(content)
		var block strings.Builder
		existing := nativeCodexTrustKeys(content)
		for _, event := range nativeCodexEvents {
			index, ok := positions[event[0]]
			if !ok {
				continue
			}
			key := fmt.Sprintf("%s:%s:%d:0", hooksPath, event[1], index)
			// Codex can save trust records outside our managed block. Preserve
			// its decision and avoid declaring the same TOML table twice.
			if existing[key] {
				continue
			}
			quoted, _ := json.Marshal(key)
			fmt.Fprintf(&block, "[hooks.state.%s]\ntrusted_hash = %q\n", quoted, nativeCodexTrustHash(event[1], command))
		}
		if block.Len() > 0 {
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += "# BEGIN " + nativeHookMarker + "\n" + block.String() + "# END " + nativeHookMarker + "\n"
		}
	}
	if content == string(raw) {
		return nil
	}
	return writeNativeHookFile(path, []byte(content))
}

func writeNativeHookFile(path string, raw []byte) error {
	mode := os.FileMode(0600)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("Refusing to replace non-regular hook file: %s", path)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".hearth-hook-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	_, writeErr := file.Write(raw)
	closeErr := file.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
