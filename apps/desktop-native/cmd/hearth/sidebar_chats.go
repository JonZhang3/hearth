package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

const sidebarHistoryPage = 8

type sidebarChatState struct {
	scroll             n.ScrollState
	viewport           n.Rect
	anchor, nextAnchor sidebarScrollAnchor
	anchorLayoutY      *float32
	layoutScrollY      float32
	focused            string
	workspaces         map[string]*sidebarChatHistory
	active             map[string]c.WorkspaceAgentSummary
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
	items                  []c.WorkspaceAgentSummary
	next                   *c.AgentHistoryCursor
	loaded, loading, stale bool
	limit                  int
	err                    error
	footerAction           string
	retryPage              bool
	refresh                *time.Timer
}

func (d *desktop) mountSidebarChats() func() {
	s := &d.sidebarChats
	s.active = map[string]c.WorkspaceAgentSummary{}
	s.activeSeq = map[string]uint64{}
	s.workspaces = map[string]*sidebarChatHistory{}
	ctx, cancel := context.WithCancel(context.Background())
	s.lifetime = ctx
	s.receipts = map[string]string{}
	unsubscribe := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		event := envelope.Event.AgentNavigation
		if event == nil {
			return
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			for _, change := range event.Changes {
				workspace := change.WorkspaceID
				switch change.Operation {
				case "upsert":
					key := change.Summary.Key()
					if envelope.Sequence >= s.activeSeq[key] {
						s.activeSeq[key] = envelope.Sequence
						if *change.Active {
							s.active[key] = *change.Summary
						} else {
							delete(s.active, key)
						}
					}
					workspace = change.Summary.WorkspaceID
				case "remove":
					s.activeSeq[change.Key] = envelope.Sequence
					delete(s.active, change.Key)
					delete(s.receipts, change.Key)
					if history := s.workspaces[workspace]; history != nil {
						history.items = slices.DeleteFunc(history.items, func(item c.WorkspaceAgentSummary) bool {
							return item.Key() == change.Key
						})
					}
				case "invalidate":
					s.snapshotDirty = true
					d.loadSidebarAgentSnapshot()
					for key, item := range s.active {
						if item.WorkspaceID == workspace {
							s.activeSeq[key] = envelope.Sequence
							delete(s.active, key)
						}
					}
				}
				d.invalidateSidebarHistory(workspace)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
	d.loadSidebarAgentSnapshot()
	return func() {
		cancel()
		unsubscribe()
		for _, history := range s.workspaces {
			if history.refresh != nil {
				history.refresh.Stop()
			}
		}
	}
}

func (d *desktop) loadSidebarAgentSnapshot() {
	s := &d.sidebarChats
	if s.snapshotLoading || s.lifetime == nil {
		return
	}
	s.snapshotLoading, s.snapshotDirty, s.snapshotErr = true, false, nil
	generation := s.snapshotGeneration
	go func() {
		snapshot, err := d.client.AgentSnapshot(s.lifetime)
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
					if d.projectForWorkspace(item.WorkspaceID) == nil {
						continue
					}
					if key := item.Key(); s.activeSeq[key] <= snapshot.Sequence {
						s.active[key] = item
						s.activeSeq[key] = snapshot.Sequence
					}
				}
			}
			if s.snapshotDirty {
				d.loadSidebarAgentSnapshot()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) forgetSidebarWorkspaceAgents(workspace string) {
	state := &d.sidebarChats
	if history := state.workspaces[workspace]; history != nil && history.refresh != nil {
		history.refresh.Stop()
	}
	delete(state.workspaces, workspace)
	for key, summary := range state.active {
		if summary.WorkspaceID == workspace {
			delete(state.active, key)
			delete(state.receipts, key)
		}
	}
}

func (d *desktop) invalidateSidebarHistory(workspace string) {
	h := d.sidebarChats.workspaces[workspace]
	if h == nil {
		return
	}
	h.stale = true
	if h.refresh == nil {
		h.refresh = time.AfterFunc(100*time.Millisecond, func() {
			mygo.RunOnMain(func() {
				h.refresh = nil
				if d.sidebarChats.workspaces[workspace] != h {
					return
				}
				if h.stale && !h.loading && !d.collapsedWorkspaces[workspace] && d.sidebarHistoryCanLoad(workspace) {
					d.loadSidebarHistory(workspace, h, false)
				}
			})
		})
	}
}

func (d *desktop) loadSidebarHistory(workspace string, h *sidebarChatHistory, appendPage bool) {
	if h.loading {
		return
	}
	appendPage = appendPage && !h.stale
	h.loading, h.stale, h.err = true, false, nil
	cursor, limit := h.next, h.limit
	if !appendPage {
		cursor = nil
	}
	ctx := d.sidebarChats.lifetime
	go func() {
		var all []c.WorkspaceAgentSummary
		var err error
		for {
			var result c.AgentHistoryResult
			result, err = d.client.AgentHistory(ctx, c.AgentHistoryRead{WorkspaceID: workspace, Cursor: cursor})
			if err != nil {
				break
			}
			all = append(all, result.Items...)
			cursor = result.NextCursor
			if appendPage || cursor == nil || len(all) >= limit {
				break
			}
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.sidebarChats.workspaces[workspace] != h {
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
				h.next, h.loaded = cursor, true
			}
			if h.stale {
				d.invalidateSidebarHistory(workspace)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) expandSidebarHistory(workspace string, h *sidebarChatHistory, label string) {
	if h.err == nil && !h.stale && len(h.items) > h.limit {
		h.limit += sidebarHistoryPage
		return
	}
	h.footerAction = label
	d.loadSidebarHistory(workspace, h, h.err == nil || h.retryPage)
}

// A background SSH row must not start authentication for another Workspace.
func (d *desktop) sidebarHistoryCanLoad(workspace string) bool {
	if d.data == nil || d.data.Session != nil && d.data.Session.WorkspaceID == workspace {
		return true
	}
	for _, project := range d.data.Projects {
		for _, candidate := range project.Workspaces {
			if candidate.ID == workspace {
				binding := workspaceBinding(project, candidate)
				return binding == nil || binding.Host.Kind != "ssh"
			}
		}
	}
	return true
}

func (d *desktop) workspaceChatRows(ctx *n.Context, workspace string, expanded bool) {
	s, t, tr := &d.sidebarChats, d.theme, d.tr
	canLoad := expanded && d.sidebarHistoryCanLoad(workspace)
	h := s.workspaces[workspace]
	if expanded && h == nil {
		h = &sidebarChatHistory{limit: sidebarHistoryPage}
		s.workspaces[workspace] = h
	}
	if canLoad && !h.loading && (h.stale || !h.loaded && h.err == nil) {
		d.loadSidebarHistory(workspace, h, false)
	}
	items := map[string]c.WorkspaceAgentSummary{}
	if expanded {
		for i, item := range h.items {
			if i >= h.limit {
				break
			}
			items[item.Key()] = item
		}
	}
	for key, item := range s.active {
		if item.WorkspaceID == workspace {
			previous := items[key]
			if previous.Sequence == nil || item.Sequence == nil || *item.Sequence >= *previous.Sequence {
				items[key] = item
			}
		}
	}
	for _, item := range d.sidebarTerminalRows(workspace) {
		items[item.Key()] = item
	}
	for key, fx := range d.sidebarChatActions.pending {
		if fx.item.WorkspaceID == workspace && (expanded || fx.item.TabID != nil) && (fx.settled.IsZero() || fx.success) {
			items[key] = fx.item
		}
	}
	rows := make([]c.WorkspaceAgentSummary, 0, len(items))
	for _, item := range items {
		if item.ReadOnly && d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == workspace {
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
	slices.SortFunc(rows, func(a, b c.WorkspaceAgentSummary) int {
		if cmp := strings.Compare(b.SortAt, a.SortAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(b.Key(), a.Key())
	})
	if !expanded {
		d.compactSidebarChats(ctx, rows)
		return
	}
	if !canLoad && !h.loaded && len(rows) == 0 {
		return
	}
	canExpand := len(h.items) > h.limit || h.next != nil
	footer := canExpand || h.err != nil || h.limit > sidebarHistoryPage || h.footerAction != ""
	// The final row's ghost is painted separately. Keep its layout slot
	// until the RPC settles, then replace it with the empty state directly.
	empty := len(rows) == 0 && !footer
	if len(rows) == 1 && !footer {
		if fx := d.sidebarChatActions.pending[rows[0].Key()]; fx != nil {
			empty = fx.success
		}
	}
	list := n.Column(ctx).FillWidth().Padding(2, 6, 6, 16).Gap(2)
	if empty {
		list.Padding(2, 0, 6, 0)
	}
	list.Children(func() {
		if empty {
			loading := h.loading && !h.loaded
			label := tr.NavigationNoAgents()
			if loading {
				label = tr.NavigationLoadingAgents()
			}
			n.Row(ctx.Key("empty-history")).Role(n.RoleStatus).FillWidth().MinHeight(32).MarginX(16).Padding(8, 12).
				Gap(8).Justify(n.Center).AlignItems(n.Center).FontSize(t.UIFontSize - 2).
				TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				if loading {
					t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
				}
				n.Text(ctx, label).TextAlign(n.Center)
			})
		} else {
			d.virtualSidebarChatRows(ctx, list, rows, !footer && len(rows) == 1)
		}
		if footer {
			n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
				if canExpand || h.err != nil || h.footerAction != "" {
					label := tr.NavigationExpandAgents()
					if h.err != nil {
						label = tr.NavigationRetryAgents()
					}
					showProgress := h.footerAction != ""
					if showProgress {
						label = h.footerAction
					}
					if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: h.loading || !canLoad, Children: func() {
						if showProgress {
							t.Spinner(ctx, label).Size(14, 14).Shrink(0).AccessHidden(true)
						}
						n.Text(ctx, label).FontWeight(400).SingleLine()
					}}).Clicked() {
						d.expandSidebarHistory(workspace, h, label)
					}
				}
				n.Box(ctx).Grow(1)
				if h.limit > sidebarHistoryPage && t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCollapseAgents(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
					n.Icon(ctx, icons.Get("ArrowUp01Icon", false)).Size(14, 14)
				}}).Clicked() {
					h.limit = sidebarHistoryPage
				}
			})
		}
	})
}

func (d *desktop) sidebarChatRow(ctx *n.Context, item c.WorkspaceAgentSummary, compact, keepDepartureSlot bool) {
	t := d.theme
	selected := d.sidebarChatSelected(item)
	row := n.Row(ctx).Key(item.Key()).FillWidth().Height(28).Radius(10).AlignItems(n.Center)
	if fx := d.sidebarChatActions.pending[item.Key()]; fx != nil {
		elapsed := float32(time.Since(fx.began).Seconds())
		failed := !fx.settled.IsZero() && !fx.success
		if failed && elapsed >= fx.duration() && (fx.reduced) {
			p := min(1, min((elapsed-fx.duration())/fx.returnDuration(), float32(time.Since(fx.settled).Seconds())/fx.returnDuration()))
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
	if !compact {
		bounds := row.Bounds()
		d.sidebarChats.captureSidebarAnchor("chat:"+item.Key(), bounds)
		if bounds.W == 0 && d.sidebarChats.viewport.H > 0 {
			ctx.AnimationFrame()
		}
	}
	row.Children(func() {
		canArchive := !compact && item.CanArchive != nil && *item.CanArchive
		showArchive := canArchive && (row.Hovered() || row.FocusWithin())
		button := t.SidebarMenuButton(ctx, item.Title, selected, d.sidebarMutationBusy(), func() {
			d.sidebarChatMark(ctx, item, true)
			if !compact {
				n.Text(ctx, item.Title).Grow(1).MinWidth(0).SingleLine()
			}
			if !compact {
				meta := n.Row(ctx).MinWidth(48).Shrink(0).Gap(8).AlignItems(n.Center).Justify(n.End)
				opacity := float32(1)
				if showArchive {
					opacity = 0
				}
				meta.Opacity(meta.AnimateTo("chat-meta", opacity, t.Tokens.Animation("motion-base", "easing-standard"))).Children(func() {
					if item.LastResponseAt != nil {
						if stamp, err := time.Parse(time.RFC3339Nano, *item.LastResponseAt); err == nil {
							n.Text(ctx, d.sidebarChatRelativeTime(stamp, ctx.Now())).FontSize(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
						}
					}
					d.sidebarAgentActivity(ctx, d.sidebarVisibleActivity(item), false)
				})
			}
		}).Grow(1).Width(0).Height(28).FontWeight(400).Padding(0, 6, 0, 10)
		if !selected && !row.Hovered() {
			button.TextColor(t.Tokens.Color("muted-foreground"))
		}
		archive := false
		if canArchive {
			archiveButton := t.Button(ctx, u.ButtonOptions{Label: d.tr.NavigationArchiveChat(), Variant: u.ButtonGhost, Size: "icon", Disabled: d.sidebarMutationBusy(), Children: func() {
				n.Icon(ctx, icons.Get("Archive02Icon", false)).Size(14, 14)
			}}).Absolute().Right(4).Top(2).Size(24, 24)
			visible := showArchive || archiveButton.FocusVisible()
			target := float32(0)
			if visible {
				target = 1
			}
			archiveButton.Opacity(archiveButton.AnimateTo("chat-archive", target, t.Tokens.Animation("motion-base", "easing-standard"))).
				HitTest(func(float32, float32, n.Rect) bool { return visible })
			t.TooltipWithOptions(ctx, archiveButton, d.tr.NavigationArchiveChat(), u.TooltipOptions{SideOffset: 6})
			archive = archiveButton.Clicked()
		}
		d.sidebarChatMenu(ctx, button, item, row.Bounds(), archive)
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

// virtualSidebarChatRows shares the main Sidebar viewport; invisible history
// uses spans so scrolling a Workspace never introduces a nested scroll area.
func (d *desktop) virtualSidebarChatRows(ctx *n.Context, list n.Element, rows []c.WorkspaceAgentSummary, keepDepartureSlot bool) {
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
			d.sidebarChatRow(ctx, item, false, keepDepartureSlot)
		}
		y += pitch
	}
	flush()
}

func (d *desktop) sidebarChatSelected(item c.WorkspaceAgentSummary) bool {
	session := d.data.Session
	active := mainWorkspaceActiveTab(session)
	if active == nil || session.WorkspaceID != item.WorkspaceID || item.TabID == nil || *active != *item.TabID {
		return false
	}
	return slices.ContainsFunc(session.Tabs, func(tab c.WorkspaceTab) bool {
		if item.Kind == "terminal" {
			terminal, ok := tab.(*c.TerminalTab)
			return ok && terminal.ID == *item.TabID
		}
		chat, ok := tab.(*c.ChatTab)
		return ok && chat.ID == *item.TabID && chat.ThreadID == item.ThreadID
	})
}

func (d *desktop) sidebarChatMark(ctx *n.Context, item c.WorkspaceAgentSummary, showSource bool) {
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
	d.sidebarBadgedIcon(ctx, base, badge, "")
}

var sidebarActivityPriority = []string{
	"waiting-permission", "waiting-input", "plan-ready", "failed", "interrupted",
	"working", "connecting", "done", "unknown", "idle",
}

type sidebarCompactGroups struct {
	keys     map[string][]string
	overflow string
}

func (d *desktop) compactSidebarChats(ctx *n.Context, rows []c.WorkspaceAgentSummary) {
	if len(rows) == 0 {
		return
	}
	t := d.theme
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(a, b c.WorkspaceAgentSummary) int {
		if d.sidebarChatSelected(a) == d.sidebarChatSelected(b) {
			return 0
		}
		if d.sidebarChatSelected(a) {
			return -1
		}
		return 1
	})
	current := map[string][]string{}
	byKey := make(map[string]c.WorkspaceAgentSummary, len(rows))
	for _, item := range ordered {
		key := item.Key()
		byKey[key] = item
		activity := d.sidebarVisibleActivity(item)
		current[activity] = append(current[activity], key)
	}
	scroll := n.ScrollHorizontal(ctx).FillWidth().Scrollbars(false)
	state := n.Local(scroll, "compact-agent-groups", func() sidebarCompactGroups { return sidebarCompactGroups{} })
	held := scroll.Hovered() || scroll.FocusWithin() || state.overflow != ""
	if !held || state.keys == nil {
		state.keys = current
	}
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
		n.Row(ctx).Gap(6).Padding(2, 6, 6, 16).AlignItems(n.Center).Children(func() {
			for _, activity := range sidebarActivityPriority {
				var entries []c.WorkspaceAgentSummary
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
					if slices.ContainsFunc(entries, func(item c.WorkspaceAgentSummary) bool { return d.sidebarVisibleActivity(item) == status }) {
						indicator = status
						break
					}
				}
				n.Row(ctx.Key(activity)).Radius(6).Gap(6).Background(t.Tokens.Color("sidebar-accent").Alpha(.3)).Padding(2, 4).AlignItems(n.Center).Children(func() {
					d.sidebarAgentActivity(ctx, indicator, false)
					n.Row(ctx).Gap(-4).AlignItems(n.Center).Children(func() {
						for _, item := range entries[:min(3, len(entries))] {
							b := t.SidebarMenuButton(ctx.Key(item.Key()), item.Title, d.sidebarChatSelected(item), false, func() { d.sidebarChatMark(ctx, item, true) }).Size(24, 24).Padding(0).Justify(n.Center).Radius(4)
							if !d.sidebarChatSelected(item) && !b.Hovered() {
								b.Background(t.Tokens.Color("sidebar"))
							}
							b.Border(1, t.Tokens.Color("border"))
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
						open := state.overflow == activity
						if button.Clicked() {
							open = !open
						}
						button.Expanded(open).HasPopup(n.PopupDialog)
						n.PopoverBase(ctx, button, &open, func(panel n.Element) {
							panel.AttachTo(button, n.AnchorTopRight, n.AnchorTopLeft).MarginStart(4).Width(288).MaxHeight(320).Radius(10).Padding(4).Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge")).Children(func() {
								n.Scroll(ctx).FillWidth().MaxHeight(308).Children(func() {
									n.Column(ctx).FillWidth().Gap(2).Children(func() {
										for _, item := range entries {
											d.sidebarChatRow(ctx, item, false, false)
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

func (d *desktop) sidebarChatDetails(ctx *n.Context, state *u.HoverCardState, anchor n.Element, item c.WorkspaceAgentSummary) {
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
			activity := d.sidebarVisibleActivity(item)
			if activity != "idle" || item.LastResponseAt != nil {
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					d.sidebarAgentActivity(ctx, activity, true)
					n.Box(ctx).Grow(1)
					if item.LastResponseAt != nil {
						if stamp, err := time.Parse(time.RFC3339Nano, *item.LastResponseAt); err == nil {
							text := n.Text(ctx, intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Date: intl.MediumStyle})).FontSize(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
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

func sidebarCalendarTime(locale string, stamp, now time.Time) string {
	stamp, now = stamp.Local(), now.Local()
	sameDay := func(left, right time.Time) bool {
		return left.Year() == right.Year() && left.YearDay() == right.YearDay()
	}
	var day string
	switch {
	case sameDay(stamp, now):
		day = intl.FormatRelativeTime(locale, 0, intl.RelativeDay, intl.RelativeTimeOptions{Auto: true})
	case sameDay(stamp, now.AddDate(0, 0, -1)):
		day = intl.FormatRelativeTime(locale, -1, intl.RelativeDay, intl.RelativeTimeOptions{Auto: true})
	default:
		skeleton := "MMMd"
		if stamp.Year() != now.Year() {
			skeleton = "yMMMd"
		}
		day = intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: skeleton})
	}
	return day + " " + intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: "Hm"})
}
