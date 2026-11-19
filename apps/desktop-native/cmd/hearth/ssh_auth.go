package main

import (
	"context"
	"regexp"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sshAuthenticationView struct {
	controller  *app.SSHAuthenticationController
	dialog      u.DialogState
	promptID    string
	value       string
	hosts       map[string]int
	connections map[string]c.SSHConnectionState
	stop        func()
}

func (d *desktop) mountSSHAuthentication() {
	d.sshAuth.hosts = map[string]int{}
	d.sshAuth.connections = map[string]c.SSHConnectionState{}
	d.sshAuth.stop = d.client.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) {
		if event.State == nil {
			return
		}
		state := *event.State
		mygo.RunOnMain(func() {
			d.sshAuth.connections[state.ConnectionProfileID] = state
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
	d.sshAuth.controller = app.NewSSHAuthenticationController(context.Background(), d.client, mygo.RunOnMain, func() {
		if d.window != nil {
			d.window.Invalidate()
		}
	}, func(err error, fallback string) string { return d.tr.UserError(err, fallback) })
	d.sshAuth.controller.Mount()
}

// authorizeSSH is scoped to explicit operations, independent of selected Workspace.
func (d *desktop) authorizeSSH(ids []string) func() {
	for _, id := range ids {
		d.sshAuth.hosts[id]++
	}
	d.updateSSHAuthenticationScope()
	return func() {
		for _, id := range ids {
			d.sshAuth.hosts[id]--
			if d.sshAuth.hosts[id] <= 0 {
				delete(d.sshAuth.hosts, id)
			}
		}
		d.updateSSHAuthenticationScope()
	}
}
func (d *desktop) updateSSHAuthenticationScope() {
	selected := ""
	if d.data != nil && d.data.Application != nil && d.data.Application.CurrentWorkspaceID != nil {
		for _, project := range d.data.Projects {
			if project.HostBindings == nil {
				continue
			}
			for _, workspace := range project.Workspaces {
				if workspace.ID != *d.data.Application.CurrentWorkspaceID || workspace.BindingID == nil {
					continue
				}
				for _, binding := range *project.HostBindings {
					if binding.ID == *workspace.BindingID && binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil {
						selected = *binding.Host.ConnectionProfileID
					}
				}
			}
		}
	}
	d.sshAuth.controller.SetScope(selected, d.sshAuth.hosts)
}

var sshTrustDetails = regexp.MustCompile(`(?m)^The authenticity of host '([^\r\n]+)' can't be established\.\r?\n\S+ key fingerprint is:?[ \t]+(SHA256:[A-Za-z0-9+/]+)\.?\r?$`)

// The connection profile identifies the destination, while OpenSSH may be
// asking about a jump host or a HostKeyAlias.
func sshTrustHostLabel(prompt *c.SSHPrompt) string {
	details := sshTrustDetails.FindStringSubmatch(prompt.Message)
	if len(details) == 3 && prompt.Fingerprint != nil && details[2] == *prompt.Fingerprint {
		return details[1]
	}
	return ""
}

func (d *desktop) sshAuthenticationDialog(ctx *n.Context) {
	controller := d.sshAuth.controller
	if controller == nil {
		return
	}
	snapshot := controller.Snapshot()
	if snapshot.Prompt == nil {
		d.sshAuth.value = ""
		d.sshAuth.promptID = ""
		return
	}
	prompt := snapshot.Prompt
	if d.sshAuth.promptID != prompt.ID {
		d.sshAuth.promptID = prompt.ID
		d.sshAuth.value = snapshot.Value
		d.sshAuth.dialog = u.DialogState{}
	}
	t, tr := d.theme, d.tr
	title, description := tr.SshAuthentication(), tr.SshSecretDescription()
	if prompt.Kind == "host-key" {
		title = tr.SshTrustTitle()
		description = tr.SshTrustDescription()
	}
	open := true
	t.DialogContent(ctx, &d.sshAuth.dialog, &open, u.DialogOptions{Title: title, Description: description, Width: 640, Scrollable: true, CloseLabel: tr.SshCancel(), AllowDismiss: func(u.DialogDismissReason) bool {
		if !snapshot.Busy {
			controller.Answer(false)
		}
		return false
	}}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .85).LineHeight(1.5)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, description) })
		n.Column(ctx).Key(prompt.ID).FillWidth().Gap(16).Children(func() {
			submitted := false
			if prompt.Kind == "host-key" {
				host := sshTrustHostLabel(prompt)
				if host != "" {
					n.Text(ctx, tr.SshHost()+" "+host).FillWidth().Wrap()
				} else {
					n.Scroll(ctx).FillWidth().MaxHeight(192).Children(func() { n.Text(ctx, prompt.Message).FillWidth().Wrap() })
				}
				if prompt.Fingerprint != nil && (host != "" || !strings.Contains(prompt.Message, *prompt.Fingerprint)) {
					n.Column(ctx).FillWidth().Gap(4).Children(func() {
						n.Text(ctx, tr.SshHostFingerprint()).TextColor(t.Tokens.Color("muted-foreground"))
						n.Text(ctx, *prompt.Fingerprint).Font(t.UIMonospaceFont).FontSize(t.CodeFontSize).FillWidth().Wrap()
					})
				}
			} else {
				n.Scroll(ctx).FillWidth().MaxHeight(192).Children(func() { n.Text(ctx, prompt.Message).FillWidth() })
				label := tr.SshSecretPassword()
				if prompt.Kind == "passphrase" {
					label = tr.SshSecretPassphrase()
				} else if prompt.Kind == "challenge" {
					label = tr.SshSecretChallenge()
				}
				t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
					lab := t.FieldLabel(ctx, label, u.LabelOptions{})
					input := t.Input(ctx, &d.sshAuth.value, u.FieldOptions{Label: label, Disabled: snapshot.Busy}).Password().AutoFocus().LabelledBy(lab)
					if d.sshAuth.value != snapshot.Value {
						controller.SetValue(d.sshAuth.value)
					}
					submitted = input.Submitted()
				})
			}
			if snapshot.Error != "" {
				d.sshAlert(ctx, snapshot.Error)
			}
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: snapshot.Busy}).Clicked() {
					controller.Answer(false)
				}
				label := tr.SshContinue()
				if prompt.Kind == "host-key" {
					label = tr.SshTrust()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: snapshot.Busy}).Clicked() {
					submitted = true
				}
			})
			if submitted && !snapshot.Busy {
				controller.Answer(true)
			}
		})
	})
}
func (d *desktop) sshAlert(ctx *n.Context, message string) {
	t := d.theme
	n.Column(ctx).FillWidth().Padding(8, 10).Gap(2).Radius(14).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Role(n.RoleAlert).Children(func() {
		n.Text(ctx, message).FontSize(t.UIFontSize).LineHeight(20 / t.UIFontSize).TextColor(t.Tokens.Color("destructive").Alpha(.9)).Balance()
	})
}

// projectSSHHosts authorizes only the remote bindings used by this operation.
func projectSSHHosts(project c.ProjectWithWorkspaces) []string {
	ids := []string{}
	if project.HostBindings != nil {
		for _, binding := range *project.HostBindings {
			if binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil {
				ids = append(ids, *binding.Host.ConnectionProfileID)
			}
		}
	}
	return ids
}
