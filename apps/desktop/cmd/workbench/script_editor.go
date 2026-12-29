package main

import (
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"path/filepath"
	"strings"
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
	editing                  *c.ScriptDefinition
	dialog                   u.DialogState
	project                  c.ProjectWithWorktrees
	mode                     int
	name, command, directory string
	failure                  i18n.UserMessage
	discovery                app.ScriptDiscovery
	scanCancel               context.CancelFunc
	search                   string
	searchChanged            time.Time
	filters                  bool
	// worktreeID is the Worktree the dialog reads: discovery scans it and the
	// working directory is checked against it. Commands are still saved to
	// the Project.
	worktreeID       string
	directoryChanged time.Time
	directoryCheck   scriptDirectoryCheck
}

// scriptDirectoryCheck is the last answer to whether the working directory
// exists in the reference Worktree, keyed by Worktree and directory.
type scriptDirectoryCheck struct {
	key, pending string
	missing      bool
}

// openScriptEditor adds commands to a Project, reading the preferred
// Worktree when it is available.
func (d *desktop) openScriptEditor(project c.ProjectWithWorktrees, preferred string) {
	if d.scriptEditor != nil && d.scriptEditor.scanCancel != nil {
		d.scriptEditor.scanCancel()
	}
	s := &scriptEditorState{open: true, project: project}
	s.worktreeID = d.scriptReferenceWorktree(project, preferred)
	d.scriptEditor = s
	if s.worktreeID != "" {
		d.scanCommands(s, s.worktreeID)
	}
	// Discovery marks commands already saved; it reads the shared list.
	d.reloadProjectScripts(project.Project.ID)
}

// editScript opens the manual form on a saved command, to change its name,
// command line or directory. It reads the preferred Worktree when available.
func (d *desktop) editScript(project c.ProjectWithWorktrees, script c.ScriptDefinition, preferred string) {
	if d.scriptEditor != nil && d.scriptEditor.scanCancel != nil {
		d.scriptEditor.scanCancel()
	}
	edited := script
	// The dialog reads a checkout of the folder that the command runs in.
	if _, w := d.worktreeByID(preferred); script.BindingID != "" && (w == nil || w.BindingID == nil || *w.BindingID != script.BindingID) {
		for _, w := range project.Worktrees {
			if w.IsMainWorktree && w.BindingID != nil && *w.BindingID == script.BindingID {
				preferred = w.ID
			}
		}
	}
	d.scriptEditor = &scriptEditorState{open: true, project: project, mode: 1, editing: &edited, name: script.Name, command: script.Command, directory: script.WorkingDirectory, worktreeID: d.scriptReferenceWorktree(project, preferred)}
}

// scriptReferenceWorktree picks the available Worktree the dialog reads: the
// preferred one, else the current one, else the first, which is a main one.
func (d *desktop) scriptReferenceWorktree(project c.ProjectWithWorktrees, preferred string) string {
	if preferred == "" && d.data.Application.CurrentWorktreeID != nil {
		preferred = *d.data.Application.CurrentWorktreeID
	}
	chosen := ""
	for _, w := range project.Worktrees {
		if w.Availability != "available" || w.Beside() {
			continue
		}
		if w.ID == preferred {
			return w.ID
		}
		if chosen == "" {
			chosen = w.ID
		}
	}
	return chosen
}

// scriptWorktreeOptions lists the Worktrees the dialog can read.
func (d *desktop) scriptWorktreeOptions(s *scriptEditorState) []u.SelectOption {
	options := []u.SelectOption{}
	for _, w := range s.project.Worktrees {
		if w.Availability != "available" || w.Beside() {
			continue
		}
		// Named as the Composer names it, with its checked-out branch below.
		name, description := composerWorktreeName(s.project, w), ""
		if w.Branch != nil && *w.Branch != name {
			description = *w.Branch
		}
		options = append(options, u.SelectOption{Value: w.ID, Label: name, Description: description})
	}
	return options
}

// scriptWorktreePicker shows which Worktree the dialog reads and lets people
// change it when there is a choice. Changing it rescans for new commands.
func (d *desktop) scriptWorktreePicker(ctx *n.Context, s *scriptEditorState, options []u.SelectOption) {
	t, tr := d.theme, d.tr
	value := func(ctx *n.Context, text string) {
		n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
			drawWorktreeIcon(ctx, s.project.Project.VCS == "git")
			n.Text(ctx, text).Grow(1).MinWidth(0).SingleLine()
		})
	}
	if len(options) == 1 {
		n.Row(ctx).Height(32).MaxWidth(240).PaddingX(10).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleGroup).Label(tr.ScriptsScanWorktree() + ": " + options[0].Label).Children(func() { value(ctx, options[0].Label) })
		return
	}
	old := s.worktreeID
	t.SelectChoiceWithOptions(ctx, &s.worktreeID, options, u.SelectChoiceOptions{Label: tr.ScriptsScanWorktree(), Disabled: s.busy, Ghost: true, Inline: true, AlignEnd: s.editing == nil, PanelWidth: 280, ChevronSize: 14, RenderValue: value})
	if old != s.worktreeID && s.editing == nil {
		d.scanCommands(s, s.worktreeID)
	}
}

// scriptWorktreeRoot names the reference Worktree's directory, which the
// working directory is relative to.
func (d *desktop) scriptWorktreeRoot(s *scriptEditorState) string {
	for _, w := range s.project.Worktrees {
		if w.ID == s.worktreeID {
			return filepath.Base(w.Path)
		}
	}
	return ""
}

// scriptDirectoryMissing reports whether the working directory is absent from
// the reference Worktree. It checks once typing pauses, and
// does not block saving: the directory may exist on another branch.
func (d *desktop) scriptDirectoryMissing(ctx *n.Context, s *scriptEditorState) bool {
	dir, err := c.NormalizeScriptWorkingDirectory(strings.TrimSpace(s.directory))
	if err != nil || dir == "." || s.worktreeID == "" || !d.worktreeReachable(s.worktreeID) {
		return false
	}
	key := s.worktreeID + "\x00" + dir
	if s.directoryCheck.key == key {
		return s.directoryCheck.missing
	}
	if wait := 300*time.Millisecond - ctx.Now().Sub(s.directoryChanged); wait > 0 {
		ctx.After(wait)
		return false
	}
	if s.directoryCheck.pending == key {
		return false
	}
	s.directoryCheck.pending = key
	worktree := s.worktreeID
	go func() {
		request, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		missing, err := d.client.ScriptDirectoryMissing(request, c.ScriptDirectoryInput{WorktreeID: worktree, Directory: dir})
		mygo.RunOnMain(func() {
			if d.scriptEditor != s || s.directoryCheck.pending != key {
				return
			}
			// A failed check says nothing about the directory.
			s.directoryCheck = scriptDirectoryCheck{key: key, missing: missing && err == nil}
			if s.directoryCheck.missing {
				d.window.Invalidate()
			}
		})
	}()
	return false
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
	s.failure = i18n.UserMessage{}
	// With several folders, a command runs in the one it was made for.
	if len(localFolders(s.project)) > 1 {
		if _, w := d.worktreeByID(s.worktreeID); w != nil && w.BindingID != nil {
			for i := range items {
				items[i].BindingID = *w.BindingID
			}
		}
	}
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
				s.failure = d.tr.ExplainError(err, "userErrors.scripts")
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
		worktrees := d.scriptWorktreeOptions(s)
		n.Column(ctx).FillWidth().Shrink(0).Gap(16).Children(func() {
			t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, description) })
			// One Worktree serves both modes, so it sits beside the mode
			// switch rather than inside either form.
			if s.editing == nil || len(worktrees) > 0 {
				n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
					// Editing changes one saved command, so there is nothing to discover.
					if s.editing == nil {
						t.SegmentedChoice(ctx, &s.mode, tr.ScriptsAdd(), s.busy, tr.ScriptsDiscover(), tr.ScriptsManual()).AlignSelf(n.Center)
						n.Box(ctx).Grow(1)
					}
					if len(worktrees) > 0 {
						d.scriptWorktreePicker(ctx, s, worktrees)
					}
				})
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
					before := s.directory
					root := d.scriptWorktreeRoot(s)
					t.InputGroup(ctx, u.InputGroupOptions{Label: tr.ScriptsWorkingDirectory(), Disabled: s.busy}, func(g *u.InputGroupContent) {
						if root != "" {
							g.Addon(u.InlineStart, func() {
								n.Text(ctx, root+" /").MaxWidth(200).SingleLine().FontWeight(400).TextColor(t.Tokens.Color("faint-foreground"))
							}).PaddingStart(12)
						}
						g.Input(&s.directory, u.FieldOptions{Label: tr.ScriptsWorkingDirectory(), Placeholder: ".", Disabled: s.busy}).LabelledBy(label).DescribedBy(description).MaxLength(1024)
					})
					if before != s.directory {
						s.directoryChanged = ctx.Now()
					}
					if d.scriptDirectoryMissing(ctx, s) {
						t.FieldError(ctx, tr.ScriptsDirectoryMissing())
					}
				})
			})
			if s.failure.Text != "" {
				d.failureNotice(ctx, "", s.failure)
			}
			input := c.ScriptCreateInput{ProjectID: s.project.Project.ID, Name: s.name, Command: s.command, WorkingDirectory: strings.TrimSpace(s.directory)}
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
			// A saved or edited command may point at another directory.
			d.loadScriptAvailability(view.worktreeID)
		}
	}
}
