package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"go.yaml.in/yaml/v3"
)

const (
	// hearthmateSkillsRecord notes which repository a Skill of the role came from,
	// in the format of the skills CLI.
	hearthmateSkillsRecord = ".skill-lock.json"
	maxSkillCandidates     = 300
	skillFindTimeout       = time.Minute
	// maxSkillRefParts is how many parts of a link's path the name of a branch
	// may take, as in "tree/feature/new/skills".
	maxSkillRefParts = 4

	// Reasons why nothing can be added, besides those for updates.
	skillBadLink   = "badLink"
	skillNoneFound = "noSkills"
)

// HandleHearthmate answers the requests about the Skills of one role.
func (s *SkillCatalog) HandleHearthmate(ctx context.Context, request c.Request) (any, error) {
	var in c.HearthmateSkillsRequest
	if err := json.Unmarshal(request.Params, &in); err != nil {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	folders := s.hearthmates()
	if folders.directory == "" || !c.ValidAgentModelID(in.ID) {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	if info, err := os.Stat(filepath.Join(folders.directory, in.ID)); err != nil || !info.IsDir() {
		return nil, skillError("SKILL_NOT_FOUND", "This Hearthmate is no longer available.")
	}
	needsFolder := request.Method == c.HearthmateSkillsReadMethod || request.Method == c.HearthmateSkillsForgetMethod || request.Method == c.HearthmateSkillsUpdateMethod
	if in.Folder != "" && !validSkillFolder(in.Folder) || in.Folder == "" && needsFolder {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	mate := hearthmateSkillStore{s, folders.skills(in.ID), filepath.Join(folders.directory, in.ID, hearthmateSkillsRecord), in.ID}
	var err error
	switch request.Method {
	case c.HearthmateSkillsFindMethod:
		ctx, cancel := context.WithTimeout(ctx, skillFindTimeout)
		defer cancel()
		found, err := mate.find(ctx, in.Source)
		if err != nil {
			return nil, err
		}
		return c.HearthmateSkillCandidates{Skills: found}, nil
	case c.HearthmateSkillsReadMethod:
		raw, err := readSkillFile(filepath.Join(mate.folder, in.Folder, "SKILL.md"))
		return c.HearthmateSkillText{Markdown: string(raw)}, err
	case c.HearthmateSkillsListMethod:
		return mate.list(), nil
	case c.HearthmateSkillsCheckMethod:
		err = mate.check(ctx, in.Force)
	case c.HearthmateSkillsAddMethod:
		ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
		defer cancel()
		err = mate.add(ctx, in.Source, in.Skills)
	case c.HearthmateSkillsWriteMethod:
		err = mate.write(in.Folder, in.Text)
	case c.HearthmateSkillsForgetMethod:
		err = mate.forget(in.Folder)
	case c.HearthmateSkillsUpdateMethod:
		err = mate.update(ctx, in.Folder, in.Update)
	default:
		return nil, skillError("METHOD_NOT_FOUND", "Unknown Skill operation.")
	}
	if err != nil {
		return nil, err
	}
	if request.Method != c.HearthmateSkillsCheckMethod {
		s.changed()
	}
	return mate.list(), nil
}

// hearthmateSkillStore is the folder with the Skills of one role and the record of
// where they came from.
type hearthmateSkillStore struct {
	*SkillCatalog
	folder, record, id string
}

// validSkillFolder tells whether name can be that of a Skill's folder. What starts
// with a dot belongs to Hearth.
func validSkillFolder(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, `/\`)
}

// skillFolderName makes the name of a folder from that of a Skill. Unlike the
// skills CLI it keeps the letters of every language.
func skillFolderName(name string) string {
	name = strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != '-' && r != '_' && r != '.'
	}), "-")
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64])
	}
	return cmp.Or(strings.Trim(name, "-."), "skill")
}

// item is the Skill in a folder for the code that checks and updates Skills.
func (m hearthmateSkillStore) item(folder string, entry skillLockEntry) installedSkill {
	item := installedSkill{key: m.id + "/" + folder, entry: entry}
	if file := skillPath(filepath.Join(m.folder, folder, "SKILL.md")); file != "" {
		item.dirs = []string{filepath.Dir(file)}
	}
	return item
}

// roots is the one folder that holds the Skills. A Skill that a link there leads
// to is elsewhere, and not Hearth's to replace.
func (m hearthmateSkillStore) roots() []string {
	root, err := realpath.Resolve(m.folder)
	if err != nil {
		return nil
	}
	return []string{root}
}

// list reads the Skills from the folder, which the user may edit by hand.
func (m hearthmateSkillStore) list() c.HearthmateSkills {
	result := c.HearthmateSkills{Directory: m.folder, Skills: []c.HearthmateSkill{}}
	record := readSkillSources(m.record)
	entries, _ := os.ReadDir(m.folder)
	for _, entry := range entries {
		folder := entry.Name()
		if info, err := os.Stat(filepath.Join(m.folder, folder)); err != nil || !info.IsDir() || !validSkillFolder(folder) {
			continue
		}
		skill := c.HearthmateSkill{Folder: folder, Name: folder}
		raw, err := readSkillFile(filepath.Join(m.folder, folder, "SKILL.md"))
		if err != nil {
			skill.Unreadable = true
		} else {
			fields := skillFrontmatter(string(raw))
			skill.Name, skill.Description = cmp.Or(fields["name"], folder), fields["description"]
		}
		if source, ok := record[folder]; ok && !skill.Unreadable {
			skill.Source, skill.Update = skillRecordSource(source), m.updates.status(m.item(folder, source).key, source)
		}
		result.Skills = append(result.Skills, skill)
	}
	return result
}

// check looks for newer versions of the Skills that came from a repository.
func (m hearthmateSkillStore) check(ctx context.Context, force bool) error {
	var items []installedSkill
	for folder, entry := range readSkillSources(m.record) {
		if item := m.item(folder, entry); validSkillFolder(folder) && len(item.dirs) > 0 {
			items = append(items, item)
		}
	}
	return m.checkInstalled(ctx, m.roots(), items, force)
}

// update installs the repository's current version of one Skill. confirmed is the
// state that the user saw.
func (m hearthmateSkillStore) update(ctx context.Context, folder string, confirmed c.SkillUpdate) error {
	entry, ok := readSkillSources(m.record)[folder]
	item := m.item(folder, entry)
	if !ok || len(item.dirs) == 0 {
		return skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
	}
	return m.installUpdate(ctx, m.roots(), m.record, folder, item, confirmed)
}

// forget removes the record of a Skill whose folder is gone.
func (m hearthmateSkillStore) forget(folder string) error {
	m.writes.Lock()
	defer m.writes.Unlock()
	if _, err := os.Lstat(filepath.Join(m.folder, folder)); !errors.Is(err, fs.ErrNotExist) {
		return skillError("SKILL_NOT_REMOVED", "This Skill is still there.")
	}
	return m.setRecord(folder, nil)
}

// setRecord notes the repository of a Skill, or that it has none.
func (m hearthmateSkillStore) setRecord(folder string, entry *skillLockEntry) error {
	if _, err := os.Stat(m.record); errors.Is(err, fs.ErrNotExist) {
		if entry == nil {
			return nil
		}
		if err := writeFileAtomically(m.record, []byte("{\n  \"version\": 3,\n  \"skills\": {}\n}\n")); err != nil {
			return err
		}
	}
	return editSkillLock(m.record, func(skills *orderedObject) (bool, error) {
		if _, known := skills.values[folder]; entry == nil && !known {
			return false, nil
		}
		skills.remove(folder)
		if entry == nil {
			return true, nil
		}
		value, now := newOrderedObject(), time.Now().UTC().Format(skillLockTimestampFormat)
		for _, field := range [][2]string{{"source", entry.Source}, {"sourceType", entry.SourceType}, {"sourceUrl", entry.SourceURL}, {"ref", entry.Ref},
			{"skillPath", entry.SkillPath}, {"skillFolderHash", entry.SkillFolderHash}, {"installedAt", now}, {"updatedAt", now}} {
			value.setText(field[0], field[1])
		}
		return true, skills.setObject(folder, value)
	})
}

// write saves the SKILL.md in a folder, or makes a new Skill.
func (m hearthmateSkillStore) write(folder string, text *c.HearthmateSkillText) error {
	if text == nil {
		return skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	m.writes.Lock()
	defer m.writes.Unlock()
	markdown := text.Markdown
	if folder == "" {
		name := strings.Join(strings.Fields(text.Name), " ")
		if name == "" {
			return skillError("INVALID_REQUEST", "Invalid Skill request.")
		}
		folder = skillFolderName(name)
		if _, err := os.Lstat(filepath.Join(m.folder, folder)); err == nil {
			return skillError("SKILL_EXISTS", "There is a Skill with this name.")
		}
		// Some agents only take a name without spaces, and that of the folder.
		header, err := yaml.Marshal(struct{ Name, Description string }{folder, strings.Join(strings.Fields(text.Description), " ")})
		if err != nil {
			return err
		}
		markdown = "---\n" + string(header) + "---\n\n" + strings.TrimSpace(text.Instructions) + "\n"
	} else {
		current, err := readSkillFile(filepath.Join(m.folder, folder, "SKILL.md"))
		if err != nil {
			return err
		}
		if string(current) != text.Previous {
			return skillError("SKILL_CHANGED", "This Skill changed. Review it and try again.")
		}
	}
	if len(markdown) > maxSkillBytes {
		return skillAddError(skillInstallationFailed)
	}
	return writeFileAtomically(filepath.Join(m.folder, folder, "SKILL.md"), []byte(markdown))
}

// skillSource is where Skills can be added from.
type skillSource struct {
	// entry is the repository, if it is one.
	entry skillLockEntry
	// rest is the part of a link after the repository: the branch, whose name may
	// hold slashes, and the folder.
	rest []string
	file string // The address of a single SKILL.md.
}

// skillSSHRepository is the short form of an SSH address.
var skillSSHRepository = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*@[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9_~/][A-Za-z0-9_.~/-]*$`)

// gitRepositoryURL tells whether Git may fetch from address: over HTTPS without a
// password in it, or SSH. Its other transports can run programs or read files.
func gitRepositoryURL(address string) bool {
	if skillSSHRepository.MatchString(address) {
		return true
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || strings.HasPrefix(parsed.Hostname(), "-") || len(strings.Trim(parsed.Path, "/")) == 0 || strings.ContainsAny(address, " \t\r\n") {
		return false
	}
	if parsed.Scheme == "ssh" {
		_, password := parsed.User.Password()
		return !password && !strings.HasPrefix(parsed.User.Username(), "-")
	}
	return parsed.Scheme == "https" && parsed.User == nil
}

// parseSkillLink reads a link to a repository, to a folder in one or to a SKILL.md,
// as the user copied it from the browser.
func parseSkillLink(link string) (skillSource, bool) {
	link = strings.TrimSpace(link)
	if skillSSHRepository.MatchString(link) || strings.HasPrefix(link, "ssh://") {
		return skillSource{entry: skillLockEntry{Source: link, SourceType: "git", SourceURL: link}}, gitRepositoryURL(link)
	}
	if first, _, _ := strings.Cut(link, "/"); !strings.Contains(link, "://") {
		if strings.Contains(first, ".") { // The browser may leave out https://.
			link = "https://" + link
		} else {
			link = "https://github.com/" + link
		}
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return skillSource{}, false
	}
	parts := strings.FieldsFunc(parsed.Path, func(r rune) bool { return r == '/' })
	host := strings.ToLower(parsed.Host)
	repository, rest := parts, []string(nil)
	if host == "raw.githubusercontent.com" && len(parts) > 3 {
		// The same file in the repository brings the others beside it.
		host, repository, rest = "github.com", parts[:2], parts[2:]
		if len(rest) > 3 && rest[0] == "refs" && rest[1] == "heads" {
			rest = rest[2:]
		}
	} else {
		for i := 2; i < len(parts)-1; i++ {
			// GitHub and Gitee have /tree/, GitLab /-/tree/, and Gitea /src/branch/.
			if parts[i] == "tree" || parts[i] == "blob" {
				repository, rest = parts[:i], parts[i+1:]
			} else if parts[i] == "src" && parts[i+1] == "branch" && i+2 < len(parts) {
				repository, rest = parts[:i], parts[i+2:]
			} else {
				continue
			}
			if repository[len(repository)-1] == "-" {
				repository = repository[:len(repository)-1]
			}
			break
		}
	}
	if len(rest) == 0 && len(parts) > 0 && parts[len(parts)-1] == "SKILL.md" {
		return skillSource{file: parsed.String()}, true
	}
	if len(rest) > 0 && rest[len(rest)-1] == "SKILL.md" {
		rest = rest[:len(rest)-1]
	}
	if host == "github.com" || host == "www.github.com" {
		if len(repository) < 2 {
			return skillSource{}, false
		}
		name := repository[0] + "/" + strings.TrimSuffix(repository[1], ".git")
		source := skillSource{entry: skillLockEntry{Source: name, SourceType: "github", SourceURL: "https://github.com/" + name + ".git"}, rest: rest}
		return source, skillRepository.MatchString(name) && !strings.Contains(name, "..") && !strings.HasPrefix(name, "-")
	}
	address := "https://" + parsed.Host + "/" + strings.Join(repository, "/")
	return skillSource{entry: skillLockEntry{Source: address, SourceType: "git", SourceURL: address}, rest: rest}, gitRepositoryURL(address)
}

// skillRecordSource describes the repository in a record for the interface.
func skillRecordSource(entry skillLockEntry) *c.SkillSource {
	source := &c.SkillSource{Repository: entry.Source, InstalledAt: entry.InstalledAt, UpdatedAt: entry.UpdatedAt}
	if entry.SourceType == "github" {
		source.URL = "https://github.com/" + entry.Source
	} else if strings.HasPrefix(entry.SourceURL, "https://") {
		source.Repository, source.URL = strings.TrimPrefix(entry.SourceURL, "https://"), entry.SourceURL
	}
	return source
}

func skillAddError(reason string) error { return skillError("SKILL_ADD_FAILED", reason) }

// open fetches the repository of a link and finds out which part of the link names
// the branch. The folder is empty for the root.
func (m hearthmateSkillStore) open(ctx context.Context, source skillSource) (*skillRepositoryClone, skillLockEntry, string, error) {
	entry := source.entry
	if len(source.rest) == 0 {
		repo, err := m.openSkillRepository(ctx, entry)
		return repo, entry, "", err
	}
	var failure error
	for i := 1; i <= min(len(source.rest), maxSkillRefParts); i++ {
		entry.Ref = strings.Join(source.rest[:i], "/")
		if !gitRefName.MatchString(entry.Ref) || strings.Contains(entry.Ref, "..") {
			return nil, entry, "", skillUpdateError(skillBadLink)
		}
		repo, err := m.openSkillRepository(ctx, entry)
		if err == nil {
			return repo, entry, path.Join(source.rest[i:]...), nil
		}
		failure = cmp.Or(failure, err)
		var git *projectGitFailure
		if !errors.As(err, &git) || !strings.Contains(git.stderr, "couldn't find remote ref") {
			return nil, entry, "", err
		}
	}
	return nil, entry, "", failure
}

// find lists the Skills in a source.
func (m hearthmateSkillStore) find(ctx context.Context, source string) ([]c.HearthmateSkillCandidate, error) {
	found, err := []c.HearthmateSkillCandidate(nil), error(nil)
	switch {
	case source == c.HearthmateSkillsInstalled:
		found, err = m.findInstalled(ctx)
	case filepath.IsAbs(source):
		for _, skill := range scanSkillRoot(ctx, skillRoot{path: source}) {
			found = append(found, localSkillCandidate(skill.name, skill.description, filepath.Dir(skill.path)))
		}
	default:
		link, ok := parseSkillLink(source)
		if !ok {
			return nil, skillAddError(skillBadLink)
		}
		if link.file != "" {
			found, err = findSkillFile(ctx, link.file)
		} else {
			found, err = m.findInRepository(ctx, link)
		}
	}
	if err != nil {
		return nil, skillAddError(skillUpdateReason(err))
	}
	// Repositories often hold a copy for each agent. Hidden folders come last.
	slices.SortStableFunc(found, func(a, b c.HearthmateSkillCandidate) int {
		hidden := func(path string) int { return strings.Count("/"+filepath.ToSlash(path), "/.") }
		return cmp.Or(cmp.Compare(hidden(a.Path), hidden(b.Path)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	seen := map[string]bool{}
	found = slices.DeleteFunc(found, func(item c.HearthmateSkillCandidate) bool {
		folder := skillFolderName(item.Name)
		known := seen[folder]
		seen[folder] = true
		return known
	})
	if len(found) == 0 {
		return nil, skillAddError(skillNoneFound)
	}
	for i := range found {
		found[i].Exists = m.has(found[i])
	}
	return found[:min(len(found), maxSkillCandidates)], nil
}

// has tells whether the role has a Skill where a candidate would go.
func (m hearthmateSkillStore) has(item c.HearthmateSkillCandidate) bool {
	_, err := os.Lstat(filepath.Join(m.folder, skillFolderName(item.Name)))
	return err == nil
}

// findInstalled lists the Skills that the user's agents have on disk.
func (m hearthmateSkillStore) findInstalled(ctx context.Context) ([]c.HearthmateSkillCandidate, error) {
	records, err := m.installed(ctx)
	var found []c.HearthmateSkillCandidate
	for _, record := range records {
		if record.path != "" {
			found = append(found, localSkillCandidate(record.Name, record.Description, filepath.Dir(record.path)))
		}
	}
	return found, err
}

func (m hearthmateSkillStore) installed(ctx context.Context) (map[string]skillRecord, error) {
	discovery, err := m.discover(ctx, false)
	if err != nil {
		return nil, err
	}
	_, records, err := m.assemble(ctx, discovery)
	return records, err
}

// localSkillCandidate describes a Skill in a folder on this computer.
func localSkillCandidate(name, description, dir string) c.HearthmateSkillCandidate {
	item := c.HearthmateSkillCandidate{Path: dir, Name: name, Description: description}
	_ = filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if rel, err := filepath.Rel(dir, file); err == nil && skillProgram(filepath.ToSlash(rel), false) {
			item.Scripts = true
			return filepath.SkipAll
		}
		return nil
	})
	return item
}

// skillProgram tells whether a file of a Skill is a program.
func skillProgram(name string, executable bool) bool {
	return executable || strings.HasPrefix(name, "scripts/") || slices.Contains([]string{".sh", ".bash", ".zsh", ".py", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".ps1", ".bat", ".cmd", ".exe"}, strings.ToLower(path.Ext(name)))
}

// findInRepository lists the Skills in the repository or folder of a link. If the
// folder itself is a Skill, it is the only one.
func (m hearthmateSkillStore) findInRepository(ctx context.Context, source skillSource) ([]c.HearthmateSkillCandidate, error) {
	repo, _, folder, err := m.open(ctx, source)
	if err != nil {
		return nil, err
	}
	defer repo.close()
	if _, err := repo.tree(ctx, folder); err != nil {
		return nil, err
	}
	files, err := repo.list(ctx, repo.commit+":"+folder, true)
	if err != nil {
		return nil, err
	}
	var markdown []skillTreeFile
	for _, file := range files {
		if path.Base(file.path) == "SKILL.md" && (file.mode == "100644" || file.mode == "100755") {
			markdown = append(markdown, file)
		}
	}
	// What is inside a Skill belongs to it.
	inside := func(dir, name string) bool { return dir == "." || strings.HasPrefix(name, dir+"/") }
	markdown = slices.DeleteFunc(slices.Clone(markdown), func(file skillTreeFile) bool {
		return slices.ContainsFunc(markdown, func(other skillTreeFile) bool {
			return other.path != file.path && inside(path.Dir(other.path), file.path)
		})
	})
	if len(markdown) == 0 {
		return nil, nil
	}
	if len(markdown) > maxSkillCandidates {
		markdown = markdown[:maxSkillCandidates]
	}
	contents, err := repo.contents(ctx, markdown)
	if err != nil {
		return nil, err
	}
	var found []c.HearthmateSkillCandidate
	for _, file := range markdown {
		dir, fields := path.Dir(file.path), skillFrontmatter(string(contents[file.id]))
		at := path.Join(folder, dir)
		name := fields["name"]
		if name == "" && at != "." {
			name = path.Base(at)
		}
		item := c.HearthmateSkillCandidate{Path: at, Name: cmp.Or(name, strings.TrimSuffix(path.Base(source.entry.SourceURL), ".git")), Description: fields["description"]}
		for _, other := range files {
			if inside(dir, other.path) && skillProgram(strings.TrimPrefix(other.path, dir+"/"), other.mode == "100755") {
				item.Scripts = true
			}
		}
		found = append(found, item)
	}
	return found, nil
}

// skillReference is a file that a SKILL.md refers to beside itself.
var skillReference = regexp.MustCompile(`\]\((?:\./)?[A-Za-z0-9_][A-Za-z0-9_./-]*\.[A-Za-z0-9]+\)|(?:scripts|references|assets)/[A-Za-z0-9_]`)

// findSkillFile reads the SKILL.md at a link. A web page is not one.
func findSkillFile(ctx context.Context, link string) ([]c.HearthmateSkillCandidate, error) {
	raw, err := downloadSkillFile(ctx, link)
	if err != nil {
		return nil, err
	}
	fields := skillFrontmatter(string(raw))
	if fields["name"] == "" && fields["description"] == "" {
		return nil, nil
	}
	parsed, _ := url.Parse(link)
	name := cmp.Or(fields["name"], strings.Trim(path.Base(path.Dir(parsed.Path)), "/."), parsed.Hostname())
	return []c.HearthmateSkillCandidate{{Path: link, Name: name, Description: fields["description"], Incomplete: skillReference.Match(raw)}}, nil
}

func downloadSkillFile(ctx context.Context, link string) ([]byte, error) {
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) > 5 || request.URL.Scheme != "https" {
			return errors.New("the link leads to an address that is not allowed")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, skillUpdateError(skillRepositoryMissing)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxSkillBytes+1))
	if err == nil && len(raw) > maxSkillBytes {
		err = skillUpdateError(skillInstallationFailed)
	}
	return raw, err
}

// skillDownload is a Skill ready to be written to the role's folder.
type skillDownload struct {
	folder   string
	files    []skillTreeFile
	contents map[string][]byte
	entry    *skillLockEntry // Nil without a repository.
}

// add copies Skills that find listed to the role. Only files are copied: nothing
// that comes with them is run.
func (m hearthmateSkillStore) add(ctx context.Context, source string, picked []c.HearthmateSkillCandidate) error {
	if len(picked) == 0 || len(picked) > maxSkillCandidates {
		return skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	downloads, err := m.download(ctx, source, picked)
	if err != nil {
		return skillAddError(skillUpdateReason(err))
	}
	m.writes.Lock()
	defer m.writes.Unlock()
	for _, item := range picked {
		// The user agreed to replace only what was there then.
		if m.has(item) && !item.Exists {
			return skillError("SKILL_CHANGED", "This Skill changed. Review it and try again.")
		}
	}
	if err := os.MkdirAll(m.folder, 0o700); err != nil {
		return err
	}
	for _, item := range downloads {
		if err := replaceSkills([]string{filepath.Join(m.folder, item.folder)}, item.files, item.contents, func() error { return m.setRecord(item.folder, item.entry) }); err != nil {
			log.Printf("Add a Skill to a Hearthmate: %v", err)
			return skillAddError(skillInstallationFailed)
		}
	}
	return nil
}

func (m hearthmateSkillStore) download(ctx context.Context, source string, picked []c.HearthmateSkillCandidate) ([]skillDownload, error) {
	var downloads []skillDownload
	if source == c.HearthmateSkillsInstalled || filepath.IsAbs(source) {
		records := map[string]skillRecord{}
		if source == c.HearthmateSkillsInstalled {
			var err error
			if records, err = m.installed(ctx); err != nil {
				return nil, err
			}
		}
		for _, item := range picked {
			files, contents, err := readLocalSkill(item.Path)
			if err != nil {
				return nil, err
			}
			download := skillDownload{folder: skillFolderName(item.Name), files: files, contents: contents}
			for _, record := range records {
				// The copy can be updated from the same repository.
				if record.lockKey != "" && filepath.Dir(record.path) == item.Path && record.lock.unsupported() == "" {
					entry := record.lock
					download.entry = &entry
				}
			}
			downloads = append(downloads, download)
		}
		return downloads, nil
	}
	link, ok := parseSkillLink(source)
	if !ok {
		return nil, skillUpdateError(skillBadLink)
	}
	if link.file != "" {
		raw, err := downloadSkillFile(ctx, link.file)
		if err != nil {
			return nil, err
		}
		id := gitBlobID(raw)
		return []skillDownload{{folder: skillFolderName(picked[0].Name), files: []skillTreeFile{{"100644", id, "SKILL.md"}}, contents: map[string][]byte{id: raw}}}, nil
	}
	repo, entry, _, err := m.open(ctx, link)
	if err != nil {
		return nil, err
	}
	defer repo.close()
	for _, item := range picked {
		entry := entry
		entry.SkillPath = path.Join(item.Path, "SKILL.md")
		if _, ok := entry.skillFolder(); !ok {
			return nil, skillUpdateError(skillRemotePathMissing)
		}
		tree, files, err := repo.folder(ctx, entry)
		if err != nil {
			return nil, err
		}
		entry.SkillFolderHash = tree
		files = slices.DeleteFunc(files, skillTreeFile.excluded)
		contents, err := repo.contents(ctx, files)
		if err != nil {
			return nil, err
		}
		downloads = append(downloads, skillDownload{skillFolderName(item.Name), files, contents, &entry})
	}
	return downloads, nil
}

// readLocalSkill reads the files of a Skill on this computer, in the form that one
// from a repository has. A link that leads out of the folder is left out.
func readLocalSkill(dir string) ([]skillTreeFile, map[string][]byte, error) {
	dir, err := realpath.Resolve(dir)
	if err != nil {
		return nil, nil, err
	}
	var files []skillTreeFile
	contents, size := map[string][]byte{}, int64(0)
	err = filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		item := skillTreeFile{mode: "100644", path: filepath.ToSlash(rel)}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "__pycache__" || entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if item.excluded() || entry.Name() == ".DS_Store" {
			return nil
		}
		target, err := realpath.Resolve(file)
		if err != nil || !containsPath(dir, target) {
			return nil
		}
		info, err := os.Stat(target)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if size += info.Size(); size > maxSkillUpdateBytes || len(files) == maxSkillUpdateFiles {
			return skillUpdateError(skillInstallationFailed)
		}
		raw, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		if info.Mode()&0o111 != 0 {
			item.mode = "100755"
		}
		item.id = gitBlobID(raw)
		contents[item.id], files = raw, append(files, item)
		return nil
	})
	if err == nil && !slices.ContainsFunc(files, func(file skillTreeFile) bool { return file.path == "SKILL.md" }) {
		err = skillUpdateError(skillRemotePathMissing)
	}
	return files, contents, err
}
