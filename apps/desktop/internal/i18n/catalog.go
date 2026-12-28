// Package i18n provides typed native messages generated from the product catalogs.
package i18n

import (
	"embed"
	"io/fs"
	"runtime"
	"strings"
	"time"

	native "github.com/egoist/mygo/i18n"
	_ "github.com/egoist/mygo/locales/ja"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"
)

//go:generate go run ./cmd/generate
//go:embed catalogs/*.json
var files embed.FS
var catalog = loadCatalog()

// systemCatalog reads the catalogs in the words of the system it runs on. They
// are written in those of macOS.
type systemCatalog struct {
	fs.FS
	goos string
}

// ReadFile returns a catalog with the system's own name for its Trash. A name is
// replaced wherever it stands, so the catalogs use it for nothing else. The space
// before the English one keeps the message keys that contain it.
func (p systemCatalog) ReadFile(name string) ([]byte, error) {
	raw, err := fs.ReadFile(p.FS, name)
	if err != nil {
		return nil, err
	}
	var words []string
	switch p.goos {
	case "windows":
		words = []string{"废纸篓", "回收站", "垃圾桶", "資源回收筒", " Trash", " Recycle Bin"}
	case "linux":
		words = []string{"废纸篓", "回收站"}
	}
	return []byte(strings.NewReplacer(words...).Replace(string(raw))), nil
}

func loadCatalog() *native.Catalog {
	root, err := fs.Sub(files, "catalogs")
	if err != nil {
		panic(err)
	}
	result, err := native.NewCatalog(systemCatalog{root, runtime.GOOS}, "en")
	if err != nil {
		panic(err)
	}
	native.Register(result)
	return result
}

// Translator uses the same locale selected for MyGo controls and native menus.
type Translator struct{ Locale string }

var terminalDefaultNames = func() map[string]bool {
	names := make(map[string]bool)
	for _, locale := range catalog.Languages() {
		names[Translator{Locale: locale}.TerminalName()] = true
	}
	return names
}()

// IsDefaultTerminalName recognizes the translated defaults saved by older builds.
func IsDefaultTerminalName(name string) bool {
	return terminalDefaultNames[name]
}

// LiveTurnElapsed describes a running turn, including its first second.
func (t Translator) LiveTurnElapsed(d time.Duration) string {
	return t.ChatWorkingFor(t.turnDuration(max(0, d)))
}

// TurnElapsed reports completed units, omitting subsecond durations and seconds after an hour.
func (t Translator) TurnElapsed(d time.Duration) string {
	if d < time.Second {
		return ""
	}
	return t.ChatElapsedLabel(t.turnDuration(d))
}

// Elapsed is a bare duration, in at most two units.
func (t Translator) Elapsed(d time.Duration) string { return t.turnDuration(max(0, d)) }

func (t Translator) turnDuration(d time.Duration) string {
	seconds := int(d / time.Second)
	var major, minor string
	switch {
	case d >= time.Hour:
		major = t.ChatElapsedHours(seconds / 3600)
		if m := seconds / 60 % 60; m != 0 {
			minor = t.ChatElapsedMinutes(m)
		}
	case d >= time.Minute:
		major = t.ChatElapsedMinutes(seconds / 60)
		if sec := seconds % 60; sec != 0 {
			minor = t.ChatElapsedSeconds(sec)
		}
	default:
		major = t.ChatElapsedSeconds(seconds)
	}
	if minor != "" {
		major = t.ChatElapsedPair(major, minor)
	}
	return major
}

// TerminalExternalFileReopen explains how to renew an external file's access.
func (t Translator) TerminalExternalFileReopen() string {
	switch t.Locale {
	case "zh-CN", "zh-Hans":
		return "请从终端链接重新打开此文件。"
	case "zh-TW", "zh-HK", "zh-Hant":
		return "請從終端連結重新開啟此檔案。"
	case "ja":
		return "ターミナルのリンクからこのファイルを開き直してください。"
	default:
		return "Open this file again from its Terminal link."
	}
}

// ProjectIconName resolves the contract's closed icon catalog using the source key.
func (t Translator) ProjectIconName(name string) string {
	return catalog.Format(t.Locale, "navigation.projectIcon.names."+name, nil)
}

// ProjectIconColor resolves the contract's closed color catalog using the source key.
func (t Translator) ProjectIconColor(name string) string {
	return catalog.Format(t.Locale, "navigation.projectIcon.colors."+name, nil)
}

// ReasoningEffortLabel preserves arbitrary Provider variants when no translated
// semantic effort key exists, as the original picker does with defaultValue.
func (t Translator) ReasoningEffortLabel(value string) string {
	key := "settings.reasoningEffortLevels." + value
	if _, _, ok := catalog.Message(t.Locale, key); !ok {
		return value
	}
	return catalog.Format(t.Locale, key, nil)
}

// ChatPermissionLabel uses the original permission vocabulary and descriptions.
func (t Translator) ChatPermissionLabel(mode string) (string, string) {
	keys := map[string]string{"codex-default": "codex.default", "codex-auto-review": "codex.autoReview", "codex-full-access": "codex.full", "claude-default": "claude.default", "claude-accept-edits": "claude.acceptEdits", "claude-auto": "claude.auto", "claude-bypass": "claude.bypass", "antigravity-default": "antigravity.default", "antigravity-accept-edits": "antigravity.acceptEdits", "antigravity-auto": "antigravity.auto", "grok-default": "grok.default", "grok-auto": "grok.auto", "grok-always-approve": "grok.alwaysApprove"}
	key, ok := keys[mode]
	if !ok {
		return mode, ""
	}
	return catalog.Format(t.Locale, "chat.permission."+key, nil), catalog.Format(t.Locale, "chat.permission."+key+"Description", nil)
}

// ClonePhaseLabel resolves only a validated contract phase from Runtime progress.
func (t Translator) ClonePhaseLabel(phase string) string {
	return catalog.Format(t.Locale, "clonePhase."+phase, nil)
}

// SettingsMcpError resolves allowlisted Runtime errors without displaying raw provider output.
func (t Translator) SettingsMcpError(code string) string {
	switch code {
	case "MCP_ASSOCIATION_FAILED", "MCP_AUTH_REQUIRED", "MCP_CONFIG_INVALID", "MCP_EDIT_CONFLICT",
		"MCP_EDIT_EXPIRED", "MCP_ENV_MISSING", "MCP_EXECUTABLE_NOT_FOUND", "MCP_FIELDS_UNSUPPORTED",
		"MCP_FORM_INVALID", "MCP_IMPORT_FIELDS", "MCP_IMPORT_SINGLE", "MCP_INTERFACE_UNAVAILABLE",
		"MCP_LIMIT_EXCEEDED", "MCP_NAME_EXISTS", "MCP_NAME_RESERVED", "MCP_OPERATION_FAILED",
		"MCP_PROVIDER_MISSING", "MCP_SECURE_STORAGE_UNAVAILABLE", "MCP_TRANSPORT_IMMUTABLE":
		return catalog.Format(t.Locale, "settings.mcp.errors."+code, nil)
	default:
		return t.SettingsMcpErrorsMCPOPERATIONFAILED()
	}
}

// SSHKeyLabel localizes the status or phase carried by a passwordless event.
func (t Translator) SSHKeyLabel(group, value string) string {
	return catalog.Format(t.Locale, "ssh.passwordless."+group+"."+value, nil)
}

// ShortcutCommand resolves a command label by its stable ID, as the original
// settings page does with the dotted ID turned into one catalog key.
func (t Translator) ShortcutCommand(id string) string {
	key := "shortcuts.commands." + strings.ReplaceAll(id, ".", "_")
	if _, _, ok := catalog.Message(t.Locale, key); !ok {
		return id
	}
	return catalog.Format(t.Locale, key, nil)
}

// ShortcutScope resolves a shortcut scope label.
func (t Translator) ShortcutScope(scope string) string {
	return catalog.Format(t.Locale, "shortcuts.scopes."+scope, nil)
}
