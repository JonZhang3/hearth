package main

import (
	"context"
	"log"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// projectMergeState asks whether Projects that have a folder being added may become
// part of the one that gets it.
type projectMergeState struct {
	open       bool
	submission *projectSubmission
	projects   []c.ProjectReference
	failure    i18n.UserMessage
	dialog     u.DialogState
}

// foldersFailed says why folders were not added, where the person is looking.
func (d *desktop) foldersFailed(err error) {
	message := d.tr.ExplainError(err, "userErrors.project")
	switch {
	case d.projectMerge != nil && d.projectMerge.open:
		d.projectMerge.failure = message
	case d.projectSource != nil && d.projectSource.open:
		d.projectSource.failure = message
	case d.projectAddOpen:
		d.failure = message
	default:
		d.toastFailure("", d.tr.ErrorTitlesAddFolder(), message)
	}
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

// foldersAdded closes what asked for the folders. A new Project opens, which says enough
// unless a part of it failed.
func (d *desktop) foldersAdded(s *projectSubmission, result projectSubmissionResult) {
	d.closeProjectAdd()
	if d.projectSource != nil {
		d.projectSource.open = false
	}
	if d.projectMerge != nil {
		d.projectMerge.open = false
	}
	switch {
	case result.failed != nil:
		d.toastError(d.tr.ErrorTitlesAddSource(result.failed.name()), result.err, "userErrors.ssh")
	case result.err != nil:
		d.toastError(d.tr.ErrorTitlesNameProject(), result.err, "userErrors.project")
	case s.project != nil:
		d.toasts.Show(u.ToastSuccess, d.tr.ProjectFoldersAdded(s.name), u.ToastOptions{})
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

// projectMergeDialog asks before other Projects become part of the one that gets their
// folders.
func (d *desktop) projectMergeDialog(ctx *n.Context) {
	s := d.projectMerge
	if s == nil {
		return
	}
	t, tr, target := d.theme, d.tr, s.submission.name
	title, description := tr.ProjectFoldersMergeManyTitle(len(s.projects), target), tr.ProjectFoldersMergeManyDescription(target)
	if len(s.projects) == 1 {
		title, description = tr.ProjectFoldersMergeTitle(s.projects[0].Name, target), tr.ProjectFoldersMergeDescription(s.projects[0].Name, target)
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
				s.submission.merge = nil
				for _, project := range s.projects {
					s.submission.merge = append(s.submission.merge, project.ID)
				}
				d.submitSources(s.submission)
			}
		})
	})
}

// projectSettingsFolders lists the folders of a Project, on this computer and on SSH
// hosts, with what can be done to each.
func (d *desktop) projectSettingsFolders(ctx *n.Context, project c.ProjectWithWorktrees, width float32, busy bool) {
	s, t, tr := &d.settings.projects, d.theme, d.tr
	folders, padding := localFolders(project), settingRowPadding(width)
	add := func() {
		menu := s.menu("add-folder")
		trigger := d.settingButton(ctx, u.ButtonOptions{Label: tr.ProjectFoldersAdd(), Variant: u.ButtonGhost, Disabled: busy, Expanded: menu.Open, Popup: n.PopupMenu, Children: func() {
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
			n.Text(ctx, tr.ProjectFoldersAdd())
		}})
		d.addSource(t.ContextMenu(ctx, menu, trigger, d.projectSourceActions()), &project)
	}
	d.settingsGroupCard(ctx, tr.ProjectSourcesTitle(), add, func() {
		for i, folder := range folders {
			at := slices.IndexFunc(project.Worktrees, func(w c.Worktree) bool {
				return w.IsMainWorktree && w.BindingID != nil && *w.BindingID == folder.ID
			})
			if i > 0 {
				t.Separator(ctx.Key("line:"+folder.ID), false, true)
			}
			source := &projectSource{kind: sourceLocal, path: folder.RootPath, vcs: folder.VCS}
			name, missing := source.name(), d.folderMissing(project, folder)
			if missing {
				source.failure.Text = tr.ProjectFoldersMissing(homeRelativePath(folder.RootPath))
			}
			if at >= 0 {
				if own := project.Worktrees[at].DisplayName; own != nil && *own != nil && **own != "" {
					name = **own
				}
			}
			d.projectSourceRow(ctx.Key(folder.ID), source, name, padding, func() {
				if missing && d.settingButton(ctx, u.ButtonOptions{Label: tr.ProjectFoldersChooseAgain(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
					d.chooseMovedFolder(project, folder)
				}
				if i == 0 && len(folders) > 1 {
					d.settingTag(ctx, tr.ProjectFoldersPrimary())
				}
				d.projectSettingsFolderMenu(ctx, project, folders, i, name, at, busy)
			})
		}
		if project.HostBindings == nil {
			return
		}
		first := len(folders) == 0
		for _, binding := range *project.HostBindings {
			if binding.Host.ConnectionProfileID == nil {
				continue
			}
			if !first {
				t.Separator(ctx.Key("line:"+binding.ID), false, true)
			}
			first = false
			source := &projectSource{kind: sourceRemote, host: *binding.Host.ConnectionProfileID, path: binding.RootPath, vcs: binding.VCS}
			source.hostLabel = d.sshHostLabel(binding)
			d.projectSourceRow(ctx.Key(binding.ID), source, source.name(), padding, func() {
				d.projectSettingsHostMenu(ctx, binding, source.name(), len(*project.HostBindings) > 1, busy)
			})
		}
	})
}

// projectSettingsHostMenu acts on a folder on an SSH host. removable tells that the Project
// has another one.
func (d *desktop) projectSettingsHostMenu(ctx *n.Context, binding c.ProjectHostBinding, name string, removable, busy bool) {
	t, tr := d.theme, d.tr
	menu := d.settings.projects.menu(binding.ID)
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.ProjectFoldersActions(name), Variant: u.ButtonGhost, Size: "icon", Expanded: menu.Open, Popup: n.PopupMenu, Disabled: busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(14, 14)
	}})
	switch t.ContextMenu(ctx, menu, trigger, []u.ContextMenuAction{
		{ID: "sync", Label: tr.SshSync(), Icon: "RefreshIcon"},
		{},
		{ID: "remove", Label: tr.ProjectFoldersRemove(), Icon: "FolderRemoveIcon", Destructive: true, Disabled: !removable},
	}) {
	case "sync":
		d.changeHostFolder(binding, false)
	case "remove":
		d.changeHostFolder(binding, true)
	}
}

// changeHostFolder reads the state of a folder on an SSH host again, or takes the folder
// out of its Project.
func (d *desktop) changeHostFolder(binding c.ProjectHostBinding, remove bool) {
	if d.projectAddBlocked() || d.runtimeRecovering {
		return
	}
	d.projectAdding = true
	release := d.authorizeSSH([]string{*binding.Host.ConnectionProfileID})
	d.runCloseWork(func() {
		change := d.client.SyncProjectHost
		if remove {
			change = d.client.UnbindProjectHost
		}
		project, err := change(context.Background(), binding.ID)
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			release()
			d.projectAdding = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesProjectFolder(), err, "userErrors.ssh")
				return
			}
			d.replaceSSHProject(*project)
		})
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
