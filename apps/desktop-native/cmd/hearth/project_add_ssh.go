package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type projectAddSSH struct {
	host, path, url, name, parent, confirmation string
	receipt, signature                          string
	added                                       *c.ProjectAddResult
	targets                                     []c.SSHTarget
	mode                                        int
	label, hostname, username, port, identity   string
}

func (d *desktop) loadProjectAddHosts(s *projectAddState) {
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette {
				return
			}
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				s.remote.targets = targets
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) projectAddHost(ctx *n.Context, s *projectAddState) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Padding(12).Gap(8).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
		label := t.FieldLabel(ctx, tr.ProjectAddHost(), u.LabelOptions{}).NaturalWidth().Shrink(0).SingleLine()
		options := []u.SelectOption{
			{Value: "add-host", Label: tr.SshAdd(), Icon: "Add01Icon"},
			{Value: "local", Label: tr.ProjectAddLocalHost(), Icon: "ComputerIcon"},
		}
		for _, host := range s.remote.targets {
			options = append(options, u.SelectOption{Value: host.ID, Label: host.Label, Icon: "ServerStack01Icon"})
		}
		before := s.remote.host
		t.SelectChoiceWithOptions(ctx, &s.remote.host, options, u.SelectChoiceOptions{
			Label:    tr.ProjectAddHost(),
			Disabled: d.busy || s.picking || d.confirmation,
			Inline:   true,
		}).LabelledBy(label)
		if before != s.remote.host {
			r := &s.remote
			r.path, r.url, r.name, r.parent, r.confirmation = "", "", "", "~/hearth", ""
			r.signature, r.added = "", nil
			r.mode = 0
			s.step = "source"
			d.failure = ""
			d.query = ""
			d.window.Invalidate()
		}
	})
}

func (d *desktop) projectAddSSHForm(ctx *n.Context, s *projectAddState) {
	r := &s.remote
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Padding(16).Gap(12).Children(func() {
		failure := func() {
			if d.failure != "" {
				t.FieldError(ctx, d.failure)
			}
		}
		field := func(label string, value *string) {
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				title := t.FieldLabel(ctx, label, u.LabelOptions{})
				t.Input(ctx, value, u.FieldOptions{Label: label, Disabled: d.busy}).LabelledBy(title)
			})
		}
		pathField := func(label string, value *string) {
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				title := t.FieldLabel(ctx, label, u.LabelOptions{})
				t.Textarea(ctx, value, u.FieldOptions{Label: label, Disabled: d.busy}).MinHeight(40).MaxLength(4096).LabelledBy(title)
			})
		}
		if r.host == "add-host" {
			field(tr.SshLabel(), &r.label)
			field(tr.SshHost(), &r.hostname)
			field(tr.SshUsername(), &r.username)
			field(tr.SshPort(), &r.port)
			field(tr.SshIdentity(), &r.identity)
			failure()
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: d.busy}).Clicked() {
					r.host, d.failure = "local", ""
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshSave(), Disabled: d.busy || trimSSHForm(r.hostname) == "" || trimSSHForm(r.username) == ""}).Clicked() {
					d.addProjectSSHHost(s)
				}
			})
		} else if r.confirmation != "" {
			n.Text(ctx, tr.ProjectAddRemoteFolderConfirmation()).Wrap()
			n.Text(ctx, r.confirmation).Wrap()
			failure()
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: d.busy}).Clicked() {
					r.confirmation, d.failure = "", ""
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Variant: u.ButtonOutline, Disabled: d.busy}).Clicked() {
					d.submitSSHProject(s, "folder")
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddInitialize(), Disabled: d.busy}).Clicked() {
					d.submitSSHProject(s, "initialize-git")
				}
			})
		} else {
			t.SegmentedChoice(ctx, &r.mode, tr.ProjectAddSources(), d.busy, tr.ProjectAddRemoteOpen(), tr.ProjectAddClone(), tr.ProjectAddCreateProject())
			action, description := tr.ProjectAddRemoteOpen(), tr.ProjectAddRemoteOpenDescription()
			switch r.mode {
			case 1:
				action, description = tr.ProjectAddClone(), tr.ProjectAddRemoteCloneDescription()
			case 2:
				action, description = tr.ProjectAddCreateProject(), tr.ProjectAddRemoteCreateDescription()
			}
			n.Text(ctx, description).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
			switch r.mode {
			case 1:
				field(tr.ProjectAddGitTitle(), &r.url)
				pathField(tr.ProjectAddRemoteParent(), &r.parent)
			case 2:
				field(tr.ProjectAddName(), &r.name)
				pathField(tr.ProjectAddRemoteParent(), &r.parent)
			default:
				pathField(tr.ProjectAddRemotePath(), &r.path)
			}
			if d.busy && r.mode == 1 && r.added == nil {
				value := float64(s.percent)
				progress := fmt.Sprintf("%s %d%%", tr.ClonePhaseLabel(s.phase), s.percent)
				n.Text(ctx, progress)
				t.Progress(ctx, &value, progress)
			}
			failure()
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: d.busy}).Clicked() {
					d.palette = false
				}
				if d.busy {
					action = tr.SshSettingUp()
				}
				if t.Button(ctx, u.ButtonOptions{Label: action, Disabled: d.busy}).Clicked() {
					d.submitSSHProject(s, "detect")
				}
			})
		}
	})
}

func (d *desktop) addProjectSSHHost(s *projectAddState) {
	r := &s.remote
	port, _ := strconv.Atoi(trimSSHForm(r.port))
	host := trimSSHForm(r.hostname)
	target := c.SSHTargetFields{Source: "manual", Host: host, Label: trimSSHForm(r.label), Username: trimSSHForm(r.username), Port: port}
	if target.Label == "" {
		target.Label = host
	}
	if identity := trimSSHForm(r.identity); identity != "" {
		target.IdentityFile = &identity
	}
	raw, _ := json.Marshal(target)
	if _, err := c.ParseSSHTargetCreate(raw); err != nil {
		d.failure = d.tr.ProjectAddRemoteInvalid()
		return
	}
	d.busy, d.failure = true, ""
	go func() {
		saved, err := d.client.AddSSHTarget(context.Background(), target)
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				r.targets = append(r.targets, *saved)
				r.host = saved.ID
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) submitSSHProject(s *projectAddState, mode string) {
	r := &s.remote
	host := r.host
	signature := host + "\x00" + strconv.Itoa(r.mode) + "\x00" + r.path + "\x00" + r.url + "\x00" + r.name + "\x00" + r.parent + "\x00" + mode
	if r.signature != signature {
		r.signature, r.receipt = signature, uuid.NewString()
		r.added = nil
	}
	added := r.added
	kind := "existing"
	var details any = c.ProjectAddInput{Path: trimSSHForm(r.path), Mode: mode}
	switch r.mode {
	case 1:
		kind, details = "clone", c.ProjectCloneInput{OperationID: r.receipt, RemoteURL: trimSSHForm(r.url), ParentPath: trimSSHForm(r.parent)}
	case 2:
		kind, details = "create", c.ProjectCreateInput{Name: trimSSHForm(r.name), ParentPath: trimSSHForm(r.parent)}
	}
	params, _ := json.Marshal(details)
	input := c.RemoteProjectAddInput{ConnectionProfileID: host, OperationID: r.receipt, Source: c.RemoteProjectAddSource{Kind: kind, Input: params}}
	raw, _ := json.Marshal(input)
	if _, err := c.ParseRemoteProjectAddInput(raw); err != nil {
		d.failure = d.tr.ProjectAddRemoteInvalid()
		return
	}
	d.busy, d.failure = true, ""
	s.operationID, s.phase, s.percent = input.OperationID, "preparing", 0
	release := d.authorizeSSH([]string{host})
	stop := func() {}
	if kind == "clone" && added == nil {
		stop = d.client.Subscribe(func(e c.RuntimeEventEnvelope) {
			progress := e.Event.CloneProgress
			if progress == nil || progress.OperationID != input.OperationID || progress.Host == nil ||
				progress.Host.ConnectionProfileID == nil || *progress.Host.ConnectionProfileID != host {
				return
			}
			mygo.RunOnMain(func() {
				if d.projectAdd == s && d.palette && s.operationID == input.OperationID {
					s.phase, s.percent = progress.Phase, progress.Percent
					d.window.Invalidate()
				}
			})
		})
	}
	go func() {
		defer stop()
		ctx := context.Background()
		result := added
		var err error
		if result == nil {
			result, err = d.client.AddRemoteProject(ctx, input)
		}
		var activated *app.ActivatedProjects
		if err == nil && result.Status == "added" {
			added = result
			if result.WorkspaceID != nil {
				activated, err = d.owner.Select(ctx, *result.WorkspaceID)
			} else {
				activated, err = d.owner.ActivateProject(ctx, result.Project.Project.ID)
			}
		}
		mygo.RunOnMain(func() {
			release()
			s.operationID = ""
			d.busy = false
			r.added = added
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.ssh")
				if added == nil && !app.IsRemoteOperationOutcomeUnknown(err) {
					r.signature = ""
				}
			} else if activated == nil {
				r.confirmation = result.Path
			} else {
				d.data = activated
				d.palette = false
				d.updateSSHAuthenticationScope()
			}
			d.window.Invalidate()
		})
	}()
}
