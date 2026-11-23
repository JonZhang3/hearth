package main

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"strings"
	"time"
)

// workspaceRow is shared by the Project tree and pinned Workspace subtree.
func (d *desktop) workspaceRow(ctx *n.Context, project c.ProjectWithWorkspaces, w c.Workspace, region string, selection sidebarAgentSelection) {
	t, tr := d.theme, d.tr
	if d.collapsedWorkspaces == nil {
		d.collapsedWorkspaces = map[string]bool{}
	}
	bottom := float32(8)
	if region == "pins" {
		bottom = 0
	}
	container := n.Column(ctx).Key(region+":"+w.ID).FillWidth().Padding(0, 0, bottom, 0)
	menu := d.workspaceMenus[region+":"+w.ID]
	keep := d.sidebarWorkspaceFocus == w.ID || d.sidebarChatActions.focusWorkspace == w.ID || menu != nil && menu.Open
	if d.data.Application.CurrentWorkspaceID != nil && *d.data.Application.CurrentWorkspaceID == w.ID {
		keep = true
	}
	d.sidebarBlock(ctx, container, region+":workspace:"+w.ID, 30+bottom, keep, func() {
		target := c.SidebarTarget{Kind: "workspace", ID: w.ID}
		card := n.Column(ctx).FillWidth().Radius(u.Radius2XL).Border(1, n.Transparent).Clip()
		collapsed := d.collapsedWorkspaces[w.ID]
		selected := d.data.Application.CurrentView == "workspace" && d.data.Application.CurrentWorkspaceID != nil && *d.data.Application.CurrentWorkspaceID == w.ID
		fill := n.Transparent
		if selected {
			fill = t.Tokens.Color("state-hover").Alpha(.5)
			card.BorderColor(t.Tokens.Color("edge"))
		}
		if !ctx.Preferences().ReduceMotion {
			fill = card.AnimateColor("workspace-selection", fill, t.Tokens.Animation("motion-base", "easing-standard"))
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
					accessibleLabel = "SSH · " + d.workspaceSSHStatusLabel(status) + " " + label
				}
				if region == "pins" {
					accessibleLabel += " " + project.Project.Name
				}
				button := d.theme.ButtonBase(ctx, d.workspaceUnavailable(w.ID)).Label(accessibleLabel).DimDisabled(false).Grow(1).Width(0).Height(28).Padding(0, 6, 0, 12).Gap(8).Radius(u.RadiusLG).FontSize(t.UIFontSize).FontWeight(400).Justify(n.Start).AlignItems(n.Center).Drag(sidebarDragPayload(target, region))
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
				if button.Clicked() && !d.workspaceUnavailable(w.ID) {
					if selected && !d.sidebarNavigating {
						d.toggleSidebarDisclosure("workspace", w.ID)
					} else {
						d.selectWorkspace(w.ID)
					}
				}
				if d.sidebarWorkspaceFocus == w.ID || d.sidebarChatActions.focusWorkspace == w.ID {
					button.Focus()
					if button.Focused() {
						d.sidebarWorkspaceFocus = ""
						d.sidebarChatActions.focusWorkspace = ""
					} else {
						ctx.AnimationFrame()
					}
				}
				d.renderWorkspaceOrderMenu(ctx, button, w, region, hostID)

				action := tr.NavigationCollapseWorkspace()
				if collapsed {
					action = tr.NavigationExpandWorkspace()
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
					d.toggleSidebarDisclosure("workspace", w.ID)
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
			cardDetails := n.Local(row, "workspace-details", func() u.HoverCardState { return u.HoverCardState{} })
			d.workspaceHoverDetails(ctx, cardDetails, row, project, w, region)
			state := n.Local(card, "contents", func() u.DisclosureState { return u.DisclosureState{} })
			t.SidebarDisclosure(ctx, state, !collapsed, func() {
				d.workspaceChatRows(ctx, w.ID, true, selection)
			})
			if collapsed {
				d.workspaceChatRows(ctx, w.ID, false, selection)
			}
			d.sidebarDrop(ctx, card, row, target, region)
		})
	})
}

func (d *desktop) renderWorkspaceOrderMenu(ctx *n.Context, anchor n.Element, w c.Workspace, region string, remoteHost string) {
	if d.workspaceMenus == nil {
		d.workspaceMenus = map[string]*u.ContextMenuState{}
	}
	key := region + ":" + w.ID
	menu := d.workspaceMenus[key]
	if menu == nil {
		menu = &u.ContextMenuState{FitContent: true}
		d.workspaceMenus[key] = menu
	}
	target := c.SidebarTarget{Kind: "workspace", ID: w.ID}
	label, icon := d.tr.NavigationRemoveWorkspace(), "Delete02Icon"
	if remoteHost != "" {
		label, icon = d.tr.NavigationDetachWorkspace(), "Unlink02Icon"
	}
	actions := []u.ContextMenuAction{
		{IconActions: d.sidebarOrderActions(target, region)},
		{},
		{ID: "rename", Label: d.tr.NavigationRenameWorkspace(), Icon: "PencilEdit01Icon", Disabled: d.workspaceUnavailable(w.ID)},
		{},
		{ID: "remove", Label: label, Icon: icon, Destructive: true, Disabled: d.workspaceUnavailable(w.ID) || w.IsMainWorktree && remoteHost == ""},
	}
	action := d.theme.SecondaryContextMenu(ctx, menu, anchor, actions)
	if action == "remove" {
		d.openSidebarWorkspaceRemoval(w, remoteHost)
	}
	if action == "rename" {
		s := &d.workspaceRename
		s.workspace, s.open, s.err, s.remoteHost = w.ID, true, nil, remoteHost
		s.name = workspaceSidebarName(w)
	}
	d.applySidebarOrderAction(target, region, action)
}
