package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// localFolderAt is the binding of the folder at path on this computer, of a
// removed Project too, or nil.
func (s *SQLiteStorage) localFolderAt(path string) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT id FROM project_host_bindings WHERE host_key='local' AND root_path=?`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getProjectHostBindingLocked(id)
}

// newFolder is a folder about to join a Project.
type newFolder struct {
	binding   c.ProjectHostBinding
	worktrees []c.Worktree
}

// addProjectFolders merges other Projects into project, which is new or stored,
// and gives it more folders. Either all of it happens or nothing.
func (s *SQLiteStorage) addProjectFolders(project c.Project, merged []string, added []newFolder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	return s.transaction(func() error {
		current, err := s.getProjectLocked(project.ID)
		if err != nil {
			return err
		}
		if current == nil {
			icon, err := json.Marshal(project.IconPreference)
			if err != nil {
				return err
			}
			if _, err := s.conn.ExecContext(ctx, `INSERT INTO projects(id,name,root_path,vcs,icon_preference_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
				project.ID, project.Name, project.RootPath, "none", string(icon), project.CreatedAt, project.UpdatedAt); err != nil {
				return err
			}
		}
		if err := s.nameScriptFoldersLocked(ctx, project.ID); err != nil {
			return err
		}
		for _, id := range merged {
			if err := s.mergeProjectLocked(ctx, id, project.ID); err != nil {
				return err
			}
		}
		for _, folder := range added {
			if _, err := s.saveProjectHostBindingLocked(folder.binding); err != nil {
				return err
			}
			if _, err := s.conn.ExecContext(ctx, `UPDATE project_host_bindings SET position=(SELECT MAX(position)+1 FROM project_host_bindings WHERE project_id=?1) WHERE id=?2`, project.ID, folder.binding.ID); err != nil {
				return err
			}
			if err := s.syncLocalWorktreesLocked(&folder.binding, folder.worktrees); err != nil {
				return err
			}
		}
		return s.settleFirstFolderLocked(ctx, project.ID)
	})
}

// nameScriptFoldersLocked gives the commands that ran in any folder the only
// one the Project has, before it gets more.
func (s *SQLiteStorage) nameScriptFoldersLocked(ctx context.Context, project string) error {
	_, err := s.conn.ExecContext(ctx, `UPDATE project_scripts SET binding_id=(SELECT id FROM project_host_bindings WHERE project_id=?1 AND host_key='local' ORDER BY position, rowid LIMIT 1)
		WHERE project_id=?1 AND binding_id IS NULL`, project)
	return err
}

// mergeProjectLocked moves the folders of one Project behind those of another,
// with their Worktrees, Chats and commands, under the identities they have.
// What was set for the merged Project alone, such as its default accounts, goes
// with it.
func (s *SQLiteStorage) mergeProjectLocked(ctx context.Context, from, to string) error {
	if err := s.nameScriptFoldersLocked(ctx, from); err != nil {
		return err
	}
	if err := s.moveFoldersLocked(ctx, `SELECT id FROM project_host_bindings WHERE project_id=?1`, from, to); err != nil {
		return err
	}
	// Chats and commands that name no folder left behind, such as those of a
	// Worktree long gone, come too.
	for _, statement := range []string{
		`UPDATE chats SET project_id=?2 WHERE project_id=?1`,
		`UPDATE project_scripts SET project_id=?2 WHERE project_id=?1`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement, from, to); err != nil {
			return err
		}
	}
	_, err := s.conn.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, from)
	return err
}

// moveFoldersLocked gives the folders that selected finds, by a query of its
// first parameter, to the Project to, behind the ones that it has.
func (s *SQLiteStorage) moveFoldersLocked(ctx context.Context, selected, parameter, to string) error {
	for _, statement := range []string{
		`UPDATE chats SET project_id=?2 WHERE worktree_id IN (SELECT id FROM worktrees WHERE binding_id IN (` + selected + `))`,
		`UPDATE worktrees SET project_id=?2 WHERE binding_id IN (` + selected + `)`,
		`UPDATE project_scripts SET project_id=?2 WHERE binding_id IN (` + selected + `)`,
		// Last, as the folders may be found by the Project they belong to.
		`UPDATE project_host_bindings SET project_id=?2, snapshot_json=json_set(snapshot_json,'$.projectId',?2),
			position=position+1+(SELECT coalesce(MAX(position),-1) FROM project_host_bindings WHERE project_id=?2) WHERE id IN (` + selected + `)`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement, parameter, to); err != nil {
			return err
		}
	}
	// A checkout whose Worktree is in another Project now is a Worktree by itself.
	_, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET owner_worktree_id=NULL
		WHERE project_id<>(SELECT owner.project_id FROM worktrees owner WHERE owner.id=worktrees.owner_worktree_id)`)
	return err
}

// settleFirstFolderLocked numbers a Project's folders in their order, with a
// repository first if there is one, as only that can have Worktrees. Folders on SSH hosts
// follow those on this computer. The Project shows the path and version control of the
// first.
func (s *SQLiteStorage) settleFirstFolderLocked(ctx context.Context, project string) error {
	if _, err := s.conn.ExecContext(ctx, `UPDATE project_host_bindings SET position=ranked.place FROM (
		SELECT id, row_number() OVER (ORDER BY host_key<>'local', (SELECT vcs FROM (SELECT json_extract(first.snapshot_json,'$.vcs') AS vcs FROM project_host_bindings first
			WHERE first.project_id=?1 ORDER BY first.host_key<>'local', first.position, first.rowid LIMIT 1))='none' AND json_extract(snapshot_json,'$.vcs')='none', position, rowid)-1 AS place
		FROM project_host_bindings WHERE project_id=?1) ranked WHERE ranked.id=project_host_bindings.id`, project); err != nil {
		return err
	}
	_, err := s.conn.ExecContext(ctx, `UPDATE projects SET root_path=first.root_path, vcs=json_extract(first.snapshot_json,'$.vcs'), updated_at=?2
		FROM (SELECT root_path, snapshot_json FROM project_host_bindings WHERE project_id=?1 ORDER BY position, rowid LIMIT 1) first WHERE projects.id=?1`, project, chatNow())
	return err
}

// putFolderFirst makes new Chats of the folder's Project start there.
func (s *SQLiteStorage) putFolderFirst(folder c.ProjectHostBinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, `UPDATE project_host_bindings SET position=-1 WHERE id=?`, folder.ID); err != nil {
			return err
		}
		return s.settleFirstFolderLocked(ctx, folder.ProjectID)
	})
}

// folderUsed tells whether a folder has something of the person's that has to
// stay in the Sidebar without its Project: a Chat, a command or a Worktree.
func (s *SQLiteStorage) folderUsed(folder string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var used bool
	err := s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM project_scripts WHERE binding_id=?1)
		OR EXISTS(SELECT 1 FROM worktrees WHERE binding_id=?1 AND is_main_worktree=0 AND availability NOT IN ('removed','detached'))
		OR EXISTS(SELECT 1 FROM chats JOIN worktrees w ON w.id=chats.worktree_id WHERE w.binding_id=?1)
		OR EXISTS(SELECT 1 FROM chat_threads t JOIN worktrees w ON w.id=t.worktree_id WHERE w.binding_id=?1)`, folder).Scan(&used)
	return used, err
}

// takeFolderOut removes a folder from its Project, which has others. It becomes
// the Project alone, with its Chats and commands, or is forgotten if alone is nil.
func (s *SQLiteStorage) takeFolderOut(folder c.ProjectHostBinding, alone *c.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	return s.transaction(func() error {
		if alone != nil {
			icon, err := json.Marshal(alone.IconPreference)
			if err != nil {
				return err
			}
			if _, err := s.conn.ExecContext(ctx, `INSERT INTO projects(id,name,root_path,vcs,icon_preference_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
				alone.ID, alone.Name, folder.RootPath, folder.VCS, string(icon), alone.CreatedAt, alone.UpdatedAt); err != nil {
				return err
			}
			if err := s.moveFoldersLocked(ctx, `?1`, folder.ID, alone.ID); err != nil {
				return err
			}
			if err := s.settleFirstFolderLocked(ctx, alone.ID); err != nil {
				return err
			}
		} else {
			for _, statement := range []string{`DELETE FROM worktrees WHERE binding_id=?`, `DELETE FROM project_host_bindings WHERE id=?`} {
				if _, err := s.conn.ExecContext(ctx, statement, folder.ID); err != nil {
					return err
				}
			}
		}
		return s.settleFirstFolderLocked(ctx, folder.ProjectID)
	})
}
