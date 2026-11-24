package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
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
	for workspace := range d.explorer.draftTimers {
		d.stopFileDraftTimer(workspace)
	}
	for _, v := range d.explorer.views {
		d.stopExplorerView(v)
		v.loader.Close()
	}
}
func (d *desktop) readExplorerVisibility(v *explorerView) {
	if p, ok := d.explorer.visibility[v.workspace]; ok {
		v.visibility = p
	}
}
func (d *desktop) writeExplorerVisibility(v *explorerView) {
	d.explorer.visibility[v.workspace] = v.visibility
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
	session := d.presentedWorkspaceSession()
	return session != nil && session.Sidebar.Visible
}
func (d *desktop) explorerWidth() float32 {
	if d.explorer.resizing {
		return d.explorer.width
	}
	if d.data.Session == nil {
		return 320
	}
	if width := d.workspaceToolsWidth[d.data.Session.WorkspaceID]; width != nil {
		return float32(*width)
	}
	return float32(d.data.Session.Sidebar.Width)
}
func (d *desktop) openWorkspaceTool(workspace, tool string) {
	if !d.workspaceUnavailable(workspace) {
		d.changeWorkspaceSession(workspace, func(session *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			return core.OpenWorkspaceSidebarTool(session, tool)
		})
	}
}

func closeWorkspaceTool(session *c.WorkspaceSession, tool string) (*c.WorkspaceSession, error) {
	next, err := core.CloseWorkspaceSidebarTool(session, tool)
	if err == nil && next != session && len(next.Sidebar.ItemOrder) == 0 {
		next.Sidebar.Visible = false
	}
	return next, err
}

func (d *desktop) toggleWorkspaceTool(tool string) {
	session := d.presentedWorkspaceSession()
	if session == nil || d.workspaceUnavailable(session.WorkspaceID) {
		return
	}
	// Capture the action represented by the control at click time. Replaying
	// a toggle against a newer session could reverse a pending click.
	closing := session.Sidebar.Visible && session.Sidebar.ActiveTabID == nil && containsTool(session.Sidebar.OpenTools, tool)
	d.changeWorkspaceSession(session.WorkspaceID, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
		if closing {
			return closeWorkspaceTool(current, tool)
		}
		if current.Sidebar.Visible && current.Sidebar.ActiveTabID == nil && current.Sidebar.ActiveTool != nil && *current.Sidebar.ActiveTool == tool {
			return current, nil
		}
		return core.OpenWorkspaceSidebarTool(current, tool)
	})
}

func (d *desktop) setWorkspaceSidebarVisibility(workspace string, visible bool) {
	if d.workspaceUnavailable(workspace) {
		return
	}
	d.changeWorkspaceSession(workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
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

type workspaceToolbarLayout struct {
	workspace, focused string
	visible            int
}

// The rail budget excludes the tab slots and the new-tab button.
func (d *desktop) explorerToggle(ctx *n.Context, budget float32, session *c.WorkspaceSession) {
	sidebar, t, tr := session.Sidebar, d.theme, d.tr
	tip := u.TooltipOptions{Side: n.AnchorBottom}
	detailsTab, detailsView := d.mainChatDetails()
	type toolbarAction struct {
		u.ContextMenuAction
		run func()
	}
	tool := func(id, label, icon string, disabled bool) toolbarAction {
		selected := sidebar.Visible && containsTool(sidebar.OpenTools, id)
		return toolbarAction{
			ContextMenuAction: u.ContextMenuAction{ID: id, Label: label, Icon: icon, Disabled: disabled, Checked: &selected},
			run:               func() { d.toggleWorkspaceTool(id) },
		}
	}
	actions := []toolbarAction{
		tool("file-explorer", tr.WorkspaceFiles(), "Files01Icon", false),
		tool("source-control", tr.WorkspaceSourceControl(), "GitMergeIcon", !d.explorerGitEnabled(session.WorkspaceID)),
		{ContextMenuAction: u.ContextMenuAction{ID: "new-terminal", Label: tr.TabsNewTerminal(), Icon: "ComputerTerminal01Icon", Disabled: !d.canCreateTerminal()}, run: d.createTerminal},
		{ContextMenuAction: u.ContextMenuAction{ID: "new-browser", Label: tr.TabsNewBrowser(), Icon: "Globe02Icon", Disabled: !d.browser.available}, run: d.createBrowser},
	}
	if project := d.projectForWorkspace(session.WorkspaceID); project != nil {
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "project-commands", Label: tr.ScriptsTitle(), Icon: "PlayIcon"},
			run:               func() { d.openProjectCommands(*project, session.WorkspaceID) },
		}}, actions...)
	}
	if detailsView != nil {
		selected := detailsView.detailsOpen
		if detailsView.detailsWide {
			selected = !detailsView.detailsHidden
		}
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "details", Label: tr.ChatDetailsTitle(), Icon: "InformationCircleIcon", Checked: &selected},
			run: func() {
				if detailsView.detailsWide {
					detailsView.detailsHidden = !detailsView.detailsHidden
					// An explicit choice outranks restoring the card hidden for a gone session.
					detailsView.detailsGoneHid = false
				} else {
					detailsView.detailsOpen = !detailsView.detailsOpen
				}
			},
		}}, actions...)
	}
	label, icon := tr.WorkspaceShowTools(), "PanelRightOpenIcon"
	if sidebar.Visible {
		label, icon = tr.WorkspaceHideTools(), "PanelRightCloseIcon"
	}
	actions = append(actions, toolbarAction{
		ContextMenuAction: u.ContextMenuAction{ID: "sidebar-visibility", Label: label, Icon: icon, Disabled: len(sidebar.OpenTools) == 0 && len(sidebar.TabIDs) == 0},
		run:               func() { d.setWorkspaceSidebarVisibility(session.WorkspaceID, !sidebar.Visible) },
	})
	const padding, gap, buttonWidth = 8, 6, 28
	visible := len(actions)
	if float32(2*padding+visible*buttonWidth+(visible-1)*gap) > budget {
		for visible > 0 && float32(2*padding+buttonWidth+visible*(buttonWidth+gap)) > budget {
			visible--
		}
	}

	menu := &d.explorer.toolbarMenu
	row := n.Row(ctx.Key("workspace-toolbar")).PaddingX(padding).Gap(gap).AlignItems(n.Center)
	state := n.Local(row, "overflow", func() workspaceToolbarLayout { return workspaceToolbarLayout{} })
	focus := ""
	if state.workspace != session.WorkspaceID || state.visible != visible {
		menuWasOpen := menu.Open
		menu.Open = false
		if state.workspace == session.WorkspaceID {
			for i, action := range actions {
				if i >= visible && action.ID == state.focused {
					focus = "more"
				}
			}
			if menuWasOpen || state.focused == "more" {
				focus = "more"
				if visible == len(actions) {
					focus = actions[0].ID
				}
			}
		}
	}
	state.workspace, state.visible, state.focused = session.WorkspaceID, visible, ""
	row.Children(func() {
		for _, action := range actions[:visible] {
			control := ctx.Key(action.ID)
			variant, selected := u.ButtonGhost, false
			if action.Checked != nil {
				variant, selected = u.ButtonToggle, *action.Checked
			}
			button := t.Button(control, u.ButtonOptions{
				Label: action.Label, Variant: variant, Size: "icon-sm", Disabled: action.Disabled, Selected: selected,
				Children: func() { n.Icon(control, icons.Get(action.Icon, false)).Size(16, 16).AccessHidden(true) },
			}).Width(buttonWidth)
			if action.Checked == nil {
				button.Radius(u.RadiusLG)
			}
			if action.ID == "details" {
				button.Expanded(selected)
			}
			if action.ID == "sidebar-visibility" {
				button.Expanded(sidebar.Visible)
				if !action.Disabled && (button.Hovered() || button.FocusVisible()) {
					button.Background(t.Tokens.Color("background"))
					t.Tokens.Elevate(button, "whisper")
				} else {
					button.TextColor(t.Tokens.Color("muted-foreground"))
				}
			}
			if focus == action.ID {
				button.Focus()
			}
			if button.Focused() {
				state.focused = action.ID
			}
			if t.TooltipWithOptions(control, button, action.Label, tip).Clicked() {
				if action.ID == "details" && detailsView.detailsWide {
					button.Focus()
				}
				action.run()
			}
			if action.ID == "details" {
				d.chatDetailsPopup(control, detailsTab, detailsView, button)
			}
		}
		if visible < len(actions) {
			control := ctx.Key("more-actions")
			label := tr.CommonMoreActions()
			button := t.Button(control, u.ButtonOptions{
				Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open,
				Children: func() { n.Icon(control, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true) },
			}).Width(buttonWidth).Radius(u.RadiusLG)
			if focus == "more" {
				button.Focus()
			}
			if button.Focused() {
				state.focused = "more"
			}
			if !menu.Open {
				t.TooltipWithOptions(control, button, label, tip)
			}
			overflow := make([]u.ContextMenuAction, 0, len(actions)-visible)
			for _, action := range actions[visible:] {
				overflow = append(overflow, action.ContextMenuAction)
			}
			menu.AlignEnd = true
			if id := t.ContextMenu(control, menu, button, overflow); id != "" {
				for _, action := range actions[visible:] {
					if action.ID == id && !action.Disabled {
						action.run()
						break
					}
				}
			}
			if visible == 0 && detailsView != nil {
				d.chatDetailsPopup(control, detailsTab, detailsView, button)
			}
		}

	})
}
func (d *desktop) main(ctx *n.Context, widths app.ShellWidths) {
	open := d.explorerVisible()
	var v *explorerView
	row := n.Row(ctx).Key("workspace-with-tools").Fill().MinWidth(0)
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
		if shown > 0 && d.data.Session != nil && d.explorer.activeWorkspace == d.data.Session.WorkspaceID {
			v = d.explorer.views[d.explorer.activeWorkspace]
		}
	}
	watch := v
	if watch == nil && d.data != nil && d.data.Session != nil && d.explorerGitEnabled(d.data.Session.WorkspaceID) {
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
		n.Box(ctx).Key("workspace-main").Grow(1).MinWidth(0).FillHeight().Children(func() { d.workspaceContent(ctx) })
		if open {
			d.resizeExplorer(ctx, widths, shown)
		}
		// Clip the expanded contents during close so the tree does not reflow
		// to zero or receive focus while leaving the screen.
		n.Box(ctx).Key("workspace-tools-clip").Width(shown).MinWidth(0).MaxWidth(shown).FillHeight().Shrink(0).Clip().
			Disabled(!open).DimDisabled(false).AccessHidden(!open).Children(func() {
			if v == nil {
				return
			}
			n.Box(ctx).Width(d.explorer.panelWidth).MinWidth(0).FillHeight().Shrink(0).
				BorderWidth(0, 0, 0, 1).BorderColor(d.theme.Tokens.Color("edge")).Children(func() {
				if d.explorer.tools == nil {
					d.explorer.tools = &u.MorphingTabsView{}
				}
				workspace := d.data.Session.WorkspaceID
				sidebar := d.presentedWorkspaceSession().Sidebar
				active := sidebar.ActiveTabID
				if active == nil {
					active = sidebar.ActiveTool
				}
				resources := make(map[string]c.WorkspaceTab, len(sidebar.TabIDs))
				for _, tab := range d.data.Session.Tabs {
					if id := tab.TabIdentity().ID; containsTool(sidebar.TabIDs, id) {
						resources[id] = tab
					}
				}
				var items []u.MorphingTabsItem
				for _, id := range sidebar.ItemOrder {
					switch id {
					case "file-explorer":
						items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.WorkspaceFiles(), Title: d.tr.WorkspaceFiles()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("Files01Icon", false)).Size(16, 16) }})
					case "source-control":
						items = append(items, u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id, Label: d.tr.WorkspaceSourceControl(), Title: d.tr.WorkspaceSourceControl()}, Icon: func(ctx *n.Context) { n.Icon(ctx, icons.Get("GitMergeIcon", false)).Size(16, 16) }})
					default:
						if tab := resources[id]; tab != nil {
							items = append(items, d.workspaceResourceTab(d.data.Session.WorkspaceID, tab))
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
						d.sourcePanel(ctx.Key("source-control"), v.workspace)
					}
				}
				d.theme.MorphingTabs(ctx, d.explorer.tools, u.MorphingTabsOptions{Items: items, Value: active, AriaLabel: d.tr.WorkspaceTools(), PanelOverlay: renderActiveTool, Callbacks: u.MorphingTabsCallbacks{OnValueChange: func(id string) {
					if resources[id] != nil {
						d.activateChatTab(id)
						return
					}
					d.openWorkspaceTool(workspace, id)
				}, OnOrderChange: func(ids []string, _ string) {
					if !d.workspaceUnavailable(workspace) {
						requested := slices.Clone(ids)
						d.changeWorkspaceSession(workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
							return core.ReorderWorkspaceSidebarTabs(current, rebaseTabOrder(current.Sidebar.ItemOrder, requested))
						})
					}
				}, OnClose: func(id string) {
					if resources[id] != nil {
						d.closeChatTab(id)
						return
					}
					if !d.workspaceUnavailable(workspace) {
						d.changeWorkspaceSession(workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
							return closeWorkspaceTool(current, id)
						})
					}
				}}, StyleRoot: func(e n.Element) { e.Radius(0) }})
			})
		})
	})
	if watch != nil {
		d.startExplorerWatch(watch)
	}
}
func (d *desktop) resizeExplorer(ctx *n.Context, widths app.ShellWidths, shown float32) {
	// Keep the hit target inside the tools pane so the adjacent scrollbar can be dragged.
	const handleWidth = 8
	handle := n.Box(ctx).Key("workspace-tools-resize").Absolute().Right(shown-handleWidth).Top(0).Bottom(0).Width(handleWidth).ZIndex(50).Role(n.RoleSeparator).Label(d.tr.WorkspaceResizeTools()).Orientation(n.Vertical).Range(240, float64(widths.MaxTools), float64(widths.Tools)).Focusable().Cursor(n.CursorResizeColumn)
	if dx, _, down := handle.Dragged(); down {
		if !d.explorer.resizing {
			d.explorer.width = max(240, min(shown, widths.MaxTools))
			d.explorer.resizing = true
		}
		d.explorer.width -= dx
		ctx.Invalidate()
	} else if d.explorer.resizing {
		d.explorer.resizing = false
		d.setWorkspaceToolsWidth(int(max(240, min(d.explorer.width, widths.MaxTools))))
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
			d.setWorkspaceToolsWidth(int(max(240, min(w, widths.MaxTools))))
		}
	}
}
func (d *desktop) setWorkspaceToolsWidth(width int) {
	workspace := d.data.Session.WorkspaceID
	if d.workspaceUnavailable(workspace) {
		return
	}
	if d.workspaceToolsWidth == nil {
		d.workspaceToolsWidth = make(map[string]*int)
	}
	intent := &width
	d.workspaceToolsWidth[workspace] = intent
	d.enqueueWorkspaceOperation(workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		return d.persistWorkspaceChange(ctx, workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			next := *current
			next.Sidebar.Width = width
			return &next, nil
		})
	}, func(err error) {
		if d.workspaceToolsWidth[workspace] == intent {
			delete(d.workspaceToolsWidth, workspace)
		}
		if err != nil {
			d.reportWorkspaceError(err, "workspace.errors.generic")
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
	gitEnabled := d.explorerGitEnabled(v.workspace)
	if gitEnabled {
		if source := d.sourceControl.workspaces[v.workspace]; source != nil {
			d.reloadSourceStatus(source)
		} else {
			d.sourceWorkspaceFor(v.workspace)
		}
	}
	unsubscribe := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.FilesChanged == nil && envelope.Event.GitChanged == nil {
			return
		}
		mygo.RunOnMain(func() {
			if d.explorer.views[v.workspace] != v || v.watchGeneration != generation {
				return
			}
			if event := envelope.Event.GitChanged; event != nil && event.WorkspaceID == v.workspace {
				d.refreshExplorerGit(v)
				if source := d.sourceControl.workspaces[v.workspace]; source != nil {
					clear(source.refs.loaded)
					d.sourceChanged(v.workspace)
				} else {
					// The sidebar also needs HEAD metadata when Source Control
					// has never been opened for this Workspace.
					d.sourceWorkspaceFor(v.workspace)
				}
			}
			if event := envelope.Event.FilesChanged; event != nil && event.WorkspaceID == v.workspace {
				d.sourceChanged(v.workspace)
				changes := []app.ExplorerWatchChange{}
				for _, change := range event.Changes {
					changes = append(changes, app.ExplorerWatchChange{Path: change.RelativePath, Change: change.Change, Directory: change.IsDirectory != nil && *change.IsDirectory})
				}
				action := app.ReconcileExplorerChanges(v.directories, changes, event.Overflow)
				for _, p := range action.Purge {
					d.purgeExplorerSubtree(v, p)
				}
				if action.FullRefresh {
					d.refreshExplorer(v)
				} else {
					for _, p := range action.Refresh {
						d.loadExplorerDirectory(v, p, true)
					}
					d.refreshExplorerGit(v)
				}
				if event.Overflow && d.data.Session != nil && d.data.Session.WorkspaceID == v.workspace {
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
	d.refreshExplorer(v)
	go func() {
		err := d.client.Request(context.Background(), "files.watch", c.FileRequest{WorkspaceID: v.workspace}, nil)
		filesStarted := err == nil
		gitStarted := false
		if err == nil && gitEnabled {
			err = d.client.Request(context.Background(), "git.watch", c.FileRequest{WorkspaceID: v.workspace}, nil)
			gitStarted = err == nil
		}
		release := func() {
			unsubscribe()
			go func() {
				if gitStarted {
					_ = d.client.Request(context.Background(), "git.unwatch", c.FileRequest{WorkspaceID: v.workspace}, nil)
				}
				if filesStarted {
					_ = d.client.Request(context.Background(), "files.unwatch", c.FileRequest{WorkspaceID: v.workspace}, nil)
				}
			}()
		}
		mygo.RunOnMain(func() {
			if v.watchGeneration != generation || !v.watchStarted {
				release()
				return
			}
			v.cancel = release
			if err != nil {
				d.explorerError(v, err)
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) explorerGitEnabled(workspace string) bool {
	if d.data == nil {
		return false
	}
	for _, project := range d.data.Projects {
		for _, w := range project.Workspaces {
			if w.ID == workspace {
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
	}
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
		id = v.workspace
	}
	if d.explorer.activeWorkspace == id {
		return
	}
	if previous := d.explorer.views[d.explorer.activeWorkspace]; previous != nil {
		d.stopExplorerView(previous)
	}
	d.explorer.activeWorkspace = id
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
