package runtime

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectRelink points a Project whose folder is gone to the folder's new place.
// It finds out what runs through the owners of a removal.
type ProjectRelink struct {
	projects *ProjectAdder
	removal  *ProjectRemoval
}

func NewProjectRelink(projects *ProjectAdder, removal *ProjectRemoval) *ProjectRelink {
	if projects == nil || removal == nil {
		panic("project relink requires Projects and their live owners")
	}
	return &ProjectRelink{projects: projects, removal: removal}
}

func (s *ProjectRelink) Handle(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseProjectRelinkInput(request.Params)
	if err != nil {
		return nil, err
	}
	return s.removal.queue.Run(input.ProjectID, func() (any, error) { return s.relink(ctx, *input) })
}

func (s *ProjectRelink) relink(ctx context.Context, input c.ProjectRelinkInput) (*c.ProjectRelinkResult, error) {
	storage := s.projects.storage
	project, err := storage.GetProject(input.ProjectID)
	if err != nil {
		return nil, err
	}
	var binding *c.ProjectHostBinding
	if input.BindingID == "" {
		binding, err = storage.GetLocalProjectBinding(input.ProjectID)
	} else {
		binding, err = storage.GetProjectHostBinding(input.BindingID)
	}
	if err != nil {
		return nil, err
	}
	if project == nil || binding == nil || binding.ProjectID != project.ID || binding.Host.Kind != "local" || project.ID == c.StandaloneProjectID {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	// Were the old folder there too, the new one would be a copy.
	if !folderGone(binding.RootPath) {
		return nil, sshPromptError("PROJECT_FOLDER_EXISTS", "The Project's folder is still at "+binding.RootPath+".")
	}
	root, err := s.newRoot(ctx, *binding, input.Path)
	if err != nil {
		return nil, err
	}
	if binding.VCS == "git" && !input.Confirmed {
		known, err := s.projects.knowsRepository(ctx, *binding, root)
		if err != nil {
			return nil, err
		}
		if !known {
			return &c.ProjectRelinkResult{Status: "confirmation-required"}, nil
		}
	}
	folders, err := storage.ListProjectHostBindings(project.ID)
	if err != nil {
		return nil, err
	}
	if err := fits(folders, binding.ID, root); err != nil {
		return nil, err
	}
	// The folder may have been added at its new place meanwhile. This Project would be the
	// same as that one, so it gives way if nothing was done in it.
	replaced := ""
	if len(folders) == 1 {
		if replaced, err = storage.unusedProjectAt(root); err != nil {
			return nil, err
		}
		if replaced != "" {
			if unsaved, err := s.unsavedFiles(replaced); err != nil {
				return nil, err
			} else if unsaved {
				replaced = ""
			}
		}
	}
	worktrees, _, err := s.settle(ctx, project.ID, binding.ID)
	if err != nil {
		return nil, err
	}
	var gone []string
	if replaced != "" {
		if _, gone, err = s.settle(ctx, replaced, ""); err != nil {
			return nil, err
		}
	}
	paths := map[string]string{}
	var repair []string
	from, to := changedPath(binding.RootPath, root)
	for _, worktree := range worktrees {
		path := movedPath(worktree.Path, binding.RootPath, root)
		// A checkout beside the main one can have moved with the same folder.
		if beside := movedPath(worktree.Path, from, to); path == worktree.Path && beside != path && folderGone(path) && !folderGone(beside) {
			path = beside
		}
		if path != worktree.Path {
			paths[worktree.ID] = path
			if !worktree.IsMainWorktree && !folderGone(path) {
				repair = append(repair, path)
			}
		}
	}
	if err := storage.RelinkLocalProject(binding.ID, root, paths, replaced); err != nil {
		return nil, err
	}
	if replaced != "" {
		if err := s.removal.sessions.ForgetWorktrees(gone, &replaced); err != nil {
			log.Printf("Forgetting the views of the replaced Project %s: %v", replaced, err)
		}
		s.removal.owners.ForgetNavigation(gone)
	}
	if binding.VCS == "git" {
		s.projects.repairWorktrees(ctx, root, repair)
	}
	synced, err := s.projects.RefreshLocal(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	others, err := s.movedAlong(ctx, binding.RootPath, root)
	if err != nil {
		return nil, err
	}
	return &c.ProjectRelinkResult{Status: "relinked", Project: synced, Others: others}, nil
}

// fits refuses a folder at root for a Project with folders, one of which it can replace,
// if the Project has it already or one inside the other.
func fits(folders []c.ProjectHostBinding, replaces, root string) error {
	for _, folder := range folders {
		if folder.Host.Kind != "local" || folder.ID == replaces {
			continue
		}
		if folder.RootPath == root {
			return &c.RuntimeError{Code: "PROJECT_FOLDER_ADDED", Message: root + " is already in this Project.", Details: map[string]any{"path": root}}
		}
		if err := apart(folder.RootPath, root); err != nil {
			return err
		}
	}
	return nil
}

// unsavedFiles tells whether a Project holds file changes not saved to disk.
func (s *ProjectRelink) unsavedFiles(project string) (bool, error) {
	worktrees, err := s.projects.storage.projectWorktrees(project)
	if err != nil {
		return false, err
	}
	drafts, err := s.removal.sessions.ListDirtyDrafts()
	return slices.ContainsFunc(drafts, func(draft c.FileDraftRef) bool {
		return slices.ContainsFunc(worktrees, func(worktree c.Worktree) bool { return worktree.ID == draft.WorktreeID })
	}), err
}

// folderGone tells whether no folder is at path. One that can't be read is there.
func folderGone(path string) bool {
	info, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir()
}

// newRoot is where a Project's folder would be after the person chose path: of
// a repository, its main checkout.
func (s *ProjectRelink) newRoot(ctx context.Context, folder c.ProjectHostBinding, path string) (string, error) {
	root, err := s.projects.directory(path)
	if err != nil {
		return "", err
	}
	if records := s.projects.inspect(ctx, root); len(records) > 0 {
		if root, err = s.projects.directory(records[0].path); err != nil {
			return "", err
		}
	} else if folder.VCS == "git" {
		return "", sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
	}
	return root, s.projects.outsideWorkRoot(root)
}

// knowsRepository tells whether the repository at root has a commit that one of
// the folder's Worktrees was last seen at. A folder that was never seen at a
// commit fits any repository.
func (p *ProjectAdder) knowsRepository(ctx context.Context, folder c.ProjectHostBinding, root string) (bool, error) {
	worktrees, err := p.storage.projectWorktrees(folder.ProjectID)
	if err != nil {
		return false, err
	}
	heads := folderHeads(folder, worktrees)
	known, err := p.hasCommit(ctx, root, heads)
	return known || len(heads) == 0, err
}

// hasCommit tells whether the repository at root has one of the commits.
func (p *ProjectAdder) hasCommit(ctx context.Context, root string, commits []string) (bool, error) {
	for _, commit := range commits {
		if _, err := projectGit(ctx, 64*1024, false, "-C", root, "cat-file", "-e", commit+"^{commit}"); err == nil {
			return true, nil
		}
	}
	return false, ctx.Err()
}

// settle makes sure that nothing works in a folder of a Project, or in any of
// them, and ends what only waits there: idle Terminals, watched files and the
// processes idle Chats keep. It returns the folder's Worktrees and their IDs.
func (s *ProjectRelink) settle(ctx context.Context, project, folder string) (worktrees []c.Worktree, ids []string, err error) {
	if worktrees, err = s.projects.storage.projectWorktrees(project); err != nil {
		return nil, nil, err
	}
	if folder != "" {
		worktrees = slices.DeleteFunc(worktrees, func(worktree c.Worktree) bool { return worktree.BindingID == nil || *worktree.BindingID != folder })
	}
	for _, worktree := range worktrees {
		ids = append(ids, worktree.ID)
	}
	busy := sshPromptError("PROJECT_RELINK_BUSY", "Something still runs in this Project. Stop it first.")
	if resources := s.removal.resources; resources != nil {
		running, err := resources.running(ctx, ids)
		if err != nil {
			return nil, nil, err
		}
		if len(running) > 0 {
			return nil, nil, busy
		}
		if err := resources.stop(ctx, ids, nil); err != nil {
			return nil, nil, err
		}
	}
	blockers, err := s.removal.owners.Blockers(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	if len(blockers) > 0 {
		return nil, nil, busy
	}
	return worktrees, ids, s.removal.owners.CloseWorktreeFiles(ctx, ids)
}

// repairWorktrees points the repository at root and its other checkouts at each
// other again. The checkouts that moved too are named, as Git can't know where
// they are. What can't be repaired shows as unavailable until it is.
func (p *ProjectAdder) repairWorktrees(ctx context.Context, root string, moved []string) {
	if output, err := worktreeGit(ctx, root, append([]string{"worktree", "repair"}, moved...)...); err != nil {
		log.Printf("Repairing the Worktrees of %s: %v\n%s", root, err, output)
	}
}

// changedPath is what moved when a folder went from old to next: a folder that
// holds it, if both paths end the same.
func changedPath(old, next string) (string, string) {
	for filepath.Base(old) == filepath.Base(next) && filepath.Dir(old) != old && filepath.Dir(next) != next {
		old, next = filepath.Dir(old), filepath.Dir(next)
	}
	return old, next
}

// movedAlong finds the other folders of Projects that moved together with one that went
// from old to next, as with the folder that held them.
func (s *ProjectRelink) movedAlong(ctx context.Context, old, next string) ([]c.ProjectRelinkCandidate, error) {
	old, next = changedPath(old, next)
	missing, err := s.projects.missingFolders()
	if err != nil {
		return nil, err
	}
	var found []c.ProjectRelinkCandidate
	for _, folder := range missing {
		path := movedPath(folder.RootPath, old, next)
		if path == folder.RootPath || folderGone(path) {
			continue
		}
		root, err := s.newRoot(ctx, folder.ProjectHostBinding, path)
		if err != nil || root != path {
			continue
		}
		if known, err := s.projects.knowsRepository(ctx, folder.ProjectHostBinding, root); folder.VCS == "git" && (err != nil || !known) {
			continue
		}
		if folders, err := s.projects.storage.ListProjectHostBindings(folder.ProjectID); err != nil || fits(folders, folder.ID, root) != nil {
			continue
		}
		found = append(found, folder.movedTo(root))
	}
	return found, ctx.Err()
}

// missingFolder is a folder of a Project that is not where it was.
type missingFolder struct {
	c.ProjectHostBinding
	project string
	// heads are the commits its Worktrees were last seen at.
	heads []string
}

func (f missingFolder) movedTo(root string) c.ProjectRelinkCandidate {
	return c.ProjectRelinkCandidate{ProjectID: f.ProjectID, BindingID: f.ID, Name: f.project, OldPath: f.RootPath, Path: root}
}

// missingFolders are the local folders gone of the Projects in the Sidebar.
func (p *ProjectAdder) missingFolders() ([]missingFolder, error) {
	projects, err := p.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	var missing []missingFolder
	for _, value := range projects {
		if value.Project.ID == c.StandaloneProjectID || value.HostBindings == nil {
			continue
		}
		for _, binding := range *value.HostBindings {
			if binding.Host.Kind == "local" && folderGone(binding.RootPath) {
				missing = append(missing, missingFolder{ProjectHostBinding: binding, project: value.Project.Name, heads: folderHeads(binding, value.Worktrees)})
			}
		}
	}
	return missing, nil
}

// movedHere is the Project folder that the repository at root was before it
// moved, by the commits both have, or nil. One that had the same name comes
// first, as clones of one repository share their commits.
func (p *ProjectAdder) movedHere(ctx context.Context, root string) (*c.ProjectRelinkCandidate, error) {
	missing, err := p.missingFolders()
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(missing, func(a, b missingFolder) int {
		same := func(folder missingFolder) int {
			if strings.EqualFold(filepath.Base(folder.RootPath), filepath.Base(root)) {
				return 0
			}
			return 1
		}
		return same(a) - same(b)
	})
	for _, folder := range missing {
		if folder.VCS != "git" || len(folder.heads) == 0 {
			continue
		}
		if known, err := p.hasCommit(ctx, root, folder.heads); err != nil {
			return nil, err
		} else if known {
			moved := folder.movedTo(root)
			return &moved, nil
		}
	}
	return nil, nil
}

// projectWorktrees lists every Worktree a Project has or had.
func (s *SQLiteStorage) projectWorktrees(project string) ([]c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listProjectWorktreesLocked(project)
}

// folderHeads lists the commits that a folder's Worktrees were last seen at. Git
// names a repository's missing first commit with zeros.
func folderHeads(folder c.ProjectHostBinding, worktrees []c.Worktree) []string {
	var heads []string
	for _, worktree := range worktrees {
		if worktree.BindingID != nil && *worktree.BindingID == folder.ID && worktree.Head != nil && strings.Trim(*worktree.Head, "0") != "" {
			heads = append(heads, *worktree.Head)
		}
	}
	return heads
}
