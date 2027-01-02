package main

import (
	"context"
	"errors"
	"log"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/qrcode"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/shared/devicelink"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

// remoteControlView is what the window knows about the control between computers.
type remoteControlView struct {
	state     c.RemoteControlState
	computers []c.PairedComputerStatus
	loaded    bool
	reading   bool // One read runs at a time,
	again     bool // and a request during one runs another after it.
	pairing   remotePairingDialog
	join      remoteJoinDialog
}

// remotePairingDialog lets another device control this computer.
type remotePairingDialog struct {
	open, busy bool
	dialog     u.DialogState
	// device is what connects: pairPhone, also if empty, or pairComputer.
	device string
	// typing shows a phone that cannot scan a code to type.
	typing bool
	// picture is the QR code of pictured, drawn once.
	picture  *n.SVG
	pictured string
	// shown is the last pairing, which stays visible while the dialog leaves.
	shown   *c.RemoteControlPairing
	failure i18n.UserMessage
}

// remoteJoinDialog adds another computer, with a pairing code or with SSH.
type remoteJoinDialog struct {
	open, busy bool
	dialog     u.DialogState
	method     string // joinWithCode, also if empty, or joinWithSSH.
	ssh        sshProfileForm
	code       string
	// notFound asks for the address, which is only needed then.
	notFound bool
	address  string
	// attempt numbers the tries, so that a late answer changes nothing.
	attempt int
	failure i18n.UserMessage
	joined  *c.SSHTarget
	// added gets the computer, or one without an ID if several came from the SSH
	// config. Without it, the dialog offers to add a Project.
	added func(c.SSHTarget)
}

// The devices that the dialog offers, in this order. A phone scans a QR code.
const (
	pairPhone    = "phone"
	pairComputer = "computer"
)

// The ways to add a computer, in the order in which the dialog offers them.
const (
	joinWithCode = "code"
	joinWithSSH  = "ssh"
)

// remoteControlSettings is the state of the settings page.
type remoteControlSettings struct {
	name    string
	editing bool
	saving  bool
	checked time.Time
	// removing asks before a device or a computer is removed.
	removing       bool
	removal        remoteRemoval
	removalBusy    bool
	removalFailure i18n.UserMessage
	dialog         u.DialogState
}

type remoteRemoval struct {
	id, name string
	computer bool
}

// remoteComputersInterval is how often the open page asks which computers are online.
const remoteComputersInterval = 20 * time.Second

// loadRemoteControl reads the state of remote control and of the paired computers.
func (d *desktop) loadRemoteControl() {
	v := &d.remote
	if v.reading {
		v.again = true
		return
	}
	v.reading = true
	go func() {
		ctx := context.Background()
		state, err := d.client.RemoteControl(ctx)
		mygo.RunOnMain(func() {
			if err == nil {
				d.applyRemoteControl(state)
			}
		})
		var computers []c.PairedComputerStatus
		if err == nil {
			computers, err = d.client.PairedComputers(ctx)
		}
		mygo.RunOnMain(func() {
			v.reading = false
			if err == nil {
				v.computers = computers
			}
			if v.again {
				v.again = false
				d.loadRemoteControl()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) applyRemoteControl(state c.RemoteControlState) {
	v := &d.remote
	if v.loaded {
		for _, device := range state.Devices {
			// Whoever sits here learns of it, also if somebody else allowed it.
			if !slices.ContainsFunc(v.state.Devices, func(known c.RemoteControlDevice) bool { return known.ID == device.ID }) {
				d.toasts.Show(u.ToastSuccess, d.tr.RemoteControlDeviceAdded(device.Name), u.ToastOptions{})
			}
		}
	}
	v.state, v.loaded = state, true
	if p := &v.pairing; p.open && !p.busy {
		if state.Pairing != nil {
			p.shown = state.Pairing
		} else {
			p.open = false // It was allowed, refused or given up.
		}
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

// remoteTime tells the day of something, and the time if it was today or yesterday.
func (d *desktop) remoteTime(value string) string {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return ""
	}
	day := skillUsedAgo(d.tr.Locale, at, time.Now())
	if time.Since(at) < 24*time.Hour {
		day += " " + intl.FormatDate(d.tr.Locale, at.Local(), intl.DateOptions{Time: intl.ShortStyle})
	}
	return day
}

func (d *desktop) remoteControlPage(ctx *n.Context, width float32) {
	s, v, t, tr := &d.settings.remote, &d.remote, d.theme, d.tr
	hosts := &d.settings.ssh
	d.settingsPageTitle(ctx, tr.SettingsSectionsRemote(), "remote-control")
	if d.settings.open {
		if !hosts.loaded && !hosts.busy {
			d.sshSettingsAction(func(context.Context) error { return nil })
		}
		if s.checked.IsZero() {
			s.checked = ctx.Now()
		} else if ctx.Now().Sub(s.checked) >= remoteComputersInterval {
			s.checked = ctx.Now()
			d.loadRemoteControl()
		}
		ctx.After(remoteComputersInterval)
	}
	if hosts.message.Text != "" && hosts.mode == "" {
		d.failureNotice(ctx, "", hosts.message)
	}
	d.settingsGroupCard(ctx, tr.RemoteControlComputers(), func() {
		if d.remoteAddButton(ctx, tr.RemoteControlAddComputer()) {
			d.openRemoteJoin(nil)
		}
	}, func() {
		if len(hosts.targets) == 0 {
			d.settingsEmptyRow(ctx, tr.RemoteControlNoComputers(), width)
		}
		for i, target := range hosts.targets {
			if i > 0 {
				t.Separator(ctx.Key(target.ID+"-edge"), false, true)
			}
			d.remoteComputerRow(ctx.Key(target.ID), target)
		}
	})
	d.settingsGroupCard(ctx, tr.RemoteControlDevices(), func() {
		if d.remoteAddButton(ctx, tr.RemoteControlPair()) {
			d.startRemotePairing()
		}
	}, func() {
		notice := ""
		if v.state.Enabled && v.state.RelayFailed {
			notice = tr.RemoteControlUnreachable()
		}
		d.settingRow(ctx, settingRow{id: "remote-allow", label: tr.RemoteControlAllow(), description: tr.RemoteControlAllowDescription(), error: notice, inlineControl: true, control: func(ctx *n.Context) {
			enabled := v.state.Enabled
			if t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.RemoteControlAllow(), Disabled: s.saving}); enabled != v.state.Enabled {
				d.updateRemoteControl(c.RemoteControlUpdate{Enabled: &enabled})
			}
		}}, width)
		if !v.state.Enabled {
			return
		}
		t.Separator(ctx, false, true)
		d.settingRow(ctx, settingRow{id: "remote-name", label: tr.RemoteControlName(), control: d.remoteNameField}, width)
		t.Separator(ctx, false, true)
		if len(v.state.Devices) == 0 {
			d.settingsEmptyRow(ctx, tr.RemoteControlNoDevices(), width)
		}
		for i, device := range v.state.Devices {
			if i > 0 {
				t.Separator(ctx.Key(device.ID+"-edge"), false, true)
			}
			status, color := tr.RemoteControlNeverConnected(), "faint-foreground"
			if device.Connected {
				status, color = tr.SshStatusConnected(), "success"
			} else if device.LastSeenAt != "" {
				status = tr.RemoteControlLastConnected(d.remoteTime(device.LastSeenAt))
			}
			d.remoteRow(ctx.Key(device.ID), remoteDeviceIcon(device.Kind), device.Name, status, color, "", func() {
				if d.settingButton(ctx, u.ButtonOptions{Label: tr.SshRemove(), Variant: u.ButtonOutline, Size: "sm", Disabled: s.removalBusy}).Clicked() {
					d.askRemoteRemoval(remoteRemoval{id: device.ID, name: device.Name})
				}
			}, nil)
		}
	})
	d.remoteRemovalDialog(ctx.Key("remote-removal"))
	if hosts.mode != "" {
		d.sshSettingsDialog(ctx)
	}
	d.sshProfileDialog(ctx.Key("host-profile"), &hosts.profile, func(c.SSHTarget) { hosts.loaded = false })
}

// remoteAddButton is the button at the end of a group's title.
func (d *desktop) remoteAddButton(ctx *n.Context, label string) bool {
	return d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14).AccessHidden(true)
		n.Text(ctx, label)
	}}).Clicked()
}

// remoteRow shows a device or a computer: its name, its state with the color of
// that, maybe its address, and its buttons. note may say more below.
func (d *desktop) remoteRow(ctx *n.Context, icon, name, status, color, address string, buttons, note func()) {
	t := d.theme
	width, _ := ctx.Size()
	n.Row(ctx).FillWidth().Padding(12, settingRowPadding(width)).Gap(12).AlignItems(n.Center).Role(n.RoleGroup).Label(name).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(20, 20).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, name).FillWidth().SingleLine().FontWeight(400).Role(n.RoleHeading).Level(3)
			n.Row(ctx).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Size(6, 6).Shrink(0).Radius(3).Background(t.Tokens.Color(color)).AccessHidden(true)
				if address != "" {
					status += " · " + address
				}
				n.Text(ctx, status).Grow(1).Width(0).SingleLine().FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
			})
			if note != nil {
				note()
			}
		})
		n.Row(ctx).Shrink(0).Gap(4).AlignItems(n.Center).Children(buttons)
	})
}

func (d *desktop) askRemoteRemoval(entry remoteRemoval) {
	s := &d.settings.remote
	s.removing, s.removal, s.removalFailure, s.dialog = true, entry, i18n.UserMessage{}, u.DialogState{}
}

// remoteNameField edits the name that other devices show for this computer.
func (d *desktop) remoteNameField(ctx *n.Context) {
	s := &d.settings.remote
	if !s.editing && !s.saving {
		s.name = d.remote.state.Name
	}
	owner := n.Box(ctx).TabStop(false).Width(settingsControlWidth).MaxWidthPercent(100)
	owner.Children(func() {
		input := d.theme.Input(ctx, &s.name, u.FieldOptions{Label: d.tr.RemoteControlName()}).MaxLength(64)
		submitted := input.Submitted()
		switch {
		case input.Shortcut(0, n.KeyEscape):
			s.editing = false
			owner.Focus()
		case submitted || s.editing && input.FocusLeft():
			s.editing = false
			if name := strings.TrimSpace(s.name); name != "" && name != d.remote.state.Name {
				d.updateRemoteControl(c.RemoteControlUpdate{Name: &name})
			}
			if submitted {
				owner.Focus()
			}
		default:
			s.editing = input.Focused()
		}
	})
}

func (d *desktop) updateRemoteControl(update c.RemoteControlUpdate) {
	s := &d.settings.remote
	if s.saving {
		return
	}
	s.saving = true
	d.runCloseWork(func() {
		state, err := d.client.UpdateRemoteControl(context.Background(), update)
		mygo.RunOnMain(func() {
			s.saving = false
			if err != nil {
				d.toastError(d.tr.UserErrorsRemoteControl(), err, "userErrors.remoteControl")
			} else {
				d.applyRemoteControl(state)
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) remoteRemovalDialog(ctx *n.Context) {
	s, t, tr := &d.settings.remote, d.theme, d.tr
	title, description := tr.RemoteControlRemoveTitle(s.removal.name), tr.RemoteControlRemoveDevice()
	if s.removal.computer {
		description = tr.RemoteControlRemoveComputer()
	}
	t.DialogContent(ctx, &s.dialog, &s.removing, u.DialogOptions{Title: title, Description: description, Width: 440, HideCloseButton: true, AllowDismiss: func(u.DialogDismissReason) bool { return !s.removalBusy }}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, description).Wrap().LineHeight(1.5)
		})
		if s.removalFailure.Text != "" {
			d.failureNotice(ctx, "", s.removalFailure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.removalBusy}).Clicked() {
				s.removing = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshRemove(), Variant: u.ButtonDestructive, Disabled: s.removalBusy}).Clicked() {
				d.removeRemote(s.removal)
			}
		})
	})
}

// removeRemote takes a device's access to this computer, or forgets a computer.
func (d *desktop) removeRemote(entry remoteRemoval) {
	s := &d.settings.remote
	s.removalBusy, s.removalFailure = true, i18n.UserMessage{}
	d.runCloseWork(func() {
		ctx := context.Background()
		var err error
		if entry.computer {
			// One in use cannot be removed.
			if err = d.client.DisconnectSSH(ctx, entry.id); err == nil {
				_, err = d.client.RemoveSSHTarget(ctx, entry.id)
			}
		} else {
			err = d.client.RemoveDevice(ctx, entry.id)
		}
		mygo.RunOnMain(func() {
			s.removalBusy = false
			var failure *c.RuntimeError
			switch {
			case err == nil:
				s.removing = false
				if entry.computer {
					d.settings.ssh.loaded = false
					d.forgetHostChatSelections(entry.id)
				}
				d.loadRemoteControl()
			case errors.As(err, &failure) && failure.Code == "SSH_TARGET_REMOVE_BLOCKED":
				s.removalFailure = i18n.UserMessage{Text: d.tr.UserErrorsRemoteComputerInUse()}
			default:
				s.removalFailure = d.tr.ExplainError(err, "userErrors.remoteControl")
			}
			d.window.Invalidate()
		})
	})
}

// addComputerOption is the entry of a choice of computers that adds one.
const addComputerOption = "add-computer"

// remoteHostOptions lists the other computers, however they are connected. taken
// disables one, and adding offers to add one.
func (d *desktop) remoteHostOptions(targets []c.SSHTarget, taken func(id string) bool, adding bool) []u.SelectOption {
	var options []u.SelectOption
	for _, target := range targets {
		option := u.SelectOption{Value: target.ID, Label: target.Label, Icon: "ServerStack01Icon", Disabled: taken(target.ID)}
		if target.Computer != nil {
			option.Icon = "ComputerIcon"
			if slices.ContainsFunc(d.remote.computers, func(status c.PairedComputerStatus) bool { return status.ID == target.ID && !status.Online }) {
				option.Disabled, option.Note = true, d.tr.RemoteControlOffline()
			}
		}
		options = append(options, option)
	}
	if adding {
		options = append(options, u.SelectOption{Value: addComputerOption, Label: d.tr.RemoteControlAddComputer(), Icon: "Add01Icon", SeparatorBefore: len(options) > 0})
	}
	return options
}

// startRemotePairing opens the dialog and asks for a code. Who adds a device also
// wants it to connect, so that this turns on the switch for it.
func (d *desktop) startRemotePairing() {
	p := &d.remote.pairing
	if p.busy {
		return
	}
	if !p.open {
		*p = remotePairingDialog{open: true, device: pairPhone}
	}
	p.busy, p.failure, p.shown = true, i18n.UserMessage{}, nil
	enabled, scan := d.remote.state.Enabled, p.device == pairPhone && !p.typing
	go func() {
		var state c.RemoteControlState
		var err error
		if !enabled {
			allow := true
			_, err = d.client.UpdateRemoteControl(context.Background(), c.RemoteControlUpdate{Enabled: &allow})
		}
		if err == nil {
			state, err = d.client.StartPairing(context.Background(), scan)
		}
		mygo.RunOnMain(func() {
			p.busy = false
			switch {
			case err != nil:
				p.failure = d.tr.ExplainError(err, "userErrors.remoteControl")
			case !p.open:
				d.cancelRemotePairing() // It was closed meanwhile.
			default:
				d.applyRemoteControl(state)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) cancelRemotePairing() {
	go func() { _ = d.client.CancelPairing(context.Background()) }()
}

func (d *desktop) answerRemotePairing(allow bool) {
	p := &d.remote.pairing
	p.busy = true
	number := p.shown.Number
	go func() {
		err := d.client.AnswerPairing(context.Background(), allow, number)
		mygo.RunOnMain(func() {
			p.busy = false
			if err != nil {
				p.failure = d.tr.ExplainError(err, "userErrors.remoteControl")
			} else {
				p.open = false
			}
			d.window.Invalidate()
		})
	}()
}

// openRemoteJoin adds another computer, which added gets.
func (d *desktop) openRemoteJoin(added func(c.SSHTarget)) {
	j := &d.remote.join
	*j = remoteJoinDialog{open: true, added: added, attempt: j.attempt + 1}
	j.ssh.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
}

func (d *desktop) joinComputer() {
	j := &d.remote.join
	j.attempt++
	attempt := j.attempt
	j.busy, j.failure = true, i18n.UserMessage{}
	code, address := j.code, ""
	if j.notFound {
		address = strings.TrimSpace(j.address)
	}
	go func() {
		target, err := d.client.JoinComputer(context.Background(), code, address)
		mygo.RunOnMain(func() {
			if err == nil {
				d.sshAuth.targets[target.ID] = *target
				d.settings.ssh.loaded = false
				d.loadRemoteControl()
				// It may have been paired before and have open Projects, which come back.
				d.connectSSHHost(target.ID, false)
			}
			if j.attempt != attempt || !j.open {
				return
			}
			defer d.window.Invalidate()
			j.busy = false
			if err != nil {
				var failure *c.RuntimeError
				again := j.notFound
				j.notFound = errors.As(err, &failure) && failure.Code == "REMOTE_CONTROL_NOT_FOUND"
				if !j.notFound || again {
					j.failure = d.tr.ExplainError(err, "userErrors.remoteControl")
				}
				return
			}
			j.joined = target
		})
	}()
}

func (d *desktop) remoteControlDialogs(ctx *n.Context) {
	d.remotePairingDialog(ctx.Key("pairing"))
	d.remoteJoinDialog(ctx.Key("join"))
}

const (
	// remoteDialogBody and, with the QR code, remotePairingBody keep one size
	// through all steps of a pairing.
	remoteDialogBody, remotePairingBody float32 = 190, 350
	remoteDialogWidth                   float32 = 440
	// remoteQRSize makes the modules large enough to scan from half a meter.
	remoteQRSize float32 = 250
	// remoteQRMargin is white ground around it, which shows in a dark theme.
	remoteQRMargin float32 = 6
)

// expiredOnWhite is the red of the light theme, as the ground is white in every one.
var expiredOnWhite = n.RGB(0xb9, 0x1c, 0x1c)

// remoteStep draws a step of a pairing: its title, the content in the middle at a
// fixed height, and buttons that share the width.
func (d *desktop) remoteStep(ctx *n.Context, title, description string, height float32, content, buttons func()) {
	t := d.theme
	n.Column(ctx).FillWidth().Gap(8).Padding(8, 0, 0, 0).AlignItems(n.Center).Children(func() {
		t.DialogTitle(ctx, title).Wrap().TextAlign(n.Center)
		t.DialogDescription(ctx, description).Wrap().TextAlign(n.Center).MinHeight(t.UIFontSize * 1.5)
	})
	n.Column(ctx).FillWidth().Height(height).Gap(16).AlignItems(n.Center).Justify(n.Center).Children(content)
	n.Row(ctx).FillWidth().Gap(8).Children(buttons)
}

func (d *desktop) remoteStepButton(ctx *n.Context, options u.ButtonOptions) bool {
	return d.theme.Button(ctx.Key(options.Label), options).Grow(1).Width(0).Clicked()
}

// remotePairingDialog shows a code, and asks about the device that used it.
func (d *desktop) remotePairingDialog(ctx *n.Context) {
	p, t, tr := &d.remote.pairing, d.theme, d.tr
	asking := p.shown != nil && p.shown.Number != ""
	title, description := tr.RemoteControlPair(), ""
	if asking {
		title, description = tr.RemoteControlAllowTitle(p.shown.Device), tr.RemoteControlAllowWarning()
	}
	was := p.open
	t.DialogContent(ctx, &p.dialog, &p.open, u.DialogOptions{Title: title, Description: description, Width: remoteDialogWidth, HideCloseButton: true, Scrollable: true, AllowDismiss: func(reason u.DialogDismissReason) bool {
		// A click beside the dialog is no answer.
		return reason != u.DialogOutside
	}}, func(n.Element) {
		if asking {
			d.remotePairingQuestion(ctx.Key("asking"), title, description)
		} else {
			d.remotePairingCode(ctx.Key("code"), title)
		}
	})
	if was && !p.open {
		d.cancelRemotePairing()
	}
}

// remotePairingQuestion asks whether the device may control this computer.
func (d *desktop) remotePairingQuestion(ctx *n.Context, title, description string) {
	p, t, tr := &d.remote.pairing, d.theme, d.tr
	scanned := p.shown.QR != ""
	d.remoteStep(ctx, title, description, remotePairingBody, func() {
		d.remoteComputers(ctx, p.shown.Device, d.remote.state.Name, false, false, remoteDeviceIcon(p.shown.Kind))
		if scanned {
			// The phone knows this computer from the code. Only one device gets that
			// far, so what it shows tells whether it is the user's own.
			n.Text(ctx, tr.RemoteControlCheckPhone()).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
		} else {
			d.remoteNumber(ctx, p.shown.Number)
		}
		if p.failure.Text != "" {
			d.failureNotice(ctx, "", p.failure)
		}
	}, func() {
		accept := tr.RemoteControlAccept()
		if scanned {
			accept = tr.RemoteControlAcceptPhone()
		}
		if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.RemoteControlRefuse(), Variant: u.ButtonOutline, Disabled: p.busy}) {
			d.answerRemotePairing(false)
		}
		if d.remoteStepButton(ctx, u.ButtonOptions{Label: accept, Disabled: p.busy}) {
			d.answerRemotePairing(true)
		}
	})
}

// remotePairingCode shows the QR code for a phone or the code to type.
func (d *desktop) remotePairingCode(ctx *n.Context, title string) {
	p, t, tr := &d.remote.pairing, d.theme, d.tr
	remains := time.Duration(0)
	if p.shown != nil && !p.shown.Ended {
		if at, err := time.Parse(time.RFC3339Nano, p.shown.ExpiresAt); err == nil {
			remains = max(0, at.Sub(ctx.Now())).Round(time.Second)
		}
		ctx.After(time.Second)
	}
	n.Column(ctx.Key("header")).FillWidth().Gap(16).Padding(8, 0, 0, 0).AlignItems(n.Center).Children(func() {
		t.DialogTitle(ctx, title)
		device := p.device
		t.Tabs(ctx.Key("device"), &p.device, []u.TabItem{
			{Value: pairPhone, Label: tr.RemoteControlPhone()},
			{Value: pairComputer, Label: tr.RemoteControlComputer()},
		}, u.TabsOptions{Label: title, Disabled: p.busy})
		if p.device != device {
			p.typing = false
			d.startRemotePairing()
		}
	})
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx.Key("body")).FillWidth().Height(remotePairingBody).Gap(12).AlignItems(n.Center).Justify(n.Center).Children(func() {
		switch {
		case p.busy:
			t.Spinner(ctx, tr.RemoteControlJoining())
			return
		case p.shown == nil:
			d.failureNotice(ctx, "", p.failure)
			return
		case p.shown.QR != "":
			d.remoteQR(ctx, remains == 0)
		default:
			row := d.remoteCodeBoxes(ctx, p.shown.Code, -1, true)
			row.Role(n.RoleStatus).Label(tr.RemoteControlCodeLabel() + " " + strings.Join(strings.Split(p.shown.Code, ""), " "))
			if remains == 0 {
				row.Opacity(.4)
				n.Text(ctx, tr.RemoteControlExpired()).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
			}
		}
		if remains == 0 {
			return
		}
		switch {
		case p.shown.QR != "":
			n.Row(ctx).Children(func() {
				n.Text(ctx, tr.RemoteControlScan()).Wrap().TextAlign(n.Center)
				n.Text(ctx, " · "+remoteCountdown(remains)).FontFeatures("tnum").TextColor(muted)
			})
		case p.device == pairPhone:
			n.Text(ctx, tr.RemoteControlEnterOnPhone(remoteCountdown(remains))).Wrap().TextAlign(n.Center).FontFeatures("tnum").TextColor(muted)
		default:
			n.Text(ctx, tr.RemoteControlEnterThere(remoteCountdown(remains))).Wrap().TextAlign(n.Center).FontFeatures("tnum").TextColor(muted)
		}
		if p.shown.Address != "" {
			n.Text(ctx, tr.RemoteControlAddressHint(p.shown.Address)).Wrap().TextAlign(n.Center).FontSize(t.CaptionFontSize()).TextColor(muted)
		}
		if p.device == pairPhone {
			other := tr.RemoteControlCannotScan()
			if p.typing {
				other = tr.RemoteControlScanInstead()
			}
			if t.Button(ctx.Key("other"), u.ButtonOptions{Label: other, Variant: u.ButtonLink, Size: "sm"}).Clicked() {
				p.typing = !p.typing
				d.startRemotePairing()
			}
		}
	})
	n.Row(ctx.Key("buttons")).FillWidth().Gap(8).Children(func() {
		if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}) {
			p.open = false
		}
		switch {
		case !p.busy && remains == 0:
			if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.RemoteControlNewCode()}) {
				d.startRemotePairing()
			}
		case p.device == pairPhone && !p.typing:
			// Nobody copies a picture that another device has to see.
		case d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.EditorCopy(), Variant: u.ButtonOutline, Disabled: p.busy, InlineStart: true, Children: func() {
			n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(16, 16).AccessHidden(true)
			n.Text(ctx, tr.EditorCopy())
		}}):
			mygo.Clipboard.WriteText(remoteCodeText(p.shown.Code))
		}
	})
}

// remoteQR draws the QR code on white, which readers need, also in a dark theme.
func (d *desktop) remoteQR(ctx *n.Context, expired bool) {
	p, tr := &d.remote.pairing, d.tr
	if p.pictured != p.shown.QR {
		picture, err := qrcode.Draw(p.shown.QR)
		if err != nil {
			log.Printf("Remote control: draw the QR code: %v", err)
		}
		p.picture, p.pictured = picture, p.shown.QR
	}
	n.Box(ctx).Size(remoteQRSize, remoteQRSize).Radius(remoteQRSize / 2).Background(n.RGB(255, 255, 255)).Role(n.RoleImage).Label(tr.RemoteControlScan()).Children(func() {
		if p.picture == nil {
			return
		}
		picture := n.Image(ctx, p.picture).Absolute().Left(remoteQRMargin).Top(remoteQRMargin).Size(remoteQRSize-2*remoteQRMargin, remoteQRSize-2*remoteQRMargin).AccessHidden(true)
		if expired {
			picture.Opacity(.1)
			n.Row(ctx).Fill().Absolute().Left(0).Top(0).AlignItems(n.Center).Justify(n.Center).Children(func() {
				n.Text(ctx, tr.RemoteControlQrExpired()).FontWeight(500).TextColor(expiredOnWhite).Role(n.RoleAlert)
			})
		}
	})
}

func remoteCountdown(remains time.Duration) string {
	seconds := strconv.Itoa(int(remains.Seconds()) % 60)
	if len(seconds) == 1 {
		seconds = "0" + seconds
	}
	return strconv.Itoa(int(remains.Minutes())) + ":" + seconds
}

// remoteCodeLength is that of a pairing code, which is shown in two halves.
const remoteCodeLength = 8

func remoteCodeText(code string) string {
	if len(code) != remoteCodeLength {
		return code
	}
	return code[:remoteCodeLength/2] + "-" + code[remoteCodeLength/2:]
}

// cleanRemoteCode keeps what can be part of a code, however it was typed or pasted.
func cleanRemoteCode(text string) string {
	clean := strings.Map(func(r rune) rune {
		if r = unicode.ToUpper(r); r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, text)
	return clean[:min(len(clean), remoteCodeLength)]
}

// remoteCodeBoxes draws a box for each letter. active is the box to type in next,
// and filled is the look of a code that is only shown.
func (d *desktop) remoteCodeBoxes(ctx *n.Context, code string, active int, filled bool) n.Element {
	t := d.theme
	row := n.Row(ctx).Gap(6).AlignItems(n.Center)
	row.Children(func() {
		for i := range remoteCodeLength {
			if i == remoteCodeLength/2 {
				n.Box(ctx).Size(8, 2).Background(t.Tokens.Color("edge-strong")).AccessHidden(true)
			}
			box := n.Row(ctx.Key(i)).Size(38, 48).Radius(u.RadiusLG).Justify(n.Center).AlignItems(n.Center)
			switch {
			case filled:
				// Shows on the surface of the dialog, which in a dark theme is as light as "muted".
				box.Background(t.Tokens.Color("foreground").Alpha(.07))
			case i == active:
				box.Border(1.5, t.Tokens.Color("primary")).Background(t.Tokens.Color("raised"))
			default:
				box.Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("raised"))
			}
			box.Children(func() {
				if i < len(code) {
					n.Text(ctx, code[i:i+1]).Lang("en").FontSize(t.UIFontSize * 1.5).FontWeight(600).AccessHidden(true)
				}
			})
		}
	})
	return row
}

// remoteNumber shows the number to compare in two groups.
func (d *desktop) remoteNumber(ctx *n.Context, number string) {
	text := number
	if len(number) == 6 {
		text = number[:3] + " " + number[3:]
	}
	// Digits alone would take the font of the app's language, which may be thinner.
	n.Text(ctx, text).Lang("en").FontSize(d.theme.UIFontSize * 2.3).FixedLineHeight(d.theme.UIFontSize * 2.9).FontWeight(600).LetterSpacing(2).FontFeatures("tnum").Role(n.RoleStatus)
}

// remoteDeviceIcon is that of a device with a kind, see devicelink.Greeting.
func remoteDeviceIcon(kind string) string {
	if kind == devicelink.KindPhone {
		return "SmartPhone01Icon"
	}
	return "ComputerIcon"
}

// remoteComputers draws the two computers of a pairing, the one that controls
// first, with its icon. local tells that this is the first one.
func (d *desktop) remoteComputers(ctx *n.Context, controller, controlled string, local, connected bool, controllerIcon string) {
	t := d.theme
	computer := func(name, icon string, here bool) {
		n.Column(ctx).Width(140).Gap(8).AlignItems(n.Center).Children(func() {
			fill, color := t.Tokens.Color("foreground").Alpha(.07), t.Tokens.Color("foreground")
			if here {
				fill, color = t.Tokens.Color("primary").Alpha(.1), t.Tokens.Color("primary")
			}
			n.Row(ctx).Size(52, 52).Radius(14).Background(fill).Justify(n.Center).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(24, 24).TextColor(color).AccessHidden(true)
			})
			n.Text(ctx, name).MaxWidth(140).SingleLine()
		})
	}
	n.Row(ctx).AlignItems(n.Start).Children(func() {
		computer(controller, controllerIcon, local)
		// The line ends beside the icons, in the middle of their height.
		n.Row(ctx).Width(72).Height(52).AlignItems(n.Center).Justify(n.Center).Draw(func(p *n.Painter, r n.Rect) {
			y := r.Y + r.H/2
			if connected {
				p.Line(r.X, y, r.X+r.W, y, 1.5, t.Tokens.Color("success"))
				return
			}
			const dash, gap = 5, 4
			for x := r.X; x+dash <= r.X+r.W; x += dash + gap {
				p.Line(x, y, x+dash, y, 1.5, t.Tokens.Color("edge-strong"))
			}
		}).Children(func() {
			if connected {
				n.Row(ctx).Size(28, 28).Radius(14).Background(t.Tokens.Color("popover")).Justify(n.Center).AlignItems(n.Center).Children(func() {
					n.Row(ctx).Size(20, 20).Radius(10).Background(t.Tokens.Color("success")).Justify(n.Center).AlignItems(n.Center).Children(func() {
						n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(12, 12).TextColor(t.Tokens.Color("popover")).AccessHidden(true)
					})
				})
			}
		})
		computer(controlled, "ComputerIcon", !local)
	})
}

func (d *desktop) remoteJoinDialog(ctx *n.Context) {
	j, t, tr := &d.remote.join, d.theme, d.tr
	waiting := d.remote.state.Joining
	if !j.busy || waiting != nil && waiting.Number == "" {
		waiting = nil
	}
	title, description := tr.RemoteControlAddComputer(), ""
	switch {
	case j.joined != nil:
		title, description = tr.RemoteControlJoinedTitle(j.joined.Label), ""
	case waiting != nil:
		title, description = tr.RemoteControlWaitTitle(waiting.Computer), tr.RemoteControlSameNumber()
	case j.notFound:
		title, description = tr.RemoteControlNotFound(), tr.RemoteControlNotFoundHint()
		if runtime.GOOS == "darwin" {
			// Whoever refused this once is not asked by macOS again.
			description += "\n" + tr.RemoteControlAllowLocalNetwork()
		}
	}
	was := j.open
	withSSH := j.method == joinWithSSH
	t.DialogContent(ctx, &j.dialog, &j.open, u.DialogOptions{Title: title, Description: description, Width: remoteDialogWidth, HideCloseButton: true, Scrollable: withSSH, AllowDismiss: func(reason u.DialogDismissReason) bool {
		return reason != u.DialogOutside && !j.ssh.busy
	}}, func(panel n.Element) {
		if withSSH {
			_, height := ctx.Size()
			panel.MaxHeight(height * .85)
			d.remoteJoinSSH(ctx, title)
			return
		}
		cancel := func() {
			if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}) {
				j.open = false
			}
		}
		switch {
		case j.joined != nil:
			d.remoteStep(ctx.Key("joined"), title, description, remoteDialogBody, func() {
				d.remoteComputers(ctx, d.remote.state.Name, j.joined.Label, true, true, "ComputerIcon")
			}, func() {
				if j.added != nil {
					if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.RemoteControlDone()}) {
						j.open = false
						j.added(*j.joined)
					}
					return
				}
				if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.RemoteControlDone(), Variant: u.ButtonOutline}) {
					j.open = false
				}
				if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.RemoteControlAddProject(), InlineStart: true, Children: func() {
					n.Icon(ctx, icons.Get("FolderAddIcon", false)).Size(16, 16).AccessHidden(true)
					n.Text(ctx, tr.RemoteControlAddProject())
				}}) {
					j.open = false
					if !d.projectAddBlocked() {
						d.closeSettings(ctx)
						d.openSourceForm(sourceRemote, nil)
						d.projectSource.host = j.joined.ID
					}
				}
			})
		case waiting != nil:
			d.remoteStep(ctx.Key("waiting"), title, description, remoteDialogBody, func() {
				d.remoteComputers(ctx, d.remote.state.Name, waiting.Computer, true, false, "ComputerIcon")
				d.remoteNumber(ctx, waiting.Number)
			}, cancel)
		case j.notFound:
			d.remoteStep(ctx.Key("not-found"), title, description, remoteDialogBody, func() { d.remoteAddressField(ctx) }, func() {
				if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonOutline, Disabled: j.busy}) {
					j.notFound, j.code, j.failure = false, "", i18n.UserMessage{}
				}
				if d.remoteStepButton(ctx, u.ButtonOptions{Label: tr.SettingsPluginsRetry(), Disabled: j.busy, InlineStart: j.busy, Children: func() {
					if j.busy {
						t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
					}
					n.Text(ctx, tr.SettingsPluginsRetry())
				}}) {
					d.joinComputer()
				}
			})
		default:
			d.remoteJoinHeader(ctx, title)
			n.Column(ctx.Key("code")).FillWidth().Height(remoteDialogBody - 20).Gap(16).AlignItems(n.Center).Justify(n.Center).Children(func() { d.remoteCodeField(ctx) })
			n.Row(ctx).FillWidth().Children(cancel)
		}
	})
	if was && !j.open && j.busy {
		go func() { _ = d.client.CancelJoin(context.Background()) }()
	}
}

// remoteJoinHeader has the title and the ways to add a computer.
func (d *desktop) remoteJoinHeader(ctx *n.Context, title string) {
	j, tr := &d.remote.join, d.tr
	n.Column(ctx.Key("header")).FillWidth().Gap(16).Padding(8, 0, 0, 0).AlignItems(n.Center).Children(func() {
		d.theme.DialogTitle(ctx, title)
		d.theme.Tabs(ctx.Key("method"), &j.method, []u.TabItem{
			{Value: joinWithCode, Label: tr.RemoteControlWithCode()},
			{Value: joinWithSSH, Label: tr.RemoteControlWithSsh()},
		}, u.TabsOptions{Label: title, Disabled: j.busy || j.ssh.busy})
	})
}

// remoteJoinSSH describes a computer that runs an SSH service, or takes those of
// the SSH config.
func (d *desktop) remoteJoinSSH(ctx *n.Context, title string) {
	j, t, tr := &d.remote.join, d.theme, d.tr
	d.remoteJoinHeader(ctx, title)
	added := func(saved c.SSHTarget) {
		j.open = false
		d.settings.ssh.loaded = false
		if j.added != nil {
			j.added(saved)
		}
	}
	if t.Button(ctx, u.ButtonOptions{Label: tr.SshImport(), Variant: u.ButtonOutline, Disabled: j.ssh.busy || d.settings.ssh.busy}).FillWidth().Clicked() {
		attempt := j.attempt
		d.importSSHConfig(func() {
			if j.open && j.attempt == attempt {
				added(c.SSHTarget{})
			}
		})
	}
	d.sshProfileBody(ctx, &j.ssh, added)
	if !j.ssh.open {
		j.open = false
	}
}

// remoteAddressField takes the address of a computer that is not found by itself.
func (d *desktop) remoteAddressField(ctx *n.Context) {
	j, t, tr := &d.remote.join, d.theme, d.tr
	t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
		label := t.FieldLabel(ctx, tr.RemoteControlAddress(), u.LabelOptions{})
		input := t.Input(ctx, &j.address, u.FieldOptions{Label: tr.RemoteControlAddress(), Placeholder: tr.RemoteControlAddressExample(), Disabled: j.busy, Invalid: j.failure.Text != ""}).LabelledBy(label).AutoFocus()
		if j.failure.Text != "" {
			input.DescribedBy(t.FieldError(ctx, j.failure.Text))
		}
		if input.Submitted() && !j.busy {
			d.joinComputer()
		}
	})
}

// remoteCodeField takes the code. The boxes show the text of an input above them,
// so that typing, pasting and the keyboard's own help work as in any other field.
func (d *desktop) remoteCodeField(ctx *n.Context) {
	j, t, tr := &d.remote.join, d.theme, d.tr
	var input n.Element
	field := n.Box(ctx.Key("field"))
	focused := n.Local(field, "focused", func() bool { return true })
	field.Children(func() {
		active := -1
		if *focused && !j.busy {
			active = min(len(j.code), remoteCodeLength-1)
		}
		d.remoteCodeBoxes(ctx, j.code, active, false)
		before := j.code
		input = n.TextInputBase(ctx, &j.code).Absolute().Left(0).Top(0).Right(0).Bottom(0).AutoFocus().Label(tr.RemoteControlCodeLabel()).Disabled(j.busy).DimDisabled(false).FocusRing(false).
			TextColor(n.Transparent).CaretColor(n.Transparent).SelectionColor(n.Transparent)
		*focused = input.Focused()
		j.code = cleanRemoteCode(j.code)
		if j.code != before {
			j.failure = i18n.UserMessage{}
			ctx.Invalidate()
		}
		if !j.busy && (len(j.code) == remoteCodeLength && j.code != before || input.Submitted() && len(j.code) == remoteCodeLength) {
			d.joinComputer()
		}
	})
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx).FillWidth().Height(44).AlignItems(n.Center).Children(func() {
		switch {
		case j.busy:
			n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
				t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.RemoteControlJoining()).TextColor(muted).Role(n.RoleStatus)
			})
		case j.failure.Text != "":
			n.Text(ctx, j.failure.Text).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
		default:
			n.Text(ctx, tr.RemoteControlWhereCode()).Wrap().TextAlign(n.Center).TextColor(muted)
		}
	})
}
