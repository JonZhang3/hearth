package main

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"strings"
	"time"
)

// worktreeRow is shared by the Project tree and pinned Worktree subtree.
func (d *desktop) worktreeRow(ctx *n.Context, project c.ProjectWithWorktrees, w c.Worktree, region string, selection sidebarAgentSelection) {
	t, tr := d.theme, d.tr
	if d.collapsedWorktrees == nil {
		d.collapsedWorktrees = map[string]bool{}
	}
	bottom := float32(8)
	if region == "pins" {
		bottom = 0
	}
	container := n.Column(ctx).Key(region+":"+w.ID).FillWidth().Padding(0, 0, bottom, 0)
	menu := d.worktreeMenus[region+":"+w.ID]
	keep := d.sidebarWorktreeFocus == w.ID || d.sidebarChatActions.focusWorktree == w.ID || menu != nil && menu.Open
	if d.data.Application.CurrentWorktreeID != nil && *d.data.Application.CurrentWorktreeID == w.ID {
		keep = true
	}
	d.sidebarBlock(ctx, container, region+":worktree:"+w.ID, 30+bottom, keep, func() {
		target := c.SidebarTarget{Kind: "worktree", ID: w.ID}
		card := n.Column(ctx).FillWidth().Radius(u.Radius2XL).Border(1, n.Transparent).Clip()
		collapsed := d.collapsedWorktrees[w.ID]
		selected := d.data.Application.CurrentView == "worktree" && d.data.Application.CurrentWorktreeID != nil && *d.data.Application.CurrentWorktreeID == w.ID
		fill := n.Transparent
		if selected {
			fill = t.Tokens.Color("state-hover").Alpha(.5)
			card.BorderColor(t.Tokens.Color("edge"))
		}
		if !ctx.Preferences().ReduceMotion {
			fill = card.AnimateColor("worktree-selection", fill, t.Tokens.Animation("motion-base", "easing-standard"))
		}
		card.Background(fill).Children(func() {
			row := n.Row(ctx).FillWidth().PaddingEnd(6).Radius(u.RadiusLG).AlignItems(n.Center)
			row.Children(func() {
				source := w.Path
				parts := strings.FieldsFunc(strings.TrimRight(source, "/\\"), func(r rune) bool { return r == '/' || r == '\\' })
				if len(parts) > 0 {
					source = parts[len(parts)-1]
				} else {
					source = tr.NavigationFolder()
				}
				if w.Branch != nil && *w.Branch != "" {
					source = *w.Branch
				}
				label := source
				if w.DisplayName != nil && *w.DisplayName != nil {
					label = **w.DisplayName
				}
				hostLabel := ""
				hostID := ""
				if project.HostBindings != nil && w.BindingID != nil {
					for _, binding := range *project.HostBindings {
						if binding.ID == *w.BindingID && binding.Host.Kind == "ssh" {
							if binding.Label != nil {
								hostLabel = *binding.Label
							}
							if binding.Host.ConnectionProfileID != nil {
								hostID = *binding.Host.ConnectionProfileID
							}
						}
					}
				}
				if hostLabel != "" {
					label += " · " + hostLabel
				}
				accessibleLabel := label
				if hostID != "" {
					status := "disconnected"
					if state, ok := d.sshAuth.connections[hostID]; ok {
						status = state.Status
					}
					accessibleLabel = "SSH · " + d.worktreeSSHStatusLabel(status) + " " + label
				}
				if region == "pins" {
					accessibleLabel += " " + project.Project.Name
				}
				button := d.theme.ButtonBase(ctx, d.worktreeUnavailable(w.ID)).Label(accessibleLabel).DimDisabled(false).Grow(1).Width(0).Height(28).Padding(0, 6, 0, 12).Gap(8).Radius(u.RadiusLG).FontSize(t.UIFontSize).FontWeight(400).Justify(n.Start).AlignItems(n.Center).Drag(sidebarDragPayload(target, region))
				// The first row meets the disclosure clip. Keep the ring inside the button.
				button.FocusRingOffset(-2)
				if selected {
					button.Expanded(!collapsed)
				}
				icon := func() {
					badge := ""
					if hostID != "" {
						badge = "remote"
					}
					d.sidebarBadgedIcon(ctx, func() n.Element { return n.Icon(ctx, icons.Get("GitBranchIcon", false)) }, badge, d.sshAuth.connections[hostID].Status)
				}
				button.Children(func() {
					icon()
					n.Row(ctx).Grow(1).Width(0).Gap(4).AlignItems(n.Center).Children(func() {
						n.Text(ctx, label).Shrink(1).MinWidth(0).SingleLine()
						if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != source {
							n.Text(ctx, "·").TextColor(t.Tokens.Color("muted-foreground"))
							n.Text(ctx, source).MaxWidthPercent(45).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
						}
					})
					if region == "pins" {
						n.Text(ctx, project.Project.Name).MaxWidthPercent(35).Shrink(0).SingleLine().TextColor(t.Tokens.Color("faint-foreground"))
					}
				})
				if w.Availability == "unavailable" {
					button.TextColor(t.Tokens.Color("muted-foreground"))
				}
				d.sidebarDragPreview(ctx, button, row, label, icon)
				d.sidebarDragScroll(ctx, button)
				if button.Clicked() && !d.worktreeUnavailable(w.ID) {
					if selected && !d.sidebarNavigating {
						d.toggleSidebarDisclosure("worktree", w.ID)
					} else {
						d.selectWorktree(w.ID)
					}
				}
				if d.sidebarWorktreeFocus == w.ID || d.sidebarChatActions.focusWorktree == w.ID {
					button.Focus()
					if button.Focused() {
						d.sidebarWorktreeFocus = ""
						d.sidebarChatActions.focusWorktree = ""
					} else {
						ctx.AnimationFrame()
					}
				}
				d.renderWorktreeOrderMenu(ctx, button, w, region, hostID)

				action := tr.NavigationCollapseWorktree()
				if collapsed {
					action = tr.NavigationExpandWorktree()
				}
				toggle := t.Button(ctx, u.ButtonOptions{Label: action, Variant: u.ButtonGhost, Size: "icon", Expanded: !collapsed, Children: func() {
					icon := n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14)
					angle := float32(0)
					if !collapsed {
						angle = 90
					}
					if !ctx.Preferences().ReduceMotion {
						angle = icon.AnimateTo("disclosure", angle, n.Animation{Duration: 200 * time.Millisecond})
					}
					icon.Rotate(angle)
				}}).Size(24, 24).FocusRingOffset(-2)
				if !collapsed && !toggle.Hovered() && !toggle.Pressed() {
					toggle.Background(n.Transparent)
				}
				if toggle.Clicked() {
					d.toggleSidebarDisclosure("worktree", w.ID)
				}
			})
			hover := n.Transparent
			if row.Hovered() {
				hover = t.Tokens.Color("state-hover")
			}
			if !ctx.Preferences().ReduceMotion {
				hover = row.AnimateColor("row-hover", hover, t.Tokens.Animation("motion-base", "easing-standard"))
			}
			row.Background(hover)
			cardDetails := n.Local(row, "worktree-details", func() u.HoverCardState { return u.HoverCardState{} })
			d.worktreeHoverDetails(ctx, cardDetails, row, project, w, region)
			state := n.Local(card, "contents", func() u.DisclosureState { return u.DisclosureState{} })
			t.SidebarDisclosure(ctx, state, !collapsed, func() {
				d.worktreeChatRows(ctx, w.ID, true, selection)
			})
			if collapsed {
				d.worktreeChatRows(ctx, w.ID, false, selection)
			}
			d.sidebarDrop(ctx, card, row, target, region)
		})
	})
}

func (d *desktop) renderWorktreeOrderMenu(ctx *n.Context, anchor n.Element, w c.Worktree, region string, remoteHost string) {
	if d.worktreeMenus == nil {
		d.worktreeMenus = map[string]*u.ContextMenuState{}
	}
	key := region + ":" + w.ID
	menu := d.worktreeMenus[key]
	if menu == nil {
		menu = &u.ContextMenuState{FitContent: true}
		d.worktreeMenus[key] = menu
	}
	target := c.SidebarTarget{Kind: "worktree", ID: w.ID}
	label, icon := d.tr.NavigationRemoveWorktree(), "Delete02Icon"
	if remoteHost != "" {
		label, icon = d.tr.NavigationDetachWorktree(), "Unlink02Icon"
	}
	actions := []u.ContextMenuAction{
		{IconActions: d.sidebarOrderActions(target, region)},
		{},
		{ID: "rename", Label: d.tr.NavigationRenameWorktree(), Icon: "PencilEdit01Icon", Disabled: d.worktreeUnavailable(w.ID)},
		{},
		{ID: "remove", Label: label, Icon: icon, Destructive: true, Disabled: d.worktreeUnavailable(w.ID) || w.IsMainWorktree && remoteHost == ""},
	}
	action := d.theme.SecondaryContextMenu(ctx, menu, anchor, actions)
	if action == "remove" {
		d.openSidebarWorktreeRemoval(w, remoteHost)
	}
	if action == "rename" {
		s := &d.worktreeRename
		s.worktree, s.open, s.err, s.remoteHost = w.ID, true, nil, remoteHost
		s.name = worktreeSidebarName(w)
	}
	d.applySidebarOrderAction(target, region, action)
}
