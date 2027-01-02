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
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"go.yaml.in/yaml/v3"
)

const maxSkillBytes = 256 * 1024

type discoveredSkill struct {
	name, description, path, scope, source, invocation string
	folder                                             string // The last part of the path it was found at, which can be a link.
	enabled, native                                    bool
	command                                            bool
	removed                                            bool // In a directory that holds no installed Skills.
	manual                                             bool // Its author keeps the model from using it unasked.
	own                                                bool // Of the role that the Chat works as.
}

type skillRoot struct{ path, scope, source string }

// scanSkillRoot lists the Skills installed under root. Only Provider-owned
// roots are enumerated. Directory links are resolved and visited once per
// root, since shared installations commonly use symlinks.
func scanSkillRoot(ctx context.Context, root skillRoot) []discoveredSkill {
	return slices.DeleteFunc(scanSkillFiles(ctx, root, false), func(skill discoveredSkill) bool { return skill.removed })
}

// scanSkillFiles also reports removed Skills if asked to. Skill managers move
// what the user removed to a hidden directory such as .trash, and what they
// turned off to _disabled.
func scanSkillFiles(ctx context.Context, root skillRoot, includeRemoved bool) []discoveredSkill {
	var result []discoveredSkill
	visited := map[string]bool{}
	// A directory can be linked from both an installed and a removed place.
	// Visiting the installed ones first keeps it from counting as removed.
	type directory struct {
		path  string
		depth int
	}
	var later []directory
	var scan func(string, int, bool)
	scan = func(path string, depth int, removed bool) {
		if depth > 10 || ctx.Err() != nil {
			return
		}
		canonical, err := realpath.Resolve(path)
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
			result = append(result, discoveredSkill{name: name, folder: filepath.Base(path), description: fields["description"], path: file, scope: root.scope, source: root.source, enabled: true, removed: removed, manual: fields["disable-model-invocation"] == "true"})
			return
		}
		entries, err := os.ReadDir(canonical)
		if err != nil {
			return
		}
		for _, entry := range entries {
			aside := strings.HasPrefix(entry.Name(), ".") || entry.Name() == "_disabled"
			if aside && !includeRemoved || entry.Name() == ".git" {
				continue
			}
			// Windows reports a directory junction as an irregular file.
			if !entry.IsDir() && entry.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			if child := filepath.Join(canonical, entry.Name()); aside && !removed {
				later = append(later, directory{child, depth + 1})
			} else {
				scan(child, depth+1, removed)
			}
		}
	}
	scan(root.path, 0, false)
	for _, dir := range later {
		scan(dir.path, dir.depth, true)
	}
	return result
}

// skillFrontmatter reads a Skill's name, its description and whether only the
// user may call it. It decodes each field
// on its own, because files that Providers accept often hold another field, or
// an unquoted colon, that is not valid YAML.
func skillFrontmatter(markdown string) map[string]string {
	fields := map[string]string{}
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	if len(lines) < 2 || strings.TrimRight(lines[0], " \t") != "---" {
		return fields
	}
	end := slices.Index(lines[1:], "---") + 1
	if end == 0 {
		return fields
	}
	// The whole block may be indented.
	indent := -1
	for _, line := range lines[1:end] {
		if text := strings.TrimLeft(line, " \t"); text != "" && (indent < 0 || len(line)-len(text) < indent) {
			indent = len(line) - len(text)
		}
	}
	for i := 1; i < end && indent > 0; i++ {
		lines[i] = lines[i][min(indent, len(lines[i])):]
	}
	for i := 1; i < end; {
		start := i
		// Indented and blank lines continue the field above them.
		for i++; i < end && (strings.TrimSpace(lines[i]) == "" || strings.ContainsAny(lines[i][:1], " \t")); i++ {
		}
		key, value, ok := strings.Cut(lines[start], ":")
		if _, seen := fields[key]; !ok || seen || !slices.Contains([]string{"name", "description", "disable-model-invocation"}, key) {
			continue
		}
		field := append([]string{value}, lines[start+1:i]...)
		var decoded map[string]yaml.Node
		if err := yaml.Unmarshal([]byte(strings.Join(lines[start:i], "\n")), &decoded); err == nil && decoded[key].Kind == yaml.ScalarNode {
			field = []string{decoded[key].Value}
		}
		fields[key] = strings.Join(strings.Fields(strings.Join(field, " ")), " ")
	}
	return fields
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
	userHome := providerHome(cfg.Kind, env, home)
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
		roots = []skillRoot{shared, {filepath.Join(dir, "skills"), "personal", ""}, {filepath.Join(dir, "plugins", "cache"), "plugin", "Claude plugin"}, {claudeManagedSkills(source), "managed", ""}}
	case "opencode":
		roots = openCodeSkillRoots(userHome, env)
	case "antigravity":
		var result []discoveredSkill
		for _, root := range antigravitySkillRoots(cfg, env, home, cwd, project) {
			result = append(result, root.scan(ctx)...)
		}
		return result, ctx.Err()
	case "grok":
		var result []discoveredSkill
		for _, root := range grokSkillRoots(env, home, cwd, project) {
			result = append(result, scanSkillRoot(ctx, root)...)
		}
		return result, ctx.Err()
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
			if synced, err := realpath.Resolve(filepath.Join(root.path, "synced")); err == nil {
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

func claudeManagedSkills(source map[string]string) string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode/.claude/skills"
	case "windows":
		programData := source["ProgramData"]
		if programData == "" {
			programData = `C:\ProgramData`
		}
		return filepath.Join(programData, "ClaudeCode", ".claude", "skills")
	}
	return "/etc/claude-code/.claude/skills"
}

// openCodeSkillRoots are the directories OpenCode loads in every project.
func openCodeSkillRoots(userHome string, env map[string]string) []skillRoot {
	var roots []skillRoot
	for _, dir := range openCodeConfigDirs(userHome, env) {
		for _, name := range []string{"skills", "skill"} {
			roots = append(roots, skillRoot{filepath.Join(dir, name), "personal", ""})
		}
	}
	return append(roots,
		skillRoot{filepath.Join(userHome, ".agents", "skills"), "personal", ""},
		skillRoot{filepath.Join(userHome, ".claude", "skills"), "personal", ""})
}

func discoverCodexSkills(ctx context.Context, cfg c.ProviderInstanceConfig, home string, env map[string]string, force, project bool) ([]discoveredSkill, error) {
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	err := providers.LaunchProviderProcess(cfg.BinaryPath, home, entries, func(path providers.Launch) error {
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

// Pi's read-only command catalog uses the resource loader's sourceInfo for
// file and package provenance.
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
