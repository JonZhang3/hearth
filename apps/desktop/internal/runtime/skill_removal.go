package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// personalSkillRoots are the resolved directories where the user installs
// Skills for any configured Provider instance.
func (s *SkillCatalog) personalSkillRoots(configs []c.ProviderInstanceConfig, env map[string]string) []string {
	paths := sharedSkillRoots(s.home, env)
	for _, cfg := range configs {
		providerEnv, err := BuildProviderEnvironment(cfg, env, nil, s.home, s.home)
		if err != nil {
			continue
		}
		userHome := providerHome(cfg.Kind, providerEnv, s.home)
		paths = append(paths, filepath.Join(userHome, ".agents", "skills"))
		switch cfg.Kind {
		case "claude", "codex", "pi":
			paths = append(paths, filepath.Join(agentConfigDir(cfg, providerEnv, userHome, s.home), "skills"))
		case "antigravity":
			for _, root := range antigravitySkillRoots(cfg, providerEnv, s.home, s.home, false) {
				if root.scope == "personal" {
					paths = append(paths, root.path)
				}
			}
		case "grok":
			for _, root := range grokSkillRoots(providerEnv, s.home, s.home, false) {
				paths = append(paths, root.path)
			}
		case "opencode":
			for _, root := range openCodeSkillRoots(userHome, providerEnv) {
				paths = append(paths, root.path)
			}
		}
	}
	var roots []string
	for _, path := range paths {
		if resolved, err := realpath.Resolve(path); err == nil && filepath.IsAbs(resolved) && !slices.Contains(roots, resolved) {
			roots = append(roots, resolved)
		}
	}
	return roots
}

// agentConfigDir is the directory in which Claude, Codex or Pi keeps its
// Skills and sessions.
func agentConfigDir(cfg c.ProviderInstanceConfig, env map[string]string, userHome, home string) string {
	switch cfg.Kind {
	case "pi":
		return providerPiAgentDir(cfg, home, home)
	case "codex":
		if dir := env["CODEX_HOME"]; filepath.IsAbs(dir) {
			return dir
		}
		return filepath.Join(userHome, ".codex")
	}
	if dir := env["CLAUDE_CONFIG_DIR"]; filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(userHome, ".claude")
}

// containsPath reports whether path is dir or inside it.
func containsPath(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// removableSkill is the directory that deleting the Skill moves to the Trash.
// A Skill linked from elsewhere, such as a checkout the user works in, has none.
func removableSkill(roots []string, item skillRecord) string {
	if item.Scope != "personal" || !item.Manageable {
		return ""
	}
	dir := filepath.Dir(item.path)
	if slices.ContainsFunc(roots, func(root string) bool { return containsPath(dir, root) }) ||
		!slices.ContainsFunc(roots, func(root string) bool { return containsPath(root, dir) }) {
		return ""
	}
	return dir
}

// skillInstallation is how the personal directories refer to a Skill.
type skillInstallation struct {
	names []string // Directories and links that lead to it.
	added int64    // When the newest of them was put there.
}

func skillInstallations(roots []string) map[string]skillInstallation {
	found := map[string]skillInstallation{}
	for _, root := range roots {
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			path := skillPath(filepath.Join(root, entry.Name(), "SKILL.md"))
			info, err := entry.Info()
			if path == "" || err != nil {
				continue
			}
			item := found[path]
			item.names = append(item.names, entry.Name())
			item.added = max(item.added, fileChangeTime(info))
			found[path] = item
		}
	}
	return found
}

// skillAddedAt is when the Skill was installed. Unpacking or copying one keeps
// the file's old modification time, so without an installer's record this is
// the newest time the file system noted.
func skillAddedAt(item skillRecord, installed skillInstallation) string {
	if item.Source != nil && item.Source.InstalledAt != "" {
		return item.Source.InstalledAt
	}
	if item.path == "" {
		return ""
	}
	info, err := os.Stat(item.path)
	if err != nil {
		return ""
	}
	added := max(installed.added, info.ModTime().UnixNano(), fileChangeTime(info))
	return time.Unix(0, added).UTC().Format(time.RFC3339)
}

func sameSkillName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// removalPaths are the directories of every copy behind a row that can be
// deleted. One inside another goes with it.
func removalPaths(roots []string, records map[string]skillRecord, name string) []string {
	var paths []string
	for _, record := range records {
		if dir := removableSkill(roots, record); dir != "" && sameSkillName(record.Name, name) {
			paths = append(paths, dir)
		}
	}
	slices.Sort(paths)
	return slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
		return slices.ContainsFunc(paths, func(other string) bool { return other != path && containsPath(other, path) })
	})
}

// skillRemoval describes what deleting a row does, for the user to confirm.
func (s *SkillCatalog) skillRemoval(roots []string, links []skillLink, records map[string]skillRecord, name string) *c.SkillRemoval {
	paths := removalPaths(roots, records, name)
	if len(paths) == 0 {
		return nil
	}
	removal := &c.SkillRemoval{}
	for _, path := range paths {
		removal.Directories = append(removal.Directories, abbreviateHome(path, s.home))
	}
	for _, link := range skillLinksTo(links, paths) {
		removal.Links = append(removal.Links, abbreviateHome(link, s.home))
	}
	for _, record := range records {
		gone := record.path != "" && slices.ContainsFunc(paths, func(path string) bool { return containsPath(path, record.path) })
		same := sameSkillName(record.Name, name)
		switch {
		case gone && !same:
			removal.Includes = append(removal.Includes, record.Name)
		case !gone && same && record.path != "":
			removal.Keeps = append(removal.Keeps, abbreviateHome(filepath.Dir(record.path), s.home))
		case !gone && same && record.PluginOwner == nil:
			removal.Keeps = append(removal.Keeps, record.Providers[0].DisplayName)
		}
	}
	slices.Sort(removal.Includes)
	slices.Sort(removal.Keeps)
	removal.Includes, removal.Keeps = slices.Compact(removal.Includes), slices.Compact(removal.Keeps)
	return removal
}

// prepareRemoval resolves the directories to delete. The desktop passes what
// it asked the user about, so nothing that changed since is deleted unseen.
func (s *SkillCatalog) prepareRemoval(found *skillDiscovery, records map[string]skillRecord, item skillRecord, confirmed c.SkillRemoval) (any, error) {
	roots := s.personalSkillRoots(found.all, found.env)
	removal := s.skillRemoval(roots, s.skillLinks(roots), records, item.Name)
	if removal == nil {
		return nil, skillError("SKILL_NOT_REMOVABLE", "This Skill cannot be deleted.")
	}
	if !slices.Equal(removal.Directories, confirmed.Directories) || !slices.Equal(removal.Links, confirmed.Links) ||
		!slices.Equal(removal.Includes, confirmed.Includes) || !slices.Equal(removal.Keeps, confirmed.Keeps) {
		return nil, skillError("SKILL_CHANGED", "This Skill changed. Review it and try again.")
	}
	return map[string][]string{"paths": removalPaths(roots, records, item.Name)}, nil
}

// finishRemoval clears what still refers to Skills the desktop moved to the
// Trash: links from other directories, the installer's record, and Hearth's
// own setting.
func (s *SkillCatalog) finishRemoval(ctx context.Context, paths []string) (any, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	configs, err := s.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	env := s.environment()
	roots := s.personalSkillRoots(configs, env)
	if len(paths) == 0 {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	for _, path := range paths {
		inside := func(root string) bool { return root != path && containsPath(root, path) }
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !slices.ContainsFunc(roots, inside) {
			return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return nil, skillError("SKILL_NOT_REMOVED", "This Skill is still installed.")
		}
	}
	gone := slices.Clone(paths)
	var failures []error
	for _, link := range skillLinksTo(s.skillLinks(roots), paths) {
		if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
		// Another application can use the name for something else. The record
		// is about the Agents' directories.
		if slices.Contains(roots, filepath.Dir(link)) {
			gone = append(gone, link)
		}
	}
	failures = append(failures, s.forgetInstalledSkills(env, roots, gone), s.storage.providers.ForgetSkills(paths))
	s.changed()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	inventory, _, err := s.collect(ctx, true)
	return inventory, err
}

// skillLink is a link in a Skills directory and what it leads to.
type skillLink struct{ path, target string }

// skillLinks lists the links in the Agents' directories and in those of other
// applications, which the skills CLI links to the same Skills.
func (s *SkillCatalog) skillLinks(roots []string) []skillLink {
	roots = slices.Clone(roots)
	add := func(path string) {
		if resolved, err := realpath.Resolve(path); err == nil && !slices.Contains(roots, resolved) {
			roots = append(roots, resolved)
		}
	}
	// Such as ~/.kiro/skills and ~/.codeium/windsurf/skills.
	entries, _ := os.ReadDir(s.home)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") || entry.Name() == ".Trash" {
			continue
		}
		dir := filepath.Join(s.home, entry.Name())
		add(filepath.Join(dir, "skills"))
		children, _ := os.ReadDir(dir)
		for _, child := range children {
			add(filepath.Join(dir, child.Name(), "skills"))
		}
	}
	var links []skillLink
	for _, root := range roots {
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			link := filepath.Join(root, entry.Name())
			target, err := os.Readlink(link)
			if err != nil {
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(root, target)
			}
			links = append(links, skillLink{link, resolveExisting(target)})
		}
	}
	return links
}

// skillLinksTo returns the links that lead into paths, also through another
// link, which no longer resolves once the Skill is gone.
func skillLinksTo(links []skillLink, paths []string) []string {
	gone := slices.Clone(paths)
	for again := true; again; {
		again = false
		for _, link := range links {
			if !slices.Contains(gone, link.path) && slices.ContainsFunc(gone, func(path string) bool { return containsPath(path, link.target) }) {
				gone, again = append(gone, link.path), true
			}
		}
	}
	found := gone[len(paths):]
	slices.Sort(found)
	return found
}

// resolveExisting resolves the links in the part of path that exists.
func resolveExisting(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if resolved, err := realpath.Resolve(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// forgetInstalledSkills removes the deleted Skills from the skills CLI's
// record, whose update command would install them again. An entry stays while
// any Agent still has a Skill of that name.
func (s *SkillCatalog) forgetInstalledSkills(env map[string]string, roots, paths []string) error {
	gone := map[string]bool{}
	for _, path := range paths {
		name := filepath.Base(path)
		gone[name] = !slices.ContainsFunc(roots, func(root string) bool {
			_, err := os.Lstat(filepath.Join(root, name))
			return err == nil
		})
	}
	return s.editSkillLock(env, func(skills *orderedObject) (bool, error) {
		count := len(skills.keys)
		for _, key := range slices.Clone(skills.keys) {
			if gone[skillLockDirectory(key)] {
				skills.remove(key)
			}
		}
		return len(skills.keys) != count, nil
	})
}

// editSkillLock changes the skills CLI's record and leaves the rest of the
// file as it is. It does nothing without a record Hearth can read.
func (s *SkillCatalog) editSkillLock(env map[string]string, edit func(skills *orderedObject) (bool, error)) error {
	file := skillLockFile(s.home, env)
	raw, err := os.ReadFile(file)
	if err != nil || readSkillSources(s.home, env) == nil {
		return nil
	}
	lock, err := parseOrderedObject(raw)
	if err != nil {
		return nil
	}
	skills, err := lock.object("skills")
	if err != nil {
		return nil
	}
	changed, err := edit(skills)
	if err != nil || !changed {
		return err
	}
	encoded, err := skills.MarshalJSON()
	if err != nil {
		return err
	}
	lock.set("skills", encoded)
	if encoded, err = lock.MarshalJSON(); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, encoded, "", "  "); err != nil {
		return err
	}
	if bytes.HasSuffix(raw, []byte("\n")) {
		out.WriteByte('\n')
	}
	return writeFileAtomically(file, out.Bytes())
}
