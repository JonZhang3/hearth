package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var worktreeNameParts = regexp.MustCompile(`[^\p{L}\p{N}._-]+|[-]{2,}|[.]{2,}`)

func worktreeSlug(name string) (string, error) {
	name = worktreeNameParts.ReplaceAllStringFunc(strings.TrimSpace(name), func(part string) string {
		if part[0] == '.' {
			return "."
		}
		return "-"
	})
	name = strings.Trim(name, ".-")
	if name == "" {
		return "", sshPromptError("INVALID_WORKTREE_NAME", "Enter a valid Worktree name.")
	}
	runes := []rune(name)
	return string(runes[:min(120, len(runes))]), nil
}

// localRepository finds a Project with the repository of it that a binding
// names, or its first folder.
func (p *ProjectAdder) localRepository(id, bindingID string) (*c.Project, *c.ProjectHostBinding, error) {
	project, err := p.storage.GetProject(id)
	if err != nil {
		return nil, nil, err
	}
	if project == nil {
		return nil, nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	var binding *c.ProjectHostBinding
	if bindingID == "" {
		binding, err = p.storage.GetLocalProjectBinding(id)
	} else {
		binding, err = p.storage.GetProjectHostBinding(bindingID)
	}
	if err != nil {
		return nil, nil, err
	}
	if binding == nil || binding.ProjectID != id || binding.Host.Kind != "local" {
		return nil, nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "Create the Worktree on the owning host.")
	}
	if binding.VCS != "git" {
		return nil, nil, sshPromptError("NOT_GIT_REPOSITORY", "Worktree creation requires a Git Project.")
	}
	return project, binding, p.outsideWorkRoot(binding.RootPath)
}

func worktreeGit(ctx context.Context, root string, args ...string) (string, error) {
	return projectGit(ctx, 4*1024*1024, true, append([]string{"-C", root}, args...)...)
}

func worktreeRefExists(ctx context.Context, root, ref string) bool {
	_, err := worktreeGit(ctx, root, "show-ref", "--verify", "--quiet", "--", ref)
	return err == nil
}

// A tracking ref's destination can contain a multi-component remote name or a
// custom namespace. Reverse the configured fetch mapping to recover the branch.
func worktreeRemoteBranchName(ctx context.Context, root, ref string) string {
	if !strings.HasPrefix(ref, "refs/remotes/") {
		return ""
	}
	config, err := worktreeGit(ctx, root, "config", "--get-regexp", `^remote\..*\.fetch$`)
	if err != nil {
		return ""
	}
	var name string
	for line := range strings.SplitSeq(config, "\n") {
		_, spec, _ := strings.Cut(line, " ")
		src, dst, ok := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		branch, head := strings.CutPrefix(src, "refs/heads/")
		if !ok || !head {
			continue
		}
		if before, after, wildcard := strings.Cut(dst, "*"); wildcard {
			middle, prefix := strings.CutPrefix(ref, before)
			middle, suffix := strings.CutSuffix(middle, after)
			if !prefix || !suffix {
				continue
			}
			branch = strings.Replace(branch, "*", middle, 1)
		} else if ref != dst {
			continue
		}
		if name != "" && name != branch {
			return ""
		}
		name = branch
	}
	return name
}

// defaultWorktreeBase is what a new branch of the repository starts from unless the
// user names something else: the default branch of its remote, or else what is checked
// out. It is empty if there is neither.
func defaultWorktreeBase(ctx context.Context, root string) string {
	for _, args := range [][]string{{"symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"}, {"symbolic-ref", "--quiet", "HEAD"}} {
		if out, err := worktreeGit(ctx, root, args...); err == nil && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(out)
		}
	}
	if _, err := worktreeGit(ctx, root, "rev-parse", "--verify", "HEAD"); err == nil {
		return "HEAD"
	}
	return ""
}

// addWorktreeCheckout makes a checkout of the repository at target, on a new branch from
// base or, with reuse, on the branch as it is. With force, Git allows that although it still
// knows another checkout on the branch. Its error is what Git said.
func addWorktreeCheckout(ctx context.Context, root, target, branch, base string, reuse, force bool) error {
	args := []string{"worktree", "add"}
	if force {
		args = append(args, "--force")
	}
	if reuse {
		args = append(args, "--", target, branch)
	} else {
		if strings.HasPrefix(base, "refs/remotes/") {
			args = append(args, "--track")
		}
		args = append(args, "-b", branch, "--", target, base)
	}
	if _, err := worktreeGit(ctx, root, args...); err != nil {
		return sshPromptError("WORKTREE_CREATE_FAILED", strings.TrimSpace(err.Error()))
	}
	// Best effort: the checkout works without the lock, which only keeps
	// other tools from removing it behind Hearth's back.
	_, _ = worktreeGit(ctx, root, "worktree", "lock", "--reason", hearthWorktreeLock, "--", target)
	return nil
}

// heldBranches tells of each branch that Git has a checkout on whether that checkout is
// still there. One whose folder is gone, which Git knows until it is pruned, keeps nobody
// from using the branch.
func heldBranches(records []projectWorktree) map[string]bool {
	held := map[string]bool{}
	for _, record := range records {
		if record.branch != nil {
			held[*record.branch] = held[*record.branch] || !folderGone(record.path)
		}
	}
	return held
}

func (p *ProjectAdder) WorktreeCreateOptions(ctx context.Context, input c.WorktreeReferenceInput, fetch bool) (c.WorktreeCreateOptions, error) {
	var options c.WorktreeCreateOptions
	_, repository, err := p.localRepository(input.ProjectID, input.BindingID)
	if err != nil {
		return options, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if remotes, e := worktreeGit(ctx, repository.RootPath, "remote"); fetch && e == nil && strings.TrimSpace(remotes) != "" {
		if _, e = worktreeGit(ctx, repository.RootPath, "fetch", "--all", "--prune"); e != nil {
			warning := "Remote references could not be refreshed. Local references are still available."
			options.FetchWarning = &warning
		}
	}
	if input.RemoteRef != "" {
		options.SuggestedBranch = worktreeRemoteBranchName(ctx, repository.RootPath, input.RemoteRef)
	}
	if base := defaultWorktreeBase(ctx, repository.RootPath); base != "" {
		options.DefaultBaseRef = &base
	}
	generated := [...]string{"Badger", "Cedar", "Dolphin", "Falcon", "Juniper", "Kestrel", "Lynx", "Maple", "Otter", "Puffin", "Raven", "Willow"}
	occupied := map[string]bool{}
	list, e := p.storage.ListProjects()
	if e != nil {
		return options, e
	}
	for _, entry := range list {
		if entry.Project.ID != input.ProjectID {
			continue
		}
		for _, w := range entry.Worktrees {
			if w.Branch != nil {
				occupied[strings.ToLower(*w.Branch)] = true
			}
			if w.DisplayName != nil && *w.DisplayName != nil {
				occupied[strings.ToLower(**w.DisplayName)] = true
			}
		}
	}
	options.SuggestedName = fmt.Sprintf("Worktree-%d", time.Now().UnixMilli())
	for i := 0; i < 10000 && ctx.Err() == nil; i++ {
		name := generated[i%len(generated)]
		if i >= len(generated) {
			name = fmt.Sprintf("%s-%d", name, i/len(generated)+1)
		}
		if !occupied[strings.ToLower(name)] && !worktreeRefExists(ctx, repository.RootPath, "refs/heads/"+name) {
			options.SuggestedName = name
			break
		}
	}
	return options, ctx.Err()
}

func (p *ProjectAdder) SearchWorktreeReferences(ctx context.Context, input c.WorktreeReferenceInput) (c.WorktreeReferenceResult, error) {
	result := c.WorktreeReferenceResult{References: []c.WorktreeCreateReference{}}
	_, repository, err := p.localRepository(input.ProjectID, input.BindingID)
	if err != nil {
		return result, err
	}
	if input.Limit == 0 {
		input.Limit = 50
	}
	if input.Limit < 1 || input.Limit > 100 || len([]rune(input.Query)) > 256 {
		return result, errors.New("invalid Worktree reference search")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := worktreeGit(ctx, repository.RootPath, "for-each-ref", "--sort=refname", "--format=%(refname)%00%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return result, err
	}
	occupied := heldBranches(p.inspect(ctx, repository.RootPath))
	query := strings.ToLower(strings.TrimSpace(input.Query))
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		ref, sym, _ := strings.Cut(line, "\x00")
		if ref == "" || sym != "" || input.Cursor != nil && ref <= *input.Cursor {
			continue
		}
		name, kind := strings.TrimPrefix(ref, "refs/heads/"), "local"
		if strings.HasPrefix(ref, "refs/remotes/") {
			name, kind = strings.TrimPrefix(ref, "refs/remotes/"), "remote"
		}
		if !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		if len(result.References) == input.Limit {
			cursor := result.References[len(result.References)-1].FullName
			result.NextCursor = &cursor
			break
		}
		result.References = append(result.References, c.WorktreeCreateReference{Name: name, FullName: ref, Kind: kind, CheckedOut: kind == "local" && occupied[name]})
	}
	return result, nil
}

// CreateWorktree makes a Worktree of a repository in a folder of its own, where the
// other folders of the Project have their place beside it; see worktree_folder.go.
func (p *ProjectAdder) CreateWorktree(ctx context.Context, input c.WorktreeCreateInput) (*c.WorktreeCreateResult, error) {
	project, repository, err := p.localRepository(input.ProjectID, input.BindingID)
	if err != nil {
		return nil, err
	}
	options, err := p.WorktreeCreateOptions(ctx, c.WorktreeReferenceInput{ProjectID: input.ProjectID, BindingID: input.BindingID}, false)
	if err != nil {
		return nil, err
	}
	name, base, branch := strings.TrimSpace(input.Name), strings.TrimSpace(input.BaseRef), strings.TrimSpace(input.BranchName)
	if name == "" {
		name = options.SuggestedName
	}
	if base == "" && options.DefaultBaseRef != nil {
		base = *options.DefaultBaseRef
	}
	if len(utf16.Encode([]rune(name))) > 160 || len(base) > 1100 || len(branch) > 1024 || base == "" || strings.HasPrefix(base, "-") {
		return nil, sshPromptError("WORKTREE_BASE_REQUIRED", "Choose a valid base branch or reference.")
	}
	slug, err := worktreeSlug(name)
	if err != nil {
		return nil, err
	}
	whole := ctx
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err = worktreeGit(ctx, repository.RootPath, "rev-parse", "--verify", "--end-of-options", base+"^{commit}"); err != nil {
		return nil, sshPromptError("WORKTREE_BASE_REQUIRED", "Choose a valid base branch or reference.")
	}
	if err = requireWorktreePaths(ctx, repository.RootPath, base, input.RequiredPaths); err != nil {
		return nil, err
	}
	if input.ReuseExistingBranch {
		if !strings.HasPrefix(base, "refs/heads/") {
			return nil, sshPromptError("WORKTREE_BASE_REQUIRED", "Choose an existing local branch.")
		}
		branch = strings.TrimPrefix(base, "refs/heads/")
	}
	if branch != "" {
		if strings.HasPrefix(branch, "-") {
			return nil, sshPromptError("INVALID_WORKTREE_NAME", "Enter a valid branch name.")
		}
		if _, err = worktreeGit(ctx, repository.RootPath, "check-ref-format", "refs/heads/"+branch); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			return nil, sshPromptError("INVALID_WORKTREE_NAME", "Enter a valid branch name.")
		}
		if !input.ReuseExistingBranch && worktreeRefExists(ctx, repository.RootPath, "refs/heads/"+branch) {
			return nil, &c.RuntimeError{Code: "WORKTREE_BRANCH_EXISTS", Message: "The branch already exists.", Details: map[string]any{"branch": branch}}
		}
	}
	projectSlug, err := worktreeSlug(project.Name)
	if err != nil {
		return nil, err
	}
	root := canonicalProjectPath(p.workRoot)
	// The project ID keeps generated roots stable and independent of names shared by two repositories.
	projectRoot, err := p.storage.reserveWorktreeRoot(project.ID, projectSlug, root)
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(root, projectRoot)
	if canonicalProjectPath(folder) != folder {
		return nil, errors.New("Worktree project directory must not be a symbolic link")
	}
	if err = os.MkdirAll(folder, 0700); err != nil {
		return nil, err
	}
	records := p.inspect(ctx, repository.RootPath)
	held, known := heldBranches(records)[branch]
	force := input.ReuseExistingBranch && known && !held
	for i := 1; i < 10000; i++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		candidate := slug
		if i > 1 {
			candidate = fmt.Sprintf("%s-%d", slug, i)
		}
		place := filepath.Join(folder, candidate)
		if _, err = os.Lstat(place); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		target := filepath.Join(place, filepath.Base(repository.RootPath))
		// Git refuses the place of a checkout that is gone but still known to it.
		if slices.ContainsFunc(records, func(record projectWorktree) bool { return canonicalProjectPath(record.path) == target }) {
			continue
		}
		usedBranch := branch
		if usedBranch == "" {
			usedBranch = candidate
			if worktreeRefExists(ctx, repository.RootPath, "refs/heads/"+usedBranch) {
				continue
			}
		}
		if err = os.Mkdir(place, 0700); err != nil {
			return nil, err
		}
		if err = addWorktreeCheckout(ctx, repository.RootPath, target, usedBranch, base, input.ReuseExistingBranch, force); err != nil {
			_ = os.Remove(place)
			return nil, err
		}
		worktree, err := p.recordCheckout(ctx, *project, repository, target, "", name)
		if err != nil {
			return nil, err
		}
		warning := options.FetchWarning
		for _, also := range input.Also {
			// The Worktree is there; one that failed can still get its checkout later.
			if _, _, err := p.isolateFolder(whole, worktree.ID, also.BindingID, also.BaseRef); err != nil {
				text := err.Error()
				warning = &text
			}
		}
		if err = p.linkFolders(whole, *worktree); err != nil {
			return nil, err
		}
		saved, err := p.projectWithWorktrees(project.ID)
		if err != nil {
			return nil, err
		}
		return &c.WorktreeCreateResult{Project: *saved, Worktree: *worktree, Warning: warning}, nil
	}
	return nil, sshPromptError("WORKTREE_PATH_UNAVAILABLE", "A Worktree directory could not be allocated.")
}

// requireWorktreePaths refuses a base that lacks one of the paths.
func requireWorktreePaths(ctx context.Context, root, base string, paths []string) error {
	found, err := treePaths(ctx, root, base, paths)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if !slices.Contains(found, path) {
			return &c.RuntimeError{Code: "WORKTREE_PATH_MISSING", Message: "The branch does not have " + path + ".", Details: map[string]any{"path": path}}
		}
	}
	return nil
}

// treePaths lists which of the paths a commit has.
func treePaths(ctx context.Context, root, commit string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	// Without -t, a directory goes unlisted once a path inside it is named too.
	out, err := worktreeGit(ctx, root, append([]string{"--literal-pathspecs", "ls-tree", "-t", "-z", "--full-tree", "--name-only", commit, "--"}, paths...)...)
	return strings.Split(out, "\x00"), err
}

func (s *SQLiteStorage) reserveWorktreeRoot(id, name, root string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	var stored *string
	if err := s.conn.QueryRowContext(ctx, `SELECT work_root_name FROM projects WHERE id=?`, id).Scan(&stored); err != nil {
		return "", err
	}
	if stored != nil {
		if *stored == "" || *stored == "." || *stored == ".." || filepath.Base(*stored) != *stored {
			return "", errors.New("invalid Worktree project directory")
		}
		return *stored, nil
	}
	for i := 1; i < 10000; i++ {
		candidate := name
		if i > 1 {
			candidate = fmt.Sprintf("%s-%d", name, i)
		}
		var reserved bool
		if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE work_root_name=? COLLATE NOCASE)`, candidate).Scan(&reserved); err != nil {
			return "", err
		}
		if reserved {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, candidate)); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		_, err := s.conn.ExecContext(ctx, `UPDATE projects SET work_root_name=? WHERE id=?`, candidate, id)
		return candidate, err
	}
	return "", sshPromptError("WORKTREE_PATH_UNAVAILABLE", "A Project work directory could not be allocated.")
}

func (p *ProjectAdder) HandleWorktreeCreation(ctx context.Context, request c.Request, queue *KeyedOperationQueue) (any, error) {
	var input c.WorktreeReferenceInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if input.ProjectID == "" {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	switch request.Method {
	case "worktree.references.search":
		return p.SearchWorktreeReferences(ctx, input)
	case "worktree.createOptions":
		return queue.Run(input.ProjectID, func() (any, error) { return p.WorktreeCreateOptions(ctx, input, true) })
	case "worktree.create":
		var create c.WorktreeCreateInput
		if err := json.Unmarshal(request.Params, &create); err != nil {
			return nil, err
		}
		return queue.Run(create.ProjectID, func() (any, error) { return p.CreateWorktree(ctx, create) })
	default:
		return nil, errors.New("invalid Worktree creation method")
	}
}
