package main

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

const sidebarHistoryPage = c.ChatListPageSize

type sidebarChatState struct {
	scroll             n.ScrollState
	viewport           n.Rect
	anchor, nextAnchor sidebarScrollAnchor
	anchorLayoutY      *float32
	layoutScrollY      float32
	focused            string
	// projects holds merged Chat history keyed by Project ID.
	projects           map[string]*sidebarChatHistory
	active             map[string]c.ChatSummary
	activeSeq          map[string]uint64
	receipts           map[string]string
	lifetime           context.Context
	snapshotLoading    bool
	snapshotGeneration uint64
	snapshotDirty      bool
	snapshotErr        error
}

type sidebarBlockMeasurement struct {
	height  float32
	mounted bool
}
type sidebarScrollAnchor struct {
	key              string
	position, offset float32
}

type sidebarHistoryAnchor struct {
	key   string
	index int
}

func (s *sidebarChatState) beginSidebarFrame() {
	s.nextAnchor = sidebarScrollAnchor{}
	s.anchorLayoutY = nil
}

func (s *sidebarChatState) captureSidebarAnchor(key string, bounds n.Rect) {
	if bounds.W <= 0 || s.viewport.H <= 0 {
		return
	}
	position := bounds.Y - s.viewport.Y
	if key == s.anchor.key {
		s.anchorLayoutY = &position
	}
	if position >= 0 && position < s.viewport.H && (s.nextAnchor.key == "" || position < s.nextAnchor.position) {
		s.nextAnchor = sidebarScrollAnchor{key: key, position: position, offset: s.scroll.Y}
	}
}

func (s *sidebarChatState) restoreSidebarAnchor(ctx *n.Context) {
	// The rectangles we captured still reflect the last layout's scroll
	// offset. Let user scrolling take effect before choosing a new anchor.
	if s.layoutScrollY != s.scroll.Y {
		s.layoutScrollY = s.scroll.Y
		s.anchor = sidebarScrollAnchor{}
		ctx.AnimationFrame()
		return
	}
	if s.anchorLayoutY != nil && s.anchor.offset == s.scroll.Y && !s.scroll.Scrolling() {
		if delta := *s.anchorLayoutY - s.anchor.position; delta != 0 {
			s.scroll.Y = max(0, s.scroll.Y+delta)
			s.layoutScrollY = s.scroll.Y
			s.anchor = sidebarScrollAnchor{}
			ctx.AnimationFrame()
			return
		}
	}
	s.anchor = s.nextAnchor
}

// Keep the last measured subtree span in the outer scroll surface while its
// rows are outside the overscan area. Focus and an open menu keep a block live.
func (d *desktop) sidebarBlock(ctx *n.Context, element n.Element, key string, minimum float32, keep bool, render func()) {
	state := n.Local(element, "sidebar-block", func() sidebarBlockMeasurement { return sidebarBlockMeasurement{} })
	bounds, viewport := element.Bounds(), d.sidebarChats.viewport
	d.sidebarChats.captureSidebarAnchor(key, bounds)
	if state.mounted && bounds.H > 0 && state.height != bounds.H {
		state.height = bounds.H
	}
	const overscan = 320
	state.mounted = keep || element.FocusWithin() || state.height <= 0 || viewport.H <= 0 || bounds.W <= 0 ||
		bounds.Y+max(state.height, minimum) >= viewport.Y-overscan && bounds.Y <= viewport.Y+viewport.H+overscan
	if state.mounted {
		element.Children(render)
	} else {
		element.Height(max(state.height, minimum)).Shrink(0).AccessHidden(true)
	}
}

type sidebarChatHistory struct {
	partial bool // Read without the hosts that keep its Chats.
	items   []c.ChatSummary
	// streams continue each Worktree's history where the shown rows end.
	streams                []*sidebarHistoryStream
	loaded, loading, stale bool
	limit                  int
	err                    error
	footerAction           string
	retryPage              bool
	refresh                *time.Timer
}

func (d *desktop) mountSidebarChats() func() {
	s := &d.sidebarChats
	s.active = map[string]c.ChatSummary{}
	s.activeSeq = map[string]uint64{}
	s.projects = map[string]*sidebarChatHistory{}
	ctx, cancel := context.WithCancel(context.Background())
	s.lifetime = ctx
	s.receipts = map[string]string{}
	unsubscribe := d.subscribeWorkbenchEventBatches(func(envelope c.RuntimeEventEnvelope) bool {
		return envelope.Event.ChatNavigation != nil
	}, func(batch []c.RuntimeEventEnvelope) {
		changed := false
		for _, envelope := range batch {
			for _, change := range envelope.Event.ChatNavigation.Changes {
				if d.applySidebarAgentChange(envelope.Sequence, change) {
					changed = true
				}
			}
		}
		if changed && d.window != nil {
			d.window.Invalidate()
		}
	})
	d.loadSidebarChatSnapshot()
	return func() {
		cancel()
		unsubscribe()
		for _, history := range s.projects {
			if history.refresh != nil {
				history.refresh.Stop()
			}
		}
	}
}

func (d *desktop) applySidebarAgentChange(sequence uint64, change c.ChatNavigationChange) bool {
	s := &d.sidebarChats
	switch change.Operation {
	case "upsert":
		key := change.Summary.Key()
		if sequence < s.activeSeq[key] {
			return false
		}
		s.activeSeq[key] = sequence
		if *change.Active {
			previous, exists := s.active[key]
			s.active[key] = *change.Summary
			if exists && sameSidebarChatPresentation(previous, *change.Summary) {
				return false
			}
		} else {
			delete(s.active, key)
		}
		d.invalidateSidebarHistory(change.Summary.WorktreeID)
	case "remove":
		s.activeSeq[change.Key] = sequence
		delete(s.active, change.Key)
		delete(s.receipts, change.Key)
		for _, history := range s.projects {
			history.items = slices.DeleteFunc(history.items, func(item c.ChatSummary) bool {
				return item.Key() == change.Key
			})
		}
		d.invalidateSidebarHistory(change.WorktreeID)
	case "invalidate":
		s.snapshotDirty = true
		d.loadSidebarChatSnapshot()
		for key, item := range s.active {
			if item.WorktreeID == change.WorktreeID {
				s.activeSeq[key] = sequence
			}
		}
		d.invalidateSidebarHistory(change.WorktreeID)
	default:
		return false
	}
	return true
}

// The Chat row uses SortAt and LastResponseAt for its position and age.
// Keep the latest revision for merging history even when the row looks the same.
func sameSidebarChatPresentation(before, after c.ChatSummary) bool {
	if before.Kind != "chat" || after.Kind != "chat" {
		return false
	}
	before.Sequence, after.Sequence = nil, nil
	before.UpdatedAt, after.UpdatedAt = "", ""
	return reflect.DeepEqual(before, after)
}

func (d *desktop) loadSidebarChatSnapshot() {
	s := &d.sidebarChats
	if s.snapshotLoading || s.lifetime == nil {
		return
	}
	s.snapshotLoading, s.snapshotDirty, s.snapshotErr = true, false, nil
	generation := s.snapshotGeneration
	go func() {
		snapshot, err := d.client.ChatNavigationSnapshot(s.lifetime)
		mygo.RunOnMain(func() {
			if s.lifetime.Err() != nil || s.snapshotGeneration != generation {
				return
			}
			s.snapshotLoading, s.snapshotErr = false, err
			if err == nil {
				for key := range s.active {
					if s.activeSeq[key] <= snapshot.Sequence {
						delete(s.active, key)
					}
				}
				for _, item := range snapshot.Items {
					if d.projectForWorktree(item.WorktreeID) == nil {
						continue
					}
					if key := item.Key(); s.activeSeq[key] <= snapshot.Sequence {
						s.active[key] = item
						s.activeSeq[key] = snapshot.Sequence
					}
				}
			}
			if s.snapshotDirty {
				d.loadSidebarChatSnapshot()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) forgetSidebarWorktreeAgents(worktree string) {
	state := &d.sidebarChats
	for _, history := range state.projects {
		history.items = slices.DeleteFunc(history.items, func(item c.ChatSummary) bool { return item.WorktreeID == worktree })
	}
	for key, summary := range state.active {
		if summary.WorktreeID == worktree {
			delete(state.active, key)
			delete(state.receipts, key)
		}
	}
}

// sidebarProjectID returns the Project whose Chat list shows a Worktree's Chats.
func (d *desktop) sidebarProjectID(worktree string) string {
	if project := d.projectForWorktree(worktree); project != nil {
		return project.Project.ID
	}
	return ""
}

// invalidateSidebarHistory refreshes the Chat list of the Project that owns worktree.
func (d *desktop) invalidateSidebarHistory(worktree string) {
	d.invalidateSidebarProjectHistory(d.sidebarProjectID(worktree))
}

func (d *desktop) invalidateSidebarProjectHistory(project string) {
	h := d.sidebarChats.projects[project]
	if h == nil {
		return
	}
	h.stale = true
	if h.refresh == nil {
		h.refresh = time.AfterFunc(100*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				h.refresh = nil
				if d.sidebarChats.projects[project] != h {
					return
				}
				if h.stale && !h.loading && !d.collapsed[project] && listsChats(d.sidebarHistorySources(project)) {
					d.loadSidebarHistory(project, h, false)
				}
			})
		})
	}
}

// sidebarHistorySource feeds a Project's merged Chat list: the Project's
// own Chats, or those of one Worktree on an SSH host, which keeps them.
type sidebarHistorySource struct {
	project, worktree string
	// partial marks a Project wholly on SSH hosts: this computer keeps only
	// its agent Terminal sessions, so an empty answer says nothing of its Chats.
	partial bool
}

func (s sidebarHistorySource) remote() bool { return s.worktree != "" }

func (d *desktop) sidebarHistorySources(project string) []sidebarHistorySource {
	if d.data == nil {
		return nil
	}
	for _, p := range d.data.Projects {
		if p.Project.ID == project {
			return d.projectHistorySources(p)
		}
	}
	return nil
}

// projectHistorySources reads what this computer keeps of the Project: its
// local Chats and all its agent Terminal sessions. It adds the history of
// its presented Worktree when an SSH host runs it. Reading another SSH
// Worktree would open a connection for the Sidebar.
func (d *desktop) projectHistorySources(project c.ProjectWithWorktrees) []sidebarHistorySource {
	var sources []sidebarHistorySource
	local := false
	for _, w := range project.Worktrees {
		binding := worktreeBinding(project, w)
		if binding == nil || binding.Host.Kind != "ssh" {
			local = true
		} else if d.data.Session != nil && d.data.Session.WorktreeID == w.ID {
			sources = append(sources, sidebarHistorySource{worktree: w.ID})
		}
	}
	return append([]sidebarHistorySource{{project: project.Project.ID, partial: !local}}, sources...)
}

// listsChats reports whether sources can tell which Chats a Project has.
func listsChats(sources []sidebarHistorySource) bool {
	return slices.ContainsFunc(sources, func(source sidebarHistorySource) bool { return !source.partial })
}

// hasSidebarHistory reports whether the Sidebar can read a Project's Chats.
func (d *desktop) hasSidebarHistory(project c.ProjectWithWorktrees) bool {
	return d.data != nil && listsChats(d.projectHistorySources(project))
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

// sidebarHistoryStream reads one source's history in order: rows read
// but not yet shown wait in buffer, and cursor continues after them.
type sidebarHistoryStream struct {
	source sidebarHistorySource
	cursor *c.ChatListCursor
	buffer []c.ChatSummary
	done   bool
}

// more reports Chats this stream has yet to show.
func (s *sidebarHistoryStream) more() bool { return len(s.buffer) > 0 || !s.done }

func cloneSidebarHistoryStreams(streams []*sidebarHistoryStream) []*sidebarHistoryStream {
	result := make([]*sidebarHistoryStream, len(streams))
	for i, stream := range streams {
		copy := *stream
		copy.buffer = slices.Clone(stream.buffer)
		result[i] = &copy
	}
	return result
}

// mergeSidebarHistory takes the next want Chats of a Project, newest first,
// from its sources' streams. Each source orders history by (sortAt, chatId),
// so the newest row waiting in any stream is the Project's next;
// a stream is read again only when it runs out, never re-reading a row.
func mergeSidebarHistory(streams []*sidebarHistoryStream, want int, refill func([]*sidebarHistoryStream) error) ([]c.ChatSummary, error) {
	var items []c.ChatSummary
	for len(items) < want {
		var empty []*sidebarHistoryStream
		for _, stream := range streams {
			if len(stream.buffer) == 0 && !stream.done {
				empty = append(empty, stream)
			}
		}
		if len(empty) > 0 {
			if err := refill(empty); err != nil {
				return nil, err
			}
		}
		var newest *sidebarHistoryStream
		for _, stream := range streams {
			if len(stream.buffer) > 0 && (newest == nil || compareSidebarHistory(stream.buffer[0], newest.buffer[0]) < 0) {
				newest = stream
			}
		}
		if newest == nil {
			break
		}
		items = append(items, newest.buffer[0])
		newest.buffer = newest.buffer[1:]
	}
	return items, nil
}

// refillSidebarHistory reads the next rows of each stream in parallel, limit
// rows at a time. An SSH source that fails ends its stream so an unreachable
// host does not hide local history; a local failure fails the read. The last
// SSH failure is kept in remoteErr, for a read that no source of Chats answered.
func (d *desktop) refillSidebarHistory(ctx context.Context, streams []*sidebarHistoryStream, limit int, answered *bool, remoteErr *error) error {
	results := make([]c.ChatListResult, len(streams))
	errs := make([]error, len(streams))
	var wait sync.WaitGroup
	for i, stream := range streams {
		wait.Go(func() {
			results[i], errs[i] = d.client.ChatList(ctx, c.ChatListRead{ProjectID: stream.source.project, WorktreeID: stream.source.worktree, Cursor: stream.cursor, Limit: limit})
		})
	}
	wait.Wait()
	for i, stream := range streams {
		if err := errs[i]; err != nil {
			if !stream.source.remote() {
				return err
			}
			stream.done, *remoteErr = true, err
			continue
		}
		*answered = *answered || !stream.source.partial
		stream.buffer, stream.cursor = results[i].Items, results[i].NextCursor
		stream.done = stream.cursor == nil
	}
	return nil
}

func (d *desktop) loadSidebarHistory(project string, h *sidebarChatHistory, appendPage bool) {
	if h.loading {
		return
	}
	appendPage = appendPage && !h.stale && h.streams != nil
	h.loading, h.stale, h.err = true, false, nil
	limit := h.limit
	// A reload reads the rows already shown in one request per source; a
	// further page continues the streams where they stopped.
	want, batch := limit, min(max(limit, sidebarHistoryPage), c.MaxChatListLimit)
	var streams []*sidebarHistoryStream
	if appendPage {
		want, batch = sidebarHistoryPage, sidebarHistoryPage
		streams = cloneSidebarHistoryStreams(h.streams)
	} else {
		sources := d.sidebarHistorySources(project)
		h.partial = !listsChats(sources)
		for _, source := range sources {
			streams = append(streams, &sidebarHistoryStream{source: source})
		}
	}
	ctx := d.sidebarChats.lifetime
	go func() {
		answered, remoteErr := false, error(nil)
		all, err := mergeSidebarHistory(streams, want, func(empty []*sidebarHistoryStream) error {
			return d.refillSidebarHistory(ctx, empty, batch, &answered, &remoteErr)
		})
		// Every host that keeps the Chats is out of reach: show the error, not a
		// history without them.
		if err == nil && !answered && remoteErr != nil {
			err = remoteErr
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.sidebarChats.projects[project] != h {
				return
			}
			h.loading, h.err, h.footerAction = false, err, ""
			h.retryPage = err != nil && appendPage
			if err == nil {
				if appendPage {
					h.items = append(h.items, all...)
					if h.limit == limit {
						h.limit += sidebarHistoryPage
					}
				} else {
					h.items = all
				}
				h.streams, h.loaded = streams, true
			} else if !h.loaded {
				h.items = all // The Terminals this computer knows, for now.
			}
			if h.stale {
				d.invalidateSidebarProjectHistory(project)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// moreSidebarHistory reports Chats of the Project's history not yet shown.
func (h *sidebarChatHistory) moreSidebarHistory() bool {
	return slices.ContainsFunc(h.streams, (*sidebarHistoryStream).more)
}

func (d *desktop) expandSidebarHistory(project string, h *sidebarChatHistory, label string) {
	if h.err == nil && !h.stale && len(h.items) > h.limit {
		h.limit += sidebarHistoryPage
		return
	}
	h.footerAction = label
	d.loadSidebarHistory(project, h, h.err == nil || h.retryPage)
}

// A background SSH row must not start authentication for another Worktree.
// projectChatRows lists the Chats and Terminal agents of every Worktree in a
// Project. Collapsed Projects group agents by activity and keep the current Chat visible.
func (d *desktop) projectChatRows(ctx *n.Context, project c.ProjectWithWorktrees, expanded bool, selection sidebarAgentSelection, layer *sidebarProjectLayer) {
	s, t, tr := &d.sidebarChats, d.theme, d.tr
	id := project.Project.ID
	canLoad := expanded && d.hasSidebarHistory(project)
	h := s.projects[id]
	if expanded && h == nil {
		h = &sidebarChatHistory{limit: sidebarHistoryPage}
		s.projects[id] = h
	}
	if layer.interactive() && expanded && !h.loading && (canLoad && (h.stale || h.partial) || !h.loaded && h.err == nil) {
		d.loadSidebarHistory(id, h, false)
	}
	rows := d.sidebarProjectRows(project, h, expanded)
	if !expanded {
		d.compactSidebarChats(ctx, rows, selection, layer)
		return
	}
	if !canLoad && (!h.loaded || h.partial) && len(rows) == 0 {
		return
	}
	canExpand := len(h.items) > h.limit || h.moreSidebarHistory()
	footer := canExpand || h.err != nil || h.limit > sidebarHistoryPage || h.footerAction != ""
	// The final row's ghost is painted separately. Keep its layout slot
	// until the RPC settles, then replace it with the empty state directly.
	empty := len(rows) == 0 && !footer
	if len(rows) == 1 && !footer {
		if fx := d.sidebarChatActions.pending[rows[0].Key()]; fx != nil {
			empty = fx.success
		}
	}
	// A Project's Chats sit under its name; those without one start at the edge.
	indent := float32(16)
	if project.Standalone() {
		indent = 0
	}
	list := n.Column(ctx).FillWidth().Padding(2, 0, 6, indent).Gap(2)
	// With no Chats, what stands in for them is centered in the Sidebar.
	bare := len(rows) == 0
	if empty || bare {
		list.Padding(2, 0, 6, 0)
	}
	list.Children(func() {
		if empty {
			loading := h.loading && !h.loaded
			label := tr.NavigationNoAgents()
			if loading {
				label = tr.NavigationLoadingAgents()
			}
			n.Row(ctx.Key("empty-history")).Role(n.RoleStatus).FillWidth().MinHeight(32).Padding(8, 12).
				Gap(8).Justify(n.Center).AlignItems(n.Center).FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				if loading {
					t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
				}
				n.Text(ctx, label)
			})
		} else {
			d.virtualSidebarChatRows(ctx, list, rows, !footer && len(rows) == 1, selection, layer)
		}
		if footer {
			row := n.Row(ctx).FillWidth().AlignItems(n.Center)
			if bare {
				row.MinHeight(32).Justify(n.Center)
			}
			row.Children(func() {
				if canExpand || h.err != nil || h.footerAction != "" {
					label := tr.NavigationExpandAgents()
					if h.err != nil {
						label = tr.NavigationRetryAgents()
					}
					showProgress := h.footerAction != ""
					if showProgress {
						label = h.footerAction
					}
					if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", MutedForeground: bare, InlineStart: showProgress || h.err != nil, Disabled: h.loading || !canLoad, Children: func() {
						if showProgress {
							t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
						} else if h.err != nil {
							n.Icon(ctx, icons.Get("RefreshIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
						}
						n.Text(ctx, label).FontWeight(400).SingleLine()
					}}).Clicked() && layer.interactive() {
						d.expandSidebarHistory(id, h, label)
					}
				}
				if bare {
					return
				}
				n.Box(ctx).Grow(1)
				if h.limit > sidebarHistoryPage && t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCollapseAgents(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
					n.Icon(ctx, icons.Get("ArrowUp01Icon", false)).Size(14, 14)
				}}).Clicked() && layer.interactive() {
					h.limit = sidebarHistoryPage
				}
			})
		}
	})
}

// sidebarNavigationRows lists every Sidebar row in its displayed order:
// pinned Projects first, then the Project list, then the Chats without a
// Project, each newest first. Rows of a collapsed group are included only
// when hidden is set.
func (d *desktop) sidebarNavigationRows(hidden bool) []c.ChatSummary {
	if d.data == nil || d.sidebarState == nil {
		return nil
	}
	var rows []c.ChatSummary
	for _, region := range []string{"pins", "tree"} {
		if region == "tree" && !hidden && d.collapsed[sidebarProjectsGroup] {
			continue
		}
		for _, target := range app.SidebarSiblings(d.data.Projects, *d.sidebarState, region) {
			i := slices.IndexFunc(d.data.Projects, func(p c.ProjectWithWorktrees) bool { return p.Project.ID == target.ID })
			if i >= 0 {
				rows = append(rows, d.sidebarProjectRows(d.data.Projects[i], d.sidebarChats.projects[target.ID], !d.collapsed[target.ID])...)
			}
		}
	}
	if chats := d.standaloneProject(); chats != nil && (hidden || !d.collapsed[chats.Project.ID]) {
		rows = append(rows, d.sidebarProjectRows(*chats, d.sidebarChats.projects[chats.Project.ID], true)...)
	}
	return rows
}

// sidebarProjectRows lists a Project's Sidebar rows newest first: loaded
// history while expanded, plus live Chats, Terminal agents and rows still
// animating out. It reads state only, so navigation can use it without a build.
func (d *desktop) sidebarProjectRows(project c.ProjectWithWorktrees, h *sidebarChatHistory, expanded bool) []c.ChatSummary {
	s := &d.sidebarChats
	owned := make(map[string]bool, len(project.Worktrees))
	for _, w := range project.Worktrees {
		owned[w.ID] = true
	}
	items := map[string]c.ChatSummary{}
	if expanded && h != nil {
		for i, item := range h.items {
			if i >= h.limit {
				break
			}
			if owned[item.WorktreeID] {
				items[item.Key()] = item
			}
		}
	}
	for key, item := range s.active {
		if owned[item.WorktreeID] {
			previous := items[key]
			if previous.Sequence == nil || item.Sequence == nil || *item.Sequence >= *previous.Sequence {
				items[key] = item
			}
		}
	}
	d.overlaySidebarTerminals(owned, items)
	for key, fx := range d.sidebarChatActions.pending {
		if owned[fx.item.WorktreeID] && (expanded || fx.item.TabID != nil) && (fx.settled.IsZero() || fx.success) {
			items[key] = fx.item
		}
	}
	rows := make([]c.ChatSummary, 0, len(items))
	for _, item := range items {
		if item.ReadOnly && d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == item.WorktreeID {
			item.TabID = nil
			for _, tab := range d.data.Session.Tabs {
				if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == item.ThreadID {
					item.TabID = &chat.ID
					break
				}
			}
		}
		rows = append(rows, item)
	}
	slices.SortFunc(rows, func(a, b c.ChatSummary) int {
		if cmp := strings.Compare(b.SortAt, a.SortAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(b.Key(), a.Key())
	})
	return rows
}

func (d *desktop) sidebarChatRow(ctx *n.Context, item c.ChatSummary, compact, keepDepartureSlot, selected bool, layer *sidebarProjectLayer) {
	t := d.theme
	row := n.Row(ctx).Key(item.Key()).FillWidth().Height(28).Radius(u.RadiusLG).AlignItems(n.Center)
	if fx := d.sidebarChatActions.pending[item.Key()]; fx != nil {
		elapsed := float32(time.Since(fx.began).Seconds())
		failed := !fx.settled.IsZero() && !fx.success
		if failed && elapsed >= fx.landed() && (fx.reduced) {
			p := min(1, min((elapsed-fx.landed())/fx.returnDuration(), float32(time.Since(fx.settled).Seconds())/fx.returnDuration()))
			row.Height(row.AnimateTo("departure", 28, t.Tokens.Animation("motion-base", "easing-standard"))).Opacity(p)
		} else {
			height := float32(0)
			if keepDepartureSlot {
				height = 28
			}
			if fx.kind == "remove" && !fx.reduced && (elapsed < fx.duration()*.5 || fx.settled.IsZero() || !fx.success) {
				height = 28
				ctx.AnimationFrame()
			}
			row.Height(row.AnimateTo("departure", height, t.Tokens.Animation("motion-base", "easing-standard"))).
				IgnoreInput(true).AccessHidden(true)
			return
		}
	} else {
		row.Height(row.AnimateTo("departure", 28, t.Tokens.Animation("motion-base", "easing-standard")))
	}
	if !compact && layer.interactive() {
		bounds := row.Bounds()
		d.sidebarChats.captureSidebarAnchor("chat:"+item.Key(), bounds)
		if bounds.W == 0 && d.sidebarChats.viewport.H > 0 {
			ctx.AnimationFrame()
		}
	}
	row.Children(func() {
		canArchive := !compact && item.CanArchive != nil && *item.CanArchive
		// A Terminal agent offers Close where a Chat offers Archive.
		canClose := !compact && !canArchive && item.Kind == "terminal" && item.TabID != nil
		// A click leaves the focus on the row, so only focus from the keyboard
		// shows the button without hover. The row reads it before its buttons are
		// built, as the previous build saw it. Without a pointer that hovers, a
		// tap shows the button, which covers the Chat's activity.
		keyboard := n.Local(row, "keyboard-focus", func() bool { return false })
		revealed := row.Hovered() || !ctx.Preferences().Hover() && row.FocusWithin()
		showArchive := (canArchive || canClose) && (revealed || *keyboard)
		origin, label := "", item.Title
		if !compact {
			branch, host := d.sidebarChatOrigin(item.WorktreeID)
			origin = strings.Join(slices.DeleteFunc([]string{branch, host}, func(part string) bool { return part == "" }), " · ")
		}
		if origin != "" {
			label += ", " + origin
		}
		var icon, title n.Element
		busy := d.worktreeBlocked(item.WorktreeID)
		button := t.SidebarMenuButton(ctx, label, selected, busy, func() {
			icon = d.sidebarChatMark(ctx, item, true)
			if !compact {
				title = n.Box(ctx.Key("chat-title")).Width(0).Grow(1).MinWidth(0).Height(28).IgnoreInput(true).AccessHidden(true)
			}
			if origin != "" {
				n.Text(ctx, origin).Shrink(1).MinWidth(0).MaxWidthPercent(40).SingleLine().
					FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("faint-foreground"))
			}
			if !compact {
				d.sidebarChatMeta(ctx, item, showArchive)
			}
		}).Grow(1).Width(0).Height(28).FontWeight(400).Padding(0, 6, 0, 10)
		hovered := row.Hovered()
		if !selected && !hovered {
			button.TextColor(t.Tokens.Color("muted-foreground"))
		}
		if !compact {
			foreground := "sidebar-foreground"
			if selected || !busy && (button.Hovered() || button.Pressed()) {
				foreground = "sidebar-accent-foreground"
			}
			if !selected && !hovered {
				foreground = "muted-foreground"
			}
			d.sidebarChatTitle(ctx, title, item.Title, t.Tokens.Color(foreground), hovered && layer.interactive())
		}
		layer.capture(item, icon, button, selected)
		archive, closeTerminal := false, false
		focused := button.FocusVisible()
		if canArchive || canClose {
			label, glyph := d.tr.NavigationArchiveChat(), "Archive02Icon"
			if canClose {
				label, glyph = d.tr.CommonClose(), "CancelSquareIcon"
			}
			quickButton := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: d.sidebarAgentActionPending(item), Children: func() {
				n.Icon(ctx, icons.Get(glyph, false)).Size(14, 14)
			}}).Absolute().Right(4).Top(2).Size(24, 24)
			focused = focused || quickButton.FocusVisible()
			visible := revealed || focused
			target := float32(0)
			if visible {
				target = 1
			}
			quickButton.Opacity(quickButton.AnimateTo("chat-archive", target, t.Tokens.Animation("motion-base", "easing-standard"))).
				HitTest(func(float32, float32, n.Rect) bool { return visible })
			if layer.interactive() {
				t.Tooltip(ctx, quickButton, label)
			}
			if canClose {
				closeTerminal = quickButton.Clicked()
			} else {
				archive = quickButton.Clicked()
			}
		}
		if *keyboard != focused {
			*keyboard = focused
			ctx.AnimationFrame()
		}
		if !layer.interactive() {
			return
		}
		d.sidebarChatMenu(ctx, button, item, row.Bounds(), archive)
		if closeTerminal && !d.sidebarAgentActionPending(item) {
			bounds := row.Bounds()
			d.applyChatMenuAction(ctx, item, "close", &bounds)
		}
		card := n.Local(row, "chat-details", func() u.HoverCardState { return u.HoverCardState{} })
		d.sidebarChatDetails(ctx, card, row, item)
		if row.FocusWithin() {
			d.sidebarChats.focused = item.Key()
		} else if d.sidebarChats.focused == item.Key() {
			d.sidebarChats.focused = ""
		}
		if button.Clicked() {
			d.openSidebarChat(item)
		}
	})
}

// sidebarChatOrigin names where a Chat runs when that is not the Project's
// main Worktree on this computer: a linked Worktree's branch and an SSH host.
func (d *desktop) sidebarChatOrigin(worktree string) (branch, host string) {
	project := d.projectForWorktree(worktree)
	if project == nil || project.Standalone() {
		return "", ""
	}
	for _, w := range project.Worktrees {
		if w.ID != worktree {
			continue
		}
		if !w.IsMainWorktree {
			branch = worktreeName(w)
			if w.Branch != nil && *w.Branch != "" {
				branch = *w.Branch
			}
		}
		if binding := worktreeBinding(*project, w); binding != nil && binding.Host.Kind == "ssh" && binding.Label != nil {
			host = *binding.Label
		}
		break
	}
	return branch, host
}

// virtualSidebarChatRows shares the main Sidebar viewport; invisible history
// uses spans so scrolling a Worktree never introduces a nested scroll area.
func (d *desktop) virtualSidebarChatRows(ctx *n.Context, list n.Element, rows []c.ChatSummary, keepDepartureSlot bool, selection sidebarAgentSelection, layer *sidebarProjectLayer) {
	s := &d.sidebarChats
	bounds, view := list.Bounds(), s.viewport
	prior := n.Local(list, "history-anchor", func() sidebarHistoryAnchor { return sidebarHistoryAnchor{} })
	const pitch = 30
	const overscan = pitch * 5
	y := bounds.Y + 2
	start, count := 0, 0
	flush := func() {
		if count > 0 {
			n.Box(ctx.Key("chat-gap:" + rows[start].Key())).Height(float32(count*pitch - 2)).Shrink(0).AccessHidden(true)
			count = 0
		}
	}
	for i, item := range rows {
		key := item.Key()
		menu := d.sidebarChatActions.menus[key]
		anchored := "chat:"+key == s.anchor.key && s.anchor.offset == s.scroll.Y
		if anchored {
			// Bounds belong to the previous layout. Read the moved row on
			// the next frame even when reduced motion disables transitions.
			if prior.key != key || prior.index != i {
				ctx.AnimationFrame()
			}
			*prior = sidebarHistoryAnchor{key: key, index: i}
		}
		protected := anchored || key == s.focused || menu != nil && menu.Open || d.sidebarChatActions.pending[key] != nil
		if !protected && bounds.W > 0 && view.H > 0 && (y+pitch < view.Y-overscan || y > view.Y+view.H+overscan) {
			if count == 0 {
				start = i
			}
			count++
		} else {
			flush()
			d.sidebarChatRow(ctx, item, false, keepDepartureSlot, selection.matches(item), layer)
		}
		y += pitch
	}
	flush()
}

type sidebarAgentSelection struct{ worktree, tab, kind, thread string }

// sidebarSelection names the Chat or Terminal session the presented view
// belongs to, whichever of its Tabs is active. It is resolved once so sorting
// and painting rows can share it.
func sidebarSelection(session *c.ChatView) sidebarAgentSelection {
	if session == nil || session.IsBlankView() {
		return sidebarAgentSelection{}
	}
	terminal, isTerminal := session.TerminalViewTab()
	for _, item := range session.Tabs {
		switch tab := item.(type) {
		case *c.TerminalTab:
			if isTerminal && tab.ID == terminal {
				return sidebarAgentSelection{worktree: session.WorktreeID, tab: tab.ID, kind: "terminal"}
			}
		case *c.ChatTab:
			if !isTerminal {
				return sidebarAgentSelection{worktree: session.WorktreeID, tab: tab.ID, kind: "chat", thread: tab.ThreadID}
			}
		}
	}
	return sidebarAgentSelection{}
}

func (s sidebarAgentSelection) matches(item c.ChatSummary) bool {
	return s.kind != "" && s.worktree == item.WorktreeID && item.TabID != nil && s.tab == *item.TabID &&
		s.kind == item.Kind && (s.kind == "terminal" || s.thread == item.ThreadID)
}

func (d *desktop) sidebarChatMark(ctx *n.Context, item c.ChatSummary, showSource bool) n.Element {
	base := func() n.Element { return n.Icon(ctx, icons.Get("AiBrain03Icon", false)) }
	if item.Kind == "terminal" {
		base = func() n.Element { return n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)) }
	}
	if item.ProviderKind != nil {
		switch *item.ProviderKind {
		case "codex", "claude", "opencode", "pi":
			base = func() n.Element { return assets.ProviderLogo(ctx, *item.ProviderKind, d.theme.Tokens.Dark) }
		}
	}
	badge := ""
	if showSource {
		badge = item.Kind
	}
	return d.sidebarBadgedIcon(ctx, base, badge, "")
}

var sidebarActivityPriority = []string{
	"waiting-permission", "waiting-input", "plan-ready", "failed", "interrupted",
	"working", "connecting", "done", "unknown", "idle",
}

type sidebarCompactGroups struct {
	keys         map[string][]string
	overflow     string
	selectedChat string
}

func (d *desktop) compactSidebarChats(ctx *n.Context, rows []c.ChatSummary, selection sidebarAgentSelection, layer *sidebarProjectLayer) {
	if len(rows) == 0 {
		return
	}
	t := d.theme
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(a, b c.ChatSummary) int {
		selected := selection.matches(a)
		if selected == selection.matches(b) {
			return 0
		}
		if selected {
			return -1
		}
		return 1
	})
	current := map[string][]string{}
	byKey := make(map[string]c.ChatSummary, len(rows))
	selectedChat := ""
	for _, item := range ordered {
		activity := d.sidebarVisibleActivity(item)
		key := item.Key()
		if item.Kind == "chat" {
			selected := selection.matches(item)
			if selected {
				selectedChat = key
			}
			if activity == "" || activity == "idle" {
				if !selected {
					continue
				}
				activity = "idle"
			}
		}
		byKey[key] = item
		current[activity] = append(current[activity], key)
	}
	if len(byKey) == 0 {
		return
	}
	scroll := n.ScrollHorizontal(ctx).FillWidth().Scrollbars(ctx.Preferences().ScrollbarMode != n.ScrollbarDefault)
	if layer != nil {
		layer.clip = scroll.Bounds()
	}
	state := n.Local(scroll, "compact-agent-groups", func() sidebarCompactGroups { return sidebarCompactGroups{} })
	held := scroll.Hovered() || scroll.FocusWithin() || state.overflow != ""
	if !held || state.keys == nil || state.selectedChat != selectedChat {
		state.keys = current
	}
	state.selectedChat = selectedChat
	if state.overflow != "" {
		count := 0
		for _, key := range state.keys[state.overflow] {
			if _, ok := byKey[key]; ok {
				count++
			}
		}
		if count <= 3 {
			state.overflow = ""
			state.keys = current
		}
	}
	scroll.Children(func() {
		n.Row(ctx).Gap(6).Padding(2, 0, 6, 16).AlignItems(n.Center).Children(func() {
			for _, activity := range sidebarActivityPriority {
				var entries []c.ChatSummary
				for _, key := range state.keys[activity] {
					if item, ok := byKey[key]; ok {
						entries = append(entries, item)
					}
				}
				if len(entries) == 0 {
					continue
				}
				indicator := "idle"
				for _, status := range sidebarActivityPriority {
					if slices.ContainsFunc(entries, func(item c.ChatSummary) bool { return d.sidebarVisibleActivity(item) == status }) {
						indicator = status
						break
					}
				}
				n.Row(ctx.Key(activity)).Radius(u.RadiusSM).Gap(6).Background(t.Tokens.Color("sidebar-accent").Alpha(.3)).Padding(2, 4).AlignItems(n.Center).Children(func() {
					d.sidebarAgentActivity(ctx, indicator, false)
					n.Row(ctx).Gap(-4).AlignItems(n.Center).Children(func() {
						for _, item := range entries[:min(3, len(entries))] {
							selected := selection.matches(item)
							var icon n.Element
							b := t.SidebarMenuButton(ctx.Key(item.Key()), item.Title, selected, false, func() {
								icon = d.sidebarChatMark(ctx, item, true)
							}).Size(24, 24).Padding(0).Justify(n.Center).Radius(u.RadiusSM)
							if !selected && !b.Hovered() {
								b.Background(t.Tokens.Color("sidebar"))
							}
							b.Border(1, t.Tokens.Color("border"))
							layer.capture(item, icon, b, selected)
							if !layer.interactive() {
								continue
							}
							card := n.Local(b, "chat-details", func() u.HoverCardState { return u.HoverCardState{} })
							d.sidebarChatDetails(ctx, card, b, item)
							if b.Clicked() {
								d.openSidebarChat(item)
							}
							d.sidebarChatMenu(ctx, b, item, b.Bounds(), false)
						}
					})
					if len(entries) > 3 {
						button := t.Button(ctx, u.ButtonOptions{Label: "+" + strconv.Itoa(len(entries)-3), Variant: u.ButtonGhost, Size: "sm"}).Label(d.tr.NavigationShowAgentGroup(len(entries)))
						if !layer.interactive() {
							state.overflow = ""
							return
						}
						open := state.overflow == activity
						if button.Clicked() {
							open = !open
						}
						button.Expanded(open).HasPopup(n.PopupDialog)
						n.PopoverBase(ctx, button, &open, func(panel n.Element) {
							t.PopoverSurface(ctx, panel, u.RadiusXL)
							panel.AttachTo(button, n.AnchorTopRight, n.AnchorTopLeft).MarginStart(u.PopupTriggerGap).Width(288).MaxHeight(320).Padding(4).Children(func() {
								n.Scroll(ctx).FillWidth().MaxHeight(308).Children(func() {
									n.Column(ctx).FillWidth().Gap(2).Children(func() {
										for _, item := range entries {
											d.sidebarChatRow(ctx, item, false, false, selection.matches(item), nil)
										}
									})
								})
							})
						})
						if open && !d.sidebarNavigating {
							state.overflow = activity
						} else if state.overflow == activity {
							state.overflow = ""
						}
					}
				})
			}
		})
	})
}

func (d *desktop) sidebarChatDetails(ctx *n.Context, state *u.HoverCardState, anchor n.Element, item c.ChatSummary) {
	t, tr := d.theme, d.tr
	source, sourceIcon := tr.NavigationAgentSourceChat(), "Chat01Icon"
	if item.Kind == "terminal" {
		source, sourceIcon = tr.NavigationAgentSourceTerminal(), "ComputerTerminal01Icon"
	}
	menu := d.sidebarChatActions.menus[item.Key()]
	t.HoverCard(ctx, state, anchor, nil, u.HoverCardOptions{Label: item.Title, Width: 320, Side: u.SheetRight, SideOffset: 8, OpenDelay: 250 * time.Millisecond, CloseDelay: 100 * time.Millisecond, Suppressed: d.sidebarNavigating || menu != nil && menu.Open}, func(panel n.Element) {
		panel.Column().Gap(10).Children(func() {
			n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
				n.Text(ctx, item.Title).Wrap().Grow(1).MinWidth(0).Selectable()
				n.Row(ctx).Gap(4).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Icon(ctx, icons.Get(sourceIcon, false)).Size(14, 14)
					n.Text(ctx, source)
				})
			})
			provider, model := tr.NavigationAgentProviderUnknown(), tr.NavigationAgentModelUnknown()
			if item.ProviderKind != nil {
				switch *item.ProviderKind {
				case "codex":
					provider = "Codex"
				case "claude":
					provider = "Claude"
				case "opencode":
					provider = "OpenCode"
				case "pi":
					provider = "Pi"
				}
			}
			if item.ProviderInstanceID != nil {
				for _, entry := range d.chat.catalog {
					if entry.InstanceID == *item.ProviderInstanceID {
						provider = entry.DisplayName
						break
					}
				}
			}
			if item.ModelID != nil {
				model = *item.ModelID
			}
			n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				d.sidebarChatMark(ctx, item, false)
				n.Text(ctx, provider+" · "+model).Grow(1).MinWidth(0).Wrap().Selectable()
			})
			branch, host := d.sidebarChatOrigin(item.WorktreeID)
			for _, origin := range []struct{ icon, name string }{{"ServerStack01Icon", host}, {"GitBranchIcon", branch}} {
				if origin.name == "" {
					continue
				}
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Icon(ctx, icons.Get(origin.icon, false)).Size(14, 14).Shrink(0).AccessHidden(true)
					n.Text(ctx, origin.name).Grow(1).MinWidth(0).Wrap().Selectable()
				})
			}
			activity := d.sidebarVisibleActivity(item)
			if activity != "idle" || item.LastResponseAt != nil {
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					d.sidebarAgentActivity(ctx, activity, true)
					n.Box(ctx).Grow(1)
					if item.LastResponseAt != nil {
						if stamp, err := time.Parse(time.RFC3339Nano, *item.LastResponseAt); err == nil {
							text := n.Text(ctx, intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Date: intl.MediumStyle})).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
							t.Tooltip(ctx, text, intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Date: intl.MediumStyle, Time: intl.MediumStyle}))
						}
					}
				})
			}
		})
	})
}

func (d *desktop) sidebarChatRelativeTime(stamp, now time.Time) string {
	minutes := max(0, int(now.Sub(stamp)/time.Minute))
	switch {
	case minutes < 1:
		return d.tr.NavigationAgentTimeJustNow()
	case minutes < 60:
		return d.tr.NavigationAgentTimeMinutes(minutes)
	case minutes < 1440:
		return d.tr.NavigationAgentTimeHours(minutes / 60)
	default:
		return d.tr.NavigationAgentTimeDays(minutes / 1440)
	}
}

// sidebarChatMetaGap is the SidebarMenuButton gap before the meta slot.
const sidebarChatMetaGap float32 = 8

// sidebarChatArchiveSlot is the room the hover archive button needs inside the
// row button: its 24pt width plus 4pt inset, less the button's end padding.
const sidebarChatArchiveSlot float32 = 22

// Status changes replace the icon immediately. Only archive hover/focus fades the metadata.
func (d *desktop) sidebarChatMeta(ctx *n.Context, item c.ChatSummary, showArchive bool) {
	t := d.theme
	activity := d.sidebarVisibleActivity(item)
	stamp := ""
	if item.LastResponseAt != nil {
		if at, err := time.Parse(time.RFC3339Nano, *item.LastResponseAt); err == nil {
			stamp = d.sidebarChatRelativeTime(at, ctx.Now())
		}
	}
	if activity == "idle" && stamp == "" && !showArchive {
		return
	}
	meta := n.Row(ctx.Key("chat-meta")).Shrink(0).Gap(sidebarChatMetaGap).AlignItems(n.Center).Justify(n.End)
	opacity := float32(1)
	if showArchive {
		meta.MinWidth(sidebarChatArchiveSlot)
		opacity = 0
	}
	meta.Opacity(meta.AnimateTo("archive-hover", opacity, t.Tokens.Animation("motion-base", "easing-standard"))).Children(func() {
		if stamp != "" {
			n.Text(ctx, stamp).Shrink(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		}
		d.sidebarAgentActivity(ctx, activity, false)
	})
}
