package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// ProjectFolders changes which folders on this computer a Project has.
type ProjectFolders struct {
	projects *ProjectAdder
	removal  *ProjectRemoval
}

func NewProjectFolders(projects *ProjectAdder, removal *ProjectRemoval) *ProjectFolders {
	if projects == nil || removal == nil {
		panic("project folders require Projects and their live owners")
	}
	return &ProjectFolders{projects: projects, removal: removal}
}

// projectFoldersKey orders the changes of Projects' folders. Only these hold
// several Projects at a time, so none can wait for another that waits for it.
const projectFoldersKey = "project-folders"

// errFoldersOverSSH refuses to combine an SSH host with several folders.
var errFoldersOverSSH = sshPromptError("PROJECT_FOLDERS_SSH", "A Project on an SSH host can have only one folder.")

func (s *ProjectFolders) Handle(ctx context.Context, request c.Request) (any, error) {
	switch request.Method {
	case "project.folders.inspect", "project.folders.add":
		input, err := c.ParseProjectFoldersInput(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "project.folders.inspect" {
			return s.inspect(ctx, *input)
		}
		return s.removal.queue.Run(projectFoldersKey, func() (any, error) { return s.add(ctx, *input) })
	case "project.folder.remove", "project.folder.first":
		input, err := c.ParseProjectFolderInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.removal.queue.Run(projectFoldersKey, func() (any, error) {
			return s.removal.queue.Run(input.ProjectID, func() (any, error) {
				folder, err := s.folder(*input)
				if err != nil {
					return nil, err
				}
				if request.Method == "project.folder.first" {
					err = s.putFirst(*folder)
				} else {
					err = s.remove(ctx, *folder)
				}
				if err != nil {
					return nil, err
				}
				return s.projects.storage.ListProjects()
			})
		})
	}
	return nil, errors.New("unsupported Project folder method")
}

// HandleClone clones a repository, into a new Project or as a folder of one there is.
func (s *ProjectFolders) HandleClone(ctx context.Context, request c.Request, publish func(c.RuntimeEvent)) (any, error) {
	input, err := c.ParseProjectCloneInput(request.Params)
	if err != nil {
		return nil, err
	}
	if input.ProjectID == "" {
		return s.projects.HandleLocalProjectMutation(ctx, request, publish)
	}
	progress := cloneProgress(input.OperationID, publish)
	// A clone can take long, so what add would refuse is refused before it.
	path, err := s.projects.fetch(ctx, *input, func(path string) error {
		_, folders, err := s.projects.localFolders(input.ProjectID)
		if err != nil {
			return err
		}
		bindings, err := s.projects.storage.ListProjectHostBindings(input.ProjectID)
		if err != nil {
			return err
		}
		if len(bindings) > len(folders) {
			return errFoldersOverSSH
		}
		for _, folder := range folders {
			if err := apart(folder.RootPath, path); err != nil {
				return err
			}
		}
		// A Project whose folder is gone still has its Chats.
		if occupant, err := s.projects.storage.projectOccupantAt(path, ""); err != nil {
			return err
		} else if occupant != nil && occupant.used {
			return occupant.refusal()
		}
		return nil
	}, progress)
	if err != nil {
		return nil, err
	}
	result, err := s.removal.queue.Run(projectFoldersKey, func() (any, error) {
		return s.add(ctx, c.ProjectFoldersInput{ProjectID: input.ProjectID, Paths: []string{path}})
	})
	if err != nil {
		return nil, err
	}
	saved := result.(*c.ProjectFoldersResult)
	if saved.Project == nil {
		return nil, (&projectOccupant{name: saved.Merge[0].Name}).refusal()
	}
	progress("finalizing", 100)
	return saved.Project, nil
}

// folder finds a local folder of a Project that has others too.
func (s *ProjectFolders) folder(input c.ProjectFolderInput) (*c.ProjectHostBinding, error) {
	_, folders, err := s.projects.localFolders(input.ProjectID)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(folders, func(folder c.ProjectHostBinding) bool { return folder.ID == input.BindingID })
	if at < 0 {
		return nil, sshPromptError("PROJECT_FOLDER_NOT_FOUND", "The Project no longer has this folder.")
	}
	if len(folders) == 1 {
		return nil, sshPromptError("PROJECT_FOLDER_LAST", "This is the only folder of the Project.")
	}
	return &folders[at], nil
}

// find resolves the folders at paths, each once. Those inside one another can't
// be in one Project, as one file would then belong to two of its folders.
func (s *ProjectFolders) find(ctx context.Context, paths []string) ([]localFolder, error) {
	var found []localFolder
	for _, path := range paths {
		root, err := s.projects.directory(path)
		if err != nil {
			return nil, &c.RuntimeError{Code: "PROJECT_PATH_UNAVAILABLE", Message: "The folder can't be opened.", Details: map[string]any{"path": path}}
		}
		folder := localFolder{root: root, vcs: "none", records: s.projects.inspect(ctx, root)}
		if len(folder.records) > 0 {
			folder.vcs = "git"
			if folder.root, err = s.projects.directory(folder.records[0].path); err != nil {
				return nil, err
			}
		}
		if err := s.projects.outsideWorkRoot(folder.root); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(found, func(other localFolder) bool { return other.root == folder.root }) {
			continue
		}
		for _, other := range found {
			if err := apart(other.root, folder.root); err != nil {
				return nil, err
			}
		}
		found = append(found, folder)
	}
	return found, ctx.Err()
}

// apart refuses two folders one of which holds the other.
func apart(a, b string) error {
	if pathContains(b, a) {
		a, b = b, a
	}
	if !pathContains(a, b) {
		return nil
	}
	return &c.RuntimeError{Code: "PROJECT_FOLDER_NESTED", Message: b + " is inside " + a + ".", Details: map[string]any{"path": b, "folder": a}}
}

// inspect tells what a new Project of the folders would be.
func (s *ProjectFolders) inspect(ctx context.Context, input c.ProjectFoldersInput) (*c.ProjectFoldersInspection, error) {
	folders, err := s.find(ctx, input.Paths)
	if err != nil {
		return nil, err
	}
	result := &c.ProjectFoldersInspection{Name: s.name(folders)}
	for _, folder := range folders {
		result.Folders = append(result.Folders, c.ProjectFolder{Path: folder.root, VCS: folder.vcs})
	}
	return result, nil
}

// name is what a new Project of the folders is called: as the folder that holds
// them all, unless that is a general one, or else as the first repository.
func (s *ProjectFolders) name(folders []localFolder) string {
	common := filepath.Dir(folders[0].root)
	for _, folder := range folders[1:] {
		for !pathContains(common, folder.root) && filepath.Dir(common) != common {
			common = filepath.Dir(common)
		}
	}
	if len(folders) > 1 && filepath.Dir(common) != common && !pathContains(common, canonicalProjectPath(s.projects.home)) {
		return filepath.Base(common)
	}
	if at := slices.IndexFunc(folders, func(folder localFolder) bool { return folder.vcs == "git" }); at > 0 {
		return filepath.Base(folders[at].root)
	}
	return filepath.Base(folders[0].root)
}

// add gives the folders to one Project. A folder that is another Project brings
// that Project in; if it has something in it, the person is asked first.
func (s *ProjectFolders) add(ctx context.Context, input c.ProjectFoldersInput) (*c.ProjectFoldersResult, error) {
	folders, err := s.find(ctx, input.Paths)
	if err != nil {
		return nil, err
	}
	storage := s.projects.storage
	var project c.Project
	// present are the folders that the Project has or gets from another one.
	var own, present []c.ProjectHostBinding
	if input.ProjectID == "" {
		name := input.Name
		if name == "" {
			name = s.name(folders)
		}
		project = newProject(name)
		project.RootPath = folders[0].root
	} else {
		stored, _, err := s.projects.localFolders(input.ProjectID)
		if err != nil {
			return nil, err
		}
		if stored.ID == c.StandaloneProjectID {
			return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
		}
		project = *stored
		if own, err = storage.ListProjectHostBindings(project.ID); err != nil {
			return nil, err
		}
		present = own
	}
	// Each other Project comes with all its folders, some of which can be among
	// the ones named.
	var merged []string
	var ask []c.ProjectReference
	var added []localFolder
	for _, folder := range folders {
		here := func(binding c.ProjectHostBinding) bool {
			return binding.Host.Kind == "local" && binding.RootPath == folder.root
		}
		if slices.ContainsFunc(own, here) {
			return nil, &c.RuntimeError{Code: "PROJECT_FOLDER_ADDED", Message: folder.root + " is already in this Project.", Details: map[string]any{"path": folder.root}}
		}
		if slices.ContainsFunc(present, here) {
			continue
		}
		occupant, err := storage.projectOccupantAt(folder.root, "")
		if err != nil {
			return nil, err
		}
		if occupant == nil {
			added = append(added, folder)
			continue
		}
		if occupant.used && !slices.Contains(input.Merge, occupant.id) {
			ask = append(ask, c.ProjectReference{ID: occupant.id, Name: occupant.name})
		}
		merged = append(merged, occupant.id)
		theirs, err := storage.ListProjectHostBindings(occupant.id)
		if err != nil {
			return nil, err
		}
		present = append(present, theirs...)
	}
	for _, folder := range added {
		for _, binding := range present {
			if binding.Host.Kind == "local" {
				if err := apart(binding.RootPath, folder.root); err != nil {
					return nil, err
				}
			}
		}
	}
	for i, binding := range present {
		for _, other := range present[:i] {
			if binding.Host.Kind == "local" && other.Host.Kind == "local" {
				if err := apart(other.RootPath, binding.RootPath); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(present)+len(added) > 1 && slices.ContainsFunc(present, func(binding c.ProjectHostBinding) bool { return binding.Host.Kind != "local" }) {
		return nil, errFoldersOverSSH
	}
	if len(ask) > 0 {
		return &c.ProjectFoldersResult{Status: "merge-required", Merge: ask}, nil
	}
	if err := s.save(project, merged, added); err != nil {
		return nil, err
	}
	if input.ProjectID == "" && s.projects.captureIcon != nil {
		_ = s.projects.captureIcon(ctx, project)
	}
	saved, err := s.projects.projectWithWorktrees(project.ID)
	if err != nil {
		return nil, err
	}
	return &c.ProjectFoldersResult{Status: "saved", Project: saved}, nil
}

// save stores what add decided, holding every Project it changes.
func (s *ProjectFolders) save(project c.Project, merged []string, added []localFolder) error {
	store := func() (any, error) {
		joining := make([]newFolder, 0, len(added))
		for _, folder := range added {
			worktrees, err := s.projects.checkouts(project.ID, folder)
			if err != nil {
				return nil, err
			}
			value := project
			value.RootPath, value.VCS, value.CreatedAt, value.UpdatedAt = folder.root, folder.vcs, chatNow(), chatNow()
			joining = append(joining, newFolder{binding: newLocalFolder("local:"+uuid.NewString(), value), worktrees: worktrees})
		}
		return nil, s.projects.storage.addProjectFolders(project, merged, joining)
	}
	for _, id := range append(slices.Clone(merged), project.ID) {
		next := store
		store = func() (any, error) { return s.removal.queue.Run(id, next) }
	}
	_, err := store()
	return err
}

// putFirst makes new Chats of a Project start in the folder. That has to be a
// repository if the Project has one.
func (s *ProjectFolders) putFirst(folder c.ProjectHostBinding) error {
	_, folders, err := s.projects.localFolders(folder.ProjectID)
	if err != nil {
		return err
	}
	if folder.VCS != "git" && slices.ContainsFunc(folders, func(other c.ProjectHostBinding) bool { return other.VCS == "git" }) {
		return sshPromptError("PROJECT_FOLDER_FIRST_GIT", "Choose a Git repository.")
	}
	return s.projects.storage.putFolderFirst(folder)
}

// remove takes a folder out of its Project. With Chats, commands or Worktrees of
// its own, or anything open in it, it is a Project by itself again.
func (s *ProjectFolders) remove(ctx context.Context, folder c.ProjectHostBinding) error {
	storage := s.projects.storage
	used, err := storage.folderUsed(folder.ID)
	if err != nil {
		return err
	}
	worktrees, err := storage.projectWorktrees(folder.ProjectID)
	if err != nil {
		return err
	}
	var ids []string
	for _, worktree := range worktrees {
		if worktree.BindingID != nil && *worktree.BindingID == folder.ID {
			ids = append(ids, worktree.ID)
		}
	}
	if !used {
		blockers, err := s.removal.owners.Blockers(ctx, ids)
		if err != nil {
			return err
		}
		drafts, err := s.removal.sessions.ListDirtyDrafts()
		if err != nil {
			return err
		}
		used = len(blockers) > 0 || slices.ContainsFunc(drafts, func(draft c.FileDraftRef) bool { return slices.Contains(ids, draft.WorktreeID) })
	}
	if used {
		alone := newProject(filepath.Base(folder.RootPath))
		return storage.takeFolderOut(folder, &alone)
	}
	if err := s.removal.owners.CloseWorktreeFiles(ctx, ids); err != nil {
		return err
	}
	if err := storage.takeFolderOut(folder, nil); err != nil {
		return err
	}
	s.removal.owners.ForgetNavigation(ids)
	return s.removal.sessions.ForgetWorktrees(ids, nil)
}
