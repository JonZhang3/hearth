package main

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type chatToolbarLayout struct {
	worktree, focused string
	visible           int
	hasMore           bool
}

// The rail budget excludes the tab slots and the new-tab button.
func (d *desktop) chatToolbar(ctx *n.Context, budget float32, session *c.ChatView) {
	sidebar, t, tr := session.Sidebar, d.theme, d.tr
	tip := u.TooltipOptions{Side: n.AnchorBottom}
	_, detailsView := d.mainChatDetails()
	type toolbarAction struct {
		u.ContextMenuAction
		run func()
	}
	// Tools and resources open from the right Sidebar's launcher and menu.
	missing := !d.worktreeAvailable(session.WorktreeID)
	var actions []toolbarAction

	d.watchCommandRuns()
	project := d.projectForWorktree(session.WorktreeID)
	commandsLabel := tr.ScriptsTitle()
	if running := d.runningCommands(session.WorktreeID); running > 0 {
		commandsLabel += " · " + tr.ScriptsRunningCount(running)
	}
	if project != nil && !project.Standalone() {
		// In the overflow menu, the commands open where they are managed.
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "project-commands", Label: commandsLabel, Icon: "PlayIcon", Disabled: missing},
			run:               func() { d.openProjectCommands(*project, session.WorktreeID) },
		}}, actions...)
	}
	// The details toggle serves the view's Chat, or its agent Terminal
	// session, whose card always floats.
	var details struct {
		selected bool
		trigger  *time.Time
		toggle   func()
	}
	if detailsView != nil {
		details.selected = detailsView.detailsLayoutReady && detailsView.detailsVisible()
		details.trigger = &detailsView.detailsTriggerFrame
		details.toggle = func() {
			if !detailsView.detailsWide {
				detailsView.detailsCompactOpen = !details.selected
				return
			}
			detailsView.detailsHidden = details.selected
			// An explicit choice outranks restoring the card hidden for a gone session.
			detailsView.detailsGoneHid = false
		}
	} else if terminal := d.presentedTerminalDetails(); terminal != nil {
		details.selected = terminal.detailsOpen
		details.trigger = &terminal.detailsTriggerFrame
		details.toggle = func() { terminal.detailsOpen = !details.selected }
	}
	if details.toggle != nil {
		selected := details.selected
		actions = append([]toolbarAction{{
			ContextMenuAction: u.ContextMenuAction{ID: "details", Label: tr.ChatDetailsTitle(), Icon: "InformationCircleIcon", Checked: &selected},
			run: func() {
				*details.trigger = ctx.Now()
				details.toggle()
			},
		}}, actions...)
	}
	const padding, gap, buttonWidth, height = 8, 6, 28, 36
	const stride = buttonWidth + gap
	widthFor := func(slots int) int { return 2*padding + slots*stride - gap }
	// The right Sidebar toggle has the last slot while the Sidebar is hidden;
	// an open Sidebar shows it at the end of its own header.
	toggleSlots := 0
	if !sidebar.Visible {
		toggleSlots = 1
	}
	visible, slots := len(actions), len(actions)+toggleSlots
	hasMore := len(actions) > 0 && float32(widthFor(slots)) > budget
	if hasMore {
		visible = max(0, min(len(actions)-1, int((budget-float32(widthFor(1+toggleSlots)))/stride)))
		slots = visible + 1 + toggleSlots
	}

	menu := &d.worktreeToolbarMenu
	row := n.Box(ctx.Key("worktree-toolbar")).Size(float32(widthFor(slots)), height).Shrink(0)
	state := n.Local(row, "overflow", func() chatToolbarLayout { return chatToolbarLayout{} })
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
				if !hasMore && len(actions) > 0 {
					focus = actions[0].ID
				}
			}
		}
	}
	*state = chatToolbarLayout{worktree: session.WorktreeID, visible: visible, hasMore: hasMore}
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
			slot := toggleSlots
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
					*details.trigger = ctx.Now()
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
				// Hovering reads the running commands' ports for the tooltip.
				label := action.Label
				if button.Hovered() {
					d.refreshCommandPorts(session.WorktreeID)
				}
				if ports := d.commandPortsSummary(session.WorktreeID); ports != "" {
					label += " · " + ports
				}
				if t.TooltipWithOptions(control, button, label, tip).Clicked() {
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
		position(more, toggleSlots, hasMore)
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

		if !sidebar.Visible {
			toggle := d.rightSidebarToggle(ctx, session, tip)
			toggle.Absolute().Width(buttonWidth).Top((height - buttonWidth) / 2).Right(padding)
		}
	})
}

// rightSidebarToggle shows and hides the presented view's right Sidebar. It
// sits at the end of the Worktree toolbar while the Sidebar is hidden and at
// the end of the Sidebar header while it is shown.
func (d *desktop) rightSidebarToggle(ctx *n.Context, session *c.ChatView, tip u.TooltipOptions) n.Element {
	sidebar, t := session.Sidebar, d.theme
	control := ctx.Key("sidebar-visibility")
	label, icon := d.tr.ViewShowSidebar(), "PanelRightOpenIcon"
	if sidebar.Visible {
		label, icon = d.tr.ViewHideSidebar(), "PanelRightCloseIcon"
	}
	// An empty Sidebar shows what it can open.
	toggle := t.Button(control, u.ButtonOptions{
		Label: label, Variant: u.ButtonGhost, Size: "icon-sm",
		Children: func() { n.Icon(control, icons.Get(icon, false)).Size(16, 16).AccessHidden(true) },
	}).Radius(u.RadiusLG).Expanded(sidebar.Visible)
	// Keyboard focus follows the toggle to its other place.
	if focus := d.rightSidebar.toggleFocus; focus != nil {
		if ctx.Now().Sub(focus.at) > 2*time.Second {
			d.rightSidebar.toggleFocus = nil
		} else if focus.view == session.ViewIdentity() && focus.visible == sidebar.Visible {
			d.rightSidebar.toggleFocus = nil
			toggle.Focus()
		}
	}
	if toggle.Hovered() || toggle.FocusVisible() {
		toggle.Background(t.Tokens.Color("background"))
	} else {
		toggle.TextColor(t.Tokens.Color("muted-foreground"))
	}
	if t.TooltipWithOptions(control, toggle, label, tip).Clicked() {
		d.rightSidebar.toggleFocus = nil
		keyboard := toggle.FocusVisible()
		if d.setViewSidebarVisibility(session.WorktreeID, !sidebar.Visible) && keyboard {
			d.rightSidebar.toggleFocus = &sidebarToggleFocus{view: session.ViewIdentity(), visible: !sidebar.Visible, at: ctx.Now()}
		}
	}
	return toggle
}
