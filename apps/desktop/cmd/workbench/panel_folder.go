package main

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// The Source Control and Files panels of a view show one folder of its Project at a time.
// It is the folder that the view's Worktree belongs to until another one is chosen.

// panelFolder is a folder of the Project as the presented view sees it.
type panelFolder struct {
	id, name string
	git      bool
	// worktree has the folder's files for this view: the view's own Worktree, the checkout
	// beside it, or the user's own folder. It is empty for a repository that the view's
	// Worktree has only a link to.
	worktree string
}

func (f panelFolder) icon() string {
	if f.git {
		return "FolderGitTwoIcon"
	}
	return "Folder01Icon"
}

// panelFolderState holds what the panels show of Projects with several folders.
type panelFolderState struct {
	// chosen is the folder that each view shows, by the view's identity.
	chosen map[string]string
	menu   u.ContextMenuState
	// adding are the repositories that are getting a checkout, by Worktree and folder.
	adding map[[2]string]bool
}

// folderNames names the folders of a Project by their directory, with the one above it in
// front where two are called the same.
func folderNames(folders []c.ProjectHostBinding) map[string]string {
	count := map[string]int{}
	for _, folder := range folders {
		count[filepath.Base(folder.RootPath)]++
	}
	names := make(map[string]string, len(folders))
	for _, folder := range folders {
		name := filepath.Base(folder.RootPath)
		if count[name] > 1 {
			name = filepath.Base(filepath.Dir(folder.RootPath)) + "/" + name
		}
		names[folder.ID] = name
	}
	return names
}

// checkoutName names a checkout by the folder of its Project that it belongs to.
func (d *desktop) checkoutName(worktree string) string {
	project, w := d.worktreeByID(worktree)
	if w == nil {
		return ""
	}
	if w.BindingID != nil {
		if name := folderNames(localFolders(*project))[*w.BindingID]; name != "" {
			return name
		}
	}
	return c.HostPathName(w.Path)
}

// panelFolders lists the folders that the presented view can show. It is empty if there is
// nothing to choose from.
func (d *desktop) panelFolders() []panelFolder {
	if d.data == nil || d.data.Session == nil {
		return nil
	}
	return d.foldersFrom(d.data.Session.WorktreeID)
}

// foldersFrom lists the folders that work in a Worktree has at hand. It is empty if the
// Worktree has only its own, as on an SSH host.
func (d *desktop) foldersFrom(worktree string) []panelFolder {
	project, own := d.worktreeByID(worktree)
	if own == nil || own.BindingID == nil {
		return nil
	}
	folders := localFolders(*project)
	if len(folders) < 2 || !slices.ContainsFunc(folders, func(folder c.ProjectHostBinding) bool { return folder.ID == *own.BindingID }) {
		return nil
	}
	names := folderNames(folders)
	var list []panelFolder
	for _, folder := range folders {
		item := panelFolder{id: folder.ID, name: names[folder.ID], git: folder.VCS == "git"}
		linked := own.Shared() && item.git
		main := ""
		for _, w := range project.Worktrees {
			if w.BindingID == nil || *w.BindingID != folder.ID || w.Availability != "available" {
				continue
			}
			switch {
			case w.IsMainWorktree:
				main = w.ID
			case linked && w.OwnerWorktreeID != nil && *w.OwnerWorktreeID == own.ID:
				item.worktree = w.ID
			}
		}
		switch {
		case folder.ID == *own.BindingID:
			item.worktree = own.ID
		case main == "":
			continue // The folder is gone.
		case !linked:
			item.worktree = main
		}
		list = append(list, item)
	}
	if len(list) < 2 {
		return nil
	}
	return list
}

// panelFolder is the folder that the panels show. ok is false if the Project has only one.
// With git, a chosen folder that is no repository gives way to the view's own.
func (d *desktop) panelFolder(git bool) (folder panelFolder, ok bool) {
	folders := d.panelFolders()
	if folders == nil {
		return panelFolder{}, false
	}
	session := d.data.Session
	chosen := d.panels.chosen[session.ViewIdentity()]
	for _, item := range folders {
		if item.id == chosen && (item.git || !git) {
			return item, true
		}
		if (item.git || !git) && (item.worktree == session.WorktreeID || folder.id == "") {
			folder = item
		}
	}
	return folder, folder.id != ""
}

// panelRepositories lists the Worktrees whose Git actions the presented view offers: those of
// all folders in the Chat's details, one of them also in the Source Control panel.
func (d *desktop) panelRepositories() []string {
	if d.data == nil || d.data.Session == nil {
		return nil
	}
	var list []string
	if own := d.data.Session.WorktreeID; d.explorerGitEnabled(own) {
		list = append(list, own)
	}
	for _, folder := range d.panelFolders() {
		if folder.git && folder.worktree != "" && !slices.Contains(list, folder.worktree) {
			list = append(list, folder.worktree)
		}
	}
	return list
}

// sourceControlEnabled tells whether the presented view has a repository to show.
func (d *desktop) sourceControlEnabled(worktree string) bool {
	return d.explorerGitEnabled(worktree) || slices.ContainsFunc(d.panelFolders(), func(folder panelFolder) bool { return folder.git })
}

// choosePanelFolder makes the panels of the presented view show a folder.
func (d *desktop) choosePanelFolder(id string) {
	if d.panels.chosen == nil {
		d.panels.chosen = map[string]string{}
	}
	d.panels.chosen[d.data.Session.ViewIdentity()] = id
	d.window.Invalidate()
}

// showPanelCheckout makes the panels show the folder that a checkout belongs to.
func (d *desktop) showPanelCheckout(worktree string) {
	for _, folder := range d.panelFolders() {
		if folder.worktree == worktree {
			d.choosePanelFolder(folder.id)
			return
		}
	}
}

// viewShows tells whether the presented view can show the files of a Worktree: its own, or
// one that has another folder of the Project for it.
func (d *desktop) viewShows(worktree string) bool {
	if d.data == nil || d.data.Session == nil || worktree == "" {
		return false
	}
	if d.data.Session.WorktreeID == worktree {
		return true
	}
	for _, folder := range d.panelFolders() {
		if folder.worktree == worktree {
			return true
		}
	}
	return false
}

// panelFolderPath finds the checkout beside the view's own that a path outside it is in,
// and the path there. It is empty for any other path.
func (d *desktop) panelFolderPath(target chatPathTarget) (worktree, relative string) {
	if target.inside {
		return "", ""
	}
	for _, folder := range d.panelFolders() {
		if folder.worktree == "" || folder.worktree == d.data.Session.WorktreeID {
			continue
		}
		relative, err := filepath.Rel(d.chatWorktreePath(folder.worktree), target.full)
		if err == nil && filepath.IsLocal(relative) {
			if relative = filepath.ToSlash(relative); relative == "." {
				relative = ""
			}
			return folder.worktree, relative
		}
	}
	return "", ""
}

// checkoutBeside is what a Tab of the presented view notes to show files of a Worktree:
// nothing for the view's own.
func (d *desktop) checkoutBeside(worktree string) string {
	if d.data.Session.WorktreeID == worktree {
		return ""
	}
	return worktree
}

// panelFolderSwitch names the folder that a panel shows and lets the user choose another.
// It shows nothing for a Project with one folder.
func (d *desktop) panelFolderSwitch(ctx *n.Context, git bool) bool {
	shown, ok := d.panelFolder(git)
	if !ok {
		return false
	}
	t, tr := d.theme, d.tr
	menu := &d.panels.menu
	trigger := t.Button(ctx.Key("folder-switch"), u.ButtonOptions{Label: tr.PanelFolderChoose(shown.name), Variant: u.ButtonGhost, Size: "sm", Popup: n.PopupMenu, Expanded: menu.Open, Children: func() {
		n.Icon(ctx, icons.Get(shown.icon(), false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
		n.Text(ctx, shown.name).SingleLine().MinWidth(0).FontWeight(500)
		n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("icon"))
	}}).PaddingX(6).MinWidth(0)
	opening := trigger.Clicked() && !menu.Open
	var actions []u.ContextMenuAction
	for _, folder := range d.panelFolders() {
		if git && !folder.git {
			continue
		}
		action := u.ContextMenuAction{ID: folder.id, Label: folder.name, Icon: folder.icon(), Checked: new(folder.id == shown.id)}
		if git && folder.worktree != "" && (menu.Open || opening) {
			// The menu tells where something changed, which only the shown folder keeps up with.
			source := d.sourceControl.worktrees[folder.worktree]
			if source != nil && opening {
				d.reloadSourceStatus(source)
			}
			if source == nil {
				source = d.sourceWorktreeFor(folder.worktree)
			}
			if source.status != nil {
				if count, added, deleted := sourceChangeTotals(source.status); count > 0 {
					stats := c.SourceControlLineStats{Additions: added, Deletions: deleted}
					action.Value = "+" + d.formatCount(added) + " −" + d.formatCount(deleted)
					action.RenderValue = func(ctx *n.Context) { d.chatChangeStats(ctx, stats) }
				}
			}
		}
		actions = append(actions, action)
	}
	if id := t.ContextMenu(ctx, menu, trigger, actions); id != "" {
		d.choosePanelFolder(id)
	}
	return true
}

// panelFolderRow is the top of a panel that has nothing else to show there.
func (d *desktop) panelFolderRow(ctx *n.Context, git bool) {
	if d.panelFolders() != nil {
		n.Row(ctx.Key("folder-row")).FillWidth().Height(36).Shrink(0).PaddingX(8).AlignItems(n.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(d.theme.Tokens.Color("edge")).Children(func() { d.panelFolderSwitch(ctx, git) })
	}
}

// panelFolderMissing stands in for a panel whose repository the Worktree has only a link to.
func (d *desktop) panelFolderMissing(ctx *n.Context, folder panelFolder, git bool) {
	t, tr := d.theme, d.tr
	worktree := d.data.Session.WorktreeID
	adding := d.panels.adding[[2]string{worktree, folder.id}]
	n.Column(ctx).Fill().MinWidth(0).Children(func() {
		d.panelFolderRow(ctx, git)
		n.Column(ctx).FillWidth().Grow(1).Padding(24, 16, 60, 16).Gap(4).AlignItems(n.Center).Justify(n.Center).Children(func() {
			n.Text(ctx, tr.PanelFolderMissing(folder.name)).Wrap().TextAlign(n.Center).FontWeight(500)
			n.Text(ctx, tr.PanelFolderMissingDescription()).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
			n.Box(ctx).Height(8)
			if t.Button(ctx, u.ButtonOptions{Label: tr.PanelFolderAdd(), Variant: u.ButtonOutline, Size: "sm", Disabled: adding || d.worktreeBusy(worktree)}).Clicked() {
				d.addWorktreeRepository(worktree, folder.id)
			}
		})
	})
}

// addWorktreeRepository gives a repository a checkout in a Worktree. The Projects are read
// again when the Runtime reports it, which makes the panels show it.
func (d *desktop) addWorktreeRepository(worktree, folder string) {
	if d.panels.adding == nil {
		d.panels.adding = map[[2]string]bool{}
	}
	key := [2]string{worktree, folder}
	d.panels.adding[key] = true
	go func() {
		err := d.client.AddWorktreeRepository(context.Background(), c.WorktreeRepositoryInput{WorktreeID: worktree, WorktreeRepository: c.WorktreeRepository{BindingID: folder}})
		mygo.RunOnMain(func() {
			delete(d.panels.adding, key)
			if err != nil {
				d.toastError(d.tr.PanelFolderAddFailed(), err, "userErrors.git")
			}
			d.window.Invalidate()
		})
	}()
}
