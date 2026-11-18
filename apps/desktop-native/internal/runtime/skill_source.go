package runtime

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func readSkillRootFile(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > maxSkillBytes {
		return nil, skillError("SKILL_NOT_READABLE", "This Skill cannot be previewed.")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSkillBytes+1))
	if len(raw) > maxSkillBytes {
		return nil, skillError("SKILL_NOT_READABLE", "This Skill cannot be previewed.")
	}
	return raw, err
}

type skillLockEntry struct{ Source, SourceType, InstalledAt, UpdatedAt string }

var skillInstallName = regexp.MustCompile(`[^a-z0-9._]+`)

var skillRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func readSkillSources(home string, env map[string]string) map[string]skillLockEntry {
	path := filepath.Join(home, ".agents", ".skill-lock.json")
	if state := env["XDG_STATE_HOME"]; filepath.IsAbs(state) {
		path = filepath.Join(state, "skills", ".skill-lock.json")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	const limit = 2 * 1024 * 1024
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit {
		return nil
	}
	var lock struct {
		Version int
		Skills  map[string]skillLockEntry
	}
	if json.Unmarshal(raw, &lock) != nil || lock.Version < 3 {
		return nil
	}
	return lock.Skills
}

func skillProvenance(home string, env map[string]string, lock map[string]skillLockEntry, item skillRecord) (*c.SkillSource, string) {
	if item.path == "" {
		return nil, item.SourceName
	}
	name := filepath.Base(filepath.Dir(item.path))
	var entry skillLockEntry
	count := 0
	for key, candidate := range lock {
		if key == "." || key == ".." || strings.ContainsAny(key, "/\\") || candidate.Source == "" || candidate.SourceType == "" {
			continue
		}
		key = strings.Trim(skillInstallName.ReplaceAllString(strings.ToLower(key), "-"), ".-")
		if len(key) > 255 {
			key = key[:255]
		}
		if key == name {
			entry = candidate
			count++
		}
	}
	if count != 1 {
		return nil, item.SourceName
	}
	config := env["XDG_CONFIG_HOME"]
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	roots := []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".pi", "agent", "skills"), filepath.Join(config, "opencode", "skills"), filepath.Join(home, ".config", "opencode", "skills")}
	found := false
	for _, root := range roots {
		if skillPath(filepath.Join(root, name, "SKILL.md")) == item.path {
			found = true
			break
		}
	}
	if !found {
		return nil, item.SourceName
	}
	source := &c.SkillSource{Repository: entry.SourceType}
	if entry.SourceType == "github" && skillRepository.MatchString(entry.Source) && !strings.Contains(entry.Source, "..") {
		source.Repository = entry.Source
		source.URL = "https://github.com/" + entry.Source
	}
	if timestamp, err := time.Parse(time.RFC3339, entry.InstalledAt); err == nil {
		source.InstalledAt = timestamp.UTC().Format(time.RFC3339)
	}
	if timestamp, err := time.Parse(time.RFC3339, entry.UpdatedAt); err == nil {
		source.UpdatedAt = timestamp.UTC().Format(time.RFC3339)
	}
	return source, source.Repository
}
