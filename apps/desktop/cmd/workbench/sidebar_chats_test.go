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

// A Project lists its local Chats and those its SSH host keeps as one
// history. Paging it must show every Chat exactly once and newest first, even
// when the sources interleave in time; a skipped Chat would vanish from
// navigation.
func TestProjectHistoryPagesEveryChatOnce(t *testing.T) {
	stored := map[string][]c.ChatSummary{}
	var want []string
	for index := range 29 {
		worktree := "main"
		if index%3 == 0 {
			worktree = "linked"
		}
		id := fmt.Sprintf("thread-%02d", index)
		stamp := time.Date(2026, 1, 1, 0, 0, index/2, 0, time.UTC).Format(time.RFC3339Nano)
		stored[worktree] = append(stored[worktree], c.ChatSummary{Kind: "chat", WorktreeID: worktree, ThreadID: id, SortAt: stamp})
		want = append(want, id)
	}
	// Each source returns one keyset page, ordered by (sortAt, chatId).
	read := func(worktree string, cursor *c.ChatListCursor) c.ChatListResult {
		items := slices.Clone(stored[worktree])
		slices.SortFunc(items, compareSidebarHistory)
		if cursor != nil {
			items = slices.DeleteFunc(items, func(item c.ChatSummary) bool {
				return compareSidebarHistory(item, c.ChatSummary{SortAt: cursor.SortAt, ChatID: cursor.ChatID}) <= 0
			})
		}
		result := c.ChatListResult{WorktreeID: worktree}
		if len(items) > sidebarHistoryPage {
			last := items[sidebarHistoryPage-1]
			result.NextCursor = &c.ChatListCursor{SortAt: last.SortAt, ChatID: sidebarChatID(last)}
			items = items[:sidebarHistoryPage]
		}
		result.Items = items
		return result
	}
	streams := []*sidebarHistoryStream{{source: sidebarHistorySource{project: "main"}}, {source: sidebarHistorySource{worktree: "linked"}}}
	refill := func(empty []*sidebarHistoryStream) error {
		for _, stream := range empty {
			result := read(stream.source.project+stream.source.worktree, stream.cursor)
			stream.buffer, stream.cursor, stream.done = result.Items, result.NextCursor, result.NextCursor == nil
		}
		return nil
	}
	var got []c.ChatSummary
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
