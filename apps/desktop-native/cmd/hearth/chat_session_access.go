package main

import (
	"context"
	"time"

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
			} else {
				view.sessionAccess = "unknown"
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) chatSessionAccessNotice(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	title, description := tr.ChatResponseWriterTitle(), tr.ChatResponseWriterDescription()
	if view.sessionAccess == "account_missing" {
		title, description = tr.ChatComposerAccountUnavailable(), tr.ChatComposerAccountNeedsSignIn()
	}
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
