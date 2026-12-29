package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// agentFolder is a Project folder as the agent of a Chat is told about it.
type agentFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Git  bool   `json:"git"`
	// Current marks the folder that the Chat works in.
	Current bool `json:"current,omitempty"`
	// Original marks a repository that has no checkout yet in the Chat's Worktree. Its
	// path leads to the user's own.
	Original bool `json:"original,omitempty"`
}

// agentPlaces is what a Chat can reach of its Project.
type agentPlaces struct {
	folders []agentFolder
	// linked is true in a linked Worktree, which keeps its work apart from the user's
	// own folders.
	linked bool
	// root is the folder of such a Worktree, if it has one.
	root string
	// roots are the user's own folders behind the entries in folders, in that order.
	roots []string
}

// agentPlaces lists the folders of the Project of worktree whose checkout is at cwd, with what a
// Worktree has of its own in the place of the user's. Folders that are not there now are
// left out, as an agent may refuse to start with one. A path that is no checkout of a
// local Project has none.
func (s *SQLiteStorage) agentPlaces(worktree, cwd string) (places agentPlaces, err error) {
	s.mu.Lock()
	var id string
	err = s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id AND b.host_key='local'
		WHERE w.path=? AND w.availability='available' AND w.project_id=(SELECT project_id FROM worktrees WHERE id=?)`, cwd, worktree).Scan(&id)
	var own *c.Worktree
	if err == nil {
		own, err = s.getWorktreeLocked(id)
	}
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return places, nil
	}
	if err != nil {
		return places, err
	}
	add := func(folder c.ProjectHostBinding, path string, original bool) {
		places.folders = append(places.folders, agentFolder{Name: filepath.Base(folder.RootPath), Path: path, Git: folder.VCS == "git",
			Current: own.BindingID != nil && *own.BindingID == folder.ID, Original: original})
		places.roots = append(places.roots, folder.RootPath)
	}
	places.linked = !own.IsMainWorktree
	if own.Shared() {
		places.root = filepath.Dir(own.Path)
		entries, err := s.worktreeEntries(*own)
		if err != nil {
			return places, err
		}
		for _, entry := range entries {
			if entry.path != "" {
				add(entry.folder, entry.path, entry.original())
			}
		}
		return places, nil
	}
	folders, err := s.ListProjectHostBindings(own.ProjectID)
	if err != nil {
		return places, err
	}
	for _, folder := range folders {
		if own.BindingID != nil && *own.BindingID == folder.ID {
			add(folder, cwd, false)
		} else if folder.Host.Kind == "local" && !folderGone(folder.RootPath) {
			add(folder, folder.RootPath, false)
		}
	}
	return places, nil
}

// writableFolders are the folders beside the checkout at cwd that its Chats may change
// as freely as the checkout itself. In a Worktree with a folder of its own, that folder is
// one: a write through a link in it still ends in the original, which is none. Folders
// without version control can't be kept apart, so they stay open. Chats of an older
// Worktree ask first.
func (service *ChatService) writableFolders(worktree, cwd string) ([]string, error) {
	places, err := service.storage.agentPlaces(worktree, cwd)
	if err != nil || places.linked && places.root == "" {
		return nil, err
	}
	var paths []string
	if places.root != "" {
		paths = append(paths, places.root)
	}
	for i, folder := range places.folders {
		if !folder.Current && (places.root == "" || !folder.Git) {
			paths = append(paths, places.roots[i])
		}
	}
	return paths, nil
}

// readableFolders are the user's own repositories that the links in a Worktree's folder
// lead to, or will if a checkout goes, which Chats there only read.
func (service *ChatService) readableFolders(worktree, cwd string) ([]string, error) {
	places, err := service.storage.agentPlaces(worktree, cwd)
	if err != nil || places.root == "" {
		return nil, err
	}
	var paths []string
	for i, folder := range places.folders {
		if !folder.Current && folder.Git {
			paths = append(paths, places.roots[i])
		}
	}
	return paths, nil
}

// foldersRevision changes with the folders beside the checkout at cwd, which some agents take only when
// their process starts. A failed read shows when the process does.
func (service *ChatService) foldersRevision(worktree, cwd string) string {
	writable, _ := service.writableFolders(worktree, cwd)
	readable, _ := service.readableFolders(worktree, cwd)
	return strings.Join(writable, "\x00") + "\x00\x00" + strings.Join(readable, "\x00")
}

// readingActions are the actions of tool calls that change no file. A command is none of
// them, as it does not tell what it changes.
var readingActions = []c.ChatToolAction{"read", "listFiles", "find", "search"}

// mayReach tells whether a tool call that reads or changes files at paths only reaches
// folders that the Chat may use for that without a question. A change gives a repository
// behind a link its checkout first; an error tells that it could not, so that the call
// would change the user's own.
func (p *chatProviderTurn) mayReach(ctx context.Context, reads bool, paths ...string) (bool, error) {
	folders, err := p.service.writableFolders(p.thread.WorktreeID, p.worktree)
	if err != nil {
		return false, err
	}
	if reads {
		readable, err := p.service.readableFolders(p.thread.WorktreeID, p.worktree)
		if err != nil {
			return false, err
		}
		folders = append(folders, readable...)
	}
	if len(paths) == 0 || slices.ContainsFunc(paths, func(path string) bool {
		return !filepath.IsAbs(path) || !slices.ContainsFunc(folders, func(folder string) bool { return pathContains(folder, path) })
	}) {
		return false, nil
	}
	if !reads {
		_, err = p.service.isolateEdited(ctx, p.thread.ID, paths...)
	}
	return err == nil, err
}

// mayEnter answers an OpenCode request to leave the worktree. OpenCode names the
// directories it wants, each followed by a wildcard. It asks for this apart from what it
// wants to do there, and not again for an edit.
func (p *chatProviderTurn) mayEnter(ctx context.Context, permission string, directories any, call string) (bool, error) {
	if permission != "external_directory" {
		return false, nil
	}
	patterns, _ := directories.([]any)
	paths := make([]string, len(patterns))
	for i, pattern := range patterns {
		text, _ := pattern.(string)
		paths[i] = filepath.FromSlash(strings.TrimRight(strings.TrimSuffix(text, "*"), `/\`))
	}
	// Nothing changes while the Chat plans, whatever the tool.
	return p.mayReach(ctx, p.thread.InteractionMode == "plan" || slices.Contains(readingActions, p.execution.toolAction(call)), paths...)
}

// worktreeAsks is the pattern of directories for which an OpenCode session must ask, or
// empty. Settings can allow all of them, as 2.x does by default, and mayEnter would not
// learn of an edit through a link then.
func (p *chatProviderTurn) worktreeAsks() (string, error) {
	places, err := p.service.storage.agentPlaces(p.thread.WorktreeID, p.worktree)
	if err != nil || places.root == "" {
		return "", err
	}
	return filepath.ToSlash(places.root) + "/*", nil
}

// toolAction is what a call does that the Provider reported in this turn, or empty.
func (e *chatExecution) toolAction(call string) c.ChatToolAction {
	e.projectionMu.Lock()
	defer e.projectionMu.Unlock()
	if activity := e.activities[call]; activity != nil && activity.Tool != nil {
		return activity.Tool.Action
	}
	return ""
}

// folderNote is what a message tells its Provider about the folders of the Project,
// as agentModelNote does about models. A Project with one folder has nothing to tell,
// unless the session knows of more.
func (service *ChatService) folderNote(ctx context.Context, kind string, thread c.ChatThread, native *chatNativeSession, cwd string) (note, identity string, err error) {
	if thread.IsSideChat() || thread.ProviderInstanceID == nil {
		return "", "", nil
	}
	places, err := service.storage.agentPlaces(thread.WorktreeID, cwd)
	if err != nil {
		return "", "", err
	}
	if kind == "claude" && !places.linked {
		// Claude Code tells its model about the folders it is started with, about each that
		// comes or goes later, and what their CLAUDE.md says. It can't know which are the
		// user's originals, so a Worktree still needs the note.
		return "", "", nil
	}
	folders := places.folders
	payload := struct {
		Kind    string        `json:"kind"`
		Note    string        `json:"note"`
		Folders []agentFolder `json:"folders,omitempty"`
	}{Kind: projectFoldersNote, Note: "The user's project now has only the folder you started in. Any earlier list of folders no longer applies."}
	identity = noNote
	if len(folders) > 1 {
		payload.Folders = folders
		payload.Note = "From the app, not part of the message: the folders of the user's project. It replaces any earlier list. " +
			"You started in the one marked current. Work in the folder the request is about, or in several if it needs that; with @ the user names the one they mean. " +
			"Before you first change something in another folder, read its AGENTS.md or CLAUDE.md, if it has one. Each Git repository has its own history, so run Git inside the one concerned."
		switch {
		case places.root != "":
			payload.Note += " This chat works in Git worktrees of its own. A repository marked original has none yet: its path leads to the user's own checkout, which you may read but must not change, neither through that path nor directly. " +
				"Before you change something in one, call " + prepareRepositoryTool + " with its path. The same path then holds a new worktree, where you read the files again before you edit them."
		case places.linked:
			payload.Note += " This chat works in a Git worktree of its own. The other folders are the user's originals: read them freely, but change them only if the user asks for that."
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return "", "", err
		}
		identity = uuid.NewSHA1(uuid.NameSpaceOID, raw).String()
	}
	known, err := service.knownNote(ctx, thread, native, "projectFolders")
	if err != nil || known == identity {
		return "", "", err
	}
	note, err = c.FormatChatSystemMessage(payload)
	return note, identity, err
}
