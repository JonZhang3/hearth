package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// composerSkills resolves discovery against a local worktree and its selected
// Provider. Settings never calls this worktree-scoped path.
func (s *SkillCatalog) composerSkills(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string) ([]discoveredSkill, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	found, err := discoverSkillsInEnvironment(ctx, cfg, s.home, cwd, s.environment(), env, true, true)
	found = append(found, s.services.composerSkills(ctx, cfg.Kind, found)...)
	// The role's own come first, in place of others with the same name.
	own := s.hearthmateSkills(ctx, cfg.Hearthmate)
	replaced := func(item discoveredSkill) bool { return !item.command && ownsSkill(own, item.name) }
	found = slices.DeleteFunc(found, replaced)
	switch cfg.Kind {
	case "pi":
		for _, skill := range own {
			skill.native, skill.invocation = true, "skill:"+skill.name
			found = append(found, skill)
		}
		return found, err
	case "claude", "opencode":
		// They list the role's themselves.
	default:
		found = append(slices.Clone(own), found...)
	}
	authoritative := map[string]bool{}
	for _, item := range found {
		if path := skillPath(item.path); path != "" {
			authoritative[path] = true
		}
	}
	fallback := scanSkillRoot(ctx, skillRoot{filepath.Join(cwd, ".agents", "skills"), "project", ""})
	fallback = append(fallback, scanSkillRoot(ctx, skillRoot{filepath.Join(s.home, ".agents", "skills"), "personal", ""})...)
	fallback = slices.DeleteFunc(fallback, func(item discoveredSkill) bool { return authoritative[skillPath(item.path)] || replaced(item) })
	if len(fallback) > 0 {
		err = nil
	}
	return append(fallback, found...), err
}

func (s *SkillCatalog) composerResources(ctx context.Context, request c.Request, accounts *ProviderAccountExecutions) ([]c.ChatResource, error) {
	var input struct{ WorktreeID, ProviderInstanceID, ThreadID string }
	if json.Unmarshal(request.Params, &input) != nil || input.WorktreeID == "" || input.ProviderInstanceID == "" {
		return nil, skillError("INVALID_REQUEST", "Worktree and Provider are required.")
	}
	worktree, err := s.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	binding, err := s.storage.ResolveWorktreeBinding(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	resources := []c.ChatResource{}
	if worktree == nil || binding == nil || binding.Host.Kind != "local" || worktree.Availability != "available" {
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
	cfg := configs[i]
	var requested **string
	hearthmate := ""
	if input.ThreadID != "" {
		snap, err := s.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
		if err != nil {
			return nil, err
		}
		hearthmate = s.hearthmateOf(snap.Thread)
		if snap.Thread.WorktreeID != worktree.ID || snap.Thread.ProviderInstanceID == nil || *snap.Thread.ProviderInstanceID != cfg.InstanceID {
			return nil, errors.New("Composer resource owner changed")
		}
		if len(snap.Thread.ProviderAccountID) > 0 {
			var id *string
			if err := json.Unmarshal(snap.Thread.ProviderAccountID, &id); err != nil {
				return nil, err
			}
			requested = &id
		}
	}
	var overrides map[string]*string
	if accounts != nil {
		owned, err := accounts.ResolveIn(worktree.ID, cfg, requested)
		if err != nil {
			return nil, err
		}
		cfg, overrides = owned.Config, owned.EnvironmentOverrides
	}
	env, err := BuildProviderEnvironment(cfg, s.environment(), overrides, s.home, worktree.Path)
	if err != nil {
		return nil, err
	}
	cfg.Hearthmate = hearthmate
	return s.composerResourcesFor(ctx, cfg, worktree.Path, env, nil)
}

type composerSkillSource struct {
	template, path string
	// own is set for a Skill of the role that the Chat works as.
	own bool
}

func (s *SkillCatalog) composerResourcesFor(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, sources map[string]composerSkillSource) ([]c.ChatResource, error) {
	resources := []c.ChatResource{}
	discovered, err := s.composerSkills(ctx, cfg, cwd, env)
	if err != nil {
		return nil, err
	}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	var live []c.ChatResource
	byFolder := false
	if cfg.Kind == "claude" || cfg.Kind == "opencode" {
		if live, byFolder, err = s.nativeComposerResources(ctx, cfg, cwd, env, sources); err != nil {
			return nil, err
		}
	}
	// called is the name the Provider lists a Skill by.
	called := func(skill discoveredSkill) string {
		if byFolder && skill.folder != "" {
			return strings.ToLower(skill.folder)
		}
		return strings.ToLower(strings.TrimSpace(skill.name))
	}
	names := map[string]bool{}
	// A disabled file-backed Skill must not reappear under a native invocation of the same name.
	disabled := map[string]bool{}
	for _, skill := range discovered {
		path := skillPath(skill.path)
		if !skill.enabled || path != "" && slices.Contains(settings.DisabledSkillIDs, skillID("path\x00"+path)) {
			disabled[called(skill)] = true
			if cfg.Kind == "claude" && skill.scope == "plugin" {
				disabled[strings.ToLower(claudePluginSkill(path))] = true
			}
		}
	}
	for _, item := range live {
		name := strings.ToLower(item.Name)
		if item.Kind != "agent" {
			if names[name] || name == "" || core.UTF16Length(name) > 256 || strings.ContainsAny(name, " \t\r\n/") || item.Kind == "skill" && disabled[name] {
				continue
			}
			names[name] = true
		}
		resources = append(resources, item)
	}

	for _, skill := range discovered {
		name := called(skill)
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
			if cfg.Kind == "pi" && sources != nil {
				sources[skill.invocation] = composerSkillSource{path: path, own: skill.own}
			}
		}
		resources = append(resources, resource)
		names[name] = true
	}
	if s.plugins != nil {
		resources = append(resources, s.plugins.Resources(ctx, s.policy)...)
	}
	return resources, nil
}

// nativeComposerResources lists what the Provider itself offers. byFolder tells
// that it names a Skill after its folder, as OpenCode 2 does.
func (s *SkillCatalog) nativeComposerResources(parent context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, sources map[string]composerSkillSource) ([]c.ChatResource, bool, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	var resources []c.ChatResource
	if cfg.Kind == "claude" {
		claudeLaunchEnvironment(env)
		// List what a Chat can use, which leaves out the disabled Skills.
		launch := mcpLaunch{arguments: cfg.LaunchArgs, cleanup: func() {}}
		defer func() { launch.cleanup() }()
		if err := s.applyDisabled(ctx, cfg, cwd, env, &launch); err != nil {
			return nil, false, err
		}
		cfg.LaunchArgs = launch.arguments
		init, err := readClaudeInitialization(ctx, cfg, providers.ProbeCommandOptions{Cwd: cwd, Kind: cfg.Kind, Env: probeEnvironmentEntries(env)})
		if err != nil {
			return nil, false, err
		}
		for _, cmd := range init.Commands {
			if cmd.Name == "clear" {
				continue // Hearth has its own.
			}
			item := c.ChatResource{Kind: "skill", Execution: "native", Invocation: cmd.Name, Name: cmd.Name, Description: cmd.Description}
			if cmd.ArgumentHint != "" {
				item.ArgumentHint = &cmd.ArgumentHint
			}
			if len(cmd.Aliases) > 0 {
				item.Aliases = &cmd.Aliases
			}
			resources = append(resources, item)
		}
		return resources, false, nil
	}
	conn, closeWorktree, err := s.chats.openCodeWorktree(ctx, cfg, cwd, env)
	if err != nil {
		return nil, false, err
	}
	defer closeWorktree()
	catalog, err := conn.commands(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, cmd := range catalog {
		item := c.ChatResource{Kind: "command", Name: cmd.Name, Description: cmd.Description}
		if hint := strings.TrimSpace(strings.Join(cmd.Hints, " ")); hint != "" {
			item.ArgumentHint = &hint
		}
		if cmd.Skill != "" {
			if sources != nil {
				sources[cmd.Name] = composerSkillSource{template: cmd.Template}
			}
			item.Kind, item.Execution, item.Invocation = "skill", "native", cmd.Name
		}
		resources = append(resources, item)
	}
	agents, err := conn.agents(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, agent := range agents {
		resources = append(resources, c.ChatResource{Kind: "agent", Name: agent.ID})
	}
	return resources, conn.v2, nil
}

// Resolve typed and selected invocations against the catalog belonging to this turn.
func (s *SkillCatalog) resolveComposerInvocation(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, input c.ChatSendInput, prompt string) (string, string, error) {
	marker := chatDraftNativeCommand(input)
	names := InvokedSkillNames(input.Content)
	var selected []string
	for _, span := range core.ReadChatDocument(input.Content, input.Document).Inline {
		if span.Invocation != "" {
			selected = append(selected, span.Invocation)
			if !slices.Contains(names, span.Invocation) {
				names = append(names, span.Invocation)
			}
		}
	}
	if len(names) == 0 {
		return prompt, "", nil
	}
	sources := map[string]composerSkillSource{}
	resources, err := s.composerResourcesFor(ctx, cfg, cwd, env, sources)
	if err != nil {
		return "", "", err
	}
	leading := ""
	if text := strings.Fields(input.Content); len(text) > 0 && strings.HasPrefix(input.Content, "/") {
		leading = strings.TrimPrefix(text[0], "/")
	}
	if cfg.Kind == "claude" && core.ChatClearCommand(input.Content, cfg.Kind, resources) {
		// Claude would leave the Chat's session for an empty one.
		return "", "", sshPromptError("CHAT_COMMAND_UNSUPPORTED", "A message cannot clear a Chat. Start a new Chat instead.")
	}
	if s.plugins != nil {
		if err := s.plugins.AssertAvailable(ctx, s.policy, input.Content); err != nil {
			return "", "", err
		}
	}
	var native []string
	command := ""
	for _, item := range resources {
		if item.PluginOwner != nil || s.plugins != nil && len(s.plugins.Calls("/"+item.Name)) != 0 {
			continue
		}
		switch {
		case item.Kind == "command" && item.Name == leading:
			command = item.Name
		case item.Kind == "skill" && item.Execution == "native" && slices.Contains(names, item.Invocation):
			native = append(native, item.Invocation)
		}
	}
	if marker != "" && marker != command && !slices.Contains(native, marker) {
		return "", "", errors.New("The selected Provider command is unavailable")
	}
	if cfg.Kind == "pi" && strings.HasPrefix(leading, "skill:") && !slices.Contains(native, leading) {
		return "", "", errors.New("The selected Pi skill is unavailable")
	}
	if cfg.Kind == "pi" {
		for _, name := range selected {
			if strings.HasPrefix(name, "skill:") && !slices.Contains(native, name) {
				return "", "", errors.New("The selected Pi skill is unavailable")
			}
		}

	}
	if command != "" && len(native) > 0 && (cfg.Kind == "opencode" || cfg.Kind == "pi") {
		return "", "", errors.New("Send the Provider command separately from other Skills")
	}
	expanded, err := s.expandComposerSkills(ctx, cfg, env, cwd, prompt, input.Content, native, selected...)
	if err != nil {
		return "", "", err
	}
	// Pi may have another Skill by the name of one of the role's.
	if command == "" && len(native) == 1 && native[0] == leading && expanded == prompt && !sources[leading].own {
		command = leading
	}
	if command != "" {
		if expanded != prompt {
			return "", "", errors.New("Send the Provider command separately from other Skills")
		}
		return prompt, command, nil
	}
	var instructions []string
	for _, name := range native {
		switch cfg.Kind {
		case "pi":
			path := sources[name].path
			if path == "" {
				return "", "", errors.New("The selected Pi skill must be invoked at the start of a separate message")
			}
			root, err := os.OpenRoot(filepath.Dir(path))
			if err != nil {
				return "", "", err
			}
			body, err := readSkillRootFile(root, filepath.Base(path))
			_ = root.Close()
			if err != nil {
				return "", "", err
			}
			instructions = append(instructions, "## /"+name+" ("+path+")\n\n"+strings.TrimSpace(string(body)))
		case "claude":
			instructions = append(instructions, "Invoke the requested Claude Skill with the Skill tool: "+name)
		case "opencode":
			body := strings.TrimSpace(sources[name].template)
			if body == "" {
				return "", "", errors.New("OpenCode Skill instructions are unavailable")
			}
			instructions = append(instructions, "## /"+name+"\n\n"+body)
		}
	}
	if len(instructions) > 0 {
		expanded = strings.Join(instructions, "\n\n") + "\n\n---\n\n" + expanded
	}
	return expanded, "", nil
}

// Expand only explicitly invoked, enabled Skills. Resolve again at send time
// so cached suggestions cannot use a Skill disabled in Settings.
func (s *SkillCatalog) expandComposerSkills(ctx context.Context, cfg c.ProviderInstanceConfig, env map[string]string, cwd, prompt, invocation string, nativeNames []string, selectedSkills ...string) (string, error) {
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

		items, err := s.composerSkills(ctx, cfg, cwd, env)
		if err != nil && (ctx.Err() != nil || len(selectedSkills) > 0 && len(items) == 0) {
			return "", err
		}
		settings, err := s.storage.GetProviderApplicationSettings()
		if err != nil {
			return "", err
		}
		var bodies []string
		for _, name := range names {
			if slices.Contains(nativeNames, name) {
				continue
			}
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
				return "", skillError("SKILL_NOT_MANAGEABLE", "The selected Skill is unavailable in this Worktree or Provider.")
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
