package main

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

const (
	// chatDetailsFolderRows is how many rows the folders take in the details card before their
	// list scrolls. The half row tells that there are more.
	chatDetailsFolderRows = 12.5
	// chatDetailsFolderIndent puts the icons of a folder's Git rows below its name.
	chatDetailsFolderIndent = 16 + 6
)

// chatDetailsFolders lists the folders of a Project that has several, each with the Git rows
// that a Project with one folder has.
func (d *desktop) chatDetailsFolders(ctx *n.Context, worktree string, p chatDetailsPanel, folders []panelFolder) {
	d.chatDetailsSeparator(ctx.Key("separator"))
	n.Scroll(ctx.Key("list")).Column().FillWidth().Gap(chatDetailsRowGap).
		MaxHeight(chatDetailsFolderRows * (chatDetailsRowHeight + chatDetailsRowGap)).Children(func() {
		for _, folder := range folders {
			n.Column(ctx.Key(folder.id)).FillWidth().Shrink(0).Gap(chatDetailsRowGap).Children(func() {
				d.chatDetailsFolder(ctx, worktree, p, folder)
			})
		}
	})
}

// chatDetailsFolder shows a folder with its path, and below it the branch and the changes, if
// there are any.
func (d *desktop) chatDetailsFolder(ctx *n.Context, worktree string, p chatDetailsPanel, folder panelFolder) {
	if folder.worktree == "" {
		d.chatDetailsLinkedFolder(ctx, worktree, folder)
		return
	}
	_, w := d.worktreeByID(folder.worktree)
	if w == nil {
		return
	}
	if !folder.git {
		d.chatDetailsPlace(ctx, folder.name, folder.icon(), *w, "", false)
		return
	}
	s, repository := d.chatDetailsRepository(folder.worktree)
	d.chatDetailsPlace(ctx, folder.name, folder.icon(), *w, repository, false)
	changed := false
	if s.status != nil && !chatDetailsGitLoading(s) {
		count, _, _ := sourceChangeTotals(s.status)
		changed = count > 0
	}
	rows := n.Column(ctx.Key("git")).FillWidth().Padding(0, 0, 0, chatDetailsFolderIndent).Gap(chatDetailsRowGap)
	rows.Draw(func(p *n.Painter, r n.Rect) {
		// From below the folder's icon to the middle of each row.
		const top, middle, reach = -6, chatDetailsRowHeight / 2, 9
		x, below := r.X+14+8, float32(0)
		if changed {
			below = r.Y + chatDetailsRowHeight + chatDetailsRowGap
			d.connector(p, x, below, below+middle, reach, 0)
		}
		d.connector(p, x, r.Y+top, r.Y+middle, reach, below)
	})
	rows.Children(func() {
		switch {
		case chatDetailsGitLoading(s):
			d.chatDetailsSkeletonRow(ctx.Key("branch-loading"), 70, d.tr.DiffViewerLoading())
		case s.status == nil:
			d.chatDetailsGitRows(ctx, p, s, repository) // Says why there are none.
		default:
			d.chatDetailsBranchRow(ctx, p, s, repository)
			if changed {
				d.chatDetailsChangesRow(ctx, p, s)
			}
		}
	})
}

// chatDetailsLinkedFolder shows a repository that the Worktree has no checkout of. Its menu
// makes one.
func (d *desktop) chatDetailsLinkedFolder(ctx *n.Context, worktree string, folder panelFolder) {
	t, tr := d.theme, d.tr
	row := n.Row(ctx.Key("linked")).FillWidth().Height(chatDetailsRowHeight).PaddingX(14).Gap(6).AlignItems(n.Center)
	// The menu below reads the row's clicks.
	d.chatPressableRow(row, folder.name+", "+tr.PanelFolderOriginal())
	row.HasPopup(n.PopupMenu)
	menu := n.Local(row, "folder-menu", func() u.ContextMenuState { return u.ContextMenuState{MatchTriggerWidth: true} })
	row.Expanded(menu.Open)
	row.Children(func() {
		n.Icon(ctx, icons.Get(folder.icon(), false)).Size(16, 16).Shrink(0).AccessHidden(true)
		name := n.Text(ctx, folder.name).SingleLine().Grow(1).MinWidth(0)
		t.TooltipIfTruncated(ctx, name, name, folder.name)
		n.Text(ctx, tr.PanelFolderOriginal()).SingleLine().Shrink(0).TextColor(t.Tokens.Color("faint-foreground"))
	})
	adding := d.panels.adding[[2]string{worktree, folder.id}]
	if t.ContextMenu(ctx, menu, row, []u.ContextMenuAction{
		{ID: "add", Label: tr.PanelFolderAdd(), Icon: "FolderAddIcon", Disabled: adding || d.worktreeBusy(worktree)},
	}) == "add" {
		d.addWorktreeRepository(worktree, folder.id)
	}
}
