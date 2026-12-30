package main

import (
	"fmt"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatDetailsFolderRows is how many folders the details card shows before its list scrolls.
// The half row tells that there are more.
const chatDetailsFolderRows = 6.5

// chatDetailsFolders lists the folders of a Project that has several, in the place of the
// rows for its path, branch and changes.
func (d *desktop) chatDetailsFolders(ctx *n.Context, worktree string, p chatDetailsPanel, folders []panelFolder) {
	d.chatDetailsSeparator(ctx.Key("separator"))
	n.Scroll(ctx.Key("list")).Column().FillWidth().Gap(chatDetailsRowGap).
		MaxHeight(chatDetailsFolderRows * (chatDetailsRowHeight + chatDetailsRowGap)).Children(func() {
		for _, folder := range folders {
			d.chatDetailsFolderRow(ctx.Key(folder.id), worktree, p, folder)
		}
	})
}

// chatDetailsFolderRow shows a folder with its branch and changes, and the one Git action
// that is its next step. The row opens the menu with everything else.
// ctx carries the key that tells the row from the others.
func (d *desktop) chatDetailsFolderRow(ctx *n.Context, worktree string, p chatDetailsPanel, folder panelFolder) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	var branch *sourceBranchControls
	count, stats, note, repository := 0, c.SourceControlLineStats{}, "", ""
	switch {
	case folder.worktree == "":
		note = tr.PanelFolderOriginal()
	case folder.git:
		s := d.sourceWorktreeFor(folder.worktree)
		d.loadSourceRemotes(s)
		repository = sourceGitHubRepositoryURL(s.refs.remotes)
		if s.status != nil {
			controls := d.sourceBranchControls(p, s, repository)
			branch = &controls
			count, stats.Additions, stats.Deletions = sourceChangeTotals(s.status)
		}
	}
	label := folder.name
	if note != "" {
		label += ", " + note
	}
	if branch != nil {
		label += ", " + branch.label()
		if count > 0 {
			label += fmt.Sprintf(", %s %d +%d −%d", tr.ChatDetailsChanges(), count, stats.Additions, stats.Deletions)
		}
	}
	row := n.Row(ctx).FillWidth().Height(chatDetailsRowHeight).Shrink(0).PaddingX(14).Gap(6).AlignItems(n.Center)
	// The menu below reads the row's clicks.
	d.chatPressableRow(row, label)
	row.HasPopup(n.PopupMenu)
	menu := n.Local(row, "folder-menu", func() u.ContextMenuState { return u.ContextMenuState{MatchTriggerWidth: true} })
	row.Expanded(menu.Open)
	row.Children(func() {
		n.Icon(ctx, icons.Get(folder.icon(), false)).Size(16, 16).Shrink(0).AccessHidden(true)
		name := n.Text(ctx, folder.name).SingleLine().MinWidth(0)
		t.TooltipIfTruncated(ctx, name, name, folder.name)
		n.Row(ctx).Grow(1).MinWidth(0).Gap(4).AlignItems(n.Center).TextColor(muted).Children(func() {
			if branch == nil {
				n.Text(ctx, note).SingleLine().MinWidth(0)
				return
			}
			n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
			text := n.Text(ctx, branch.name).SingleLine().MinWidth(0)
			t.TooltipIfTruncated(ctx, text, text, branch.name)
			for _, item := range branch.divergence {
				d.sourceDivergenceCount(ctx, item)
			}
		})
		switch {
		case branch == nil:
		case count > 0:
			row.Padding(0, 4, 0, 14)
			d.chatChangeStats(ctx, stats)
			d.chatDetailsCommitButton(ctx, p, branch.s)
		case branch.next != "":
			row.Padding(0, 4, 0, 14)
			branch.nextButton(ctx)
		}
	})

	adding := d.panels.adding[[2]string{worktree, folder.id}]
	action := t.ContextMenuDynamic(ctx, menu, row, func(bool) []u.ContextMenuAction {
		if folder.worktree == "" {
			return []u.ContextMenuAction{{ID: "add", Label: tr.PanelFolderAdd(), Icon: "FolderAddIcon", Disabled: adding || d.worktreeBusy(worktree)}}
		}
		var actions []u.ContextMenuAction
		if branch != nil {
			actions = append(actions, u.ContextMenuAction{ID: "changes", Label: tr.SourceControlOpenChanges(), Icon: "PlusMinusSquare01Icon"}, u.ContextMenuAction{})
			actions = append(append(actions, branch.actions()...), u.ContextMenuAction{})
		}
		// The entries that open the folder end with a separator of their own.
		actions = append(actions, d.worktreeOpenInActions(folder.worktree)...)
		if repository != "" {
			actions = append(actions, u.ContextMenuAction{ID: "repository", Label: tr.ChatDetailsOpenRepository(), Icon: "GithubIcon"})
		}
		return append(actions,
			u.ContextMenuAction{ID: "path", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"},
			u.ContextMenuAction{ID: "terminal", Label: tr.ChatDetailsOpenTerminal(), Icon: "ComputerTerminal01Icon", Disabled: !d.canCreateTerminal()},
		)
	})
	switch action {
	case "":
	case "add":
		d.addWorktreeRepository(worktree, folder.id)
	case "changes":
		if d.data.Session != nil && d.data.Session.WorktreeID == worktree {
			d.choosePanelFolder(folder.id)
			d.openViewTool(worktree, "source-control")
		}
	case "repository":
		d.openChatDetailURL(repository)
	case "path":
		mygo.Clipboard.WriteText(d.chatWorktreePath(folder.worktree))
	case "terminal":
		cwd := c.TerminalCwd{Kind: "worktree"}
		if folder.worktree != worktree {
			cwd = c.TerminalCwd{Kind: "fixed", Path: d.chatWorktreePath(folder.worktree)}
		}
		d.createTerminalAt(cwd)
	default:
		if strings.HasPrefix(action, "open:") {
			d.openWorktreeIn(folder.worktree, action, false)
		} else if branch != nil {
			branch.run(action)
		}
	}
}
