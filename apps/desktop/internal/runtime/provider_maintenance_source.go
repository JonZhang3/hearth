package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ResolveProviderUpdateCommand discovers the installation owner without
// executing an update. The package reader must return a validated registry version.
func ResolveProviderUpdateCommand(config c.ProviderInstanceConfig, latestPackageVersion func(string) (string, error)) (*ProviderMaintenanceCommand, error) {
	native := func(subcommand string) *ProviderMaintenanceCommand {
		return updateSourceCommand(config.DisplayName, "native", config.BinaryPath, []string{subcommand}, "native:"+config.Kind+":"+config.BinaryPath+":"+subcommand)
	}
	if config.Kind == "pi" || config.Kind == "antigravity" || config.Kind == "grok" {
		return native("update"), nil
	}
	cwd, env, err := providerCommandEnvironment(ProviderMaintenanceCommand{}, config)
	if err != nil {
		return nil, err
	}
	executable, err := providers.ResolveExecutable(config.BinaryPath, cwd, env)
	if err != nil {
		return nil, nil
	}
	probe := func(command string, args []string) (string, error) {
		output, err := RunProviderMaintenanceCommand(ProviderMaintenanceCommand{Command: command, Args: args}, config, ProviderMaintenanceCommandOptions{Timeout: 4 * time.Second, MaxBuffer: 10 * 1024, WindowsHide: true})
		return output.Stdout, err
	}
	brew := func(ownership []string, args []string) (*ProviderMaintenanceCommand, error) {
		executable, err := providers.ResolveExecutable("brew", cwd, env)
		if err != nil {
			return nil, nil
		}
		prefix, err := probe(executable.Path, []string{"--prefix"})
		if err != nil {
			return nil, err
		}
		normalizePrefix := func(value string) string {
			value = strings.TrimSpace(value)
			if value == "" {
				return ""
			}
			if !filepath.IsAbs(value) {
				value = filepath.Join(cwd, value)
			}
			return normalizeMaintenanceCommandPath(filepath.Clean(value))
		}
		owned := normalizePrefix(ownership[1])
		if prefix = normalizePrefix(prefix); prefix == "" || prefix != owned {
			return nil, nil
		}
		kind := "formula"
		if strings.EqualFold(ownership[2], "Caskroom") {
			kind = "cask"
		}
		command := updateSourceCommand("Homebrew", "homebrew", executable.Path, args, "homebrew:"+owned+":"+kind+":"+strings.ToLower(ownership[3]))
		preview := strings.Join(append([]string{"brew"}, args...), " ")
		command.CommandPreview = &preview
		command.Homebrew = &ProviderMaintenanceHomebrew{Kind: kind, Name: ownership[3]}
		return command, nil
	}
	normalized := normalizeMaintenanceCommandPath(executable.RealPath)
	ownership := maintenanceHomebrewPath.FindStringSubmatch(strings.ReplaceAll(executable.RealPath, `\`, "/"))
	if config.Kind == "opencode" {
		if ownership != nil && strings.EqualFold(ownership[2], "Cellar") && strings.EqualFold(ownership[3], "opencode") {
			// Homebrew's only formula moved to 2.x, which converts the history.
			// Do not take a 1.x installation there under the name of an update.
			if !strings.Contains(normalized, "/cellar/opencode/1.") {
				return brew(ownership, []string{"upgrade", ownership[3]})
			}
			command := updateSourceCommand("Homebrew", "homebrew", "brew", []string{}, "manual:homebrew")
			preview := "brew upgrade " + ownership[3]
			command.ID, command.Direct, command.CommandPreview = "update-manual", false, &preview
			return command, nil
		}
		// Each package stays with its own major version.
		for _, name := range []string{openCode2Package, "opencode-ai"} {
			if manager := maintenanceNodeManager(normalized, name); manager != "" {
				command := packageUpdateSource(config.Kind, manager, name, "")
				command.Package = name
				return command, nil
			}
		}
		installed, err := probe(executable.Path, []string{"--version"})
		if err != nil {
			return nil, err
		}
		name, url := "opencode-ai", "https://opencode.ai/install"
		if openCodeVersion2(&installed) {
			name, url = openCode2Package, "https://opencode.ai/v2/install"
		}
		if strings.Contains(normalized, "/.opencode/bin/opencode") {
			if latestPackageVersion == nil {
				return nil, fmt.Errorf("OpenCode installer discovery requires a package version reader")
			}
			version, err := latestPackageVersion(name)
			if err != nil {
				return nil, err
			}
			// Without Git for Windows only the person can run the script.
			shell, direct := providers.InstallerShell(cwd, env)
			command := updateSourceCommand("OpenCode installer", "standalone", shell, []string{"-s", "--", "--version", version, "--no-modify-path"}, "standalone:opencode:"+executable.RealPath)
			preview := "curl -fsSL " + url + " | bash -s -- --version " + version + " --no-modify-path"
			command.ScriptURL = &url
			command.CommandPreview = &preview
			command.TargetVersion = &version
			if !direct {
				command.ID, command.Direct = "update-manual", false
			}
			return command, nil
		}
		command := native("upgrade")
		command.Package = name
		return command, nil
	}
	if config.Kind == "codex" {
		paths := []string{normalizeMaintenanceCommandPath(executable.Path), normalized}
		contains := func(fragments ...string) bool {
			for _, path := range paths {
				for _, fragment := range fragments {
					if strings.Contains(path, fragment) {
						return true
					}
				}
			}
			return false
		}
		if contains("/packages/standalone/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			value := "~/.codex"
			if config.HomePath != nil && *config.HomePath != "" {
				value = *config.HomePath
			}
			command := updateSourceCommand("Codex installer", "standalone", executable.Path, []string{"update"}, "standalone:codex:"+normalized)
			command.Environment, _ = json.Marshal(map[string]string{"CODEX_HOME": ExpandProviderHome(value, home, cwd)})
			return command, nil
		}
		if contains("/.vite-plus/bin/") {
			return updateSourceCommand("Vite+", "vite-plus", "vp", []string{"i", "-g", "@openai/codex"}, "vite-plus-global:codex"), nil
		}
		if contains("/.bun/bin/", "/bun/install/") {
			return packageUpdateSource(config.Kind, "bun", "@openai/codex@latest", "bun-global:codex"), nil
		}
		if contains("/.local/share/pnpm/", "/library/pnpm/", "/local/share/pnpm/", "/appdata/local/pnpm/", "/pnpm/global/") {
			return packageUpdateSource(config.Kind, "pnpm", "@openai/codex@latest", "pnpm-global:codex"), nil
		}
		prefix := npmMaintenanceGlobalPrefix(executable.RealPath, "@openai/codex")
		if prefix == "" && goruntime.GOOS == "windows" {
			candidate := filepath.Dir(executable.Path)
			if _, err := os.Stat(filepath.Join(candidate, "node_modules", "@openai", "codex", "package.json")); err == nil {
				prefix = candidate
			}
		}
		if prefix != "" {
			return updateSourceCommand("npm", "npm", "npm", []string{"install", "--global", "--prefix", prefix, "--allow-scripts=@openai/codex", "@openai/codex@latest"}, "npm-global:"+normalizeMaintenanceCommandPath(prefix)), nil
		}
		if ownership != nil && strings.EqualFold(ownership[2], "Caskroom") && strings.EqualFold(ownership[3], "codex") {
			return brew(ownership, []string{"upgrade", "--cask", ownership[3]})
		}
		return nil, nil
	}
	if ownership != nil && strings.EqualFold(ownership[2], "Caskroom") && (strings.EqualFold(ownership[3], "claude-code") || strings.EqualFold(ownership[3], "claude-code@latest")) {
		return brew(ownership, []string{"upgrade", "--cask", ownership[3]})
	}
	if manager := maintenanceNodeManager(normalized, "@anthropic-ai/claude-code"); manager != "" {
		tag := maintenanceClaudeReleaseChannel(env)
		command := packageUpdateSource(config.Kind, manager, "@anthropic-ai/claude-code@"+tag, "")
		command.ReleaseTag = &tag
		return command, nil
	}
	if goruntime.GOOS == "windows" {
		// Without a source, winget also asks to accept the terms of the Store.
		// Terms are accepted only by the update, which the person confirms.
		selection := []string{"--id", "Anthropic.ClaudeCode", "--exact", "--source", "winget", "--disable-interactivity"}
		if _, err := probe("winget", append([]string{"list"}, selection...)); err == nil {
			return updateSourceCommand("WinGet", "winget", "winget", append(append([]string{"upgrade"}, selection...), "--accept-source-agreements", "--accept-package-agreements"), "winget:claude-code"), nil
		}
	}
	for _, candidate := range []struct {
		command, manager, preview string
		args                      []string
	}{
		{"dpkg-query", "apt", "sudo apt update && sudo apt upgrade claude-code", []string{"--search", executable.RealPath}},
		{"rpm", "dnf", "sudo dnf upgrade claude-code", []string{"-qf", executable.RealPath, "--queryformat", "%{NAME}"}},
		{"apk", "apk", "sudo apk update && sudo apk upgrade claude-code", []string{"info", "--who-owns", executable.RealPath}},
	} {
		if output, err := probe(candidate.command, candidate.args); err == nil && strings.Contains(strings.ToLower(output), "claude-code") {
			command := updateSourceCommand(candidate.manager, candidate.manager, candidate.manager, []string{}, "manual:"+candidate.manager)
			command.ID = "update-manual"
			command.Direct = false
			command.CommandPreview = &candidate.preview
			return command, nil
		}
	}
	return native("update"), nil
}

var maintenanceHomebrewPath = regexp.MustCompile(`(?i)^(.*)/(Cellar|Caskroom)/([^/]+)/[^/]+/`)
var maintenanceMisePath = regexp.MustCompile(`(?i)/mise/installs/([^/]+)/`)

func normalizeMaintenanceCommandPath(value string) string {
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(value, `\`, "/"), "/"))
}
func npmMaintenanceGlobalPrefix(value, packageName string) string {
	path := strings.ReplaceAll(value, `\`, "/")
	index := strings.Index(strings.ToLower(path), "/lib/node_modules/"+strings.ToLower(packageName)+"/")
	if index < 1 {
		return ""
	}
	prefix := path[:index]
	if strings.Contains(strings.ToLower(prefix), "/node_modules/") {
		return ""
	}
	if match := maintenanceMisePath.FindStringSubmatch(prefix); match != nil && !strings.EqualFold(match[1], "node") {
		return ""
	}
	return prefix
}
func maintenanceNodeManager(path, packageName string) string {
	if !strings.Contains(path, strings.ToLower(packageName)) {
		return ""
	}
	if strings.Contains(path, "/.bun/") || strings.Contains(path, "/bun/install/") {
		return "bun"
	}
	if strings.Contains(path, "/pnpm/") || strings.Contains(path, "/.pnpm/") {
		return "pnpm"
	}
	if strings.Contains(path, "/yarn/") {
		return "yarn"
	}
	return "npm"
}
func updateSourceCommand(label, manager, command string, args []string, ownership string) *ProviderMaintenanceCommand {
	return &ProviderMaintenanceCommand{ID: "update-official", Label: label, PackageManager: manager, Actions: []string{"update"}, Command: command, Args: args, OwnershipKey: ownership, Direct: true}
}
func packageUpdateSource(kind, manager, packageName, ownership string) *ProviderMaintenanceCommand {
	label := manager
	args := []string{"add", "--global", packageName}
	switch manager {
	case "npm":
		args = []string{"install", "--global", packageName}
	case "bun":
		label = "Bun"
	case "yarn":
		label = "Yarn"
		args = []string{"global", "add", packageName}
	}
	if ownership == "" {
		ownership = manager + ":" + kind
	}
	return updateSourceCommand(label, manager, manager, args, ownership)
}
