package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Worktree that Hearth makes has a folder, in which every folder of its Project has an
// entry: the repository that its Chats start in has a checkout, each other folder a link to
// the user's own. A repository gets a checkout in the place of its link once something is
// to change there, so paths into it stay the same. A folder that is no repository can't be
// kept apart and stays a link.

// worktreeEntry is what a Worktree's folder has for one folder of its Project.
type worktreeEntry struct {
	folder c.ProjectHostBinding
	// checkout is nil while the entry is a link, or if there is none yet.
	checkout *c.Worktree
	// path is the checkout or the link. It is empty if there is neither.
	path string
	// lost is a checkout that something other than Hearth deleted.
	lost *c.Worktree
}

// original tells whether the entry leads to a repository of the user's own.
func (e worktreeEntry) original() bool { return e.checkout == nil && e.folder.VCS == "git" }

// WorktreeCheckouts lists the checkouts in a Worktree's folder, its own first. Of a
// Worktree without a folder, that is the only one.
func (s *SQLiteStorage) WorktreeCheckouts(id string) ([]c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT id FROM worktrees WHERE id=?1 OR owner_worktree_id=?1 AND availability NOT IN ('removed','detached') ORDER BY id<>?1, path`, id)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	checkouts := make([]c.Worktree, 0, len(ids))
	for _, id := range ids {
		checkout, err := s.getWorktreeLocked(id)
		if err != nil {
			return nil, err
		}
		checkouts = append(checkouts, *checkout)
	}
	return checkouts, nil
}

// repositoryIn is where Chats of a Worktree see a repository of its Project: its checkout
// there, or else the user's own.
func (s *SQLiteStorage) repositoryIn(worktree c.Worktree, folder string) (string, error) {
	checkouts, err := s.WorktreeCheckouts(worktree.ID)
	if err != nil {
		return "", err
	}
	for _, checkout := range checkouts {
		if checkout.BindingID != nil && *checkout.BindingID == folder && checkout.Availability == "available" {
			return checkout.Path, nil
		}
	}
	binding, err := s.GetProjectHostBinding(folder)
	if err == nil && binding == nil {
		err = sshPromptError("PROJECT_FOLDER_NOT_FOUND", "The Project no longer has this folder.")
	}
	if err != nil {
		return "", err
	}
	return binding.RootPath, nil
}

// folderLinks reads the links in a Worktree's folder: the path of each by its target.
func folderLinks(folder string) (map[string]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if entry.IsDir() {
			continue // Neither a symbolic link nor a junction reads as a directory.
		}
		if target, ok := accountLinkTarget(path); ok {
			links[accountPathKey(target)] = path
		}
	}
	return links, nil
}

// worktreeEntries reads the folder of a Worktree that has one, in the order of the
// Project's folders. Folders that are gone are left out.
func (s *SQLiteStorage) worktreeEntries(worktree c.Worktree) ([]worktreeEntry, error) {
	folders, err := s.ListProjectHostBindings(worktree.ProjectID)
	if err != nil {
		return nil, err
	}
	checkouts, err := s.WorktreeCheckouts(worktree.ID)
	if err != nil {
		return nil, err
	}
	links, err := folderLinks(filepath.Dir(worktree.Path))
	if err != nil {
		return nil, err
	}
	var entries []worktreeEntry
	for _, folder := range folders {
		if folder.Host.Kind != "local" || folderGone(folder.RootPath) {
			continue
		}
		entry := worktreeEntry{folder: folder, path: links[accountPathKey(folder.RootPath)]}
		for i, checkout := range checkouts {
			if checkout.BindingID == nil || *checkout.BindingID != folder.ID {
				continue
			}
			if info, err := os.Lstat(checkout.Path); err == nil && info.IsDir() {
				entry.checkout, entry.path = &checkouts[i], checkout.Path
			} else {
				entry.lost = &checkouts[i]
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// recordCheckout stores a checkout that was just made at path under its name, as one of
// the Worktree owner, or as a Worktree with a folder if owner is empty.
func (p *ProjectAdder) recordCheckout(ctx context.Context, project c.Project, folder *c.ProjectHostBinding, path, owner, name string) (*c.Worktree, error) {
	path = canonicalProjectPath(path)
	if err := p.storage.RetireLocalWorktree(path); err != nil {
		return nil, err
	}
	if err := p.syncFolder(ctx, project, folder); err != nil {
		return nil, err
	}
	return p.storage.ownCheckout(folder.ID, path, owner, name)
}

// ownCheckout gives the checkout of a folder at path its Worktree and name; see
// recordCheckout.
func (s *SQLiteStorage) ownCheckout(folder, path, owner, name string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `UPDATE worktrees SET owner_worktree_id=coalesce(nullif(?,''),id), display_name=?
		WHERE binding_id=? AND path=? AND availability='available' RETURNING id`, owner, name, folder, path).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("Git created the checkout but Hearth could not find it: %w", err)
	}
	return s.getWorktreeLocked(id)
}

// linkFolders gives every folder of the Project that has no entry in the Worktree's folder
// a link there. That is so in a new one, after the Project got a folder, after a folder
// moved, and where something other than Hearth deleted a checkout.
func (p *ProjectAdder) linkFolders(ctx context.Context, worktree c.Worktree) error {
	if !worktree.Shared() || folderGone(worktree.Path) {
		return nil
	}
	_, err := p.layouts.Run(worktree.ID, func() (any, error) {
		entries, err := p.storage.worktreeEntries(worktree)
		if err != nil {
			return nil, err
		}
		folder := filepath.Dir(worktree.Path)
		if err := p.dropStaleLinks(folder, worktree.ProjectID); err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.path != "" {
				continue
			}
			name := filepath.Base(entry.folder.RootPath)
			if entry.lost != nil {
				// Git would take the link for the checkout that it still knows there.
				if _, err := os.Lstat(entry.lost.Path); errors.Is(err, os.ErrNotExist) {
					_, _ = worktreeGit(ctx, entry.folder.RootPath, "worktree", "remove", "--force", "--force", "--", entry.lost.Path)
				}
				name = filepath.Base(entry.lost.Path)
			}
			path, err := freeEntry(folder, name)
			if err != nil {
				return nil, err
			}
			if err := createAccountLink(entry.folder.RootPath, path); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}

// dropStaleLinks removes the links whose folder is gone, or in other Projects only. Any
// other link that is not Hearth's stays.
func (p *ProjectAdder) dropStaleLinks(folder, project string) error {
	links, err := folderLinks(folder)
	if err != nil {
		return err
	}
	for target, path := range links {
		if !folderGone(target) {
			projects, err := p.storage.projectsAt(target)
			if err != nil {
				return err
			}
			if len(projects) == 0 || slices.Contains(projects, project) {
				continue
			}
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// freeEntry is a path in a Worktree's folder that nothing has, with a number behind the
// name if two folders of the Project are called the same.
func freeEntry(folder, name string) (string, error) {
	for i := 1; i < 10000; i++ {
		path := filepath.Join(folder, name)
		if i > 1 {
			path = fmt.Sprintf("%s-%d", path, i)
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", sshPromptError("WORKTREE_PATH_UNAVAILABLE", "A Worktree directory could not be allocated.")
}

// isolateFolder gives a repository of the Project a checkout in the Worktree, on a branch
// called like the Worktree's own and starting at base, or at the repository's default if
// that is empty. created is false if it has one. It runs inside the Project's queue.
func (p *ProjectAdder) isolateFolder(ctx context.Context, worktree, folder, base string) (checkout *c.Worktree, created bool, err error) {
	owner, err := p.storage.GetWorktree(worktree)
	if err != nil {
		return nil, false, err
	}
	if owner == nil || owner.Availability != "available" {
		return nil, false, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	if !owner.Shared() {
		return nil, false, sshPromptError("WORKTREE_FOLDER_UNSUPPORTED", "This Worktree has no place for other repositories. Create a new one.")
	}
	project, repository, err := p.localRepository(owner.ProjectID, folder)
	if err != nil {
		return nil, false, err
	}
	_, err = p.layouts.Run(owner.ID, func() (any, error) {
		entries, err := p.storage.worktreeEntries(*owner)
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(entries, func(entry worktreeEntry) bool { return entry.folder.ID == repository.ID })
		if at < 0 {
			return nil, sshPromptError("PROJECT_PATH_UNAVAILABLE", "The selected Project directory cannot be accessed.")
		}
		if checkout = entries[at].checkout; checkout != nil {
			return nil, nil
		}
		path := entries[at].path
		if path == "" {
			if path, err = freeEntry(filepath.Dir(owner.Path), filepath.Base(repository.RootPath)); err != nil {
				return nil, err
			}
		}
		// Once begun, it is finished whatever becomes of the request.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if err := p.replaceLink(ctx, *owner, repository.RootPath, path, base); err != nil {
			return nil, err
		}
		created = true
		name := filepath.Base(filepath.Dir(owner.Path))
		if owner.DisplayName != nil && *owner.DisplayName != nil {
			name = **owner.DisplayName
		}
		checkout, err = p.recordCheckout(ctx, *project, repository, path, owner.ID, name)
		return nil, err
	})
	return checkout, created, err
}

// replaceLink puts a new checkout of the repository at root in the place of the link at
// path, which may be missing. The checkout is made beside it first, as Git needs a while
// and an agent can read through the link meanwhile.
func (p *ProjectAdder) replaceLink(ctx context.Context, owner c.Worktree, root, path, base string) error {
	if base == "" {
		base = defaultWorktreeBase(ctx, root)
	}
	if _, err := worktreeGit(ctx, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}"); base == "" || err != nil {
		return &c.RuntimeError{Code: "WORKTREE_FOLDER_EMPTY", Message: filepath.Base(root) + " has no commit yet to start from.", Details: map[string]any{"path": root}}
	}
	branch := filepath.Base(filepath.Dir(owner.Path))
	if out, err := worktreeGit(ctx, owner.Path, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		branch = strings.TrimSpace(out)
	}
	for i, name := 2, branch; worktreeRefExists(ctx, root, "refs/heads/"+branch); i++ {
		branch = fmt.Sprintf("%s-%d", name, i)
	}
	beside, err := os.MkdirTemp(filepath.Dir(path), ".new-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(beside) }()
	made := filepath.Join(beside, filepath.Base(path))
	if err := addWorktreeCheckout(ctx, root, made, branch, base, false, false); err != nil {
		return err
	}
	link, linked := accountLinkTarget(path)
	if linked {
		err = os.Remove(path)
	}
	if err == nil {
		if err = os.Rename(made, path); err == nil {
			p.repairWorktrees(ctx, root, []string{path})
			return nil
		}
		if linked {
			err = errors.Join(err, createAccountLink(link, path))
		}
	}
	_, _ = worktreeGit(ctx, root, "worktree", "remove", "--force", "--force", "--", made)
	_, _ = worktreeGit(ctx, root, "branch", "-D", "--", branch)
	return err
}

// removeWorktreeFolder deletes what is left of a Worktree's folder once its checkouts are
// gone: the links, and the folder itself unless something else is in it.
func removeWorktreeFolder(folder string) {
	links, err := folderLinks(folder)
	if err != nil {
		return
	}
	for _, link := range links {
		_ = os.Remove(link)
	}
	_ = os.Remove(folder)
}
