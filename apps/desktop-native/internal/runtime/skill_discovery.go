package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const maxSkillBytes = 256 * 1024

type discoveredSkill struct {
	name, description, path, scope, source, invocation string
	enabled, native                                    bool
	command                                            bool
}

type skillRoot struct{ path, scope, source string }

// Only Provider-owned roots are enumerated. Directory links are resolved and
// visited once per root, since shared installations commonly use symlinks.
func scanSkillRoot(ctx context.Context, root skillRoot) []discoveredSkill {
	var result []discoveredSkill
	visited := map[string]bool{}
	var scan func(string, int)
	scan = func(path string, depth int) {
		if depth > 10 || ctx.Err() != nil {
			return
		}
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil || visited[canonical] {
			return
		}
		visited[canonical] = true
		file := filepath.Join(canonical, "SKILL.md")
		if _, err := os.Lstat(file); err == nil {
			raw, err := readSkillFile(file)
			if err != nil {
				return
			}
			fields := skillFrontmatter(string(raw))
			name := fields["name"]
			if name == "" {
				name = filepath.Base(canonical)
			}
			result = append(result, discoveredSkill{name: name, description: fields["description"], path: file, scope: root.scope, source: root.source, enabled: true})
			return
		}
		entries, err := os.ReadDir(canonical)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if depth > 0 && strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				scan(filepath.Join(canonical, entry.Name()), depth+1)
			}
		}
	}
	scan(root.path, 0)
	return result
}

func skillFrontmatter(markdown string) map[string]string {
	fields := map[string]string{}
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	if len(lines) < 2 || strings.TrimRight(lines[0], " \t") != "---" {
		return fields
	}
	for _, line := range lines[1:] {
		if line == "---" {
			return fields
		}
		key, value, ok := strings.Cut(strings.TrimLeft(line, " \t"), ":")
		if !ok || (key != "name" && key != "description") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[0] == value[len(value)-1] {
			value = strings.TrimSpace(value[1 : len(value)-1])
		}
		if _, ok := fields[key]; !ok {
			fields[key] = value
		}
	}
	return map[string]string{}
}

func readSkillFile(path string) ([]byte, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > maxSkillBytes {
		return nil, skillError("SKILL_NOT_READABLE", "This Skill cannot be previewed.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxSkillBytes+1))
	if len(raw) > maxSkillBytes {
		return nil, skillError("SKILL_NOT_READABLE", "This Skill cannot be previewed.")
	}
	return raw, err
}

func discoverProviderSkills(ctx context.Context, cfg c.ProviderInstanceConfig, home, cwd string, source map[string]string, force, project bool) ([]discoveredSkill, error) {
	env, err := BuildProviderEnvironment(cfg, source, nil, home, cwd)
	if err != nil {
		return nil, err
	}
	return discoverSkillsInEnvironment(ctx, cfg, home, cwd, source, env, force, project)
}

func discoverSkillsInEnvironment(ctx context.Context, cfg c.ProviderInstanceConfig, home, cwd string, source, env map[string]string, force, project bool) ([]discoveredSkill, error) {
	userHome := env["HOME"]
	if userHome == "" {
		userHome = home
	}
	shared := skillRoot{filepath.Join(userHome, ".agents", "skills"), "personal", ""}
	var roots []skillRoot
	switch cfg.Kind {
	case "codex":
		return discoverCodexSkills(ctx, cfg, cwd, env, force, project)
	case "pi":
		env = maps.Clone(env)
		env["PI_CODING_AGENT_DIR"] = providerPiAgentDir(cfg, home, cwd)
		return discoverPiSkills(ctx, cfg, cwd, env, project)
	case "claude":
		dir := env["CLAUDE_CONFIG_DIR"]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(userHome, ".claude")
		}
		managed := "/etc/claude-code/.claude/skills"
		switch runtime.GOOS {
		case "darwin":
			managed = "/Library/Application Support/ClaudeCode/.claude/skills"
		case "windows":
			programData := source["ProgramData"]
			if programData == "" {
				programData = `C:\ProgramData`
			}
			managed = filepath.Join(programData, "ClaudeCode", ".claude", "skills")
		}
		roots = []skillRoot{shared, {filepath.Join(dir, "skills"), "personal", ""}, {filepath.Join(dir, "plugins", "cache"), "plugin", "Claude plugin"}, {managed, "managed", ""}}
	case "opencode":
		dir := env["OPENCODE_CONFIG_DIR"]
		if dir == "" {
			config := env["XDG_CONFIG_HOME"]
			if config == "" {
				config = filepath.Join(userHome, ".config")
			}
			dir = filepath.Join(config, "opencode")
		}
		roots = []skillRoot{{filepath.Join(dir, "skills"), "personal", ""}, shared, {filepath.Join(userHome, ".claude", "skills"), "personal", ""}}
	}
	if project {
		dir := ".claude"
		if cfg.Kind == "opencode" {
			dir = ".opencode"
		}
		roots = append([]skillRoot{{filepath.Join(cwd, ".agents", "skills"), "project", ""}, {filepath.Join(cwd, dir, "skills"), "project", ""}}, roots...)
	}
	var result []discoveredSkill
	for _, root := range roots {
		skills := scanSkillRoot(ctx, root)
		if root.scope == "personal" && (cfg.Kind == "claude" && root.path != shared.path || cfg.Kind == "opencode" && root.path == filepath.Join(userHome, ".claude", "skills")) {
			if synced, err := filepath.EvalSymlinks(filepath.Join(root.path, "synced")); err == nil {
				for i := range skills {
					if strings.HasPrefix(skills[i].path, synced+string(filepath.Separator)) {
						skills[i].scope, skills[i].source = "builtin", "claude.ai"
					}
				}
			}
		}
		result = append(result, skills...)
	}
	return result, ctx.Err()
}

func discoverCodexSkills(ctx context.Context, cfg c.ProviderInstanceConfig, home string, env map[string]string, force, project bool) ([]discoveredSkill, error) {
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	err := providers.LaunchProviderProcess(cfg.BinaryPath, home, entries, func(path string) error {
		var err error
		client, err = codex.Start(path, home, entries, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	go func() {
		for range client.Events() {
		}
	}()
	if err = client.Initialize(ctx); err != nil {
		return nil, err
	}
	var response struct {
		Data []struct {
			Skills []struct {
				Name, Description, Path, Scope string
				PluginID                       string `json:"pluginId"`
				Enabled                        *bool
			}
		}
	}
	err = client.Request(ctx, "skills/list", map[string]any{"cwds": []string{home}, "forceReload": force}, &response)
	if err != nil {
		return nil, err
	}
	var result []discoveredSkill
	for _, bucket := range response.Data {
		for _, item := range bucket.Skills {
			if item.Name == "" || item.Scope == "repo" && !project {
				continue
			}
			scope := "personal"
			switch {
			case item.Scope == "repo":
				scope = "project"
			case item.PluginID != "":
				scope = "plugin"
			case item.Scope == "admin":
				scope = "managed"
			case item.Scope == "system":
				scope = "builtin"
			}
			result = append(result, discoveredSkill{name: item.Name, description: item.Description, path: item.Path, scope: scope, source: item.PluginID, enabled: item.Enabled == nil || *item.Enabled})
		}
	}
	return result, nil
}

// Pi's read-only command catalog is backed by the same resource loader as the
// Electron bridge. Its sourceInfo supplies the file and package provenance.
func discoverPiSkills(parent context.Context, cfg c.ProviderInstanceConfig, home string, env map[string]string, project bool) ([]discoveredSkill, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	env["PI_SKIP_VERSION_CHECK"] = "1"
	args := []string{"--mode", "rpc", "--no-session", "--no-mcp"}
	if !project {
		args = append(args, "--no-extensions")
	}
	cmd, input, output, err := startCatalogCommand(ctx, cfg.BinaryPath, args, providers.ProbeCommandOptions{Cwd: home, Env: probeEnvironmentEntries(env), Kind: "pi"})
	if err != nil {
		return nil, err
	}
	defer func() { cancel(); _ = input.Close(); _ = cmd.Wait() }()
	if err = json.NewEncoder(input).Encode(map[string]string{"id": "skills", "type": "get_commands"}); err != nil {
		return nil, err
	}
	return readPiSkillResponse(ctx, output, project)
}

func readPiSkillResponse(ctx context.Context, output *bufio.Scanner, project bool) ([]discoveredSkill, error) {
	for output.Scan() {
		var reply struct {
			ID, Type string
			Success  bool
			Data     struct {
				Commands []struct {
					Name, Description, Source string
					SourceInfo                struct{ Path, Scope, Origin, Source string }
				}
			}
		}
		if json.Unmarshal(output.Bytes(), &reply) != nil || reply.ID != "skills" || reply.Type != "response" {
			continue
		}
		if !reply.Success {
			return nil, errors.New("Pi could not list skills")
		}
		var result []discoveredSkill
		for _, item := range reply.Data.Commands {
			if item.Source == "extension" && project && item.Name != "" {
				result = append(result, discoveredSkill{name: item.Name, description: item.Description, invocation: item.Name, enabled: true, native: true, command: true})
				continue
			}
			if item.Source != "skill" || item.SourceInfo.Scope == "project" && !project {
				continue
			}
			name := strings.TrimPrefix(item.Name, "skill:")
			if name == "" {
				continue
			}
			scope, source := "personal", ""
			if item.SourceInfo.Scope == "project" {
				scope = "project"
			} else if item.SourceInfo.Origin == "package" {
				scope, source = "plugin", item.SourceInfo.Source
			} else if item.SourceInfo.Source == "builtin" && strings.HasPrefix(item.SourceInfo.Path, "builtin:") {
				scope = "builtin"
			}
			result = append(result, discoveredSkill{name: name, description: item.Description, path: item.SourceInfo.Path, scope: scope, source: source, enabled: true, native: true, invocation: item.Name})
		}
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := output.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("Pi closed its skill metadata stream")
}
