package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// One state belongs to one palette opening. Delayed picker/default/progress
// callbacks may never mutate a later opening or activate an unrelated Project.
type projectAddState struct {
	step                                            string
	cloneURL, cloneParent, createName, createParent string
	picking                                         bool
	operationID, phase                              string
	percent                                         int
	remote                                          projectAddSSH
}

func (d *desktop) projectAddBlocked() bool {
	return d.projectAdding
}

func (d *desktop) openProject() {
	if d.projectAddBlocked() || d.palette {
		return
	}
	s := &projectAddState{step: "source", remote: projectAddSSH{host: "local", parent: "~/hearth"}}
	d.projectAdd = s
	d.projectCommands = u.CommandState{}
	d.palette = true
	d.query = ""
	d.failure = ""
	d.loadProjectAddHosts(s)
	go func() {
		parent, err := d.client.DefaultProjectParentDirectory(context.Background())
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette || err != nil {
				return
			}
			if s.cloneParent == "" {
				s.cloneParent = parent
			}
			if s.createParent == "" {
				s.createParent = parent
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) projectParent(s *projectAddState) {
	if d.projectAdding || s.picking {
		return
	}
	s.picking = true
	d.failure = ""
	kind := s.step
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Directory: true})
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette {
				return
			}
			s.picking = false
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.project")
			} else if len(paths) > 0 {
				if kind == "clone" {
					s.cloneParent = paths[0]
				} else {
					s.createParent = paths[0]
				}
			}
			d.window.Invalidate()
		})
	}()
}

// A project submission owns a selection intent before its asynchronous work
// starts. Earlier Worktree reads must not commit over the new project.
func (d *desktop) beginProjectNavigation() func() bool {
	d.clearDeferredWorktreeNavigation()
	return d.beginWorktreeNavigation()
}

func (d *desktop) projectNavigationResult(ctx context.Context, current func() bool, data *app.ActivatedProjects) *app.ActivatedProjects {
	if data == nil && current() {
		data, _ = d.owner.Load(ctx)
	}
	return data
}

func (d *desktop) finishProjectNavigation(current func() bool, data *app.ActivatedProjects, project *c.ProjectWithWorktrees) {
	if project != nil && d.data != nil {
		i := slices.IndexFunc(d.data.Projects, func(item c.ProjectWithWorktrees) bool { return item.Project.ID == project.Project.ID })
		if i < 0 {
			d.data.Projects = append(d.data.Projects, *project)
		} else if current() {
			d.data.Projects[i] = *project
		}
		if d.collapsed[sidebarProjectsGroup] {
			d.toggleSidebarDisclosure(sidebarProjectsGroup)
		}
	}
	if current() {
		d.sidebarNavigating = false
		d.applyNavigation(data)
	}
}

func (d *desktop) submitProject(s *projectAddState) {
	if d.projectAddBlocked() || s.picking || d.projectAdd != s || !d.palette {
		return
	}
	cloning := s.step == "clone"
	first, parent := strings.TrimSpace(s.createName), strings.TrimSpace(s.createParent)
	if cloning {
		first, parent = strings.TrimSpace(s.cloneURL), strings.TrimSpace(s.cloneParent)
	}
	if cloning {
		if _, err := c.ProjectCloneDirectory(first); err != nil {
			d.failure = d.tr.ProjectAddErrorGitUrl()
			return
		}
	} else if !c.ValidProjectName(first) {
		d.failure = d.tr.ProjectAddErrorProjectName()
		return
	}
	if !c.ValidProjectParent(parent) {
		d.failure = d.tr.ProjectAddErrorParentPath()
		return
	}
	d.projectAdding = true
	d.failure = ""
	current := d.beginProjectNavigation()
	operationID := uuid.NewString()
	s.operationID = operationID
	s.phase = "preparing"
	s.percent = 0
	stop := func() {}
	if cloning {
		stop = d.client.Subscribe(func(e c.RuntimeEventEnvelope) {
			progress := e.Event.CloneProgress
			if progress == nil || progress.OperationID != operationID || progress.Host != nil && progress.Host.Kind != "local" {
				return
			}
			update := *progress
			mygo.RunOnMain(func() {
				if d.projectAdd == s && d.palette && s.operationID == update.OperationID {
					s.phase, s.percent = update.Phase, update.Percent
					d.window.Invalidate()
				}
			})
		})
	}
	d.runCloseWork(func() {
		defer stop()
		ctx := context.Background()
		var project *c.ProjectWithWorktrees
		var data *app.ActivatedProjects
		var err error
		if cloning {
			project, err = d.client.CloneProject(context.Background(), c.ProjectCloneInput{OperationID: operationID, RemoteURL: first, ParentPath: parent})
		} else {
			project, err = d.client.CreateProject(context.Background(), c.ProjectCreateInput{Name: first, ParentPath: parent})
		}
		if err == nil {
			data, err = d.owner.ActivateProjectWhileCurrent(ctx, project.Project.ID, current)
		}
		data = d.projectNavigationResult(ctx, current, data)
		mygo.RunOnMain(func() {
			d.finishProjectNavigation(current, data, project)
			if d.projectAdd != s {
				return
			}
			d.projectAdding = false
			s.operationID = ""
			if err != nil {
				message := d.tr.UserError(err, "userErrors.project")
				if cloning {
					d.failure = message
				} else {
					d.toasts.Show(u.ToastError, d.tr.ProjectAddProjectCreationFailed(), u.ToastOptions{Description: message})
					d.palette = false
				}
			} else {
				d.palette = false
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) projectPalette(ctx *n.Context) {
	t, tr := d.theme, d.tr
	s := d.projectAdd
	if s == nil {
		return
	}
	t.CommandDialog(ctx, &d.paletteState, &d.palette, u.CommandDialogOptions{
		Centered: true,
		DialogOptions: u.DialogOptions{
			Title:           tr.NavigationAddProject(),
			Width:           576,
			HideCloseButton: true,
			AllowDismiss: func(u.DialogDismissReason) bool {
				return !d.projectAdding && !d.confirmation && !s.remote.profile.open
			},
		},
	}, func(panel n.Element) {
		if s.remote.host == "local" && d.projectAdding && s.operationID != "" {
			panel.TabStop(false).FocusRing(false).Focus()
		}
		host := func() { d.projectAddHost(ctx, s) }
		if s.remote.host != "local" {
			host()
			d.projectAddSSHForm(ctx, s)
			return
		}
		if s.step != "source" {
			n.Column(ctx).FillWidth().Padding(4).Children(func() { host(); d.projectForm(ctx, s, panel) })
			return
		}
		items := []u.CommandItem{}
		for _, item := range []struct{ title, description, icon, keywords string }{
			{tr.ProjectAddFolderTitle(), tr.ProjectAddFolderDescription(), "Folder01Icon", "local folder browse disk project"},
			{tr.ProjectAddCloneFromUrl(), tr.ProjectAddGitDescription(), "FolderGitTwoIcon", "git url clone remote repository"},
			{tr.ProjectAddSourceCreateTitle(), tr.ProjectAddSourceCreateDescription(), "Add01Icon", "create new project git repository"},
		} {
			items = append(items, u.CommandItem{ID: item.icon, Value: item.title + " " + item.description, Keywords: strings.Fields(item.keywords), Group: tr.ProjectAddSources(), Label: item.title, Disabled: d.projectAdding, Content: func() {
				n.Icon(ctx, icons.Get(item.icon, false)).Size(20, 20).TextColor(t.Tokens.Color("icon"))
				n.Column(ctx).MinWidth(0).Children(func() {
					n.Text(ctx, item.title).FontWeight(500)
					n.Text(ctx, item.description).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}})
		}
		host()
		chosen := t.Command(ctx, &d.projectCommands, &d.query, items, u.CommandOptions{Label: tr.ProjectAddSources(), NoInput: true, Disabled: d.projectAddBlocked() || d.confirmation, Loop: true, MinHeight: 208, FadeEdges: true, AfterList: func() { d.projectFooter(ctx, s, true) }})
		if !d.projectAdding && !d.confirmation {
			switch chosen {
			case "Folder01Icon":
				d.choose()
			case "FolderGitTwoIcon":
				s.step = "clone"
				d.failure = ""
			case "Add01Icon":
				s.step = "create"
				d.failure = ""
			}
		}
		if d.failure != "" {
			t.FieldError(ctx, d.failure).Padding(8, 16)
		}
	})
	d.sshProfileDialog(ctx.Key("project-host-profile"), &s.remote.profile, func(saved c.SSHTarget) {
		if !d.palette || d.projectAdd != s {
			return
		}
		s.remote.targets = append([]c.SSHTarget{saved}, s.remote.targets...)
		d.selectProjectAddHost(s, saved.ID)
		d.loadProjectAddHosts(s)
	})
}

func (d *desktop) projectForm(ctx *n.Context, s *projectAddState, panel n.Element) {
	t, tr := d.theme, d.tr
	cloning := s.step == "clone"
	busy := d.projectAdding || s.picking
	title, description, label, placeholder := tr.ProjectAddCreateTitle(), tr.ProjectAddCreateDescription(), tr.ProjectAddName(), "my-project"
	first, parent := &s.createName, &s.createParent
	action := tr.ProjectAddCreateProject()
	if cloning {
		title, description, label, placeholder = tr.ProjectAddCloneTitle(), tr.ProjectAddCloneDescription(), tr.ProjectAddGitTitle(), "https://github.com/owner/repository.git"
		first, parent = &s.cloneURL, &s.cloneParent
		action = tr.ProjectAddClone()
	}
	if busy {
		if cloning {
			action = tr.ProjectAddCloning()
		} else {
			action = tr.ProjectAddCreating()
		}
	}
	back := false
	n.Row(ctx).FillWidth().Padding(12, 16).Gap(12).AlignItems(n.Start).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
		back = t.Button(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonGhost, Size: "icon", Disabled: busy, Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16) }}).Clicked()
		n.Column(ctx).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, title).FontWeight(500)
			n.Text(ctx, description).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
		})
	})
	submitted, editing := false, false
	t.FieldGroup(ctx).MinHeight(208).Padding(16).Children(func() {
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			caption := t.FieldLabel(ctx, label, u.LabelOptions{})
			input := t.Input(ctx.Key("project-first-"+s.step), first, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: busy}).LabelledBy(caption).AutoFocus()
			editing = input.Focused()
			submitted = input.Submitted()
		})
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			caption := t.FieldLabel(ctx, tr.ProjectAddLocation(), u.LabelOptions{})
			n.Row(ctx).FillWidth().Gap(8).Children(func() {
				input := t.Input(ctx.Key("project-parent-"+s.step), parent, u.FieldOptions{Label: tr.ProjectAddLocation(), Placeholder: "/path/to/projects", Disabled: busy}).LabelledBy(caption).Grow(1).Width(0)
				editing = editing || input.Focused()
				submitted = submitted || input.Submitted()
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddChooseParent(), Variant: u.ButtonOutline, Disabled: busy, InlineStart: true, Children: func() { n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16); n.Text(ctx, tr.CommonBrowse()) }}).Clicked() {
					d.projectParent(s)
				}
			})
			t.FieldDescription(ctx, tr.ProjectAddParentDescription())
		})
		name := strings.TrimSpace(*first)
		if cloning {
			name, _ = c.ProjectCloneDirectory(name)
		}
		if name != "" && strings.TrimSpace(*parent) != "" {
			preview := strings.TrimRight(strings.TrimSpace(*parent), `/\`) + string(filepath.Separator) + name
			n.Text(ctx, preview).FillWidth().MinWidth(0).Ellipsis("…").Padding(8, 12).Radius(u.RadiusLG).BorderWidth(1).BorderColor(t.Tokens.Color("border")).Background(t.Tokens.Color("well")).Font(t.CodeFont).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
		}
		if d.failure != "" {
			t.FieldError(ctx, d.failure)
		}
		if t.Button(ctx, u.ButtonOptions{Label: action, Disabled: busy || strings.TrimSpace(*first) == "" || strings.TrimSpace(*parent) == ""}).FillWidth().Margin(0).Clicked() {
			submitted = true
		}
	})
	d.projectFooter(ctx, s, false)
	if !busy && (back || !editing && panel.Shortcut(0, n.KeyBackspace)) {
		s.step = "source"
		d.query = ""
		d.failure = ""
	} else if !busy && submitted {
		d.submitProject(s)
	}
}

func (d *desktop) projectFooter(ctx *n.Context, s *projectAddState, source bool) {
	t, tr := d.theme, d.tr
	row := n.Row(ctx).AlignSelf(n.Stretch).MinHeight(44).Padding(0, 16).Gap(16).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).AlignItems(n.Center).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("border"))
	row.Margin(0, -4, -4, -4)
	row.Children(func() {
		if d.projectAdding && s.operationID != "" {
			if s.step == "clone" {
				row.MinHeight(56)
				n.Column(ctx).FillWidth().Gap(8).Padding(8, 0).Children(func() {
					n.Row(ctx).FillWidth().Children(func() {
						n.Text(ctx, tr.ClonePhaseLabel(s.phase))
						n.Box(ctx).Grow(1)
						n.Text(ctx, fmt.Sprintf("%d%%", s.percent))
					})
					value := float64(s.percent)
					t.Progress(ctx, &value, fmt.Sprintf("%s %d%%", tr.ClonePhaseLabel(s.phase), s.percent))
				})
			} else {
				n.Text(ctx, tr.ProjectAddProjectPending(tr.ProjectAddActionCreating()))
				n.Box(ctx).Grow(1)
				n.Text(ctx, tr.CommonPleaseWait())
			}
			return
		}
		if source {
			u.KbdGroup(ctx, func() { t.Kbd(ctx, "↑", false); t.Kbd(ctx, "↓", false); n.Text(ctx, tr.ProjectAddNavigate()) })
		}
		action := tr.ProjectAddActionSelect()
		if !source {
			if s.step == "clone" {
				action = tr.ProjectAddActionClone()
			} else {
				action = tr.ProjectAddActionCreate()
			}
		}
		if s.picking {
			action = tr.ProjectAddActionChoosing()
		}
		u.KbdGroup(ctx, func() { t.Kbd(ctx, "Enter", false); n.Text(ctx, action) })
		if !source {
			u.KbdGroup(ctx, func() { t.Kbd(ctx, "Backspace", false); n.Text(ctx, tr.CommonBack()) })
		}
		n.Box(ctx).Grow(1)
		u.KbdGroup(ctx, func() { t.Kbd(ctx, "Esc", false); n.Text(ctx, tr.ProjectAddCloseHint()) })
	})
}
