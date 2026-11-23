package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

type projectMenuState struct {
	menus              map[string]*u.ContextMenuState
	id, region         string
	focusProject       string
	open               bool
	editOpen, editBusy bool
	ordering           bool
	editID, name       string
	icon               c.ProjectIconPreference
	editDialog         u.DialogState
	iconPicker         u.ProjectIconPickerState
}

func (d *desktop) projectRows(ctx *n.Context) {
	selection := sidebarSelection(d.presentedWorkspaceSession())
	pinned := map[string]bool{}
	for _, pin := range d.sidebarState.Pins {
		if pin.Target.Kind == "project" {
			pinned[pin.Target.ID] = true
		}
	}

	if len(d.sidebarState.Pins) > 0 {
		d.theme.SidebarGroupLabel(ctx, d.tr.NavigationPinned())
		n.Column(ctx).FillWidth().Gap(4).Padding(0, 0, 16, 0).Children(func() {
			previousProject := false
			for _, pin := range d.sidebarState.Pins {
				for _, project := range d.data.Projects {
					if pin.Target.Kind == "project" && project.Project.ID == pin.Target.ID {
						if previousProject {
							d.projectDivider(ctx.Key("pins-divider:" + project.Project.ID))
						}
						d.projectRow(ctx, project, "pins", selection)
						previousProject = true
					}
					if pin.Target.Kind == "workspace" {
						for _, workspace := range project.Workspaces {
							if workspace.ID == pin.Target.ID {
								d.workspaceRow(ctx, project, workspace, "pins", selection)
								previousProject = false
							}
						}
					}
				}
			}
		})
	}

	n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
		n.Box(ctx).Grow(1).Children(func() { d.theme.SidebarGroupLabel(ctx, d.tr.NavigationProjects()) })
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.NavigationAddProject(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: d.projectAddBlocked(), Children: func() { n.Icon(ctx, icons.Get("FolderAddIcon", false)).Size(16, 16) }}).Clicked() {
			d.openProject()
		}
	})
	if len(d.data.Projects) == 0 {
		n.Text(ctx, d.tr.NavigationNoProjects()).Padding(4, 8).TextColor(d.theme.Tokens.Color("muted-foreground"))
	}
	// A just-added project can precede the independent Sidebar refresh.
	projects := app.OrderByIDs(d.data.Projects, d.sidebarState.ProjectOrder, func(p c.ProjectWithWorkspaces) string { return p.Project.ID })
	previousProject := false
	for _, p := range projects {
		if pinned[p.Project.ID] {
			continue
		}
		if previousProject {
			d.projectDivider(ctx.Key("tree-divider:" + p.Project.ID))
		}
		d.projectRow(ctx, p, "tree", selection)
		previousProject = true
	}
	if d.sidebarChats.snapshotLoading || d.sidebarChats.snapshotErr != nil {
		n.Row(ctx.Key("agent-navigation-status")).Gap(8).Padding(4, 8).AlignItems(n.Center).FillWidth().TextColor(d.theme.Tokens.Color("muted-foreground")).FontSize(d.theme.CaptionFontSize()).Children(func() {
			if d.sidebarChats.snapshotLoading {
				d.theme.Spinner(ctx, d.tr.NavigationLoadingAgents()).Size(12, 12).AccessHidden(true)
				n.Text(ctx, d.tr.NavigationLoadingAgents())
			} else {
				n.Text(ctx, d.tr.NavigationAgentListUnavailable()).Grow(1).MinWidth(0).SingleLine()
				if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.CommonRefresh(), Variant: u.ButtonGhost, Size: "xs"}).Clicked() {
					d.loadSidebarAgentSnapshot()
				}
			}
		})
	}
}

func (d *desktop) projectDivider(ctx *n.Context) {
	n.Box(ctx).AlignSelf(n.Stretch).Height(1).Shrink(0).Margin(6, 8).
		Background(d.theme.Tokens.Color("edge")).IgnoreInput(true).AccessHidden(true)
}

func (d *desktop) projectRow(ctx *n.Context, p c.ProjectWithWorkspaces, region string, selection sidebarAgentSelection) {
	t, tr := d.theme, d.tr
	workspaces := app.OrderByIDs(p.Workspaces, d.sidebarState.WorkspaceOrders[p.Project.ID], func(w c.Workspace) string { return w.ID })
	workspaces = slices.DeleteFunc(workspaces, func(w c.Workspace) bool {
		return slices.ContainsFunc(d.sidebarState.Pins, func(pin c.SidebarPin) bool { return pin.Target.Kind == "workspace" && pin.Target.ID == w.ID })
	})
	target := c.SidebarTarget{Kind: "project", ID: p.Project.ID}
	outer := n.Column(ctx).Key(region + ":" + p.Project.ID).FillWidth().Gap(2)
	keep := d.projectMenu.focusProject == p.Project.ID || d.projectMenu.open && d.projectMenu.id == p.Project.ID
	if d.data.Application.CurrentProjectID != nil && *d.data.Application.CurrentProjectID == p.Project.ID {
		keep = true
	}
	d.sidebarBlock(ctx, outer, region+":project:"+p.Project.ID, 32, keep, func() {
		restoringFocus := d.projectMenu.focusProject == p.Project.ID
		row := n.Row(ctx).FillWidth().Height(32).Radius(u.RadiusLG).AlignItems(n.Center)
		row.Children(func() {
			icon := func() {
				d.projectMark(ctx, p.Project.ID, p.Project.IconPreference, !d.collapsed[p.Project.ID])
			}
			nameButton := t.SidebarMenuButton(ctx, p.Project.Name, false, false, func() {
				icon()
				n.Text(ctx, p.Project.Name).Grow(1).MinWidth(0).SingleLine().FontWeight(500)
			}).Grow(1).Width(0).PaddingEnd(4).Background(n.Transparent).Expanded(!d.collapsed[p.Project.ID]).Drag(sidebarDragPayload(target, region))
			// The project heads its Workspace rows, so at rest it must not read
			// lighter than them; hover and press keep the menu button's accent.
			if !nameButton.Hovered() && !nameButton.Pressed() {
				nameButton.TextColor(t.Tokens.Color("foreground"))
			}
			d.sidebarDragPreview(ctx, nameButton, row, p.Project.Name, icon)
			d.sidebarDragScroll(ctx, nameButton)
			if nameButton.Clicked() {
				d.toggleSidebarDisclosure("project", p.Project.ID)
			}
			actions := n.Row(ctx).Width(64).Shrink(0).Gap(2).PaddingEnd(4).Justify(n.End).AlignItems(n.Center)
			var trigger, create n.Element
			actions.Children(func() {
				tip := u.TooltipOptions{SideOffset: 6, HoverDelay: 300 * time.Millisecond}
				trigger = t.Button(ctx, u.ButtonOptions{Label: tr.NavigationProjectActions(), Variant: u.ButtonGhost, Size: "icon-sm", Expanded: d.projectMenu.open && d.projectMenu.id == p.Project.ID && d.projectMenu.region == region, Popup: n.PopupMenu, Children: func() { n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(14, 14) }}).FocusRingOffset(-2)
				if d.projectMenu.focusProject == p.Project.ID {
					trigger.Focus()
					if trigger.Focused() {
						d.projectMenu.focusProject = ""
					} else {
						ctx.AnimationFrame()
					}
				}
				d.renderProjectMenu(ctx, trigger, p, region)
				t.TooltipWithOptions(ctx, trigger, tr.NavigationProjectActions(), tip)
				if p.Project.VCS == "git" || projectHasLocalBinding(p) {
					label := tr.NavigationCreateWorkspace()
					if p.Project.VCS != "git" {
						label = tr.NavigationWorkspaceRequiresGit()
					}
					create = t.Button(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorkspace(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14) }}).FocusRingOffset(-2)
					if p.Project.VCS != "git" {
						create.AccessDisabled(true).Cursor(n.CursorDefault).Opacity(.5)
					}
					t.TooltipWithOptions(ctx, create, label, tip)
					if create.Clicked() && p.Project.VCS == "git" && !d.projectMutationPending(p.Project.ID) {
						d.openWorkspaceCreate(p)
					}
				}
			})
			menuOpen := d.projectMenu.open && d.projectMenu.id == p.Project.ID && d.projectMenu.region == region
			visible := row.Hovered() || nameButton.FocusVisible() || trigger.FocusVisible() || menuOpen || restoringFocus || create.Focused()
			target := float32(0)
			duration := 150 * time.Millisecond
			if visible {
				target = 1
				duration = 200 * time.Millisecond
			}
			progress := target
			if !ctx.Preferences().ReduceMotion {
				progress = actions.AnimateTo("project-actions", target, n.Animation{Duration: duration, Ease: n.CubicBezier(.22, 1, .36, 1)})
			}
			actions.Opacity(progress).Translate(4*(1-progress), 0)
			// CSS pointer-events:none does not remove the hidden button from Tab order.
			trigger.HitTest(func(float32, float32, n.Rect) bool { return visible })
			if create.Valid() {
				create.HitTest(func(float32, float32, n.Rect) bool { return visible && !menuOpen }).AccessHidden(menuOpen).IgnoreInput(menuOpen)
				if menuOpen {
					create.Opacity(0)
				}
			}
			fill := n.Transparent
			if row.Hovered() || nameButton.FocusVisible() || trigger.FocusVisible() {
				fill = t.Tokens.Color("state-hover")
			}
			if !ctx.Preferences().ReduceMotion {
				fill = row.AnimateColor("row-hover", fill, t.Tokens.Animation("motion-base", "easing-standard"))
			}
			row.Background(fill)

		})

		if len(workspaces) > 0 {
			disclosure := n.Local(row, "project-disclosure", func() u.DisclosureState { return u.DisclosureState{} })
			t.SidebarDisclosure(ctx, disclosure, !d.collapsed[p.Project.ID], func() {
				n.Column(ctx).FillWidth().Padding(0, 0, 0, 6).Gap(2).Children(func() {
					for _, w := range workspaces {
						d.workspaceRow(ctx, p, w, "tree", selection)
					}
				})
			})
		}
		d.sidebarDrop(ctx, outer, row, target, region)
	})
}
func (d *desktop) renderProjectMenu(ctx *n.Context, trigger n.Element, p c.ProjectWithWorkspaces, region string) {
	s, t, tr := &d.projectMenu, d.theme, d.tr
	if s.menus == nil {
		s.menus = map[string]*u.ContextMenuState{}
	}
	key := region + ":" + p.Project.ID
	menu := s.menus[key]
	if menu == nil {
		menu = &u.ContextMenuState{FitContent: true}
		s.menus[key] = menu
	}
	target := c.SidebarTarget{Kind: "project", ID: p.Project.ID}
	actions := []u.ContextMenuAction{
		{IconActions: d.sidebarOrderActions(target, region)},
		{},
		{ID: "script", Label: tr.ScriptsAdd(), Icon: "Add01Icon", Disabled: d.projectMutationPending(p.Project.ID)},
		{ID: "edit", Label: tr.NavigationEditProject(), Icon: "Edit02Icon", Disabled: d.projectMutationPending(p.Project.ID)},
		{ID: "ssh", Label: tr.SshBindProject(), Icon: "FolderCloudIcon", Disabled: d.projectMutationPending(p.Project.ID)},
		{},
		{ID: "remove", Label: tr.NavigationRemoveProject(), Icon: "Delete02Icon", Destructive: true, Disabled: d.projectMutationPending(p.Project.ID)},
	}
	action := t.ContextMenu(ctx, menu, trigger, actions)
	if menu.Open || action != "" || s.id == p.Project.ID && s.region == region {
		s.id = p.Project.ID
		s.region = region
		s.open = menu.Open
	}
	if d.applySidebarOrderAction(target, region, action) {
		return
	}
	switch action {
	case "ssh":
		d.openSSHProject(p)
	case "remove":
		d.openProjectRemoval(p)
	case "script":
		d.openScriptEditor(p)
	case "edit":
		s.editID = p.Project.ID
		s.name = p.Project.Name
		s.icon = p.Project.IconPreference
		s.iconPicker = u.ProjectIconPickerState{}
		s.editOpen = true
		d.failure = ""
	}
}
func (d *desktop) mutateSidebar(target c.SidebarTarget, run func() (*c.SidebarState, error)) {
	if d.projectMenu.ordering {
		return
	}
	d.projectMenu.ordering = true
	d.failure = ""
	d.runCloseWork(func() {
		state, err := run()
		if err == nil {
			state, err = d.client.GetSidebarState(context.Background())
		}
		mygo.RunOnMain(func() {
			d.projectMenu.ordering = false
			if err != nil {
				d.failure = err.Error()
			} else {
				d.sidebarState = state
				if target.Kind == "project" {
					d.projectMenu.focusProject = target.ID
				} else {
					d.sidebarWorkspaceFocus = target.ID
				}
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) projectDialogs(ctx *n.Context) {
	s, t, tr := &d.projectMenu, d.theme, d.tr
	for _, menu := range d.workspaceMenus {
		t.ContextMenuExit(ctx, menu)
	}
	for _, menu := range s.menus {
		t.ContextMenuExit(ctx, menu)
	}
	t.DialogContent(ctx, &s.editDialog, &s.editOpen, u.DialogOptions{Title: tr.NavigationEditProject(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.editBusy && !s.iconPicker.Open }}, func(n.Element) {
		t.DialogTitle(ctx, tr.NavigationEditProject())
		var input n.Element
		t.InputGroup(ctx, u.InputGroupOptions{Label: tr.NavigationProjectName(), Disabled: s.editBusy}, func(group *u.InputGroupContent) {
			group.Addon(u.InlineStart, func() {
				t.ProjectIconPicker(ctx, &s.iconPicker, &s.icon, tr, s.editBusy, func() {
					d.projectMark(ctx, s.editID, s.icon, false)
				})
			}).PaddingEnd(0)
			input = group.Input(&s.name, u.FieldOptions{Label: tr.NavigationProjectName()}).MaxLength(160)
		})
		if d.failure != "" {
			t.FieldError(ctx, d.failure)
		}
		save := false
		t.DialogFooter(ctx).Children(func() {
			save = t.Button(ctx, u.ButtonOptions{Label: tr.WorkspaceSave(), Disabled: s.editBusy || strings.TrimSpace(s.name) == ""}).Clicked()
		})
		if (save || input.Submitted()) && !s.editBusy && strings.TrimSpace(s.name) != "" {
			d.saveProject()
		}
	})
}
func (d *desktop) saveProject() {
	s := &d.projectMenu
	icon := s.icon
	input := c.ProjectUpdateInput{ProjectID: s.editID, Name: strings.TrimSpace(s.name), IconPreference: &icon}
	s.editBusy = true
	d.failure = ""
	d.runCloseWork(func() {
		updated, err := d.client.UpdateProject(context.Background(), input)
		mygo.RunOnMain(func() {
			s.editBusy = false
			if err != nil {
				d.failure = err.Error()
			} else {
				for i := range d.data.Projects {
					if d.data.Projects[i].Project.ID == updated.Project.ID {
						d.data.Projects[i] = *updated
					}
				}
				delete(d.projectIcons, updated.Project.ID)
				s.editOpen = false
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) projectMutationPending(id string) bool {
	return d.runtimeRecovering ||
		d.projectMenu.editBusy && d.projectMenu.editID == id ||
		d.removal != nil && d.removal.busy && d.removal.project.Project.ID == id
}
