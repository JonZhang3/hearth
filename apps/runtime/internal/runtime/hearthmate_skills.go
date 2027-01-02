package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A role can have Skills of its own, in its folder. Each is a folder in
// "skills" there, as elsewhere. Hearth gives them only to the agents that work as
// the role, when it starts them: nothing goes into the agents' own folders.
const (
	hearthmateSkillsFolder = "skills"
	// hearthmateClaudeFolder is a Claude plugin that Hearth makes from the Skills.
	hearthmateClaudeFolder = ".claude-code"
	// skillListLimit is the most bytes that a list of Skills takes in an
	// agent's instructions.
	skillListLimit = 12_000
)

// hearthmates are the folders of the roles. There are none on a remote host.
func (s *SkillCatalog) hearthmates() hearthmateFolders {
	if s == nil || s.storage == nil || s.storage.providers == nil {
		return hearthmateFolders{}
	}
	return s.storage.providers.folders
}

// hearthmateOf is the ID of the role that a Chat works as, whose Skills it gets.
// It is empty for any other Chat, for a role that is gone, and for a side chat,
// which only asks about its parent.
func (s *SkillCatalog) hearthmateOf(thread c.ChatThread) string {
	folders := s.hearthmates()
	if folders.directory == "" || thread.Profile == nil || thread.IsSideChat() {
		return ""
	}
	id := thread.Profile.ID
	if id == "" {
		// An older Chat only knows the name that the role had then.
		owners, _ := folders.avatars.owners()
		for _, owner := range owners {
			if owner.Name != "" && strings.EqualFold(owner.Name, thread.Profile.Name) {
				id = owner.ID
			}
		}
	}
	if !c.ValidAgentModelID(id) {
		return ""
	}
	if info, err := os.Stat(filepath.Join(folders.directory, id)); err != nil || !info.IsDir() {
		return ""
	}
	return id
}

// hearthmateSkills lists the Skills of a role, by the names of their folders.
func (s *SkillCatalog) hearthmateSkills(ctx context.Context, id string) []discoveredSkill {
	if id == "" {
		return nil
	}
	root := antigravitySkillRoot{skillRoot: skillRoot{s.hearthmates().skills(id), "hearthmate", ""}}
	skills := root.scan(ctx)
	for i := range skills {
		skills[i].own = true
	}
	return skills
}

// launchRevision identifies what a launch for a role, if any, is told about Skills.
func (s *SkillCatalog) launchRevision(hearthmate string) string {
	revision := s.disabledRevision()
	if own := s.hearthmateSkills(context.Background(), hearthmate); len(own) > 0 {
		revision += "+" + hearthmateSkillsRevision(own)
	}
	return revision
}

// hearthmateSkillsRevision changes with the SKILL.md files, which agents read when
// they start.
func hearthmateSkillsRevision(skills []discoveredSkill) string {
	hash := sha256.New()
	for _, skill := range skills {
		_, _ = fmt.Fprintf(hash, "%q %s\n", skill.path, fileStamp(skill.path))
	}
	return fmt.Sprintf("%x", hash.Sum(nil)[:8])
}

// ownsSkill tells whether one of the role's Skills goes by one of these names.
func ownsSkill(own []discoveredSkill, names ...string) bool {
	return slices.ContainsFunc(own, func(skill discoveredSkill) bool {
		return slices.ContainsFunc(names, func(name string) bool { return sameSkillName(skill.name, name) || sameSkillName(skill.folder, name) })
	})
}

// skills is the folder with the Skills of a role.
func (h hearthmateFolders) skills(id string) string {
	return filepath.Join(h.directory, id, hearthmateSkillsFolder)
}

// hearthmateSkillsFolder is the folder a Codex thread of the role gets. Codex may
// only look into one that is there, and Skills can be added later.
func (s *SkillCatalog) hearthmateSkillsFolder(id string) string {
	if id == "" {
		return ""
	}
	folder := s.hearthmates().skills(id)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return ""
	}
	return folder
}

// claudePlugin returns a folder that Claude Code loads as the plugin "hearthmate"
// with the role's Skills. A plugin can also bring hooks and servers, which would run
// unasked, so it is a folder of its own that holds nothing else, whatever somebody
// who shared the role put there.
func (h hearthmateFolders) claudePlugin(id string) (string, error) {
	folder := filepath.Join(h.directory, id, hearthmateClaudeFolder)
	link, manifest := filepath.Join(folder, hearthmateSkillsFolder), filepath.Join(folder, ".claude-plugin")
	target, linked := accountLinkTarget(link)
	entries, _ := os.ReadDir(folder)
	// A copied folder may lead to the original's Skills.
	if len(entries) != 2 || !linked || !sameAccountPath(target, h.skills(id)) {
		if err := os.RemoveAll(folder); err != nil {
			return "", err
		}
		if err := os.MkdirAll(manifest, 0o700); err != nil {
			return "", err
		}
		if err := createAccountLink(h.skills(id), link); err != nil {
			return "", err
		}
	}
	return folder, writeChangedFile(filepath.Join(manifest, "plugin.json"), mcpJSON(map[string]string{"name": "hearthmate", "version": "1.0.0"})+"\n")
}

// antigravityFolder prepares the folder with the role's Skills for a place beside
// the workspace, from where Antigravity loads them.
func (h hearthmateFolders) antigravityFolder(id string) (string, error) {
	folder := h.skills(id)
	rule := "---\ntrigger: always_on\n---\nThe folder " + folder + " only holds skills that the user gave you. It is not part of the user's project: read the skills there, but never change or add a file. " +
		"When another skill has the same name as one of these, use the one from this folder.\n"
	err := writeChangedFile(filepath.Join(folder, ".agents", "skills.json"), `{"entries":[{"path":"."}]}`+"\n")
	return folder, errors.Join(err, writeChangedFile(filepath.Join(folder, ".agents", "rules", "hearth.md"), rule))
}

// replacedCodexSkills are the paths of the Skills that the role has one of the same
// name of its own for. Codex would offer both.
func (s *SkillCatalog) replacedCodexSkills(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, own []discoveredSkill) []string {
	if len(own) == 0 {
		return nil
	}
	userHome := providerHome(cfg.Kind, env, s.home)
	codexSkills := filepath.Join(agentConfigDir(cfg, env, userHome, s.home), "skills")
	// Codex unpacks those that it brings itself into .system, which a scan passes over.
	folders := []string{filepath.Join(userHome, ".agents", "skills"), codexSkills, filepath.Join(codexSkills, ".system")}
	for _, dir := range openCodeProjectDirs(cwd) {
		folders = append(folders, filepath.Join(dir, ".agents", "skills"), filepath.Join(dir, ".codex", "skills"))
	}
	for _, set := range s.services.launchSkills(ctx) {
		folders = append(folders, filepath.Join(set.dir, pluginSkillsFolder))
	}
	var paths []string
	for _, folder := range folders {
		for _, skill := range scanSkillRoot(ctx, skillRoot{path: folder}) {
			if ownsSkill(own, skill.name) && !slices.Contains(paths, skill.path) {
				paths = append(paths, skill.path)
			}
		}
	}
	return paths
}

// skillContext is what the agent of a Chat is told about Skills besides what it loads
// by itself. It is empty if there is nothing to tell.
//
//   - Grok loads none of those that Hearth adds, so they are listed, as are those it must
//     leave alone.
//   - Codex leaves out the descriptions of all Skills when there are many, and a thread
//     that began without the role's never loads them, so those are always listed.
//   - Any agent goes by what it read of a Skill before, unless it learns of a change.
func (service *ChatService) skillContext(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, thread c.ChatThread, cwd string) (string, error) {
	s := service.skills
	if s == nil {
		return "", nil
	}
	own := s.hearthmateSkills(ctx, config.Hearthmate)
	switch config.Kind {
	case "grok":
		rules, err := s.grokSkillRules(ctx, cwd, env, own)
		return joinInstructions(rules...), err
	case "codex":
		return skillList(own), nil
	}
	if len(own) == 0 {
		return "", nil
	}
	list := "<hearth_skills>\n<instructions>The skills in " + xmlText.Replace(s.hearthmates().skills(config.Hearthmate)) + " are your own. The user can change them at any time, so what you read of one for an earlier task may be out of date: load it again before you use it for a new task"
	if !slices.Contains(keepsInstructions, config.Kind) {
		return list + ".</instructions>\n</hearth_skills>", nil
	}
	// This agent is told once more whenever the context changes.
	list += ", unless its version is still the one you know.</instructions>\n"
	for _, skill := range own {
		list += xmlTag("skill", "name", skill.name, "version", skillVersion(skill)) + "</skill>\n"
	}
	return list + "</hearth_skills>", nil
}

// skillVersion changes with any file of a Skill: its SKILL.md can lead to the others.
func skillVersion(skill discoveredSkill) string {
	hash, folder := sha256.New(), filepath.Dir(skill.path)
	_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			_, _ = fmt.Fprintf(hash, "%q %s\n", path, fileStamp(path))
		}
		return nil // What can't be read does not keep the agent from the rest.
	})
	return fmt.Sprintf("%x", hash.Sum(nil)[:4])
}

// skillList names Skills for an agent that can't load them by itself. Those that
// their authors keep from the model stand apart. The role's own, which the user edits
// in Hearth, have a version.
func skillList(skills []discoveredSkill) string {
	var list strings.Builder
	left := 0
	add := func(instructions string, manual bool) {
		opened := false
		for _, skill := range skills {
			if skill.manual != manual {
				continue
			}
			version := ""
			if skill.own {
				version = skillVersion(skill)
			}
			line := xmlTag("skill", "name", skill.name, "path", skill.path, "version", version) + xmlText.Replace(skill.description) + "</skill>\n"
			if list.Len()+len(line) > skillListLimit {
				left++
				continue
			}
			if !opened {
				list.WriteString("<instructions>" + instructions + "</instructions>\n")
				opened = true
			}
			list.WriteString(line)
		}
	}
	add("These skills are available as well. When a task matches one, read its file first and follow it. When another skill has the same name as one of these, use the one listed here. When the version of one has changed since you read it, read its files again before you use it.", false)
	add("Use the following skills only when the user asks for them by name.", true)
	if left > 0 {
		fmt.Fprintf(&list, "<instructions>%d more skills are available but not listed here.</instructions>\n", left)
	}
	if list.Len() == 0 {
		return ""
	}
	return "<hearth_skills>\n" + list.String() + "</hearth_skills>"
}
