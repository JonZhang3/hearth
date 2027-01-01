package main

import (
	"context"
	"errors"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// sshServiceDialog shows Hearth's service on one host and changes it.
type sshServiceDialog struct {
	id, label string
	status    *c.SSHServiceStatus
	message   i18n.UserMessage
	// asking is the change that waits for the person to agree to what it ends.
	asking  string
	confirm u.DialogState
	open    bool
}

// ask has the person agree to a change before it ends the host's work.
func (v *sshServiceDialog) ask(change string) {
	v.asking, v.open, v.confirm = change, true, u.DialogState{}
}

// newer reports a service that a newer Hearth runs, which this one can end but
// not replace.
func (v *sshServiceDialog) newer() bool {
	return v.status != nil && v.status.Error != nil && v.status.Error.Code == "REMOTE_SERVICE_NEWER"
}

func (d *desktop) openSSHService(id, label string) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.service = &sshServiceDialog{id: id, label: label}
	s.mode, s.id, s.label, s.message = "service", id, label, i18n.UserMessage{}
	s.dialog = u.DialogState{}
	d.sshServiceRequest(s.service, "", false)
}

// sshServiceRequest makes a change, if any, and reads the service again. A
// stopped service leaves nothing to read: asking would start it. endsWork says
// the person agreed to end what the service runs.
func (d *desktop) sshServiceRequest(v *sshServiceDialog, change string, endsWork bool) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.busy, v.message = true, i18n.UserMessage{}
	ends := change == "stop" || change == "uninstall"
	release := d.authorizeSSH([]string{v.id})
	go func() {
		ctx, input := context.Background(), c.SSHServiceChange{ID: v.id, EndsWork: endsWork}
		var err error
		if change != "" {
			err = d.client.Request(ctx, "sshService."+change, input, nil)
		}
		var status *c.SSHServiceStatus
		if !ends || err != nil {
			readErr := d.client.Request(ctx, "sshService.status", input, &status)
			if err == nil {
				err = readErr
			}
		}
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if status != nil {
				v.status = status
			}
			var failure *c.RuntimeError
			shown := s.service == v && s.mode == "service"
			switch {
			case sshSignInCanceled(err):
				if shown && v.status == nil {
					s.mode = ""
				}
			case errors.As(err, &failure) && failure.Code == "SSH_SERVICE_BUSY":
				v.ask(change)
			case err != nil:
				v.message = d.tr.ExplainError(err, "userErrors.ssh")
			case ends && shown:
				s.mode = ""
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) sshServiceBlockers(status *c.SSHServiceStatus) []string {
	labels := map[string]string{
		"running-terminal":  d.tr.NavigationBlockerRunningTerminal(),
		"running-agent":     d.tr.NavigationBlockerRunningAgent(),
		"dirty-draft":       d.tr.NavigationBlockerDirtyDraft(),
		"attachment-upload": d.tr.SshServiceBlockerUpload(),
	}
	var shown []string
	for _, blocker := range status.Blockers {
		if label := labels[blocker]; label != "" {
			shown = append(shown, label)
		}
	}
	return shown
}

func (d *desktop) sshServiceBody(ctx *n.Context, v *sshServiceDialog) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	muted := t.Tokens.Color("muted-foreground")
	status := v.status
	n.Column(ctx).FillWidth().Gap(12).Children(func() {
		if status == nil && s.busy {
			n.Row(ctx).FillWidth().Height(64).Center().Children(func() { t.Spinner(ctx, tr.SshServiceTitle()) })
		}
		if status == nil {
			return
		}
		state := tr.SshServiceCurrent()
		if status.Error != nil {
			state = tr.SshServiceFailed()
		} else if status.Managed {
			state = tr.SshServiceManaged()
		} else if status.Outdated {
			state = tr.SshServiceOutdated()
		}
		if !v.newer() {
			n.Text(ctx, state).FontWeight(500).Role(n.RoleStatus)
		}
		if status.Error != nil && v.message.Text == "" {
			d.errorNotice(ctx, &c.RuntimeError{Code: status.Error.Code, Message: status.Error.Message}, "userErrors.ssh")
		}
		if blockers := d.sshServiceBlockers(status); len(blockers) > 0 {
			n.Column(ctx).FillWidth().Gap(4).Children(func() {
				for _, blocker := range blockers {
					n.Text(ctx.Key(blocker), blocker).FillWidth().Wrap().TextColor(muted)
				}
			})
		}
		if status.Log != "" {
			n.Column(ctx).FillWidth().Gap(6).Children(func() {
				t.FieldLabel(ctx, tr.SshServiceLog(), u.LabelOptions{})
				n.Scroll(ctx).FillWidth().MaxHeight(200).Children(func() {
					n.Text(ctx, status.Log).FillWidth().Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize).TextColor(muted)
				})
			})
		}
	})
	if v.message.Text != "" {
		d.failureNotice(ctx, "", v.message)
	}
	if status != nil && status.Managed {
		return // Only the host may change it.
	}
	t.DialogFooter(ctx).Children(func() {
		change := func(name string) {
			// A service that does not answer may still run something.
			if name != "uninstall" && status != nil && status.Error == nil && len(status.Blockers) == 0 {
				d.sshServiceRequest(v, name, false)
				return
			}
			v.ask(name)
		}
		if t.Button(ctx, u.ButtonOptions{Label: tr.SshServiceUninstall(), Variant: u.ButtonDestructiveGhost, Disabled: s.busy}).Clicked() {
			change("uninstall")
		}
		if width, _ := ctx.Size(); width >= 640 {
			n.Box(ctx).Grow(1).AccessHidden(true)
		}
		if t.Button(ctx, u.ButtonOptions{Label: tr.SshServiceStop(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
			change("stop")
		}
		restart := tr.SshServiceRestart()
		if status != nil && status.Outdated {
			restart = tr.SshServiceUpdate()
		}
		if t.Button(ctx, u.ButtonOptions{Label: restart, Disabled: s.busy || v.newer()}).Clicked() {
			change("restart")
		}
	})
	d.sshServiceConfirm(ctx.Key("confirm"), v)
}

// sshServiceConfirm has the person agree to end the host's work.
func (d *desktop) sshServiceConfirm(ctx *n.Context, v *sshServiceDialog) {
	tr, t := d.tr, d.theme
	options := u.AlertDialogOptions{Title: tr.SshServiceEndTitle(v.label), Description: tr.SshServiceEndDescription()}
	label := tr.SshServiceRestart()
	switch {
	case v.asking == "uninstall":
		options.Title, options.Description, label = tr.SshServiceUninstallTitle(v.label), tr.SshServiceUninstallDescription(), tr.SshServiceUninstall()
	case v.asking == "stop":
		label = tr.SshServiceStop()
	case v.status != nil && v.status.Outdated:
		label = tr.SshServiceUpdate()
	}
	t.AlertDialogContent(ctx, &v.confirm, &v.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &v.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &v.open, options, u.ButtonOptions{Label: label, Variant: u.ButtonDestructive}, false).Clicked() {
				d.sshServiceRequest(v, v.asking, true)
			}
		})
	})
}
