package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (d *desktop) chatQueueAction(view *chatView, action, id string) {
	draft := view.draft
	if view.queueBusy || view.sending || action == "edit" && draft == nil {
		return
	}
	view.queueBusy = true
	threadID := view.snapshot.Thread.ID
	go func() {
		var revision *int64
		var err error
		if action == "edit" {
			err = draft.Flush(context.Background())
			saved := draft.Snapshot()
			revision = &saved.Revision
		}
		var snapshot *c.ChatThreadSnapshot
		if err == nil {
			snapshot, err = d.client.ChatQueueAction(context.Background(), threadID, action, id, revision)
		}
		mygo.RunOnMain(func() {
			view.queueBusy = false
			d.showChatError(d.tr.ErrorTitlesQueue(), err)
			if err == nil {
				d.acceptChat(view, snapshot)
				if action == "edit" {
					d.focusRecoveredChat(view)
				}
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) chatQueue(ctx *n.Context, view *chatView, interactive bool) {
	slot := n.Column(ctx.Key("queue:" + view.snapshot.Thread.ID)).FillWidth().MinWidth(0)
	state := n.Local(slot, "presence", func() chatQueuePresence { return chatQueuePresence{} })
	details := n.Local(slot, "details", func() chatQueueDetails { return chatQueueDetails{} })
	queue := view.snapshot.Thread.MessageQueue
	present := queue != nil && len(queue.Items) > 0
	if !present {
		view.queueExpanded = false
	}
	reduce := ctx.Preferences().ReduceMotion
	if present {
		if state.queue == nil && state.initialized {
			slot.Jump("opacity", 0)
			slot.Jump("offset", 4)
		}
		state.queue, state.exitAt = queue, time.Time{}
	} else if state.queue != nil {
		if state.exitAt.IsZero() {
			state.exitAt = ctx.Now().Add(90 * time.Millisecond)
		}
		if reduce || !ctx.Now().Before(state.exitAt) {
			state.queue = nil
		} else {
			ctx.After(state.exitAt.Sub(ctx.Now()))
		}
	}
	state.initialized = true
	if !interactive {
		details.open = false
	}
	if state.queue != nil {
		queue = state.queue
		if !reduce {
			target, duration := float32(1), 150*time.Millisecond
			if !present {
				target, duration = 0, 90*time.Millisecond
			}
			animation := n.Animation{Duration: duration, Ease: n.CubicBezier(.16, 1, .3, 1)}
			slot.Opacity(slot.AnimateTo("opacity", target, animation)).Translate(0, slot.AnimateTo("offset", 0, animation))
		}
		slot.IgnoreInput(!present || !interactive).AccessHidden(!present || !interactive).Children(func() {
			d.chatQueueBanner(ctx, view, queue, details, present && interactive)
		})
	}
	d.renderChatQueueDetails(ctx, details)
}

type chatQueuePresence struct {
	queue       *c.ChatMessageQueue
	exitAt      time.Time
	initialized bool
}

type chatQueueConfirmation struct {
	dialog u.DialogState
	open   bool
}

func (d *desktop) chatQueueBanner(ctx *n.Context, view *chatView, queue *c.ChatMessageQueue, details *chatQueueDetails, interactive bool) {
	t, tr := d.theme, d.tr
	banner := n.Column(ctx.Key("panel")).FillWidth().MinWidth(0).Margin(0, 0, 6, 0).
		Radius(u.Radius2XL).Clip().Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised"))
	confirmation := n.Local(banner, "clear", func() chatQueueConfirmation { return chatQueueConfirmation{} })
	list := n.Local(banner, "items", func() n.ListState { return n.ListState{} })
	expanded := view.queueExpanded
	if !interactive || !expanded {
		confirmation.open = false
	}
	if !interactive && !expanded {
		*list = n.ListState{}
	}
	busy := !interactive || view.queueBusy || view.sending
	reason := chatQueuePauseReason(tr, queue)
	count := tr.ChatQueueCount(len(queue.Items))
	banner.Children(func() {
		var next string
		if !expanded {
			preview, _ := chatQueuePreview(tr, queue.Items[0])
			next = tr.ChatQueueNext(preview)
		}
		label := count
		if reason != "" {
			label += ". " + reason
		}
		if next != "" {
			label += ". " + next
		}
		n.Box(ctx.Key("header")).FillWidth().MinWidth(0).Children(func() {
			toggle := t.ButtonBase(ctx.Key("toggle"), !interactive).Label(label).DimDisabled(false).
				FillWidth().MinWidth(0).Height(42).PaddingX(12).Gap(8).
				Radius(u.Radius2XL).Justify(n.Start).AlignItems(n.Center).Expanded(expanded).
				FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
			if expanded {
				toggle.Radius(u.Radius2XL, u.Radius2XL, 0, 0)
			}
			if interactive {
				if toggle.Pressed() || toggle.Focused() && ctx.KeyDown(n.KeySpace) {
					toggle.Background(t.Tokens.Color("state-active"))
				} else if toggle.Hovered() {
					toggle.Background(t.Tokens.Color("state-hover"))
				}
			}
			toggle.Children(func() {
				n.Text(ctx, count).SingleLine().Shrink(0).FontSize(t.UIFontSize).FontWeight(500).FontFeatures("tnum")
				if !expanded && reason != "" {
					n.Icon(ctx, icons.Get("PauseCircleIcon", false)).Size(15, 15).Shrink(0).
						TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
				}
				if next != "" {
					n.Text(ctx, next).SingleLine().MinWidth(0).Grow(1).
						FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
				} else {
					n.Spacer(ctx)
				}
				chevron := "ArrowDown01Icon"
				if expanded {
					// Reserve space for the sibling pause button inside the header.
					n.Box(ctx).Width(28).Shrink(0).AccessHidden(true)
					chevron = "ArrowUp01Icon"
				}
				n.Icon(ctx, icons.Get(chevron, false)).Size(16, 16).Shrink(0).
					TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
			})
			if toggle.Clicked() {
				view.queueExpanded = !expanded
				ctx.AnimationFrame()
			}
			if expanded {
				action, label, icon := "pause", tr.ChatQueuePause(), "PauseCircleIcon"
				if queue.Paused {
					action, label, icon = "resume", tr.ChatQueueResume(), "PlayIcon"
				}
				control := t.Button(ctx.Key("queue-control"), u.ButtonOptions{
					Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() {
						n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
					},
				}).Absolute().Right(34).Top(9).ZIndex(1)
				if control.Clicked() {
					d.chatQueueAction(view, action, "")
				}
			}
		})
		if !expanded {
			return
		}
		edge := t.Tokens.Color("edge")
		if reason != "" || queue.Error != "" {
			n.Column(ctx).FillWidth().Padding(6, 12).Gap(4).BorderWidth(1, 0, 0, 0).BorderColor(edge).Children(func() {
				if reason != "" {
					n.Text(ctx, reason).Wrap().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
				}
				if queue.Error != "" {
					d.errorNotice(ctx, errors.New(queue.Error), "userErrors.chat")
				}
			})
		}
		_, height := ctx.Size()
		editDisabled := busy || view.draft == nil || view.composerMenu.importing || strings.TrimSpace(view.input) != "" ||
			hasComposerContext(view) || view.presentedDraft().strip.hasAttachments
		n.List(ctx.Key("items"), list, len(queue.Items)).ItemKey(func(i int) any { return queue.Items[i].MessageID }).
			Label(tr.ChatQueueTitle()).FillWidth().MaxHeight(min(216, .3*height)).Rows(func(row n.ListRow) {
			ctx, item := row.Context, queue.Items[row.Index]
			n.Row(ctx).FillWidth().MinHeight(36).Padding(6, 8, 6, 12).Gap(4).AlignItems(n.Center).
				BorderWidth(1, 0, 0, 0).BorderColor(edge).Children(func() {
				preview, metadata := chatQueuePreview(tr, item)
				trigger := t.ButtonBase(ctx.Key("details"), !interactive).
					Label(tr.ChatQueueMessageDetails() + ": " + preview).Description(strings.Join(metadata, " · ")).
					HasPopup(n.PopupDialog).Expanded(details.open && details.item.MessageID == item.MessageID).
					Grow(1).MinWidth(0).Radius(u.RadiusSM).Justify(n.Start).
					FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
				if trigger.Hovered() {
					trigger.Background(t.Tokens.Color("state-hover"))
				}
				trigger.Children(func() {
					n.Text(ctx, preview).Wrap().MaxLines(2).Ellipsis("…").FillWidth().MinWidth(0).FontSize(t.UIFontSize)
				})
				if trigger.Clicked() {
					trigger.Focus()
					details.show(item)
					ctx.AnimationFrame()
				}
				edit := t.Button(ctx.Key("edit"), u.ButtonOptions{Label: tr.ChatQueueEdit(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: editDisabled || c.IsChatSystemMessage(item.Content), Children: func() {
					n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14)
				}}).Shrink(0)
				if edit.Clicked() {
					d.chatQueueAction(view, "edit", item.MessageID)
				}
				remove := t.Button(ctx.Key("remove"), u.ButtonOptions{Label: tr.ChatQueueRemove(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() {
					n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(14, 14)
				}}).Shrink(0)
				if remove.Clicked() {
					d.chatQueueAction(view, "remove", item.MessageID)
				}
			})
		})
		n.Row(ctx.Key("footer")).FillWidth().Padding(2, 8).Justify(n.End).Children(func() {
			clear := t.AlertDialogTrigger(ctx.Key("clear"), &confirmation.open,
				u.ButtonOptions{Label: tr.ChatQueueClear(), Variant: u.ButtonDestructiveGhost, Size: "sm", Disabled: busy})
			if !busy {
				clear.TextColor(t.Tokens.Color("destructive"))
			}
		})
	})

	options := u.AlertDialogOptions{Title: tr.ChatQueueClearConfirm(), Description: tr.ChatQueueClearDescription()}
	t.AlertDialogContent(ctx, &confirmation.dialog, &confirmation.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &confirmation.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &confirmation.open, options, u.ButtonOptions{Label: tr.ChatQueueClear(), Variant: u.ButtonDestructive, Disabled: busy}, true).Clicked() {
				d.chatQueueAction(view, "clear", "")
			}
		})
	})
}

func chatQueuePauseReason(tr i18n.Translator, queue *c.ChatMessageQueue) string {
	if !queue.Paused {
		return ""
	}
	switch queue.Reason {
	case "archived":
		return tr.ChatQueueReasonsArchived()
	case "blocked":
		return tr.ChatQueueReasonsBlocked()
	case "failed":
		return tr.ChatQueueReasonsFailed()
	case "plan":
		return tr.ChatQueueReasonsPlan()
	case "restarted":
		return tr.ChatQueueReasonsRestarted()
	case "stopped":
		return tr.ChatQueueReasonsStopped()
	default:
		return tr.ChatQueuePaused()
	}
}

func chatQueuePreview(tr i18n.Translator, item c.ChatQueuedMessage) (preview string, details []string) {
	if result, ok := c.ReadCommandResult(item.Content); ok {
		return tr.ChatCommandResult(chatQueueExcerpt(result.Command)), nil
	}
	var doc struct{ Images, Files, PastedTexts, Contexts []json.RawMessage }
	_ = json.Unmarshal(item.Document, &doc)
	parts := make([]string, 0, 3)
	if len(doc.Images) > 0 {
		parts = append(parts, tr.ChatQueueImageMarker())
	}
	if len(doc.Files) > 0 {
		parts = append(parts, tr.ChatQueueFileMarker())
	}
	pasted := max(item.PastedTextCount, len(doc.PastedTexts))
	if pasted > 0 {
		parts = append(parts, "["+tr.ChatComposerPastedText()+"]")
	}
	if text := chatQueueExcerpt(item.Content); text != "" {
		parts = append(parts, text)
	}
	if len(parts) == 0 {
		parts = append(parts, tr.ChatQueueAttachmentsOnly())
	}
	preview = strings.Join(parts, " ")
	if count := len(doc.Images) + len(doc.Files) + pasted; count > 0 {
		details = append(details, tr.ChatQueueAttachments(count))
	}
	if len(doc.Contexts) > 0 {
		details = append(details, tr.ChatQueueContexts(len(doc.Contexts)))
	}
	return preview, details
}

func chatQueueExcerpt(body string) string {
	body = strings.TrimLeftFunc(body, unicode.IsSpace)
	const limit = 240
	runes := 0
	for end := range body {
		if runes == limit {
			return strings.Join(strings.Fields(body[:end]), " ") + "…"
		}
		runes++
	}
	return strings.Join(strings.Fields(body), " ")
}

type chatQueueDetails struct {
	dialog  u.DialogState
	open    bool
	item    c.ChatQueuedMessage
	content *editor.State
}

func (state *chatQueueDetails) show(item c.ChatQueuedMessage) {
	state.item, state.open, state.content = item, true, nil
	content := item.Content
	if result, ok := c.ReadCommandResult(content); ok {
		content = result.Command + "\n\n" + result.Output
	}
	if strings.TrimSpace(content) != "" {
		state.content = &editor.State{
			Buffer: editor.NewBuffer(content), ReadOnly: true, SoftWrap: true,
			LineNumbers: editor.LineNumbersOff, NoFolding: true, NoActiveLine: true,
			NoIndentGuides: true, NoScrollPastEnd: true,
		}
	}
}

func (d *desktop) renderChatQueueDetails(ctx *n.Context, state *chatQueueDetails) {
	t, tr := d.theme, d.tr
	title := tr.ChatQueueMessageDetails()
	options := u.DialogOptions{Title: title, CloseLabel: tr.CommonClose(), Width: 580}
	t.DialogContent(ctx.Key("queue-message-details"), &state.dialog, &state.open, options, func(n.Element) {
		t.DialogHeader(ctx).Padding(0, 32, 0, 0).Children(func() {
			t.DialogTitle(ctx, title)
		})
		preview, metadata := chatQueuePreview(tr, state.item)
		if len(metadata) != 0 {
			t.DialogDescription(ctx, strings.Join(metadata, " · "))
		}
		content := state.content
		if content == nil {
			n.Text(ctx, preview).FillWidth().Wrap().FontSize(t.UIFontSize)
			return
		}
		content.Font = n.Font{Family: t.UIFont, Size: t.UIFontSize}
		content.Label, content.Theme = title, d.readOnlyEditorTheme()
		content.Theme.Background = t.Tokens.Color("popover")
		_, windowHeight := ctx.Size()
		lines := max(content.Buffer.LineCount(), len(state.item.Content)/72)
		height := min(400, max(48, windowHeight-160), max(112, float32(lines+2)*t.UIFontSize*1.5))
		editor.View(ctx.Key("message-body"), content).FillWidth().MinWidth(0).Height(height)
	})
}
