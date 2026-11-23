package main

import (
	"context"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type projectCommandsView struct {
	dialog      u.DialogState
	open        bool
	project     c.ProjectWithWorkspaces
	workspaceID string
	items       []c.ScriptDefinition
	loading     bool
	failure     string
	request     uint64
}

func (d *desktop) projectForWorkspace(workspace string) *c.ProjectWithWorkspaces {
	for _, project := range d.data.Projects {
		for _, candidate := range project.Workspaces {
			if candidate.ID == workspace {
				return &project
			}
		}
	}
	return nil
}

func (d *desktop) openProjectCommands(project c.ProjectWithWorkspaces, workspace string) {
	view := &d.projectCommandsView
	if project.Project.ID != view.project.Project.ID {
		view.items = nil
	}
	view.open, view.project, view.workspaceID = true, project, workspace
	d.loadProjectCommands(view)
}

func (d *desktop) loadProjectCommands(view *projectCommandsView) {
	view.request++
	request, projectID := view.request, view.project.Project.ID
	view.loading, view.failure = true, ""
	go func() {
		items, err := d.client.ListScripts(context.Background(), projectID)
		mygo.RunOnMain(func() {
			if request != view.request {
				return
			}
			view.loading = false
			if err != nil {
				view.failure = d.tr.UserError(err, "userErrors.scripts")
			} else {
				view.items = items
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) updateProjectCommands(project c.ProjectWithWorkspaces) {
	view := &d.projectCommandsView
	if view.project.Project.ID != project.Project.ID {
		return
	}
	if !slices.ContainsFunc(project.Workspaces, func(w c.Workspace) bool { return w.ID == view.workspaceID }) {
		view.open = false
		view.request++
		return
	}
	view.project = project
	if view.open {
		d.loadProjectCommands(view)
	}
}

func (d *desktop) projectCommandsDialog(ctx *n.Context) {
	view := &d.projectCommandsView
	t, tr := d.theme, d.tr
	t.DialogContent(ctx, &view.dialog, &view.open, u.DialogOptions{Title: tr.ScriptsTitle(), Description: view.project.Project.Name, Width: 480, Scrollable: true, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.ScriptsTitle())
			t.DialogDescription(ctx, view.project.Project.Name)
		})
		if view.failure != "" {
			t.FieldError(ctx, view.failure)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsRefresh(), Variant: u.ButtonSecondary}).Clicked() {
				d.loadProjectCommands(view)
			}
		} else if view.loading && len(view.items) == 0 {
			t.Spinner(ctx, tr.ScriptsTitle()).Size(16, 16)
		} else if len(view.items) == 0 {
			n.Text(ctx, tr.ScriptsEmptyMenuDescription()).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
		}
		for _, item := range view.items {
			n.Column(ctx.Key(item.ID)).FillWidth().Padding(10, 12).Gap(4).Radius(u.RadiusLG).Background(t.Tokens.Color("well")).Children(func() {
				n.Text(ctx, item.Name).FontWeight(500).Wrap()
				n.Text(ctx, item.Command).Font(t.CodeFont).FontSize(t.CodeFontSize).Wrap()
				n.Text(ctx, item.WorkingDirectory).TextColor(t.Tokens.Color("muted-foreground")).Wrap()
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
