package runtime

import (
	"context"
	"os"
	"path/filepath"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// folderClone is a clone that the person asked for while putting a Project together. It
// can be taken back until a Project has it.
type folderClone struct {
	path string
	// existed tells that there was an empty folder at path before.
	existed bool
	stop    context.CancelFunc
	ended   chan struct{}
}

// CloneFolder clones a repository without making it a Project. It runs until it ends or
// DiscardFolder stops it, and leaves nothing behind unless it succeeds.
func (p *ProjectAdder) CloneFolder(ctx context.Context, input c.ProjectFolderCloneInput, progress func(string, int)) (*c.ProjectFolder, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	clone := &folderClone{stop: stop, ended: make(chan struct{})}
	defer close(clone.ended)
	if err := p.beginFolderClone(input, clone); err != nil {
		return nil, err
	}
	err := gitClone(ctx, input.RemoteURL, clone.path, progress)
	if err == nil {
		err = ctx.Err() // Stopped as Git ended.
	}
	if err != nil {
		p.forgetFolderClone(input.OperationID)
		_ = clearFolder(clone.path, clone.existed) // The clone's own error tells more.
		return nil, err
	}
	return &c.ProjectFolder{Path: clone.path, VCS: "git"}, nil
}

// beginFolderClone reserves the folder of a clone, as two into the same one would delete
// each other's files.
func (p *ProjectAdder) beginFolderClone(input c.ProjectFolderCloneInput, clone *folderClone) (err error) {
	p.clonesMu.Lock()
	defer p.clonesMu.Unlock()
	clone.path, clone.existed, err = p.cloneDestination(c.ProjectCloneInput{OperationID: input.OperationID, RemoteURL: input.RemoteURL, ParentPath: input.ParentPath})
	if err != nil {
		return err
	}
	for _, other := range p.clones {
		if other.path == clone.path {
			return sshPromptError("PROJECT_CLONE_DESTINATION_NOT_EMPTY", "The clone destination must be an empty directory.")
		}
	}
	if p.clones == nil {
		p.clones = map[string]*folderClone{}
	}
	p.clones[input.OperationID] = clone
	return nil
}

func (p *ProjectAdder) forgetFolderClone(operation string) *folderClone {
	p.clonesMu.Lock()
	defer p.clonesMu.Unlock()
	clone := p.clones[operation]
	delete(p.clones, operation)
	return clone
}

// DiscardFolder stops a clone and deletes what it made, unless a Project has it by now.
func (p *ProjectAdder) DiscardFolder(operation string) error {
	p.clonesMu.Lock()
	clone := p.clones[operation]
	p.clonesMu.Unlock()
	if clone == nil {
		return nil
	}
	clone.stop()
	<-clone.ended
	if p.forgetFolderClone(operation) == nil {
		return nil // It failed or was stopped, and cleaned up by itself.
	}
	if projects, err := p.storage.projectsAt(clone.path); err != nil || len(projects) > 0 {
		return err
	}
	return clearFolder(clone.path, clone.existed)
}

// clearFolder deletes a folder that Hearth made, or only what is in it if it was there
// and empty before.
func clearFolder(path string, existed bool) error {
	if !existed {
		return os.RemoveAll(path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
