package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sshProfileForm struct {
	dialog                                         u.DialogState
	original                                       c.SSHTarget
	configurationRequested                         bool
	selectedKey                                    c.SSHPasswordlessAuthorization
	keyOnly, keyInitialized, revoke                bool
	key                                            n.CheckState
	confirm                                        u.DialogState
	open, busy, fromConfig                         bool
	id, label, host, user, port, identity, message string
}

func (s *sshProfileForm) edit(target c.SSHTarget) {
	*s = sshProfileForm{original: target, open: true, id: target.ID, label: target.Label, host: target.Host, user: target.Username, port: strconv.Itoa(target.Port), fromConfig: target.Source == "ssh-config"}
	if target.IdentityFile != nil {
		s.identity = *target.IdentityFile
	}
}
func (d *desktop) sshProfileDialog(ctx *n.Context, s *sshProfileForm, onSaved func(c.SSHTarget)) {
	t, tr := d.theme, d.tr
	title, desc := tr.SshAdd(), tr.SshProfileDescription()
	if s.id != "" {
		title = tr.SshEdit()
	}
	if s.fromConfig {
		desc = tr.SshConfigDescription()
	}
	if !s.open {
		return
	}
	keys := d.sshAuth.keys[s.id]
	enabled := false
	var operation *string
	for _, key := range keys {
		enabled = enabled || key.Enabled
		if key.OperationID != nil {
			operation = key.OperationID
		}
	}

	if !s.keyInitialized && (s.id == "" || d.sshAuth.keys != nil) {
		s.keyInitialized = true

		if enabled {
			s.key = n.CheckOn
		}
	}
	if s.keyOnly {
		title = tr.SshPasswordlessManage()
		desc = s.user + "@" + s.host + ":" + s.port
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: title, Description: desc, Width: 640, Scrollable: true, CloseLabel: tr.SshCancel(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .85)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, desc) })
		submitted := false

		n.Column(ctx).FillWidth().Gap(16).Children(func() {
			if !s.keyOnly {
				for _, field := range []struct {
					label    string
					value    *string
					disabled bool
				}{{tr.SshLabel(), &s.label, false}, {tr.SshHost(), &s.host, s.fromConfig}, {tr.SshUsername(), &s.user, s.fromConfig}, {tr.SshPort(), &s.port, s.fromConfig}, {tr.SshIdentity(), &s.identity, s.fromConfig}} {
					t.Field(ctx.Key(field.label), u.FieldLayoutOptions{}).Children(func() {
						l := t.FieldLabel(ctx, field.label, u.LabelOptions{})
						options := u.FieldOptions{Label: field.label, Disabled: s.busy || field.disabled}
						var input n.Element
						if field.value == &s.port {
							input = t.NumberInput(ctx, field.value, u.NumberFieldOptions{FieldOptions: options, Min: 1, Max: 65535, Step: 1})
						} else {
							input = t.Input(ctx, field.value, options)
						}
						input.LabelledBy(l)
						if field.value == &s.label {
							input.AutoFocus()
						}
						submitted = submitted || input.Submitted()
					})
				}
			}
			n.Row(ctx).FillWidth().AlignItems(n.Start).Gap(10).Children(func() {
				before := s.key
				control := t.Checkbox(ctx, &s.key, u.CheckboxOptions{Label: tr.SshPasswordlessLabel(), Disabled: s.busy || !s.keyInitialized})
				if before != s.key && s.key == n.CheckOn {
					s.configurationRequested = true
				}
				n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Children(func() {
					lab := t.FieldLabel(ctx, tr.SshPasswordlessLabel(), u.LabelOptions{})
					control.LabelledBy(lab)
					t.FieldDescription(ctx, tr.SshPasswordlessDescription()).Wrap()
				})
			})
			for _, key := range keys {
				n.Column(ctx.Key(key.ID)).FillWidth().Gap(8).Children(func() {
					n.Row(ctx).Children(func() {
						t.Badge(ctx, u.BadgeOptions{Label: tr.SSHKeyLabel("status", key.Status), Variant: u.ButtonSecondary})
					})
					t.FieldDescription(ctx, key.Username+"@"+key.Host+":"+strconv.Itoa(key.Port)).Wrap()
					if key.Fingerprint != nil {
						t.FieldDescription(ctx, *key.Fingerprint).Wrap()
					}
					if key.Phase != nil {
						n.Text(ctx, tr.SSHKeyLabel("phase", *key.Phase)).Role(n.RoleStatus)
					}
					if key.RemoteMayContainKey && key.Status != "configured" {
						t.FieldDescription(ctx, tr.SshPasswordlessRemoteWarning()).Wrap()
					}
					if key.Error != nil {
						d.sshAlert(ctx, tr.UserError(&c.RuntimeError{Code: key.Error.Code, Message: key.Error.Message}, "userErrors.ssh"))
					}
					if t.Button(ctx, u.ButtonOptions{Label: tr.SshPasswordlessRevoke(), Variant: u.ButtonDestructiveGhost, Size: "sm", Disabled: s.busy}).Clicked() {
						s.selectedKey = key
						s.revoke = true
						s.confirm = u.DialogState{}
					}
				})
			}
		})

		if s.message != "" {
			d.sshAlert(ctx, s.message)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: s.busy && operation == nil}).Clicked() {
				if s.busy && operation != nil {
					id := *operation
					go func() {
						_ = d.client.Request(context.Background(), "sshPasswordless.cancel", map[string]string{"id": id}, nil)
					}()
				} else {
					s.open = false
				}
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshSave(), Disabled: s.busy}).Clicked() || submitted {
				if s.keyOnly {
					if (s.key == n.CheckOn) == enabled && (s.key != n.CheckOn || !s.configurationRequested) {
						s.open = false
					} else {
						d.changeSSHKey(s, keyAction(s.key), func() { s.open = false })
					}
				} else {
					d.saveSSHProfile(s, onSaved)
				}
			}
		})
	})
	if s.revoke {
		key := s.selectedKey
		host := key.Username + "@" + key.Host + ":" + strconv.Itoa(key.Port)
		t.DialogContent(ctx.Key("confirm-revoke"), &s.confirm, &s.revoke, u.DialogOptions{Title: tr.SshPasswordlessRevoke(), Description: tr.SshPasswordlessRevokeDescription(host), Width: 640, CloseLabel: tr.SshCancel(), Scrollable: true}, func(panel n.Element) {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, tr.SshPasswordlessRevoke())
				t.DialogDescription(ctx, tr.SshPasswordlessRevokeDescription(host))
			})
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline}).Clicked() {
					s.revoke = false
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshPasswordlessRevoke(), Variant: u.ButtonDestructive}).Clicked() {
					s.revoke = false
					d.changeSSHKey(s, "revoke", func() { s.keyInitialized = false; s.key = n.CheckOff })
				}
			})
		})
	}

}
func (d *desktop) saveSSHProfile(s *sshProfileForm, onSaved func(c.SSHTarget)) {
	tr := d.tr
	if s.busy {
		return
	}
	id := s.id
	port, _ := strconv.Atoi(strings.TrimSpace(s.port))
	fields := c.SSHTargetFields{Label: strings.TrimSpace(s.label), Username: strings.TrimSpace(s.user), Host: strings.TrimSpace(s.host), Port: port, Source: "manual"}
	if v := strings.TrimSpace(s.identity); v != "" {
		fields.IdentityFile = &v
	}
	raw, _ := json.Marshal(fields)
	if _, err := c.ParseSSHTargetCreate(raw); err != nil {
		s.message = tr.SshInvalid()
		return
	}
	patch := c.SSHTargetUpdate{Label: &fields.Label}
	if !s.fromConfig {
		identity := strings.TrimSpace(s.identity)
		patch.Host, patch.Port, patch.Username, patch.IdentityFile = &fields.Host, &fields.Port, &fields.Username, &identity
	}
	s.busy = true
	d.runCloseWork(func() {
		var saved *c.SSHTarget
		var err error
		if id == "" {
			saved, err = d.client.AddSSHTarget(context.Background(), fields)
		} else {
			saved, err = d.client.UpdateSSHTarget(context.Background(), id, patch)
		}
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				s.message = tr.UserError(err, "userErrors.ssh")
			} else {
				changed := s.original.Host != saved.Host || s.original.Username != saved.Username || s.original.Port != saved.Port
				s.original = *saved
				s.id = saved.ID
				d.settings.ssh.loaded = false
				if state := d.projectAdd; state != nil && &state.remote.profile == s {
					d.loadProjectAddHosts(state)
				}
				finish := func() { s.open = false; onSaved(*saved) }
				enabled := false
				for _, key := range d.sshAuth.keys[s.id] {
					enabled = enabled || key.Enabled
				}
				if (s.key == n.CheckOn) != enabled || s.key == n.CheckOn && (changed || s.configurationRequested) {
					d.changeSSHKey(s, keyAction(s.key), finish)
				} else {
					finish()
				}
			}
			d.window.Invalidate()
		})
	})
}

func keyAction(state n.CheckState) string {
	if state == n.CheckOn {
		return "configure"
	}
	return "disable"
}
func (d *desktop) changeSSHKey(s *sshProfileForm, action string, done func()) {
	id := s.id
	input := c.SSHPasswordlessAction{ID: id}
	if action == "revoke" {
		input.AuthorizationID = s.selectedKey.ID
	}
	s.busy = true
	s.message = ""
	release := d.authorizeSSH([]string{id})
	go func() {
		err := d.client.Request(context.Background(), "sshPasswordless."+action, input, nil)
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if err != nil {
				s.message = d.tr.UserError(err, "userErrors.ssh")
			} else {
				done()
			}
			d.window.Invalidate()
		})
	}()
}
