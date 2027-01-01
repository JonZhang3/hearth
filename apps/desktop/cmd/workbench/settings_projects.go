package main

import (
	"context"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// projectSettingsSectionPrefix marks a per-Project settings page; the rest of
// the section ID is the Project ID.
const projectSettingsSectionPrefix = "project:"

// projectSettingsView is the state of the Project settings page. An icon is saved as
// it is chosen, and the name once its field loses the focus or Enter is pressed.
type projectSettingsView struct {
	projectID  string
	name       string
	icon       c.ProjectIconPreference
	iconPicker u.ProjectIconPickerState
	failure    string

	menus map[string]*u.ContextMenuState
}

// projectSave is a running save of a Project's name and icon.
type projectSave struct {
	// name and icon are the newest ones asked for.
	name string
	icon c.ProjectIconPreference
	// again is set when they changed after the running request was sent.
	again bool
}

// menu is the state of one of the page's menus.
func (s *projectSettingsView) menu(id string) *u.ContextMenuState {
	if s.menus == nil {
		s.menus = map[string]*u.ContextMenuState{}
	}
	if s.menus[id] == nil {
		s.menus[id] = &u.ContextMenuState{FitContent: true}
	}
	return s.menus[id]
}

func settingsProjectID(section string) (string, bool) {
	id, ok := strings.CutPrefix(section, projectSettingsSectionPrefix)
	return id, ok && id != ""
}

func (d *desktop) settingsProject(id string) *c.ProjectWithWorktrees {
	if d.data == nil {
		return nil
	}
	for i := range d.data.Projects {
		if d.data.Projects[i].Project.ID == id {
			return &d.data.Projects[i]
		}
	}
	return nil
}

// openProjectSettings shows the settings page of a Project.
func (d *desktop) openProjectSettings(ctx *n.Context, id string) {
	d.selectSettingsSection(projectSettingsSectionPrefix+id, "")
	d.showSettings(ctx)
}

// enterProjectSettings resets the page when another Project is selected.
func (d *desktop) enterProjectSettings(id string) {
	s := &d.settings.projects
	if s.projectID == id {
		d.reloadProjectScripts(id)
		return
	}
	*s = projectSettingsView{projectID: id, menus: s.menus}
	s.name, s.icon = d.projectPresentation(id)
	d.reloadProjectScripts(id)
}

func (d *desktop) projectSettingsNavigation(ctx *n.Context) {
	if len(d.namedProjects()) == 0 {
		return
	}
	state, t, tr := &d.settings, d.theme, d.tr
	projects := app.OrderByIDs(d.namedProjects(), d.sidebarState.ProjectOrder, func(p c.ProjectWithWorktrees) string { return p.Project.ID })
	n.Column(ctx.Key("settings-projects")).FillWidth().Padding(6, 8).Children(func() {
		t.SidebarGroupLabel(ctx, tr.NavigationProjects()).Height(24).FontWeight(400)
		n.Column(ctx).FillWidth().Gap(4).Children(func() {
			for _, p := range projects {
				section := projectSettingsSectionPrefix + p.Project.ID
				if t.SidebarMenuButton(ctx.Key(section), p.Project.Name, state.section == section, false, func() {
					n.Box(ctx).Size(16, 16).Shrink(0).Center().Children(func() {
						d.projectMark(ctx, p.Project.ID, p.Project.IconPreference, false)
					})
					n.Text(ctx, p.Project.Name).MinWidth(0).SingleLine()
				}).FontWeight(400).Gap(10).Clicked() {
					d.selectSettingsSection(section, "")
				}
			}
		})
	})
}

// settingsGroupCard draws a titled settings card. action sits right of the title.
func (d *desktop) settingsGroupCard(ctx *n.Context, title string, action func(), body func()) {
	t := d.theme
	n.Column(ctx.Key("group:" + title)).FillWidth().Gap(10).Children(func() {
		titleColor := t.Tokens.Color("muted-foreground")
		if t.Tokens.Dark {
			titleColor = t.Tokens.Color("faint-foreground")
		}
		n.Row(ctx).FillWidth().MinHeight(20).PaddingX(4).Gap(8).AlignItems(n.Center).TextColor(titleColor).Children(func() {
			n.Box(ctx).Width(12).Height(1).Background(t.Tokens.Color("edge-strong"))
			n.Text(ctx, title).Grow(1).MinWidth(0)
			if action != nil {
				action()
			}
		})
		card := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card"))
		card.Children(body)
	})
}

func (d *desktop) settingsEmptyRow(ctx *n.Context, text string, width float32) {
	padding := settingRowPadding(width)
	n.Text(ctx, text).FillWidth().Padding(14, padding).TextColor(d.theme.Tokens.Color("muted-foreground"))
}

func (d *desktop) projectSettingsPage(ctx *n.Context, id string, width float32) {
	s, t, tr := &d.settings.projects, d.theme, d.tr
	p := d.settingsProject(id)
	if p == nil {
		d.selectSettingsSection("general", "")
		return
	}
	if s.projectID != id {
		d.enterProjectSettings(id)
	}
	project := *p
	busy := d.projectMutationPending(id)

	n.Column(ctx).FillWidth().Gap(4).Children(func() {
		d.settingsPageTitle(ctx, project.Project.Name, "")
		place := projectDisplayPath(project)
		if folders := project.HostBindings; folders != nil && len(*folders) > 1 {
			place = tr.ProjectFoldersCount(len(*folders))
		}
		n.Text(ctx, place).FillWidth().Wrap().Selectable().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
	})

	d.settingsGroupCard(ctx, tr.SettingsSectionsGeneral(), nil, func() {
		d.settingRow(ctx, settingRow{id: "project-name", label: tr.NavigationProjectName(), stacked: width < 640, control: func(ctx *n.Context) {
			owner := n.Box(ctx).TabStop(false).Width(settingsControlWidth + 40).MaxWidthPercent(100)
			owner.Children(func() {
				var input n.Element
				t.InputGroup(ctx, u.InputGroupOptions{Label: tr.NavigationProjectName(), Disabled: busy}, func(group *u.InputGroupContent) {
					group.Addon(u.InlineStart, func() {
						mark := d.projectIcons[id]
						s.iconPicker.Picture = mark != nil && mark.source != nil
						t.ProjectIconPicker(ctx, &s.iconPicker, &s.icon, tr, busy, func() {
							d.projectMark(ctx, id, s.icon, false)
						})
					}).PaddingEnd(0)
					input = group.Input(&s.name, u.FieldOptions{Label: tr.NavigationProjectName()}).MaxLength(160)
				})
				name, icon := d.projectPresentation(id)
				submitted := input.Submitted()
				if input.Shortcut(0, n.KeyEscape) {
					s.name = name
					owner.Focus()
				} else if submitted || input.FocusLeft() || s.icon != icon {
					d.commitProjectSettings()
				}
				if submitted {
					owner.Focus()
				}
			})
		}, error: s.failure}, width)
	})

	d.projectSettingsFolders(ctx, project, width, busy)
	d.projectSettingsAccounts(ctx, id, width)
	d.projectSettingsWorktrees(ctx, project, width, busy)
	d.projectSettingsScripts(ctx, project, width, busy)

	d.settingsGroupCard(ctx, tr.ProjectSettingsDangerZone(), nil, func() {
		d.settingRow(ctx, settingRow{id: "project-remove", label: tr.NavigationRemoveProject(), description: tr.ProjectSettingsRemoveProjectHint(), control: func(ctx *n.Context) {
			if d.settingButton(ctx, u.ButtonOptions{Label: tr.NavigationRemoveProject(), Variant: u.ButtonDestructive, Disabled: busy}).Clicked() {
				d.openProjectRemoval(project)
			}
		}}, width)
	})
}

// projectPresentation is the name and icon of a Project, or those being saved for it.
func (d *desktop) projectPresentation(id string) (string, c.ProjectIconPreference) {
	if save := d.settings.projectSaves[id]; save != nil {
		return save.name, save.icon
	}
	if p := d.settingsProject(id); p != nil {
		return p.Project.Name, p.Project.IconPreference
	}
	return "", c.ProjectIconPreference{}
}

// commitProjectSettings saves the name and icon of the page if they changed. A Project
// needs a name, so an empty field returns to the last one.
func (d *desktop) commitProjectSettings() {
	s := &d.settings.projects
	id := s.projectID
	if d.settingsProject(id) == nil {
		return
	}
	name, icon := d.projectPresentation(id)
	if s.name = strings.TrimSpace(s.name); s.name == "" {
		s.name = name
	}
	if s.name == name && s.icon == icon {
		return
	}
	s.failure = ""
	if save := d.settings.projectSaves[id]; save != nil {
		save.name, save.icon, save.again = s.name, s.icon, true
		return
	}
	if d.settings.projectSaves == nil {
		d.settings.projectSaves = map[string]*projectSave{}
	}
	save := &projectSave{name: s.name, icon: s.icon}
	d.settings.projectSaves[id] = save
	d.sendProjectSave(id, save)
}

// sendProjectSave sends one request at a time for a Project, so that the newest name
// and icon are the ones that stay.
func (d *desktop) sendProjectSave(id string, save *projectSave) {
	icon := save.icon
	input := c.ProjectUpdateInput{ProjectID: id, Name: save.name, IconPreference: &icon}
	d.runCloseWork(func() {
		updated, err := d.client.UpdateProject(context.Background(), input)
		mygo.RunOnMain(func() {
			// Other work on the Project goes on meanwhile, so only what was saved is taken over.
			if p := d.settingsProject(id); p != nil && err == nil {
				if p.Project.IconPreference != updated.Project.IconPreference {
					delete(d.projectIcons, id)
				}
				p.Project.Name, p.Project.IconPreference = updated.Project.Name, updated.Project.IconPreference
				p.Project.UpdatedAt = updated.Project.UpdatedAt
			}
			if save.again {
				save.again = false
				d.sendProjectSave(id, save)
			} else {
				delete(d.settings.projectSaves, id)
				if s := &d.settings.projects; err != nil && s.projectID == id {
					// The name stays in its field to be corrected.
					s.failure = d.tr.UserError(err, "userErrors.project")
					_, s.icon = d.projectPresentation(id)
				}
			}
			d.window.Invalidate()
		})
	})
}

// worktreeSSHHost returns the SSH connection profile that owns a Worktree, or
// "" for a Worktree on this computer.
func worktreeSSHHost(project c.ProjectWithWorktrees, w c.Worktree) (id, label string) {
	binding := worktreeBinding(project, w)
	if binding == nil || binding.Host.Kind != "ssh" {
		return "", ""
	}
	if binding.Host.ConnectionProfileID != nil {
		id = *binding.Host.ConnectionProfileID
	}
	if binding.Label != nil {
		label = *binding.Label
	}
	return id, label
}

// renameWorktree opens the dialog that renames a Worktree, on the SSH host if it is on one.
func (d *desktop) renameWorktree(w c.Worktree, host string) {
	r := &d.worktreeRename
	r.worktree, r.open, r.err, r.remoteHost = w.ID, true, nil, host
	r.name = worktreeName(w)
}

// settingTag marks a row of a list.
func (d *desktop) settingTag(ctx *n.Context, text string) {
	t := d.theme
	n.Text(ctx, text).FontSize(t.CaptionFontSize()).Padding(2, 8).Radius(u.RadiusSM).
		Border(1, t.Tokens.Color("edge")).TextColor(t.Tokens.Color("muted-foreground"))
}

// projectSettingsWorktrees lists the Worktrees of a Project, without its folders, which
// have a list of their own.
func (d *desktop) projectSettingsWorktrees(ctx *n.Context, project c.ProjectWithWorktrees, width float32, busy bool) {
	s, t, tr := &d.settings.projects, d.theme, d.tr
	create := func() {
		if d.settingButton(ctx, u.ButtonOptions{Label: tr.NavigationCreateWorktree(), Variant: u.ButtonGhost, Disabled: busy || project.Project.VCS != "git", Children: func() {
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
			n.Text(ctx, tr.NavigationCreateWorktree())
		}}).Clicked() {
			d.openWorktreeCreate(project)
		}
	}
	d.settingsGroupCard(ctx, tr.ProjectSettingsWorktrees(), create, func() {
		first := true
		for _, w := range project.Worktrees {
			hostID, hostLabel := worktreeSSHHost(project, w)
			if w.Availability == "removed" || w.Beside() || w.IsMainWorktree {
				continue
			}
			if !first {
				t.Separator(ctx, false, true)
			}
			first = false
			description := worktreeDisplayPath(project, w)
			if hostLabel != "" {
				description = hostLabel + " · " + description
			}
			d.settingRow(ctx, settingRow{id: "worktree:" + w.ID, label: worktreeName(w), description: description, control: func(ctx *n.Context) {
				d.projectSettingsWorktreeMenu(ctx, s, w, hostID, busy)
			}}, width)
		}
		if first {
			d.settingsEmptyRow(ctx, tr.ProjectSettingsNoWorktrees(), width)
		}
	})
}

func (d *desktop) projectSettingsWorktreeMenu(ctx *n.Context, s *projectSettingsView, w c.Worktree, hostID string, busy bool) {
	t, tr := d.theme, d.tr
	menu := s.menu(w.ID)
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.ProjectSettingsWorktreeActions(), Variant: u.ButtonGhost, Size: "icon", Expanded: menu.Open, Popup: n.PopupMenu, Disabled: busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(14, 14)
	}})
	unavailable := d.worktreeBusy(w.ID)
	removeLabel, removeIcon := tr.NavigationRemoveWorktree(), "Delete02Icon"
	if hostID != "" {
		removeLabel, removeIcon = tr.NavigationDetachWorktree(), "Unlink02Icon"
	}
	actions := []u.ContextMenuAction{
		{ID: "rename", Label: tr.NavigationRenameWorktree(), Icon: "PencilEdit01Icon", Disabled: unavailable},
		{ID: "reveal", Label: revealFileLabel(tr), Icon: "FolderViewIcon", Disabled: hostID != "" || w.Availability != "available"},
		{},
		{ID: "remove", Label: removeLabel, Icon: removeIcon, Destructive: true, Disabled: unavailable},
	}
	switch t.ContextMenu(ctx, menu, trigger, actions) {
	case "rename":
		d.renameWorktree(w, hostID)
	case "reveal":
		mygo.Shell.ShowItemInFolder(w.Path)
	case "remove":
		removal := &sidebarWorktreeRemoval{open: true, worktree: w, remoteHost: hostID}
		d.worktreeRemoval = removal
		d.inspectSidebarWorktreeRemoval(removal)
	}
}

// projectSettingsScripts lists the saved commands of a Project, each edited and deleted
// from its own row.
func (d *desktop) projectSettingsScripts(ctx *n.Context, project c.ProjectWithWorktrees, width float32, busy bool) {
	t, tr := d.theme, d.tr
	scripts := d.projectScripts(project.Project.ID)
	actions := func() {
		if d.settingButton(ctx, u.ButtonOptions{Label: tr.ScriptsAdd(), Variant: u.ButtonGhost, Disabled: busy, Children: func() {
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
			n.Text(ctx, tr.ScriptsAdd())
		}}).Clicked() {
			d.openScriptEditor(project, "")
		}
	}
	d.settingsGroupCard(ctx, tr.ScriptsTitle(), actions, func() {
		switch {
		case scripts.failure != nil:
			d.settingsEmptyRow(ctx, tr.UserError(scripts.failure, "userErrors.scripts"), width)
		case !scripts.loaded:
			n.Row(ctx).FillWidth().Padding(14, settingRowPadding(width)).Children(func() { t.Spinner(ctx, tr.CommonPleaseWait()) })
		case len(scripts.items) == 0:
			d.settingsEmptyRow(ctx, tr.ProjectSettingsNoScripts(), width)
		}
		for i, script := range scripts.items {
			if i > 0 {
				t.Separator(ctx, false, true)
			}
			padding := settingRowPadding(width)
			n.Row(ctx.Key("script:"+script.ID)).FillWidth().MinWidth(0).Padding(14, padding).Gap(12).AlignItems(n.Center).Children(func() {
				n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
					n.Text(ctx, script.Name).FillWidth().SingleLine()
					n.Text(ctx, script.Command).FillWidth().SingleLine().Font(t.CodeFont).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
				// The page shows no single Worktree, so no directory counts as missing.
				d.projectCommandDirectory(ctx, script, false)
				d.projectCommandActions(ctx, script, func() { d.editScript(project, script, "") })
			})
		}
	})
}
