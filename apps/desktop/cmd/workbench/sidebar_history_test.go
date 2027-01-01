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
		h.present(h.items[:min(h.limit, len(h.items))])
		for _, list := range h.sources {
			for !list.source.offline && (!list.loaded || h.needs(list, h.ahead())) {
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
		h.expand()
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

// Chats that are open are listed wherever they stand, so the button must not
// promise more when they are all that is left, and must reveal a full page of
// Chats the person does not see yet when there are others.
func TestExpandingCountsOnlyChatsNotListed(t *testing.T) {
	for _, test := range []struct {
		name            string
		total, revealed int
		open            []int
	}{
		{"only open Chats are left", 9, 0, []int{8}},
		{"more than a page of open Chats is left", 18, 0, []int{8, 9, 10, 11, 12, 13, 14, 15, 16, 17}},
		{"others follow a page of open Chats", 30, 8, []int{8, 9, 10, 11, 12, 13, 14, 15, 16, 17}},
		{"fewer than a page follow", 12, 3, []int{9}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var all []c.ChatSummary
			for i := range test.total {
				all = append(all, c.ChatSummary{Kind: "chat", ThreadID: fmt.Sprintf("chat-%02d", i), SortAt: fmt.Sprintf("2026-01-01T00:00:%02dZ", 59-i)})
			}
			list := &sidebarHistoryList{}
			h := &sidebarChatHistory{limit: sidebarHistoryPage, sources: []*sidebarHistoryList{list}}
			// Presents the list and reads what it asks for, as the Sidebar does.
			settle := func() int {
				for {
					rows := slices.Clone(h.items[:min(h.limit, len(h.items))])
					for _, i := range test.open {
						if i >= len(rows) {
							rows = append(rows, all[i])
						}
					}
					h.present(rows)
					if list.loaded && !h.needs(list, h.ahead()) {
						return len(rows)
					}
					count := min(h.ahead(), len(all))
					list.rows, list.loaded, list.cursor = all[:count], true, nil
					if count < len(all) {
						list.cursor = &c.ChatListCursor{SortAt: all[count-1].SortAt, ChatID: all[count-1].ThreadID}
					}
					h.merge()
				}
			}
			before := settle()
			if h.more() != (test.revealed > 0) {
				t.Fatalf("offers more: %v, with %d Chats left", h.more(), test.revealed)
			}
			if h.more() {
				h.expand()
				if got := settle() - before; got != test.revealed {
					t.Fatalf("expanding revealed %d Chats, want %d", got, test.revealed)
				}
			}
		})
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
