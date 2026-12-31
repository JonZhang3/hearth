package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// ProjectAdder implements WorktreeManager.addProject. It owns directory/Git
// mutations; the UI owns the explicit non-Git choice and subsequent activation.
type ProjectAdder struct {
	storage                  *SQLiteStorage
	home, workRoot, iconRoot string
	captureIcon              func(context.Context, c.Project) error
	iconReads                KeyedOperationQueue
	// layouts orders what changes the entries of one Worktree's folder.
	layouts KeyedOperationQueue
	// clones are those not in a Project yet, by their operation.
	clonesMu sync.Mutex
	clones   map[string]*folderClone
}

func NewProjectAdder(storage *SQLiteStorage, home, workRoot string, captureIcon func(context.Context, c.Project) error) *ProjectAdder {
	if storage == nil || !filepath.IsAbs(home) || !filepath.IsAbs(workRoot) {
		panic("project adder requires storage and absolute owned roots")
	}
	return &ProjectAdder{storage: storage, home: home, workRoot: workRoot, iconRoot: filepath.Join(filepath.Dir(workRoot), "project-icons"), captureIcon: captureIcon}
}

// SetProjectIconRoot keeps cached icons under the application data root.
func (p *ProjectAdder) SetProjectIconRoot(path string) { p.iconRoot = path }

func (p *ProjectAdder) Add(ctx context.Context, input c.ProjectAddInput) (*c.ProjectAddResult, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	parsed, err := c.ParseProjectAddInput(raw)
	if err != nil {
		return nil, sshPromptError("INVALID_PROJECT_ADD_INPUT", "The Project directory or add mode is invalid.")
	}
	selected, err := p.directory(parsed.Path)
	if err != nil {
		return nil, err
	}
	var records []projectWorktree
	if parsed.Mode == "detect" {
		records = p.inspect(ctx, selected)
	}
	if len(records) == 0 {
		if err = p.outsideWorkRoot(selected); err != nil {
			return nil, err
		}
	}
	if parsed.Mode == "folder" {
		return p.save(ctx, selected, nil, parsed.Except)
	}
	if parsed.Mode == "initialize-git" {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, probeErr := projectGit(check, 64*1024, false, "--version")
		cancel()
		if errors.Is(probeErr, exec.ErrNotFound) || errors.Is(probeErr, os.ErrNotExist) {
			return p.save(ctx, selected, nil, parsed.Except)
		}
		if err = p.initialize(ctx, selected); err != nil {
			return nil, err
		}
		records = p.inspect(ctx, selected)
		if len(records) == 0 {
			return nil, sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
		}
		return p.save(ctx, selected, records, parsed.Except)
	}
	if len(records) == 0 {
		return &c.ProjectAddResult{Status: "confirmation-required", Path: selected}, nil
	}
	return p.save(ctx, selected, records, parsed.Except)
}

// initialize makes a folder a repository, with the files it has.
func (p *ProjectAdder) initialize(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := projectGit(ctx, 1024*1024, true, "-C", p.expandHome(path), "init"); err != nil {
		return sshPromptError("PROJECT_GIT_INIT_FAILED", "Git could not initialize this folder.")
	}
	return nil
}

// mostRepositories is how many repositories a folder that holds a single Project may
// have. One with more is where a person keeps all of theirs.
const mostRepositories = 20

// repositoriesIn lists the repositories that are directly in a folder, or none if there
// is nothing to choose between.
func (p *ProjectAdder) repositoriesIn(ctx context.Context, folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var found []string
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if _, err := os.Lstat(filepath.Join(path, ".git")); err != nil || !entry.IsDir() {
			continue
		}
		// A linked Worktree belongs to a repository elsewhere.
		records := p.inspect(ctx, path)
		if len(records) == 0 {
			continue
		}
		if root, err := p.directory(records[0].path); err != nil || root != path {
			continue
		}
		if found = append(found, path); len(found) > mostRepositories {
			return nil
		}
	}
	if len(found) < 2 {
		return nil
	}
	return found
}

// relinkCandidate is the Project whose missing folder the repository at root seems to be,
// or nil. A repository that is a Project itself is none.
func (p *ProjectAdder) relinkCandidate(ctx context.Context, root string) (*c.ProjectRelinkCandidate, error) {
	if existing, err := p.storage.FindLocalProjectByPath(root); err != nil || existing != nil {
		return nil, err
	}
	return p.movedHere(ctx, root)
}

// ResolveDirectory resolves and validates a directory on this Runtime host. The Projects
// in except are not named as the one that has it.
func (p *ProjectAdder) ResolveDirectory(ctx context.Context, path string, except []string) (*c.RemoteProjectDirectory, error) {
	resolved, err := p.directory(path)
	if err != nil {
		return nil, err
	}
	worktree, err := p.storage.FindLocalWorktreeByPath(resolved, except...)
	if err != nil {
		return nil, err
	}
	result := &c.RemoteProjectDirectory{Path: resolved, VCS: "none"}
	if len(p.inspect(ctx, resolved)) > 0 {
		result.VCS = "git"
	}
	if worktree != nil {
		result.ProjectID = &worktree.ProjectID
	}
	return result, nil
}

// expandHome replaces a leading ~ with the home directory of this host.
func (p *ProjectAdder) expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(p.home, path[1:])
	}
	return path
}

func (p *ProjectAdder) directory(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(p.expandHome(path))
	if err == nil {
		resolved, err = filepath.Abs(resolved)
	}
	if err == nil {
		var info os.FileInfo
		info, err = os.Stat(resolved)
		if err == nil && info.IsDir() {
			return resolved, nil
		}
	}
	return "", sshPromptError("PROJECT_PATH_UNAVAILABLE", "The selected Project directory cannot be accessed.")
}

func canonicalProjectPath(path string) string {
	original, _ := filepath.Abs(path)
	current := original
	var missing []string
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved
		}
		parent := filepath.Dir(current)
		if parent == current {
			return original
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

// pathContains tells whether b is the folder a or lies in it.
func pathContains(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (p *ProjectAdder) outsideWorkRoot(path string) error {
	project, work := canonicalProjectPath(path), canonicalProjectPath(p.workRoot)
	if pathContains(project, work) || pathContains(work, project) {
		return &c.RuntimeError{Code: "PROJECT_PATH_OVERLAPS_WORK_ROOT", Message: "The selected Project overlaps the managed Worktree directory at " + work + ". Choose a Project directory outside that path.", Details: map[string]any{"path": work}}
	}
	return nil
}

type projectWorktree struct {
	path, head string
	branch     *string
	// locked is set by `git worktree lock`: by Hearth for the Worktrees it
	// creates, or by another tool such as one preparing the checkout. Git
	// refuses to remove or prune it until it is unlocked.
	locked     bool
	lockReason string
}

// hearthWorktreeLock is the reason Hearth locks the Worktrees it creates, so
// `git worktree remove` and `prune` elsewhere cannot delete a checkout whose
// Chats, Terminals and drafts Hearth still owns. People see it in
// `git worktree list`, so it says where to remove the Worktree instead.
const hearthWorktreeLock = "Managed by Hearth; remove it from Hearth"

// foreignLock reports a lock some other tool holds; only those block Hearth.
func (w projectWorktree) foreignLock() bool {
	return w.locked && w.lockReason != hearthWorktreeLock
}

func (p *ProjectAdder) inspect(ctx context.Context, path string) []projectWorktree {
	output, err := projectGit(ctx, 1024*1024, false, "-C", path, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	var records []projectWorktree
	var current projectWorktree
	for _, line := range strings.Split(output+"\n", "\n") {
		switch {
		case line == "":
			if current.path != "" && current.head != "" {
				records = append(records, current)
			}
			current = projectWorktree{}
		case strings.HasPrefix(line, "worktree "):
			current.path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "HEAD "):
			current.head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			branch := line[min(len(line), len("branch refs/heads/")):]
			current.branch = &branch
		case line == "locked" || strings.HasPrefix(line, "locked "):
			current.locked = true
			current.lockReason = strings.TrimPrefix(strings.TrimPrefix(line, "locked"), " ")
		}
	}
	return records
}

// localFolder is a folder on this computer as a Project has it: of a
// repository, its main checkout, with every checkout Git lists.
type localFolder struct {
	root, vcs string
	records   []projectWorktree
}

// save adds the folder of selected as a Project, or opens the one that has only this
// folder already. Of a repository, selected can be any checkout and records are all of
// them; the Projects in except do not count.
func (p *ProjectAdder) save(ctx context.Context, selected string, records []projectWorktree, except []string) (*c.ProjectAddResult, error) {
	folder := localFolder{root: selected, vcs: "none", records: records}
	if len(records) > 0 {
		root, err := p.directory(records[0].path)
		if err != nil {
			return nil, err
		}
		folder.root, folder.vcs = root, "git"
	}
	if err := p.outsideWorkRoot(folder.root); err != nil {
		return nil, err
	}
	existing, err := p.projectOf([]localFolder{folder}, []string{selected}, except)
	if err != nil {
		return nil, err
	}
	if existing != "" {
		project, err := p.reopen(existing, []localFolder{folder}, []string{selected})
		if err != nil {
			return nil, err
		}
		return &c.ProjectAddResult{Status: "added", Project: project}, nil
	}
	project := newProject(filepath.Base(folder.root))
	project.RootPath, project.VCS = folder.root, folder.vcs
	worktrees, err := p.checkouts(project.ID, folder)
	if err != nil {
		return nil, err
	}
	if err := p.storage.SaveLocalProject(project, false, worktrees); err != nil {
		return nil, err
	}
	if p.captureIcon != nil {
		_ = p.captureIcon(ctx, project)
	}
	added, err := p.projectWithWorktrees(project.ID)
	if err != nil {
		return nil, err
	}
	return &c.ProjectAddResult{Status: "added", Project: added}, nil
}

// projectOf finds the stored Project that adding the folders leads to: the one that has
// exactly these, or for a hidden checkout at the only one of selected, its own. It is empty
// if there is none, but a checkout in the work root is then refused.
func (p *ProjectAdder) projectOf(folders []localFolder, selected, except []string) (string, error) {
	if len(selected) == 1 {
		if id, err := p.storage.projectOfHiddenCheckout(selected[0], except); err != nil || id != "" {
			return id, err
		}
	}
	roots := make([]string, len(folders))
	for i, folder := range folders {
		roots[i] = folder.root
	}
	for _, path := range selected {
		if err := p.outsideWorkRoot(path); err != nil {
			return "", err
		}
	}
	return p.storage.projectOfFolders(roots, except)
}

// reopen records what the folders of a stored Project hold now. If it was removed, the
// Sidebar shows it again, and so it does its hidden checkouts at selected.
func (p *ProjectAdder) reopen(id string, folders []localFolder, selected []string) (*c.ProjectWithWorktrees, error) {
	if err := p.storage.restoreProject(id); err != nil {
		return nil, err
	}
	for _, path := range selected {
		if err := p.storage.ReviveLocalWorktree(id, path); err != nil {
			return nil, err
		}
	}
	project, bindings, err := p.localFolders(id)
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		at := slices.IndexFunc(bindings, func(binding c.ProjectHostBinding) bool { return binding.RootPath == folder.root })
		if at < 0 {
			return nil, sshPromptError("PROJECT_FOLDER_NOT_FOUND", "The Project no longer has this folder.")
		}
		if err := p.saveFolder(*project, &bindings[at], folder); err != nil {
			return nil, err
		}
	}
	return p.projectWithWorktrees(id)
}

// newProject is a Project that is not stored yet and has no folder.
func newProject(name string) c.Project {
	now := chatNow()
	return c.Project{ID: uuid.NewString(), Name: name, IconPreference: c.ProjectIconPreference{Kind: "automatic"}, CreatedAt: now, UpdatedAt: now}
}

// saveFolder records what a folder of a stored Project holds now.
func (p *ProjectAdder) saveFolder(project c.Project, binding *c.ProjectHostBinding, folder localFolder) error {
	if err := p.outsideWorkRoot(folder.root); err != nil {
		return err
	}
	worktrees, err := p.checkouts(project.ID, folder)
	if err != nil {
		return err
	}
	project.RootPath, project.VCS, project.UpdatedAt = folder.root, folder.vcs, chatNow()
	return p.storage.saveLocalFolder(project, true, binding, worktrees)
}

// checkouts are the Worktrees that a folder gives a Project, under the
// identities they already have there.
func (p *ProjectAdder) checkouts(project string, folder localFolder) ([]c.Worktree, error) {
	records := folder.records
	if folder.vcs == "none" {
		records = []projectWorktree{{path: folder.root}}
	}
	worktrees := []c.Worktree{}
	for index, record := range records {
		path, availability := record.path, "available"
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		} else {
			availability = "unavailable"
		}
		// A link stands where a checkout that Git still knows was deleted.
		if index != 0 && path == folder.root {
			continue
		}
		if index != 0 {
			detached, err := p.storage.IsLocalWorktreeDetached(project, path)
			if err != nil {
				return nil, err
			}
			if detached {
				continue
			}
		}
		// A checkout keeps its identity within its Project only. One that
		// another Project already shows, such as a Worktree of a repository
		// that moved, stays there with its Chats.
		id := uuid.NewString()
		known, err := p.storage.localWorktreeOwner(project, path)
		if err != nil {
			return nil, err
		}
		if known != nil && known.ProjectID == project {
			id = known.ID
		} else if known != nil && index != 0 {
			continue
		} else if index != 0 {
			// Hearth made it for another Project, which may not have recorded it yet.
			inside, err := filepath.Rel(canonicalProjectPath(p.workRoot), path)
			if err != nil {
				inside = ".."
			}
			name, _, _ := strings.Cut(inside, string(filepath.Separator))
			if owned, err := p.storage.ownsWorktreeRoot(project, name); err != nil {
				return nil, err
			} else if owned {
				continue
			}
		}
		worktree := c.Worktree{ID: id, ProjectID: project, Path: path, Branch: record.branch, IsMainWorktree: index == 0, Availability: availability}
		if record.head != "" {
			head := record.head
			worktree.Head = &head
		}
		worktrees = append(worktrees, worktree)
	}
	return worktrees, nil
}

// projectWithWorktrees reads a stored Project as the interface shows it.
func (p *ProjectAdder) projectWithWorktrees(id string) (*c.ProjectWithWorktrees, error) {
	projects, err := p.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	for i := range projects {
		if projects[i].Project.ID == id {
			return &projects[i], nil
		}
	}
	return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
}

var errProjectCommandOutputLimit = errors.New("Git output exceeded maximum buffer")

type projectCommandOutput struct {
	bytes.Buffer
	limit    int
	cancel   context.CancelFunc
	overflow bool
}

func (b *projectCommandOutput) Write(data []byte) (int, error) {
	if b.Len()+len(data) > b.limit {
		b.overflow = true
		b.cancel()
		return 0, errProjectCommandOutputLimit
	}
	return b.Buffer.Write(data)
}
func projectGit(ctx context.Context, limit int, noninteractive bool, args ...string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	configureProjectGit(cmd)
	if noninteractive {
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "LC_ALL=C")
	}
	out, stderr := &projectCommandOutput{limit: limit, cancel: cancel}, &projectCommandOutput{limit: limit, cancel: cancel}
	cmd.Stdout, cmd.Stderr = out, stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if out.overflow || stderr.overflow {
		err = errProjectCommandOutputLimit
	}
	if err != nil {
		err = &projectGitFailure{cause: err, stderr: stderr.String()}
	}
	return out.String(), err
}

// ListDirectories resolves symlinked folders on the owning host and bounds the
// result before returning it to the project picker.
func (p *ProjectAdder) ListDirectories(ctx context.Context, path string) (*c.ProjectDirectoryListing, error) {
	dir, err := p.directory(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	listing := c.ProjectDirectoryListing{Path: dir, PathFlavor: "posix", Entries: []c.ProjectDirectoryEntry{}}
	if runtime.GOOS == "windows" {
		listing.PathFlavor = "win32"
	}
	if parent := filepath.Dir(dir); parent != dir {
		listing.ParentPath = &parent
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(256)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			child := filepath.Join(dir, entry.Name())
			isDir := entry.IsDir()
			if entry.Type()&os.ModeSymlink != 0 {
				info, err := os.Stat(child)
				isDir = err == nil && info.IsDir()
			}
			if !isDir {
				continue
			}
			if len(listing.Entries) >= 10000 {
				return nil, &c.RuntimeError{Code: "DIRECTORY_TOO_LARGE", Message: "Enter a more specific folder."}
			}
			listing.Entries = append(listing.Entries, c.ProjectDirectoryEntry{Name: entry.Name(), Path: child})
		}
	}
	slices.SortFunc(listing.Entries, func(a, b c.ProjectDirectoryEntry) int { return strings.Compare(a.Name, b.Name) })
	return &listing, nil
}
