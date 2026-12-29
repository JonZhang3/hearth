package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

type projectMenuState struct {
	menus map[string]*u.ContextMenuState
	// createMenus hold each Project row's menu for starting a conversation.
	createMenus map[string]*u.ContextMenuState
	// hostProviders hold what each SSH host can start in a Terminal.
	hostProviders map[string]*hostProviderList

	id, region   string
	focusProject string
	open         bool
	ordering     bool
}

type hostProviderList struct {
	entries []c.ProviderSettingsEntry
	loading bool
}

// terminalProviders lists the Providers that can start in a Worktree's
// Terminal: this computer's, or its SSH host's. reload asks the host again,
// and the last answer shows meanwhile.
func (d *desktop) terminalProviders(worktree string, reload bool) []c.ProviderSettingsEntry {
	profile := d.worktreeSSHProfile(worktree)
	if profile == "" {
		return d.sidebarProviders.entries
	}
	if d.projectMenu.hostProviders == nil {
		d.projectMenu.hostProviders = map[string]*hostProviderList{}
	}
	list := d.projectMenu.hostProviders[profile]
	if list == nil {
		list = &hostProviderList{}
		d.projectMenu.hostProviders[profile] = list
	}
	if reload && !list.loading && d.worktreeReachable(worktree) {
		list.loading = true
		go func() {
			entries, err := d.client.ListHostProviders(context.Background(), c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &profile})
			mygo.RunOnMain(func() {
				list.loading = false
				if err == nil {
					list.entries = entries
				}
				d.window.Invalidate()
			})
		}()
	}
	return list.entries
}

func (d *desktop) projectRows(ctx *n.Context) {
	selection := sidebarSelection(d.presentedChatView())
	pinned := map[string]bool{}
	for _, pin := range d.sidebarState.Pins {
		if pin.Target.Kind == "project" {
			pinned[pin.Target.ID] = true
		}
	}

	if slices.ContainsFunc(d.sidebarState.Pins, func(pin c.SidebarPin) bool { return pin.Target.Kind == "project" }) {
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
				}
			}
		})
	}

	d.sidebarGroupHeader(ctx, sidebarProjectsGroup, d.tr.NavigationProjects(), func() {
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.NavigationAddProject(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: d.projectAddBlocked(), Children: func() { n.Icon(ctx, icons.Get("FolderAddIcon", false)).Size(16, 16) }}).Clicked() {
			d.openProject()
		}
	})
	d.sidebarGroupContent(ctx, sidebarProjectsGroup, func() {
		if len(d.namedProjects()) == 0 {
			d.sidebarGroupEmpty(ctx.Key("empty-projects"), d.tr.NavigationNoProjects(), false)
		}
		// A just-added project can precede the independent Sidebar refresh.
		projects := app.OrderByIDs(d.namedProjects(), d.sidebarState.ProjectOrder, func(p c.ProjectWithWorktrees) string { return p.Project.ID })
		for _, p := range projects {
			if pinned[p.Project.ID] {
				continue
			}
			d.projectRow(ctx, p, "tree", selection)
		}
	})
	d.standaloneChatRows(ctx, selection)
	if d.sidebarChats.snapshotLoading || d.sidebarChats.snapshotErr != nil {
		n.Row(ctx.Key("agent-navigation-status")).Gap(8).Padding(4, 8).AlignItems(n.Center).FillWidth().TextColor(d.theme.Tokens.Color("muted-foreground")).FontSize(d.theme.CaptionFontSize()).Children(func() {
			if d.sidebarChats.snapshotLoading {
				d.theme.Spinner(ctx, d.tr.NavigationLoadingAgents()).Size(12, 12).AccessHidden(true)
				n.Text(ctx, d.tr.NavigationLoadingAgents())
			} else {
				n.Text(ctx, d.tr.NavigationAgentListUnavailable()).Grow(1).MinWidth(0).SingleLine()
				if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.CommonRefresh(), Variant: u.ButtonGhost, Size: "xs"}).Clicked() {
					d.loadSidebarChatSnapshot()
				}
			}
		})
	}
}

func (d *desktop) projectDivider(ctx *n.Context) {
	n.Box(ctx).AlignSelf(n.Stretch).Height(1).Shrink(0).Margin(6, 8).
		Background(d.theme.Tokens.Color("edge")).IgnoreInput(true).AccessHidden(true)
}

func (d *desktop) projectRow(ctx *n.Context, p c.ProjectWithWorktrees, region string, selection sidebarAgentSelection) {
	t, tr := d.theme, d.tr
	target := c.SidebarTarget{Kind: "project", ID: p.Project.ID}
	outer := n.Column(ctx).Key(region + ":" + p.Project.ID).FillWidth().Gap(2)
	motion := n.Local(outer, "project-disclosure", func() sidebarProjectMotion { return sidebarProjectMotion{} })
	keep := motion.moving || d.projectMenu.focusProject == p.Project.ID || d.projectMenu.open && d.projectMenu.id == p.Project.ID
	if d.data.Application.CurrentProjectID != nil && *d.data.Application.CurrentProjectID == p.Project.ID {
		keep = true
	}
	d.sidebarBlock(ctx, outer, region+":project:"+p.Project.ID, 32, keep, func() {
		restoringFocus := d.projectMenu.focusProject == p.Project.ID
		row := n.Row(ctx).FillWidth().Height(32).Radius(u.RadiusLG).AlignItems(n.Center)
		row.Children(func() {
			badge, status := "", ""
			main := d.projectChatWorktree(p)
			if main != nil {
				if binding := worktreeBinding(p, *main); binding != nil && binding.Host.ConnectionProfileID != nil {
					badge, status = "remote", d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status
				}
			}
			icon := func() {
				d.badgedIcon(ctx, 16, func() n.Element {
					return n.Box(ctx).Children(func() {
						d.projectMark(ctx, p.Project.ID, p.Project.IconPreference, !d.collapsed[p.Project.ID])
					})
				}, badge, status)
			}
			nameButton := t.SidebarMenuButton(ctx, p.Project.Name, false, false, func() {
				icon()
				n.Text(ctx, p.Project.Name).Grow(1).MinWidth(0).SingleLine()
			}).Grow(1).Width(0).PaddingEnd(4).Background(n.Transparent).Expanded(!d.collapsed[p.Project.ID]).Drag(sidebarDragPayload(target, region))
			// The project heads its Worktree rows, so at rest it must not read
			// lighter than them; hover and press keep the menu button's accent.
			if !nameButton.Hovered() && !nameButton.Pressed() {
				nameButton.TextColor(t.Tokens.Color("foreground"))
			}
			if badge == "remote" {
				nameButton.Description("SSH · " + d.worktreeSSHStatusLabel(status))
			}
			d.sidebarDragPreview(ctx, nameButton, row, p.Project.Name, icon)
			d.sidebarDragScroll(ctx, nameButton)
			if nameButton.Clicked() {
				d.toggleSidebarDisclosure(p.Project.ID)
			}
			actions := n.Row(ctx).Width(64).Shrink(0).Gap(2).PaddingEnd(4).Justify(n.End).AlignItems(n.Center)
			var trigger, create n.Element
			actions.Children(func() {
				tip := u.TooltipOptions{HoverDelay: 300 * time.Millisecond}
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
				if main != nil {
					create = t.Button(ctx, u.ButtonOptions{Label: tr.NavigationNewConversation(), Variant: u.ButtonGhost, Size: "icon-sm", Expanded: d.projectCreateMenuOpen(p.Project.ID, region), Popup: n.PopupMenu, Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14) }}).FocusRingOffset(-2)
					t.TooltipWithOptions(ctx, create, tr.NavigationNewConversation(), tip)
					d.renderProjectCreateMenu(ctx, create, p, *main, region)
				}
			})
			menuOpen := d.projectMenu.open && d.projectMenu.id == p.Project.ID && d.projectMenu.region == region
			createOpen := d.projectCreateMenuOpen(p.Project.ID, region)
			visible := row.Hovered() || nameButton.FocusVisible() || trigger.FocusVisible() || menuOpen || createOpen || restoringFocus || create.Focused()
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

		d.sidebarProjectDisclosure(ctx, p, !d.collapsed[p.Project.ID], selection, motion)
		d.sidebarDrop(ctx, outer, row, target, region)
	})
}
func (d *desktop) projectCreateMenuOpen(project, region string) bool {
	menu := d.projectMenu.createMenus[region+":"+project]
	return menu != nil && menu.Open
}

// renderProjectCreateMenu starts a conversation in a Project: a Chat first,
// then an agent Terminal session or a resumed Provider session. Each opens in
// its own view of the Worktree a new Chat would use.
func (d *desktop) renderProjectCreateMenu(ctx *n.Context, trigger n.Element, p c.ProjectWithWorktrees, worktree c.Worktree, region string) {
	t, tr := d.theme, d.tr
	if d.projectMenu.createMenus == nil {
		d.projectMenu.createMenus = map[string]*u.ContextMenuState{}
	}
	key := region + ":" + p.Project.ID
	menu := d.projectMenu.createMenus[key]
	if menu == nil {
		menu = &u.ContextMenuState{FitContent: true}
		d.projectMenu.createMenus[key] = menu
	}
	available := d.worktreeAvailable(worktree.ID)
	reachable := available && d.worktreeReachable(worktree.ID)
	// Provider history reads this computer's checkout.
	local := available && d.canBrowseWorktreeHistory(worktree.ID)
	action := t.ContextMenuDynamic(ctx, menu, trigger, func(opening bool) []u.ContextMenuAction {
		actions := []u.ContextMenuAction{
			{ID: "chat", Label: tr.ChatComposerNewChat(), Icon: "Add01Icon", Hint: shortcuts.FormatCommand(shortcuts.NewChat, shortcuts.Current(), d.keymap.overrides), Disabled: !available},
		}
		providers := []u.ContextMenuAction{}
		for _, entry := range d.terminalProviders(worktree.ID, opening) {
			if !entry.TerminalLaunchable {
				continue
			}
			config := entry.Config
			providers = append(providers, u.ContextMenuAction{ID: "provider:" + config.InstanceID, Label: config.DisplayName, Disabled: !reachable, RenderIcon: func(ctx *n.Context) {
				assets.ProviderLogo(ctx, config.Kind, t.Tokens.Dark).Size(16, 16)
			}})
		}
		if len(providers) > 0 {
			actions = append(append(actions, u.ContextMenuAction{}), providers...)
		}
		return append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "history", Label: tr.ProviderHistoryOpenMenu(), Icon: "Chat01Icon", Disabled: !local})
	})
	switch id, provider := strings.CutPrefix(action, "provider:"); {
	case action == "chat":
		d.createChatInWorktree(worktree.ID)
	case action == "history":
		d.openProviderHistoryIn(worktree.ID, core.ViewRootGroupID(worktree.ID))
	case provider:
		for _, entry := range d.terminalProviders(worktree.ID, false) {
			if entry.Config.InstanceID == id && entry.TerminalLaunchable {
				d.startAgentSession(worktree.ID, id, entry.Config.DisplayName)
			}
		}
	}
}

func (d *desktop) renderProjectMenu(ctx *n.Context, trigger n.Element, p c.ProjectWithWorktrees, region string) {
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
		{ID: "folder", Label: tr.ProjectFoldersAdd(), Icon: "FolderAddIcon", Disabled: d.projectMutationPending(p.Project.ID)},
		{ID: "edit", Label: tr.NavigationEditProject(), Icon: "Edit02Icon", Disabled: d.projectMutationPending(p.Project.ID)},
		{ID: "ssh", Label: tr.SshBindProject(), Icon: "FolderCloudIcon", Disabled: d.projectMutationPending(p.Project.ID)},
		{},
		{ID: "remove", Label: tr.NavigationRemoveProject(), Icon: "Delete02Icon", Destructive: true, Disabled: d.projectMutationPending(p.Project.ID)},
	}
	// A Project is on an SSH host or has several folders.
	over, several := projectOverSSH(p), len(localFolders(p)) > 1
	actions = slices.DeleteFunc(actions, func(action u.ContextMenuAction) bool {
		return action.ID == "ssh" && several || action.ID == "folder" && over
	})
	missing := d.missingFolder(p)
	if missing != nil {
		actions = slices.Insert(actions, 2, u.ContextMenuAction{ID: "relink", Label: tr.ProjectRelinkChoose(), Icon: "FolderOpenIcon", Disabled: d.projectMutationPending(p.Project.ID)})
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
	case "relink":
		if missing != nil {
			d.chooseMovedFolder(p, *missing)
		}
	case "folder":
		d.chooseProjectFolders(p)
	case "ssh":
		d.openSSHProject(p)
	case "remove":
		d.openProjectRemoval(p)
	case "script":
		d.openScriptEditor(p, "")
	case "edit":
		d.openProjectSettings(ctx, p.Project.ID)
	}
}
func (d *desktop) mutateSidebar(target c.SidebarTarget, run func() (*c.SidebarState, error)) {
	if d.projectMenu.ordering {
		return
	}
	d.projectMenu.ordering = true
	d.runCloseWork(func() {
		state, err := run()
		if err == nil {
			state, err = d.client.GetSidebarState(context.Background())
		}
		mygo.RunOnMain(func() {
			d.projectMenu.ordering = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesReorderSidebar(), err, "errors.generic")
			} else {
				d.sidebarState = state
				if target.Kind == "project" {
					d.projectMenu.focusProject = target.ID
				}
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) projectDialogs(ctx *n.Context) {
	s, t := &d.projectMenu, d.theme
	for _, menu := range s.menus {
		t.ContextMenuExit(ctx, menu)
	}
}

func (d *desktop) projectMutationPending(id string) bool {
	return d.runtimeRecovering || d.projectAdding ||
		d.settings.projects.busy && d.settings.projects.projectID == id ||
		d.projectRelink != nil && d.projectRelink.busy ||
		d.removal != nil && d.removal.busy && d.removal.project.Project.ID == id
}

// projectChatWorktree is where the Project's new Chat button starts a Chat:
// the main Worktree, preferring this computer over an SSH host.
func (d *desktop) projectChatWorktree(p c.ProjectWithWorktrees) *c.Worktree {
	var chosen *c.Worktree
	rank := func(w c.Worktree) int {
		score := 0
		if w.IsMainWorktree {
			score += 2
		}
		if binding := worktreeBinding(p, w); binding == nil || binding.Host.Kind != "ssh" {
			score++
		}
		return score
	}
	for i := range p.Worktrees {
		w := &p.Worktrees[i]
		if w.Availability != "available" || d.worktreeBusy(w.ID) {
			continue
		}
		if chosen == nil || rank(*w) > rank(*chosen) {
			chosen = w
		}
	}
	return chosen
}

// createChatInWorktree opens worktree and creates a Chat there once its
// session is presented.
func (d *desktop) createChatInWorktree(worktree string) {
	worktree = d.newChatWorktree(worktree)
	if l := d.chat.landing[worktree]; l != nil {
		l.cleared = ""
	}
	open := func() {
		if d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == worktree && !d.sidebarNavigating {
			d.showChatLandingIn(worktree)
			return
		}
		d.pendingNewChat = worktree
		d.selectWorktree(worktree)
	}
	// The draft follows to worktree; the page it leaves closes its files.
	leave := func() {
		if session := d.presentedChatView(); session != nil && session.WorktreeID != worktree {
			d.leaveDraftPage(session.WorktreeID, open)
			return
		}
		open()
	}
	if !d.mirrorBeforeChatNavigation("", leave) {
		leave()
	}
}
