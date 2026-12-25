package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sshSettingsView struct {
	providers                *sshProviderDialog
	service                  *sshServiceDialog
	targets                  []c.SSHTarget
	forwardHost, forwardPort string
	forwardLocal             string
	forwards                 []c.SSHPortForward
	hostPorts                *sshHostPorts
	dialog                   u.DialogState
	profile                  sshProfileForm
	mode, id, label          string
	message                  i18n.UserMessage
	loaded, busy             bool
}

func (d *desktop) sshSettingsAction(work func(context.Context) error) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.busy, s.message = true, i18n.UserMessage{}
	go func() {
		ctx := context.Background()
		err := work(ctx)
		targets, listErr := d.client.ListSSHTargets(ctx)
		mygo.RunOnMain(func() {
			s.busy, s.loaded = false, true
			if listErr == nil {
				s.targets = targets
				d.setSSHTargets(targets)
			}
			switch {
			case err == nil:
				s.mode = ""
				if listErr != nil {
					s.message = d.tr.ExplainError(listErr, "userErrors.ssh")
				}
			case s.mode == "":
				d.toastError(d.tr.ErrorTitlesSshHosts(), err, "userErrors.ssh")
			default: // The dialog that asked for it is still open.
				s.message = d.tr.ExplainError(err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) importSSHConfig() {
	d.sshSettingsAction(func(ctx context.Context) error {
		result, err := d.client.ImportSSHConfig(ctx, nil)
		if err == nil && len(result.Targets)+len(result.InUse) == 0 {
			mygo.RunOnMain(func() {
				d.toasts.Show(u.ToastInfo, d.tr.SshImportEmpty(), u.ToastOptions{Description: d.tr.SshImportEmptyDescription()})
			})
		}
		if err != nil || len(result.InUse) == 0 {
			return err
		}
		names := make([]string, len(result.InUse))
		for i, target := range result.InUse {
			names[i] = target.Label
		}
		mygo.RunOnMain(func() {
			d.toasts.Show(u.ToastWarning, d.tr.SshImportInUse(strings.Join(names, ", ")), u.ToastOptions{Description: d.tr.SshImportInUseDescription()})
		})
		return nil
	})
}

func (d *desktop) sshSettingsPage(ctx *n.Context) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	if !s.loaded && !s.busy {
		d.sshSettingsAction(func(context.Context) error { return nil })
	}
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		title := n.Text(ctx, tr.SettingsSectionsSsh()).Role(n.RoleHeading).Level(1).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2.5).LetterSpacing(-.05 * t.UIFontSize).FontWeight(600)
		if d.settings.reveal == "ssh-targets" {
			title.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollStart})
			d.settings.reveal = ""
		}
		n.Text(ctx, tr.SshDescription()).Wrap().MaxWidth(672).TextColor(t.Tokens.Color("muted-foreground"))
	})
	if s.message.Text != "" && s.mode == "" {
		d.failureNotice(ctx, "", s.message)
	}
	n.Column(ctx).FillWidth().Gap(10).Children(func() {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).PaddingX(4).Children(func() {
			n.Box(ctx).Size(12, 1).Background(t.Tokens.Color("edge-strong"))
			n.Text(ctx, tr.SshTargets()).Grow(1).Role(n.RoleHeading).Level(2).TextColor(t.Tokens.Color("muted-foreground"))
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshImport(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
				d.importSSHConfig()
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshAdd(), Disabled: s.busy}).Clicked() {
				s.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
			}
		})
		panel := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card"))
		panel.Children(func() {
			if len(s.targets) == 0 && !s.busy {
				n.Column(ctx).Padding(14, 20).Gap(4).Children(func() {
					n.Text(ctx, tr.SshEmpty()).Role(n.RoleHeading).Level(3)
					n.Text(ctx, tr.SshEmptyDescription()).Wrap().FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
			for i, target := range s.targets {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key(target.ID + "-edge"))
				}
				d.sshSettingsRow(ctx.Key(target.ID), target)
			}
		})
	})
	if s.mode != "" {
		d.sshSettingsDialog(ctx)
	}
	d.sshProfileDialog(ctx.Key("host-profile"), &s.profile, func(saved c.SSHTarget) {
		s.loaded = false
	})
}
func (d *desktop) sshStatusLabel(status string) string {
	switch status {
	case "connected":
		return d.tr.SshStatusConnected()
	case "connecting":
		return d.tr.SshStatusConnecting()
	case "error":
		return d.tr.SshStatusError()
	default:
		return d.tr.SshStatusDisconnected()
	}
}

// Show the current operation first, then the enabled key, then the latest result.
func sshKeyStatus(keys []c.SSHPasswordlessAuthorization) string {
	status := ""
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		if k.OperationID != nil {
			return k.Status
		}
		if k.Enabled {
			return k.Status
		}
		if status == "" {
			status = k.Status
		}
	}
	return status
}
func (d *desktop) sshSettingsRow(ctx *n.Context, target c.SSHTarget) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	state := d.sshAuth.connections[target.ID]
	status := d.sshStatusLabel(state.Status)
	action := tr.SshConnect()
	icon := "LinkOffIcon"
	connected := state.Status == "connected" || state.Status == "connecting"
	switch state.Status {
	case "connected":
		icon = "Link01Icon"
	case "connecting":
		icon = "Loading03Icon"
	}
	if connected {
		action = tr.SshDisconnect()
	}
	width, _ := ctx.Size()
	row := n.Column(ctx).FillWidth().Gap(12).Padding(14, settingRowPadding(width))
	if width >= 640 {
		row.Row().AlignItems(n.Center)
	}
	row.Children(func() {
		n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
			n.Row(ctx).Wrap().AlignItems(n.Center).Gap(8).Children(func() {
				n.Text(ctx, target.Label).Wrap().MinWidth(0).FontWeight(400).Role(n.RoleHeading).Level(3)
				t.Badge(ctx, u.BadgeOptions{Label: status, Variant: u.ButtonSecondary})
				if status := sshKeyStatus(d.sshAuth.keys[target.ID]); status != "" {
					t.Badge(ctx, u.BadgeOptions{Label: tr.SSHKeyLabel("status", status), Variant: u.ButtonSecondary})
				}
			})
			n.Text(ctx, sshAddress(target)).Wrap().FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
			d.sshHostFailureNote(ctx.Key("failure"), target.ID)
		})
		n.Row(ctx).Wrap().Shrink(0).Gap(4).Justify(n.End).AlignItems(n.Center).Children(func() {
			color := map[string]string{"connected": "success", "connecting": "warning-foreground", "error": "destructive"}[state.Status]
			if color == "" {
				color = "muted-foreground"
			}
			button := t.Button(ctx.Key(action), u.ButtonOptions{Label: action, Variant: u.ButtonGhost, Size: "icon", Disabled: s.busy, Children: func() {
				if state.Status == "connecting" {
					t.Spinner(ctx, status).TextColor(t.Tokens.Color(color)).AccessHidden(true)
				} else {
					n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(t.Tokens.Color(color)).AccessHidden(true)
				}
			}})
			if t.Tooltip(ctx, button, action).Clicked() {
				d.sshConnectionAction(target.ID, connected)
			}
			if d.sshHostAction(ctx, tr.SshPortForward(), "SshPortForwardIcon", u.ButtonGhost, s.busy) {
				s.mode, s.id, s.label, s.forwardHost, s.forwardPort = "forward", target.ID, target.Label, "127.0.0.1", "3000"
				s.forwards, s.forwardLocal, s.message = nil, "", i18n.UserMessage{}
				s.dialog = u.DialogState{}
				d.updateSSHForwards("", nil)
				d.loadSSHHostPorts(target.ID)
			}
			if d.sshHostAction(ctx, tr.SshHostAccounts(), "BotIcon", u.ButtonGhost, s.busy) {
				id := target.ID
				s.providers = &sshProviderDialog{host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}, fields: make(map[string]*sshBinaryField)}
				s.mode, s.id, s.label, s.message = "providers", id, target.Label, i18n.UserMessage{}
				s.dialog = u.DialogState{}
				d.sshProviderRequest(s.providers, "", nil)
			}
			if d.sshHostAction(ctx, tr.SshServiceTitle(), "ServerStack01Icon", u.ButtonGhost, s.busy) {
				d.openSSHService(target.ID, target.Label)
			}
			if d.sshHostAction(ctx, tr.SshPasswordlessManage(), "Key01Icon", u.ButtonGhost, s.busy) {
				s.profile.edit(target)
				s.profile.keyOnly = true
			}
			if d.sshHostAction(ctx, tr.SshEdit(), "Edit02Icon", u.ButtonGhost, s.busy || connected) {
				s.profile.edit(target)
			}
			if d.sshHostAction(ctx, tr.SshRemove(), "Delete02Icon", u.ButtonDestructiveGhost, s.busy || connected) {
				s.mode, s.id, s.label = "delete", target.ID, target.Label
				s.dialog = u.DialogState{}
				s.message = i18n.UserMessage{}
			}
		})
	})
}
func (d *desktop) sshHostAction(ctx *n.Context, label, icon string, variant u.ButtonVariant, disabled bool) bool {
	button := d.theme.Button(ctx.Key(label), u.ButtonOptions{Label: label, Variant: variant, Size: "icon", Disabled: disabled, Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true) }})
	return d.theme.Tooltip(ctx, button, label).Clicked()
}

// forgetHostChatSelections drops the model choices of a host that was removed.
func (d *desktop) forgetHostChatSelections(id string) {
	if d.preferences == nil {
		return
	}
	if _, saved := d.preferences.Current.HostChatSelections[id]; saved {
		d.preferences.Update(func(p *app.Preferences) { delete(p.HostChatSelections, id) })
	}
}

func (d *desktop) sshConnectionAction(id string, disconnect bool) {
	release := d.authorizeSSH([]string{id})
	go func() {
		var err error
		if disconnect {
			err = d.client.DisconnectSSH(context.Background(), id)
		} else {
			_, err = d.client.ConnectSSH(context.Background(), id)
		}
		shown := false
		if err != nil {
			// The host's row says why it could not connect. The event that tells
			// it so can arrive after this answer.
			states, _ := d.client.ListSSHConnections(context.Background())
			shown = slices.ContainsFunc(states, func(state c.SSHConnectionState) bool {
				return state.ConnectionProfileID == id && state.Error != nil
			})
		}
		mygo.RunOnMain(func() {
			release()
			if err != nil && !shown && !sshSignInCanceled(err) {
				title := d.tr.ErrorTitlesConnectHost(d.sshAuth.targets[id].Label)
				if disconnect {
					title = d.tr.ErrorTitlesDisconnectHost(d.sshAuth.targets[id].Label)
				}
				d.toastError(title, err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) sshSettingsDialog(ctx *n.Context) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	var title, desc string
	if s.mode == "forward" {
		title, desc = s.label+" · "+tr.SshPortForward(), tr.SshPortForwardDescription()
	}
	if s.mode == "providers" {
		title, desc = s.label+" · "+tr.SettingsProvidersTitle(), tr.SshHostAccountsDescription()
	}
	if s.mode == "service" {
		title, desc = s.label+" · "+tr.SshServiceTitle(), tr.SshServiceDescription()
	}
	if s.mode == "delete" {
		title, desc = tr.SshRemove(), tr.SshPasswordlessRemoveDescription(s.label)
	}
	open := true
	hasIndependentBody := s.mode == "providers"
	opts := u.DialogOptions{Title: title, Description: desc, Width: 640, Scrollable: !hasIndependentBody, FlushBody: hasIndependentBody, CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy }}
	t.DialogContent(ctx, &s.dialog, &open, opts, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .85)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, desc) })
		if s.mode == "providers" {
			d.sshProvidersBody(ctx, s.providers)
			return
		}
		if s.mode == "service" {
			d.sshServiceBody(ctx, s.service)
			return
		}
		submitted := false
		if s.mode == "forward" {
			n.Column(ctx).FillWidth().Gap(16).Children(func() {
				for _, f := range []struct {
					label string
					value *string
				}{{tr.SshRemoteHost(), &s.forwardHost}, {tr.SshRemotePort(), &s.forwardPort}, {tr.SshLocalPort(), &s.forwardLocal}} {
					n.Column(ctx.Key(f.label)).FillWidth().Gap(6).Children(func() {
						l := t.FieldLabel(ctx, f.label, u.LabelOptions{})
						input := t.Input(ctx, f.value, u.FieldOptions{Label: f.label, Disabled: s.busy}).LabelledBy(l)
						submitted = submitted || input.Submitted()
					})
				}
				for _, v := range s.forwards {
					if v.ConnectionProfileID != s.id {
						continue
					}
					n.Row(ctx.Key(v.ID)).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
						address := fmt.Sprintf("127.0.0.1:%d", v.LocalPort)
						n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
							n.Text(ctx, fmt.Sprintf("%s → %s:%d", address, v.RemoteHost, v.RemotePort)).Font(t.CodeFont).FontSize(t.CodeFontSize).Wrap()
							if v.Unavailable {
								t.FieldError(ctx, tr.SshForwardUnavailable(strconv.Itoa(v.LocalPort)))
							}
						})
						if v.Unavailable && d.sshHostAction(ctx, tr.SshForwardRetry(strconv.Itoa(v.LocalPort)), "Refresh01Icon", u.ButtonGhost, s.busy) {
							input := v.SSHForwardInput
							input.RequestedPort = v.LocalPort
							d.updateSSHForwards("sshForward.create", input)
						}
						if !v.Unavailable && d.sshHostAction(ctx, tr.ScriptsCopyPort(address), "Copy01Icon", u.ButtonGhost, false) {
							mygo.Clipboard.WriteText(address)
							d.toasts.Show(u.ToastSuccess, tr.ScriptsPortCopied(address), u.ToastOptions{})
						}
						if !v.Unavailable && d.sshHostAction(ctx, tr.ScriptsOpenPort(address), "Globe02Icon", u.ButtonGhost, false) {
							d.openChatDetailURL("http://" + address)
						}
						if t.Button(ctx, u.ButtonOptions{Label: tr.SshRemove(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
							d.updateSSHForwards("sshForward.remove", map[string]string{"id": v.ID})
						}
					})
				}
				d.sshHostPortsList(ctx.Key("host-ports"))
			})
		}
		if s.message.Text != "" {
			d.failureNotice(ctx, "", s.message)
		}
		t.DialogFooter(ctx).Children(func() {
			dismiss := tr.SshCancel()
			if s.mode == "forward" {
				dismiss = tr.CommonClose()
			}
			if t.Button(ctx, u.ButtonOptions{Label: dismiss, Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
				open = false
			}
			switch s.mode {
			case "forward":
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshForwardAdd(), Disabled: s.busy}).Clicked() || submitted {
					port, _ := strconv.Atoi(strings.TrimSpace(s.forwardPort))
					input := c.SSHForwardInput{ConnectionProfileID: s.id, RemoteHost: strings.TrimSpace(s.forwardHost), RemotePort: port, Saved: true}
					local := strings.TrimSpace(s.forwardLocal)
					var localErr error
					if local != "" {
						input.RequestedPort, localErr = strconv.Atoi(local)
					}
					raw, _ := json.Marshal(input)
					if _, err := c.ParseSSHForwardInput(raw); err != nil || localErr != nil || local != "" && input.RequestedPort == 0 {
						s.message = i18n.UserMessage{Text: tr.SshForwardInvalid()}
					} else {
						d.updateSSHForwards("sshForward.create", input)
					}
				}
			case "delete":
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshRemove(), Variant: u.ButtonDestructive, Disabled: s.busy}).Clicked() {
					id := s.id
					d.sshSettingsAction(func(ctx context.Context) error {
						_, err := d.client.RemoveSSHTarget(ctx, id)
						if err == nil {
							mygo.RunOnMain(func() { d.forgetHostChatSelections(id) })
						}
						return err
					})
				}
			}
		})
	})
	if !open {
		s.mode = ""
		s.message = i18n.UserMessage{}
	}
}
func (d *desktop) updateSSHForwards(method string, input any) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.busy, s.message = true, i18n.UserMessage{}
	release := d.authorizeSSH([]string{s.id})
	go func() {
		ctx := context.Background()
		var err error
		if method != "" {
			err = d.client.Request(ctx, method, input, nil)
		}
		var rows []c.SSHPortForward
		if err == nil {
			err = d.client.Request(ctx, "sshForward.list", struct{}{}, &rows)
		}
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			if err == nil {
				s.forwards = rows
			} else if !sshSignInCanceled(err) {
				s.message = d.tr.ExplainError(err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}
