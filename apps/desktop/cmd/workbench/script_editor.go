package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"time"
)

type scriptEditorState struct {
	filterMotion     u.DisclosureState
	open, busy       bool
	returnToCommands bool
	// listFailure is the saved-command list error last shown, so a failed
	// read is reported once rather than over the scan's own result.
	listFailure error
	// editing is the saved command being changed; nil adds new ones.
	editing                           *c.ScriptDefinition
	dialog                            u.DialogState
	project                           c.ProjectWithWorktrees
	mode                              int
	name, command, directory, failure string
	discovery                         app.ScriptDiscovery
	scanCancel                        context.CancelFunc
	search                            string
	searchChanged                     time.Time
	filters                           bool
}

func (d *desktop) openScriptEditor(project c.ProjectWithWorktrees) {
	if d.scriptEditor != nil && d.scriptEditor.scanCancel != nil {
		d.scriptEditor.scanCancel()
	}
	s := &scriptEditorState{open: true, project: project}
	d.scriptEditor = s
	var chosen *c.Worktree
	for i := range project.Worktrees {
		w := &project.Worktrees[i]
		if w.Availability != "available" {
			continue
		}
		if chosen == nil || w.IsMainWorktree {
			chosen = w
		}
		if d.data.Application.CurrentWorktreeID != nil && w.ID == *d.data.Application.CurrentWorktreeID {
			chosen = w
			break
		}
	}
	if chosen != nil {
		d.scanCommands(s, chosen.ID)
	}
	// Discovery marks commands already saved; it reads the shared list.
	d.reloadProjectScripts(project.Project.ID)
}

// editScript opens the manual form on a saved command, to change its name,
// command line or directory.
func (d *desktop) editScript(project c.ProjectWithWorktrees, script c.ScriptDefinition) {
	if d.scriptEditor != nil && d.scriptEditor.scanCancel != nil {
		d.scriptEditor.scanCancel()
	}
	edited := script
	d.scriptEditor = &scriptEditorState{open: true, project: project, mode: 1, editing: &edited, name: script.Name, command: script.Command, directory: script.WorkingDirectory}
}

func (d *desktop) scanCommands(s *scriptEditorState, worktreeID string) {
	if s.scanCancel != nil {
		s.scanCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.scanCancel = cancel
	generation := s.discovery.Begin(worktreeID)
	hosts := []string{}
	for _, worktree := range s.project.Worktrees {
		if worktree.ID != worktreeID || s.project.HostBindings == nil || worktree.BindingID == nil {
			continue
		}
		for _, binding := range *s.project.HostBindings {
			if binding.ID == *worktree.BindingID && binding.Host.ConnectionProfileID != nil {
				hosts = append(hosts, *binding.Host.ConnectionProfileID)
			}
		}
		break
	}
	release := d.authorizeSSH(hosts)
	go func() {
		result, err := d.client.DiscoverScripts(ctx, worktreeID)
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
		if s.editing != nil {
			item := items[0]
			_, err = d.client.UpdateScript(context.Background(), c.ScriptUpdateInput{ID: s.editing.ID, ScriptCreateInput: item})
		} else if discovered {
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
				d.reloadProjectScripts(s.project.Project.ID)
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
	saved := d.projectScripts(s.project.Project.ID)
	s.discovery.Saved = saved.items
	if saved.failure != s.listFailure {
		s.listFailure = saved.failure
		if saved.failure != nil {
			s.discovery.Error = tr.ScriptsDiscoveryFailed()
		}
	}
	description := tr.ScriptsDiscoveryDescription()
	if s.mode == 1 {
		description = tr.ScriptsEditorDescription()
	}
	title := tr.ScriptsAdd()
	if s.editing != nil {
		title = tr.ScriptsEdit()
	}
	discovering := s.mode == 0
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: title, Description: description, Width: 672, Scrollable: !discovering, FlushBody: discovering, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .9).LineHeight(1.5)
		n.Column(ctx).FillWidth().Shrink(0).Gap(16).Children(func() {
			t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, description) })
			// Editing changes one saved command, so there is nothing to discover.
			if s.editing == nil {
				t.SegmentedChoice(ctx, &s.mode, tr.ScriptsAdd(), s.busy, tr.ScriptsDiscover(), tr.ScriptsManual())
			}
		})
		if discovering {
			d.scriptDiscoveryPanel(ctx, s)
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
	// Opened from the commands dialog, the editor returns there however it
	// closes: saved, cancelled or dismissed.
	if !s.open && !s.busy && s.returnToCommands {
		s.returnToCommands = false
		if view := &d.projectCommandsView; view.project.Project.ID == s.project.Project.ID && d.data.Session != nil && d.data.Session.WorktreeID == view.worktreeID {
			view.open = true
		}
	}
}
