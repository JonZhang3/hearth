package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// sshHostPorts is what one host listens on while its forwards are open.
type sshHostPorts struct {
	id      string
	ports   []c.SSHHostPort
	busy    bool
	message i18n.UserMessage
}

func (d *desktop) loadSSHHostPorts(id string) {
	s := &d.settings.ssh
	v := s.hostPorts
	if v == nil || v.id != id {
		v = &sshHostPorts{id: id}
		s.hostPorts = v
	}
	if v.busy {
		return
	}
	v.busy, v.message = true, i18n.UserMessage{}
	release := d.authorizeSSH([]string{id})
	go func() {
		var ports []c.SSHHostPort
		err := d.client.Request(context.Background(), "sshForward.ports", map[string]string{"id": id}, &ports)
		mygo.RunOnMain(func() {
			release()
			v.busy = false
			if err == nil {
				v.ports = ports
			} else if !sshSignInCanceled(err) {
				v.message = d.tr.ExplainError(err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}

// sshHostPortsList offers the host's listening ports that no forward leads to.
func (d *desktop) sshHostPortsList(ctx *n.Context) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	v := s.hostPorts
	if v == nil || v.id != s.id {
		return
	}
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx).FillWidth().Gap(6).Children(func() {
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.SshHostPorts()).Grow(1).Role(n.RoleHeading).Level(3).FontWeight(500)
			if v.busy {
				t.Spinner(ctx, tr.SshHostPorts())
			} else if d.sshHostAction(ctx, tr.CommonRefresh(), "Refresh01Icon", u.ButtonGhost, false) {
				d.loadSSHHostPorts(v.id)
			}
		})
		if v.message.Text != "" {
			d.failureNotice(ctx, "", v.message)
		}
		for _, port := range v.ports {
			if slices.ContainsFunc(s.forwards, func(f c.SSHPortForward) bool {
				return f.ConnectionProfileID == v.id && f.RemotePort == port.Port && (f.RemoteHost == port.Host || port.Host == "localhost" && f.RemoteHost == "127.0.0.1")
			}) {
				continue
			}
			number := strconv.Itoa(port.Port)
			n.Row(ctx.Key(number)).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, fmt.Sprintf("%s:%d", port.Host, port.Port)).Font(t.CodeFont).FontSize(t.CodeFontSize)
				n.Text(ctx, port.Name).Grow(1).Width(0).MinWidth(0).SingleLine().TextColor(muted)
				if d.sshHostAction(ctx, tr.SshForwardHostPort(number), "SshPortForwardIcon", u.ButtonGhost, s.busy) {
					d.updateSSHForwards("sshForward.create", c.SSHForwardInput{ConnectionProfileID: v.id, RemoteHost: port.Host, RemotePort: port.Port, Saved: true})
				}
			})
		}
	})
}
