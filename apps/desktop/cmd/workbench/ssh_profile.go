package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sshProfileForm struct {
	dialog                                      u.DialogState
	original                                    c.SSHTarget
	configurationRequested                      bool
	selectedKey                                 c.SSHPasswordlessAuthorization
	keyOnly, keyInitialized, revoke             bool
	key                                         n.CheckState
	advanced                                    bool
	advancedDisclosure                          u.DisclosureState
	confirm                                     u.DialogState
	open, busy, fromConfig                      bool
	id, label, host, user, port, identity, jump string
	message                                     i18n.UserMessage
}

type sshProfileField struct {
	label    string
	value    *string
	disabled bool
}

func (s *sshProfileForm) edit(target c.SSHTarget) {
	*s = sshProfileForm{original: target, open: true, id: target.ID, label: target.Label, host: target.Host, user: target.Username, port: strconv.Itoa(target.Port), fromConfig: target.Source == "ssh-config"}
	if target.IdentityFile != nil {
		s.identity = *target.IdentityFile
	}
	if target.ProxyJump != nil {
		s.jump = *target.ProxyJump
	}
	s.advanced = s.identity != "" || s.jump != ""
}
func (s *sshProfileForm) askRevoke(key c.SSHPasswordlessAuthorization) {
	s.selectedKey, s.revoke, s.confirm = key, true, u.DialogState{}
}
func sshKeyAccount(key c.SSHPasswordlessAuthorization) string {
	return key.Username + "@" + key.Host + ":" + strconv.Itoa(key.Port)
}

// sshProfileDialog edits a host that is there already, or only its key. New ones
// are described in remoteJoinDialog.
func (d *desktop) sshProfileDialog(ctx *n.Context, s *sshProfileForm, onSaved func(c.SSHTarget)) {
	t, tr := d.theme, d.tr
	title, desc := tr.SshEdit(), tr.SshProfileDescription()
	if s.fromConfig {
		desc = tr.SshConfigDescription()
	}
	if !s.open {
		return
	}
	if s.keyOnly {
		title = tr.SshPasswordlessManage()
		desc = s.user + "@" + s.host + ":" + s.port
	}
	t.DialogContent(ctx, &s.dialog, &s.open, u.DialogOptions{Title: title, Description: desc, Width: 640, Scrollable: true, CloseLabel: tr.SshCancel(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .85)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, desc) })
		d.sshProfileBody(ctx, s, onSaved)
	})
	if s.revoke {
		host := sshKeyAccount(s.selectedKey)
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

// sshProfileBody is the content of a dialog with the form, down to its buttons.
func (d *desktop) sshProfileBody(ctx *n.Context, s *sshProfileForm, onSaved func(c.SSHTarget)) {
	t, tr := d.theme, d.tr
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
	width, _ := ctx.Size()
	submitted := false
	fields := func(fields []sshProfileField) {
		for _, field := range fields {
			t.Field(ctx.Key(field.label), u.FieldLayoutOptions{}).Children(func() {
				l := t.FieldLabel(ctx, field.label, u.LabelOptions{})
				options := u.FieldOptions{Label: field.label, Disabled: s.busy || field.disabled}
				if field.value == &s.jump {
					options.Placeholder = "user@host:port"
				}
				var input n.Element
				if field.value == &s.port {
					input = t.NumberInput(ctx, field.value, u.NumberFieldOptions{FieldOptions: options, Min: 1, Max: 65535, Step: 1})
				} else if field.value == &s.identity {
					n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
						input = t.Input(ctx, field.value, options).Grow(1).MinWidth(0)
						if d.sshHostAction(ctx, tr.SshChooseIdentity(), "FolderOpenIcon", u.ButtonOutline, options.Disabled) {
							d.chooseSSHIdentity(s)
						}
					})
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

	n.Column(ctx).FillWidth().Gap(16).Children(func() {
		if !s.keyOnly {
			fields([]sshProfileField{{tr.SshLabel(), &s.label, false}, {tr.SshHost(), &s.host, s.fromConfig}, {tr.SshUsername(), &s.user, s.fromConfig}, {tr.SshPort(), &s.port, s.fromConfig}})
		}
		n.Row(ctx.Key("passwordless")).FillWidth().AlignItems(n.Start).Gap(10).Children(func() {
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
				account, fingerprint := sshKeyAccount(key), ""
				if key.Fingerprint != nil {
					fingerprint = *key.Fingerprint
				}
				if account == sshAddress(s.original) {
					account = ""
				}
				d.sshKeyBlock(ctx, account, fingerprint, func() {
					status := tr.SSHKeyLabel("status", key.Status)
					if key.Phase != nil {
						status = tr.SSHKeyLabel("phase", *key.Phase)
					}
					n.Text(ctx, status).Grow(1).MinWidth(0).SingleLine().FontWeight(500).Role(n.RoleStatus)
					// The footer has room for the one key a host normally has.
					if len(keys) > 1 && t.Button(ctx, u.ButtonOptions{Label: tr.SshPasswordlessRevoke(), Variant: u.ButtonDestructiveGhost, Size: "xs", Disabled: s.busy}).Clicked() {
						s.askRevoke(key)
					}
				})
				if key.RemoteMayContainKey && key.Status != "configured" && key.OperationID == nil {
					t.FieldDescription(ctx, tr.SshPasswordlessRemoteWarning()).Wrap()
				}
				if key.Error != nil && s.message.Text == "" {
					d.errorNotice(ctx, &c.RuntimeError{Code: key.Error.Code, Message: key.Error.Message}, "userErrors.ssh")
				}
			})
		}
		if !s.keyOnly {
			n.Column(ctx.Key("advanced")).FillWidth().Children(func() {
				t.DisclosureButton(ctx, tr.SshAdvanced(), &s.advanced)
				t.Disclosure(ctx, &s.advancedDisclosure, s.advanced, func() {
					n.Column(ctx).FillWidth().Gap(16).Padding(8, 0, 0, 0).Children(func() {
						fields([]sshProfileField{{tr.SshIdentity(), &s.identity, s.fromConfig}, {tr.SshJump(), &s.jump, s.fromConfig}})
					})
				})
			})
		}
	})

	if s.message.Text != "" {
		d.failureNotice(ctx, "", s.message)
	}
	t.DialogFooter(ctx).Children(func() {
		if len(keys) == 1 {
			revoke := t.Button(ctx, u.ButtonOptions{Label: tr.SshPasswordlessRevoke(), Variant: u.ButtonDestructiveGhost, Disabled: s.busy})
			if revoke.Clicked() {
				s.askRevoke(keys[0])
			}
			if width >= 640 {
				n.Box(ctx).Grow(1).AccessHidden(true)
			} else {
				revoke.AlignSelf(n.Start)
			}
		}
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
		save := tr.SshSave()
		if s.id == "" {
			save = tr.CommonAdd()
		}
		if t.Button(ctx, u.ButtonOptions{Label: save, Disabled: s.busy}).Clicked() || submitted {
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
}

// chooseSSHIdentity picks a key file, starting where OpenSSH keeps them.
func (d *desktop) chooseSSHIdentity(s *sshProfileForm) {
	go func() {
		options := mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.SshChooseIdentity(), ShowHiddenFiles: true}
		if home, err := os.UserHomeDir(); err == nil {
			options.DefaultPath = filepath.Join(home, ".ssh")
		}
		paths, err := mygo.Dialog.Open(options)
		mygo.RunOnMain(func() {
			if err != nil {
				s.message = d.tr.ExplainError(err, "userErrors.ssh")
			} else if len(paths) == 1 {
				s.identity = paths[0]
			}
			d.window.Invalidate()
		})
	}()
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
	if v := strings.TrimSpace(s.jump); v != "" {
		fields.ProxyJump = &v
	}
	raw, _ := json.Marshal(fields)
	if _, err := c.ParseSSHTargetCreate(raw); err != nil {
		s.message = i18n.UserMessage{Text: tr.SshInvalid()}
		return
	}
	patch := c.SSHTargetUpdate{Label: &fields.Label}
	if !s.fromConfig {
		identity := strings.TrimSpace(s.identity)
		jump := strings.TrimSpace(s.jump)
		patch.Host, patch.Port, patch.Username, patch.IdentityFile, patch.ProxyJump = &fields.Host, &fields.Port, &fields.Username, &identity, &jump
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
				s.message = tr.ExplainError(err, "userErrors.ssh")
			} else {
				changed := s.original.Host != saved.Host || s.original.Username != saved.Username || s.original.Port != saved.Port
				s.original = *saved
				s.id = saved.ID
				d.settings.ssh.loaded = false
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
	s.message = i18n.UserMessage{}
	release := d.authorizeSSH([]string{id})
	go func() {
		err := d.client.Request(context.Background(), "sshPasswordless."+action, input, nil)
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if err == nil {
				done()
			} else if !sshSignInCanceled(err) {
				s.message = d.tr.ExplainError(err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}
