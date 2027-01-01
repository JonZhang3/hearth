package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A person finds an old Chat by expanding the Sidebar list, so expanding must
// reach every Chat of every source in order, and a host that drops must not
// take away the Chats it already listed, shown or not.
func TestSidebarHistoryReachesEveryChat(t *testing.T) {
	kept := map[string][]c.ChatSummary{}
	var all []c.ChatSummary
	for i := range 60 {
		// The host's Chats are older than most local ones, but not all.
		worktree := "local"
		if i > 20 && i%3 != 0 {
			worktree = "remote"
		}
		item := c.ChatSummary{Kind: "chat", ThreadID: fmt.Sprintf("chat-%02d", i), WorktreeID: worktree, SortAt: fmt.Sprintf("2026-01-01T00:00:%02dZ", 59-i)}
		kept[worktree] = append(kept[worktree], item)
		all = append(all, item)
	}
	read := func(_ context.Context, input c.ChatListRead) (c.ChatListResult, error) {
		rows := kept["remote"]
		if input.ProjectID != "" {
			rows = kept["local"]
		}
		if input.Cursor != nil {
			at := slices.IndexFunc(rows, func(row c.ChatSummary) bool { return row.ThreadID == input.Cursor.ChatID })
			rows = rows[at+1:]
		}
		var result c.ChatListResult
		if len(rows) > input.Limit {
			rows = rows[:input.Limit]
			last := rows[len(rows)-1]
			result.NextCursor = &c.ChatListCursor{SortAt: last.SortAt, ChatID: last.ThreadID}
		}
		result.Items = rows
		return result, nil
	}
	local, remote := sidebarHistorySource{project: "project"}, sidebarHistorySource{worktree: "remote", background: true}
	h := &sidebarChatHistory{limit: sidebarHistoryPage}
	h.syncSources([]sidebarHistorySource{local, remote})
	settle := func() {
		for _, list := range h.sources {
			for !list.source.offline && (!list.loaded || h.needs(list)) {
				rows, next, err := readSidebarRows(t.Context(), read, c.ChatListRead{ProjectID: list.source.project, WorktreeID: list.source.worktree}, list.cursor, sidebarHistoryPage)
				if err != nil {
					t.Fatal(err)
				}
				list.rows, list.cursor, list.loaded = append(list.rows, rows...), next, true
				h.merge()
			}
		}
	}
	threads := func(items []c.ChatSummary) (ids []string) {
		for _, item := range items {
			ids = append(ids, item.ThreadID)
		}
		return ids
	}
	for settle(); ; settle() {
		if shown := h.items[:min(h.limit, len(h.items))]; !slices.Equal(threads(shown), threads(all[:len(shown)])) {
			t.Fatalf("the list skips a Chat: %v", threads(shown))
		}
		if !h.more() {
			break
		}
		h.limit += sidebarHistoryPage
	}
	if len(h.items) != len(all) {
		t.Fatalf("expanding reached %d of %d Chats", len(h.items), len(all))
	}

	h.limit = sidebarHistoryPage
	remote.offline = true
	h.syncSources([]sidebarHistorySource{local, remote})
	h.sources[0].rows, h.sources[0].cursor, h.sources[0].loaded = nil, nil, false
	settle()
	h.limit = len(all)
	settle()
	if !slices.Equal(threads(h.items), threads(all)) {
		t.Fatalf("a dropped host took its Chats away: %v", threads(h.items))
	}
}

// A host out of reach has its Chats read again by itself once it is back, so
// the list offers no button for it. Any other failure stays until the person
// tries again and must keep the button.
func TestOnlyReadableSourcesOfferAnotherTry(t *testing.T) {
	d := &desktop{data: chatHostsFixture("away", "connected")}
	d.sshAuth.connections = map[string]c.SSHConnectionState{"away": {Status: "error"}, "connected": {Status: "connected"}}
	for worktree, want := range map[string]bool{"": true, "on-connected": true, "on-away": false} {
		list := &sidebarHistoryList{source: sidebarHistorySource{worktree: worktree}, err: errors.New("unreadable")}
		if got := d.retriesSidebarSource(list); got != want {
			t.Errorf("the source %q offers another try: %v, want %v", worktree, got, want)
		}
	}
}
