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
	menus                    map[string]*u.ContextMenuState // By the computer.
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

// importSSHConfig adds the hosts that the SSH config names, and then calls done.
func (d *desktop) importSSHConfig(done func()) {
	d.sshSettingsAction(func(ctx context.Context) error {
		result, err := d.client.ImportSSHConfig(ctx, nil)
		if err == nil {
			mygo.RunOnMain(func() {
				if len(result.Targets)+len(result.InUse) == 0 {
					d.toasts.Show(u.ToastInfo, d.tr.SshImportEmpty(), u.ToastOptions{Description: d.tr.SshImportEmptyDescription()})
				} else {
					done()
				}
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

// sshConnectionLabel is sshStatusLabel that also tells a lost connection, which
// is being tried again, from a first one.
func (d *desktop) sshConnectionLabel(state c.SSHConnectionState) string {
	if state.Recovering {
		return d.tr.SshStatusReconnecting()
	}
	return d.sshStatusLabel(state.Status)
}

// remoteHostDescription tells a host's connection where only its icon marks it
// as remote. Only a host reached with SSH is named so.
func (d *desktop) remoteHostDescription(id string) string {
	label := d.sshConnectionLabel(d.sshAuth.connections[id])
	if d.sshAuth.targets[id].Computer != nil {
		return label
	}
	return "SSH · " + label
}

// remoteComputerStatus tells how a computer can be reached now, and the color of
// that state. Of one with SSH, nothing is known until it is connected.
func (d *desktop) remoteComputerStatus(target c.SSHTarget) (string, string) {
	tr, connection := d.tr, d.sshAuth.connections[target.ID]
	state := connection.Status
	if color := map[string]string{"connected": "success", "connecting": "warning-foreground", "error": "destructive"}[state]; color != "" {
		return d.sshConnectionLabel(connection), color
	}
	if target.Computer == nil {
		return d.sshStatusLabel(state), "faint-foreground"
	}
	i := slices.IndexFunc(d.remote.computers, func(status c.PairedComputerStatus) bool { return status.ID == target.ID })
	switch {
	case i >= 0 && d.remote.computers[i].Online:
		return tr.RemoteControlOnline(), "success"
	case i >= 0 && d.remote.computers[i].LastSeenAt != "":
		return tr.RemoteControlOfflineSince(d.remoteTime(d.remote.computers[i].LastSeenAt)), "faint-foreground"
	}
	return tr.RemoteControlOffline(), "faint-foreground"
}

// remoteComputerRow shows a computer that this one can connect to.
func (d *desktop) remoteComputerRow(ctx *n.Context, target c.SSHTarget) {
	s, tr := &d.settings.ssh, d.tr
	status, color := d.remoteComputerStatus(target)
	address := ""
	if target.Computer == nil {
		address = sshAddress(target)
	}
	state := d.sshAuth.connections[target.ID].Status
	connected := state == "connected" || state == "connecting"
	d.remoteRow(ctx, d.hostIcon(target.ID), target.Label, status, color, address, func() {
		label := tr.SshConnect()
		if connected {
			label = tr.SshDisconnect()
		}
		if d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: s.busy}).Clicked() {
			d.sshConnectionAction(target.ID, connected)
		}
		d.remoteComputerMenu(ctx, target, connected)
	}, func() { d.sshHostFailureNote(ctx.Key("failure"), target.ID) })
}

// remoteComputerMenu has what is needed rarely. Most of it needs the rights that
// only a sign-in through SSH gives.
func (d *desktop) remoteComputerMenu(ctx *n.Context, target c.SSHTarget, connected bool) {
	s, t, tr := &d.settings.ssh, d.theme, d.tr
	if s.menus == nil {
		s.menus = map[string]*u.ContextMenuState{}
	}
	menu := s.menus[target.ID]
	if menu == nil {
		menu = &u.ContextMenuState{AlignEnd: true}
		s.menus[target.ID] = menu
	}
	remove := u.ContextMenuAction{ID: "remove", Label: tr.SshRemove(), Icon: "Delete02Icon", Destructive: true}
	actions := []u.ContextMenuAction{remove}
	if target.Computer == nil {
		remove.Disabled = connected
		actions = []u.ContextMenuAction{
			{ID: "edit", Label: tr.SshEdit(), Icon: "Edit02Icon", Disabled: connected},
			{ID: "providers", Label: tr.SshHostAccounts(), Icon: "BotIcon"},
			{ID: "service", Label: tr.SshServiceTitle(), Icon: "ServerStack01Icon"},
			{ID: "forward", Label: tr.SshPortForward(), Icon: "SshPortForwardIcon"},
			{ID: "key", Label: tr.SshPasswordlessManage(), Icon: "Key01Icon"},
			{}, remove,
		}
	}
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.CommonMoreActions(), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Disabled: s.busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
	}})
	action := t.ContextMenu(ctx, menu, trigger, actions)
	if action == "remove" && target.Computer != nil {
		d.askRemoteRemoval(remoteRemoval{id: target.ID, name: target.Label, computer: true})
		return
	}
	switch action {
	case "edit":
		s.profile.edit(target)
	case "key":
		s.profile.edit(target)
		s.profile.keyOnly = true
	case "service":
		d.openSSHService(target.ID, target.Label)
	case "remove":
		s.mode, s.id, s.label, s.message, s.dialog = "delete", target.ID, target.Label, i18n.UserMessage{}, u.DialogState{}
	case "forward":
		s.mode, s.id, s.label, s.forwardHost, s.forwardPort = "forward", target.ID, target.Label, "127.0.0.1", "3000"
		s.forwards, s.forwardLocal, s.message, s.dialog = nil, "", i18n.UserMessage{}, u.DialogState{}
		d.updateSSHForwards("", nil)
		d.loadSSHHostPorts(target.ID)
	case "providers":
		id := target.ID
		s.providers = &sshProviderDialog{host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}, fields: make(map[string]*sshBinaryField)}
		s.mode, s.id, s.label, s.message, s.dialog = "providers", id, target.Label, i18n.UserMessage{}, u.DialogState{}
		d.sshProviderRequest(s.providers, "", nil)
	}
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
