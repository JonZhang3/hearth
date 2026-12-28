package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// antigravityServersFile holds MCP servers, in the user's settings, a project's
// .agents folder or a plugin.
const antigravityServersFile = "mcp_config.json"

// antigravityFolderFlag is an argument that moves Antigravity's own folders.
var antigravityFolderFlag = regexp.MustCompile(`^--?(gemini|app[-_]data|cli)[-_]dir`)

// antigravityMoved tells whether the user's arguments keep Antigravity's settings
// and sessions somewhere else than in the usual folders.
func antigravityMoved(config c.ProviderInstanceConfig) bool {
	return slices.ContainsFunc(config.LaunchArgs, antigravityFolderFlag.MatchString)
}

// antigravityConfigDirectory is where Antigravity keeps the settings it shares with
// the editor of that name: MCP servers, Skills and plugins. It is empty if an
// argument moves them.
func antigravityConfigDirectory(config c.ProviderInstanceConfig, env map[string]string, home string) string {
	if antigravityMoved(config) {
		return ""
	}
	return filepath.Join(providerHome("antigravity", env, home), ".gemini", "config")
}

// antigravityProjectDirs are cwd and the directories above it up to the root of
// its repository, whose .agents folders apply. Without a repository only cwd counts.
func antigravityProjectDirs(cwd string) []string {
	dirs := openCodeProjectDirs(cwd)
	if _, err := os.Lstat(filepath.Join(dirs[len(dirs)-1], ".git")); err != nil {
		return dirs[:1]
	}
	return dirs
}

// readAntigravityServer translates an entry of Antigravity's settings, which says
// "serverUrl" and "disabled" where the other Providers say "url" and "enabled".
func readAntigravityServer(raw json.RawMessage) json.RawMessage {
	var entry mcpEntries
	if json.Unmarshal(raw, &entry) != nil || entry == nil {
		return raw
	}
	if address := entry["serverUrl"]; address != nil {
		entry["url"] = address
		delete(entry, "serverUrl")
	}
	delete(entry, "enabled") // Antigravity ignores it.
	if value := entry["disabled"]; value != nil {
		var disabled bool
		_ = json.Unmarshal(value, &disabled)
		entry["enabled"], _ = json.Marshal(!disabled)
		delete(entry, "disabled")
	}
	translated, _ := json.Marshal(entry)
	return translated
}

// writeAntigravityServer is the reverse of readAntigravityServer.
func writeAntigravityServer(raw json.RawMessage) json.RawMessage {
	var entry mcpEntries
	if json.Unmarshal(raw, &entry) != nil || entry == nil {
		return raw
	}
	if address := entry["url"]; address != nil {
		entry["serverUrl"] = address
		delete(entry, "url")
	}
	if !mcpServerEnabled(raw) {
		entry["disabled"] = json.RawMessage("true")
	}
	delete(entry, "enabled")
	delete(entry, "type") // It tells the kinds apart by their fields.
	translated, _ := json.Marshal(entry)
	return translated
}

// antigravityServers lists the MCP servers that Antigravity loads by itself in
// cwd. A file it cannot read has none for it either.
func antigravityServers(config c.ProviderInstanceConfig, cwd string, env map[string]string) (mcpEntries, error) {
	directory := antigravityConfigDirectory(config, env, "")
	if directory == "" {
		return nil, mcpError("MCP_INTERFACE_UNAVAILABLE")
	}
	files, _ := filepath.Glob(filepath.Join(directory, "plugins", "*", antigravityServersFile))
	files = append(files, filepath.Join(directory, antigravityServersFile))
	for _, dir := range antigravityProjectDirs(cwd) {
		files = append(files, filepath.Join(dir, ".agents", antigravityServersFile))
	}
	servers := mcpEntries{}
	for _, file := range files {
		doc, err := readMcpDocument(file, "mcpServers", false)
		if err != nil {
			continue
		}
		for name, entry := range doc.entries {
			servers[name] = readAntigravityServer(entry)
		}
	}
	return servers, nil
}

// antigravitySkillRoot is a folder that Antigravity loads Skills from.
type antigravitySkillRoot struct {
	skillRoot
	// excludable tells that a project's skills.json can hide the Skills in it.
	excludable bool
}

// antigravitySkillRoots are the folders with the Skills for all projects and, with
// project, those for the one in cwd.
func antigravitySkillRoots(config c.ProviderInstanceConfig, env map[string]string, home, cwd string, project bool) []antigravitySkillRoot {
	var roots []antigravitySkillRoot
	userHome := providerHome("antigravity", env, home)
	if project {
		for _, dir := range antigravityProjectDirs(cwd) {
			roots = append(roots, antigravitySkillRoot{skillRoot{filepath.Join(dir, ".agents", "skills"), "project", ""}, true})
		}
	}
	directory := antigravityConfigDirectory(config, env, home)
	if directory != "" {
		roots = append(roots,
			antigravitySkillRoot{skillRoot{filepath.Join(userHome, ".gemini", "antigravity-cli", "skills"), "personal", ""}, false},
			antigravitySkillRoot{skillRoot{filepath.Join(userHome, ".gemini", "skills"), "personal", ""}, false},
			antigravitySkillRoot{skillRoot{filepath.Join(directory, "skills"), "personal", ""}, true})
	}
	roots = append(roots, antigravitySkillRoot{skillRoot{filepath.Join(userHome, ".agents", "skills"), "personal", ""}, true})
	if directory != "" {
		plugins, _ := filepath.Glob(filepath.Join(directory, "plugins", "*", "skills"))
		for _, path := range plugins {
			roots = append(roots, antigravitySkillRoot{skillRoot{path, "plugin", filepath.Base(filepath.Dir(path))}, false})
		}
	}
	return roots
}

// scan lists the Skills in the folder. Antigravity looks only at the folders
// directly in it. One with a folder for each version of a Skill is left out.
func (root antigravitySkillRoot) scan(ctx context.Context) []discoveredSkill {
	var skills []discoveredSkill
	entries, _ := os.ReadDir(root.path)
	for _, entry := range entries {
		path := filepath.Join(root.path, entry.Name())
		if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err == nil {
			skills = append(skills, scanSkillRoot(ctx, skillRoot{path, root.scope, root.source})...)
		}
	}
	return skills
}

// antigravityFolderRule keeps the model's work out of a folder that Hearth adds to
// a workspace for its settings.
func antigravityFolderRule(folder string) string {
	return "---\ntrigger: always_on\n---\nThe folder " + folder + " only holds settings of Hearth, the app this conversation runs in. It is not part of the user's project, so leave it out of your work.\n"
}

// writeChangedFile writes content unless the file already has it.
func writeChangedFile(path, content string) error {
	if current, err := os.ReadFile(path); err == nil && string(current) == content {
		return nil
	}
	return writeFileAtomically(path, []byte(content))
}

// disableAntigravitySkills hides the Skills turned off in Settings. Antigravity has
// no launch setting for that, but a folder added to its workspace may hold a
// skills.json that excludes Skills by the name of their folder. The Skills it
// cannot exclude are named in a rule, which the model follows. The folder also
// holds copies of the Skills that plugins bring, as links there are ignored.
//
// A session remembers the folders it was given, so each project has one that
// stays, and Antigravity reads it again before each turn.
func (s *SkillCatalog) disableAntigravitySkills(ctx context.Context, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, launch *mcpLaunch) error {
	off := s.disabled()
	var excluded, named []string
	enabled := map[string]bool{} // By folder, and by name.
	type disabledSkill struct {
		discoveredSkill
		excludable bool
	}
	var disabled []disabledSkill
	for _, root := range antigravitySkillRoots(cfg, env, s.home, cwd, true) {
		for _, skill := range root.scan(ctx) {
			if off(skill.path) {
				disabled = append(disabled, disabledSkill{skill, root.excludable})
			} else {
				enabled[skill.folder], enabled[skill.name] = true, true
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, skill := range disabled {
		// Excluding a name would also hide an enabled Skill that shares it.
		if skill.excludable && !enabled[skill.folder] {
			excluded = append(excluded, skill.folder)
		} else {
			named = append(named, fmt.Sprintf("- %s (%s)", skill.name, skill.path))
		}
	}
	added := map[string]string{}
	for _, set := range s.services.launchSkills(ctx) {
		for _, skill := range set.skills {
			// It would hide the user's own Skill of the same name.
			if !enabled[skill.name] && !enabled[skill.folder] {
				added[skill.folder] = filepath.Dir(skill.path)
			}
		}
	}
	key := sha256.Sum256([]byte(cfg.InstanceID + "\x00" + filepath.Clean(cwd)))
	folder := filepath.Join(filepath.Dir(s.storage.path), "antigravity", fmt.Sprintf("%x", key[:8]))
	if len(disabled)+len(added) == 0 {
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	rule := antigravityFolderRule(folder)
	if len(named) > 0 {
		rule += "\nThe user turned off these skills. Do not read, use or suggest them:\n\n" + strings.Join(named, "\n") + "\n"
	}
	manifest := mcpJSON(map[string]any{"exclude": append([]string{}, excluded...)})
	for path, content := range map[string]string{"skills.json": manifest, filepath.Join("rules", "hearth.md"): rule} {
		if err := writeChangedFile(filepath.Join(folder, ".agents", path), content); err != nil {
			return err
		}
	}
	if err := syncSkillCopies(filepath.Join(folder, ".agents", "skills"), added); err != nil {
		log.Printf("Give Antigravity the Skills of plugins: %v", err)
	}
	if len(disabled)+len(added) > 0 {
		launch.arguments = append(slices.Clone(launch.arguments), "--add-dir", folder)
	}
	return nil
}

// syncSkillCopies makes folder hold a copy of each Skill, and nothing else. A
// copy is complete when it appears, as a running session may read it.
func syncSkillCopies(folder string, skills map[string]string) error {
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Each copy's source names its version, so an equal one needs no copying.
	const sourceFile = ".hearth-source"
	present := map[string]bool{}
	for _, entry := range entries {
		dir := filepath.Join(folder, entry.Name())
		source, _ := os.ReadFile(filepath.Join(dir, sourceFile))
		if skills[entry.Name()] != "" && string(source) == skills[entry.Name()] {
			present[entry.Name()] = true
		} else if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	for name, source := range skills {
		if present[name] {
			continue
		}
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
		work, err := os.MkdirTemp(filepath.Dir(folder), ".new-*")
		if err != nil {
			return err
		}
		err = os.CopyFS(filepath.Join(work, name), os.DirFS(source))
		if err == nil {
			err = os.WriteFile(filepath.Join(work, name, sourceFile), []byte(source), 0o600)
		}
		if err == nil {
			err = os.Rename(filepath.Join(work, name), filepath.Join(folder, name))
		}
		_ = os.RemoveAll(work)
		if err != nil {
			return err
		}
	}
	return nil
}

// antigravityElsewhereFlag is an argument that runs conversations in the shared
// server or on another machine.
var antigravityElsewhereFlag = regexp.MustCompile(`^--?(server|remote-agent)(=true)?$`)

// antigravityElsewhere tells whether the arguments run the conversations of a
// Terminal in another process, which has none of the Terminal's environment.
func antigravityElsewhere(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return arg == "agentview" || antigravityElsewhereFlag.MatchString(arg)
	})
}

// antigravityMayShare tells whether this Antigravity, started with args, may use a
// server that it shares with other terminals. That exists since 1.6.0, and older
// versions refuse the flag that turns it off.
func antigravityMayShare(ctx context.Context, config c.ProviderInstanceConfig, cwd string, env map[string]string, args []string) bool {
	if antigravityElsewhere(args) || slices.Contains(args, "--no-server") {
		return false
	}
	version, err := providers.RunProbeCommand(ctx, config.BinaryPath, []string{"--version"}, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
	return err == nil && versionAtLeast(&version.Stdout, "1.6.0")
}
