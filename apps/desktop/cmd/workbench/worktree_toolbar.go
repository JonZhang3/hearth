package main

import (
	"runtime"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type worktreeToolbarLayout struct {
	worktree, focused string
	visible           int
	hasMore           bool
}

// The rail budget excludes the tab slots and the new-tab button.
func (d *desktop) worktreeToolbar(ctx *n.Context, budget float32, session *c.WorktreeSession) {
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

	menu := &d.worktreeToolbarMenu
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
