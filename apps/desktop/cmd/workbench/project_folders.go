package main

import (
	"context"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// projectAddFolders are the folders that the dialog offers to make one Project of.
type projectAddFolders struct {
	list []c.ProjectFolder
	// inside is the plain folder that was chosen and holds them, if any. It can be
	// opened by itself instead.
	inside string
	// name follows the folders, as suggested, until the person changes it.
	name, suggested string
}

// projectMergeState asks whether Projects that have a folder being added may become
// part of the one that gets it.
type projectMergeState struct {
	open     bool
	input    c.ProjectFoldersInput
	target   string
	projects []c.ProjectReference
	failure  i18n.UserMessage
	dialog   u.DialogState
}

// offerFolders shows what one Project of the folders would be, for the person to check.
// inside is the folder that holds them, if that is what was chosen.
func (d *desktop) offerFolders(paths []string, inside string) {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	d.runCloseWork(func() {
		found, err := d.client.InspectProjectFolders(context.Background(), paths)
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			d.projectAdding = false
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.project")
				return
			}
			offered := d.palette && d.projectAdd != nil && d.projectAdd.step == "folders"
			if len(found.Folders) == 1 && !offered {
				// Several places in one repository.
				d.add(c.ProjectAddInput{Path: found.Folders[0].Path, Mode: "detect", OfferRelink: true})
				return
			}
			if !d.palette {
				d.openProject()
			}
			folders := &d.projectAdd.folders
			if !offered {
				d.projectAdd.step, *folders = "folders", projectAddFolders{}
			}
			if folders.name == folders.suggested {
				folders.name = found.Name
			}
			folders.list, folders.inside, folders.suggested = found.Folders, inside, found.Name
		})
	})
}

// pickFolders lets the person choose folders in the system's dialog, and hands them on.
func (d *desktop) pickFolders(chosen func(paths []string)) {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectFoldersChoose(), Directory: true, Multiple: true})
		mygo.RunOnMain(func() {
			d.projectAdding = false
			if err != nil {
				d.foldersFailed(err)
			} else if len(paths) > 0 {
				chosen(paths)
			}
			d.window.Invalidate()
		})
	})
}

// chooseProjectFolders adds folders to a Project there is.
func (d *desktop) chooseProjectFolders(project c.ProjectWithWorktrees) {
	d.pickFolders(func(paths []string) {
		d.addFolders(c.ProjectFoldersInput{ProjectID: project.Project.ID, Paths: paths}, project.Project.Name)
	})
}

// cloneIntoProject opens the form that adds a repository to a Project by its address.
func (d *desktop) cloneIntoProject(project c.ProjectWithWorktrees) {
	d.openProject()
	if s := d.projectAdd; d.palette && s != nil {
		into := project.Project
		s.step, s.into, s.cloneParent = "clone", &into, homeRelativePath(filepath.Dir(into.RootPath))
	}
}

// foldersFailed says why folders were not added, where the person is looking.
func (d *desktop) foldersFailed(err error) {
	message := d.tr.ExplainError(err, "userErrors.project")
	switch {
	case d.projectMerge != nil && d.projectMerge.open:
		d.projectMerge.failure = message
	case d.palette:
		d.failure = message
	default:
		d.toastFailure("", d.tr.ErrorTitlesAddFolder(), message)
	}
}

// addFolders gives folders to one Project called name: the one that input names, or a
// new one, which opens. It first asks before other Projects are merged into it.
func (d *desktop) addFolders(input c.ProjectFoldersInput, name string) {
	if d.projectAddBlocked() || d.runtimeRecovering {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	if d.projectMerge != nil {
		d.projectMerge.failure = i18n.UserMessage{}
	}
	creating := input.ProjectID == ""
	current := func() bool { return false }
	if creating {
		current = d.beginProjectNavigation()
	}
	d.runCloseWork(func() {
		ctx := context.Background()
		result, err := d.client.AddProjectFolders(ctx, input)
		var data *app.ActivatedProjects
		var project *c.ProjectWithWorktrees
		if err == nil {
			project = result.Project
		}
		var next *projectReading
		if project != nil {
			next = d.rereadAfterFolders(ctx)
			if creating {
				data, err = d.owner.ActivateProjectWhileCurrent(ctx, project.Project.ID, current)
			}
		}
		if creating {
			data = d.projectNavigationResult(ctx, current, data)
		}
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			d.projectAdding = false
			if next != nil {
				d.adoptProjects(next)
			}
			if creating {
				d.finishProjectNavigation(current, data, project)
			}
			switch {
			case err != nil:
				d.foldersFailed(err)
			case project == nil:
				d.projectMerge = &projectMergeState{open: true, input: input, target: name, projects: result.Merge}
			default:
				d.foldersAdded(name, creating)
			}
		})
	})
}

// rereadAfterFolders reads the Projects after their folders changed. Failing leaves the
// ones on screen as they are until the next read.
func (d *desktop) rereadAfterFolders(ctx context.Context) *projectReading {
	next, err := d.readProjects(ctx)
	if err != nil {
		log.Printf("read Projects after their folders changed: %v", err)
	}
	return next
}

// clonedIntoProject shows the Project called name with its new folder, or why the clone
// failed. It is called off the UI thread.
func (d *desktop) clonedIntoProject(name string, err error) {
	var next *projectReading
	if err == nil {
		next = d.rereadAfterFolders(context.Background())
	}
	mygo.RunOnMain(func() {
		defer d.window.Invalidate()
		d.projectAdding = false
		if err != nil {
			d.foldersFailed(err)
			return
		}
		if next != nil {
			d.adoptProjects(next)
		}
		d.foldersAdded(name, false)
	})
}

// foldersAdded closes what asked for the folders. A new Project opens, which says enough.
func (d *desktop) foldersAdded(name string, created bool) {
	d.palette = false
	if d.projectMerge != nil {
		d.projectMerge.open = false
	}
	if !created {
		d.toasts.Show(u.ToastSuccess, d.tr.ProjectFoldersAdded(name), u.ToastOptions{})
	}
}

// changeFolder makes a folder the main one of its Project, or takes it out of it.
func (d *desktop) changeFolder(folder c.ProjectHostBinding, remove bool) {
	if d.projectAddBlocked() || d.runtimeRecovering {
		return
	}
	d.projectAdding = true
	d.runCloseWork(func() {
		ctx := context.Background()
		input := c.ProjectFolderInput{ProjectID: folder.ProjectID, BindingID: folder.ID}
		change := d.client.PutProjectFolderFirst
		if remove {
			change = d.client.RemoveProjectFolder
		}
		err := change(ctx, input)
		var next *projectReading
		if err == nil {
			next = d.rereadAfterFolders(ctx)
		}
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			d.projectAdding = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesProjectFolder(), err, "userErrors.project")
				return
			}
			if next == nil {
				return
			}
			if d.adoptProjects(next) {
				if project := d.settingsProject(folder.ProjectID); project != nil {
					if main := d.projectChatWorktree(*project); main != nil {
						d.selectWorktree(main.ID)
					}
				}
			}
			if remove && slices.ContainsFunc(next.projects, func(project c.ProjectWithWorktrees) bool {
				return slices.ContainsFunc(localFolders(project), func(other c.ProjectHostBinding) bool { return other.ID == folder.ID })
			}) {
				d.toasts.Show(u.ToastInfo, d.tr.ProjectFoldersApart(filepath.Base(folder.RootPath)), u.ToastOptions{})
			}
		})
	})
}

// projectFolderRow draws a folder with its place, and what can be done with it.
func (d *desktop) projectFolderRow(ctx *n.Context, folder c.ProjectFolder, name string, missing bool, padding float32, actions func()) {
	t, tr := d.theme, d.tr
	icon, detail, color := "FolderGitTwoIcon", homeRelativePath(folder.Path), t.Tokens.Color("muted-foreground")
	if folder.VCS != "git" {
		icon = "Folder01Icon"
		detail += " · " + tr.ProjectFoldersNotGit()
	}
	if missing {
		detail, color = tr.ProjectFoldersMissing(homeRelativePath(folder.Path)), t.Tokens.Color("destructive")
	}
	n.Row(ctx).FillWidth().MinHeight(54).Shrink(0).Padding(8, padding).Gap(11).AlignItems(n.Center).Role(n.RoleGroup).Label(name).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(18, 18).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		n.Column(ctx).Grow(1).Width(0).Gap(1).Children(func() {
			n.Text(ctx, name).SingleLine()
			path := n.Text(ctx, detail).FillWidth().SingleLine().FontSize(t.CaptionFontSize()).TextColor(color)
			t.TooltipIfTruncated(ctx, path, path, detail)
		})
		n.Row(ctx).Shrink(0).Gap(8).AlignItems(n.Center).Children(actions)
	})
}

// projectFoldersForm shows the folders of a new Project before it is added.
func (d *desktop) projectFoldersForm(ctx *n.Context, s *projectAddState, panel n.Element) {
	t, tr, f := d.theme, d.tr, &s.folders
	busy := d.projectAdding
	paths := make([]string, len(f.list))
	for i, folder := range f.list {
		paths[i] = folder.Path
	}
	title := tr.ProjectFoldersSelected(len(f.list))
	if f.inside != "" {
		title = tr.ProjectFoldersFound(filepath.Base(f.inside), len(f.list))
	}
	back := d.projectFormHeader(ctx, title, tr.ProjectFoldersDescription(), busy)
	submitted, editing := false, false
	t.FieldGroup(ctx).Padding(16).Children(func() {
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			caption := t.FieldLabel(ctx, tr.NavigationProjectName(), u.LabelOptions{})
			input := t.Input(ctx.Key("project-folders-name"), &f.name, u.FieldOptions{Label: tr.NavigationProjectName(), Disabled: busy}).MaxLength(160).LabelledBy(caption).AutoFocus()
			editing, submitted = input.Focused(), input.Submitted()
		})
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			n.Row(ctx).FillWidth().MinHeight(28).AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
				t.FieldLabel(ctx, tr.ProjectFoldersTitle(), u.LabelOptions{})
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectFoldersAdd(), Variant: u.ButtonGhost, Size: "sm", InlineStart: true, Disabled: busy, Children: func() {
					n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
					n.Text(ctx, tr.ProjectFoldersAdd())
				}}).Clicked() {
					d.pickFolders(func(more []string) { d.offerFolders(append(paths, more...), "") })
				}
			})
			leaving := -1
			n.Scroll(ctx).Column().FillWidth().MaxHeight(270).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).Children(func() {
				for i, folder := range f.list {
					if i > 0 {
						t.Separator(ctx.Key("line:"+folder.Path), false, true)
					}
					name := filepath.Base(folder.Path)
					d.projectFolderRow(ctx.Key(folder.Path), folder, name, false, 12, func() {
						if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectFoldersLeaveOut(name), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: busy || len(f.list) == 1, Children: func() {
							n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14)
						}}).Clicked() {
							leaving = i
						}
					})
				}
			})
			if leaving >= 0 {
				// From here on it is the person's own choice, no longer what a folder holds.
				f.list, f.inside = slices.Delete(slices.Clone(f.list), leaving, leaving+1), ""
			}
		})
		if d.failure.Text != "" {
			d.failureNotice(ctx, tr.ErrorTitlesAddFolder(), d.failure)
		}
	})
	name := strings.TrimSpace(f.name)
	d.projectFormFooter(ctx, s, func() {
		if f.inside != "" && t.Button(ctx.Key("only"), u.ButtonOptions{Label: tr.ProjectFoldersOpenOnly(filepath.Base(f.inside)), Variant: u.ButtonGhost, Disabled: busy}).Clicked() {
			d.add(c.ProjectAddInput{Path: f.inside, Mode: "folder"})
		}
		if t.Button(ctx.Key("submit"), u.ButtonOptions{Label: tr.ProjectAddAddTitle(), Disabled: busy || name == ""}).Clicked() {
			submitted = true
		}
	})
	switch {
	case busy:
	case back || !editing && panel.Shortcut(0, n.KeyBackspace):
		s.step, s.folders, d.query, d.failure = "source", projectAddFolders{}, "", i18n.UserMessage{}
	case submitted && name != "":
		d.addFolders(c.ProjectFoldersInput{Name: name, Paths: paths}, name)
	}
}

// projectMergeDialog asks before other Projects become part of the one that gets their
// folders.
func (d *desktop) projectMergeDialog(ctx *n.Context) {
	s := d.projectMerge
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	title, description := tr.ProjectFoldersMergeManyTitle(len(s.projects), s.target), tr.ProjectFoldersMergeManyDescription(s.target)
	if len(s.projects) == 1 {
		title, description = tr.ProjectFoldersMergeTitle(s.projects[0].Name, s.target), tr.ProjectFoldersMergeDescription(s.projects[0].Name, s.target)
	}
	busy := d.projectAdding
	options := u.AlertDialogOptions{Title: title, Description: description, AllowDismiss: func(u.DialogDismissReason) bool { return !busy }}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, title); t.AlertDialogDescription(ctx, description) })
		if len(s.projects) > 1 {
			rows := make([]runningRow, len(s.projects))
			for i, project := range s.projects {
				rows[i] = runningRow{icon: "Folder01Icon", name: project.Name}
			}
			d.runningList(ctx, rows)
		}
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: busy})
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: tr.ProjectFoldersMerge(), Disabled: busy}, true).Clicked() {
				input := s.input
				input.Merge = nil
				for _, project := range s.projects {
					input.Merge = append(input.Merge, project.ID)
				}
				d.addFolders(input, s.target)
			}
		})
	})
}

// projectSettingsFolders lists the folders of a Project, with what can be done to each.
func (d *desktop) projectSettingsFolders(ctx *n.Context, project c.ProjectWithWorktrees, width float32, busy bool) {
	s, t, tr := &d.settings.projects, d.theme, d.tr
	folders := localFolders(project)
	add := func() {
		menu := s.menu("add-folder")
		trigger := d.settingButton(ctx, u.ButtonOptions{Label: tr.ProjectFoldersAdd(), Variant: u.ButtonGhost, Disabled: busy || projectOverSSH(project), Expanded: menu.Open, Popup: n.PopupMenu, Children: func() {
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
			n.Text(ctx, tr.ProjectFoldersAdd())
		}})
		switch t.ContextMenu(ctx, menu, trigger, []u.ContextMenuAction{
			{ID: "choose", Label: tr.ProjectFoldersChoose(), Icon: "Folder01Icon"},
			{ID: "clone", Label: tr.ProjectAddCloneFromUrl(), Icon: "FolderGitTwoIcon"},
		}) {
		case "choose":
			d.chooseProjectFolders(project)
		case "clone":
			d.cloneIntoProject(project)
		}
	}
	d.settingsGroupCard(ctx, tr.ProjectFoldersTitle(), add, func() {
		if len(folders) == 0 { // A Project that is only on an SSH host.
			d.settingsEmptyRow(ctx, tr.ProjectFoldersCount(0), width)
		}
		for i, folder := range folders {
			at := slices.IndexFunc(project.Worktrees, func(w c.Worktree) bool {
				return w.IsMainWorktree && w.BindingID != nil && *w.BindingID == folder.ID
			})
			if i > 0 {
				t.Separator(ctx.Key("line:"+folder.ID), false, true)
			}
			name, missing := filepath.Base(folder.RootPath), d.folderMissing(project, folder)
			if at >= 0 {
				if own := project.Worktrees[at].DisplayName; own != nil && *own != nil && **own != "" {
					name = **own
				}
			}
			d.projectFolderRow(ctx.Key(folder.ID), c.ProjectFolder{Path: folder.RootPath, VCS: folder.VCS}, name, missing, settingRowPadding(width), func() {
				if missing && d.settingButton(ctx, u.ButtonOptions{Label: tr.ProjectFoldersChooseAgain(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
					d.chooseMovedFolder(project, folder)
				}
				if i == 0 && len(folders) > 1 {
					d.settingTag(ctx, tr.ProjectFoldersPrimary())
				}
				d.projectSettingsFolderMenu(ctx, project, folders, i, name, at, busy)
			})
		}
	})
}

// projectSettingsFolderMenu acts on the folder at index i. worktree is the index of its
// main checkout, or -1.
func (d *desktop) projectSettingsFolderMenu(ctx *n.Context, project c.ProjectWithWorktrees, folders []c.ProjectHostBinding, i int, name string, worktree int, busy bool) {
	t, tr, folder := d.theme, d.tr, folders[i]
	menu := d.settings.projects.menu(folder.ID)
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.ProjectFoldersActions(name), Variant: u.ButtonGhost, Size: "icon", Expanded: menu.Open, Popup: n.PopupMenu, Disabled: busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(14, 14)
	}})
	var actions []u.ContextMenuAction
	// New Chats start in a repository if there is one, as only that can have Worktrees.
	if i > 0 && (folder.VCS == "git" || folders[0].VCS != "git") {
		actions = append(actions, u.ContextMenuAction{ID: "first", Label: tr.ProjectFoldersMakePrimary(), Icon: "StarIcon"})
	}
	available := worktree >= 0 && project.Worktrees[worktree].Availability == "available"
	actions = append(actions,
		u.ContextMenuAction{ID: "rename", Label: tr.NavigationRenameWorktree(), Icon: "PencilEdit01Icon", Disabled: worktree < 0 || d.worktreeBusy(project.Worktrees[max(worktree, 0)].ID)},
		u.ContextMenuAction{ID: "reveal", Label: revealFileLabel(tr), Icon: "FolderViewIcon", Disabled: !available})
	if len(folders) > 1 {
		actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "remove", Label: tr.ProjectFoldersRemove(), Icon: "FolderRemoveIcon", Destructive: true})
	}
	switch t.ContextMenu(ctx, menu, trigger, actions) {
	case "first":
		d.changeFolder(folder, false)
	case "rename":
		d.renameWorktree(project.Worktrees[worktree], name, "")
	case "reveal":
		mygo.Shell.ShowItemInFolder(folder.RootPath)
	case "remove":
		d.changeFolder(folder, true)
	}
}
