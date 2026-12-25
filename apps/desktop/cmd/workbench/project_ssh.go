package main

import (
	"context"
	"encoding/json"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"log"
	"net/url"
	"slices"
	"strings"
)

type sshProjectState struct {
	open, busy                                                   bool
	dialog                                                       u.DialogState
	project                                                      c.ProjectWithWorktrees
	targets                                                      []c.SSHTarget
	target, path, parent, remoteURL, receiptSignature, receiptID string
	// invalidURL and invalidParent show under their input until the next submit.
	invalidURL, invalidParent string
	failure                   i18n.UserMessage
	mode                      int
	folders                   sshFolderBrowser
	profile                   sshProfileForm
	// bound, when set, receives the main Worktree on the host once it is
	// there; the dialog then only adds a host.
	bound func(worktree string)
}

const sshProjectAddHost = "add-host"

func (d *desktop) openSSHProject(project c.ProjectWithWorktrees) {
	d.openSSHProjectFor(project, nil)
}

// openSSHProjectFor adds an SSH host to project and hands its main Worktree
// there to bound. Closing the dialog changes nothing.
func (d *desktop) openSSHProjectFor(project c.ProjectWithWorktrees, bound func(worktree string)) {
	s := &sshProjectState{open: true, project: project, parent: "~", bound: bound}
	d.sshProject = s
	d.loadSSHProjectTargets(s)
	d.loadSSHProjectOrigin(s)
}

func (d *desktop) loadSSHProjectTargets(s *sshProjectState) {
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.sshProject != s || !s.open {
				return
			}
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.ssh")
			} else {
				s.targets = targets
				d.setSSHTargets(targets)
				if s.target == "" {
					free := slices.IndexFunc(targets, func(target c.SSHTarget) bool { return s.hostBinding(target.ID) == nil })
					if free >= 0 {
						s.target = targets[free].ID
					}
				}
				if len(targets) == 0 {
					// The first host has to be described before anything else.
					s.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
				}
			}
			d.window.Invalidate()
		})
	}()
}

// loadSSHProjectOrigin offers to clone what this computer's checkout was
// cloned from, unless the person has begun to say otherwise.
func (d *desktop) loadSSHProjectOrigin(s *sshProjectState) {
	i := slices.IndexFunc(s.project.Worktrees, func(w c.Worktree) bool {
		binding := worktreeBinding(s.project, w)
		return w.Availability == "available" && (binding == nil || binding.Host.Kind == "local")
	})
	if s.project.Project.VCS != "git" || i < 0 {
		return
	}
	input := c.SourceControlRequest{WorktreeID: s.project.Worktrees[i].ID}
	go func() {
		var remotes []c.SourceControlRemote
		if err := d.client.Request(context.Background(), "git.remotes", input, &remotes); err != nil {
			return // The form is complete without it.
		}
		origin := slices.IndexFunc(remotes, func(r c.SourceControlRemote) bool { return r.Name == "origin" })
		if origin < 0 {
			return
		}
		remote := remoteURLForHost(remotes[origin].FetchURL)
		if remote == "" {
			return
		}
		mygo.RunOnMain(func() {
			if d.sshProject != s || !s.open || s.busy || s.mode != 0 || s.path != "" || s.remoteURL != "" || s.folders.open {
				return
			}
			s.mode, s.remoteURL = 1, remote
			d.window.Invalidate()
		})
	}()
}

// remoteURLForHost is the address another computer can clone, without a
// password or token, which belongs to this one. It is empty for a path here.
func remoteURLForHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" {
		// user@host:path is no URL; anything else is a path.
		if host, _, ok := strings.Cut(raw, ":"); ok && len(host) > 1 && !strings.ContainsAny(host, `/\`) {
			return raw
		}
		return ""
	}
	switch parsed.Scheme {
	case "http", "https":
		parsed.User = nil
	case "ssh", "git":
		if _, secret := parsed.User.Password(); secret {
			parsed.User = url.User(parsed.User.Username())
		}
	default:
		return ""
	}
	return parsed.String()
}

// hostBinding is where the Project already is on an SSH host.
func (s *sshProjectState) hostBinding(target string) *c.ProjectHostBinding {
	if s.project.HostBindings == nil {
		return nil
	}
	for i := range *s.project.HostBindings {
		if binding := &(*s.project.HostBindings)[i]; binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == target {
			return binding
		}
	}
	return nil
}

// finishBind hands over the main Worktree on the host just added.
func (s *sshProjectState) finishBind() {
	binding := s.hostBinding(s.target)
	if s.bound == nil || binding == nil {
		return
	}
	var found string
	for _, w := range s.project.Worktrees {
		if w.Availability == "available" && w.BindingID != nil && *w.BindingID == binding.ID && (found == "" || w.IsMainWorktree) {
			found = w.ID
		}
	}
	if found != "" {
		s.bound(found)
	}
}

func (d *desktop) sshProjectDialog(ctx *n.Context) {
	s := d.sshProject
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.SshBindDescription(s.project.Project.Name)
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.SshBindProject(), Description: description, CloseLabel: tr.SshCancel(), AllowDismiss: func(reason u.DialogDismissReason) bool {
		if reason == u.DialogEscape && s.folders.open {
			s.folders.stop()
			return false
		}
		return !s.busy
	}}, func(panel n.Element) {
		panel.LineHeight(1.5)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.SshBindProject()); t.DialogDescription(ctx, description) })
		location := &s.path
		if s.mode == 1 {
			location = &s.parent
		}
		if s.folders.open {
			n.Column(ctx.Key("folders")).FillWidth().Gap(16).Children(func() {
				d.sshDirectoryPicker(ctx, &s.folders)
				t.DialogFooter(ctx).Children(func() {
					if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonOutline}).Clicked() {
						s.folders.stop()
					}
					if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddSelectDirectory(), Disabled: !s.folders.selected()}).Clicked() {
						*location = s.folders.path
						s.folders.stop()
					}
				})
			})
			return
		}
		n.Column(ctx).FillWidth().Gap(16).Children(func() {
			if s.project.HostBindings != nil && s.bound == nil {
				for _, binding := range *s.project.HostBindings {
					if binding.Host.Kind != "ssh" {
						continue
					}
					binding := binding
					n.Row(ctx).Key(binding.ID).FillWidth().Padding(12).Radius(u.RadiusSM).Border(1, t.Tokens.Color("border")).Gap(8).AlignItems(n.Center).Children(func() {
						n.Column(ctx).Grow(1).Width(0).Children(func() {
							label := ""
							if binding.Label != nil {
								label = *binding.Label
							}
							n.Text(ctx, label).SingleLine()
							n.Text(ctx, binding.RootPath).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
						})
						n.Row(ctx).Gap(8).Children(func() {
							if t.Button(ctx, u.ButtonOptions{Label: tr.SshSync(), Variant: u.ButtonOutline, Size: "sm", Disabled: s.busy}).Clicked() {
								d.sshBindingOperation(s, binding, false)
							}
							if t.Button(ctx, u.ButtonOptions{Label: tr.SshUnbind(), Variant: u.ButtonOutline, Size: "sm", Disabled: s.busy}).Clicked() {
								d.sshBindingOperation(s, binding, true)
							}
						})
					})
				}
			}
			t.FieldGroup(ctx).Children(func() {
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					label := t.FieldLabel(ctx, tr.ProjectAddHost(), u.LabelOptions{})
					options := []u.SelectOption{}
					for _, target := range s.targets {
						// A Project has one repository on each host.
						options = append(options, u.SelectOption{Value: target.ID, Label: target.Label, Icon: "ServerStack01Icon", Disabled: s.hostBinding(target.ID) != nil})
					}
					if len(options) == 0 {
						options = append(options, u.SelectOption{Value: "", Label: tr.SshEmpty(), Disabled: true})
					}
					options = append(options, u.SelectOption{Value: sshProjectAddHost, Label: tr.SshAdd(), Icon: "Add01Icon", SeparatorBefore: true})
					before := s.target
					t.SelectChoiceWithOptions(ctx, &s.target, options, u.SelectChoiceOptions{Label: tr.ProjectAddHost(), Placeholder: tr.SshEmpty(), Disabled: s.busy, MatchTriggerWidth: true}).LabelledBy(label)
					if s.target == sshProjectAddHost {
						s.target = before
						s.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
						d.window.Invalidate()
					}
				})
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					t.FieldLabel(ctx, tr.SshRepository(), u.LabelOptions{})
					t.SegmentedChoice(ctx, &s.mode, tr.SshRepository(), s.busy, tr.SshExisting(), tr.SshClone())
				})
				if s.mode == 1 {
					t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
						label := t.FieldLabel(ctx, tr.SshRemoteUrl(), u.LabelOptions{})
						input := t.Input(ctx, &s.remoteURL, u.FieldOptions{Label: tr.SshRemoteUrl(), Disabled: s.busy, Invalid: s.invalidURL != ""}).LabelledBy(label)
						if s.invalidURL != "" {
							input.DescribedBy(t.FieldError(ctx, s.invalidURL))
						}
						if input.Submitted() && !s.busy && s.target != "" {
							d.bindSSHProject(s)
						}
					})
				}
				label := tr.SshRepositoryPath()
				if s.mode == 1 {
					label = tr.SshCloneParent()
				}
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					lab := t.FieldLabel(ctx, label, u.LabelOptions{})
					n.Row(ctx).FillWidth().Gap(8).Children(func() {
						input := t.Input(ctx.Key(label), location, u.FieldOptions{Label: label, Disabled: s.busy, Invalid: s.mode == 1 && s.invalidParent != ""}).LabelledBy(lab).Grow(1).Width(0)
						if input.Submitted() && !s.busy && s.target != "" {
							d.bindSSHProject(s)
						}
						if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBrowse(), Variant: u.ButtonOutline, Disabled: s.busy || s.target == "", InlineStart: true, Children: func() { n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16); n.Text(ctx, tr.CommonBrowse()) }}).Clicked() {
							s.invalidURL, s.invalidParent = "", ""
							s.failure = i18n.UserMessage{}
							d.browseSSHDirectory(&s.folders, s.target, *location)
						}
					})
					if s.mode == 1 && s.invalidParent != "" {
						t.FieldError(ctx, s.invalidParent)
					}
				})
				if s.mode == 1 {
					name, _ := c.ProjectCloneDirectory(trimSSHForm(s.remoteURL))
					d.projectDestination(ctx, s.parent, "/", name)
				}
			})
			if s.failure.Text != "" {
				d.failureNotice(ctx, "", s.failure)
			}
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
					s.open = false
				}
				label := tr.SshBind()
				if s.busy {
					label = tr.SshSettingUp()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: s.busy || s.target == ""}).Clicked() {
					d.bindSSHProject(s)
				}
			})
		})
	})
	d.sshProfileDialog(ctx.Key("bind-host-profile"), &s.profile, func(saved c.SSHTarget) {
		if d.sshProject != s || !s.open {
			return
		}
		s.targets = append([]c.SSHTarget{saved}, s.targets...)
		s.target = saved.ID
		d.loadSSHProjectTargets(s)
	})
}
func trimSSHForm(value string) string {
	return strings.Trim(value, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}
func (d *desktop) bindSSHProject(s *sshProjectState) {
	if s.busy || s.target == "" {
		return
	}
	s.invalidURL, s.invalidParent, s.failure = "", "", i18n.UserMessage{}
	mode := "existing"
	if s.mode == 1 {
		mode = "clone"
		if _, err := c.ProjectCloneDirectory(trimSSHForm(s.remoteURL)); err != nil {
			s.invalidURL = d.tr.ProjectAddErrorGitUrl()
			return
		}
		if !c.ValidProjectParent(trimSSHForm(s.parent)) {
			s.invalidParent = d.tr.ProjectAddErrorParentPath()
			return
		}
	}
	signature, _ := json.Marshal(struct{ TargetID, Mode, Path, Parent, RemoteURL string }{s.target, mode, s.path, s.parent, s.remoteURL})
	if s.receiptSignature != string(signature) || s.receiptID == "" {
		s.receiptSignature = string(signature)
		s.receiptID = uuid.NewString()
	}
	source := c.ProjectHostSource{Kind: mode, Path: trimSSHForm(s.path)}
	if mode == "clone" {
		source.Path = ""
		source.Input = &c.ProjectCloneInput{OperationID: s.receiptID, RemoteURL: trimSSHForm(s.remoteURL), ParentPath: trimSSHForm(s.parent)}
	}
	input := c.ProjectHostBindInput{ProjectID: s.project.Project.ID, ConnectionProfileID: s.target, OperationID: s.receiptID, Source: source}
	raw, _ := json.Marshal(input)
	if _, err := c.ParseProjectHostBindInput(raw); err != nil {
		s.failure = i18n.UserMessage{Text: d.tr.SshBindInvalid()}
		return
	}
	s.busy = true
	s.invalidURL, s.invalidParent = "", ""
	s.failure = i18n.UserMessage{}
	release := d.authorizeSSH([]string{s.target})
	d.runCloseWork(func() {
		project, err := d.client.BindProjectHost(context.Background(), input)
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if err != nil {
				log.Printf("SSH Project bind failed: %v", err)
				if !app.IsRemoteOperationOutcomeUnknown(err) {
					s.receiptID = ""
					s.receiptSignature = ""
				}
				s.failure = d.tr.ExplainError(err, "userErrors.ssh")
			} else {
				d.replaceSSHProject(s, *project)
				s.open = false
				s.finishBind()
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) sshBindingOperation(s *sshProjectState, binding c.ProjectHostBinding, unbind bool) {
	if s.busy || binding.Host.ConnectionProfileID == nil {
		return
	}
	s.busy = true
	s.invalidURL, s.invalidParent = "", ""
	s.failure = i18n.UserMessage{}
	release := d.authorizeSSH([]string{*binding.Host.ConnectionProfileID})
	d.runCloseWork(func() {
		var project *c.ProjectWithWorktrees
		var err error
		if unbind {
			project, err = d.client.UnbindProjectHost(context.Background(), binding.ID)
		} else {
			project, err = d.client.SyncProjectHost(context.Background(), binding.ID)
		}
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.ssh")
			} else {
				d.replaceSSHProject(s, *project)
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) replaceSSHProject(s *sshProjectState, project c.ProjectWithWorktrees) {
	s.project = project
	live := map[string]bool{}
	for _, worktree := range project.Worktrees {
		live[worktree.ID] = true
	}
	if index := slices.IndexFunc(d.data.Projects, func(value c.ProjectWithWorktrees) bool { return value.Project.ID == project.Project.ID }); index >= 0 {
		for _, worktree := range d.data.Projects[index].Worktrees {
			if !live[worktree.ID] {
				d.releaseViewTabs(worktree.ID, "")
				d.forgetSidebarWorktreeAgents(worktree.ID)
			}
		}
		d.data.Projects[index] = project
	}
	// A single Project replacement does not navigate in the original store.
	// Hide removed resource owners without turning this into a list-removal
	// fallback; Runtime separately reconciles the durable restart selection.
	if d.data.Session != nil && d.data.Session.WorktreeID != "" {
		found := false
		for _, entry := range d.data.Projects {
			for _, worktree := range entry.Worktrees {
				found = found || worktree.ID == d.data.Session.WorktreeID
			}
		}
		if !found {
			d.data.Session = nil
		}
	}
	d.updateProjectCommands(project)
	for _, worktree := range project.Worktrees {
		d.invalidateSidebarHistory(worktree.ID)
	}
	d.sidebarChats.snapshotDirty = true
	d.loadSidebarChatSnapshot()
	d.updateSSHAuthenticationScope()
}
