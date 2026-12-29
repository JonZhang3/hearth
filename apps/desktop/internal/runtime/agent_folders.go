package runtime

import (
	"context"
	"encoding/json"
	"os"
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
}

// agentFolders lists the folders of the Project whose checkout is at cwd, with that
// checkout in the place of its own folder. Folders that are not there now are left
// out, as an agent may refuse to start with one. linked is true in a linked Worktree.
// A path that is no checkout of a local Project has none.
func (s *SQLiteStorage) agentFolders(cwd string) (folders []agentFolder, linked bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT b.root_path,json_extract(b.snapshot_json,'$.vcs'),b.id=w.binding_id,w.is_main_worktree
		FROM worktrees w JOIN project_host_bindings b ON b.project_id=w.project_id AND b.host_key='local'
		WHERE w.path=? AND w.availability='available' ORDER BY b.position,b.rowid`, cwd)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, vcs string
		var current, main bool
		if err := rows.Scan(&path, &vcs, &current, &main); err != nil {
			return nil, false, err
		}
		folder := agentFolder{Name: filepath.Base(path), Path: path, Git: vcs == "git", Current: current}
		if current {
			folder.Path, linked = cwd, !main
		} else if info, err := os.Stat(path); err != nil || !info.IsDir() {
			continue
		}
		folders = append(folders, folder)
	}
	return folders, linked, rows.Err()
}

// writableFolders are the folders beside the checkout at cwd that its Chats may change
// as freely as the checkout itself. A linked Worktree keeps its work apart from the
// user's own folders, so its Chats ask first.
func (service *ChatService) writableFolders(cwd string) ([]string, error) {
	folders, linked, err := service.storage.agentFolders(cwd)
	if err != nil || linked {
		return nil, err
	}
	var paths []string
	for _, folder := range folders {
		if !folder.Current {
			paths = append(paths, folder.Path)
		}
	}
	return paths, nil
}

// foldersRevision changes with the writable folders, which some agents take only when
// their process starts. A failed read shows when the process does.
func (service *ChatService) foldersRevision(cwd string) string {
	folders, _ := service.writableFolders(cwd)
	return strings.Join(folders, "\x00")
}

// mayEnter tells whether an OpenCode request to leave the worktree only reaches folders
// that its Chat may change. OpenCode names the directories it wants, each followed by a
// wildcard. It asks for this apart from what it wants to do there.
func (p *chatProviderTurn) mayEnter(permission string, directories any) bool {
	patterns, _ := directories.([]any)
	if permission != "external_directory" || len(patterns) == 0 {
		return false
	}
	folders, err := p.service.writableFolders(p.worktree)
	return err == nil && !slices.ContainsFunc(patterns, func(pattern any) bool {
		text, _ := pattern.(string)
		directory := filepath.FromSlash(strings.TrimRight(strings.TrimSuffix(text, "*"), `/\`))
		return !filepath.IsAbs(directory) || !slices.ContainsFunc(folders, func(folder string) bool { return pathContains(folder, directory) })
	})
}

// folderNote is what a message tells its Provider about the folders of the Project,
// as agentModelNote does about models. A Project with one folder has nothing to tell,
// unless the session knows of more.
func (service *ChatService) folderNote(ctx context.Context, thread c.ChatThread, native *chatNativeSession, cwd string) (note, identity string, err error) {
	if thread.IsSideChat() || thread.ProviderInstanceID == nil {
		return "", "", nil
	}
	folders, linked, err := service.storage.agentFolders(cwd)
	if err != nil {
		return "", "", err
	}
	payload := struct {
		Kind    string        `json:"kind"`
		Note    string        `json:"note"`
		Folders []agentFolder `json:"folders,omitempty"`
	}{Kind: "project-folders", Note: "The user's project now has only the folder you started in. Any earlier list of folders no longer applies."}
	identity = noNote
	if len(folders) > 1 {
		payload.Folders = folders
		payload.Note = "From the app, not part of the message: the folders of the user's project. It replaces any earlier list. " +
			"You started in the one marked current. Work in the folder the request is about, or in several if it needs that; with @ the user names the one they mean. " +
			"Before you first change something in another folder, read its AGENTS.md or CLAUDE.md, if it has one. Each Git repository has its own history, so run Git inside the one concerned."
		if linked {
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
