package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Reasons why a Skill cannot be checked or updated.
const (
	skillUnsupportedSource   = "unsupportedSource"
	skillMissingVersion      = "missingVersion"
	skillIndependentCopy     = "independentCopy"
	skillRepositoryMissing   = "repositoryUnavailable"
	skillRemotePathMissing   = "remotePathMissing"
	skillGitUnavailable      = "gitUnavailable"
	skillNetworkFailed       = "network"
	skillInstallationFailed  = "installationFailed"
	skillUpdateLifetime      = 6 * time.Hour
	skillUpdateRetry         = 10 * time.Minute
	skillUpdateTimeout       = 2 * time.Minute
	skillUpdateRepositories  = 4
	skillGitAttempts         = 3
	maxSkillUpdateFiles      = 2000
	maxSkillRepositoryFiles  = 100_000 // Links can repeat directories.
	maxSkillUpdateBytes      = 50 << 20
	skillLockTimestampFormat = "2006-01-02T15:04:05.000Z"
)

var (
	gitObjectID = regexp.MustCompile(`^[0-9a-f]{40}$`)
	gitRefName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@-]*$`)
)

// skillUpdates remembers what the last check found, by the installer's name
// for the Skill. A result counts only for the entry it was made for.
type skillUpdates struct {
	origin string // Where repositories are fetched from; GitHub if empty.

	checks  sync.Mutex // Held during a check, so that a second one waits for it.
	mu      sync.Mutex
	results map[string]skillCheck
	busy    map[string]bool // Being updated.
}

type skillCheck struct {
	entry  skillLockEntry
	update c.SkillUpdate
	at     time.Time
}

type skillUpdateError string

func (e skillUpdateError) Error() string { return string(e) }

// installedSkill is a Skill the skills CLI installed, with all its copies.
type installedSkill struct {
	key   string
	entry skillLockEntry
	dirs  []string
}

// skillFolder is the Skill's directory in its repository, empty for the root.
func (entry skillLockEntry) skillFolder() (string, bool) {
	if path.Base(entry.SkillPath) != "SKILL.md" || path.IsAbs(entry.SkillPath) || path.Clean(entry.SkillPath) != entry.SkillPath ||
		strings.HasPrefix(entry.SkillPath, "../") || strings.ContainsAny(entry.SkillPath, "\\\x00\n") {
		return "", false
	}
	folder := path.Dir(entry.SkillPath)
	if folder == "." {
		folder = ""
	}
	return folder, true
}

func (entry skillLockEntry) unsupported() string {
	switch entry.SourceType {
	case "github":
		if !skillRepository.MatchString(entry.Source) || strings.Contains(entry.Source, "..") || strings.HasPrefix(entry.Source, "-") {
			return skillUnsupportedSource
		}
	case "git", "gitlab":
		if !gitRepositoryURL(entry.SourceURL) {
			return skillUnsupportedSource
		}
	default:
		return skillUnsupportedSource
	}
	if _, ok := entry.skillFolder(); !ok || entry.Ref != "" && !gitRefName.MatchString(entry.Ref) {
		return skillMissingVersion
	}
	return ""
}

// updateStatus is what is known about a newer version of an installed Skill.
func (u *skillUpdates) status(key string, entry skillLockEntry) *c.SkillUpdate {
	if reason := entry.unsupported(); reason != "" {
		return &c.SkillUpdate{Status: "unsupported", Reason: reason}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if check, ok := u.results[key]; ok && check.entry == entry {
		update := check.update
		return &update
	}
	return &c.SkillUpdate{Status: "idle"}
}

func (u *skillUpdates) save(key string, entry skillLockEntry, update c.SkillUpdate) {
	now := time.Now()
	update.CheckedAt = now.UTC().Format(time.RFC3339)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.results == nil {
		u.results = map[string]skillCheck{}
	}
	u.results[key] = skillCheck{entry, update, now}
}

// installedSkills groups the copies of each Skill in the installer's record,
// including those of an Agent that is turned off.
func installedSkills(roots []string, records map[string]skillRecord) map[string]installedSkill {
	found := map[string]installedSkill{}
	for _, record := range records {
		if record.lockKey == "" {
			continue
		}
		if _, ok := found[record.lockKey]; ok {
			continue
		}
		item := installedSkill{key: record.lockKey, entry: record.lock}
		for _, root := range roots {
			if file := skillPath(filepath.Join(root, skillLockDirectory(item.key), "SKILL.md")); file != "" {
				item.dirs = append(item.dirs, filepath.Dir(file))
			}
		}
		slices.Sort(item.dirs)
		item.dirs = slices.Compact(item.dirs)
		found[record.lockKey] = item
	}
	return found
}

// checkUpdates compares the installed Skills with their repositories. Recent
// results are kept unless force is set.
func (s *SkillCatalog) checkUpdates(ctx context.Context, force bool) (any, error) {
	found, err := s.discover(ctx, false)
	if err != nil {
		return nil, err
	}
	_, records, err := s.assemble(ctx, found)
	if err != nil {
		return nil, err
	}
	roots := s.personalSkillRoots(found.all, found.env)
	if err := s.checkInstalled(ctx, roots, slices.Collect(maps.Values(installedSkills(roots, records))), force); err != nil {
		return nil, err
	}
	// Skills can come and go while the repositories are read.
	inventory, err := s.collect(ctx, false)
	return inventory, err
}

// checkInstalled asks the repositories of the Skills in roots for newer versions
// and keeps what it learns in s.updates.
func (s *SkillCatalog) checkInstalled(ctx context.Context, roots []string, items []installedSkill, force bool) error {
	s.updates.checks.Lock()
	defer s.updates.checks.Unlock()
	repositories := map[[3]string][]installedSkill{}
	for _, item := range items {
		if item.entry.unsupported() != "" {
			continue
		}
		s.updates.mu.Lock()
		last, ok := s.updates.results[item.key]
		s.updates.mu.Unlock()
		lifetime := skillUpdateLifetime
		if last.update.Status == "error" {
			lifetime = skillUpdateRetry
		}
		if ok && last.entry == item.entry && !force && time.Since(last.at) < lifetime {
			continue
		}
		source := [3]string{item.entry.Source, item.entry.SourceURL, item.entry.Ref}
		repositories[source] = append(repositories[source], item)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, skillUpdateRepositories)
	for _, items := range repositories {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
			defer cancel()
			repo, err := s.openSkillRepository(ctx, items[0].entry)
			if err == nil {
				defer repo.close()
			}
			for _, item := range items {
				update := c.SkillUpdate{Status: "error"}
				if err == nil {
					var checkErr error
					if update, checkErr = s.checkSkill(ctx, repo, roots, item); checkErr != nil {
						update = c.SkillUpdate{Status: "error", Reason: skillUpdateReason(checkErr)}
					}
				} else {
					update.Reason = skillUpdateReason(err)
				}
				if update.Reason == skillIndependentCopy {
					update.Status = "unsupported"
				}
				s.updates.save(item.key, item.entry, update)
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

// skillGitUnusable is what Git writes when it cannot make a partial clone
// because it is too old, and what macOS writes in place of Git until the
// developer tools are installed and their license is accepted.
var skillGitUnusable = []string{
	"unknown option", "invalid filter-spec",
	"No developer tools were found", "invalid active developer path", "agreed to the Xcode license",
}

// skillUpdateReason tells the person what to do about err.
func skillUpdateReason(err error) string {
	var reason skillUpdateError
	if errors.As(err, &reason) {
		return string(reason)
	}
	log.Printf("Check Skill updates: %v", err)
	if errors.Is(err, exec.ErrNotFound) {
		return skillGitUnavailable
	}
	var failure *projectGitFailure
	if errors.As(err, &failure) {
		for _, text := range skillGitUnusable {
			if strings.Contains(failure.stderr, text) {
				return skillGitUnavailable
			}
		}
		for _, text := range []string{"Repository not found", "could not read Username", "Authentication failed", "terminal prompts disabled",
			"' not found", "is this a git repository?", "does not appear to be a git repository", "Permission denied", "couldn't find remote ref"} {
			if strings.Contains(failure.stderr, text) {
				return skillRepositoryMissing
			}
		}
	}
	return skillNetworkFailed
}

// checkSkill reports whether the repository has another version, and which
// local changes it would overwrite.
func (s *SkillCatalog) checkSkill(ctx context.Context, repo *skillRepositoryClone, roots []string, item installedSkill) (c.SkillUpdate, error) {
	// A link can lead to a checkout the user works in. It is not Hearth's to
	// replace.
	if slices.ContainsFunc(item.dirs, func(dir string) bool { return !slices.Contains(roots, filepath.Dir(dir)) }) {
		return c.SkillUpdate{}, skillUpdateError(skillIndependentCopy)
	}
	tree, latest, err := repo.folder(ctx, item.entry)
	if err != nil {
		return c.SkillUpdate{}, err
	}
	if tree == item.entry.SkillFolderHash {
		return c.SkillUpdate{Status: "current"}, nil
	}
	update := c.SkillUpdate{Status: "available"}
	// The record can be older than the files, which something else may have
	// updated, or hold no version at all.
	changed, err := s.localSkillChanges(item.dirs, item.installs(latest), true)
	if err != nil {
		return update, err
	}
	if len(changed) == 0 {
		return c.SkillUpdate{Status: "current"}, nil
	}
	if !gitObjectID.MatchString(item.entry.SkillFolderHash) {
		update.Unverified = true
		return update, nil
	}
	installed, outside, err := repo.files(ctx, item.entry.SkillFolderHash, "")
	if ctx.Err() != nil {
		return update, ctx.Err()
	}
	if err != nil {
		update.Unverified = true // The repository no longer has that version.
		return update, nil
	}
	if update.Modified, err = s.localSkillChanges(item.dirs, item.installs(installed), false); err != nil {
		return update, err
	}
	// The record names the Skill's directory only, so nobody knows what a link
	// out of it led to back then.
	unknown := func(changed string) bool {
		return slices.ContainsFunc(outside, func(link string) bool {
			return slices.ContainsFunc(item.dirs, func(dir string) bool {
				path := filepath.ToSlash(abbreviateHome(filepath.Join(dir, filepath.FromSlash(link)), s.home))
				return strings.HasPrefix(filepath.ToSlash(changed)+"/", path+"/")
			})
		})
	}
	update.Modified = slices.DeleteFunc(update.Modified, unknown)
	update.Unverified = slices.ContainsFunc(changed, unknown)
	return update, nil
}

// installs picks the files that belong to this installation. From the root of
// some repositories the skills CLI installs SKILL.md alone.
func (item installedSkill) installs(files []skillTreeFile) []skillTreeFile {
	if folder, _ := item.entry.skillFolder(); folder != "" || slices.ContainsFunc(item.dirs, func(dir string) bool {
		entries, err := os.ReadDir(dir)
		return err != nil || slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() != "SKILL.md" && entry.Name() != ".DS_Store" })
	}) {
		return files
	}
	return slices.DeleteFunc(slices.Clone(files), func(file skillTreeFile) bool { return file.path != "SKILL.md" })
}

// localSkillChanges lists the files in dirs that differ from those installed.
// Installers leave some files out, so a missing one counts only if missing is
// set. A directory the version does not have is listed as a whole, as it can
// hold thousands of files, such as node_modules.
func (s *SkillCatalog) localSkillChanges(dirs []string, installed []skillTreeFile, missing bool) ([]string, error) {
	known, folders := map[string]skillTreeFile{}, map[string]bool{".": true}
	for _, file := range installed {
		known[file.path] = file
		for folder := path.Dir(file.path); !folders[folder]; folder = path.Dir(folder) {
			folders[folder] = true
		}
	}
	var changed []string
	for _, dir := range dirs {
		seen := map[string]bool{}
		err := filepath.WalkDir(dir, func(full string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, full)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "__pycache__" {
					return filepath.SkipDir
				}
				if folders[filepath.ToSlash(rel)] {
					return nil
				}
				if holdsFiles(full) {
					changed = append(changed, abbreviateHome(full, s.home))
				}
				return filepath.SkipDir
			}
			if entry.Name() == ".DS_Store" {
				return nil
			}
			file, ok := known[filepath.ToSlash(rel)]
			seen[file.path] = true
			if ok && entry.Type().IsRegular() {
				raw, err := os.ReadFile(full)
				if err != nil {
					return err
				}
				if gitBlobID(raw) == file.id || gitBlobID(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))) == file.id {
					return nil
				}
			}
			changed = append(changed, abbreviateHome(full, s.home))
			return nil
		})
		if err != nil {
			return nil, err
		}
		for _, file := range installed {
			if missing && !seen[file.path] && !file.excluded() {
				changed = append(changed, abbreviateHome(filepath.Join(dir, filepath.FromSlash(file.path)), s.home))
			}
		}
	}
	slices.Sort(changed)
	return changed, nil
}

func holdsFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && (entry.IsDir() || entry.Name() == ".DS_Store") {
			return nil
		}
		found = true
		return filepath.SkipAll
	})
	return found
}

func gitBlobID(raw []byte) string {
	hash := sha1.New()
	_, _ = fmt.Fprintf(hash, "blob %d\x00", len(raw))
	_, _ = hash.Write(raw)
	return hex.EncodeToString(hash.Sum(nil))
}

// updateSkill installs the repository's current version over every copy of the
// Skill. confirmed is the state the user saw: local changes made since then
// are not overwritten.
func (s *SkillCatalog) updateSkill(ctx context.Context, id string, confirmed c.SkillUpdate) (any, error) {
	found, err := s.discover(ctx, false)
	if err != nil {
		return nil, err
	}
	_, records, err := s.assemble(ctx, found)
	if err != nil {
		return nil, err
	}
	row, ok := records[id]
	if !ok {
		return nil, skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
	}
	// The row stands for every copy of the Skill, and any of them can be the
	// one in the installer's record.
	key := row.lockKey
	for _, other := range records {
		if row.lockKey == "" && other.lockKey != "" && sameSkillName(other.Name, row.Name) && (key == "" || other.lockKey < key) {
			key = other.lockKey
		}
	}
	roots := s.personalSkillRoots(found.all, found.env)
	item := installedSkills(roots, records)[key]
	if key == "" {
		return nil, skillError("SKILL_UPDATE_FAILED", skillUnsupportedSource)
	}
	if err := s.installUpdate(ctx, roots, skillLockFile(s.home, found.env), key, item, confirmed); err != nil {
		return nil, err
	}
	s.changed()
	inventory, err := s.collect(ctx, true)
	return inventory, err
}

// installUpdate brings a Skill in roots to the repository's current version. key
// names it in the record in file.
func (s *SkillCatalog) installUpdate(ctx context.Context, roots []string, file, key string, item installedSkill, confirmed c.SkillUpdate) error {
	failed := func(reason string) error { return skillError("SKILL_UPDATE_FAILED", reason) }
	if reason := item.entry.unsupported(); reason != "" {
		return failed(reason)
	}
	s.updates.mu.Lock()
	if s.updates.busy[item.key] {
		s.updates.mu.Unlock()
		return skillError("SKILL_UPDATE_BUSY", "This Skill is already updating.")
	}
	if s.updates.busy == nil {
		s.updates.busy = map[string]bool{}
	}
	s.updates.busy[item.key] = true
	s.updates.mu.Unlock()
	defer func() {
		s.updates.mu.Lock()
		delete(s.updates.busy, item.key)
		s.updates.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
	defer cancel()
	repo, err := s.openSkillRepository(ctx, item.entry)
	if err != nil {
		return failed(skillUpdateReason(err))
	}
	defer repo.close()
	tree, files, err := repo.folder(ctx, item.entry)
	if err != nil {
		return failed(skillUpdateReason(err))
	}
	files = slices.DeleteFunc(slices.Clone(item.installs(files)), skillTreeFile.excluded)
	contents, err := repo.contents(ctx, files)
	if err != nil {
		return failed(skillUpdateReason(err))
	}

	s.writes.Lock()
	defer s.writes.Unlock()
	// Fetching takes a while. Look again at what is about to be replaced.
	update, err := s.checkSkill(ctx, repo, roots, item)
	if err != nil {
		return failed(skillUpdateReason(err))
	}
	if entry := readSkillSources(file)[key]; entry != item.entry ||
		update.Status == "available" && (!slices.Equal(update.Modified, confirmed.Modified) || update.Unverified != confirmed.Unverified) {
		s.updates.save(item.key, entry, update)
		return skillError("SKILL_CHANGED", "This Skill changed. Review it and try again.")
	}
	dirs := item.dirs
	if update.Status == "current" {
		dirs = nil // Only the record is behind.
	}
	if err := replaceSkills(dirs, files, contents, func() error {
		return recordSkillUpdate(file, key, tree, repo.commit)
	}); err != nil {
		log.Printf("Update Skill: %v", err)
		return failed(skillInstallationFailed)
	}
	s.updates.save(item.key, readSkillSources(file)[key], c.SkillUpdate{Status: "current"})
	return nil
}

// replaceSkills swaps in complete directories, so that an Agent never loads a
// part of the new version, and then calls record. If any step fails, every
// directory has its old content again. One that is not there yet is made.
func replaceSkills(dirs []string, files []skillTreeFile, contents map[string][]byte, record func() error) (err error) {
	work := map[string]string{}
	var replaced []string
	defer func() {
		if err != nil {
			for _, dir := range replaced {
				// Keep work if this fails: it holds the old version.
				restore := os.RemoveAll(dir)
				if old := filepath.Join(work[dir], "old"); restore == nil {
					if _, missing := os.Lstat(old); missing == nil {
						restore = os.Rename(old, dir)
					}
				}
				if restore != nil {
					err = errors.Join(err, restore)
					delete(work, dir)
				}
			}
		}
		for _, path := range work {
			if failure := os.RemoveAll(path); failure != nil {
				log.Printf("Clean up after a Skill update: %v", failure)
			}
		}
	}()
	for _, dir := range dirs {
		// Agents load what is inside the Skills directory, so prepare next to it.
		if work[dir], err = os.MkdirTemp(filepath.Dir(filepath.Dir(dir)), ".hearth-skill-*"); err != nil {
			delete(work, dir)
			return err
		}
		for _, file := range files {
			target := filepath.Join(work[dir], "new", filepath.FromSlash(file.path))
			mode := os.FileMode(0644)
			if file.mode == "100755" {
				mode = 0755
			}
			if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			if err = os.WriteFile(target, contents[file.id], mode); err != nil {
				return err
			}
		}
	}
	for _, dir := range dirs {
		if err = os.Rename(dir, filepath.Join(work[dir], "old")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		replaced = append(replaced, dir)
		if err = os.Rename(filepath.Join(work[dir], "new"), dir); err != nil {
			return err
		}
	}
	return record()
}

func recordSkillUpdate(file, key, tree, commit string) error {
	return editSkillLock(file, func(skills *orderedObject) (bool, error) {
		entry, err := skills.object(key)
		if err != nil {
			return false, err
		}
		entry.setValue("skillFolderHash", tree)
		if entry.text("commit") != "" {
			entry.setValue("commit", commit)
		}
		entry.setValue("updatedAt", time.Now().UTC().Format(skillLockTimestampFormat))
		return true, skills.setObject(key, entry)
	})
}

// skillRepositoryClone reads a repository without checking it out, so none of
// its hooks or filters run. Only the parts asked for are downloaded.
type skillRepositoryClone struct {
	dir, commit string
	env         []string
}

type skillTreeFile struct{ mode, id, path string }

// excluded reports whether the skills CLI leaves the file out as well.
func (file skillTreeFile) excluded() bool {
	parts := strings.Split(file.path, "/")
	for i, part := range parts {
		if part == "metadata.json" || i < len(parts)-1 && (part == ".git" || part == "__pycache__" || part == "__pypackages__") {
			return true
		}
	}
	return false
}

func (s *SkillCatalog) openSkillRepository(ctx context.Context, entry skillLockEntry) (*skillRepositoryClone, error) {
	dir, err := os.MkdirTemp("", "hearth-skill-*")
	if err != nil {
		return nil, err
	}
	repo := &skillRepositoryClone{dir: dir}
	for name, value := range s.environment() {
		if !strings.HasPrefix(name, "GIT_") {
			repo.env = append(repo.env, name+"="+value)
		}
	}
	// Nobody can answer a prompt. Stored credentials still work. An empty
	// GIT_ASKPASS keeps Git from the configured program and SSH_ASKPASS.
	repo.env = append(repo.env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "LC_ALL=C")
	origin, ref := entry.Source, mcpFirst(entry.Ref, "HEAD")
	if entry.SourceType == "git" || entry.SourceType == "gitlab" {
		origin = entry.SourceURL
	} else if !strings.HasPrefix(origin, "https://") { // As installers write it, for GitHub.
		origin = mcpFirst(s.updates.origin, "https://github.com/") + origin + ".git"
	}
	for _, args := range [][]string{
		{"init", "-q", "--bare", "--template="},
		{"config", "remote.origin.url", origin},
		{"config", "remote.origin.promisor", "true"},
		{"config", "remote.origin.partialclonefilter", "tree:0"},
		{"fetch", "-q", "--depth=1", "--no-tags", "--filter=tree:0", "origin", ref},
	} {
		if _, err = repo.git(ctx, nil, args...); err != nil {
			repo.close()
			return nil, err
		}
	}
	commit, err := repo.git(ctx, nil, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		repo.close()
		return nil, err
	}
	repo.commit = strings.TrimSpace(string(commit))
	return repo, nil
}

func (repo *skillRepositoryClone) close() { _ = os.RemoveAll(repo.dir) }

// skillConnectionLost is what Git writes when a connection fails or breaks off.
var skillConnectionLost = []string{"unable to access", "RPC failed", "early EOF", "hung up unexpectedly"}

// git runs Git in the repository. Most commands fetch what they miss, each over
// a connection of its own, so one that was lost is tried again. No command here
// changes anything that a second run would spoil.
func (repo *skillRepositoryClone) git(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		out, err := repo.gitOnce(ctx, input, args...)
		var failure *projectGitFailure
		if attempt == skillGitAttempts || !errors.As(err, &failure) || !slices.ContainsFunc(skillConnectionLost, func(text string) bool {
			return strings.Contains(failure.stderr, text)
		}) {
			return out, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}
}

func (repo *skillRepositoryClone) gitOnce(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	configureProjectGit(cmd)
	cmd.Dir, cmd.Env, cmd.Stdin = repo.dir, repo.env, bytes.NewReader(input)
	out, stderr := &projectCommandOutput{limit: maxSkillUpdateBytes, cancel: cancel}, &projectCommandOutput{limit: 1 << 20, cancel: cancel}
	cmd.Stdout, cmd.Stderr = out, stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if out.overflow || stderr.overflow {
		err = errProjectCommandOutputLimit
	}
	if err != nil {
		return nil, &projectGitFailure{cause: err, stderr: stderr.String()}
	}
	return out.Bytes(), nil
}

// folder is the version of the Skill's directory, with its files.
func (repo *skillRepositoryClone) folder(ctx context.Context, entry skillLockEntry) (string, []skillTreeFile, error) {
	folder, _ := entry.skillFolder()
	tree, err := repo.tree(ctx, folder)
	if err != nil {
		return "", nil, err
	}
	files, _, err := repo.files(ctx, repo.commit, folder)
	if err != nil {
		return "", nil, err
	}
	if !slices.ContainsFunc(files, func(file skillTreeFile) bool { return file.path == "SKILL.md" }) {
		return "", nil, skillUpdateError(skillRemotePathMissing)
	}
	return tree, files, nil
}

// tree is the version of a folder in the repository.
func (repo *skillRepositoryClone) tree(ctx context.Context, folder string) (string, error) {
	raw, err := repo.git(ctx, nil, "rev-parse", "--verify", repo.commit+":"+folder)
	var failure *projectGitFailure
	if errors.As(err, &failure) && !strings.Contains(failure.stderr, "promisor") &&
		(strings.Contains(failure.stderr, "does not exist in") || strings.Contains(failure.stderr, "Needed a single revision")) {
		return "", skillUpdateError(skillRemotePathMissing)
	}
	return strings.TrimSpace(string(raw)), err
}

// files lists what an installer copies from folder in root, a commit or tree.
// As the skills CLI does, it follows links that stay in root and leaves out
// the others, whose paths it returns in outside.
func (repo *skillRepositoryClone) files(ctx context.Context, root, folder string) (files []skillTreeFile, outside []string, err error) {
	// Each level is a directory that is being copied, and the link in it that
	// leads to the next one.
	type level struct{ dir, link string }
	var visit func(dir, as string, above []level) error
	visit = func(dir, as string, above []level) error {
		entries, err := repo.list(ctx, root+":"+dir, true)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name, source := path.Join(as, entry.path), path.Join(dir, entry.path)
			switch entry.mode {
			case "160000": // A submodule, empty in a clone.
				continue
			case "120000":
				target, found, err := repo.follow(ctx, root, source)
				if err != nil {
					return err
				}
				if target == "" {
					outside = append(outside, name)
					continue
				}
				if found.mode == "" {
					continue // It leads nowhere.
				}
				if found.mode == "040000" {
					levels := append(slices.Clone(above), level{dir, source})
					if slices.ContainsFunc(levels, func(l level) bool {
						return insideFolder(l.dir, target) && insideFolder(target, l.link)
					}) {
						continue // It leads back to a directory that contains it.
					}
					if target == "." {
						target = ""
					}
					if err := visit(target, name, levels); err != nil {
						return err
					}
					continue
				}
				entry = found
			}
			if files = append(files, skillTreeFile{entry.mode, entry.id, name}); len(files) > maxSkillRepositoryFiles {
				return skillUpdateError(skillInstallationFailed)
			}
		}
		return nil
	}
	err = visit(folder, "", nil)
	return files, outside, err
}

// insideFolder reports whether name is folder or inside it, in a repository.
func insideFolder(folder, name string) bool {
	return folder == "" || folder == "." || name == folder || strings.HasPrefix(name, folder+"/")
}

// follow resolves the links in name. The target is empty if it is outside
// root, and the file has no mode if nothing is there.
func (repo *skillRepositoryClone) follow(ctx context.Context, root, name string) (string, skillTreeFile, error) {
	parent, rest := ".", strings.Split(name, "/")
	for links := 0; len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if parent == "." {
				return "", skillTreeFile{}, nil
			}
			parent = path.Dir(parent)
			continue
		}
		dir := parent
		if dir == "." {
			dir = ""
		}
		entries, err := repo.list(ctx, root+":"+dir, false)
		if err != nil {
			return "", skillTreeFile{}, err
		}
		i := slices.IndexFunc(entries, func(entry skillTreeFile) bool { return entry.path == part })
		if i < 0 {
			return name, skillTreeFile{}, nil
		}
		switch entry := entries[i]; {
		case entry.mode == "120000":
			raw, err := repo.git(ctx, nil, "cat-file", "blob", entry.id)
			if err != nil {
				return "", skillTreeFile{}, err
			}
			if links++; links > 40 {
				return name, skillTreeFile{}, nil
			}
			if path.IsAbs(string(raw)) {
				return "", skillTreeFile{}, nil
			}
			rest = append(strings.Split(string(raw), "/"), rest...)
		case entry.mode == "040000":
			parent = path.Join(parent, part)
		case len(rest) > 0 || entry.mode == "160000":
			return name, skillTreeFile{}, nil
		default:
			return path.Join(parent, part), entry, nil
		}
	}
	return parent, skillTreeFile{mode: "040000"}, nil
}

// list reads a directory, with everything below it if recursive is set.
func (repo *skillRepositoryClone) list(ctx context.Context, tree string, recursive bool) ([]skillTreeFile, error) {
	args := []string{"ls-tree", "-z", tree}
	if recursive {
		args = []string{"ls-tree", "-r", "-z", tree}
	}
	raw, err := repo.git(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	var files []skillTreeFile
	for line := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		info, name, ok := strings.Cut(line, "\t")
		fields := strings.Fields(info)
		if !ok || len(fields) != 3 {
			continue
		}
		files = append(files, skillTreeFile{mode: fields[0], id: fields[2], path: name})
	}
	return files, nil
}

// contents downloads the files of a version that can be installed as it is.
func (repo *skillRepositoryClone) contents(ctx context.Context, files []skillTreeFile) (map[string][]byte, error) {
	if len(files) > maxSkillUpdateFiles {
		return nil, skillUpdateError(skillInstallationFailed)
	}
	var ids []string
	for _, file := range files {
		// Nothing may be written outside the Skill, or lead there.
		if file.mode != "100644" && file.mode != "100755" || !filepath.IsLocal(filepath.FromSlash(file.path)) || strings.Contains(file.path, `\`) {
			return nil, skillUpdateError(skillInstallationFailed)
		}
		ids = append(ids, file.id)
	}
	slices.Sort(ids)
	input := []byte(strings.Join(slices.Compact(ids), "\n") + "\n")
	// Asked for one by one, each file would take a request of its own.
	if _, err := repo.git(ctx, input, "-c", "fetch.negotiationAlgorithm=noop", "fetch", "-q", "--no-tags", "--no-write-fetch-head",
		"--recurse-submodules=no", "--filter=blob:none", "--stdin", "origin"); err != nil {
		return nil, err
	}
	raw, err := repo.git(ctx, input, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	contents := map[string][]byte{}
	for reader := bufio.NewReader(bytes.NewReader(raw)); ; {
		header, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, skillUpdateError(skillInstallationFailed)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, err
		}
		content := make([]byte, size+1)
		if _, err := io.ReadFull(reader, content); err != nil {
			return nil, err
		}
		contents[fields[0]] = content[:size]
	}
	for _, file := range files {
		if content, ok := contents[file.id]; !ok || gitBlobID(content) != file.id {
			return nil, skillUpdateError(skillInstallationFailed)
		}
	}
	return contents, nil
}
