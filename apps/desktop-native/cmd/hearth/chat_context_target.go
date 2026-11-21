package main

import (
	"context"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type chatContextPicker struct {
	dialog                     u.DialogState
	open, busy                 bool
	workspace, comment, target string
	item                       c.ChatFileContext
}

func (d *desktop) requestChatContext(workspace string, item c.ChatFileContext) {
	if d.data.Session == nil || d.data.Session.WorkspaceID != workspace || d.chat.contextPicker != nil && d.chat.contextPicker.busy {
		return
	}
	item.ID = uuid.NewString()
	d.chat.contextPicker = &chatContextPicker{open: true, workspace: workspace, item: item}
	d.window.Show()
	d.window.Focus()
	d.window.Invalidate()
}

func (d *desktop) chatContextDialog(ctx *n.Context) {
	p := d.chat.contextPicker
	if p == nil {
		return
	}
	if d.data.Session == nil || d.data.Session.WorkspaceID != p.workspace {
		d.chat.contextPicker = nil
		return
	}
	session := d.data.Session
	t, tr := d.theme, d.tr
	t.DialogContent(ctx, &p.dialog, &p.open, u.DialogOptions{Title: tr.ChatComposerAddContext(), CloseLabel: tr.CommonClose(), Width: 440, AllowDismiss: func(u.DialogDismissReason) bool { return !p.busy }}, func(panel n.Element) {
		panel.Gap(8)
		t.DialogTitle(ctx, tr.ChatComposerAddContext())
		t.Textarea(ctx, &p.comment, u.FieldOptions{Label: tr.ChatComposerContextComment(), Placeholder: tr.ChatComposerContextComment(), Disabled: p.busy || p.target != ""})
		n.Scroll(ctx).FillWidth().MaxHeight(320).Children(func() {
			n.Column(ctx).FillWidth().Gap(6).Children(func() {
				for _, raw := range session.Tabs {
					tab, ok := raw.(*c.ChatTab)
					if !ok || tab.Status != "ready" {
						continue
					}
					if t.Button(ctx.Key(tab.ID), u.ButtonOptions{Variant: u.ButtonOutline, Label: tab.Title, Disabled: p.busy || p.target != "" && p.target != tab.ThreadID}).FillWidth().Clicked() {
						p.busy = true
						d.attachResourceContext(p, tab.ThreadID, tab.ID)
					}
				}
			})
		})
		if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerNewChat(), Disabled: p.busy || p.target != "" || d.workspaceUnavailable(p.workspace)}).FillWidth().Clicked() {
			p.busy = true
			d.createChatInGroupWithResult(session.FocusedGroupID, func(result *c.ChatTabCreateResult, err error) {
				if err != nil {
					p.busy = false
					d.showChatError(err)
					return
				}
				for _, raw := range result.WorkspaceSession.Tabs {
					if tab, ok := raw.(*c.ChatTab); ok && tab.ThreadID == result.Snapshot.Thread.ID {
						p.target = tab.ThreadID
						d.attachResourceContext(p, tab.ThreadID, tab.ID)
						return
					}
				}
				p.busy = false
				d.reportWorkspaceError(nil, "userErrors.chat")
			})
		}
	})
	if !p.open {
		d.chat.contextPicker = nil
	}
}

func (d *desktop) attachResourceContext(p *chatContextPicker, thread, tab string) {
	if d.chat.contextPicker != p || d.data.Session == nil || d.data.Session.WorkspaceID != p.workspace {
		return
	}
	view := d.chat.views[thread]
	if view == nil || view.snapshot == nil {
		go func() {
			snap, err := d.client.ReadWorkspaceChat(context.Background(), p.workspace, thread)
			mygo.RunOnMain(func() {
				if d.chat.contextPicker != p {
					return
				}
				if err != nil || snap == nil || snap.Thread.ID != thread || snap.Thread.WorkspaceID != p.workspace {
					p.busy = false
					d.reportWorkspaceError(err, "userErrors.chat")
					d.window.Invalidate()
					return
				}
				view := d.chat.views[thread]
				if view == nil {
					view = &chatView{workspaceID: p.workspace}
					d.chat.views[thread] = view
				}
				d.acceptChat(view, snap)
				d.attachResourceContext(p, thread, tab)
				d.window.Invalidate()
			})
		}()
		return
	}
	if view.draft == nil || view.snapshot.Thread.WorkspaceID != p.workspace || view.snapshot.Thread.ArchivedAt != nil || view.sending || view.movingWorkspace || view.queueBusy {
		p.busy = false
		d.toasts.Show(u.ToastError, d.tr.ChatComposerDraftBusy(), u.ToastOptions{})
		return
	}
	owner := view.draft
	draft := owner.Snapshot()
	doc := core.ReadChatDocument(draft.Text, draft.Document)
	// A failed flush can be retried without adding another mention to the draft.
	if doc.Context(p.item.ID) == nil {
		if len(doc.Contexts) >= 100 {
			p.busy = false
			d.reportWorkspaceError(nil, "userErrors.attachment")
			return
		}
		item := p.item
		if comment := strings.TrimSpace(p.comment); comment != "" {
			item.Text += "\n\nComment: " + comment
		}
		text := draft.Text
		if text != "" {
			text += "\n"
		}
		start := core.UTF16Length(text)
		text += "@" + item.Label
		doc.Contexts = append(doc.Contexts, item)
		doc.Inline = append(doc.Inline, core.ChatInline{ContextID: item.ID, Start: start, End: core.UTF16Length(text)})
		d.saveComposerDocument(view, text, doc.Encode())
	}
	p.target = thread
	d.runCloseWork(func() {
		err := owner.Flush(context.Background())
		mygo.RunOnMain(func() {
			if d.chat.contextPicker != p {
				return
			}
			p.busy = false
			if err != nil {
				d.showChatError(err)
			} else {
				p.open = false
				if d.data.Session != nil && d.data.Session.WorkspaceID == p.workspace {
					view.focusComposer = true
					d.activateChatTab(tab)
				}
			}
			d.window.Invalidate()
		})
	})
}
