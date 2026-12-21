package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const hookMarker = "hearth-agent-session"
const hookCommandTag = " # " + hookMarker

//go:embed assets/agent-opencode.js
var nativeOpenCodePlugin []byte

//go:embed assets/agent-pi.ts
var nativePiExtension []byte

//go:embed assets/agent-spool.js
var hookSpoolWriter []byte

//go:embed assets/agent-hook.ps1
var windowsHook string

func nativeCommandFilename(kind string) string {
	suffix := ".sh"
	if runtime.GOOS == "windows" {
		suffix = ".ps1"
	}
	return "hearth-agent-session-" + kind + suffix
}

func nativeCommandMarker(filename string) string {
	if filepath.Ext(filename) == ".ps1" {
		return "# " + hookMarker + "\n"
	}
	return "#!/bin/sh\n# " + hookMarker + "\n"
}

func hookTarget(kind string, env map[string]string, home, cwd string) agentHookTarget {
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
	return agentHookTarget{kind, filepath.Clean(ExpandProviderHome(value, home, cwd))}
}

// RemoveInstalled takes out the hooks earlier releases of this installation
// wrote into Provider configuration, at every location they recorded, then
// forgets them: launches now carry their own, and both would report every
// event. A failed removal is retried at the next start.
func (h *AgentHooks) RemoveInstalled(ctx context.Context) error {
	path := filepath.Join(h.root, "targets.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var targets []agentHookTarget
	if err := json.Unmarshal(raw, &targets); err != nil {
		// It is the only record of where those hooks are: kept, so the user
		// or a later release can still remove them. Any Provider may still
		// have them.
		h.keepInstalled(agentHookKinds...)
		return fmt.Errorf("unreadable %s: %w", path, err)
	}
	var result error
	for _, target := range targets {
		if !validHookKind(target.Kind) || !filepath.IsAbs(target.Directory) {
			continue
		}
		err := ctx.Err()
		if err == nil {
			err = h.uninstall(target)
		}
		if err != nil {
			h.keepInstalled(target.Kind)
			result = errors.Join(result, err)
		}
	}
	if result != nil {
		return result
	}
	return os.Remove(path)
}

// keepInstalled notes Providers whose hooks this installation could not
// remove. Their Terminals report through those hooks alone: hooks passed at
// launch as well would report every event twice.
func (h *AgentHooks) keepInstalled(kinds ...string) {
	h.installMu.Lock()
	defer h.installMu.Unlock()
	if h.installed == nil {
		h.installed = map[string]bool{}
	}
	for _, kind := range kinds {
		h.installed[kind] = true
	}
}

// uninstall removes what this installation registered where it recorded it.
// Left there, an OpenCode plugin or Pi extension would load beside the one
// each launch passes and report every event twice. Those files have one name
// for every installation: another one that still uses them writes them again
// when it starts.
func (h *AgentHooks) uninstall(target agentHookTarget) error {
	switch target.Kind {
	case "opencode":
		return removeHookAsset(filepath.Join(target.Directory, "plugins", hookMarker+".js"))
	case "pi":
		return removeHookAsset(filepath.Join(target.Directory, "extensions", hookMarker+".ts"))
	case "claude", "codex":
		return h.removeCommandHooks(target)
	}
	return nil
}

// removeHookAsset removes a file Hearth wrote, and leaves one it did not.
func removeHookAsset(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(raw, []byte("// "+hookMarker+"\n")) {
		return nil
	}
	return os.Remove(path)
}

func reconcileHookAsset(path, marker string, data []byte) error {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("Native hook path already belongs to another integration: %s", path)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := os.ReadFile(path)
	if err == nil && !bytes.HasPrefix(raw, []byte(marker)) {
		return fmt.Errorf("Native hook path already belongs to another integration: %s", path)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Equal(raw, data) {
		return nil
	}
	return writeHookFile(path, data)
}

// Codex reports neither approved tool runs nor interrupted turns through
// Stop, so PostToolUse and Interrupt keep the pane from looking stuck.
var nativeCodexEvents = [][2]string{{"SessionStart", "session_start"}, {"UserPromptSubmit", "user_prompt_submit"}, {"PermissionRequest", "permission_request"}, {"PreToolUse", "pre_tool_use"}, {"PostToolUse", "post_tool_use"}, {"SubagentStart", "subagent_start"}, {"SubagentStop", "subagent_stop"}, {"Interrupt", "interrupt"}, {"Stop", "stop"}, {"SessionEnd", "session_end"}}
var nativeClaudeEvents = []string{"SessionStart", "UserPromptSubmit", "PermissionRequest", "PreToolUse", "PostToolUse", "PostToolUseFailure", "Notification", "SubagentStart", "SubagentStop", "Stop", "StopFailure", "SessionEnd"}

// removeCommandHooks removes the commands this installation registered, with
// the trust Codex keeps for them. Another installation's commands run its own
// script, and that installation still relies on them.
func (h *AgentHooks) removeCommandHooks(target agentHookTarget) error {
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
	filename := nativeCommandFilename(target.Kind)
	// Earlier releases registered the same script without the tag.
	legacyCommand := hookCommand(filepath.Join(h.root, filename))
	command := legacyCommand + hookCommandTag
	owned := func(candidate string) bool { return candidate == command || candidate == legacyCommand }
	events := nativeClaudeEvents
	labels := map[string]string{}
	if target.Kind == "codex" {
		events = make([]string, 0, len(nativeCodexEvents))
		for _, event := range nativeCodexEvents {
			events = append(events, event[0])
			labels[event[0]] = event[1]
		}
	}
	changed := false
	removedHashes := map[string]map[string]bool{}
	for _, event := range events {
		var entries []json.RawMessage
		if value := hooks[event]; value != nil && json.Unmarshal(value, &entries) != nil {
			return fmt.Errorf("Invalid %s agent hook list in %s", event, path)
		}
		kept := make([]json.RawMessage, 0, len(entries))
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
				if json.Unmarshal(candidate, &row) != nil || !owned(row.Command) {
					remaining = append(remaining, candidate)
					continue
				}
				if label := labels[event]; label != "" {
					if removedHashes[label] == nil {
						removedHashes[label] = map[string]bool{}
					}
					// Earlier releases registered every event with this timeout.
					removedHashes[label][nativeCodexTrustHash(label, row.Command, 10)] = true
				}
			}
			switch {
			case len(remaining) == len(commands):
				kept = append(kept, entry)
				continue
			case len(remaining) > 0:
				definition["hooks"], _ = json.Marshal(remaining)
				next, _ := json.Marshal(definition)
				kept = append(kept, next)
			}
			removed = true
		}
		if !removed {
			continue
		}
		changed = true
		if len(kept) == 0 {
			// Leave no empty list behind where Hearth was the only hook.
			delete(hooks, event)
			continue
		}
		hooks[event], _ = json.Marshal(kept)
	}
	if target.Kind == "codex" {
		if err := removeNativeCodexTrust(filepath.Join(target.Directory, "config.toml"), path, command, removedHashes); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	if len(hooks) == 0 {
		delete(config, "hooks")
	} else {
		config["hooks"], _ = json.Marshal(hooks)
	}
	next, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return writeHookFile(path, append(next, '\n'))
}

func nativePowerShellPrefix() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return `"` + filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe") + `" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "`
}

func hookCommand(path string) string {
	if filepath.Ext(path) == ".ps1" {
		return nativePowerShellPrefix() + path + `"`
	}
	return "/bin/sh '" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
}

func nativeCommandScript(kind string) string {
	if runtime.GOOS == "windows" {
		reply := ""
		if kind == "claude" {
			reply = "[Console]::Out.WriteLine('{}')"
		}
		return strings.NewReplacer("__AGENT__", kind, "__REPLY__", reply).Replace(windowsHook)
	}
	reply := ""
	if kind == "claude" {
		reply = "printf '{}\\n'\n"
	}
	return "#!/bin/sh\n# " + hookMarker + "\n" + reply +
		`[ -n "$HEARTH_AGENT_SESSION_TOKEN" ] || exit 0
[ -n "$HEARTH_AGENT_SESSION_ENDPOINT" ] || exit 0
LC_ALL=C
export LC_ALL
payload=$(command -p head -c 131073)
[ "${#payload}" -le 131072 ] || exit 0
status=$(printf '%s' "$payload" | command -p curl -q -sS -o /dev/null -w '%{http_code}' --noproxy '*' --connect-timeout 0.25 --max-time 1 -X POST "$HEARTH_AGENT_SESSION_ENDPOINT/hook/` + kind + `" -H 'Content-Type: application/json' -H "X-Hearth-Agent-Session-Token: $HEARTH_AGENT_SESSION_TOKEN" --data-binary @- 2>/dev/null)
case "$status" in 000|408|429|5??) ;; *) exit 0 ;; esac
dir=$HEARTH_AGENT_SESSION_SPOOL_DIR
[ -n "$dir" ] && [ -d "$dir" ] || exit 0
set -- "$dir"/*
[ "$#" -lt 1024 ] || exit 0
size=$(command -p du -sk "$dir" 2>/dev/null) || exit 0
[ "${size%%[[:space:]]*}" -le 4992 ] || exit 0
umask 077
tmp=$(command -p mktemp "$dir/.pending-XXXXXXXX") || exit 0
trap 'command -p rm -f "$tmp"' EXIT
printf '%s' "$payload" > "$tmp" && command -p mv "$tmp" "$dir/` + kind + `-${tmp##*-}"
exit 0
`
}

// nativeCodexTrustHash is the hash Codex records when the user trusts one
// command hook, with the timeout Codex enforces for its event.
func nativeCodexTrustHash(event, command string, timeout int) string {
	value := struct {
		Event string           `json:"event_name"`
		Hooks []map[string]any `json:"hooks"`
	}{event, []map[string]any{{"async": false, "command": command, "timeout": timeout, "type": "command"}}}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	hash := sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n")))
	return "sha256:" + hex.EncodeToString(hash[:])
}

// removeNativeCodexTrust removes the trust records of removed Hearth hooks.
// Other TOML is retained, including the user's trust records.
func removeNativeCodexTrust(path, hooksPath, command string, removedHashes map[string]map[string]bool) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	content := stripNativeCodexTrustBlocks(string(raw), hooksPath, func(label, hash string) bool {
		return hash == nativeCodexTrustHash(label, command, 10) || removedHashes[label][hash]
	})
	content = removeNativeCodexCommandTrust(content, hooksPath, removedHashes)
	if content == string(raw) {
		return nil
	}
	return writeHookFile(path, []byte(content))
}

func writeHookFile(path string, raw []byte) error {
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
