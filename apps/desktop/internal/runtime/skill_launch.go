package runtime

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// disabledSkills returns the SKILL.md files turned off in Settings, and the
// hashed IDs of those whose path is not known yet.
func (s *ProviderSettingsStore) disabledSkills() (paths, legacy []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, path := range s.state.skillPaths {
		paths = append(paths, resolvedProviderPath(path, s.home))
	}
	return paths, slices.Clone(s.state.legacySkillIDs)
}

// disabledRevision identifies the current choice of disabled Skills, and the
// Skills that plugins add.
func (s *SkillCatalog) disabledRevision() string {
	if s == nil {
		return ""
	}
	disabled := strings.Join(slices.Sorted(slices.Values(s.storage.providers.Settings().DisabledSkillIDs)), ",")
	return disabled + "+" + s.services.revision()
}

// disabled reports whether the Skill at path is turned off in Settings.
func (s *SkillCatalog) disabled() func(path string) bool {
	ids := s.storage.providers.Settings().DisabledSkillIDs
	return func(path string) bool {
		path = skillPath(path)
		return path != "" && slices.Contains(ids, skillID("path\x00"+path))
	}
}

// applyDisabled keeps the model from using the Skills turned off in Settings.
// Providers load Skills from disk themselves, so hiding one in Hearth is not
// enough: each Provider is told through its own launch settings, which leave
// the user's files alone. The Skills of plugins are added the same way. It edits
// launch, and env for OpenCode. The caller keeps owning launch.cleanup, also
// after an error.
func (s *SkillCatalog) applyDisabled(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, launch *mcpLaunch) error {
	if s == nil {
		return nil
	}
	launch.skills = s.disabledRevision()
	switch cfg.Kind {
	case "codex":
		s.services.linkCodexHome(codexSharedHome(cfg, s.environment(), s.home, cwd), s.services.launchSkills(ctx))
		disableCodexSkills(s.disabledPaths(ctx, cfg, cwd, env), launch)
	case "claude":
		for _, set := range s.services.launchSkills(ctx) {
			launch.arguments = append(slices.Clone(launch.arguments), "--plugin-dir", set.dir)
		}
		return s.disableClaudeSkills(ctx, cwd, env, launch)
	case "opencode":
		denied, err := s.openCodeDenied(ctx, cfg, cwd, env)
		if err != nil {
			return err
		}
		return applyOpenCodeSkills(denied, env, launch.openCode2)
	case "antigravity":
		return s.disableAntigravitySkills(ctx, cfg, cwd, env, launch)
	case "grok":
		return s.setGrokSkills(ctx, cwd, env, launch)
	case "pi":
		// Pi keeps the user's own Skill if one has the same name.
		for _, path := range s.services.skillFolders(ctx) {
			launch.arguments = append(slices.Clone(launch.arguments), "--skill", path)
		}
		return disablePiSkills(s.disabledPaths(ctx, cfg, cwd, env), launch)
	}
	return nil
}

// disabledPaths lists the disabled Skills by path, for the Providers that tell
// them apart that way. IDs carried over from an earlier version name a Skill
// only once it is found.
func (s *SkillCatalog) disabledPaths(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) []string {
	paths, legacy := s.storage.providers.disabledSkills()
	resolve := func(found []discoveredSkill) (matched []string) {
		for _, skill := range found {
			path := skillPath(skill.path)
			if i := slices.Index(legacy, skillID("path\x00"+path)); path != "" && i >= 0 {
				legacy = slices.Delete(legacy, i, i+1)
				matched = append(matched, path)
			}
		}
		return matched
	}
	dir := hookTarget(cfg.Kind, env, s.home, cwd).Directory
	if cfg.Kind == "claude" {
		dir = claudeConfigDir(env, s.home, cwd)
	}
	for _, root := range []string{filepath.Join(providerHome(cfg.Kind, env, s.home), ".agents", "skills"), filepath.Join(dir, "skills")} {
		if len(legacy) > 0 {
			paths = append(paths, resolve(scanSkillRoot(ctx, skillRoot{path: root}))...)
		}
	}
	if len(legacy) == 0 {
		return paths
	}
	// The rest may come from a package or plugin only the Provider knows, or be
	// gone. Asking starts a process, so ask once.
	key := strings.Join(append([]string{cfg.InstanceID, dir}, legacy...), "\x00")
	s.legacyMu.Lock()
	defer s.legacyMu.Unlock()
	known, ok := s.legacy[key]
	if !ok {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		found, err := discoverSkillsInEnvironment(ctx, cfg, s.home, cwd, s.environment(), env, false, false)
		known = resolve(found)
		if err != nil {
			log.Printf("Find disabled Skills for %s: %v", cfg.Kind, err)
		} else {
			if s.legacy == nil {
				s.legacy = map[string][]string{}
			}
			s.legacy[key] = known
		}
	}
	return append(paths, known...)
}

// disableCodexSkills sets a thread's own Skill rules. Codex applies them
// together with the rules in the user's config.toml.
func disableCodexSkills(paths []string, launch *mcpLaunch) {
	if len(paths) == 0 {
		return
	}
	rules, inline := []map[string]any{}, []string{}
	for _, path := range paths {
		rules = append(rules, map[string]any{"path": path, "enabled": false})
		inline = append(inline, "{path="+mcpJSON(path)+",enabled=false}")
	}
	if launch.codexConfig == nil {
		launch.codexConfig = map[string]any{}
	}
	launch.codexConfig["skills.config"] = rules
	launch.codex = append(launch.codex, "skills.config=["+strings.Join(inline, ",")+"]")
}

// claudeSyncedSkills prefixes the Skills Claude syncs from claude.ai, which
// sets them apart from the user's own Skills of the same name.
const claudeSyncedSkills = "anthropic-skills:"

func (s *SkillCatalog) disableClaudeSkills(ctx context.Context, cwd string, env map[string]string, launch *mcpLaunch) error {
	off := s.disabled()
	overrides, denied := map[string]bool{}, []any{}
	// Claude identifies a Skill by its directory, which can differ from the
	// name in its frontmatter and from the directory a link points to. Of
	// several with one name it loads the first in this order.
	dir := claudeConfigDir(env, s.home, cwd)
	personal, managed := filepath.Join(dir, "skills"), claudeManagedSkills(s.environment())
	loaded := map[string]bool{}
	for _, root := range []string{managed, personal, filepath.Join(cwd, ".claude", "skills")} {
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			name, path := entry.Name(), skillPath(filepath.Join(root, entry.Name(), "SKILL.md"))
			if path == "" || loaded[name] {
				continue
			}
			loaded[name] = true
			if off(path) {
				overrides[name] = true
				if root == managed {
					denied = append(denied, "Skill("+name+")")
				}
			}
		}
	}
	synced, _ := filepath.Glob(filepath.Join(personal, "synced", "*", "*", "SKILL.md"))
	for _, path := range synced {
		if off(path) {
			overrides[claudeSyncedSkills+filepath.Base(filepath.Dir(path))] = true
		}
	}
	for _, skill := range scanSkillRoot(ctx, skillRoot{path: filepath.Join(dir, "plugins", "cache")}) {
		// skillOverrides does not cover plugins. A rule still lists the Skill
		// to the model but stops it from running.
		if name := claudePluginSkill(skill.path); name != "" && off(skill.path) {
			denied = append(denied, "Skill("+name+")")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(overrides) == 0 && len(denied) == 0 {
		return nil
	}
	return launch.editClaudeSettings(cwd, env, func(settings map[string]any) {
		if len(overrides) > 0 {
			current, _ := settings["skillOverrides"].(map[string]any)
			if current == nil {
				current = map[string]any{}
			}
			for name := range overrides {
				current[name] = "off"
			}
			settings["skillOverrides"] = current
		}
		if len(denied) > 0 {
			permissions, _ := settings["permissions"].(map[string]any)
			if permissions == nil {
				permissions = map[string]any{}
			}
			rules, _ := permissions["deny"].([]any)
			permissions["deny"] = append(rules, denied...)
			settings["permissions"] = permissions
		}
	})
}

// claudePluginSkill is the name Claude gives a plugin's Skill: the plugin, then
// the Skill's directory. A plugin without a manifest takes its name from the
// cache, laid out as marketplace/plugin/version. It is empty for a file outside
// any plugin.
func claudePluginSkill(path string) string {
	skill := filepath.Dir(path)
	for dir := filepath.Dir(skill); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		raw, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
		if err != nil {
			continue
		}
		var manifest struct{ Name string }
		if json.Unmarshal(raw, &manifest) == nil && manifest.Name != "" {
			return manifest.Name + ":" + filepath.Base(skill)
		}
		break
	}
	if _, cached, ok := strings.Cut(filepath.ToSlash(skill), "/plugins/cache/"); ok {
		if parts := strings.Split(cached, "/"); len(parts) > 3 {
			return parts[1] + ":" + filepath.Base(skill)
		}
	}
	return ""
}

// disablePiSkills loads an extension that removes the Skills from each run's
// prompt. Pi can turn off one Skill only in the user's settings file.
func disablePiSkills(paths []string, launch *mcpLaunch) error {
	if len(paths) == 0 {
		return nil
	}
	dir, err := os.MkdirTemp("", "hearth-skills-*")
	if err != nil {
		return err
	}
	old := launch.cleanup
	launch.cleanup = func() {
		_ = os.RemoveAll(dir)
		old()
	}
	file := filepath.Join(dir, "skills.mjs")
	if err := os.WriteFile(file, []byte("const disabled=new Set("+mcpJSON(paths)+");"+piSkillFilter), 0600); err != nil {
		return err
	}
	launch.arguments = append(slices.Clone(launch.arguments), "--extension", file)
	return nil
}

// Newer Pi versions build the prompt from its options after this event. Older
// ones have already built it, and the listed Skills are cut from the text.
const piSkillFilter = `
import { realpathSync } from "node:fs";
const off = path => { try { path = realpathSync(path); } catch {} return disabled.has(path); };
const unescape = text => text.replaceAll("&lt;", "<").replaceAll("&gt;", ">").replaceAll("&quot;", '"').replaceAll("&apos;", "'").replaceAll("&amp;", "&");
export default function(pi) {
 pi.on("before_agent_start", event => {
  const options = event.systemPromptOptions;
  if (options?.skills) options.skills = options.skills.filter(skill => !off(skill.filePath));
  const prompt = event.systemPrompt.replace(/[ \t]*<skill>[\s\S]*?<\/skill>\n?/g, block => {
   const location = /<location>([\s\S]*?)<\/location>/.exec(block);
   return location && off(unescape(location[1])) ? "" : block;
  });
  if (prompt !== event.systemPrompt) return {systemPrompt: prompt};
 });
}`
