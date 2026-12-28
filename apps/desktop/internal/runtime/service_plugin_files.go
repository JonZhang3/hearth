package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"go.yaml.in/yaml/v3"
)

// pluginSkillsFolder holds the Skills on disk.
const pluginSkillsFolder = "skills"

// errPluginFilesChanged reports files on disk that are not the ones downloaded.
var errPluginFilesChanged = errors.New("the plugin's files changed")

// servicePluginVersion is one downloaded version of a plugin's Skills. The
// hashes tell whether the files on disk are still the ones downloaded.
type servicePluginVersion struct {
	c.ServicePluginVersion
	Tree  string              `json:"tree"` // The Git tree of the folder with the Skills.
	Files []servicePluginFile `json:"files"`
	// partial tells that the files of the Skills turned off were left out.
	partial bool
}

type servicePluginFile struct {
	Path       string `json:"path"` // Inside the plugin, with slashes.
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable,omitempty"`
}

// skill names the folder of the Skill the file belongs to.
func (file servicePluginFile) skill() string {
	parts := strings.SplitN(file.Path, "/", 3)
	if len(parts) == 3 && parts[0] == pluginSkillsFolder {
		return parts[1]
	}
	return ""
}

// skills lists the folders of the version's Skills.
func (v servicePluginVersion) skills() []string {
	var names []string
	for _, file := range v.Files {
		if name := file.skill(); name != "" && file.Path == path.Join(pluginSkillsFolder, name, "SKILL.md") {
			names = append(names, name)
		}
	}
	slices.Sort(names) // The files are in the order of their paths.
	return names
}

// without leaves out the files of the Skills turned off.
func (v servicePluginVersion) without(disabled []string) servicePluginVersion {
	files := slices.DeleteFunc(slices.Clone(v.Files), func(file servicePluginFile) bool { return slices.Contains(disabled, file.skill()) })
	v.partial = v.partial || len(files) < len(v.Files)
	v.Files = files
	return v
}

// folder names the directory for the version's files after its commit. Without
// the Skills turned off it is another directory, which also tells the files that
// are left, so a directory never changes while an agent reads it.
func (v servicePluginVersion) folder() string {
	name := v.shortCommit()
	if v.partial {
		name += "-" + pluginFileHash([]byte(mcpJSON(v.Files)))[:8]
	}
	return name
}

// shortCommit is the part of the commit that stands for the version.
func (v servicePluginVersion) shortCommit() string { return v.Commit[:min(12, len(v.Commit))] }

// pluginManifests are the files that make a directory a plugin for Claude Code
// and Codex. They name Skills only: the official ones also start the service's
// MCP server, which would ask the user to sign in again.
func pluginManifests(service plugins.Service, version servicePluginVersion) map[string]string {
	manifest := mcpJSON(map[string]string{"name": service.ID, "version": "1.0.0+" + version.shortCommit(), "description": service.Name, "skills": "./" + pluginSkillsFolder + "/"})
	return map[string]string{".claude-plugin/plugin.json": manifest, ".codex-plugin/plugin.json": manifest}
}

// verifyPluginFolder checks that dir holds exactly the version's files. A file
// that was added counts too, as an agent may run it.
func verifyPluginFolder(dir string, service plugins.Service, version servicePluginVersion) error {
	expected := map[string]string{}
	for _, file := range version.Files {
		expected[file.Path] = file.SHA256
	}
	for name, content := range pluginManifests(service, version) {
		expected[name] = pluginFileHash([]byte(content))
	}
	err := filepath.WalkDir(dir, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Name() == ".DS_Store" {
			return nil
		}
		name, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if expected[name] == "" || !entry.Type().IsRegular() {
			return errPluginFilesChanged
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		if pluginFileHash(raw) != expected[name] {
			return errPluginFilesChanged
		}
		delete(expected, name)
		return nil
	})
	if err == nil && len(expected) > 0 {
		err = errPluginFilesChanged
	}
	return err
}

func pluginFileHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// writePluginFolder puts the version's files in their directory under parent.
// The directory appears complete, and one that is right already is kept.
func writePluginFolder(parent string, service plugins.Service, version servicePluginVersion, read func(file servicePluginFile) ([]byte, error)) error {
	dir := filepath.Join(parent, version.folder())
	if verifyPluginFolder(dir, service, version) == nil {
		return nil
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	write := func(name string, content []byte, mode os.FileMode) error {
		target := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, content, mode)
	}
	for _, file := range version.Files {
		content, err := read(file)
		if err != nil {
			return err
		}
		if pluginFileHash(content) != file.SHA256 {
			return errPluginFilesChanged
		}
		mode := os.FileMode(0o644)
		if file.Executable {
			mode = 0o755
		}
		if err := write(file.Path, content, mode); err != nil {
			return err
		}
	}
	for name, content := range pluginManifests(service, version) {
		if err := write(name, []byte(content), 0o644); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(work, dir)
}

// downloadPlugin downloads the plugin's Skills at ref, or their newest version
// if ref is empty, to a directory under parent.
func (s *SkillCatalog) downloadPlugin(ctx context.Context, service plugins.Service, ref, parent string) (servicePluginVersion, error) {
	ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
	defer cancel()
	var version servicePluginVersion
	repo, err := s.openSkillRepository(ctx, skillLockEntry{Source: service.Repository(), Ref: ref})
	if err != nil {
		return version, err
	}
	defer repo.close()
	if version, err = repo.pluginVersion(ctx, pluginSourceFolder(service)); err != nil {
		return version, err
	}
	files, _, err := repo.files(ctx, repo.commit, pluginSourceFolder(service))
	if err != nil {
		return version, err
	}
	files = slices.DeleteFunc(files, skillTreeFile.excluded)
	for i := range files {
		files[i].path = path.Join(pluginSkillsFolder, files[i].path)
	}
	// The license has to stay with the files.
	root, err := repo.list(ctx, repo.commit+":", false)
	if err != nil {
		return version, err
	}
	for _, file := range root {
		if strings.HasPrefix(strings.ToUpper(file.path), "LICENSE") && file.mode == "100644" {
			files = append(files, file)
		}
	}
	contents, err := repo.contents(ctx, files)
	if err != nil {
		return version, err
	}
	blobs := map[string][]byte{}
	for _, file := range files {
		version.Files = append(version.Files, servicePluginFile{Path: file.path, SHA256: pluginFileHash(contents[file.id]), Executable: file.mode == "100755"})
		blobs[file.path] = contents[file.id]
	}
	if len(version.skills()) == 0 {
		return version, skillUpdateError(skillRemotePathMissing)
	}
	return version, writePluginFolder(parent, service, version, func(file servicePluginFile) ([]byte, error) { return blobs[file.Path], nil })
}

// pluginSourceFolder holds the Skills in the plugin's repository.
func pluginSourceFolder(service plugins.Service) string {
	if service.Source == nil || service.Source.Skills == "." {
		return ""
	}
	return service.Source.Skills
}

// pluginVersion describes the commit and the Skills in folder without
// downloading their files.
func (repo *skillRepositoryClone) pluginVersion(ctx context.Context, folder string) (servicePluginVersion, error) {
	version := servicePluginVersion{ServicePluginVersion: c.ServicePluginVersion{Commit: repo.commit}}
	date, err := repo.git(ctx, nil, "show", "-s", "--format=%cI", repo.commit)
	if err != nil {
		return version, err
	}
	version.Date = strings.TrimSpace(string(date))
	version.Tree, err = repo.tree(ctx, folder)
	return version, err
}

// pluginScriptTypes are the kinds of files an agent can run.
var pluginScriptTypes = []string{".sh", ".bash", ".zsh", ".fish", ".ps1", ".bat", ".cmd", ".py", ".rb", ".pl", ".js", ".mjs", ".cjs", ".ts", ".mts"}

// addedPluginPermissions lists what next, in dir, may do and current may not: a
// Skill's scripts, the commands its hooks run, and the tools it uses without
// asking. A script that only changed is not new.
func addedPluginPermissions(currentDir string, current servicePluginVersion, nextDir string, next servicePluginVersion) ([]c.ServicePluginPermission, error) {
	known := map[string]bool{}
	for _, file := range current.Files {
		known[file.Path] = true
	}
	var added []c.ServicePluginPermission
	for _, file := range next.Files {
		name := strings.TrimPrefix(file.Path, pluginSkillsFolder+"/"+file.skill()+"/")
		script := file.Executable || slices.Contains(pluginScriptTypes, strings.ToLower(path.Ext(name)))
		if file.skill() != "" && script && !known[file.Path] {
			added = append(added, c.ServicePluginPermission{Skill: file.skill(), Script: name})
		}
	}
	for _, skill := range next.skills() {
		commands, err := pluginSkillHooks(nextDir, skill)
		if err != nil {
			return nil, err
		}
		present, _ := pluginSkillHooks(currentDir, skill)
		for _, command := range commands {
			if !slices.Contains(present, command) {
				added = append(added, c.ServicePluginPermission{Skill: skill, Script: command})
			}
		}
		tools, err := pluginSkillTools(nextDir, skill)
		if err != nil {
			return nil, err
		}
		// Without the present version every tool counts as new.
		before, _ := pluginSkillTools(currentDir, skill)
		if tools = slices.DeleteFunc(tools, func(tool string) bool { return slices.Contains(before, tool) }); len(tools) > 0 {
			added = append(added, c.ServicePluginPermission{Skill: skill, Tools: strings.Join(tools, ", ")})
		}
	}
	return added, nil
}

// pluginSkillHeader returns the YAML at the start of a Skill's SKILL.md, or
// nothing if it has none.
func pluginSkillHeader(dir, skill string) (string, error) {
	raw, err := readSkillFile(filepath.Join(dir, pluginSkillsFolder, skill, "SKILL.md"))
	if err != nil {
		return "", err
	}
	_, rest, ok := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "---\n")
	header, _, closed := strings.Cut(rest, "\n---")
	if !ok || !closed {
		return "", nil
	}
	return header, nil
}

// pluginSkillHooks reads what the hooks in a Skill's header run. Claude Code
// starts them by itself while the Skill is in use.
func pluginSkillHooks(dir, skill string) ([]string, error) {
	header, err := pluginSkillHeader(dir, skill)
	if err != nil {
		return nil, err
	}
	var fields struct{ Hooks any }
	if yaml.Unmarshal([]byte(header), &fields) != nil {
		if strings.Contains("\n"+header, "\nhooks:") {
			return []string{"hooks"}, nil // An agent may still understand them.
		}
		return nil, nil
	}
	var commands []string
	var collect func(value any)
	collect = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				collect(item)
			}
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(value)) {
				// A hook runs a command, calls an address or asks a model.
				if text, ok := value[key].(string); ok && slices.Contains([]string{"command", "url", "prompt"}, key) {
					if arguments, ok := value["args"].([]any); ok {
						text = strings.TrimSpace(text + " " + strings.Trim(fmt.Sprint(arguments), "[]"))
					}
					commands = append(commands, text)
				} else {
					collect(value[key])
				}
			}
		}
	}
	collect(fields.Hooks)
	return commands, nil
}

// pluginSkillTools reads the allowed-tools of a Skill, which its author writes
// as a list or as one line. Commas inside a rule such as Bash(a, b) belong to
// it.
func pluginSkillTools(dir, skill string) ([]string, error) {
	header, err := pluginSkillHeader(dir, skill)
	if err != nil {
		return nil, err
	}
	var fields map[string]yaml.Node
	if yaml.Unmarshal([]byte(header), &fields) != nil {
		// A header that is not valid YAML can still hold the field.
		_, value, _ := strings.Cut("\n"+header, "\nallowed-tools:")
		lines := strings.Split(value, "\n")
		for i, line := range lines[1:] {
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "-") {
				lines = lines[:i+1]
				break
			}
		}
		return splitSkillTools(strings.Join(lines, " ")), nil
	}
	node := fields["allowed-tools"]
	var list []string
	if node.Decode(&list) == nil {
		return list, nil
	}
	return splitSkillTools(node.Value), nil
}

func splitSkillTools(line string) []string {
	depth := 0
	return strings.FieldsFunc(line, func(r rune) bool {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		return depth == 0 && (r == ',' || r == ' ' || r == '\t')
	})
}
