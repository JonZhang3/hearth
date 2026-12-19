package runtime

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// standaloneRoot stands where a Project's directory does. It is no path, so it
// never takes a directory someone may add as a Project.
const standaloneRoot = "hearth:chats"

// EnsureStandaloneChats creates the hidden Project for Chats without one, and
// points its main Worktree at the person's current home directory. The desktop
// calls it at startup; an SSH host has no such Chats.
func (s *SQLiteStorage) EnsureStandaloneChats(home string) error {
	home = canonicalProjectPath(home)
	binding, err := s.GetLocalProjectBinding(c.StandaloneProjectID)
	if err != nil {
		return err
	}
	if binding == nil {
		now := chatNow()
		if err := s.SaveLocalProjectMetadata(c.Project{ID: c.StandaloneProjectID, Name: "Chats", RootPath: standaloneRoot, VCS: "none",
			IconPreference: c.ProjectIconPreference{Kind: "automatic"}, CreatedAt: now, UpdatedAt: now}, false); err != nil {
			return err
		}
		if binding, err = s.GetLocalProjectBinding(c.StandaloneProjectID); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		for _, statement := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE projects SET removed_at=NULL WHERE id=?`, []any{c.StandaloneProjectID}},
			{`INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES(?,?,?,?,1,'available')
				ON CONFLICT(id) DO UPDATE SET path=excluded.path,availability='available'`, []any{c.HomeWorktreeID, c.StandaloneProjectID, binding.ID, home}},
			// Nothing refers to a folder once its last Chat was deleted.
			{`DELETE FROM worktrees WHERE project_id=? AND id!=? AND availability='removed'
				AND NOT EXISTS (SELECT 1 FROM chats WHERE chats.worktree_id=worktrees.id)`, []any{c.StandaloneProjectID, c.HomeWorktreeID}},
		} {
			if _, err := s.conn.ExecContext(ctx, statement.sql, statement.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// refreshStandalone checks which Chats still have their folder. The folders
// are no repository, so nothing is discovered.
func (p *ProjectAdder) refreshStandalone() (*c.ProjectWithWorktrees, error) {
	project, err := p.storage.standaloneProject()
	if err != nil {
		return nil, err
	}
	for i := range project.Worktrees {
		worktree := &project.Worktrees[i]
		if worktree.Availability == "removed" || worktree.ID == c.HomeWorktreeID {
			continue
		}
		availability := "available"
		info, err := os.Stat(worktree.Path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			availability = "unavailable"
		}
		if availability == worktree.Availability {
			continue
		}
		if err := p.storage.setChatFolderAvailability(worktree.ID, availability); err != nil {
			return nil, err
		}
		worktree.Availability = availability
	}
	return project, nil
}

func (s *SQLiteStorage) standaloneProject() (*c.ProjectWithWorktrees, error) {
	projects, err := s.ListProjects()
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(projects, c.ProjectWithWorktrees.Standalone); i >= 0 {
		return &projects[i], nil
	}
	return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
}

func (s *SQLiteStorage) setChatFolderAvailability(id, availability string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability=? WHERE id=? AND project_id=? AND availability!='removed'`, availability, id, c.StandaloneProjectID)
	return err
}

// AttachChatFolders names the directory that holds the folders of Chats
// without a Project.
func (service *ChatService) AttachChatFolders(root string) { service.chatFolders = root }

// chatFolder is the folder being given to a Chat without a Project while its
// first message is accepted. It holds the view lock until it finishes.
type chatFolder struct {
	service    *ChatService
	worktree   c.Worktree
	left, page *c.ChatView
	claimed    bool
	kept       bool
}

// createChatFolder creates the folder of a Chat still in the home directory,
// or returns nil for any other Chat. It runs before the caller takes a lock:
// macOS can hold the first access to Documents until the person allows it, and
// other Chats must not wait for that. The caller must release the folder.
func (service *ChatService) createChatFolder(input c.ChatSendInput) (*chatFolder, error) {
	storage := service.storage
	storage.mu.Lock()
	thread, err := storage.chatThreadLocked(input.ThreadID)
	storage.mu.Unlock()
	if err != nil || thread.WorktreeID != c.HomeWorktreeID {
		return nil, err
	}
	binding, err := service.storage.GetLocalProjectBinding(c.StandaloneProjectID)
	if err != nil {
		return nil, err
	}
	if binding == nil || service.chatFolders == "" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
	}
	path, err := newChatFolder(service.chatFolders, time.Now(), input.Content, storage.worktreePathTaken)
	if err != nil {
		return nil, &c.RuntimeError{Code: "CHAT_FOLDER_UNAVAILABLE", Message: fmt.Sprintf("The folder for this Chat could not be created: %v", err)}
	}
	return &chatFolder{service: service, worktree: c.Worktree{ID: uuid.NewString(), ProjectID: c.StandaloneProjectID, BindingID: &binding.ID, Path: path, Availability: "available"}}, nil
}

// release removes a folder no Chat moved into.
func (folder *chatFolder) release() {
	if folder != nil && !folder.kept {
		folder.service.removeEmptyChatFolder(folder.worktree.Path)
	}
}

// open prepares the view the Chat takes into its folder and holds the view
// lock until finish. The caller holds service.mu. It returns nil when the Chat
// got a folder meanwhile.
func (folder *chatFolder) open(threadID string) (_ *chatFolder, err error) {
	if folder == nil {
		return nil, nil
	}
	service := folder.service
	service.storage.mu.Lock()
	thread, err := service.storage.chatThreadLocked(threadID)
	service.storage.mu.Unlock()
	if err != nil || thread.WorktreeID != c.HomeWorktreeID {
		return nil, err
	}
	sessions := service.sessions
	sessions.mu.Lock()
	defer func() {
		if err != nil {
			sessions.mu.Unlock()
		}
	}()
	if _, err = sessions.getWorktreeLocked(c.HomeWorktreeID); err != nil {
		return nil, err
	}
	// The new-chat page goes with the draft; an unsent Chat that is no longer
	// the draft takes its own view.
	draft, err := service.storage.DraftChat()
	if err != nil {
		return nil, err
	}
	stored, viewID := sessions.views[c.HomeWorktreeID], folder.worktree.ID
	if draft != thread.ID {
		if stored, err = sessions.viewForThreadLocked(c.HomeWorktreeID, thread.ID); err != nil {
			return nil, err
		}
	}
	if stored != nil {
		if draft != thread.ID {
			viewID = stored.ViewID
		}
		if folder.left, err = cloneSession(stored); err != nil {
			return nil, err
		}
		if folder.page, err = core.CreateChatView(folder.worktree.ID, viewID, folder.left.Sidebar.Width); err != nil {
			return nil, err
		}
		// It stays the same page, so its browsers keep their sign-ins.
		folder.page.Browser = folder.left.Browser
		if folder.page, err = sessions.carryViewLocked(folder.left, folder.page, true); err != nil {
			return nil, err
		}
	}
	return folder, nil
}

// claimLocked moves the Chat into its folder inside the transaction that
// accepts its first message, so a refused message leaves it where it was.
func (folder *chatFolder) claimLocked(thread *c.ChatThread) error {
	ctx, storage := context.Background(), folder.service.storage
	if thread.WorktreeID != c.HomeWorktreeID {
		return sshPromptError("CHAT_THREAD_CHANGED", "The Chat moved before it could be sent.")
	}
	w := folder.worktree
	if _, err := storage.conn.ExecContext(ctx, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES(?,?,?,?,0,'available')`, w.ID, w.ProjectID, *w.BindingID, w.Path); err != nil {
		return err
	}
	if err := storage.moveChatLocked(ctx, thread.ID, w.ID); err != nil {
		return err
	}
	thread.WorktreeID, folder.claimed = w.ID, true
	if folder.left == nil {
		return nil
	}
	if err := storage.deleteChatViewsLocked(ctx, []string{folder.left.ViewID}); err != nil {
		return err
	}
	return storage.writeChatViewLocked(ctx, folder.page, folder.page.UpdatedAt)
}

// finish publishes the moved view when the message was accepted into the
// folder.
func (folder *chatFolder) finish(accepted bool) error {
	if folder == nil {
		return nil
	}
	sessions := folder.service.sessions
	err := func() error {
		defer sessions.mu.Unlock()
		if !accepted || !folder.claimed {
			return nil
		}
		folder.kept = true
		if folder.left == nil {
			return nil
		}
		sessions.forgetViewsLocked([]string{folder.left.ViewID}, true)
		if _, err := sessions.getWorktreeLocked(folder.worktree.ID); err != nil {
			return err
		}
		if view := sessions.views[folder.page.ViewID]; view != nil {
			_, err := sessions.activateLocked(view)
			return err
		}
		return nil
	}()
	if folder.kept && folder.left != nil && folder.service.moveFileAccess != nil {
		folder.service.moveFileAccess(folder.left.WorktreeID, folder.page)
	}
	sessions.drainNotifications()
	return err
}

// releaseChatFolder retires the folder of a deleted Chat without a Project
// once no other Chat uses it. The files in it are the person's: only an empty
// folder goes away.
func (service *ChatService) releaseChatFolder(worktreeID string) error {
	if worktreeID == c.HomeWorktreeID {
		return nil
	}
	storage := service.storage
	worktree, err := storage.GetWorktree(worktreeID)
	if err != nil || worktree == nil || worktree.ProjectID != c.StandaloneProjectID {
		return err
	}
	storage.mu.Lock()
	result, err := storage.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability='removed' WHERE id=? AND availability!='removed'
		AND NOT EXISTS (SELECT 1 FROM chats WHERE chats.worktree_id=worktrees.id)`, worktreeID)
	storage.mu.Unlock()
	if err != nil {
		return err
	}
	if retired, _ := result.RowsAffected(); retired == 1 {
		service.resources.ReleaseChats([]string{worktreeID})
		service.removeEmptyChatFolder(worktree.Path)
	}
	return nil
}

// worktreePathTaken reports whether a Worktree still owns path, even when its
// directory was deleted by hand.
func (s *SQLiteStorage) worktreePathTaken(path string) (taken bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM worktrees WHERE path=? AND availability!='removed')`, path).Scan(&taken)
	return taken, err
}

// newChatFolder makes a new directory under root for today, named after the
// message.
func newChatFolder(root string, now time.Time, message string, taken func(string) (bool, error)) (string, error) {
	day := filepath.Join(root, now.Format("2006-01-02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		return "", err
	}
	day, err := filepath.EvalSymlinks(day)
	if err != nil {
		return "", err
	}
	name := chatFolderName(message)
	for n := 1; n <= 1000; n++ {
		path := filepath.Join(day, name)
		if n > 1 {
			path = fmt.Sprintf("%s-%d", path, n)
		}
		if used, err := taken(path); err != nil {
			return "", err
		} else if used {
			continue
		}
		// Mkdir fails on any existing entry, so a Chat never adopts files it
		// did not create.
		if err = os.Mkdir(path, 0o755); !errors.Is(err, fs.ErrExist) {
			return path, err
		}
	}
	return "", fs.ErrExist
}

func chatFolderName(message string) string {
	const limit = 48
	name, err := worktreeSlug(firstChatLine(strings.TrimSpace(message)))
	if err != nil {
		return "chat"
	}
	if runes := []rune(strings.ToLower(name)); len(runes) > limit {
		name = strings.Trim(string(runes[:limit]), ".-")
	} else {
		name = string(runes)
	}
	return name
}

// removeEmptyChatFolder removes a folder nothing was written to, and its day's
// directory with the last of them. Remove refuses a directory that has files,
// and one the person added as a Project stays.
func (service *ChatService) removeEmptyChatFolder(path string) {
	for _, dir := range []string{path, filepath.Dir(path)} {
		if project, err := service.storage.FindLocalWorktreeByPath(dir); err != nil || project != nil || os.Remove(dir) != nil {
			return
		}
	}
}
