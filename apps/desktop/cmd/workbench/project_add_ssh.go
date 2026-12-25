package main

import (
	"context"
	"encoding/json"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type projectAddSSH struct {
	folders sshFolderBrowser

	host, path, url, name, parent, confirmation string
	receipt, signature                          string
	added                                       *c.ProjectAddResult
	targets                                     []c.SSHTarget
	profile                                     sshProfileForm
}

func (d *desktop) loadProjectAddHosts(s *projectAddState) {
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette {
				return
			}
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.ssh")
			} else {
				s.remote.targets = targets
				d.setSSHTargets(targets)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) projectAddHost(ctx *n.Context, s *projectAddState) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Padding(12, 16).Gap(8).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
		label := t.FieldLabel(ctx, tr.ProjectAddHost(), u.LabelOptions{}).NaturalWidth().Shrink(0).SingleLine()
		options := []u.SelectOption{
			{Value: "add-host", Label: tr.SshAdd(), Icon: "Add01Icon"},
			{Value: "local", Label: tr.ProjectAddLocalHost(), Icon: "ComputerIcon"},
		}
		for _, host := range s.remote.targets {
			options = append(options, u.SelectOption{Value: host.ID, Label: host.Label, Description: d.sshStatusLabel(d.sshAuth.connections[host.ID].Status), Icon: "ServerStack01Icon"})
		}
		before := s.remote.host
		t.SelectChoiceWithOptions(ctx, &s.remote.host, options, u.SelectChoiceOptions{
			Label:    tr.ProjectAddHost(),
			Disabled: d.projectAdding || s.picking || d.confirmation,
			Inline:   true,
		}).LabelledBy(label)
		if before != s.remote.host {
			r := &s.remote
			if r.host == "add-host" {
				r.host = before
				r.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
				d.window.Invalidate()
				return
			}
			d.selectProjectAddHost(s, r.host)
			d.window.Invalidate()
		}
	})
}

func (d *desktop) selectProjectAddHost(s *projectAddState, id string) {
	r := &s.remote
	r.host = id
	r.folders.stop()
	r.path, r.url, r.name, r.parent, r.confirmation = "", "", "", "~", ""
	r.signature, r.added = "", nil
	s.step = "source"
	s.invalidFirst, s.invalidParent = "", ""
	d.failure = i18n.UserMessage{}
	d.query = ""
}

func (d *desktop) submitSSHProject(s *projectAddState, mode string) {
	if d.projectAddBlocked() || d.projectAdd != s || !d.palette {
		return
	}
	r := &s.remote
	host := r.host
	signature := host + "\x00" + s.step + "\x00" + r.path + "\x00" + r.url + "\x00" + r.name + "\x00" + r.parent + "\x00" + mode
	if r.signature != signature {
		r.signature, r.receipt = signature, uuid.NewString()
		r.added = nil
	}
	added := r.added
	kind := "existing"
	var details any = c.ProjectAddInput{Path: trimSSHForm(r.path), Mode: mode}
	switch s.step {
	case "clone":
		kind, details = "clone", c.ProjectCloneInput{OperationID: r.receipt, RemoteURL: trimSSHForm(r.url), ParentPath: trimSSHForm(r.parent)}
	case "create":
		kind, details = "create", c.ProjectCreateInput{Name: trimSSHForm(r.name), ParentPath: trimSSHForm(r.parent)}
	}
	params, _ := json.Marshal(details)
	input := c.RemoteProjectAddInput{ConnectionProfileID: host, OperationID: r.receipt, Source: c.RemoteProjectAddSource{Kind: kind, Input: params}}
	raw, _ := json.Marshal(input)
	if _, err := c.ParseRemoteProjectAddInput(raw); err != nil {
		d.failure = i18n.UserMessage{Text: d.tr.ProjectAddRemoteInvalid()}
		return
	}
	d.projectAdding, d.failure = true, i18n.UserMessage{}
	current := d.beginProjectNavigation()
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
	d.runCloseWork(func() {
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
			if result.WorktreeID != nil {
				activated, err = d.owner.SelectWhileCurrent(ctx, *result.WorktreeID, current)
			} else {
				activated, err = d.owner.ActivateProjectWhileCurrent(ctx, result.Project.Project.ID, current)
			}
		}
		activated = d.projectNavigationResult(ctx, current, activated)
		mygo.RunOnMain(func() {
			release()
			var project *c.ProjectWithWorktrees
			if added != nil {
				project = added.Project
			}
			d.finishProjectNavigation(current, activated, project)
			s.operationID = ""
			d.projectAdding = false
			r.added = added
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.ssh")
				if added == nil && !app.IsRemoteOperationOutcomeUnknown(err) {
					r.signature = ""
				}
			} else if result.Status != "added" {
				r.confirmation = result.Path
			} else {
				d.palette = false
			}
			d.window.Invalidate()
		})
	})
}
