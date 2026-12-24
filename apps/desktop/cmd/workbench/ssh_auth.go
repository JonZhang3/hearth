package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sshAuthenticationView struct {
	controller  *app.SSHAuthenticationController
	dialog      u.DialogState
	promptID    string
	copied      string    // The fingerprint that shows as copied,
	copiedUntil time.Time // until this time.
	value       string
	hosts       map[string]int
	keys        map[string][]c.SSHPasswordlessAuthorization
	keyRevision uint64
	connections map[string]c.SSHConnectionState
	// targets names each saved host, for notices and questions about it.
	targets map[string]c.SSHTarget
	stop    func()
}

func (d *desktop) mountSSHAuthentication() {
	d.sshAuth.hosts = map[string]int{}
	d.sshAuth.connections = map[string]c.SSHConnectionState{}
	d.sshAuth.stop = d.client.OnSSHConnectionEvent(func(event c.SSHConnectionEvent) {
		if event.Type == "ssh.passwordless" {
			mygo.RunOnMain(func() { d.sshAuth.keyRevision++; d.setSSHKeys(event.Authorizations) })
			return
		}
		if event.State == nil {
			return
		}
		state := *event.State
		mygo.RunOnMain(func() {
			if state.Status == "connected" && d.sshAuth.connections[state.ConnectionProfileID].Status != "connected" {
				d.hostRestored(state.ConnectionProfileID)
			}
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
	mygo.Power.OnResume(func() {
		go func() {
			if err := d.client.Request(context.Background(), "sshConnection.wake", struct{}{}, nil); err != nil {
				log.Printf("Check SSH hosts after sleep: %v", err)
			}
		}()
	})
	d.refreshSSHKeys()
	go func() {
		if targets, err := d.client.ListSSHTargets(context.Background()); err == nil {
			mygo.RunOnMain(func() { d.setSSHTargets(targets) })
		}
	}()
	go func() {
		if states, err := d.client.ListSSHConnections(context.Background()); err == nil {
			mygo.RunOnMain(func() {
				changed := false
				for _, state := range states {
					if _, ok := d.sshAuth.connections[state.ConnectionProfileID]; !ok {
						d.sshAuth.connections[state.ConnectionProfileID] = state
						changed = true
						if state.Status == "connected" {
							d.invalidateSidebarHostHistory(state.ConnectionProfileID)
						}
					}
				}
				if changed && d.window != nil {
					d.window.Invalidate()
				}
			})
		}
	}()
}

func (d *desktop) setSSHTargets(targets []c.SSHTarget) {
	d.sshAuth.targets = make(map[string]c.SSHTarget, len(targets))
	for _, target := range targets {
		d.sshAuth.targets[target.ID] = target
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

// hostRestored lets what failed to load from the host be read again.
func (d *desktop) hostRestored(id string) {
	if d.hostEpochs == nil {
		d.hostEpochs = map[string]uint64{}
	}
	d.hostEpochs[id]++
	d.invalidateSidebarHostHistory(id)
}

// connectionEpoch changes when what failed to load from a host is worth
// reading again; no host means this computer. A read connects its host, so
// another host coming back must not repeat it.
func (d *desktop) connectionEpoch(host string) uint64 { return d.runtimeEpoch + d.hostEpochs[host] }

func (d *desktop) worktreeConnectionEpoch(worktree string) uint64 {
	return d.connectionEpoch(d.worktreeSSHProfile(worktree))
}

// worktreeSSHProfile names the host a Worktree is on, or nothing for one on
// this computer.
func (d *desktop) worktreeSSHProfile(worktree string) string {
	if host, ok := d.chatWorktreeHost(worktree); ok && host.Kind == "ssh" && host.ConnectionProfileID != nil {
		return *host.ConnectionProfileID
	}
	return ""
}

// sshOutOfReach reports whether a Worktree is on a host that is not connected.
// A host whose state has not arrived yet is not reported.
func (d *desktop) sshOutOfReach(worktree string) bool {
	state, known := d.sshAuth.connections[d.worktreeSSHProfile(worktree)]
	return known && state.Status != "connected"
}

// worktreeReachable reports whether a Worktree's computer can be asked: this
// one, or a host that is connected.
func (d *desktop) worktreeReachable(worktree string) bool {
	if profile := d.worktreeSSHProfile(worktree); profile != "" {
		return d.sshAuth.connections[profile].Status == "connected"
	}
	return d.chatWorktreeIsLocal(worktree)
}

// sshHostNotice heads a file or Terminal whose host is out of reach: what it
// shows may be old, and nothing written reaches the host.
func (d *desktop) sshHostNotice(ctx *n.Context, worktree string) {
	if d.sshOutOfReach(worktree) {
		d.sshHostAlert(ctx, d.worktreeSSHProfile(worktree))
	}
}

// sshHostAlert says that a host is not connected and offers to connect it.
func (d *desktop) sshHostAlert(ctx *n.Context, id string) {
	t, tr := d.theme, d.tr
	state, host := d.sshAuth.connections[id], d.sshAuth.targets[id].Label
	connecting := state.Status == "connecting"
	title := tr.SshHostLost(host)
	if connecting {
		title = tr.SshHostReconnecting(host)
	}
	message, renews := d.sshHostFailure(id)
	if renews {
		title = message
	}
	options := u.AlertOptions{
		Icon: func() {
			if connecting {
				t.Spinner(ctx, title).AccessHidden(true)
				return
			}
			n.Icon(ctx, icons.Get("LinkOffIcon", false)).Size(16, 16)
		},
		Content: func() { t.AlertTitle(ctx, title) },
	}
	if !connecting {
		options.Action = func() {
			label := tr.SshConnect()
			if renews {
				label = tr.SshTrustAgain()
			}
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
				d.connectSSHHost(id, renews)
			}
		}
	}
	n.Box(ctx.Key("ssh-host-notice")).FillWidth().Padding(8).Shrink(0).Children(func() { t.Alert(ctx, options) })
}

// sshHostFailure says why a host is not connected, naming the machine at fault.
// renews reports a changed key that Hearth can replace once the person agrees.
func (d *desktop) sshHostFailure(id string) (message string, renews bool) {
	state := d.sshAuth.connections[id]
	if state.Error == nil || state.Status != "error" {
		return "", false
	}
	failure, tr := state.Error, d.tr
	if failure.Code != "SSH_HOST_KEY_CHANGED" {
		details := map[string]any{"file": failure.KeyFile, "account": failure.KeyAccount}
		return tr.UserError(&c.RuntimeError{Code: failure.Code, Message: failure.Message, Details: details}, "userErrors.ssh"), false
	}
	host, jump, file := d.sshAuth.targets[id].Label, knownHostAddress(failure.JumpHost), failure.KnownHosts
	switch {
	case jump != "" && file != "":
		message = tr.SshJumpKeyChangedFile(jump, file)
	case jump != "":
		message = tr.SshJumpKeyChanged(jump)
	case file != "":
		message = tr.SshKeyChangedFile(host, file)
	default:
		message = tr.SshKeyChanged(host)
	}
	return message, file == ""
}

// knownHostAddress writes a name of known_hosts as an address. That file puts
// any name with a port in brackets, which only IPv6 needs.
func knownHostAddress(name string) string {
	if host, port, err := net.SplitHostPort(name); err == nil {
		return net.JoinHostPort(host, port)
	}
	return name
}

// sshHostOwnFailure is sshHostFailure for a place right under the host's name,
// which a changed key need not repeat. A jump host is still named.
func (d *desktop) sshHostOwnFailure(id string) (message string, renews bool) {
	message, renews = d.sshHostFailure(id)
	if renews && d.sshAuth.connections[id].Error.JumpHost == "" {
		message = d.tr.UserErrorsHostKeyChanged()
	}
	return message, renews
}

// sshHostFailureNote shows a host's failure with what the person can do about
// it. It belongs right under the host's name.
func (d *desktop) sshHostFailureNote(ctx *n.Context, id string) {
	message, renews := d.sshHostOwnFailure(id)
	if message == "" {
		return
	}
	n.Column(ctx).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
		d.theme.FieldError(ctx, message).FillWidth().Wrap()
		if renews && d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.SshTrustAgain(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
			d.connectSSHHost(id, true)
		}
	})
}

// sshSignInCanceled reports a person's own choice not to sign in to a host. They
// know that they made it, so it is not shown as a failure.
func sshSignInCanceled(err error) bool {
	var failure *c.RuntimeError
	return errors.As(err, &failure) && (failure.Code == "SSH_AUTHENTICATION_CANCELED" || failure.Code == "SSH_PASSWORDLESS_CANCELED")
}

// connectSSHHost connects a host from outside its own row in Settings. trust
// has the person confirm its changed key first.
func (d *desktop) connectSSHHost(id string, trust bool) {
	release := d.authorizeSSH([]string{id})
	go func() {
		connect := d.client.ConnectSSH
		if trust {
			connect = d.client.TrustSSHHostKey
		}
		_, err := connect(context.Background(), id)
		mygo.RunOnMain(func() {
			release()
			// The host shows a changed key itself.
			var failure *c.RuntimeError
			shown := errors.As(err, &failure) && failure.Code == "SSH_HOST_KEY_CHANGED"
			if err != nil && !shown && !sshSignInCanceled(err) {
				d.toasts.Show(u.ToastError, d.sshAuth.targets[id].Label+" · "+d.tr.UserError(err, "userErrors.ssh"), u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) refreshSSHKeys() {
	d.sshAuth.keyRevision++
	rev := d.sshAuth.keyRevision
	go func() {
		var keys []c.SSHPasswordlessAuthorization
		if err := d.client.Request(context.Background(), "sshPasswordless.list", struct{}{}, &keys); err == nil {
			mygo.RunOnMain(func() {
				if rev == d.sshAuth.keyRevision {
					d.setSSHKeys(keys)
				}
			})
		}
	}()
}
func (d *desktop) setSSHKeys(keys []c.SSHPasswordlessAuthorization) {
	d.sshAuth.keys = map[string][]c.SSHPasswordlessAuthorization{}
	for _, k := range keys {
		d.sshAuth.keys[k.ConnectionProfileID] = append(d.sshAuth.keys[k.ConnectionProfileID], k)
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

// authorizeSSH is scoped to explicit operations, independent of selected Worktree.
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
	if d.data != nil && d.data.Application != nil && d.data.Application.CurrentWorktreeID != nil {
		for _, project := range d.data.Projects {
			if project.HostBindings == nil {
				continue
			}
			for _, worktree := range project.Worktrees {
				if worktree.ID != *d.data.Application.CurrentWorktreeID || worktree.BindingID == nil {
					continue
				}
				for _, binding := range *project.HostBindings {
					if binding.ID == *worktree.BindingID && binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil {
						selected = *binding.Host.ConnectionProfileID
					}
				}
			}
		}
	}
	d.sshAuth.controller.SetScope(selected, d.sshAuth.hosts)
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
		d.sshAuth.copied = ""
	}
	t, tr := d.theme, d.tr
	title, description := tr.SshAuthentication(), tr.SshSecretDescription()
	if prompt.Kind == "host-key" {
		title = tr.SshTrustTitle()
		description = tr.SshTrustDescription()
		if prompt.Changed {
			title, description = tr.SshTrustNewTitle(), tr.SshTrustNewDescription()
		}
	}
	target, known := d.sshAuth.targets[prompt.ConnectionProfileID]
	if known {
		title = target.Label + " · " + title
	}
	open := true
	t.DialogContent(ctx, &d.sshAuth.dialog, &open, u.DialogOptions{Title: title, Description: description, Width: 640, FlushBody: true, CloseLabel: tr.SshCancel(), AllowDismiss: func(u.DialogDismissReason) bool {
		if !snapshot.Busy {
			controller.Answer(false)
		}
		return false
	}}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.MaxHeight(height * .85).LineHeight(1.5)
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title); t.DialogDescription(ctx, description) })
		submitted := false
		t.DialogScrollBody(ctx.Key(prompt.ID), u.DialogScrollBodyOptions{}).Children(func() {
			n.Column(ctx).FillWidth().PaddingX(16).Gap(12).Children(func() {
				if subject := sshPromptSubject(*prompt); subject != "" {
					n.Text(ctx, subject).FillWidth().Wrap()
				}
				if prompt.Kind == "host-key" {
					if prompt.Fingerprint != nil {
						algorithm := ""
						if prompt.Algorithm != nil {
							algorithm = *prompt.Algorithm
						}
						d.sshKeyBlock(ctx.Key("fingerprint"), "", *prompt.Fingerprint, func() {
							n.Text(ctx, algorithm).Grow(1).MinWidth(0).SingleLine().FontWeight(500)
						})
					}
				} else {
					label := tr.SshSecretPassword()
					switch prompt.Kind {
					case "passphrase":
						label = tr.SshSecretPassphrase()
					case "challenge":
						label = tr.SshSecretChallenge()
					}
					t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
						lab := t.FieldLabel(ctx, label, u.LabelOptions{})
						input := t.Input(ctx, &d.sshAuth.value, u.FieldOptions{Label: label, Disabled: snapshot.Busy}).Password().AutoFocus().LabelledBy(lab)
						if d.sshAuth.value != snapshot.Value {
							controller.SetValue(d.sshAuth.value)
						}
						submitted = input.Submitted()
						if prompt.Rejected && d.sshAuth.value == "" {
							t.FieldError(ctx, tr.SshSecretRejected())
						}
					})
				}
				if snapshot.Error != "" {
					d.sshAlert(ctx, snapshot.Error)
				}
			})
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: snapshot.Busy}).Clicked() {
				controller.Answer(false)
			}
			label := tr.SshContinue()
			if prompt.Kind == "host-key" {
				label = tr.SshTrust()
				if prompt.Changed {
					label = tr.SshTrustAgain()
				}
			}
			if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: snapshot.Busy}).Clicked() {
				submitted = true
			}
		})
		if submitted && !snapshot.Busy {
			controller.Answer(true)
		}
	})
}

// sshKeyBlock shows a key like code in a Chat, its fingerprint ready to copy.
// The account it signs in to comes first when nothing around it names that.
func (d *desktop) sshKeyBlock(ctx *n.Context, account, fingerprint string, header func()) {
	t, tr := d.theme, d.tr
	u.CodeBlock(ctx, t.Tokens.Color("sunken"), u.RadiusLG).Children(func() {
		u.CodeBlockHeader(ctx).Children(func() {
			header()
			if fingerprint == "" {
				return
			}
			label, icon := tr.ChatResponseCopy(), "Copy01Icon"
			if d.sshAuth.copied == fingerprint && ctx.Now().Before(d.sshAuth.copiedUntil) {
				label, icon = tr.FileExplorerCopied(), "Tick02Icon"
			}
			button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
			}})
			if t.Tooltip(ctx, button, label).Clicked() {
				mygo.Clipboard.WriteText(fingerprint)
				d.sshAuth.copied, d.sshAuth.copiedUntil = fingerprint, ctx.Now().Add(1600*time.Millisecond)
				time.AfterFunc(1600*time.Millisecond, func() { mygo.RunOnMain(d.window.Invalidate) })
			}
		})
		if code := strings.TrimSpace(account + "\n" + fingerprint); code != "" {
			u.CodeBlockBody(n.Column(ctx)).Children(func() {
				n.Text(ctx, code).FillWidth().Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize).LineHeight((t.CodeFontSize + 8) / t.CodeFontSize)
			})
		}
	})
}

var (
	sshPromptAccount = regexp.MustCompile(`^\(?([^\s()']+@[^\s()']+)(?:'s|\))`)
	sshPromptKey     = regexp.MustCompile(`(?i)passphrase for (?:key )?'?([^'\r\n]+?)'?: ?$`)
	sshPromptHost    = regexp.MustCompile(`authenticity of host '([^']+)'`)
)

// sshPromptSubject says what OpenSSH asks about: the account, key file or
// address, which through a jump host differs from the host being connected.
// A server's own question, or one in another form, is shown as it came.
func sshPromptSubject(prompt c.SSHPrompt) string {
	pattern := map[string]*regexp.Regexp{"password": sshPromptAccount, "passphrase": sshPromptKey, "host-key": sshPromptHost}[prompt.Kind]
	if pattern != nil {
		if match := pattern.FindStringSubmatch(prompt.Message); match != nil {
			// The resolved address adds nothing when it repeats the name, or when a
			// jump host resolves it and OpenSSH has only a placeholder.
			if name, address, both := strings.Cut(match[1], " ("); both && (name == strings.TrimSuffix(address, ")") || strings.HasPrefix(address, "<")) {
				return knownHostAddress(name)
			}
			return match[1]
		}
	}
	return prompt.Message
}

func sshAddress(target c.SSHTarget) string {
	return fmt.Sprintf("%s@%s:%d", target.Username, target.Host, target.Port)
}
func (d *desktop) sshAlert(ctx *n.Context, message string) {
	t := d.theme
	n.Column(ctx).FillWidth().Padding(8, 10).Gap(2).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Role(n.RoleAlert).Children(func() {
		n.Text(ctx, message).FontSize(t.UIFontSize).LineHeight(20 / t.UIFontSize).TextColor(t.Tokens.Color("destructive").Alpha(.9)).Balance()
	})
}

// projectSSHHosts authorizes only the remote bindings used by this operation.
func projectSSHHosts(project c.ProjectWithWorktrees) []string {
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
