package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtimeclient"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// The ways to add a folder to a Project, which are also the IDs of their menu entries.
const (
	sourceLocal  = "local"
	sourceClone  = "clone"
	sourceCreate = "create"
	sourceRemote = "remote"
)

// localHost stands for this computer in a choice of hosts.
const localHost = "local"

// projectSource is one folder that a Project gets.
type projectSource struct {
	kind string
	// host is the SSH host that has the folder, or empty for this computer.
	host, hostLabel string
	// path is where the folder is, or will be once it is cloned or created.
	path, vcs string
	// initialize makes a plain folder a repository.
	initialize bool
	// receipt names the request that adds the folder on its host, so that asking again
	// after a lost answer does not do it twice.
	receipt string

	// url and parent are what is cloned and where to. operation names the clone.
	url, parent, operation string
	cloning                bool
	phase                  string
	percent                int
	failure                i18n.UserMessage
	discarded              bool
}

// name is the last part of the path. A host's path has slashes on every computer.
func (s *projectSource) name() string {
	if s.host != "" {
		path := strings.TrimRight(s.path, "/")
		return path[strings.LastIndex(path, "/")+1:]
	}
	return filepath.Base(s.path)
}

// place tells where the folder is.
func (s *projectSource) place(tr i18n.Translator) string {
	path := s.path
	if s.host == "" {
		path = homeRelativePath(path)
	}
	switch {
	case s.kind == sourceCreate:
		path = tr.ProjectSourcesNewAt(path)
	case s.initialize:
		path += " · " + tr.ProjectSourcesInitialize()
	case s.vcs == "none":
		path += " · " + tr.ProjectFoldersNotGit()
	}
	if s.host != "" {
		path = s.hostLabel + " · " + path
	}
	return path
}

// unfinished tells that the repository is not there, as its clone runs or failed.
func (s *projectSource) unfinished() bool {
	return s.cloning || s.failure.Text != ""
}

// joinHostPath is the folder that parent and name lead to.
func joinHostPath(host, parent, name string) string {
	separator := string(filepath.Separator)
	if host != "" {
		separator = "/"
	}
	return strings.TrimRight(parent, `/\`) + separator + name
}

// cloneSource clones the repository of a source, again after a failure. done runs once it
// ends either way.
func (d *desktop) cloneSource(source *projectSource, done func()) {
	previous := source.operation
	operation := uuid.NewString()
	source.operation, source.cloning, source.failure = operation, true, i18n.UserMessage{}
	source.phase, source.percent = "preparing", 0
	stop := d.client.Subscribe(func(e c.RuntimeEventEnvelope) {
		progress := e.Event.CloneProgress
		if progress == nil || progress.OperationID != operation {
			return
		}
		update := *progress
		mygo.RunOnMain(func() {
			if source.operation == operation && source.cloning {
				source.phase, source.percent = update.Phase, update.Percent
				d.window.Invalidate()
			}
		})
	})
	input := c.ProjectFolderCloneInput{ConnectionProfileID: source.host, OperationID: operation, RemoteURL: source.url, ParentPath: source.parent}
	release := d.authorizeSource(source)
	// Quitting does not wait for a clone. It ends with the Runtime, which cleans up.
	go func() {
		defer stop()
		ctx := context.Background()
		if previous != "" {
			// The answer about it may have been lost on the way from the host.
			_ = d.client.DiscardProjectFolder(ctx, c.ProjectFolderDiscardInput{ConnectionProfileID: source.host, OperationID: previous})
		}
		folder, err := d.client.CloneProjectFolder(ctx, input)
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			release()
			source.cloning = false
			if source.discarded {
				// It may have begun only after it was taken back.
				d.discardClone(source)
				return
			}
			if err != nil {
				source.failure = d.tr.ExplainError(err, "userErrors.project")
			} else {
				source.path, source.vcs = folder.Path, folder.VCS
			}
			done()
		})
	}()
}

// discardSource gives up a source. A clone stops, and what it made is deleted unless a
// Project has it.
func (d *desktop) discardSource(source *projectSource) {
	if source.operation == "" || source.discarded {
		return
	}
	source.discarded = true
	d.discardClone(source)
}

func (d *desktop) discardClone(source *projectSource) {
	release := d.authorizeSource(source)
	d.runCloseWork(func() {
		err := d.client.DiscardProjectFolder(context.Background(), c.ProjectFolderDiscardInput{ConnectionProfileID: source.host, OperationID: source.operation})
		mygo.RunOnMain(func() {
			release()
			if err != nil {
				d.toastError(d.tr.ErrorTitlesDiscardClone(source.name()), err, "userErrors.project")
				d.window.Invalidate()
			}
		})
	})
}

// authorizeSource lets the host of a source ask the person to sign in, until released.
func (d *desktop) authorizeSource(source *projectSource) (release func()) {
	if source.host == "" {
		return func() {}
	}
	return d.authorizeSSH([]string{source.host})
}

// projectSourceActions are the menu entries for the ways to add a folder.
func (d *desktop) projectSourceActions() []u.ContextMenuAction {
	return []u.ContextMenuAction{
		{ID: sourceLocal, Label: d.tr.ProjectSourcesLocal(), Icon: "Folder01Icon"},
		{ID: sourceClone, Label: d.tr.ProjectAddCloneFromUrl(), Icon: "FolderGitTwoIcon"},
		{ID: sourceCreate, Label: d.tr.ProjectSourcesCreate(), Icon: "FolderAddIcon"},
		{},
		{ID: sourceRemote, Label: d.tr.ProjectSourcesRemote(), Icon: "FolderCloudIcon"},
	}
}

// addSource begins to add a folder in one of the ways, to project or, without it, to the
// new one being put together. Any other kind does nothing.
func (d *desktop) addSource(kind string, project *c.ProjectWithWorktrees) {
	switch kind {
	case sourceLocal:
		d.pickFolders(func(paths []string) {
			if project == nil {
				d.offerFolders(paths)
				return
			}
			var sources []*projectSource
			for _, path := range paths {
				sources = append(sources, &projectSource{kind: sourceLocal, path: path})
			}
			d.submitSources(&projectSubmission{project: project, name: project.Project.Name, sources: sources})
		})
	case sourceClone, sourceCreate, sourceRemote:
		if d.projectAddBlocked() {
			return
		}
		d.openSourceForm(kind, project)
	}
}

// projectSourceForm is the dialog that describes a repository to clone, a folder to create
// or one on an SSH host.
type projectSourceForm struct {
	open, busy bool
	dialog     u.DialogState
	kind       string
	// project gets the folder. Without it, the new one being put together does.
	project *c.ProjectWithWorktrees
	// value is the address or the name. path is the folder it goes in, or the one on the host.
	value, host, path         string
	targets                   []c.SSHTarget
	invalidValue, invalidPath string
	failure                   i18n.UserMessage
	folders                   sshFolderBrowser
	profile                   sshProfileForm
	// source is the clone for project, from its start until project has it.
	source *projectSource
}

func (d *desktop) openSourceForm(kind string, project *c.ProjectWithWorktrees) {
	s := &projectSourceForm{open: true, kind: kind, project: project}
	if kind != sourceRemote {
		s.host, s.path = localHost, "~"
		// Beside the folders there are.
		if project != nil {
			if folders := localFolders(*project); len(folders) > 0 {
				s.path = homeRelativePath(filepath.Dir(folders[0].RootPath))
			}
		} else if list := d.newProject(); list != nil {
			for _, source := range list.sources {
				if source.host == "" {
					s.path = homeRelativePath(filepath.Dir(source.path))
				}
			}
		}
	}
	d.projectSource = s
	d.loadSourceHosts(s)
}

func (d *desktop) loadSourceHosts(s *projectSourceForm) {
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.projectSource != s || !s.open {
				return
			}
			defer d.window.Invalidate()
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.ssh")
				return
			}
			s.targets = targets
			d.setSSHTargets(targets)
			if s.host != "" {
				return
			}
			if free := slices.IndexFunc(targets, func(target c.SSHTarget) bool { return !d.sourceHostTaken(s, target.ID) }); free >= 0 {
				s.host = targets[free].ID
			} else if len(targets) == 0 {
				// The first host has to be described before anything else.
				s.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
			}
		})
	}()
}

// sourceHostTaken tells whether the Project has a folder on an SSH host, which is the only
// one it can have there.
func (d *desktop) sourceHostTaken(s *projectSourceForm, host string) bool {
	if s.project != nil {
		return projectHostBinding(*s.project, host) != nil
	}
	list := d.newProject()
	return list != nil && slices.ContainsFunc(list.sources, func(source *projectSource) bool { return source.host == host })
}

// projectHostBinding is where a Project is on an SSH host, or nil.
func projectHostBinding(project c.ProjectWithWorktrees, host string) *c.ProjectHostBinding {
	if project.HostBindings == nil {
		return nil
	}
	for i := range *project.HostBindings {
		if binding := &(*project.HostBindings)[i]; binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == host {
			return binding
		}
	}
	return nil
}

// sourceHostSelect chooses the computer, or describes a new SSH host.
func (d *desktop) sourceHostSelect(ctx *n.Context, s *projectSourceForm, options u.SelectChoiceOptions) n.Element {
	const addHost = "add-host"
	tr := d.tr
	var choices []u.SelectOption
	if s.kind != sourceRemote {
		choices = append(choices, u.SelectOption{Value: localHost, Label: tr.SshLocal(), Icon: "ComputerIcon"})
	}
	for _, target := range s.targets {
		choices = append(choices, u.SelectOption{Value: target.ID, Label: target.Label, Icon: "ServerStack01Icon", Disabled: d.sourceHostTaken(s, target.ID)})
	}
	if s.kind == sourceRemote {
		choices = append(choices, u.SelectOption{Value: addHost, Label: tr.SshAdd(), Icon: "Add01Icon", SeparatorBefore: len(choices) > 0})
	}
	before := s.host
	options.Label, options.Disabled = tr.ProjectAddHost(), s.busy || s.source != nil
	field := d.theme.SelectChoiceWithOptions(ctx, &s.host, choices, options)
	if s.host == addHost {
		s.host = before
		s.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
		d.window.Invalidate()
	} else if s.host != before {
		// Folders of one computer mean nothing on another.
		s.path, s.invalidPath, s.failure = "~", "", i18n.UserMessage{}
		if s.kind == sourceRemote {
			s.path = ""
		}
		d.window.Invalidate()
	}
	return field
}

func (d *desktop) projectSourceDialog(ctx *n.Context) {
	s := d.projectSource
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	title, valueLabel, placeholder := tr.ProjectSourcesRemote(), "", ""
	switch s.kind {
	case sourceClone:
		title, valueLabel, placeholder = tr.ProjectAddCloneFromUrl(), tr.SshRemoteUrl(), "https://github.com/owner/repository.git"
	case sourceCreate:
		title, valueLabel, placeholder = tr.ProjectSourcesCreate(), tr.ProjectAddName(), "my-project"
	}
	options := u.DialogOptions{Title: title, Width: 480, HideCloseButton: true, AllowDismiss: func(reason u.DialogDismissReason) bool {
		if reason == u.DialogEscape && s.folders.open {
			s.folders.stop()
			return false
		}
		return !s.busy && !s.profile.open
	}}
	t.DialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title) })
		if s.folders.open {
			d.sshDirectoryPicker(ctx, &s.folders)
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonOutline}).Clicked() {
					s.folders.stop()
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddSelectDirectory(), Disabled: !s.folders.selected()}).Clicked() {
					s.path = s.folders.path
					s.folders.stop()
				}
			})
			return
		}
		// What is being cloned or added can't change any more.
		locked := s.busy || s.source != nil
		submitted := false
		t.FieldGroup(ctx).Children(func() {
			if s.kind == sourceRemote {
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					label := t.FieldLabel(ctx, tr.ProjectAddHost(), u.LabelOptions{})
					d.sourceHostSelect(ctx, s, u.SelectChoiceOptions{Placeholder: tr.SshEmpty(), MatchTriggerWidth: true}).LabelledBy(label)
				})
			} else {
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					label := t.FieldLabel(ctx, valueLabel, u.LabelOptions{})
					input := t.Input(ctx.Key("value"), &s.value, u.FieldOptions{Label: valueLabel, Placeholder: placeholder, Disabled: locked, Invalid: s.invalidValue != ""}).LabelledBy(label).AutoFocus()
					if s.invalidValue != "" {
						input.DescribedBy(t.FieldError(ctx, s.invalidValue))
					}
					submitted = input.Submitted()
				})
			}
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				name := tr.ProjectSourcesSaveTo()
				if s.kind == sourceRemote {
					name = tr.ProjectSourcesDirectory()
				}
				label := t.FieldLabel(ctx, name, u.LabelOptions{})
				n.Row(ctx).FillWidth().Gap(8).Children(func() {
					if s.kind != sourceRemote && len(s.targets) > 0 {
						n.Box(ctx).Shrink(0).MaxWidth(150).Children(func() { d.sourceHostSelect(ctx, s, u.SelectChoiceOptions{Inline: true}) })
					}
					input := t.Input(ctx.Key("path"), &s.path, u.FieldOptions{Label: name, Placeholder: "/path/to/projects", Disabled: locked, Invalid: s.invalidPath != ""}).MaxLength(4096).LabelledBy(label).Grow(1).Width(0)
					submitted = submitted || input.Submitted()
					if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBrowse(), Variant: u.ButtonOutline, Disabled: locked || d.projectAdding || s.host == ""}).Clicked() {
						s.failure = i18n.UserMessage{}
						if s.host == localHost {
							d.browseSourceParent(s)
						} else {
							d.browseSSHDirectory(&s.folders, s.host, s.path)
						}
					}
				})
				if s.invalidPath != "" {
					t.FieldError(ctx, s.invalidPath)
				}
			})
			if s.source != nil && s.source.cloning {
				d.cloneProgress(ctx, s.source)
			}
		})
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		t.DialogFooter(ctx).Children(func() {
			t.DialogClose(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.busy})
			missing := s.host == "" || strings.TrimSpace(s.path) == "" || s.kind != sourceRemote && strings.TrimSpace(s.value) == ""
			cloning := s.source != nil && s.source.cloning
			ready := !missing && !s.busy && !cloning && !d.projectAdding && !d.runtimeRecovering
			button := t.Button(ctx.Key("submit"), u.ButtonOptions{Label: tr.CommonAdd(), Disabled: !ready, Children: func() {
				if s.busy || cloning {
					t.Spinner(ctx, "").AccessHidden(true)
				}
				n.Text(ctx, tr.CommonAdd())
			}})
			if (button.Clicked() || submitted) && ready {
				d.submitSourceForm(s)
			}
		})
	})
	d.sshProfileDialog(ctx.Key("source-host-profile"), &s.profile, func(saved c.SSHTarget) {
		if d.projectSource == s && s.open {
			s.targets, s.host = append([]c.SSHTarget{saved}, s.targets...), saved.ID
			d.loadSourceHosts(s)
		}
	})
	if !s.open && s.source != nil {
		d.discardSource(s.source)
		s.source = nil
	}
}

// browseSourceParent asks for the folder on this computer that gets the new one.
func (d *desktop) browseSourceParent(s *projectSourceForm) {
	s.busy = true
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectFoldersChoose(), Directory: true})
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.project")
			} else if len(paths) > 0 {
				s.path, s.invalidPath = homeRelativePath(paths[0]), ""
			}
			d.window.Invalidate()
		})
	})
}

// submitSourceForm hands what the form describes to the new Project, or adds it to the one
// there is.
func (d *desktop) submitSourceForm(s *projectSourceForm) {
	tr, value, path := d.tr, trimSSHForm(s.value), trimSSHForm(s.path)
	s.invalidValue, s.invalidPath, s.failure = "", "", i18n.UserMessage{}
	if s.source != nil { // It is there, and only has to be added once more.
		d.submitFormSource(s, s.source)
		return
	}
	source := &projectSource{kind: s.kind, vcs: "git"}
	if s.host != localHost {
		source.host = s.host
		for _, target := range s.targets {
			if target.ID == s.host {
				source.hostLabel = target.Label
			}
		}
	}
	name := value
	switch s.kind {
	case sourceClone:
		directory, err := c.ProjectCloneDirectory(value)
		if err != nil {
			s.invalidValue = tr.ProjectAddErrorGitUrl()
		}
		name, source.url, source.parent = directory, value, path
	case sourceCreate:
		if !c.ValidProjectName(value) {
			s.invalidValue = tr.ProjectAddErrorProjectName()
		}
	}
	if !c.ValidProjectParent(path) {
		s.invalidPath = tr.ProjectAddErrorParentPath()
	}
	if s.invalidValue != "" || s.invalidPath != "" {
		return
	}
	if s.kind != sourceRemote {
		source.path = joinHostPath(source.host, path, name)
		d.addDescribedSource(s, source)
		return
	}
	s.busy = true
	release := d.authorizeSource(source)
	go func() {
		found, err := d.client.ResolveHostFolder(context.Background(), source.host, path)
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			release()
			s.busy = false
			if d.projectSource != s || !s.open {
				return
			}
			if err != nil {
				s.failure = tr.ExplainError(err, "userErrors.ssh")
				return
			}
			source.path, source.vcs = found.Path, found.VCS
			d.addDescribedSource(s, source)
		})
	}()
}

// addDescribedSource puts source in the list of the new Project, where a clone shows its
// progress, or adds it to the Project of the form, which stays open meanwhile.
func (d *desktop) addDescribedSource(s *projectSourceForm, source *projectSource) {
	if s.project != nil {
		if source.kind != sourceClone {
			d.submitFormSource(s, source)
			return
		}
		s.source = source
		d.cloneSource(source, func() {
			if source.failure.Text != "" {
				// The address may be wrong, so it can be changed again.
				s.failure, s.source = source.failure, nil
				d.discardSource(source)
				return
			}
			d.submitFormSource(s, source)
		})
		return
	}
	s.open = false
	d.openProject()
	list := d.newProject()
	if list == nil {
		return
	}
	list.sources, list.inside = append(list.sources, source), ""
	list.suggest()
	if source.kind == sourceClone {
		d.cloneSource(source, list.suggest)
	}
}

func (d *desktop) submitFormSource(s *projectSourceForm, source *projectSource) {
	d.submitSources(&projectSubmission{project: s.project, name: s.project.Project.Name, sources: []*projectSource{source}})
}

// projectSubmission is one request to give folders to a Project. It goes on after the
// person agreed to merge others into it.
type projectSubmission struct {
	// project gets the folders. Without it they become a new one.
	project *c.ProjectWithWorktrees
	name    string
	icon    c.ProjectIconPreference
	sources []*projectSource
	merge   []string
}

// projectSubmissionResult is how far a submission got.
type projectSubmissionResult struct {
	project *c.ProjectWithWorktrees
	// ask are the Projects that would be merged. Nothing changed yet.
	ask []c.ProjectReference
	// failed is the source that err is about, if it is about one.
	failed *projectSource
	err    error
}

// submitSources gives folders to a Project, which opens if it is new. It first asks before
// other Projects are merged into it.
func (d *desktop) submitSources(s *projectSubmission) {
	if d.projectAddBlocked() || d.runtimeRecovering {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	if d.projectMerge != nil {
		d.projectMerge.failure = i18n.UserMessage{}
	}
	creating := s.project == nil
	current := func() bool { return false }
	if creating {
		current = d.beginProjectNavigation()
	}
	known := map[string]bool{}
	for _, project := range d.projects() {
		known[project.Project.ID] = true
	}
	var hosts []string
	for _, source := range s.sources {
		if source.host != "" {
			hosts = append(hosts, source.host)
		}
	}
	release := d.authorizeSSH(hosts)
	d.runCloseWork(func() {
		ctx := context.Background()
		result := s.run(ctx, d.client, known)
		var next *projectReading
		var data *app.ActivatedProjects
		var opening error
		if result.project != nil {
			next = d.rereadAfterFolders(ctx)
			if creating {
				data, opening = d.owner.ActivateProjectWhileCurrent(ctx, result.project.Project.ID, current)
			}
		}
		if creating {
			data = d.projectNavigationResult(ctx, current, data)
		}
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			release()
			d.projectAdding = false
			if next != nil {
				d.adoptProjects(next)
			}
			if creating {
				d.finishProjectNavigation(current, data, result.project)
			}
			switch {
			case len(result.ask) > 0:
				d.projectMerge = &projectMergeState{open: true, submission: s, projects: result.ask}
			case result.project == nil:
				d.foldersFailed(result.err)
			default:
				delete(d.projectIcons, result.project.Project.ID)
				d.foldersAdded(s, result)
				if opening != nil {
					d.toastError(d.tr.ErrorTitlesOpenProject(), opening, "userErrors.project")
				}
			}
		})
	})
}

// run adds the folders on this computer at once, then each one on a host. Without a
// Project the first of these begins it. known are the Projects there were before.
func (s *projectSubmission) run(ctx context.Context, client *runtimeclient.Client, known map[string]bool) (result projectSubmissionResult) {
	input := c.ProjectFoldersInput{Merge: s.merge}
	id := ""
	if s.project != nil {
		id = s.project.Project.ID
		input.ProjectID = id
	} else {
		input.Name = s.name
	}
	var remote []*projectSource
	for _, source := range s.sources {
		if source.host != "" {
			remote = append(remote, source)
			continue
		}
		input.Paths = append(input.Paths, source.path)
		if source.kind == sourceCreate {
			input.Create = append(input.Create, source.path)
		}
		if source.initialize {
			input.Initialize = append(input.Initialize, source.path)
		}
	}
	if len(input.Paths) > 0 {
		added, err := client.AddProjectFolders(ctx, input)
		if err != nil {
			result.err = err
			return result
		}
		if added.Project == nil {
			result.ask = added.Merge
			return result
		}
		result.project, id = added.Project, added.Project.Project.ID
	}
	for _, source := range remote {
		if source.receipt == "" {
			source.receipt = uuid.NewString()
		}
		project, err := source.addOnHost(ctx, client, id)
		if err != nil {
			if !app.IsRemoteOperationOutcomeUnknown(err) {
				source.receipt = ""
			}
			result.failed, result.err = source, err
			break
		}
		result.project, id = project, project.Project.ID
	}
	// A Project there was keeps its name and icon.
	if s.project == nil && result.project != nil && !known[id] {
		update := c.ProjectUpdateInput{ProjectID: id, Name: s.name}
		if s.icon.Kind != "automatic" {
			update.IconPreference = &s.icon
		}
		if update.IconPreference != nil || result.project.Project.Name != s.name {
			updated, err := client.UpdateProject(ctx, update)
			if err == nil {
				result.project = updated
			} else if result.err == nil {
				result.err = err
			}
		}
	}
	return result
}

// addOnHost adds a folder of an SSH host to the Project with id, or as a new one without.
func (s *projectSource) addOnHost(ctx context.Context, client *runtimeclient.Client, id string) (*c.ProjectWithWorktrees, error) {
	create := &c.ProjectCreateInput{Name: s.name(), ParentPath: strings.TrimSuffix(s.path, "/"+s.name())}
	if create.ParentPath == "" {
		create.ParentPath = "/"
	}
	if id != "" {
		source := c.ProjectHostSource{Kind: "existing", Path: s.path, Folder: s.vcs == "none"}
		if s.kind == sourceCreate {
			source = c.ProjectHostSource{Kind: "create", Create: create}
		}
		return client.BindProjectHost(ctx, c.ProjectHostBindInput{ProjectID: id, ConnectionProfileID: s.host, OperationID: s.receipt, Source: source})
	}
	kind, mode := "existing", "detect"
	if s.vcs == "none" {
		mode = "folder"
	}
	var details any = c.ProjectAddInput{Path: s.path, Mode: mode}
	if s.kind == sourceCreate {
		kind, details = "create", create
	}
	params, err := json.Marshal(details)
	if err != nil {
		return nil, err
	}
	added, err := client.AddRemoteProject(ctx, c.RemoteProjectAddInput{ConnectionProfileID: s.host, OperationID: s.receipt, Source: c.RemoteProjectAddSource{Kind: kind, Input: params}})
	if err != nil {
		return nil, err
	}
	if added.Project == nil {
		// It was a repository when it was chosen.
		return nil, &c.RuntimeError{Code: "REMOTE_REPOSITORY_REQUIRED", Message: "The folder is no longer a Git repository."}
	}
	return added.Project, nil
}
