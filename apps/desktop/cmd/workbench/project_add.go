package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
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
	folders                                         projectAddFolders
	// into is the Project that gets the clone as one more folder, if any.
	into *c.Project
	// invalidFirst and invalidParent say what is wrong with the address or name,
	// and with the location. They show under their input until the next submit.
	invalidFirst, invalidParent string
}

func (d *desktop) projectAddBlocked() bool {
	return d.projectAdding
}

func (d *desktop) openProject() {
	if d.projectAddBlocked() || d.palette {
		return
	}
	s := &projectAddState{step: "source", cloneParent: "~", createParent: "~", remote: projectAddSSH{host: "local", parent: "~"}}
	d.projectAdd = s
	d.projectCommands = u.CommandState{}
	d.palette = true
	d.query = ""
	d.failure = i18n.UserMessage{}
	d.loadProjectAddHosts(s)
}

func (d *desktop) projectParent(s *projectAddState) {
	if d.projectAdding || s.picking {
		return
	}
	s.picking = true
	d.failure = i18n.UserMessage{}
	kind := s.step
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Directory: true})
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette {
				return
			}
			s.picking = false
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.project")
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
	s.invalidFirst, s.invalidParent = "", ""
	if cloning {
		if _, err := c.ProjectCloneDirectory(first); err != nil {
			s.invalidFirst = d.tr.ProjectAddErrorGitUrl()
		}
	} else if !c.ValidProjectName(first) {
		s.invalidFirst = d.tr.ProjectAddErrorProjectName()
	}
	if !c.ValidProjectParent(parent) {
		s.invalidParent = d.tr.ProjectAddErrorParentPath()
	}
	if s.invalidFirst != "" || s.invalidParent != "" {
		d.failure = i18n.UserMessage{}
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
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
	if s.into != nil {
		d.runCloseWork(func() {
			defer stop()
			_, err := d.client.CloneProject(context.Background(), c.ProjectCloneInput{OperationID: operationID, RemoteURL: first, ParentPath: parent, ProjectID: s.into.ID})
			d.clonedIntoProject(s.into.Name, err)
		})
		return
	}
	current := d.beginProjectNavigation()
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
				if cloning {
					d.failure = d.tr.ExplainError(err, "userErrors.project")
				} else {
					d.toastError(d.tr.ProjectAddProjectCreationFailed(), err, "userErrors.project")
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
				return !d.projectAdding && !d.confirmation && !d.relinkAsked() && !s.remote.profile.open
			},
		},
	}, func(panel n.Element) {
		if s.remote.host == "local" && d.projectAdding && s.operationID != "" {
			panel.TabStop(false).FocusRing(false).Focus()
		}
		if s.step == "folders" {
			d.projectFoldersForm(ctx, s, panel)
			return
		}
		host := func() { d.projectAddHost(ctx, s) }
		if s.into != nil {
			host = func() {} // Only folders on this computer can be together.
		}
		remote := s.remote.host != "local"
		if s.step != "source" {
			n.Column(ctx).FillWidth().Children(func() { host(); d.projectForm(ctx, s, panel) })
			return
		}
		sources := []struct{ id, title, description, icon string }{
			{"open", tr.ProjectAddFolderTitle(), tr.ProjectAddFolderDescription(), "Folder01Icon"},
			{"clone", tr.ProjectAddCloneFromUrl(), tr.ProjectAddGitDescription(), "FolderGitTwoIcon"},
			{"create", tr.ProjectAddSourceCreateTitle(), tr.ProjectAddSourceCreateDescription(), "Add01Icon"},
		}
		if remote {
			sources[0].title, sources[0].description, sources[0].icon = tr.ProjectAddRemoteOpen(), tr.ProjectAddRemoteOpenDescription(), "FolderOpenIcon"
			sources[1].description = tr.ProjectAddRemoteCloneDescription()
			sources[2].description = tr.ProjectAddRemoteCreateDescription()
		}
		items := []u.CommandItem{}
		for _, item := range sources {
			items = append(items, u.CommandItem{ID: item.id, Group: tr.ProjectAddSources(), Label: item.title, Disabled: d.projectAdding, Content: func() {
				n.Icon(ctx, icons.Get(item.icon, false)).Size(20, 20).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
				n.Column(ctx).MinWidth(0).Children(func() {
					n.Text(ctx, item.title).FontWeight(500)
					n.Text(ctx, item.description).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}})
		}
		host()
		// A list of its own for each host takes focus from the host picker.
		chosen := t.Command(ctx.Key("sources-"+s.remote.host), &d.projectCommands, &d.query, items, u.CommandOptions{Label: tr.ProjectAddSources(), NoInput: true, Disabled: d.projectAddBlocked() || d.confirmation || d.relinkAsked(), Loop: true, MinHeight: 208, FadeEdges: true, AfterList: func() {
			// Between the sources and the footer, so it neither moves the choice
			// that failed nor hangs below the dialog's last row.
			if d.failure.Text != "" {
				n.Box(ctx).FillWidth().Padding(4, 8, 12, 8).Children(func() {
					d.failureNotice(ctx, tr.ErrorTitlesAddFolder(), d.failure)
				})
			}
			d.projectSourceFooter(ctx, s)
		}})
		if chosen != "" && !d.projectAdding && !d.confirmation {
			if chosen == "open" && !remote {
				d.choose()
			} else {
				s.step = chosen
				d.failure = i18n.UserMessage{}
			}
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

// projectForm collects what the chosen source needs, on this computer or on the
// selected SSH host.
func (d *desktop) projectForm(ctx *n.Context, s *projectAddState, panel n.Element) {
	t, tr, r := d.theme, d.tr, &s.remote
	remote := r.host != "local"
	busy := d.projectAdding || s.picking
	var title, description, label, placeholder, action, pending string
	var first, location *string
	switch s.step {
	case "open":
		title, description = tr.ProjectAddRemoteOpen(), tr.ProjectAddRemoteOpenDescription()
		action, pending = tr.ProjectAddRemoteOpen(), tr.ProjectAddOpening()
		location = &r.path
	case "clone":
		title, description = tr.ProjectAddCloneTitle(), tr.ProjectAddCloneDescription()
		label, placeholder = tr.ProjectAddGitTitle(), "https://github.com/owner/repository.git"
		action, pending = tr.ProjectAddClone(), tr.ProjectAddCloning()
		first, location = &s.cloneURL, &s.cloneParent
		if remote {
			first, location = &r.url, &r.parent
		}
	default:
		title, description = tr.ProjectAddCreateTitle(), tr.ProjectAddCreateDescription()
		label, placeholder = tr.ProjectAddName(), "my-project"
		action, pending = tr.ProjectAddCreateProject(), tr.ProjectAddCreating()
		first, location = &s.createName, &s.createParent
		if remote {
			first, location = &r.name, &r.parent
		}
	}
	if r.added != nil { // It is on the host, and only has to be opened here.
		pending = tr.ProjectAddOpening()
	}
	if busy {
		action = pending
	}
	back := d.projectFormHeader(ctx, title, description, busy)
	submitted, editing := false, false
	confirming := r.confirmation != ""
	t.FieldGroup(ctx).Padding(16).Children(func() {
		if r.folders.open {
			editing = d.sshDirectoryPicker(ctx, &r.folders)
			return
		}
		if first != nil {
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				caption := t.FieldLabel(ctx, label, u.LabelOptions{})
				input := t.Input(ctx.Key("project-first-"+s.step), first, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: busy, Invalid: s.invalidFirst != ""}).LabelledBy(caption).AutoFocus()
				if s.invalidFirst != "" {
					input.DescribedBy(t.FieldError(ctx, s.invalidFirst))
				}
				editing = input.Focused()
				submitted = input.Submitted()
			})
		}
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			name, browse := tr.ProjectAddLocation(), tr.ProjectAddChooseParent()
			if first == nil {
				name, browse = tr.ProjectAddRemotePath(), tr.CommonBrowse()
			}
			caption := t.FieldLabel(ctx, name, u.LabelOptions{})
			n.Row(ctx).FillWidth().Gap(8).Children(func() {
				key := "project-parent-" + s.step
				if confirming { // A field of its own, so that cancelling returns focus to the path.
					key += "-confirming"
				}
				input := t.Input(ctx.Key(key), location, u.FieldOptions{Label: name, Placeholder: "/path/to/projects", Disabled: busy || confirming, Invalid: s.invalidParent != ""}).MaxLength(4096).LabelledBy(caption).Grow(1).Width(0)
				if first == nil {
					input.AutoFocus()
				}
				editing = editing || input.Focused()
				submitted = submitted || input.Submitted()
				if t.Button(ctx, u.ButtonOptions{Label: browse, Variant: u.ButtonOutline, Disabled: busy || confirming, InlineStart: true, Children: func() { n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16); n.Text(ctx, tr.CommonBrowse()) }}).Clicked() {
					if remote {
						d.failure = i18n.UserMessage{}
						d.browseSSHDirectory(&r.folders, r.host, *location)
					} else {
						d.projectParent(s)
					}
				}
			})
			if s.invalidParent != "" {
				t.FieldError(ctx, s.invalidParent)
			} else if first != nil {
				t.FieldDescription(ctx, tr.ProjectAddParentDescription())
			}
		})
		if first != nil {
			name := strings.TrimSpace(*first)
			if s.step == "clone" {
				name, _ = c.ProjectCloneDirectory(name)
			}
			separator := string(filepath.Separator)
			if remote {
				separator = "/"
			}
			d.projectDestination(ctx, *location, separator, name)
		}
		if d.failure.Text != "" {
			title := tr.ProjectAddProjectCreationFailed()
			switch s.step {
			case "open":
				title = tr.ErrorTitlesAddFolder()
			case "clone":
				title = tr.ErrorTitlesCloneProject()
			}
			d.failureNotice(ctx, title, d.failure)
		}
		if confirming {
			n.Text(ctx, tr.ProjectAddRemoteFolderConfirmation()).Wrap()
		}
	})
	d.projectFormFooter(ctx, s, func() {
		switch {
		case r.folders.open:
			if t.Button(ctx.Key("select-directory"), u.ButtonOptions{Label: tr.ProjectAddSelectDirectory(), Disabled: !r.folders.selected()}).Clicked() {
				*location = r.folders.path
				r.folders.stop()
				submitted = s.step == "open"
			}
		case confirming:
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
				r.confirmation, d.failure = "", i18n.UserMessage{}
			}
			if t.Button(ctx.Key("open-as-folder"), u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Disabled: busy}).AutoFocus().Clicked() {
				d.submitSSHProject(s, "folder")
			}
		default:
			empty := strings.TrimSpace(*location) == "" || first != nil && strings.TrimSpace(*first) == ""
			if t.Button(ctx.Key("submit"), u.ButtonOptions{Label: action, Disabled: busy || empty}).Clicked() {
				submitted = true
			}
		}
	})
	switch {
	case busy:
	case back || !editing && panel.Shortcut(0, n.KeyBackspace):
		if r.folders.open {
			r.folders.stop()
		} else if s.into != nil {
			d.palette = false
		} else {
			s.step = "source"
			d.query = ""
			r.confirmation = ""
			s.invalidFirst, s.invalidParent = "", ""
		}
		d.failure = i18n.UserMessage{}
	case submitted && remote:
		d.submitSSHProject(s, "detect")
	case submitted:
		d.submitProject(s)
	}
}

// projectFormHeader titles a form, beside the button that leaves it.
func (d *desktop) projectFormHeader(ctx *n.Context, title, description string, busy bool) (back bool) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Padding(12, 16).Gap(4).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
		// The margin puts the arrow itself, not the button around it, on the
		// leading edge of the form.
		back = t.Button(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: busy, Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16) }}).Margin(0, 0, 0, -11).Clicked()
		n.Column(ctx).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, title).FontWeight(500)
			n.Text(ctx, description).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
		})
	})
	return back
}

// projectDestination shows the folder that parent and name lead to, once both
// are known.
func (d *desktop) projectDestination(ctx *n.Context, parent, separator, name string) {
	parent, t := strings.TrimSpace(parent), d.theme
	if parent == "" || name == "" {
		return
	}
	n.Text(ctx, strings.TrimRight(parent, `/\`)+separator+name).FillWidth().MinWidth(0).Ellipsis("…").Padding(8, 12).Radius(u.RadiusLG).BorderWidth(1).BorderColor(t.Tokens.Color("border")).Background(t.Tokens.Color("well")).Font(t.CodeFont).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground"))
}

func (d *desktop) projectFooter(ctx *n.Context) n.Element {
	t := d.theme
	return n.Row(ctx).AlignSelf(n.Stretch).Padding(0, 16).Gap(16).AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("border"))
}

// projectSourceFooter names the keys that choose a source, or the wait for the
// folder that was chosen.
func (d *desktop) projectSourceFooter(ctx *n.Context, s *projectAddState) {
	t, tr := d.theme, d.tr
	// The margins undo the inset of the command list it closes.
	d.projectFooter(ctx).MinHeight(44).Margin(0, -4, -4, -4).Children(func() {
		if d.projectAdding && s.operationID != "" {
			n.Text(ctx, tr.ProjectAddProjectPending(tr.ProjectAddActionOpening()))
			n.Box(ctx).Grow(1)
			n.Text(ctx, tr.CommonPleaseWait())
			return
		}
		enter := tr.ProjectAddActionSelect()
		if s.picking {
			enter = tr.ProjectAddActionChoosing()
		}
		u.KbdGroup(ctx, func() { t.Kbd(ctx, "↑", false); t.Kbd(ctx, "↓", false); n.Text(ctx, tr.ProjectAddNavigate()) })
		u.KbdGroup(ctx, func() { t.Kbd(ctx, "Enter", false); n.Text(ctx, enter) })
		n.Box(ctx).Grow(1)
		u.KbdGroup(ctx, func() { t.Kbd(ctx, "Esc", false); n.Text(ctx, tr.ProjectAddCloseHint()) })
	})
}

// projectFormFooter holds the actions of a form, beside the progress of a clone.
func (d *desktop) projectFormFooter(ctx *n.Context, s *projectAddState, actions func()) {
	t, tr := d.theme, d.tr
	d.projectFooter(ctx).Padding(12, 16).Children(func() {
		n.Column(ctx).Grow(1).Width(0).Gap(6).Children(func() {
			switch {
			case !d.projectAdding:
				u.KbdGroup(ctx, func() { t.Kbd(ctx, "Esc", false); n.Text(ctx, tr.ProjectAddCloseHint()) })
			case s.step == "clone" && s.operationID != "" && s.remote.added == nil:
				phase, percent := tr.ClonePhaseLabel(s.phase), fmt.Sprintf("%d%%", s.percent)
				n.Row(ctx).FillWidth().Justify(n.SpaceBetween).Children(func() {
					n.Text(ctx, phase)
					n.Text(ctx, percent).FontFeatures("tnum")
				})
				value := float64(s.percent)
				t.Progress(ctx, &value, phase+" "+percent)
			}
		})
		n.Row(ctx).Shrink(0).Gap(8).Children(actions)
	})
}
