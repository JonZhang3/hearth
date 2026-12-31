package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func (service *ChatService) searchComposerPaths(ctx context.Context, requestID, threadID, query string) (any, error) {
	service.storage.mu.Lock()
	thread, err := service.storage.chatThreadLocked(threadID)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return service.searchWorktreePaths(ctx, requestID, thread.WorktreeID, query)
}

// searchWorktreePaths searches the Worktree's owning host, including SSH
// Worktrees whose Chat lives on the Relay rather than the desktop.
func (service *ChatService) searchWorktreePaths(ctx context.Context, requestID, worktreeID, query string) (any, error) {
	if core.UTF16Length(query) > 512 {
		return nil, sshPromptError("INVALID_REQUEST", "The reference query is too long.")
	}
	if service.pathSearch == nil {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
	}
	worktree, err := service.storage.GetWorktree(worktreeID)
	if err != nil {
		return nil, err
	}
	if worktreeID == c.HomeWorktreeID {
		// Nobody works on the home directory itself; never scan it.
		return []c.ChatPathMatch{}, nil
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
	}
	folders, err := service.searchedFolders(*worktree)
	if err != nil {
		return nil, err
	}
	if len(folders) > 1 {
		return searchChatFolders(ctx, folders, query)
	}
	params, err := json.Marshal(map[string]string{"worktreeId": worktreeID, "query": query})
	if err != nil {
		return nil, err
	}
	return service.pathSearch.Handle(ctx, c.Request{ID: requestID, Method: "files.searchChatPaths", Params: params})
}

// searchedFolders lists the folders whose files a Chat in the Worktree can name, which
// for one on this computer are all of its Project.
func (service *ChatService) searchedFolders(worktree c.Worktree) ([]agentFolder, error) {
	if worktree.BindingID == nil {
		return nil, nil
	}
	binding, err := service.storage.GetProjectHostBinding(*worktree.BindingID)
	if err != nil || binding == nil || binding.Host.Kind != "local" {
		return nil, err
	}
	places, err := service.storage.agentPlaces(worktree.ID, worktree.Path)
	return places.folders, err
}

// searchChatFolders searches the folders of a Project together. One that can't be read
// leaves out only its own files.
func searchChatFolders(ctx context.Context, folders []agentFolder, query string) ([]c.ChatPathMatch, error) {
	ctx, cancel := context.WithTimeout(ctx, chatPathTimeout)
	defer cancel()
	listed, failures := make([][]c.ChatPathMatch, len(folders)), make([]error, len(folders))
	var lists sync.WaitGroup
	for i, folder := range folders {
		lists.Go(func() {
			paths, err := listChatPaths(ctx, folder.Path)
			failures[i] = err
			for at := range paths {
				paths[at].Folder = folder.Name
				if !folder.Current {
					paths[at].Target = filepath.Join(folder.Path, filepath.FromSlash(paths[at].Path))
				}
			}
			listed[i] = paths
		})
	}
	lists.Wait()
	// The folders themselves come first, and of what matches as well, the Chat's own.
	var all, own, others []c.ChatPathMatch
	for i, folder := range folders {
		if failures[i] != nil {
			log.Printf("files of %s: %v", folder.Path, failures[i])
		}
		all = append(all, c.ChatPathMatch{Kind: "directory", Folder: folder.Name, Target: folder.Path})
		if folder.Current {
			own = listed[i]
		} else {
			others = append(others, listed[i]...)
		}
	}
	return rankChatPaths(append(append(all, own...), others...), query), ctx.Err()
}

// chatPathTimeout bounds how long looking for a file can take.
const chatPathTimeout = 10 * time.Second

func searchChatPaths(ctx context.Context, worktreePath, query string) ([]c.ChatPathMatch, error) {
	ctx, cancel := context.WithTimeout(ctx, chatPathTimeout)
	defer cancel()
	paths, err := listChatPaths(ctx, worktreePath)
	if err != nil {
		return nil, err
	}
	return rankChatPaths(paths, query), nil
}

// listChatPaths lists the files of a folder, without those that Git ignores, and the
// directories they are in.
func listChatPaths(ctx context.Context, folder string) ([]c.ChatPathMatch, error) {
	var names []string
	out, err := projectGit(ctx, 16*1024*1024, true, "-C", folder, "ls-files", "-c", "-o", "--exclude-standard", "-z")
	if err == nil {
		names = strings.Split(out, "\x00")
	} else if _, gone := errors.AsType[*projectGitFailure](err); !gone || ctx.Err() != nil {
		return nil, err
	} else {
		// A plain folder.
		root, err := os.OpenRoot(folder)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		if names, _, err = walkFiles(ctx, root); err != nil {
			return nil, err
		}
	}
	kinds := make(map[string]string)
	entries := make([]c.ChatPathMatch, 0)
	add := func(name, kind string) {
		if _, exists := kinds[name]; !exists {
			entries = append(entries, c.ChatPathMatch{Path: name})
		}
		kinds[name] = kind
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		add(name, "file")
		for i := 0; i < len(name); i++ {
			if name[i] == '/' {
				add(name[:i], "directory")
			}
		}
	}
	for i := range entries {
		entries[i].Kind = kinds[entries[i].Path]
	}
	order := collate.New(language.Und)
	slices.SortStableFunc(entries, func(a, b c.ChatPathMatch) int { return order.CompareString(a.Path, b.Path) })
	return entries, nil
}

// rankChatPaths picks the entries that match the query best. The name of a folder is
// part of the path of what is in it.
func rankChatPaths(entries []c.ChatPathMatch, query string) []c.ChatPathMatch {
	const limit = 30
	full := func(entry c.ChatPathMatch) string { return path.Join(entry.Folder, entry.Path) }
	tokens := core.QuickSearchTokens(query)
	if len(tokens) == 0 {
		return entries[:min(limit, len(entries))]
	}
	if !slices.ContainsFunc(tokens, func(token string) bool { return strings.Contains(token, "/") }) {
		return core.RankQuickSearch(entries, query, limit, func(entry c.ChatPathMatch) (string, string) {
			return path.Base(full(entry)), full(entry)
		})
	}
	type ranked struct {
		entry  c.ChatPathMatch
		score  float64
		length int
		index  int
	}
	matches := make([]ranked, 0, limit+1)
	for i, entry := range entries {
		full := strings.ToLower(full(entry))
		base := path.Base(full)
		score := 0.0
		for _, token := range tokens {
			match := max(float64(core.ScoreQuickSearchCandidate([]string{token}, base, full)), scoreChatPathPrefixes(full, token))
			if match < 0 {
				score = -1
				break
			}
			score += match
		}
		if score < 0 {
			continue
		}
		value := ranked{entry, score, core.UTF16Length(full), i}
		at, _ := slices.BinarySearchFunc(matches, value, func(a, b ranked) int {
			if n := cmp.Compare(b.score, a.score); n != 0 {
				return n
			}
			if n := cmp.Compare(a.length, b.length); n != 0 {
				return n
			}
			return cmp.Compare(a.index, b.index)
		})
		if at < limit {
			matches = slices.Insert(matches, at, value)
			matches = matches[:min(limit, len(matches))]
		}
	}
	result := make([]c.ChatPathMatch, len(matches))
	for i, match := range matches {
		result[i] = match.entry
	}
	return result
}

func scoreChatPathPrefixes(full, token string) float64 {
	prefixes := strings.FieldsFunc(token, func(r rune) bool { return r == '/' })
	if len(prefixes) < 2 {
		return -1
	}
	segments := strings.Split(full, "/")
	if len(segments) < len(prefixes) {
		return -1
	}
	costs := make([]int, len(prefixes)+1)
	for i := 1; i < len(costs); i++ {
		costs[i] = -1
	}
	// Reverse updates keep each directory segment available for only one prefix.
	for _, segment := range segments {
		for i := len(prefixes); i > 0; i-- {
			prefix := prefixes[i-1]
			if costs[i-1] >= 0 && strings.HasPrefix(segment, prefix) {
				next := costs[i-1] + core.UTF16Length(segment) - core.UTF16Length(prefix)
				if costs[i] < 0 || next < costs[i] {
					costs[i] = next
				}
			}
		}
	}
	unmatched := costs[len(prefixes)]
	if unmatched < 0 {
		return -1
	}
	return 600 + 100/float64(1+4*(len(segments)-len(prefixes))+unmatched)
}
