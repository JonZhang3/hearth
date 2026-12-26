package runtime

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexPluginLink prefixes the links to plugins in a Codex home. Codex has no
// launch option for Skills, so its Terminals find them there.
const codexPluginLink = "hearth-"

// skillFolders lists the folder of each Skill for a new launch.
func (p *ServicePlugins) skillFolders(ctx context.Context) []string {
	var folders []string
	for _, set := range p.launchSkills(ctx) {
		for _, skill := range set.skills {
			folders = append(folders, filepath.Dir(skill.path))
		}
	}
	return folders
}

// codexSkillRoots lists the plugins' Skills for a shared Codex app-server. It
// reads the links in its home only once, so it is told of every change.
func (p *ServicePlugins) codexSkillRoots(ctx context.Context) []string {
	roots := []string{}
	for _, set := range p.launchSkills(ctx) {
		roots = append(roots, filepath.Join(set.dir, pluginSkillsFolder))
	}
	return roots
}

// linkCodexSkills links the plugins in the home of every Codex instance. Its
// accounts share the home's Skills.
func (p *ServicePlugins) linkCodexSkills() {
	configs, err := p.storage.ListProviders()
	if err != nil {
		log.Printf("Link the Skills of plugins for Codex: %v", err)
		return
	}
	sets := p.launchSkills(context.Background())
	for _, cfg := range configs {
		if cfg.Kind == "codex" {
			p.linkCodexHome(codexSharedHome(cfg, p.skills.environment(), p.skills.home, p.skills.home), sets)
		}
	}
}

// linkCodexHome makes home link exactly these plugins. A link that leads
// elsewhere is the user's, and stays.
func (p *ServicePlugins) linkCodexHome(home string, sets []servicePluginSkills) {
	if p == nil {
		return
	}
	if _, err := os.Stat(home); err != nil {
		return // Codex has not been used there.
	}
	p.links.Lock()
	defer p.links.Unlock()
	wanted := map[string]string{}
	for _, set := range sets {
		wanted[codexPluginLink+set.plugin] = set.dir
	}
	folder := filepath.Join(home, "skills")
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		link := filepath.Join(folder, entry.Name())
		target, linked := accountLinkTarget(link)
		if !linked || !strings.HasPrefix(entry.Name(), codexPluginLink) {
			continue
		}
		if dir := wanted[entry.Name()]; dir != "" && sameAccountPath(dir, target) {
			delete(wanted, entry.Name())
			continue
		}
		rel, err := filepath.Rel(accountPathKey(p.root), accountPathKey(target))
		_, missing := os.Stat(link)
		if err == nil && filepath.IsLocal(rel) || missing != nil && wanted[entry.Name()] != "" {
			if err := os.Remove(link); err != nil {
				log.Printf("Remove a plugin's link for Codex: %v", err)
			}
		}
	}
	if len(wanted) == 0 {
		return
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		log.Printf("Link the Skills of plugins for Codex: %v", err)
		return
	}
	for name, dir := range wanted {
		if _, err := os.Lstat(filepath.Join(folder, name)); err == nil {
			continue
		}
		if err := createAccountLink(dir, filepath.Join(folder, name)); err != nil {
			log.Printf("Link the Skills of plugins for Codex: %v", err)
		}
	}
}

// composerSkills lists the plugins' Skills for the Providers that do not list
// them by themselves. found are the Skills the Provider has already.
func (p *ServicePlugins) composerSkills(ctx context.Context, kind string, found []discoveredSkill) []discoveredSkill {
	if kind != "pi" && kind != "antigravity" {
		return nil
	}
	var added []discoveredSkill
	for _, set := range p.launchSkills(ctx) {
		for _, skill := range set.skills {
			if slices.ContainsFunc(found, func(own discoveredSkill) bool { return own.enabled && sameSkillName(own.name, skill.name) }) {
				continue
			}
			if kind == "pi" {
				skill.native, skill.invocation = true, "skill:"+skill.name
			}
			added = append(added, skill)
		}
	}
	return added
}

// userSkillOwners names the agents that use the user's own Skill in place of a
// plugin's of the same name, by the lowercase name. Codex and Claude Code keep
// both, and name the plugin's after the plugin.
func (s *SkillCatalog) userSkillOwners(ctx context.Context) map[string][]string {
	owners := map[string][]string{}
	configs, err := s.storage.ListProviders()
	if err != nil {
		return owners
	}
	off, source := s.disabled(), s.environment()
	for _, cfg := range configs {
		if !cfg.Enabled {
			continue
		}
		env, err := BuildProviderEnvironment(cfg, source, nil, s.home, s.home)
		if err != nil {
			continue
		}
		userHome := providerHome(cfg.Kind, env, s.home)
		var roots []skillRoot
		switch cfg.Kind {
		case "opencode":
			roots = openCodeSkillRoots(userHome, env)
		case "pi":
			roots = []skillRoot{{path: filepath.Join(userHome, ".agents", "skills")}, {path: filepath.Join(providerPiAgentDir(cfg, s.home, s.home), "skills")}}
		case "antigravity":
			for _, root := range antigravitySkillRoots(cfg, env, s.home, s.home, false) {
				roots = append(roots, root.skillRoot)
			}
		}
		for _, root := range roots {
			for _, skill := range scanSkillRoot(ctx, root) {
				name := strings.ToLower(skill.name)
				if !off(skill.path) && !slices.Contains(owners[name], cfg.DisplayName) {
					owners[name] = append(owners[name], cfg.DisplayName)
				}
			}
		}
	}
	return owners
}

// setDuplicateEnabled turns one of the user's own entries on or off.
func (p *ServicePlugins) setDuplicateEnabled(ctx context.Context, entry c.ServiceDuplicate, enabled bool) error {
	if !entry.Replaceable() {
		return nil
	}
	_, err := p.mcp.Handle(ctx, c.Request{Method: "provider.mcp.setEnabled",
		Params: []byte(mcpJSON(map[string]any{"providerInstanceId": entry.ProviderInstanceID, "name": entry.Name, "enabled": enabled}))})
	return err
}
