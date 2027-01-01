package main

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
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
func (d *desktop) sidebarBlock(element n.Element, key string, minimum float32, keep bool, render func()) {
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
			history.remove(func(item c.ChatSummary) bool { return item.Key() == change.Key })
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
		history.remove(func(item c.ChatSummary) bool { return item.WorktreeID == worktree })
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

// projectChatRows lists the Chats and Terminal agents of every Worktree in a
// Project. Collapsed Projects group agents by activity and keep the current Chat visible.
func (d *desktop) projectChatRows(ctx *n.Context, project c.ProjectWithWorktrees, expanded bool, selection sidebarAgentSelection, layer *sidebarProjectLayer) {
	s, t, tr := &d.sidebarChats, d.theme, d.tr
	id := project.Project.ID
	h := s.projects[id]
	if expanded && h == nil {
		h = &sidebarChatHistory{limit: sidebarHistoryPage}
		s.projects[id] = h
	}
	rows := d.sidebarProjectRows(project, h, expanded)
	if expanded {
		h.present(rows)
	}
	if layer.interactive() && expanded && h.refresh == nil {
		d.readSidebarHistory(project, h)
	}
	if !expanded {
		d.compactSidebarChats(ctx, rows, selection, layer)
		return
	}
	if len(rows) == 0 && !h.listsChats() {
		return
	}
	expand, retry, collapse := tr.NavigationExpandAgents(), tr.NavigationRetryAgents(), tr.NavigationCollapseAgents()
	canExpand := h.more() || h.footerAction == expand
	canRetry := h.footerAction == retry || slices.ContainsFunc(h.sources, d.retriesSidebarSource)
	canCollapse := min(h.limit, len(h.items)) > sidebarHistoryPage
	footer := canExpand || canRetry || canCollapse
	// The final row's ghost is painted separately. Keep its layout slot
	// until the RPC settles, then replace it with the empty state directly.
	empty := len(rows) == 0 && !footer
	if main := d.projectChatWorktree(project); len(rows) == 0 && !canExpand && main != nil && d.sshOutOfReach(main.ID) &&
		(h.failed() || d.sshAuth.connections[d.worktreeSSHProfile(main.ID)].Recovering) {
		n.Column(ctx).FillWidth().Padding(2, 0, 6, 0).Children(func() {
			d.sidebarGroupEmpty(ctx.Key("host-out-of-reach"), tr.RemoteHostOfflineChats(), false)
		})
		return
	}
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
			loading := h.waiting()
			label := tr.NavigationNoAgents()
			if loading {
				label = tr.NavigationLoadingAgents()
			}
			d.sidebarGroupEmpty(ctx.Key("empty-history"), label, loading)
		} else {
			d.virtualSidebarChatRows(ctx, list, rows, !footer && len(rows) == 1, selection, layer)
		}
		if footer {
			row := n.Row(ctx).FillWidth().AlignItems(n.Center)
			if bare {
				row.MinHeight(32).Justify(n.Center)
			}
			row.Children(func() {
				action := func(label, icon string, run func(string, *sidebarChatHistory, string)) {
					showProgress := h.footerAction == label
					button := t.Button(ctx.Key(label), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", InlineStart: showProgress || icon != "", Disabled: h.footerAction != "" && label != collapse, Children: func() {
						if showProgress {
							t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
						} else if icon != "" {
							n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).Shrink(0).AccessHidden(true)
						}
						n.Text(ctx, label).FontWeight(400).SingleLine()
					}})
					// Quieter than the Chats above, like the headings of the groups.
					if !button.Hovered() && !button.FocusVisible() {
						button.TextColor(t.Tokens.Color("faint-foreground"))
					}
					if button.Clicked() && layer.interactive() {
						run(id, h, label)
					}
				}
				if canExpand {
					action(expand, "", d.expandSidebarHistory)
				}
				if canRetry {
					action(retry, "RefreshIcon", d.retrySidebarHistory)
				}
				if canCollapse && !bare {
					action(collapse, "", func(string, *sidebarChatHistory, string) { h.limit = sidebarHistoryPage })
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
		// A child agent at work is shown in the Chat that gave it the work.
		if owned[item.WorktreeID] && (item.ParentThreadID == nil || item.TabID != nil) {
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
		case "codex", "claude", "opencode", "pi", "antigravity", "grok":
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
				case "antigravity":
					provider = "Antigravity"
				case "grok":
					provider = "Grok Build"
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
			for _, origin := range []struct{ icon, name string }{{d.hostIcon(d.worktreeSSHProfile(item.WorktreeID)), host}, {"GitBranchIcon", branch}} {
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
