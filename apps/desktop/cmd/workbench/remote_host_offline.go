package main

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// remoteHostRetryInterval spaces the attempts to reach a host whose first
// connection failed. Runtime itself restores one that was lost.
const remoteHostRetryInterval = 20 * time.Second

// remoteHostRetries tells, for each host, an attempt the person asked for and
// one that Hearth makes, from the wait for it to its end.
type remoteHostRetries struct {
	asked, waiting map[string]bool
}

// remoteHostRetried reports whether a host that is out of reach is being tried
// again without the person.
func (d *desktop) remoteHostRetried(id string) bool {
	state := d.sshAuth.connections[id]
	return state.Status != "disconnected" && (state.Recovering || d.hostRetries.asked[id] || d.hostRetries.waiting[id] ||
		state.Error != nil && c.SSHFailurePasses(state.Error.Code))
}

// reachRemoteHost connects a host from a page that shows its state, so a failure
// needs no message of its own. Only an attempt the person asked for may ask them
// to sign in.
func (d *desktop) reachRemoteHost(id string, asked bool) {
	release := func() {}
	if asked {
		if d.hostRetries.asked[id] {
			return
		}
		if d.hostRetries.asked == nil {
			d.hostRetries.asked = map[string]bool{}
		}
		d.hostRetries.asked[id] = true
		release = d.authorizeSSH([]string{id})
	}
	go func() {
		_, _ = d.client.ConnectSSH(context.Background(), id)
		mygo.RunOnMain(func() {
			release()
			if asked {
				delete(d.hostRetries.asked, id)
			} else {
				delete(d.hostRetries.waiting, id)
			}
			d.window.Invalidate()
		})
	}()
}

// retryRemoteHostLater tries a host again after a while, if the person still
// looks at something of it. Whatever shows its failure asks for each attempt.
func (d *desktop) retryRemoteHostLater(id string) {
	state := d.sshAuth.connections[id]
	if state.Status != "error" || state.Error == nil || !c.SSHFailurePasses(state.Error.Code) || d.hostRetries.waiting[id] || d.client == nil {
		return
	}
	if d.hostRetries.waiting == nil {
		d.hostRetries.waiting = map[string]bool{}
	}
	d.hostRetries.waiting[id] = true
	time.AfterFunc(remoteHostRetryInterval, func() {
		mygo.RunOnMain(func() {
			session := d.presentedChatView()
			if session == nil || d.worktreeSSHProfile(session.WorktreeID) != id || d.sshAuth.connections[id].Status != "error" {
				delete(d.hostRetries.waiting, id)
				return
			}
			d.reachRemoteHost(id, false)
		})
	})
}

// remoteHostOffline stands in for what could not be read from a Worktree's
// host: why, what to check there, and that it is being tried again. It reports
// false, showing nothing, while the host is reachable or connects for the first
// time. failed tells that reading was given up.
func (d *desktop) remoteHostOffline(ctx *n.Context, worktree string, failed bool) bool {
	id := d.worktreeSSHProfile(worktree)
	state := d.sshAuth.connections[id]
	if !d.sshOutOfReach(worktree) || !failed && !state.Recovering {
		return false
	}
	t, tr, target := d.theme, d.tr, d.sshAuth.targets[id]
	muted := t.Tokens.Color("muted-foreground")
	retried := d.remoteHostRetried(id)
	d.retryRemoteHostLater(id)
	title, reason := tr.RemoteHostOfflineTitle(target.Label), ""
	message, renews := d.sshHostFailure(id)
	checks := retried || state.Status == "connecting"
	switch {
	case checks:
		if seen := d.remoteHostLastSeen(id); seen != "" {
			reason = tr.RemoteHostOfflineSeen(seen)
		}
	case state.Status == "disconnected":
		title = tr.SshHostLost(target.Label)
	default:
		reason = message.Text
	}
	frame := n.Scroll(ctx.Key("remote-host-offline")).Fill().MinHeight(0)
	frame.Children(func() {
		// Centered where there is room, scrolled where there is not.
		page := n.Column(ctx).FillWidth().MinHeight(frame.LayoutBounds().H).Center().Padding(32, 24)
		page.Children(func() {
			// One column, so that the title, the list and the buttons share their middle.
			n.Column(ctx).FillWidth().MaxWidth(440).AlignItems(n.Center).Gap(28).Children(func() {
				n.Column(ctx).FillWidth().AlignItems(n.Center).Gap(8).Role(n.RoleStatus).Children(func() {
					n.Text(ctx, title).Role(n.RoleHeading).FontSize(20).FontWeight(600).Wrap().TextAlign(n.Center)
					n.Row(ctx).Gap(8).AlignItems(n.Center).TextColor(muted).Children(func() {
						if retried {
							t.Spinner(ctx, tr.RemoteHostOfflineAuto()).Size(14, 14).Shrink(0).AccessHidden(true)
							if reason == "" {
								reason = tr.RemoteHostOfflineAuto()
							} else {
								reason = tr.RemoteHostOfflineAuto() + " · " + reason
							}
						}
						if reason != "" {
							n.Text(ctx, reason).Shrink(1).MinWidth(0).Wrap().TextAlign(n.Center)
						}
					})
				})
				if checks {
					d.remoteHostChecks(ctx, target)
				}
				n.Row(ctx).Gap(8).Children(func() {
					label, busy := tr.RemoteHostOfflineRetry(), d.hostRetries.asked[id]
					if state.Status == "disconnected" {
						label = tr.SshConnect()
					} else if renews {
						label = tr.SshTrustAgain()
					}
					if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: busy, InlineStart: busy, Children: func() {
						if busy {
							t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
						}
						n.Text(ctx, label)
					}}).Clicked() {
						if renews {
							d.connectSSHHost(id, true)
						} else {
							d.reachRemoteHost(id, true)
						}
					}
					if t.Button(ctx, u.ButtonOptions{Label: tr.RemoteHostOfflineSettings(), Variant: u.ButtonOutline}).Clicked() {
						d.selectSettingsSection("remote", "")
						d.showSettings(ctx)
					}
				})
			})
		})
	})
	return true
}

// remoteHostChecks lists what keeps a host from being reached. Hearth cannot
// tell these apart from here, so it names them all.
func (d *desktop) remoteHostChecks(ctx *n.Context, target c.SSHTarget) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	checks := []remoteHostCheck{{"PowerIcon", tr.RemoteHostOfflinePower()}}
	if target.Computer == nil {
		checks = append(checks, remoteHostCheck{"Globe02Icon", tr.RemoteHostOfflineInternet()})
	} else {
		network := tr.RemoteHostOfflineNetwork()
		if target.Computer.Relay != "" {
			network = tr.RemoteHostOfflineInternet()
		}
		checks = append(checks,
			remoteHostCheck{"PlayIcon", tr.RemoteHostOfflineRunning()},
			remoteHostCheck{"LaptopPhoneSyncIcon", tr.RemoteHostOfflineAllowed()},
			remoteHostCheck{"Globe02Icon", network})
	}
	// As wide as its longest line, so that the space left and right of it is equal.
	n.Column(ctx).MaxWidthPercent(100).Padding(20, 28).Gap(16).AlignItems(n.Start).Radius(u.RadiusXL).Background(t.Tokens.Color("muted")).Children(func() {
		n.Text(ctx, tr.RemoteHostOfflineCheck(target.Label)).FontSize(t.CaptionFontSize()).TextColor(muted).Wrap()
		n.Column(ctx).Gap(16).Role(n.RoleList).Children(func() {
			for _, check := range checks {
				n.Row(ctx.Key(check.icon)).Gap(14).AlignItems(n.Center).Role(n.RoleListItem).Children(func() {
					n.Icon(ctx, icons.Get(check.icon, false)).Size(18, 18).Shrink(0).TextColor(muted).AccessHidden(true)
					n.Text(ctx, check.text).Shrink(1).MinWidth(0).Wrap()
				})
			}
		})
	})
}

// remoteHostCheck is one line of remoteHostChecks.
type remoteHostCheck struct{ icon, text string }

// remoteHostLastSeen tells when this computer was last connected to a paired
// one, or nothing if that is not known.
func (d *desktop) remoteHostLastSeen(id string) string {
	i := slices.IndexFunc(d.remote.computers, func(status c.PairedComputerStatus) bool { return status.ID == id })
	if i < 0 || d.remote.computers[i].LastSeenAt == "" {
		return ""
	}
	return d.remoteTime(d.remote.computers[i].LastSeenAt)
}
