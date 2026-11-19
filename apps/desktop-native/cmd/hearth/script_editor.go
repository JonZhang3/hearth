package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"time"
)

type scriptEditorState struct {
	filterMotion                      u.DisclosureState
	open, busy                        bool
	returnToCommands                  bool
	dialog                            u.DialogState
	project                           c.ProjectWithWorkspaces
	mode                              int
	name, command, directory, failure string
	discovery                         app.ScriptDiscovery
	scanCancel                        context.CancelFunc
	search                            string
	searchChanged                     time.Time
	filters                           bool
}

func (d *desktop) openScriptEditor(project c.ProjectWithWorkspaces) {
	if d.scriptEditor != nil && d.scriptEditor.scanCancel != nil {
		d.scriptEditor.scanCancel()
	}
	s := &scriptEditorState{open: true, project: project}
	d.scriptEditor = s
	var chosen *c.Workspace
	for i := range project.Workspaces {
		w := &project.Workspaces[i]
		if w.Availability != "available" {
			continue
		}
		if chosen == nil || w.IsMainWorktree {
			chosen = w
		}
		if d.data.Application.CurrentWorkspaceID != nil && w.ID == *d.data.Application.CurrentWorkspaceID {
			chosen = w
			break
		}
	}
	if chosen != nil {
		d.scanCommands(s, chosen.ID)
	}
	go func() {
		saved, err := d.client.ListScripts(context.Background(), project.Project.ID)
		mygo.RunOnMain(func() {
			if d.scriptEditor != s || !s.open {
				return
			}
			if err != nil {
				s.discovery.Error = d.tr.ScriptsDiscoveryFailed()
			} else {
				s.discovery.Saved = saved
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) scanCommands(s *scriptEditorState, workspaceID string) {
	if s.scanCancel != nil {
		s.scanCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.scanCancel = cancel
	generation := s.discovery.Begin(workspaceID)
	hosts := []string{}
	for _, workspace := range s.project.Workspaces {
		if workspace.ID != workspaceID || s.project.HostBindings == nil || workspace.BindingID == nil {
			continue
		}
		for _, binding := range *s.project.HostBindings {
			if binding.ID == *workspace.BindingID && binding.Host.ConnectionProfileID != nil {
				hosts = append(hosts, *binding.Host.ConnectionProfileID)
			}
		}
		break
	}
	release := d.authorizeSSH(hosts)
	go func() {
		result, err := d.client.DiscoverScripts(ctx, workspaceID)
		mygo.RunOnMain(func() {
			release()
			if d.scriptEditor != s || !s.open {
				return
			}
			if s.discovery.Complete(generation, result, err) {
				if err != nil {
					s.discovery.Error = d.tr.ScriptsDiscoveryFailed()
				}
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) saveCommands(s *scriptEditorState, items []c.ScriptCreateInput, discovered bool) {
	if s.busy || len(items) == 0 {
		return
	}
	s.busy = true
	s.failure = ""
	go func() {
		var err error
		if discovered {
			_, err = d.client.CreateScripts(context.Background(), c.ScriptCreateManyInput{ProjectID: s.project.Project.ID, Items: items})
		} else {
			_, err = d.client.CreateScript(context.Background(), items[0])
		}
		mygo.RunOnMain(func() {
			if d.scriptEditor != s {
				return
			}
			s.busy = false
			if err != nil {
				s.failure = d.tr.UserErrorsScripts()
			} else {
				s.open = false
				if view := &d.projectCommandsView; view.project.Project.ID == s.project.Project.ID {
					if s.returnToCommands && d.data.Session != nil && d.data.Session.WorkspaceID == view.workspaceID {
						view.open = true
					}
					d.loadProjectCommands(view)
				}
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) scriptDialog(ctx *n.Context) {
	s := d.scriptEditor
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.ScriptsDiscoveryDescription()
	if s.mode == 1 {
		description = tr.ScriptsEditorDescription()
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.ScriptsAdd(), Description: description, Width: 672, Scrollable: true, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .9).LineHeight(1.5)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.ScriptsAdd()); t.DialogDescription(ctx, description) })
		t.SegmentedChoice(ctx, &s.mode, tr.ScriptsAdd(), s.busy, tr.ScriptsDiscover(), tr.ScriptsManual())
		if s.mode == 0 {
			n.Column(ctx).FillWidth().Gap(12).Children(func() { d.scriptDiscoveryPanel(ctx, s) })
		} else {
			t.FieldGroup(ctx).Children(func() {
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					label := t.FieldLabel(ctx, tr.ScriptsName(), u.LabelOptions{})
					t.Input(ctx, &s.name, u.FieldOptions{Label: tr.ScriptsName(), Disabled: s.busy}).LabelledBy(label).MaxLength(80)
				})
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					label := t.FieldLabel(ctx, tr.ScriptsCommand(), u.LabelOptions{})
					t.Textarea(ctx, &s.command, u.FieldOptions{Label: tr.ScriptsCommand(), Disabled: s.busy}).LabelledBy(label).MinHeight(112).MaxLength(4000).Font(t.CodeFont).FontSize(t.CodeFontSize)
				})
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					var label, description n.Element
					n.Column(ctx).Gap(4).Children(func() {
						label = t.FieldLabel(ctx, tr.ScriptsWorkingDirectory(), u.LabelOptions{})
						description = t.FieldDescription(ctx, tr.ScriptsWorkingDirectoryDescription()).FontSize(t.UIFontSize * 12 / 14)
					})
					t.Input(ctx, &s.directory, u.FieldOptions{Label: tr.ScriptsWorkingDirectory(), Placeholder: ".", Disabled: s.busy}).LabelledBy(label).DescribedBy(description).MaxLength(1024)
				})
			})
			if s.failure != "" {
				t.FieldError(ctx, s.failure)
			}
			input := c.ScriptCreateInput{ProjectID: s.project.Project.ID, Name: s.name, Command: s.command, WorkingDirectory: s.directory}
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
					s.open = false
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsSave(), Disabled: s.busy || !app.ScriptInputValid(input)}).Clicked() {
					d.saveCommands(s, []c.ScriptCreateInput{input}, false)
				}
			})
		}
	})
	if !s.open && s.scanCancel != nil {
		s.scanCancel()
		s.scanCancel = nil
		s.discovery.Cancel()
	}
}
