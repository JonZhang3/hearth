package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var workspaceNameParts = regexp.MustCompile(`[^\p{L}\p{N}._-]+|[-]{2,}|[.]{2,}`)

func workspaceSlug(name string) (string, error) {
	name = workspaceNameParts.ReplaceAllStringFunc(strings.TrimSpace(name), func(part string) string {
		if part[0] == '.' {
			return "."
		}
		return "-"
	})
	name = strings.Trim(name, ".-")
	if name == "" {
		return "", sshPromptError("INVALID_WORKSPACE_NAME", "Enter a valid Workspace name.")
	}
	runes := []rune(name)
	return string(runes[:min(120, len(runes))]), nil
}

func (p *ProjectAdder) localGitWorkspaceProject(id, bindingID string) (*c.Project, error) {
	project, err := p.storage.GetProject(id)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	if project.VCS != "git" {
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "Workspace creation requires a Git Project.")
	}
	binding, err := p.storage.GetLocalProjectBinding(id)
	if err != nil {
		return nil, err
	}
	if binding == nil || bindingID != "" && bindingID != binding.ID {
		return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "Create the Workspace on the owning host.")
	}
	if err = p.outsideWorkRoot(project.RootPath); err != nil {
		return nil, err
	}
	return project, nil
}

func workspaceGit(ctx context.Context, root string, args ...string) (string, error) {
	return projectGit(ctx, 4*1024*1024, true, append([]string{"-C", root}, args...)...)
}

func workspaceRefExists(ctx context.Context, root, ref string) bool {
	_, err := workspaceGit(ctx, root, "show-ref", "--verify", "--quiet", "--", ref)
	return err == nil
}

func (p *ProjectAdder) WorkspaceCreateOptions(ctx context.Context, id, binding string, fetch bool) (c.WorkspaceCreateOptions, error) {
	var options c.WorkspaceCreateOptions
	project, err := p.localGitWorkspaceProject(id, binding)
	if err != nil {
		return options, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if remotes, e := workspaceGit(ctx, project.RootPath, "remote"); fetch && e == nil && strings.TrimSpace(remotes) != "" {
		if _, e = workspaceGit(ctx, project.RootPath, "fetch", "--all", "--prune"); e != nil {
			warning := "Remote references could not be refreshed. Local references are still available."
			options.FetchWarning = &warning
		}
	}
	for _, args := range [][]string{{"symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"}, {"symbolic-ref", "--quiet", "HEAD"}} {
		if out, e := workspaceGit(ctx, project.RootPath, args...); e == nil && strings.TrimSpace(out) != "" {
			ref := strings.TrimSpace(out)
			options.DefaultBaseRef = &ref
			break
		}
	}
	if options.DefaultBaseRef == nil {
		if _, e := workspaceGit(ctx, project.RootPath, "rev-parse", "--verify", "HEAD"); e == nil {
			head := "HEAD"
			options.DefaultBaseRef = &head
		}
	}
	generated := [...]string{"Badger", "Cedar", "Dolphin", "Falcon", "Juniper", "Kestrel", "Lynx", "Maple", "Otter", "Puffin", "Raven", "Willow"}
	occupied := map[string]bool{}
	list, e := p.storage.ListProjects()
	if e != nil {
		return options, e
	}
	for _, entry := range list {
		if entry.Project.ID != id {
			continue
		}
		for _, w := range entry.Workspaces {
			if w.Branch != nil {
				occupied[strings.ToLower(*w.Branch)] = true
			}
			if w.DisplayName != nil && *w.DisplayName != nil {
				occupied[strings.ToLower(**w.DisplayName)] = true
			}
		}
	}
	options.SuggestedName = fmt.Sprintf("Workspace-%d", time.Now().UnixMilli())
	for i := 0; i < 10000 && ctx.Err() == nil; i++ {
		name := generated[i%len(generated)]
		if i >= len(generated) {
			name = fmt.Sprintf("%s-%d", name, i/len(generated)+1)
		}
		if !occupied[strings.ToLower(name)] && !workspaceRefExists(ctx, project.RootPath, "refs/heads/"+name) {
			options.SuggestedName = name
			break
		}
	}
	return options, ctx.Err()
}

func (p *ProjectAdder) SearchWorkspaceReferences(ctx context.Context, input c.WorkspaceReferenceInput) (c.WorkspaceReferenceResult, error) {
	result := c.WorkspaceReferenceResult{References: []c.WorkspaceCreateReference{}}
	project, err := p.localGitWorkspaceProject(input.ProjectID, input.BindingID)
	if err != nil {
		return result, err
	}
	if input.Limit == 0 {
		input.Limit = 50
	}
	if input.Limit < 1 || input.Limit > 100 || len([]rune(input.Query)) > 256 {
		return result, errors.New("invalid Workspace reference search")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := workspaceGit(ctx, project.RootPath, "for-each-ref", "--sort=refname", "--format=%(refname)%00%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return result, err
	}
	occupied := map[string]bool{}
	for _, tree := range p.inspect(ctx, project.RootPath) {
		if tree.branch != nil {
			occupied[*tree.branch] = true
		}
	}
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
		result.References = append(result.References, c.WorkspaceCreateReference{Name: name, FullName: ref, Kind: kind, CheckedOut: kind == "local" && occupied[name]})
	}
	return result, nil
}

func (p *ProjectAdder) CreateWorkspace(ctx context.Context, input c.WorkspaceCreateInput) (*c.WorkspaceCreateResult, error) {
	project, err := p.localGitWorkspaceProject(input.ProjectID, input.BindingID)
	if err != nil {
		return nil, err
	}
	options, err := p.WorkspaceCreateOptions(ctx, input.ProjectID, input.BindingID, false)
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
		return nil, sshPromptError("WORKSPACE_BASE_REQUIRED", "Choose a valid base branch or reference.")
	}
	slug, err := workspaceSlug(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err = workspaceGit(ctx, project.RootPath, "rev-parse", "--verify", "--end-of-options", base+"^{commit}"); err != nil {
		return nil, sshPromptError("WORKSPACE_BASE_REQUIRED", "Choose a valid base branch or reference.")
	}
	if input.ReuseExistingBranch {
		if !strings.HasPrefix(base, "refs/heads/") {
			return nil, sshPromptError("WORKSPACE_BASE_REQUIRED", "Choose an existing local branch.")
		}
		branch = strings.TrimPrefix(base, "refs/heads/")
	}
	if branch != "" {
		if strings.HasPrefix(branch, "-") {
			return nil, sshPromptError("INVALID_WORKSPACE_NAME", "Enter a valid branch name.")
		}
		if _, err = workspaceGit(ctx, project.RootPath, "check-ref-format", "refs/heads/"+branch); err != nil {
			return nil, err
		}
		if !input.ReuseExistingBranch && workspaceRefExists(ctx, project.RootPath, "refs/heads/"+branch) {
			return nil, sshPromptError("WORKSPACE_BRANCH_EXISTS", "The branch already exists.")
		}
	}
	projectSlug, err := workspaceSlug(project.Name)
	if err != nil {
		return nil, err
	}
	root := canonicalProjectPath(p.workRoot)
	// The project ID keeps generated roots stable and independent of names shared by two repositories.
	projectRoot, err := p.storage.reserveWorkspaceRoot(project.ID, projectSlug, root)
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(root, projectRoot)
	if canonicalProjectPath(folder) != folder {
		return nil, errors.New("Workspace project directory must not be a symbolic link")
	}
	if err = os.MkdirAll(folder, 0700); err != nil {
		return nil, err
	}
	for i := 1; i < 10000; i++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		candidate := slug
		if i > 1 {
			candidate = fmt.Sprintf("%s-%d", slug, i)
		}
		target := filepath.Join(folder, candidate)
		if _, err = os.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		usedBranch := branch
		if usedBranch == "" {
			usedBranch = candidate
			if workspaceRefExists(ctx, project.RootPath, "refs/heads/"+usedBranch) {
				continue
			}
		}
		args := []string{"worktree", "add"}
		if input.ReuseExistingBranch {
			args = append(args, "--", target, usedBranch)
		} else {
			if strings.HasPrefix(base, "refs/remotes/") {
				args = append(args, "--track")
			}
			args = append(args, "-b", usedBranch, "--", target, base)
		}
		if out, e := workspaceGit(ctx, project.RootPath, args...); e != nil {
			return nil, sshPromptError("WORKSPACE_CREATE_FAILED", strings.TrimSpace(out))
		}
		path := canonicalProjectPath(target)
		if err = p.storage.RestoreLocalWorkspace(path); err != nil {
			return nil, err
		}
		added, err := p.save(ctx, project.RootPath, "git", p.inspect(ctx, project.RootPath), project)
		if err != nil {
			return nil, err
		}
		for i, w := range added.Project.Workspaces {
			if canonicalProjectPath(w.Path) != path {
				continue
			}
			updated, e := p.storage.UpdateWorkspaceDisplayName(w.ID, name)
			if e != nil {
				return nil, e
			}
			added.Project.Workspaces[i] = *updated
			return &c.WorkspaceCreateResult{Project: *added.Project, Workspace: *updated, Warning: options.FetchWarning}, nil
		}
		return nil, sshPromptError("WORKSPACE_CREATE_FAILED", "Git created the worktree but Hearth could not find it.")
	}
	return nil, sshPromptError("WORKSPACE_PATH_UNAVAILABLE", "A Workspace directory could not be allocated.")
}

func (s *SQLiteStorage) reserveWorkspaceRoot(id, name, root string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	var stored *string
	if err := s.conn.QueryRowContext(ctx, `SELECT work_root_name FROM projects WHERE id=?`, id).Scan(&stored); err != nil {
		return "", err
	}
	if stored != nil {
		if *stored == "" || *stored == "." || *stored == ".." || filepath.Base(*stored) != *stored {
			return "", errors.New("invalid Workspace project directory")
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
	return "", sshPromptError("WORKSPACE_PATH_UNAVAILABLE", "A Project work directory could not be allocated.")
}

func (p *ProjectAdder) HandleWorkspaceCreation(ctx context.Context, request c.Request, queue *KeyedOperationQueue) (any, error) {
	var input c.WorkspaceReferenceInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if input.ProjectID == "" {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	switch request.Method {
	case "workspace.references.search":
		return p.SearchWorkspaceReferences(ctx, input)
	case "workspace.createOptions":
		return queue.Run(input.ProjectID, func() (any, error) { return p.WorkspaceCreateOptions(ctx, input.ProjectID, input.BindingID, true) })
	case "workspace.create":
		var create c.WorkspaceCreateInput
		if err := json.Unmarshal(request.Params, &create); err != nil {
			return nil, err
		}
		return queue.Run(create.ProjectID, func() (any, error) { return p.CreateWorkspace(ctx, create) })
	default:
		return nil, errors.New("invalid Workspace creation method")
	}
}
