package main

import (
	"context"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) chatBrowserReferencePicker(ctx *n.Context, view *chatView, disabled bool) {
	if d.data == nil || d.data.Session == nil {
		return
	}
	session := d.data.Session
	if session.WorkspaceID != view.snapshot.Thread.WorkspaceID || len(session.Browser.PendingReferences) == 0 {
		return
	}
	refs := session.Browser.PendingReferences
	label := d.tr.ChatComposerAddContext()
	t := d.theme
	anchor := n.Box(ctx.Key("browser-references")).Shrink(0)
	state := n.Local(anchor, "picker", func() browserReferencePicker { return browserReferencePicker{} })
	disabled = disabled || view.consumingBrowserReference
	if disabled {
		state.open = false
	}
	anchor.Children(func() {
		trigger := t.Button(ctx, u.ButtonOptions{Variant: u.ButtonGhost, Size: "icon-sm", Label: label, Disabled: disabled, Popup: n.PopupDialog, Expanded: state.open, Children: func() {
			n.Icon(ctx, icons.Get("Attachment01Icon", false)).Size(16, 16)
		}}).Tooltip(label)
		if trigger.Clicked() {
			state.open = !state.open
		}
		t.MorphPopover(ctx, &state.motion, trigger, &state.open, 320, label, func() {
			n.Text(ctx, label).Padding(6, 10).FontWeight(500)
			n.Scroll(ctx).FillWidth().MaxHeight(320).Children(func() {
				for _, ref := range refs {
					row := t.Button(ctx.Key(ref.ID), u.ButtonOptions{Variant: u.ButtonGhost, Label: ref.Selector, Disabled: !state.open, Children: func() {
						n.Column(ctx).FillWidth().Children(func() {
							n.Text(ctx, ref.Selector).SingleLine().Font(t.UIMonospaceFont)
							n.Text(ctx, ref.URL).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
						})
					}}).FillWidth().Height(44).Description(ref.URL)
					if row.Clicked() {
						state.open = false
						d.attachBrowserReference(view, ref)
					}
				}
			})
		}, u.MorphPopoverOptions{Above: true, Radius: u.RadiusXL, CollisionPadding: 8, TrapFocus: true})
	})
}

type browserReferencePicker struct {
	open   bool
	motion u.MorphPopoverState
}

// Save the receiving draft before consuming the pending item. Its stable context ID
// lets a retry finish consumption without inserting the same reference twice.
func (d *desktop) attachBrowserReference(view *chatView, ref c.BrowserPendingReference) {
	if view.consumingBrowserReference {
		return
	}
	owner := view.draft
	draft := owner.Snapshot()
	doc := core.ReadChatDocument(draft.Text, draft.Document)
	id := "browser:" + ref.ID
	if doc.Context(id) == nil {
		if len(doc.Contexts) >= 100 {
			d.reportWorkspaceError(nil, "userErrors.chat")
			return
		}
		block := "Browser element:\nURL: " + ref.URL + "\nSelector: " + ref.Selector
		if ref.Text != "" {
			block += "\nText: " + ref.Text
		}
		doc.Contexts = append(doc.Contexts, c.ChatFileContext{ID: id, Kind: "browser", Label: ref.Selector, Text: block})
		body := draft.Text
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		token := "@" + ref.Selector
		start := core.UTF16Length(body)
		doc.Inline = append(doc.Inline, core.ChatInline{ContextID: id, Start: start, End: start + core.UTF16Length(token)})
		d.saveComposerDocument(view, body+token, doc.Encode())
	}
	view.focusComposer = true
	view.consumingBrowserReference = true
	workspace := view.snapshot.Thread.WorkspaceID
	d.enqueueWorkspaceOperation(workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		if err := owner.Flush(ctx); err != nil {
			return nil, err
		}
		return d.persistWorkspaceChange(ctx, workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			if !slices.Contains(current.Browser.PendingReferences, ref) {
				return current, nil
			}
			next := *current
			next.Browser.PendingReferences = slices.DeleteFunc(slices.Clone(current.Browser.PendingReferences), func(item c.BrowserPendingReference) bool { return item == ref })
			return &next, nil
		})
	}, func(err error) {
		view.consumingBrowserReference = false
		if err != nil {
			d.reportWorkspaceError(err, "userErrors.chat")
		}
	})
}
