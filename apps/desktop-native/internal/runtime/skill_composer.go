package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// composerSkills resolves discovery against a local workspace and its selected
// Provider. Settings never calls this workspace-scoped path.
func (s *SkillCatalog) composerSkills(parent context.Context, cfg c.ProviderInstanceConfig, cwd string) ([]discoveredSkill, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	found, err := discoverProviderSkills(ctx, cfg, s.home, cwd, s.environment(), true, true)
	if cfg.Kind == "pi" {
		return found, err
	}
	authoritative := map[string]bool{}
	for _, item := range found {
		if path := skillPath(item.path); path != "" {
			authoritative[path] = true
		}
	}
	fallback := scanSkillRoot(ctx, skillRoot{filepath.Join(cwd, ".agents", "skills"), "project", ""})
	fallback = append(fallback, scanSkillRoot(ctx, skillRoot{filepath.Join(s.home, ".agents", "skills"), "personal", ""})...)
	fallback = slices.DeleteFunc(fallback, func(item discoveredSkill) bool { return authoritative[skillPath(item.path)] })
	if len(fallback) > 0 {
		err = nil
	}
	return append(fallback, found...), err
}

func (s *SkillCatalog) composerResources(ctx context.Context, request c.Request) ([]c.ChatResource, error) {
	var input struct{ WorkspaceID, ProviderInstanceID string }
	if json.Unmarshal(request.Params, &input) != nil || input.WorkspaceID == "" || input.ProviderInstanceID == "" {
		return nil, skillError("INVALID_REQUEST", "Workspace and Provider are required.")
	}
	workspace, err := s.storage.GetWorkspace(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	binding, err := s.storage.ResolveWorkspaceBinding(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	resources := []c.ChatResource{}
	if workspace == nil || binding == nil || binding.Host.Kind != "local" || workspace.Availability != "available" {
		return resources, nil
	}
	configs, err := s.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(configs, func(p c.ProviderInstanceConfig) bool { return p.InstanceID == input.ProviderInstanceID && p.Enabled })
	if i < 0 {
		return resources, nil
	}
	discovered, err := s.composerSkills(ctx, configs[i], workspace.Path)
	if err != nil {
		return nil, err
	}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	if configs[i].Kind == "opencode" {
		catalogCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		env, err := BuildProviderEnvironment(configs[i], s.environment(), nil, s.home, workspace.Path)
		if err == nil {
			request, closeWorkspace, err := openCodeWorkspace(catalogCtx, configs[i], workspace.Path, env)
			if err == nil {
				defer closeWorkspace()
				var catalog []struct{ Name, Description, Source string }
				if _, err := request(catalogCtx, "GET", "/command", nil, &catalog); err == nil {
					for _, item := range catalog {
						name := strings.ToLower(item.Name)
						if item.Source == "skill" || name == "" || names[name] || core.UTF16Length(name) > 256 || strings.ContainsAny(name, " \t\r\n/") {
							continue
						}
						names[name] = true
						resources = append(resources, c.ChatResource{Kind: "command", Name: item.Name, Description: item.Description})
					}
				}
			}
		}
	}
	for _, skill := range discovered {
		name := strings.ToLower(strings.TrimSpace(skill.name))
		path := skillPath(skill.path)
		if name == "" || names[name] || !skill.enabled || path != "" && slices.Contains(settings.DisabledSkillIDs, skillID("path\x00"+path)) {
			continue
		}
		if path == "" && !skill.native {
			continue
		}
		if skill.command {
			resources = append(resources, c.ChatResource{Kind: "command", Name: skill.name, Description: skill.description})
			names[name] = true
			continue
		}
		scope := skill.scope
		resource := c.ChatResource{Kind: "skill", Name: skill.name, Description: skill.description, Scope: &scope, Execution: "file", Invocation: skill.name}
		if skill.native {
			resource.Execution, resource.Invocation = "native", skill.invocation
		}
		resources = append(resources, resource)
		names[name] = true
	}
	if s.plugins != nil {
		resources = append(resources, s.plugins.Resources(ctx, s.policy)...)
	}
	return resources, nil
}

// Expand only explicitly invoked, enabled Skills. Resolve again at send time
// so cached suggestions cannot use a Skill disabled in Settings.
func (s *SkillCatalog) expandComposerSkills(ctx context.Context, cfg c.ProviderInstanceConfig, cwd, prompt, invocation string, selectedSkills ...string) (string, error) {
	names := InvokedSkillNames(invocation)
	for _, name := range selectedSkills {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return prompt, nil
	}
	var pluginCalls []PluginCall
	if s.plugins != nil {
		pluginCalls = s.plugins.Calls(invocation)
		if err := s.plugins.AssertAvailable(ctx, s.policy, invocation); err != nil {
			return "", err
		}
	}
	if cfg.Kind != "pi" {
		items, err := s.composerSkills(ctx, cfg, cwd)
		if err != nil && (ctx.Err() != nil || len(selectedSkills) > 0 && len(items) == 0) {
			return "", err
		}
		settings, err := s.storage.GetProviderApplicationSettings()
		if err != nil {
			return "", err
		}
		var bodies []string
		for _, name := range names {
			if s.plugins != nil && len(s.plugins.Calls("/"+name)) > 0 {
				continue
			}
			disabled, selected := false, false
			for _, skill := range items {
				if skill.name != name || skill.native {
					continue
				}
				path := skillPath(skill.path)
				if path == "" {
					continue
				}
				if !skill.enabled || slices.Contains(settings.DisabledSkillIDs, skillID("path\x00"+path)) {
					disabled = true
					continue
				}
				root, err := os.OpenRoot(filepath.Dir(path))
				if err != nil {
					return "", err
				}
				body, err := readSkillRootFile(root, "SKILL.md")
				_ = root.Close()
				if err != nil {
					return "", err
				}
				bodies = append(bodies, "## /"+name+"\n\n"+strings.TrimSpace(string(body)))
				selected = true
				break
			}
			if disabled && !selected {
				return "", skillError("SKILL_NOT_MANAGEABLE", "This Skill is disabled. Enable it in Settings → Skills or remove it from your message.")
			}
			if !selected && slices.Contains(selectedSkills, name) {
				return "", skillError("SKILL_NOT_MANAGEABLE", "The selected Skill is unavailable in this Workspace or Provider.")
			}
		}
		if len(bodies) > 0 {
			prompt = "The user invoked skill(s) with /name. Follow every instruction in each skill body.\n\n" + strings.Join(bodies, "\n\n") + "\n\n---\n\n" + prompt
		}
	}
	if len(pluginCalls) > 0 {
		return s.plugins.ExpandCalls(ctx, s.policy, pluginCalls, prompt)
	}
	return prompt, nil
}
