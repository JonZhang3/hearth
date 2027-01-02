package runtime

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeConfigDirs are the configuration directories OpenCode reads in every
// project. OPENCODE_CONFIG_DIR adds one and replaces none.
func openCodeConfigDirs(userHome string, env map[string]string) []string {
	config := env["XDG_CONFIG_HOME"]
	if config == "" {
		config = filepath.Join(userHome, ".config")
	}
	dirs := []string{filepath.Join(config, "opencode"), filepath.Join(userHome, ".opencode")}
	if dir := env["OPENCODE_CONFIG_DIR"]; dir != "" && !slices.Contains(dirs, dir) {
		dirs = append(dirs, dir)
	}
	return dirs
}

// openCodeProjectDirs are cwd and the directories above it up to the root of
// its repository, each of which can hold configuration and Skills.
func openCodeProjectDirs(cwd string) []string {
	var dirs []string
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			return dirs
		}
	}
}

// openCodeSkillRules is what one OpenCode launch is told about Skills.
type openCodeSkillRules struct {
	denied  []string
	folders []string // The same for 2.x, which names a Skill after its folder.
	// Configured agents, and those of the older "mode" field. Their own
	// permissions come after the general ones, so each needs the rule too.
	agents, modes []string
	// paths are the folders of the Skills that plugins bring, with the user's own
	// "paths" before them, as the launch replaces that setting.
	paths []string
	// hearthmate is the role whose Skills are among them, in the state contents.
	hearthmate, contents string
}

func (rules openCodeSkillRules) key() string {
	if len(rules.denied)+len(rules.folders)+len(rules.paths) == 0 {
		return ""
	}
	return mcpJSON([][]string{rules.denied, rules.folders, rules.agents, rules.modes, rules.paths, {rules.contents}})
}

// openCodeSettings reads what decides about Skills in the configuration that
// applies in cwd. A file that cannot be read is left to OpenCode to report.
func openCodeSettings(userHome, cwd string, env map[string]string) (rules openCodeSkillRules, skillPaths []string) {
	agents, modes := map[string]bool{}, map[string]bool{}
	read := func(raw []byte) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(maskMcpJSONC(raw), &fields) != nil {
			return
		}
		for name, found := range map[string]map[string]bool{"agent": agents, "agents": agents, "mode": modes} {
			var entries map[string]json.RawMessage
			_ = json.Unmarshal(fields[name], &entries)
			for entry := range entries {
				found[entry] = true
			}
		}
		// 2.x lists them without the object around.
		var skills struct{ Paths []string }
		if json.Unmarshal(fields["skills"], &skills) != nil {
			_ = json.Unmarshal(fields["skills"], &skills.Paths)
		}
		for _, path := range skills.Paths {
			skillPaths = append(skillPaths, ExpandProviderHome(path, userHome, cwd))
		}
	}
	for _, raw := range openCodeConfigDocuments(userHome, cwd, env, func(root string) {
		_ = filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if name, ok := strings.CutSuffix(path, ".md"); ok && err == nil {
				name, _ = filepath.Rel(root, name)
				agents[filepath.ToSlash(name)] = true
			}
			return nil
		})
	}) {
		read(raw)
	}
	rules.agents, rules.modes = slices.Sorted(maps.Keys(agents)), slices.Sorted(maps.Keys(modes))
	return rules, skillPaths
}

// openCodeConfigDocuments reads the configuration that applies in cwd. agents,
// when set, is called with each directory that can define agents in files.
func openCodeConfigDocuments(userHome, cwd string, env map[string]string, agents func(root string)) (documents [][]byte) {
	managed := "/etc/opencode"
	switch runtime.GOOS {
	case "darwin":
		managed = "/Library/Application Support/opencode"
	case "windows":
		managed = filepath.Join(mcpFirst(env["ProgramData"], `C:\ProgramData`), "opencode")
	}
	project := openCodeProjectDirs(cwd)
	dirs := append(openCodeConfigDirs(userHome, env), managed)
	for _, dir := range project {
		dirs = append(dirs, dir, filepath.Join(dir, ".opencode"))
	}
	files := []string{}
	if file := env["OPENCODE_CONFIG"]; file != "" {
		files = append(files, ExpandProviderHome(file, userHome, cwd))
	}
	for _, dir := range dirs {
		files = append(files, filepath.Join(dir, "config.json"), filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc"))
		for _, kind := range []string{"agent", "agents", "mode", "modes"} {
			root, err := realpath.Resolve(filepath.Join(dir, kind))
			// A project's own "agents" directory is not configuration.
			if err != nil || agents == nil || slices.Contains(project, dir) {
				continue
			}
			agents(root)
		}
	}
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Size() <= maxMcpDocument {
			raw, _ := os.ReadFile(file)
			documents = append(documents, raw)
		}
	}
	return append(documents, openCodeInlineConfig(env))
}

// openCode2Servers lists the MCP servers configured for OpenCode 2 in cwd.
// Its "debug config" would start a server that stays.
func openCode2Servers(userHome, cwd string, env map[string]string) mcpEntries {
	servers := mcpEntries{}
	for _, raw := range openCodeConfigDocuments(userHome, cwd, env, nil) {
		var config struct{ MCP mcpEntries }
		if json.Unmarshal(maskMcpJSONC(raw), &config) == nil {
			entries, _ := openCodeServerEntries(config.MCP)
			maps.Copy(servers, entries)
		}
	}
	return servers
}

// openCodeDenied lists the Skills OpenCode must not offer in cwd: those turned
// off in Settings, and removed ones, which OpenCode loads all the same. It also
// lists the ones plugins add.
// OpenCode knows a Skill only by name, 2.x by that of its folder, and may load
// any of several copies, so a name that also belongs to an enabled Skill stays
// available.
func (s *SkillCatalog) openCodeDenied(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) (openCodeSkillRules, error) {
	if s == nil || cfg.ServerURL != nil {
		return openCodeSkillRules{}, nil // Hearth does not launch an external server.
	}
	userHome := mcpFirst(env["HOME"], s.home)
	rules, skillPaths := openCodeSettings(userHome, cwd, env)
	roots := openCodeSkillRoots(userHome, env)
	for _, dir := range openCodeProjectDirs(cwd) {
		for _, name := range []string{".agents/skills", ".claude/skills", ".opencode/skills", ".opencode/skill"} {
			roots = append(roots, skillRoot{path: filepath.Join(dir, filepath.FromSlash(name))})
		}
	}
	for _, path := range skillPaths {
		roots = append(roots, skillRoot{path: path})
	}
	off := s.disabled()
	denied, enabled := map[string]bool{}, map[string]bool{}
	deniedFolders, enabledFolders := map[string]bool{}, map[string]bool{}
	scanned := map[string]bool{}
	for _, root := range roots {
		if scanned[root.path] {
			continue
		}
		scanned[root.path] = true
		for _, skill := range scanSkillFiles(ctx, root, true) {
			if skill.removed || off(skill.path) {
				denied[skill.name], deniedFolders[skill.folder] = true, true
			} else {
				enabled[skill.name], enabledFolders[skill.folder] = true, true
			}
		}
	}
	// Of several Skills with one name OpenCode takes the last. That is right for the
	// role's own, but not for a plugin's in place of the user's.
	own := s.hearthmateSkills(ctx, cfg.Hearthmate)
	for _, skill := range own {
		enabled[skill.name], enabledFolders[skill.folder] = true, true
	}
	var added []string
	for _, set := range s.services.launchSkills(ctx) {
		for _, skill := range set.skills {
			if !enabled[skill.name] && !enabledFolders[skill.folder] {
				added = append(added, filepath.Dir(skill.path))
				enabled[skill.name], enabledFolders[skill.folder] = true, true
			}
		}
	}
	for _, skill := range own {
		added = append(added, filepath.Dir(skill.path))
	}
	if len(own) > 0 {
		rules.hearthmate, rules.contents = cfg.Hearthmate, hearthmateSkillsRevision(own)
	}
	if len(added) > 0 {
		rules.paths = append(skillPaths, added...)
	}
	maps.DeleteFunc(denied, func(name string, _ bool) bool { return enabled[name] })
	maps.DeleteFunc(deniedFolders, func(name string, _ bool) bool { return enabledFolders[name] })
	rules.denied, rules.folders = slices.Sorted(maps.Keys(denied)), slices.Sorted(maps.Keys(deniedFolders))
	return rules, ctx.Err()
}

// applyOpenCodeSkills adds the Skills of plugins and denies the ones turned off.
func applyOpenCodeSkills(rules openCodeSkillRules, env map[string]string, v2 bool) error {
	if len(rules.paths) > 0 {
		config, err := parseOrderedObject(maskMcpJSONC(openCodeInlineConfig(env)))
		if err != nil {
			return err
		}
		if v2 { // It lists the folders without the object around.
			config.setValue("skills", rules.paths)
		} else {
			skills, err := config.object("skills")
			if err != nil {
				skills = newOrderedObject()
			}
			skills.setValue("paths", rules.paths)
			if err := config.setObject("skills", skills); err != nil {
				return err
			}
		}
		raw, err := config.MarshalJSON()
		if err != nil {
			return err
		}
		env["OPENCODE_CONFIG_CONTENT"] = string(raw)
	}
	return denyOpenCodeSkills(rules, env, v2)
}

// denyOpenCodeSkills adds a rule that denies the Skills after the user's own
// rules, as OpenCode applies the last match. The rule has a wildcard key of
// its own. The user's "skill" rule may be a single word such as "deny", which
// writing to that key would replace, allowing every other Skill.
func denyOpenCodeSkills(rules openCodeSkillRules, env map[string]string, v2 bool) error {
	denied := rules.denied
	if v2 {
		denied = rules.folders
	}
	if len(denied) == 0 {
		return nil
	}
	names := map[string]string{}
	for _, name := range denied {
		names[name] = "deny"
	}
	deny := func(owner *orderedObject) error {
		// One word applies to everything. Spell it out to add a rule after it.
		if word := owner.text("permission"); word != "" {
			owner.setValue("permission", map[string]string{"*": word})
		}
		permission, err := owner.object("permission")
		if err != nil {
			return err
		}
		return owner.setObject("permission", withOpenCodeSkillRule(permission, names))
	}
	config, err := parseOrderedObject(maskMcpJSONC(openCodeInlineConfig(env)))
	if err != nil {
		return err
	}
	// OpenCode 1 merges this variable after the configuration, and ignores it
	// unless it is an object.
	if permission, err := parseOrderedObject([]byte(env["OPENCODE_PERMISSION"])); err == nil && !v2 {
		raw, err := withOpenCodeSkillRule(permission, names).MarshalJSON()
		if err != nil {
			return err
		}
		env["OPENCODE_PERMISSION"] = string(raw)
	} else if err := deny(config); err != nil {
		return err
	}
	for _, group := range []struct {
		field string
		names []string
	}{{"agent", rules.agents}, {"mode", rules.modes}} {
		if len(group.names) == 0 {
			continue
		}
		entries, err := config.object(group.field)
		if err != nil {
			return err
		}
		for _, name := range group.names {
			entry, err := entries.object(name)
			if err != nil {
				return err
			}
			if err := deny(entry); err != nil {
				return err
			}
			if err := entries.setObject(name, entry); err != nil {
				return err
			}
		}
		if err := config.setObject(group.field, entries); err != nil {
			return err
		}
	}
	raw, err := config.MarshalJSON()
	if err != nil {
		return err
	}
	env["OPENCODE_CONFIG_CONTENT"] = string(raw)
	return nil
}

func withOpenCodeSkillRule(permission *orderedObject, names map[string]string) *orderedObject {
	const key = "skill**"
	permission.remove(key)
	permission.setValue(key, names)
	return permission
}
