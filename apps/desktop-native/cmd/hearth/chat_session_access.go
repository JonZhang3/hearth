package main

import (
	"context"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) inspectChatSessionAccess(view *chatView) {
	id := view.snapshot.Thread.ID
	view.sessionAccessPending = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var access c.ChatSessionAccess
		err := d.client.Request(ctx, "chat.sessionAccess.inspect", map[string]string{"threadId": id}, &access)
		mygo.RunOnMain(func() {
			view.sessionAccessPending = false
			if err == nil {
				view.sessionAccess = access.Status
			} else if view.sessionAccess != "occupied" {
				view.sessionAccess = "unknown"
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) chatWriterNotice(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(16).Padding(16, 20).
		Radius(16).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("background")).Role(n.RoleStatus).Busy(view.sessionAccessPending).Children(func() {
		n.Icon(ctx, icons.Get("SquareLock01Icon", false)).Size(20, 20).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
			n.Text(ctx, tr.ChatResponseWriterTitle()).FontSize(t.UIFontSize).FontWeight(500).Wrap()
			n.Text(ctx, tr.ChatResponseWriterDescription()).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Wrap()
		})
		n.Row(ctx).Shrink(0).Gap(16).AlignItems(n.Center).Children(func() {
			n.Box(ctx).Width(1).AlignSelf(n.Stretch).Background(t.Tokens.Color("edge")).AccessHidden(true)
			opts := u.ButtonOptions{Label: tr.ChatResponseWriterRetry(), Variant: u.ButtonGhost, Size: "sm", Disabled: view.sessionAccessPending}
			if view.sessionAccessPending {
				opts.Children = func() { t.Spinner(ctx, tr.ChatResponseWriterRetry()) }
			}
			if t.Button(ctx, opts).Clicked() {
				d.inspectChatSessionAccess(view)
			}
		})
	})
}

func (d *desktop) chatMissingAccountNotice(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	title, description := tr.ChatComposerAccountUnavailable(), tr.ChatComposerAccountNeedsSignIn()
	n.Row(ctx).FillWidth().Gap(8).Padding(8, 12).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			n.Text(ctx, title).FontWeight(600).Wrap()
			n.Text(ctx, description).TextColor(t.Tokens.Color("muted-foreground")).Wrap()
		})
		if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseWriterRetry(), Variant: u.ButtonGhost, Size: "sm", Disabled: view.sessionAccessPending}).Clicked() {
			d.inspectChatSessionAccess(view)
		}
	})
}
