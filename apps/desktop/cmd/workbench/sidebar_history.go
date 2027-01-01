package main

import (
	"context"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

const sidebarHistoryPage = c.ChatListPageSize

// sidebarChatHistory is a Project's Chat list, merged from its sources. Each
// source is read on its own, so a slow or unreachable SSH host neither delays
// nor hides the Chats kept elsewhere.
type sidebarChatHistory struct {
	sources []*sidebarHistoryList
	items   []c.ChatSummary // What the sources have read, newest first.
	limit   int             // How many of items the list shows by position.
	// shown holds the keys of all rows the list presents. Chats that are open
	// or at work are presented wherever they stand, also past limit.
	shown map[string]bool
	// footerAction labels the button whose reads are under way.
	footerAction string
	refresh      *time.Timer
}

// sidebarHistorySource feeds a Project's merged Chat list: the Project's
// own Chats, or those of one Worktree on an SSH host, which keeps them.
type sidebarHistorySource struct {
	project, worktree string
	// partial marks a Project wholly on SSH hosts: this computer keeps only
	// its agent Terminal sessions, so an empty answer says nothing of its Chats.
	partial bool
	// background marks a Worktree that is not presented. The Sidebar does not
	// connect its host by itself.
	background bool
	// offline marks a background Worktree that cannot be read now. It keeps
	// the rows it listed last.
	offline bool
}

// sidebarHistoryList is what one source has listed so far, in its order.
type sidebarHistoryList struct {
	source sidebarHistorySource
	rows   []c.ChatSummary
	cursor *c.ChatListCursor // Continues after rows, or nil at the end.
	err    error             // The last read failed; rows are from before it.
	// asked marks a read that a footer button started.
	loaded, loading, stale, asked bool
}

func (l *sidebarHistoryList) failed() bool { return l.err != nil && !l.source.offline }

// invalidateSidebarHistory rereads what lists a Worktree's Chats: the source
// that keeps them, and the Project's own, which has its Terminal sessions.
func (d *desktop) invalidateSidebarHistory(worktree string) {
	d.invalidateSidebarSources(d.sidebarProjectID(worktree), func(source sidebarHistorySource) bool {
		return source.worktree == "" || source.worktree == worktree
	})
}

// invalidateSidebarHostHistory rereads the Chats an SSH host keeps.
func (d *desktop) invalidateSidebarHostHistory(host string) {
	for project := range d.sidebarChats.projects {
		d.invalidateSidebarSources(project, func(source sidebarHistorySource) bool {
			return source.worktree != "" && d.worktreeSSHProfile(source.worktree) == host
		})
	}
}

func (d *desktop) invalidateSidebarProjectHistory(project string) {
	d.invalidateSidebarSources(project, func(sidebarHistorySource) bool { return true })
}

func (d *desktop) invalidateSidebarSources(project string, match func(sidebarHistorySource) bool) {
	h := d.sidebarChats.projects[project]
	if h == nil {
		return
	}
	changed := false
	for _, list := range h.sources {
		if match(list.source) {
			list.stale, changed = true, true
		}
	}
	if changed {
		d.refreshSidebarHistory(project, h)
	}
}

// refreshSidebarHistory gathers a burst of changes into one read.
func (d *desktop) refreshSidebarHistory(project string, h *sidebarChatHistory) {
	if h.refresh != nil {
		return
	}
	h.refresh = time.AfterFunc(100*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			h.refresh = nil
			d.continueSidebarHistory(project, h)
		})
	})
}

// continueSidebarHistory reads what a listed Project still needs.
func (d *desktop) continueSidebarHistory(project string, h *sidebarChatHistory) {
	if d.data == nil || d.sidebarChats.projects[project] != h || d.collapsed[project] {
		return
	}
	for _, p := range d.data.Projects {
		if p.Project.ID == project {
			d.readSidebarHistory(p, h)
			return
		}
	}
}

// projectHistorySources reads what this computer keeps of the Project, its
// local Chats and all its agent Terminal sessions, and the history of each
// Worktree on an SSH host. Only the presented Worktree may connect its host.
func (d *desktop) projectHistorySources(project c.ProjectWithWorktrees) []sidebarHistorySource {
	var sources []sidebarHistorySource
	local := false
	for _, w := range project.Worktrees {
		binding := worktreeBinding(project, w)
		if binding == nil || binding.Host.Kind != "ssh" {
			local = true
			continue
		}
		source := sidebarHistorySource{worktree: w.ID}
		if d.data == nil || d.data.Session == nil || d.data.Session.WorktreeID != w.ID {
			host := binding.Host.ConnectionProfileID
			source.background = true
			source.offline = w.Availability != "available" || host == nil || d.sshAuth.connections[*host].Status != "connected"
		}
		sources = append(sources, source)
	}
	return append([]sidebarHistorySource{{project: project.Project.ID, partial: !local}}, sources...)
}

func compareSidebarHistory(a, b c.ChatSummary) int {
	if cmp := strings.Compare(b.SortAt, a.SortAt); cmp != 0 {
		return cmp
	}
	return strings.Compare(sidebarChatID(b), sidebarChatID(a))
}

// sidebarChatID is the Chat a history row lists, as its history orders it.
func sidebarChatID(item c.ChatSummary) string {
	if item.ChatID != "" {
		return item.ChatID
	}
	return item.ThreadID
}

// syncSources follows the Project's Worktrees and hosts. What a remaining
// source listed stays.
func (h *sidebarChatHistory) syncSources(sources []sidebarHistorySource) {
	lists := make([]*sidebarHistoryList, len(sources))
	kept := 0
	for i, source := range sources {
		at := slices.IndexFunc(h.sources, func(list *sidebarHistoryList) bool {
			return list.source.project == source.project && list.source.worktree == source.worktree
		})
		if at < 0 {
			lists[i] = &sidebarHistoryList{source: source}
			continue
		}
		lists[i] = h.sources[at]
		lists[i].source = source
		kept++
	}
	dropped := kept < len(h.sources)
	h.sources = lists
	if dropped {
		h.merge()
	}
}

func (h *sidebarChatHistory) merge() {
	h.items = nil
	for _, list := range h.sources {
		h.items = append(h.items, list.rows...)
	}
	slices.SortFunc(h.items, compareSidebarHistory)
}

// remove drops rows that are known to be gone before their source is reread.
func (h *sidebarChatHistory) remove(gone func(c.ChatSummary) bool) {
	for _, list := range h.sources {
		list.rows = slices.DeleteFunc(list.rows, gone)
	}
	h.merge()
}

// present records the rows the list presents.
func (h *sidebarChatHistory) present(rows []c.ChatSummary) {
	h.shown = make(map[string]bool, len(rows))
	for _, row := range rows {
		h.shown[row.Key()] = true
	}
}

// ahead is how many Chats to keep read: those shown by position and the next
// page. Rows presented from past limit do not count towards that page, so what
// was read always tells whether a Chat is left to show.
func (h *sidebarChatHistory) ahead() int {
	return h.limit + sidebarHistoryPage + max(0, len(h.shown)-min(h.limit, len(h.items)))
}

// needs reports that a source has unread Chats that belong among the newest
// count: where it stopped is newer than the last of them.
func (h *sidebarChatHistory) needs(list *sidebarHistoryList, count int) bool {
	return list.cursor != nil && (len(h.items) < count ||
		compareSidebarHistory(c.ChatSummary{SortAt: list.cursor.SortAt, ChatID: list.cursor.ChatID}, h.items[count-1]) < 0)
}

// failed reports a source that could not be read and can be tried again.
func (h *sidebarChatHistory) failed() bool {
	return slices.ContainsFunc(h.sources, (*sidebarHistoryList).failed)
}

// more reports Chats not yet shown that can be. An unread rest alone does not
// count, since all of it may be presented already, except while it is being
// read, so that the button stays in place between two pages.
func (h *sidebarChatHistory) more() bool {
	return slices.ContainsFunc(h.items[min(h.limit, len(h.items)):], func(item c.ChatSummary) bool { return !h.shown[item.Key()] }) ||
		slices.ContainsFunc(h.sources, func(list *sidebarHistoryList) bool { return list.loading && list.cursor != nil })
}

// expand shows a page of Chats that were not presented yet.
func (h *sidebarChatHistory) expand() {
	for added := 0; added < sidebarHistoryPage; h.limit++ {
		if h.limit >= len(h.items) || !h.shown[h.items[h.limit].Key()] {
			added++
		}
	}
}

// waiting reports a source that has yet to answer for the first time.
func (h *sidebarChatHistory) waiting() bool {
	return slices.ContainsFunc(h.sources, func(list *sidebarHistoryList) bool { return list.loading && !list.loaded })
}

// listsChats reports whether a source that keeps Chats has been read or is
// being read. Without one, an empty list says nothing.
func (h *sidebarChatHistory) listsChats() bool {
	return slices.ContainsFunc(h.sources, func(list *sidebarHistoryList) bool {
		return !list.source.partial && (list.loaded || list.loading || list.failed())
	})
}

// readSidebarHistory starts the reads a Project's list needs. A source
// that failed waits until it changes or the person tries again.
func (d *desktop) readSidebarHistory(project c.ProjectWithWorktrees, h *sidebarChatHistory) {
	h.syncSources(d.projectHistorySources(project))
	for _, list := range h.sources {
		if list.loading || list.source.offline || list.err != nil && !list.stale {
			continue
		}
		if list.stale || !list.loaded || h.needs(list, h.ahead()) {
			d.readSidebarSource(project.Project.ID, h, list)
		}
	}
}

// readSidebarSource rereads a source from its newest Chat when it is stale,
// and otherwise reads its next page.
func (d *desktop) readSidebarSource(project string, h *sidebarChatHistory, list *sidebarHistoryList) {
	want, cursor, reread := sidebarHistoryPage, list.cursor, list.stale || !list.loaded
	if reread {
		want, cursor = h.ahead(), nil
	}
	input := c.ChatListRead{ProjectID: list.source.project, WorktreeID: list.source.worktree,
		// Trying this source again is the person's own request.
		ConnectedOnly: list.source.background && (!list.asked || list.err == nil)}
	list.loading, list.stale, list.err = true, false, nil
	ctx := d.sidebarChats.lifetime
	go func() {
		read, next, err := readSidebarRows(ctx, d.client.ChatList, input, cursor, want)
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.sidebarChats.projects[project] != h {
				return
			}
			list.loading, list.asked, list.err = false, false, err
			if err == nil {
				if reread {
					list.rows = nil
				}
				list.rows, list.cursor, list.loaded = append(list.rows, read...), next, true
				h.merge()
			}
			if !slices.ContainsFunc(h.sources, func(l *sidebarHistoryList) bool { return l.asked }) {
				h.footerAction = ""
			}
			if list.stale {
				d.refreshSidebarHistory(project, h)
			} else {
				d.continueSidebarHistory(project, h)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// readSidebarRows reads at least want rows after cursor, or all there are.
func readSidebarRows(ctx context.Context, read func(context.Context, c.ChatListRead) (c.ChatListResult, error), input c.ChatListRead, cursor *c.ChatListCursor, want int) ([]c.ChatSummary, *c.ChatListCursor, error) {
	var rows []c.ChatSummary
	for {
		input.Cursor, input.Limit = cursor, min(max(want-len(rows), sidebarHistoryPage), c.MaxChatListLimit)
		result, err := read(ctx, input)
		if err != nil {
			return nil, nil, err
		}
		rows, cursor = append(rows, result.Items...), result.NextCursor
		if cursor == nil || len(rows) >= want {
			return rows, cursor, nil
		}
	}
}

// expandSidebarHistory shows another page. The button waits only for Chats
// that page lacks; the one after it is read in the background.
func (d *desktop) expandSidebarHistory(project string, h *sidebarChatHistory, label string) {
	h.expand()
	d.askSidebarSources(project, h, label, func(list *sidebarHistoryList) bool { return list.err == nil && h.needs(list, h.limit) })
}

// retriesSidebarSource reports a failed source that the person can try again.
// One whose host is out of reach is read by itself once the host is back.
func (d *desktop) retriesSidebarSource(list *sidebarHistoryList) bool {
	return list.failed() && !d.sshOutOfReach(list.source.worktree)
}

// retrySidebarHistory reads only the sources that failed.
func (d *desktop) retrySidebarHistory(project string, h *sidebarChatHistory, label string) {
	d.askSidebarSources(project, h, label, d.retriesSidebarSource)
}

func (d *desktop) askSidebarSources(project string, h *sidebarChatHistory, label string, match func(*sidebarHistoryList) bool) {
	for _, list := range h.sources {
		if !list.loading && !list.source.offline && match(list) {
			list.asked, h.footerAction = true, label
			d.readSidebarSource(project, h, list)
		}
	}
}
