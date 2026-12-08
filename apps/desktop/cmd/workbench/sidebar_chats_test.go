package main

import (
	"fmt"
	"slices"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestCommittedArchiveReleasesClosedChatViewsAndKeepsUnsavedEdits(t *testing.T) {
	d := &desktop{}
	d.chat.views = map[string]*chatView{
		"archived":  {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "archived"}}},
		"version":   {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "version"}}},
		"side-chat": {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "side-chat"}}},
		"unsaved":   {messageEdit: messageEditState{writeDone: make(chan struct{})}},
		"unrelated": {},
	}
	d.releaseDepartedChatViews([]string{"archived", "version", "side-chat", "unsaved"}, true)
	for _, id := range []string{"archived", "version", "side-chat"} {
		if d.chat.views[id] != nil {
			t.Fatalf("archived Chat %s retained its loaded transcript", id)
		}
	}
	if d.chat.views["unsaved"] == nil || d.chat.views["unrelated"] == nil {
		t.Fatal("archive discarded an unsaved edit or an unrelated view")
	}
}

// A Project lists the Chats of all its Worktrees as one history. Paging it
// must show every Chat exactly once and newest first, even when Worktrees
// interleave in time; a skipped Chat would vanish from navigation.
func TestProjectHistoryPagesEveryWorktreeChatOnce(t *testing.T) {
	stored := map[string][]c.WorktreeAgentSummary{}
	var want []string
	for index := range 29 {
		worktree := "main"
		if index%3 == 0 {
			worktree = "linked"
		}
		id := fmt.Sprintf("thread-%02d", index)
		stamp := time.Date(2026, 1, 1, 0, 0, index/2, 0, time.UTC).Format(time.RFC3339Nano)
		stored[worktree] = append(stored[worktree], c.WorktreeAgentSummary{Kind: "chat", WorktreeID: worktree, ThreadID: id, SortAt: stamp})
		want = append(want, id)
	}
	// Runtime returns one keyset page per Worktree, ordered by (sortAt, threadId).
	read := func(worktree string, cursor *c.AgentHistoryCursor) c.AgentHistoryResult {
		items := slices.Clone(stored[worktree])
		slices.SortFunc(items, compareSidebarHistory)
		if cursor != nil {
			items = slices.DeleteFunc(items, func(item c.WorktreeAgentSummary) bool {
				return compareSidebarHistory(item, c.WorktreeAgentSummary{SortAt: cursor.SortAt, ThreadID: cursor.ThreadID}) <= 0
			})
		}
		result := c.AgentHistoryResult{WorktreeID: worktree}
		if len(items) > sidebarHistoryPage {
			last := items[sidebarHistoryPage-1]
			result.NextCursor = &c.AgentHistoryCursor{SortAt: last.SortAt, ThreadID: last.ThreadID}
			items = items[:sidebarHistoryPage]
		}
		result.Items = items
		return result
	}
	streams := []*sidebarHistoryStream{{source: sidebarHistorySource{worktree: "main"}}, {source: sidebarHistorySource{worktree: "linked"}}}
	refill := func(empty []*sidebarHistoryStream) error {
		for _, stream := range empty {
			result := read(stream.source.worktree, stream.cursor)
			stream.buffer, stream.cursor, stream.done = result.Items, result.NextCursor, result.NextCursor == nil
		}
		return nil
	}
	var got []c.WorktreeAgentSummary
	for page := 0; slices.ContainsFunc(streams, (*sidebarHistoryStream).more); page++ {
		if page > 10 {
			t.Fatal("history paging did not finish")
		}
		items, err := mergeSidebarHistory(streams, sidebarHistoryPage, refill)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, items...)
	}
	if !slices.IsSortedFunc(got, compareSidebarHistory) {
		t.Fatal("Project history is not newest first")
	}
	ids := make([]string, 0, len(got))
	for _, item := range got {
		ids = append(ids, item.ThreadID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, want) {
		t.Fatalf("Project history lost or repeated Chats:\n got %v\nwant %v", ids, want)
	}
}
