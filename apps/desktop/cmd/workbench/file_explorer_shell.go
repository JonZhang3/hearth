package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mountExplorer(root string) {
	d.explorer.preferencePath = filepath.Join(root, "file-explorer-visibility.json")
	d.explorer.visibility = map[string]app.ExplorerVisibility{}
	if raw, err := os.ReadFile(d.explorer.preferencePath); err == nil {
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) == nil {
			for id, raw := range values {
				var value struct {
					ShowDotfiles     *bool `json:"showDotfiles"`
					ShowIgnoredFiles *bool `json:"showIgnoredFiles"`
				}
				if json.Unmarshal(raw, &value) == nil && value.ShowDotfiles != nil && value.ShowIgnoredFiles != nil {
					d.explorer.visibility[id] = app.ExplorerVisibility{ShowDotfiles: *value.ShowDotfiles, ShowIgnoredFiles: *value.ShowIgnoredFiles}
				}
			}
		}
	}
}
func (d *desktop) stopExplorer() {
	for worktree := range d.explorer.draftTimers {
		d.stopFileDraftTimer(worktree)
	}
	for _, v := range d.explorer.views {
		d.stopExplorerView(v)
		v.loader.Close()
	}
}
func (d *desktop) readExplorerVisibility(v *explorerView) {
	if p, ok := d.explorer.visibility[v.worktree]; ok {
		v.visibility = p
	}
}
func (d *desktop) writeExplorerVisibility(v *explorerView) {
	d.explorer.visibility[v.worktree] = v.visibility
	raw, err := json.Marshal(d.explorer.visibility)
	if err == nil {
		var file *os.File
		file, err = os.CreateTemp(filepath.Dir(d.explorer.preferencePath), ".file-explorer-visibility-*")
		if err == nil {
			temporary := file.Name()
			defer func() { _ = os.Remove(temporary) }()
			_, err = file.Write(raw)
			if err == nil {
				err = file.Sync()
			}
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
			if err == nil {
				err = os.Rename(temporary, d.explorer.preferencePath)
			}
		}
	}
	if err != nil {
		log.Printf("File Explorer visibility preference: %v", err)
	}
}
func (d *desktop) explorerVisible() bool {
	if d.data == nil {
		return false
	}
	session := d.presentedWorktreeSession()
	return session != nil && session.Sidebar.Visible
}
func (d *desktop) explorerWidth() float32 {
	if d.explorer.resizing {
		return d.explorer.width
	}
	if d.data.Session == nil {
		return 320
	}
	if width := d.worktreeToolsWidth[d.data.Session.WorktreeID]; width != nil {
		return float32(*width)
	}
	return float32(d.data.Session.Sidebar.Width)
}

// focusedSidebarTool remembers which Tab was active when the tool was
// selected; any later Tab activation, such as opening a file from the tool,
// moves tab.close back to Tabs.
type focusedSidebarTool struct{ view, tool, activeTab string }

// focusSidebarTool records the tool as the target of tab.close until another
// Tab is activated in the presented view.
func (d *desktop) focusSidebarTool(worktree, tool string) {
	if session := d.presentedWorktreeSession(); session != nil && session.WorktreeID == worktree {
		d.focusedSidebarTool = focusedSidebarTool{view: session.ViewID, tool: tool, activeTab: optionalID(session.ActiveTabID)}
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
func activeSidebarTool(session *c.WorktreeSession, focused focusedSidebarTool) string {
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

func (d *desktop) openWorktreeTool(worktree, tool string) {
	if !d.worktreeBusy(worktree) && d.worktreeAvailable(worktree) {
		d.focusSidebarTool(worktree, tool)
		d.changeWorktreeSession(worktree, func(session *c.WorktreeSession) (*c.WorktreeSession, error) {
			return core.OpenWorktreeSidebarTool(session, tool)
		})
	}
}

func closeWorktreeTool(session *c.WorktreeSession, tool string) (*c.WorktreeSession, error) {
	next, err := core.CloseWorktreeSidebarTool(session, tool)
	if err == nil && next != session && len(next.Sidebar.ItemOrder) == 0 {
		next.Sidebar.Visible = false
	}
	return next, err
}

func (d *desktop) toggleWorktreeTool(tool string) {
	session := d.presentedWorktreeSession()
	if session == nil || d.worktreeBusy(session.WorktreeID) {
		return
	}
	// Capture the action represented by the control at click time. Replaying
	// a toggle against a newer session could reverse a pending click.
	closing := session.Sidebar.Visible && session.Sidebar.ActiveTabID == nil && containsTool(session.Sidebar.OpenTools, tool)
	d.changeWorktreeSession(session.WorktreeID, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
		if closing {
			return closeWorktreeTool(current, tool)
		}
		if !d.worktreeAvailable(current.WorktreeID) {
			return current, nil
		}
		if current.Sidebar.Visible && current.Sidebar.ActiveTabID == nil && current.Sidebar.ActiveTool != nil && *current.Sidebar.ActiveTool == tool {
			return current, nil
		}
		return core.OpenWorktreeSidebarTool(current, tool)
	})
	if !closing {
		d.focusSidebarTool(session.WorktreeID, tool)
	}
}

func (d *desktop) setWorktreeSidebarVisibility(worktree string, visible bool) {
	if d.worktreeBusy(worktree) {
		return
	}
	d.changeWorktreeSession(worktree, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
		if current.Sidebar.Visible == visible {
			return current, nil
		}
		next := *current
		next.Sidebar.Visible = visible
		return &next, nil
	})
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

type worktreeToolbarLayout struct {
	worktree, focused string
	visible           int
	hasMore           bool
}

// The rail budget excludes the tab slots and the new-tab button.
func (d *desktop) explorerToggle(ctx *n.Context, budget float32, session *c.WorktreeSession) {
	sidebar, t, tr := session.Sidebar, d.theme, d.tr
	tip := u.TooltipOptions{Side: n.AnchorBottom}
	_, detailsView := d.mainChatDetails()
	type toolbarAction struct {
		u.ContextMenuAction
		run func()
	}
	tool := func(id, label, icon string, disabled bool) toolbarAction {
		selected := sidebar.Visible && containsTool(sidebar.OpenTools, id)
		return toolbarAction{
			ContextMenuAction: u.ContextMenuAction{ID: id, Label: label, Icon: icon, Disabled: disabled, Checked: &selected},
			run:               func() { d.toggleWorktreeTool(id) },
		}
	}
	// Tools that read or run inside the checkout are disabled while its
	// directory is missing; Browser and Chat details do not depend on it.
	missing := !d.worktreeAvailable(session.WorktreeID)
	actions := []toolbarAction{
		tool("file-explorer", tr.WorktreeFiles(), "Files01Icon", missing),
		tool("source-control", tr.WorktreeSourceControl(), "GitMergeIcon", missing || !d.explorerGitEnabled(session.WorktreeID)),
		{ContextMenuAction: u.ContextMenuAction{ID: "new-terminal", Label: tr.TabsNewTerminal(), Icon: "ComputerTerminal01Icon", Disabled: !d.canCreateTerminal()}, run: d.createTerminal},
		{ContextMenuAction: u.ContextMenuAction{ID: "new-browser", Label: tr.TabsNewBrowser(), Icon: "Globe02Icon", Disabled: !d.browser.available}, run: d.createBrowser},
	}
	if runtime.GOOS == "darwin" {
		// Like a tool, the Simulator is marked while this view's Sidebar holds
		// its tab, and closes when clicked while the Sidebar shows it. Closing
		// ends the preview; the device keeps running.
		var simulator *c.SimulatorTab
		for _, tab := range session.Tabs {
			if tab, ok := tab.(*c.SimulatorTab); ok && slices.Contains(sidebar.TabIDs, tab.ID) {
				simulator = tab
			}
		}
		simulatorOpen := sidebar.Visible && simulator != nil
		run := d.openSimulatorTab
		if simulatorOpen && sidebar.ActiveTabID != nil && *sidebar.ActiveTabID == simulator.ID {
			run = func() { d.closeSimulatorTab(simulator) }
		}
		actions = append(actions, toolbarAction{ContextMenuAction: u.ContextMenuAction{ID: "ios-simulator", Label: tr.SimulatorTitle(), Icon: "AppleIcon", Disabled: d.worktreeBusy(session.WorktreeID), Checked: &simulatorOpen}, run: run})
	}

	d.watchCommandRuns()
	project := d.projectForWorktree(session.WorktreeID)
	commandsLabel := tr.ScriptsTitle()
	if running := d.runningCommands(session.WorktreeID); running > 0 {
		commandsLabel += " · " + tr.ScriptsRunningCount(running)
	}
	if project != nil {
		// In the overflow menu, the commands open where they are managed.
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "project-commands", Label: commandsLabel, Icon: "PlayIcon", Disabled: missing},
			run:               func() { d.openProjectCommands(*project, session.WorktreeID) },
		}}, actions...)
	}
	if detailsView != nil {
		selected := detailsView.detailsLayoutReady && detailsView.detailsVisible()
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "details", Label: tr.ChatDetailsTitle(), Icon: "InformationCircleIcon", Checked: &selected},
			run: func() {
				detailsView.detailsTriggerFrame = ctx.Now()
				if !detailsView.detailsWide {
					detailsView.detailsCompactOpen = !selected
					return
				}
				detailsView.detailsHidden = selected
				// An explicit choice outranks restoring the card hidden for a gone session.
				detailsView.detailsGoneHid = false
			},
		}}, actions...)
	}
	const padding, gap, buttonWidth, height = 8, 6, 28, 36
	const stride = buttonWidth + gap
	widthFor := func(slots int) int { return 2*padding + slots*stride - gap }
	// The right Sidebar toggle always has a slot, alongside More if needed.
	visible, slots := len(actions), len(actions)+1
	hasMore := float32(widthFor(slots)) > budget
	if hasMore {
		visible = max(0, min(len(actions)-1, int((budget-float32(widthFor(2)))/stride)))
		slots = visible + 2
	}

	menu := &d.explorer.toolbarMenu
	row := n.Box(ctx.Key("worktree-toolbar")).Size(float32(widthFor(slots)), height).Shrink(0)
	state := n.Local(row, "overflow", func() worktreeToolbarLayout { return worktreeToolbarLayout{} })
	focus := ""
	if state.worktree != session.WorktreeID || state.visible != visible || state.hasMore != hasMore {
		menuWasOpen := menu.Open
		menu.Open = false
		if state.worktree == session.WorktreeID {
			for _, action := range actions[visible:] {
				if action.ID == state.focused {
					focus = "more"
				}
			}
			if menuWasOpen || state.focused == "more" {
				focus = "more"
				if !hasMore {
					focus = actions[0].ID
				}
			}
		}
	}
	*state = worktreeToolbarLayout{worktree: session.WorktreeID, visible: visible, hasMore: hasMore}
	motion := n.Animation{Duration: t.Tokens.Duration("motion-base"), Ease: n.EaseInOut}
	reduceMotion := ctx.Preferences().ReduceMotion
	position := func(button n.Element, slot int, shown bool) {
		button.Absolute().Width(buttonWidth).Top((height - buttonWidth) / 2).
			IgnoreInput(!shown).AccessHidden(!shown)
		inset := float32(padding + slot*stride)
		if reduceMotion {
			button.Right(inset)
			if !shown {
				button.Opacity(0)
			}
			return
		}
		// Attachments resolve in layout, before AnimatePose translates the button.
		button.Right(button.AnimateTo("toolbar-right", inset, motion))
		pose := n.Pose{}
		if !shown {
			pose.Scale, pose.Fade = .94, 1
		}
		button.AnimatePose(pose, motion)
	}
	row.Children(func() {
		for i, action := range actions {
			control := ctx.Key(action.ID)
			variant, selected := u.ButtonGhost, false
			if action.Checked != nil {
				variant, selected = u.ButtonToggle, *action.Checked
			}
			button := t.Button(control, u.ButtonOptions{
				Label: action.Label, Variant: variant, Size: "icon-sm", Disabled: action.Disabled, Selected: selected,
				Children: func() { n.Icon(control, icons.Get(action.Icon, false)).Size(16, 16).AccessHidden(true) },
			})
			shown := i < visible
			slot := 1
			if shown {
				slot = slots - i - 1
			}
			position(button, slot, shown)
			if !shown {
				continue
			}
			if action.Checked == nil {
				button.Radius(u.RadiusLG)
			}
			if action.ID == "details" {
				button.Expanded(selected)
				// The toggle owns the whole click, including the press before its release.
				if button.PressedInside() {
					detailsView.detailsTriggerFrame = ctx.Now()
				}
			}
			if focus == action.ID {
				button.Focus()
			}
			if button.Focused() {
				state.focused = action.ID
			}
			if action.ID == "project-commands" {
				// The icon turns to the running color while any command runs.
				if d.runningCommands(session.WorktreeID) > 0 {
					button.TextColor(t.Tokens.Color("git-added"))
				}
				button.Expanded(d.commandRuns.open)
				if t.TooltipWithOptions(control, button, action.Label, tip).Clicked() {
					d.commandRuns.open = !d.commandRuns.open
					if d.commandRuns.open {
						d.loadCommandRuns(project.Project.ID, session.WorktreeID)
					}
				}
				d.commandsMenu(control, button, *project, session.WorktreeID)
				continue
			}
			if t.TooltipWithOptions(control, button, action.Label, tip).Clicked() {
				if action.ID == "details" {
					button.Focus()
				}
				action.run()
			}
		}
		control := ctx.Key("more-actions")
		label := tr.CommonMoreActions()
		more := t.Button(control, u.ButtonOptions{
			Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open,
			Children: func() { n.Icon(control, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true) },
		}).Radius(u.RadiusLG)
		position(more, 1, hasMore)
		if hasMore {
			if focus == "more" {
				more.Focus()
			}
			if more.Focused() {
				state.focused = "more"
			}
			if !menu.Open {
				t.TooltipWithOptions(control, more, label, tip)
			}
			overflow := make([]u.ContextMenuAction, 0, len(actions)-visible)
			for _, action := range actions[visible:] {
				overflow = append(overflow, action.ContextMenuAction)
			}
			menu.AlignEnd = true
			if id := t.ContextMenu(control, menu, more, overflow); id != "" {
				for _, action := range actions[visible:] {
					if action.ID == id && !action.Disabled {
						action.run()
						break
					}
				}
			}
		}

		toggleContext := ctx.Key("sidebar-visibility")
		toggleLabel, icon := tr.WorktreeShowTools(), "PanelRightOpenIcon"
		if sidebar.Visible {
			toggleLabel, icon = tr.WorktreeHideTools(), "PanelRightCloseIcon"
		}
		disabled := len(sidebar.OpenTools) == 0 && len(sidebar.TabIDs) == 0
		toggle := t.Button(toggleContext, u.ButtonOptions{
			Label: toggleLabel, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled,
			Children: func() { n.Icon(toggleContext, icons.Get(icon, false)).Size(16, 16).AccessHidden(true) },
		}).Radius(u.RadiusLG).Expanded(sidebar.Visible)
		toggle.Absolute().Width(buttonWidth).Top((height - buttonWidth) / 2).Right(padding)
		if !disabled && (toggle.Hovered() || toggle.FocusVisible()) {
			toggle.Background(t.Tokens.Color("background"))
		} else {
			toggle.TextColor(t.Tokens.Color("muted-foreground"))
		}
		if t.TooltipWithOptions(toggleContext, toggle, toggleLabel, tip).Clicked() {
			d.setWorktreeSidebarVisibility(session.WorktreeID, !sidebar.Visible)
		}
	})
}
func (d *desktop) main(ctx *n.Context, widths app.ShellWidths) {
	open := d.explorerVisible()
	var v *explorerView
	row := n.Row(ctx).Key("worktree-with-tools").Fill().MinWidth(0)
	var shown float32
	switch {
	case d.data == nil || d.data.Session == nil:
		shown = row.Jump("tools-width", 0)
	case open && d.explorer.resizing:
		shown = row.Jump("tools-width", widths.Tools)
	default:
		shown = row.AnimateTo("tools-width", widths.Tools, n.Animation{Duration: 200 * time.Millisecond, Ease: n.Linear})
	}
	if open {
		v = d.explorerView()
		d.explorer.panelWidth = widths.Tools
	} else {
		d.explorer.resizing = false
		if shown > 0 && d.data.Session != nil && d.explorer.activeWorktree == d.data.Session.WorktreeID {
			v = d.explorer.views[d.explorer.activeWorktree]
		}
	}
	watch := v
	if watch == nil && d.data != nil && d.data.Session != nil && d.explorerGitEnabled(d.data.Session.WorktreeID) {
		watch = d.explorerView()
	}
	if watch == nil && d.data != nil && d.data.Session != nil {
		for _, item := range d.data.Session.Tabs {
			file, isFile := item.(*c.FileTab)
			_, isDiff := item.(*c.GitDiffTab)
			if (isFile && file.ExternalPath == nil) || isDiff {
				watch = d.explorerView()
				break
			}
		}
	}
	d.activateExplorerView(watch)
	row.Children(func() {
		n.Box(ctx).Key("worktree-main").Grow(1).MinWidth(0).FillHeight().Children(func() { d.worktreeContent(ctx) })
		if open {
			d.resizeExplorer(ctx, widths, shown)
		}
		// Clip the expanded contents during close so the tree does not reflow
		// to zero or receive focus while leaving the screen.
		n.Box(ctx).Key("worktree-tools-clip").Width(shown).MinWidth(0).MaxWidth(shown).FillHeight().Shrink(0).Clip().
			Disabled(!open).DimDisabled(false).AccessHidden(!open).Children(func() {
			if v == nil {
				return
			}
			// Preserve the inset while painting the divider below the shared rail.
			const dividerWidth = 1
			edge := d.theme.Tokens.Color("edge")
			tools := n.Box(ctx).Width(d.explorer.panelWidth).MinWidth(0).FillHeight().Shrink(0).
				BorderWidth(0, 0, 0, dividerWidth).BorderColor(n.Transparent).
				Background(d.theme.Tokens.Color("sunken")).
				DrawOver(func(p *n.Painter, bounds n.Rect) {
					if bounds.H > u.MorphingTabsHeaderHeight {
						p.Fill(n.Rect{X: bounds.X, Y: bounds.Y + u.MorphingTabsHeaderHeight, W: dividerWidth, H: bounds.H - u.MorphingTabsHeaderHeight}, edge, 0)
					}
				})
			tools.Children(func() {
				if d.explorer.tools == nil {
					d.explorer.tools = &u.MorphingTabsView{}
				}
				worktree := d.data.Session.WorktreeID
				sidebar := d.presentedWorktreeSession().Sidebar
				active := sidebar.ActiveTabID
				if active == nil {
					active = sidebar.ActiveTool
				}
				resources := make(map[string]c.WorktreeTab, len(sidebar.TabIDs))
				for _, tab := range d.data.Session.Tabs {
					if id := tab.TabIdentity().ID; containsTool(sidebar.TabIDs, id) {
						resources[id] = tab
					}
				}
				var items []u.MorphingTabsItem
				for _, id := range sidebar.ItemOrder {
					switch id {
					case "file-explorer":
						items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.WorktreeFiles(), Title: d.tr.WorktreeFiles()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("Files01Icon", false)).Size(16, 16) }})
					case "source-control":
						items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.WorktreeSourceControl(), Title: d.tr.WorktreeSourceControl()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("GitMergeIcon", false)).Size(16, 16) }})
					default:
						if tab := resources[id]; tab != nil {
							item := d.worktreeResourceTab(d.data.Session.WorktreeID, tab)
							// The view's own agent Terminal closes from its Sidebar row.
							item.Unclosable = item.Unclosable || id == worktreeOwningChatTab(d.presentedWorktreeSession())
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
				d.theme.MorphingTabs(ctx, d.explorer.tools, u.MorphingTabsOptions{Items: items, Value: active, AriaLabel: d.tr.WorktreeTools(), PanelOverlay: renderActiveTool, Callbacks: u.MorphingTabsCallbacks{OnValueChange: func(id string) {
					if resources[id] != nil {
						d.activateChatTab(id)
						return
					}
					d.openWorktreeTool(worktree, id)
				}, OnOrderChange: func(ids []string, _ string) {
					if !d.worktreeBusy(worktree) {
						requested := slices.Clone(ids)
						d.changeWorktreeSession(worktree, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
							return core.ReorderWorktreeSidebarTabs(current, rebaseTabOrder(current.Sidebar.ItemOrder, requested))
						})
					}
				}, OnClose: func(id string) {
					if resources[id] != nil {
						d.closeChatTab(id)
						return
					}
					if !d.worktreeBusy(worktree) {
						d.changeWorktreeSession(worktree, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
							return closeWorktreeTool(current, id)
						})
					}
				}}, StyleRoot: func(e n.Element) { e.Radius(0) }})
			})
		})
	})
	// A missing or removed checkout has nothing to watch or re-read; trying
	// would only raise a failure toast whenever its read-only Chat is shown.
	if watch != nil && !d.worktreeAvailable(watch.worktree) {
		if watch.watchStarted {
			d.stopExplorerView(watch)
		}
	} else if watch != nil {
		d.startExplorerWatch(watch)
	}
}
func (d *desktop) resizeExplorer(ctx *n.Context, widths app.ShellWidths, shown float32) {
	// Keep the hit target inside the tools pane so the adjacent scrollbar can be dragged.
	const handleWidth = 8
	handle := n.Box(ctx).Key("worktree-tools-resize").Absolute().Right(shown-handleWidth).Top(0).Bottom(0).Width(handleWidth).ZIndex(50).Role(n.RoleSeparator).Label(d.tr.WorktreeResizeTools()).Orientation(n.Vertical).Range(240, float64(widths.MaxTools), float64(widths.Tools)).Focusable().Cursor(n.CursorResizeColumn)
	if dx, _, down := handle.Dragged(); down {
		if !d.explorer.resizing {
			d.explorer.width = max(240, min(shown, widths.MaxTools))
			d.explorer.resizing = true
		}
		d.explorer.width -= dx
		ctx.Invalidate()
	} else if d.explorer.resizing {
		d.explorer.resizing = false
		d.setWorktreeToolsWidth(int(max(240, min(d.explorer.width, widths.MaxTools))))
		ctx.Invalidate()
	}
	// Match the left sidebar's line, one point inside the tools pane edge.
	d.theme.ResizeHighlight(ctx, handle, handle.Hovered() || handle.FocusVisible(), d.explorer.resizing).Right(shown - 2).ZIndex(50)
	for _, key := range []n.Key{n.KeyLeft, n.KeyRight, n.KeyHome, n.KeyEnd} {
		if handle.Shortcut(0, key) {
			w := widths.Tools
			switch key {
			case n.KeyLeft:
				w += 8
			case n.KeyRight:
				w -= 8
			case n.KeyHome:
				w = 240
			case n.KeyEnd:
				w = widths.MaxTools
			}
			d.setWorktreeToolsWidth(int(max(240, min(w, widths.MaxTools))))
		}
	}
}
func (d *desktop) setWorktreeToolsWidth(width int) {
	worktree := d.data.Session.WorktreeID
	if d.worktreeBusy(worktree) {
		return
	}
	if d.worktreeToolsWidth == nil {
		d.worktreeToolsWidth = make(map[string]*int)
	}
	intent := &width
	d.worktreeToolsWidth[worktree] = intent
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.WorktreeSession, error) {
		return d.persistWorktreeChange(ctx, worktree, func(current *c.WorktreeSession) (*c.WorktreeSession, error) {
			next := *current
			next.Sidebar.Width = width
			return &next, nil
		})
	}, func(err error) {
		if d.worktreeToolsWidth[worktree] == intent {
			delete(d.worktreeToolsWidth, worktree)
		}
		if err != nil {
			d.reportWorktreeError(err, "worktree.errors.generic")
		}
	})
}

func (d *desktop) startExplorerWatch(v *explorerView) {
	if v.watchStarted {
		return
	}
	v.watchStarted = true
	v.watchGeneration++
	generation := v.watchGeneration
	gitEnabled := d.explorerGitEnabled(v.worktree)
	if gitEnabled {
		if source := d.sourceControl.worktrees[v.worktree]; source != nil {
			d.reloadSourceStatus(source)
		} else {
			d.sourceWorktreeFor(v.worktree)
		}
	}
	unsubscribe := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.FilesChanged == nil && envelope.Event.GitChanged == nil {
			return
		}
		mygo.RunOnMain(func() {
			if d.explorer.views[v.worktree] != v || v.watchGeneration != generation {
				return
			}
			if event := envelope.Event.GitChanged; event != nil && event.WorktreeID == v.worktree {
				d.refreshExplorerGit(v)
				if d.sourceControl.worktrees[v.worktree] == nil {
					// The sidebar also needs HEAD metadata when Source Control
					// has never been opened for this Worktree.
					d.sourceWorktreeFor(v.worktree)
				}
				d.sourceChanged(v.worktree, true)
				d.invalidateComposerBranches(v.worktree)
			}
			if event := envelope.Event.FilesChanged; event != nil && event.WorktreeID == v.worktree {
				d.checkWorktreeRootAfterDeletion(v.worktree, event)
				d.sourceChanged(v.worktree, false)
				changes := []app.ExplorerWatchChange{}
				for _, change := range event.Changes {
					changes = append(changes, app.ExplorerWatchChange{Path: change.RelativePath, Change: change.Change, EntryKind: change.EntryKind, Directory: change.IsDirectory != nil && *change.IsDirectory})
				}
				action := app.ReconcileExplorerChanges(v.directories, changes, event.Overflow, func(p string) bool {
					return v.expanded[p] || v.loading[p] != 0 || v.loader.Tracks(p)
				})
				d.purgeExplorerSubtrees(v, action.Purge)
				if action.FullRefresh {
					d.refreshExplorer(v)
				} else {
					for _, p := range action.Refresh {
						d.loadExplorerDirectory(v, p, true)
					}
					if len(action.Subtrees) > 0 {
						d.refreshExplorer(v, action.Subtrees...)
					} else {
						d.refreshExplorerGit(v)
					}
				}
				if event.Overflow && d.data.Session != nil && d.data.Session.WorktreeID == v.worktree {
					for _, tab := range d.data.Session.Tabs {
						if file, ok := tab.(*c.FileTab); ok && file.ExternalPath == nil {
							changes = append(changes, app.ExplorerWatchChange{Path: file.RelativePath, Change: "changed"})
						}
					}
				}
				d.refreshWatchedFiles(v, changes)
				d.window.Invalidate()
			}
		})
	})
	v.cancel = unsubscribe
	go func() {
		err := d.client.Request(context.Background(), "files.watch", c.FileRequest{WorktreeID: v.worktree}, nil)
		filesStarted := err == nil
		gitStarted := false
		if err == nil && gitEnabled {
			err = d.client.Request(context.Background(), "git.watch", c.FileRequest{WorktreeID: v.worktree}, nil)
			gitStarted = err == nil
		}
		release := func() {
			unsubscribe()
			go func() {
				if gitStarted {
					_ = d.client.Request(context.Background(), "git.unwatch", c.FileRequest{WorktreeID: v.worktree}, nil)
				}
				if filesStarted {
					_ = d.client.Request(context.Background(), "files.unwatch", c.FileRequest{WorktreeID: v.worktree}, nil)
				}
			}()
		}
		mygo.RunOnMain(func() {
			if v.watchGeneration != generation || !v.watchStarted {
				release()
				return
			}
			v.cancel = release
			// Reconcile after subscription so a change between the initial
			// directory read and stream startup cannot leave the tree stale.
			d.refreshExplorer(v)
			if gitStarted {
				d.sourceChanged(v.worktree, true)
				d.invalidateComposerBranches(v.worktree)
			}
			if err != nil {
				d.explorerError(v, err)
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) explorerGitEnabled(worktree string) bool {
	if d.data == nil {
		return false
	}
	for _, project := range d.data.Projects {
		for _, w := range project.Worktrees {
			if w.ID == worktree {
				if w.BindingID != nil && project.HostBindings != nil {
					for _, binding := range *project.HostBindings {
						if binding.ID == *w.BindingID {
							return binding.VCS == "git"
						}
					}
				}
				return project.Project.VCS == "git"
			}
		}
	}
	return false
}

func (d *desktop) stopExplorerView(v *explorerView) {
	if v.gitTimer != nil {
		v.gitTimer.Stop()
		v.gitTimer = nil
	}
	v.watchGeneration++
	if v.cancelReveal != nil {
		v.cancelReveal()
	}
	v.revealKey = ""
	if v.cancelRefresh != nil {
		v.cancelRefresh()
		v.cancelRefresh = nil
	}
	v.pendingRefresh = nil
	d.cancelExplorerExpansion(v)
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.watchStarted = false
}
func (d *desktop) activateExplorerView(v *explorerView) {
	id := ""
	if v != nil {
		id = v.worktree
	}
	if d.explorer.activeWorktree == id {
		return
	}
	if previous := d.explorer.views[d.explorer.activeWorktree]; previous != nil {
		d.stopExplorerView(previous)
	}
	d.explorer.activeWorktree = id
}

func (d *desktop) explorerDialogs(ctx *n.Context) {
	for _, v := range d.explorer.views {
		d.theme.ContextMenuExit(ctx, &v.toolbarMenu)
		d.theme.ContextMenuExit(ctx, &v.rootMenu)
		for _, menu := range v.menus {
			d.theme.ContextMenuExit(ctx, menu)
		}
	}
}
