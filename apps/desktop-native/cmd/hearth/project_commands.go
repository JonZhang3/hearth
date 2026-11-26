package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type projectCommandsView struct {
	dialog u.DialogState
	open   bool
	// menus hold each command row's edit and delete menu; deleting is the
	// command awaiting confirmation.
	menus         map[string]*u.ContextMenuState
	deleting      *c.ScriptDefinition
	deleteOpen    bool
	deleteBusy    bool
	deleteFailure string
	deleteDialog  u.DialogState
	project       c.ProjectWithWorktrees
	worktreeID    string
}

func (d *desktop) projectForWorktree(worktree string) *c.ProjectWithWorktrees {
	project, _ := d.worktreeByID(worktree)
	return project
}

// worktreeByID finds a known Worktree and its Project; both are nil when
// none has that ID. They point into the current projection.
func (d *desktop) worktreeByID(id string) (*c.ProjectWithWorktrees, *c.Worktree) {
	if d.data == nil {
		return nil, nil
	}
	for i := range d.data.Projects {
		project := &d.data.Projects[i]
		for j := range project.Worktrees {
			if project.Worktrees[j].ID == id {
				return project, &project.Worktrees[j]
			}
		}
	}
	return nil, nil
}

func (d *desktop) openProjectCommands(project c.ProjectWithWorktrees, worktree string) {
	view := &d.projectCommandsView
	view.open, view.project, view.worktreeID = true, project, worktree
	d.reloadProjectScripts(project.Project.ID)
}

func (d *desktop) updateProjectCommands(project c.ProjectWithWorktrees) {
	view := &d.projectCommandsView
	if view.project.Project.ID != project.Project.ID {
		return
	}
	if !slices.ContainsFunc(project.Worktrees, func(w c.Worktree) bool { return w.ID == view.worktreeID }) {
		view.open = false
		return
	}
	view.project = project
}

func (d *desktop) projectCommandRow(ctx *n.Context, item c.ScriptDefinition) {
	t := d.theme
	n.Row(ctx.Key(item.ID)).FillWidth().MinWidth(0).Padding(10, 12).Gap(12).AlignItems(n.Center).Children(func() {
		n.Box(ctx).Size(28, 28).Shrink(0).Radius(u.RadiusMD).Background(t.Tokens.Color("muted")).Center().AccessHidden(true).Children(func() {
			n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground"))
		})
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, item.Name).FillWidth().SingleLine().FontWeight(500)
			n.Text(ctx, item.Command).FillWidth().SingleLine().Font(t.CodeFont).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		})
		if dir := strings.TrimSpace(item.WorkingDirectory); dir != "" && dir != "." {
			n.Row(ctx).Shrink(1).MinWidth(0).MaxWidth(160).Gap(4).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("faint-foreground"))
				n.Text(ctx, dir).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("faint-foreground"))
			})
		}
		d.projectCommandMenu(ctx, item)
	})
}

// projectCommandMenu offers editing and deleting a saved command.
func (d *desktop) projectCommandMenu(ctx *n.Context, item c.ScriptDefinition) {
	view, t, tr := &d.projectCommandsView, d.theme, d.tr
	if view.menus == nil {
		view.menus = map[string]*u.ContextMenuState{}
	}
	menu := view.menus[item.ID]
	if menu == nil {
		menu = &u.ContextMenuState{FitContent: true}
		view.menus[item.ID] = menu
	}
	busy := d.projectMutationPending(view.project.Project.ID)
	trigger := t.Button(ctx.Key("actions"), u.ButtonOptions{Label: tr.CommonMoreActions(), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16)
	}})
	switch t.ContextMenu(ctx, menu, trigger, []u.ContextMenuAction{
		{ID: "edit", Label: tr.ScriptsEdit(), Icon: "Edit02Icon", Disabled: busy},
		{},
		{ID: "delete", Label: tr.ScriptsDelete(), Icon: "Delete02Icon", Destructive: true, Disabled: busy},
	}) {
	case "edit":
		view.open = false
		d.editScript(view.project, item)
		d.scriptEditor.returnToCommands = true
	case "delete":
		deleting := item
		view.deleting, view.deleteOpen, view.deleteFailure = &deleting, true, ""
	}
}

// commandRunning reports a live run of the command in any Worktree.
func (d *desktop) commandRunning(scriptID string) bool {
	for _, runs := range d.commandRuns.runs {
		if run, ok := runs[scriptID]; ok && run.State != "exited" {
			return true
		}
	}
	return false
}

// projectCommandDeleteDialog confirms removing a saved command. A run in
// progress keeps going; the dialog says so.
func (d *desktop) projectCommandDeleteDialog(ctx *n.Context) {
	view, t, tr := &d.projectCommandsView, d.theme, d.tr
	item := view.deleting
	if item == nil {
		return
	}
	description := tr.ScriptsDeleteDescription()
	if d.commandRunning(item.ID) {
		description += " " + tr.ScriptsDeleteRunning()
	}
	options := u.AlertDialogOptions{Title: tr.ScriptsDeleteTitle(item.Name), Description: description, AllowDismiss: func(u.DialogDismissReason) bool { return !view.deleteBusy }}
	t.AlertDialogContent(ctx, &view.deleteDialog, &view.deleteOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, options.Title); t.AlertDialogDescription(ctx, description) })
		if view.deleteFailure != "" {
			t.FieldError(ctx, view.deleteFailure)
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &view.deleteOpen, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: view.deleteBusy})
			if t.AlertDialogAction(ctx, &view.deleteOpen, options, u.ButtonOptions{Label: tr.ScriptsDelete(), Variant: u.ButtonDestructive, Disabled: view.deleteBusy}, true).Clicked() {
				d.deleteProjectCommand(*item)
			}
		})
	})
	if !view.deleteOpen && !view.deleteBusy {
		view.deleting = nil
	}
}

func (d *desktop) deleteProjectCommand(item c.ScriptDefinition) {
	view := &d.projectCommandsView
	if view.deleteBusy {
		return
	}
	view.deleteBusy, view.deleteFailure = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := d.client.DeleteScript(ctx, item.ID)
		mygo.RunOnMain(func() {
			view.deleteBusy = false
			if err != nil {
				view.deleteFailure = d.tr.UserErrorsScripts()
			} else {
				view.deleteOpen = false
				d.reloadProjectScripts(item.ProjectID)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) projectCommandsDialog(ctx *n.Context) {
	view := &d.projectCommandsView
	t, tr := d.theme, d.tr
	scripts := d.projectScripts(view.project.Project.ID)
	t.DialogContent(ctx, &view.dialog, &view.open, u.DialogOptions{Title: tr.ScriptsTitle(), Width: 480, Scrollable: true, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.ScriptsTitle())
		})
		if scripts.failure != nil {
			t.FieldError(ctx, tr.UserError(scripts.failure, "userErrors.scripts"))
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsRefresh(), Variant: u.ButtonSecondary, Disabled: scripts.loading}).Clicked() {
				d.reloadProjectScripts(view.project.Project.ID)
			}
		} else if !scripts.loaded {
			t.Spinner(ctx, tr.ScriptsTitle()).Size(16, 16)
		} else if len(scripts.items) == 0 {
			n.Column(ctx).FillWidth().Padding(24, 16).Gap(6).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(20, 20).TextColor(t.Tokens.Color("faint-foreground"))
				n.Text(ctx, tr.ScriptsEmptyTitle()).FontWeight(500)
				n.Text(ctx, tr.ScriptsEmptyMenuDescription()).Wrap().TextAlign(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		} else {
			// One list, as Settings shows commands: a row each, the command
			// line under its name, and the directory only when it is not the
			// Worktree root.
			n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Clip().Children(func() {
				for i, item := range scripts.items {
					if i > 0 {
						t.Separator(ctx, false, true)
					}
					d.projectCommandRow(ctx, item)
				}
			})
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsAdd(), Disabled: d.projectMutationPending(view.project.Project.ID)}).Clicked() {
				view.open = false
				d.openScriptEditor(view.project)
				d.scriptEditor.returnToCommands = true
			}
		})
	})
}
