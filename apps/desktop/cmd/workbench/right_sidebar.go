package main

import (
	"context"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

// rightSidebarState is the desktop-owned presentation of the presented view's
// right Sidebar. Visibility, width, and tools are per view in the session.
type rightSidebarState struct {
	// content marks that the Sidebar shows a Tab, which has its own width,
	// rather than a tool or the launcher. regrouped marks the build that
	// first shows the other kind.
	content, regrouped bool
	// resizing holds the pointer width until the drag ends and is persisted.
	resizing bool
	width    float32
	// panelWidth keeps the expanded width while the Sidebar animates closed.
	panelWidth float32
	tools      *u.MorphingTabsView
	// cause and target are what the last build resolved the width from and to.
	cause  sidebarWidthCause
	target float32
	// widthIntents are the widths most recently requested per Worktree,
	// shown until Runtime acknowledges them.
	widthIntents map[sidebarWidthKey]*int
	focusedTool  focusedSidebarTool
	// presented names the view the Sidebar showed in the last build, and
	// switched marks the build that first shows another one. Only a
	// visibility or width change within one view animates; another view's
	// Sidebar appears as that view left it.
	presented string
	switched  bool
	// drag is the edge the current pointer drag started on.
	drag sidebarEdge
	// toggleFocus asks the visibility toggle, activated from the keyboard,
	// to take focus in its new place.
	toggleFocus *sidebarToggleFocus
	// expanded marks the views whose shown Sidebar fills the main area. The
	// saved width stays as it was, so restoring returns to it.
	expanded map[string]bool
	// expandTab is a Tab being opened that expands its view once shown.
	expandTab string
	// openMenu lists what the header's add button opens in the Sidebar.
	openMenu u.ContextMenuState
	// filling marks that the presented Sidebar reached the expanded width,
	// from which it follows the row in layout rather than by animation.
	// fills and canExpand are the last build's expansion and whether the
	// row is wider than the saved width.
	filling, fills, canExpand bool
}

// sidebarWidthKey names one of the two widths a Worktree's presented view keeps.
type sidebarWidthKey struct {
	worktree string
	content  bool
}

// sidebarEdge is the resizable edge of one view's tools or Tabs. The zero
// value is no edge.
type sidebarEdge struct {
	view    string
	content bool
}

// sidebarWidthCause is what the person decides about the shown width. A width
// that changes without it follows the window.
type sidebarWidthCause struct {
	edge                       sidebarEdge
	open, expanded, navigation bool
	width                      float32
}

// sidebarToggleFocus expires so that a change the Worktree refused or
// failed to persist does not move focus later.
type sidebarToggleFocus struct {
	view    string
	visible bool
	at      time.Time
}

// rightSidebarFrame is one build's Sidebar geometry and the file tree it shows.
type rightSidebarFrame struct {
	// expanded covers the Worktree; fill lays the Sidebar out across the row.
	open, expanded, fill bool
	shown                float32
	view                 *explorerView
	// start is how much of the main area the Sidebar leaves before it.
	start float32
}

func (d *desktop) toggleRightSidebarExpanded() {
	view := d.rightSidebar.presented
	if d.rightSidebar.expanded[view] {
		delete(d.rightSidebar.expanded, view)
	} else {
		d.expandRightSidebar(view)
	}
}

func (d *desktop) expandRightSidebar(view string) {
	if d.rightSidebar.expanded == nil {
		d.rightSidebar.expanded = make(map[string]bool)
	}
	d.rightSidebar.expanded[view] = true
}

// openExpanded lets the Tab being opened fill the main area when that covers
// nothing. Beside a Chat, a draft or a file it opens at the saved width.
func (d *desktop) openExpanded(tab string) {
	d.rightSidebar.expandTab = ""
	if d.mainAreaEmpty() {
		d.rightSidebar.expandTab = tab
	}
}

// mainAreaEmpty reports whether the main area shows only a new-chat page with
// nothing typed, attached or sent.
func (d *desktop) mainAreaEmpty() bool {
	session := d.presentedChatView()
	if session == nil || !session.IsBlankView() || !d.chatLandingVisible(session) {
		return false
	}
	l := d.chat.landing[session.WorktreeID]
	if l == nil || !l.ready() {
		return true
	}
	view := d.chat.views[l.tab.ThreadID]
	if view == nil || view.draft == nil {
		return !l.promoting
	}
	return !l.promoting && !view.sending && !view.composerMenu.importing && !view.presentedDraft().hasSendableContent()
}

// revealChat returns the Sidebar of session to its saved width, so choosing
// the Chat it covers shows that Chat.
func (d *desktop) revealChat(session *c.ChatView) {
	d.rightSidebar.expandTab = ""
	delete(d.rightSidebar.expanded, session.ViewIdentity())
}

// revealMainTab returns the Sidebar to its saved width when it covers the Tab
// being shown. A Tab in the Sidebar covers nothing by showing there.
func (d *desktop) revealMainTab(session *c.ChatView, id string) {
	if slices.ContainsFunc(session.TabGroups, func(g c.ViewTabGroup) bool { return slices.Contains(g.TabIDs, id) }) {
		d.revealChat(session)
	}
}

// revealOpenedTab reveals a Tab opened in worktree once its write is published,
// unless the person has gone elsewhere since.
func (d *desktop) revealOpenedTab(worktree, id string) {
	if session := d.presentedChatView(); session != nil && session.WorktreeID == worktree && optionalID(session.ActiveTabID) == id {
		d.revealMainTab(session, id)
	}
}

// syncRightSidebarView runs before the shell resolves the Sidebar width, so
// the first build of another view or kind of content already lays out its width.
func (d *desktop) syncRightSidebarView() {
	var key string
	if d.data != nil && d.data.Session != nil {
		key = d.data.Session.ViewIdentity()
	}
	session := d.presentedChatView()
	content := session != nil && session.Sidebar.ActiveTabID != nil
	d.rightSidebar.regrouped = content != d.rightSidebar.content
	if d.rightSidebar.regrouped {
		d.rightSidebar.content = content
		// A drag on the previous content's edge does not resize this one.
		d.rightSidebar.resizing = false
	}
	if tab := d.rightSidebar.expandTab; content && tab != "" && *session.Sidebar.ActiveTabID == tab {
		d.rightSidebar.expandTab = ""
		d.expandRightSidebar(session.ViewIdentity())
	}
	if key == d.rightSidebar.presented {
		return
	}
	d.rightSidebar.presented, d.rightSidebar.switched = key, true
	d.rightSidebar.toggleFocus = nil
	// A view whose Sidebar was hidden in the background shows it again at
	// its saved width.
	if session == nil || !session.Sidebar.Visible {
		delete(d.rightSidebar.expanded, key)
	}
	// A drag on the previous view's edge does not resize this one.
	d.rightSidebar.resizing = false
	// The tool rail and panel start from the new view's selection.
	if d.rightSidebar.tools != nil {
		d.rightSidebar.tools.Unmount(nil)
		d.rightSidebar.tools = nil
	}
}

func (d *desktop) rightSidebarVisible() bool {
	if d.data == nil {
		return false
	}
	session := d.presentedChatView()
	return session != nil && session.Sidebar.Visible
}

// rightSidebarWidth is the width asked for what the Sidebar shows: tools stay
// narrow, and Tabs take half of the main area until one is resized.
// The saved width of tools leaves out the window buttons drawn over the header,
// so the same width shows as much of the rail on every system.
func (d *desktop) rightSidebarWidth(ctx *n.Context) app.ToolsWidth {
	content, controls := d.rightSidebar.content, windowControlsInset(ctx)
	width := app.ToolsWidth{Min: c.MinViewSidebarWidth + controls, Max: c.MaxViewSidebarWidth + controls}
	if content {
		width = app.ToolsWidth{Min: c.MinViewSidebarContentWidth}
	}
	if d.rightSidebar.resizing {
		// The pointer may overshoot the edge, even to zero, which asks for half.
		width.Width = max(width.Min, d.rightSidebar.width)
		return width
	}
	if d.data == nil || d.data.Session == nil {
		return width
	}
	if intent := d.rightSidebar.widthIntents[sidebarWidthKey{d.data.Session.WorktreeID, content}]; intent != nil {
		width.Width = float32(*intent)
		if !content {
			width.Width += controls
		}
	} else if sidebar := d.data.Session.Sidebar; !content {
		width.Width = float32(sidebar.Width) + controls
	} else if sidebar.ContentWidth != nil {
		width.Width = float32(*sidebar.ContentWidth)
	}
	return width
}

func (d *desktop) rightSidebarEdge() sidebarEdge {
	return sidebarEdge{d.rightSidebar.presented, d.rightSidebar.content}
}

// focusedSidebarTool remembers which Tab was active when the tool was
// selected; any later Tab activation, such as opening a file from the tool,
// moves tab.close back to Tabs.
type focusedSidebarTool struct{ view, tool, activeTab string }

// focusSidebarTool records the tool as the target of tab.close until another
// Tab is activated in the presented view.
func (d *desktop) focusSidebarTool(worktree, tool string) {
	if session := d.presentedChatView(); session != nil && session.WorktreeID == worktree {
		d.rightSidebar.focusedTool = focusedSidebarTool{view: session.ViewID, tool: tool, activeTab: optionalID(session.ActiveTabID)}
	}
}

func optionalID(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

// activeSidebarTool returns the tool tab.close should close in the presented
// view: one the user selected after the last Tab activation, or one shown in
// place of the Sidebar Tab that is still recorded as active.
func activeSidebarTool(session *c.ChatView, focused focusedSidebarTool) string {
	sidebar := session.Sidebar
	if !sidebar.Visible || sidebar.ActiveTabID != nil || sidebar.ActiveTool == nil {
		return ""
	}
	tool := *sidebar.ActiveTool
	if focused.view == session.ViewID && focused.tool == tool && focused.activeTab == optionalID(session.ActiveTabID) {
		return tool
	}
	if session.ActiveTabID != nil && containsTool(sidebar.TabIDs, *session.ActiveTabID) {
		return tool
	}
	return ""
}

func (d *desktop) openViewTool(worktree, tool string) {
	if !d.worktreeBusy(worktree) && d.worktreeBrowsable(worktree) {
		d.focusSidebarTool(worktree, tool)
		d.changeChatView(worktree, func(session *c.ChatView) (*c.ChatView, error) {
			return core.OpenViewSidebarTool(session, tool)
		})
	}
}

// setViewSidebarVisibility reports whether the change was requested.
func (d *desktop) setViewSidebarVisibility(worktree string, visible bool) bool {
	if d.worktreeBusy(worktree) {
		return false
	}
	d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
		if current.Sidebar.Visible == visible {
			return current, nil
		}
		next := *current
		next.Sidebar.Visible = visible
		return &next, nil
	})
	return true
}

// rebaseTabOrder preserves entries added since the drag started and
// ignores entries removed before the order reached the persistence queue.
func rebaseTabOrder(current, requested []string) []string {
	order := slices.Clone(current)
	existing := make(map[string]bool, len(current))
	for _, id := range current {
		existing[id] = true
	}
	reordered := make([]string, 0, len(requested))
	inGesture := make(map[string]bool, len(requested))
	for _, id := range requested {
		if existing[id] && !inGesture[id] {
			reordered = append(reordered, id)
			inGesture[id] = true
		}
	}
	index := 0
	for i, id := range order {
		if inGesture[id] {
			order[i] = reordered[index]
			index++
		}
	}
	return order
}
func containsTool(items []string, s string) bool {
	for _, i := range items {
		if i == s {
			return true
		}
	}
	return false
}

// layoutRightSidebar resolves the shown width on the row that hosts the
// Sidebar, and the file tree view it presents while open or closing.
func (d *desktop) layoutRightSidebar(ctx *n.Context, row n.Element, widths app.ShellWidths) rightSidebarFrame {
	f := rightSidebarFrame{open: d.rightSidebarVisible()}
	switched := d.rightSidebar.switched
	d.rightSidebar.switched = false
	target := widths.Tools
	view := d.rightSidebar.presented
	// The row spans the main area. The last layout's width is current
	// except on the first build, which has none.
	rowWidth := row.Bounds().W
	d.rightSidebar.canExpand = f.open && rowWidth > target
	switch {
	case !f.open:
		// A hidden Sidebar shows again at its saved width.
		delete(d.rightSidebar.expanded, view)
	case d.rightSidebar.expanded[view] && d.rightSidebar.canExpand:
		target, f.expanded = rowWidth, true
	case d.rightSidebar.expanded[view] && rowWidth > 0:
		// A row no wider than the saved width leaves nothing to expand.
		delete(d.rightSidebar.expanded, view)
	}
	// Half of the main area changes with the window, which a resize must not
	// animate behind. Toggling the navigation animates both Sidebars together.
	cause := sidebarWidthCause{edge: d.rightSidebarEdge(), open: f.open, expanded: f.expanded, navigation: d.layout.Open, width: d.rightSidebarWidth(ctx).Width}
	follows := !f.expanded && cause == d.rightSidebar.cause && target != d.rightSidebar.target
	d.rightSidebar.cause, d.rightSidebar.target = cause, target
	switch {
	case d.data == nil || d.data.Session == nil:
		f.shown = row.Jump("tools-width", 0)
	case switched || follows || f.open && d.rightSidebar.resizing || f.expanded && d.rightSidebar.filling:
		// Once expanded, the Sidebar follows window resizes without delay;
		// the channel keeps its width for restoring to animate from.
		f.shown = row.Jump("tools-width", target)
	default:
		f.shown = row.AnimateTo("tools-width", target, n.Animation{Duration: 200 * time.Millisecond, Ease: n.Linear})
	}
	f.fill = f.expanded && f.shown >= target
	f.start = max(0, rowWidth-f.shown)
	d.rightSidebar.filling, d.rightSidebar.fills = f.fill, f.expanded
	if f.open {
		f.view = d.explorerView()
		// Opening reveals the panel at its saved width. Beyond it, the panel
		// follows the clip, so expanding keeps the header's end in view and
		// restoring leaves no gap.
		d.rightSidebar.panelWidth = max(widths.Tools, f.shown)
	} else {
		d.rightSidebar.resizing = false
		if f.shown > 0 && d.data.Session != nil && d.explorer.activeWorktree == d.data.Session.WorktreeID {
			f.view = d.explorer.views[d.explorer.activeWorktree]
		}
	}
	return f
}

func (d *desktop) renderRightSidebar(ctx *n.Context, widths app.ShellWidths, f rightSidebarFrame) {
	if f.open && !f.expanded {
		d.resizeRightSidebar(ctx, widths, f.shown)
	}
	shown, v := f.shown, f.view
	// Clip the expanded contents during close so the tree does not reflow
	// to zero or receive focus while leaving the screen.
	clip := n.Box(ctx).Key("worktree-tools-clip").MinWidth(0).FillHeight().Clip().
		Disabled(!f.open).DimDisabled(false).AccessHidden(!f.open)
	if f.fill {
		// Laid out across the row, so a resized window never shows it a
		// build behind.
		clip.Grow(1)
	} else {
		clip.Width(shown).MaxWidth(shown).Shrink(0)
	}
	clip.Children(func() {
		if v == nil {
			return
		}
		// Preserve the inset while drawing the divider below the shared rail.
		const dividerWidth = 1
		tools := n.Box(ctx).MinWidth(0).FillHeight().Shrink(0).
			BorderWidth(0, 0, 0, dividerWidth).BorderColor(n.Transparent).
			Background(d.theme.Tokens.Color("sunken"))
		if f.fill {
			tools.FillWidth()
		} else {
			tools.Width(d.rightSidebar.panelWidth)
		}
		tools.Children(func() { d.rightSidebarTools(ctx, v, max(0, d.windowStartInset(ctx)-f.start)) })
		// A border, like the tool headers' rules, so both lines render alike.
		// Opaque, because the sunken fill below it is not the color of the panels
		// on either side and would tint a translucent edge.
		edge := d.theme.Tokens.Color("edge").Over(d.theme.Tokens.Color("panel"))
		n.Box(ctx).Absolute().Left(0).Top(u.MorphingTabsHeaderHeight).Bottom(0).Width(dividerWidth).
			BorderWidth(0, 0, 0, dividerWidth).BorderColor(edge).PassThrough().AccessHidden(true)
	})
}

// rightSidebarTools shows the Sidebar's Tabs, whose header keeps startInset
// clear of the controls at the window's start.
func (d *desktop) rightSidebarTools(ctx *n.Context, v *explorerView, startInset float32) {
	if d.rightSidebar.tools == nil {
		d.rightSidebar.tools = &u.MorphingTabsView{}
	}
	worktree := d.data.Session.WorktreeID
	sidebar := d.presentedChatView().Sidebar
	active := sidebar.ActiveTabID
	if active == nil {
		active = sidebar.ActiveTool
	}
	resources := make(map[string]c.ViewTab, len(sidebar.TabIDs))
	for _, tab := range d.data.Session.Tabs {
		if id := tab.TabIdentity().ID; containsTool(sidebar.TabIDs, id) {
			resources[id] = tab
		}
	}
	var items []u.MorphingTabsItem
	for _, id := range sidebar.ItemOrder {
		switch id {
		case "file-explorer":
			items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.ViewFiles(), Title: d.tr.ViewFiles()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("FoldersIcon", false)).Size(16, 16) }})
		case "source-control":
			items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.ViewSourceControl(), Title: d.tr.ViewSourceControl()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("GitMergeIcon", false)).Size(16, 16) }})
		default:
			if tab := resources[id]; tab != nil {
				item := d.viewResourceTab(d.data.Session.WorktreeID, tab)
				// The view's own agent Terminal closes from its Sidebar row.
				item.Unclosable = item.Unclosable || id == viewOwningChatTab(d.presentedChatView())
				items = append(items, item)
			}
		}
	}
	renderActiveTool := func(ctx *n.Context) {
		if sidebar.ActiveTabID != nil || sidebar.ActiveTool == nil {
			return
		}
		switch *sidebar.ActiveTool {
		case "file-explorer":
			d.renderFileExplorer(ctx.Key("file-explorer"), v)
		case "source-control":
			d.sourcePanel(ctx.Key("source-control"), v.worktree)
		}
	}
	d.theme.MorphingTabs(ctx, d.rightSidebar.tools, u.MorphingTabsOptions{Items: items, Value: active, AriaLabel: d.tr.ViewTools(), StartContent: headerStartSpace(startInset), EndInset: windowControlsInset(ctx), PanelOverlay: renderActiveTool, Callbacks: u.MorphingTabsCallbacks{OnValueChange: func(id string) {
		if resources[id] != nil {
			d.activateChatTab(id)
			return
		}
		d.openViewTool(worktree, id)
	}, OnOrderChange: func(ids []string, _ string) {
		if !d.worktreeBusy(worktree) {
			requested := slices.Clone(ids)
			d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
				return core.ReorderViewSidebarTabs(current, rebaseTabOrder(current.Sidebar.ItemOrder, requested))
			})
		}
	}, OnClose: func(id string) {
		if resources[id] != nil {
			d.closeChatTab(id)
			return
		}
		if !d.worktreeBusy(worktree) {
			d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
				return core.CloseViewSidebarTool(current, id)
			})
		}
	}}, EndContent: func(ctx *n.Context, _ float32) {
		const padding, gap, buttonWidth = 8, 6, 28
		const top = (u.MorphingTabsHeaderHeight - buttonWidth) / 2
		tip := u.TooltipOptions{Side: n.AnchorBottom}
		end := n.Box(ctx.Key("sidebar-end")).Size(2*buttonWidth+gap+2*padding, u.MorphingTabsHeaderHeight).Shrink(0)
		end.Children(func() {
			d.rightSidebarExpandToggle(ctx, tip).Absolute().Width(buttonWidth).Top(top).Right(padding + buttonWidth + gap)
			d.rightSidebarToggle(ctx, d.presentedChatView(), tip).Absolute().Width(buttonWidth).Top(top).Right(padding)
		})
	}, TabEndContent: func(ctx *n.Context) {
		// Follows the last tool or Tab, one rail gap after it.
		d.rightSidebarOpenMenu(ctx, d.presentedChatView()).Width(28)
	}, EmptyContent: func(ctx *n.Context) {
		d.sidebarLauncher(ctx, d.presentedChatView())
	}, StyleRoot: func(e n.Element) { e.Radius(0) },
		// A Terminal fading out would resize with every step towards the tools' width.
		SkipExit: d.rightSidebar.regrouped})
}

// rightSidebarOpenMenu opens another tool or resource in the shown Sidebar.
func (d *desktop) rightSidebarOpenMenu(ctx *n.Context, session *c.ChatView) n.Element {
	t, menu := d.theme, &d.rightSidebar.openMenu
	control := ctx.Key("sidebar-open")
	label := d.tr.ViewOpenInSidebar()
	button := t.Button(control, u.ButtonOptions{
		Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open,
		Children: func() { n.Icon(control, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true) },
	}).Radius(u.RadiusLG)
	if button.Hovered() || button.FocusVisible() || menu.Open {
		button.Background(t.Tokens.Color("background"))
	} else {
		button.TextColor(t.Tokens.Color("muted-foreground"))
	}
	// The menu opens under the button, which sits at the start of the rail.
	menu.AlignEnd = false
	// Entries reflect availability when the menu opens.
	if id := t.ContextMenuDynamic(control, menu, button, func(bool) []u.ContextMenuAction {
		items := d.sidebarShortcuts(session)
		actions := make([]u.ContextMenuAction, len(items))
		for i, item := range items {
			actions[i] = item.ContextMenuAction
		}
		return actions
	}); id != "" {
		runSidebarShortcut(d.sidebarShortcuts(session), id)
	}
	return button
}

// rightSidebarExpandToggle lets the shown Sidebar fill the main area, and
// returns it to its saved width.
func (d *desktop) rightSidebarExpandToggle(ctx *n.Context, tip u.TooltipOptions) n.Element {
	t := d.theme
	control := ctx.Key("sidebar-expand")
	expanded := d.rightSidebar.fills
	label, icon := d.tr.ViewExpandSidebar(), "SquareArrowExpand01Icon"
	if expanded {
		label, icon = d.tr.ViewRestoreSidebar(), "SquareArrowShrink02Icon"
	}
	disabled := !expanded && !d.rightSidebar.canExpand
	button := t.Button(control, u.ButtonOptions{
		Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled,
		Children: func() { n.Icon(control, icons.Get(icon, false)).Size(16, 16).AccessHidden(true) },
	}).Radius(u.RadiusLG)
	if !disabled && (button.Hovered() || button.FocusVisible()) {
		button.Background(t.Tokens.Color("background"))
	} else {
		button.TextColor(t.Tokens.Color("muted-foreground"))
	}
	if t.TooltipWithOptions(control, button, label, tip).Clicked() && !disabled {
		d.toggleRightSidebarExpanded()
		// The covered Worktree must not keep typing focus.
		button.Focus()
	}
	return button
}

func (d *desktop) resizeRightSidebar(ctx *n.Context, widths app.ShellWidths, shown float32) {
	// Keep the hit target inside the tools pane so the adjacent scrollbar can be dragged.
	const handleWidth = 8
	handle := n.Box(ctx).Key("worktree-tools-resize").Absolute().Right(shown-handleWidth).Top(0).Bottom(0).Width(handleWidth).ZIndex(50).Role(n.RoleSeparator).Label(d.tr.ViewResizeTools()).Orientation(n.Vertical).Range(float64(widths.MinTools), float64(widths.MaxTools), float64(widths.Tools)).Focusable().Cursor(n.CursorResizeColumn)
	// The handle keeps its key across views and their content, so a drag begun
	// on another edge still reports as dragging here; it resizes nothing until
	// released. A press that does not move keeps the width as it was chosen.
	edge := d.rightSidebarEdge()
	if dx, _, down := handle.Dragged(); down {
		if d.rightSidebar.drag == (sidebarEdge{}) {
			d.rightSidebar.drag = edge
		}
		if d.rightSidebar.drag == edge && (d.rightSidebar.resizing || dx != 0) {
			if !d.rightSidebar.resizing {
				d.rightSidebar.width = max(widths.MinTools, min(shown, widths.MaxTools))
				d.rightSidebar.resizing = true
			}
			d.rightSidebar.width -= dx
			ctx.Invalidate()
		}
	} else if d.rightSidebar.drag = (sidebarEdge{}); d.rightSidebar.resizing {
		d.rightSidebar.resizing = false
		d.setRightSidebarWidth(ctx, d.rightSidebar.width, widths)
		ctx.Invalidate()
	}
	// Match the left sidebar's line, one point inside the tools pane edge.
	d.theme.ResizeHighlight(ctx, handle, handle.Hovered() || handle.FocusVisible(), d.rightSidebar.resizing).Right(shown - 2).ZIndex(50)
	for _, key := range []n.Key{n.KeyLeft, n.KeyRight, n.KeyHome, n.KeyEnd} {
		if handle.Shortcut(0, key) {
			w := widths.Tools
			switch key {
			case n.KeyLeft:
				w += 8
			case n.KeyRight:
				w -= 8
			case n.KeyHome:
				w = widths.MinTools
			case n.KeyEnd:
				w = widths.MaxTools
			}
			d.setRightSidebarWidth(ctx, w, widths)
		}
	}
}

// setRightSidebarWidth saves the width chosen for the kind of content shown.
// A window with no room to choose leaves the saved width alone.
func (d *desktop) setRightSidebarWidth(ctx *n.Context, chosen float32, widths app.ShellWidths) {
	worktree, content := d.data.Session.WorktreeID, d.rightSidebar.content
	if d.worktreeBusy(worktree) || widths.MinTools >= widths.MaxTools {
		return
	}
	width := int(max(widths.MinTools, min(chosen, widths.MaxTools)))
	if !content {
		width = max(c.MinViewSidebarWidth, width-int(windowControlsInset(ctx)))
	}
	if d.rightSidebar.widthIntents == nil {
		d.rightSidebar.widthIntents = make(map[sidebarWidthKey]*int)
	}
	intent, key := &width, sidebarWidthKey{worktree, content}
	d.rightSidebar.widthIntents[key] = intent
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		return d.persistWorktreeChange(ctx, worktree, func(current *c.ChatView) (*c.ChatView, error) {
			return core.ResizeViewSidebar(current, content, width)
		})
	}, func(err error) {
		if d.rightSidebar.widthIntents[key] == intent {
			delete(d.rightSidebar.widthIntents, key)
		}
		if err != nil {
			d.toastError(d.tr.ErrorTitlesSaveView(), err, "errors.generic")
		}
	})
}
