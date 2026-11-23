package main

import (
	"context"
	"encoding/json"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"log"
	"slices"
	"strings"
)

type sshProjectState struct {
	open, busy                                                    bool
	dialog                                                        u.DialogState
	project                                                       c.ProjectWithWorkspaces
	targets                                                       []c.SSHTarget
	target, path, remoteURL, failure, receiptSignature, receiptID string
	mode                                                          int
}

func (d *desktop) openSSHProject(project c.ProjectWithWorkspaces) {
	s := &sshProjectState{open: true, project: project}
	d.sshProject = s
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.sshProject != s || !s.open {
				return
			}
			if err != nil {
				s.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				s.targets = targets
				if len(targets) > 0 {
					s.target = targets[0].ID
				}
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) sshProjectDialog(ctx *n.Context) {
	s := d.sshProject
	if s == nil {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.SshBindDescription(s.project.Project.Name)
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: tr.SshBindProject(), Description: description, CloseLabel: tr.SshCancel(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(panel n.Element) {
		panel.LineHeight(1.5)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.SshBindProject()); t.DialogDescription(ctx, description) })
		n.Column(ctx).FillWidth().Gap(16).Children(func() {
			if s.project.HostBindings != nil {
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
					label := t.FieldLabel(ctx, tr.SshHost(), u.LabelOptions{})
					options := []u.SelectOption{}
					for _, target := range s.targets {
						options = append(options, u.SelectOption{Value: target.ID, Label: target.Label, Icon: "ServerStack01Icon"})
					}
					if len(options) == 0 {
						options = append(options, u.SelectOption{Value: "", Label: tr.SshEmpty(), Disabled: true})
					}
					t.SelectChoice(ctx, &s.target, tr.SshHost(), s.busy || len(s.targets) == 0, options).LabelledBy(label)
				})
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					t.FieldLabel(ctx, tr.SshRepository(), u.LabelOptions{})
					t.SegmentedChoice(ctx, &s.mode, tr.SshRepository(), s.busy, tr.SshExisting(), tr.SshClone())
				})
				if s.mode == 1 {
					t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
						label := t.FieldLabel(ctx, tr.SshRemoteUrl(), u.LabelOptions{})
						input := t.Input(ctx, &s.remoteURL, u.FieldOptions{Label: tr.SshRemoteUrl(), Disabled: s.busy}).LabelledBy(label)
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
					input := t.Input(ctx, &s.path, u.FieldOptions{Label: label, Disabled: s.busy}).LabelledBy(lab)
					if input.Submitted() && !s.busy && s.target != "" {
						d.bindSSHProject(s)
					}
				})
			})
			if s.failure != "" {
				d.sshAlert(ctx, s.failure)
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
}
func trimSSHForm(value string) string {
	return strings.Trim(value, "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}
func (d *desktop) bindSSHProject(s *sshProjectState) {
	if s.busy || s.target == "" {
		return
	}
	mode := "existing"
	if s.mode == 1 {
		mode = "clone"
	}
	signature, _ := json.Marshal(struct{ TargetID, Mode, Path, RemoteURL string }{s.target, mode, s.path, s.remoteURL})
	if s.receiptSignature != string(signature) || s.receiptID == "" {
		s.receiptSignature = string(signature)
		s.receiptID = uuid.NewString()
	}
	source := c.ProjectHostSource{Kind: mode, Path: trimSSHForm(s.path)}
	if mode == "clone" {
		source.Path = ""
		source.Input = &c.ProjectCloneInput{OperationID: s.receiptID, RemoteURL: trimSSHForm(s.remoteURL), ParentPath: trimSSHForm(s.path)}
	}
	input := c.ProjectHostBindInput{ProjectID: s.project.Project.ID, ConnectionProfileID: s.target, OperationID: s.receiptID, Source: source}
	raw, _ := json.Marshal(input)
	if _, err := c.ParseProjectHostBindInput(raw); err != nil {
		s.failure = d.tr.SshBindInvalid()
		return
	}
	s.busy = true
	s.failure = ""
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
				s.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				d.replaceSSHProject(s, *project)
				s.open = false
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
	s.failure = ""
	release := d.authorizeSSH([]string{*binding.Host.ConnectionProfileID})
	d.runCloseWork(func() {
		var project *c.ProjectWithWorkspaces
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
				s.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				d.replaceSSHProject(s, *project)
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) replaceSSHProject(s *sshProjectState, project c.ProjectWithWorkspaces) {
	s.project = project
	live := map[string]bool{}
	for _, workspace := range project.Workspaces {
		live[workspace.ID] = true
	}
	if index := slices.IndexFunc(d.data.Projects, func(value c.ProjectWithWorkspaces) bool { return value.Project.ID == project.Project.ID }); index >= 0 {
		for _, workspace := range d.data.Projects[index].Workspaces {
			if !live[workspace.ID] {
				delete(d.tabs, workspace.ID)
				delete(d.collapsedWorkspaces, workspace.ID)
				d.forgetSidebarWorkspaceAgents(workspace.ID)
			}
		}
		d.data.Projects[index] = project
	}
	// A single Project replacement does not navigate in the original store.
	// Hide removed resource owners without turning this into a list-removal
	// fallback; Runtime separately reconciles the durable restart selection.
	if d.data.Session != nil && d.data.Session.WorkspaceID != "" {
		found := false
		for _, entry := range d.data.Projects {
			for _, workspace := range entry.Workspaces {
				found = found || workspace.ID == d.data.Session.WorkspaceID
			}
		}
		if !found {
			d.data.Session = nil
		}
	}
	d.updateProjectCommands(project)
	for _, workspace := range project.Workspaces {
		d.invalidateSidebarHistory(workspace.ID)
	}
	d.sidebarChats.snapshotDirty = true
	d.loadSidebarAgentSnapshot()
	d.updateSSHAuthenticationScope()
}
