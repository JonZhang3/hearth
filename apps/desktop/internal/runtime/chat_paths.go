package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"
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
	params, err := json.Marshal(map[string]string{"worktreeId": worktreeID, "query": query})
	if err != nil {
		return nil, err
	}
	return service.pathSearch.Handle(ctx, c.Request{ID: requestID, Method: "files.searchChatPaths", Params: params})
}

func searchChatPaths(ctx context.Context, worktreePath, query string) ([]c.ChatPathMatch, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := projectGit(ctx, 16*1024*1024, true, "-C", worktreePath, "ls-files", "-c", "-o", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return rankChatPaths(out, query), nil
}

func rankChatPaths(output, query string) []c.ChatPathMatch {
	const limit = 30
	kinds := make(map[string]string)
	entries := make([]c.ChatPathMatch, 0)
	add := func(name, kind string) {
		if _, exists := kinds[name]; !exists {
			entries = append(entries, c.ChatPathMatch{Path: name})
		}
		kinds[name] = kind
	}
	for name := range strings.SplitSeq(output, "\x00") {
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
	tokens := core.QuickSearchTokens(query)
	if len(tokens) == 0 {
		return entries[:min(limit, len(entries))]
	}
	if !slices.ContainsFunc(tokens, func(token string) bool { return strings.Contains(token, "/") }) {
		return core.RankQuickSearch(entries, query, limit, func(entry c.ChatPathMatch) (string, string) {
			return path.Base(entry.Path), entry.Path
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
		full := strings.ToLower(entry.Path)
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
		value := ranked{entry, score, core.UTF16Length(entry.Path), i}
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
