package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) chatQueueAction(view *chatView, action, id string) {
	if view.queueBusy || view.sending || view.draft == nil {
		return
	}
	view.queueBusy = true
	threadID := view.snapshot.Thread.ID
	go func() {
		var revision *int64
		var err error
		if action == "edit" {
			err = view.draft.Flush(context.Background())
			draft := view.draft.Snapshot()
			revision = &draft.Revision
		}
		var snapshot *c.ChatThreadSnapshot
		if err == nil {
			snapshot, err = d.client.ChatQueueAction(context.Background(), threadID, action, id, revision)
		}
		mygo.RunOnMain(func() {
			view.queueBusy = false
			d.showChatError(err)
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
	slot := n.Column(ctx).Key("queue-banner").FillWidth().Padding(0, 22, 0, 22)
	state := n.Local(slot, "presence", func() chatQueuePresence { return chatQueuePresence{} })
	queue := view.snapshot.Thread.MessageQueue
	present := queue != nil && len(queue.Items) > 0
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
	if state.queue == nil {
		return
	}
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
		d.chatQueueBanner(ctx, view, queue, present && interactive)
	})
}

type chatQueuePresence struct {
	queue       *c.ChatMessageQueue
	exitAt      time.Time
	initialized bool
}

func (d *desktop) chatQueueBanner(ctx *n.Context, view *chatView, queue *c.ChatMessageQueue, present bool) {
	t, tr := d.theme, d.tr
	banner := n.Column(ctx).FillWidth().Margin(0, 0, -17, 0).Radius(16, 16, 0, 0).
		Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised").Alpha(.96)).Padding(4, 8, 20, 8)
	t.Tokens.Elevate(banner, "raised")
	banner.Children(func() {
		busy := !present || view.queueBusy || view.sending
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(6).Children(func() {
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				if queue.Paused {
					reasons := map[string]string{"archived": tr.ChatQueueReasonsArchived(), "blocked": tr.ChatQueueReasonsBlocked(), "failed": tr.ChatQueueReasonsFailed(), "plan": tr.ChatQueueReasonsPlan(), "stopped": tr.ChatQueueReasonsStopped()}
					if reason := reasons[queue.Reason]; reason != "" {
						n.Text(ctx, reason).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
					}
					if queue.Error != "" {
						t.FieldError(ctx, tr.UserError(errors.New(queue.Error), "userErrors.chat"))
					}
				}
			})
			action, label, icon := "pause", tr.ChatQueuePause(), "PauseCircleIcon"
			if queue.Paused {
				action, label, icon = "resume", tr.ChatQueueResume(), "PlayIcon"
			}
			control := t.Button(ctx.Key("queue-control"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
			}}).Shrink(0)
			if t.Tooltip(ctx, control, label).Clicked() {
				d.chatQueueAction(view, action, "")
			}
		})
		_, height := ctx.Size()
		n.Scroll(ctx).Label(tr.ChatQueueTitle()).FillWidth().MaxHeight(min(3*t.UIFontSize*1.5+36, .3*height)).Children(func() {
			n.Column(ctx).FillWidth().Children(func() {
				for _, item := range queue.Items {
					n.Row(ctx).Key(item.MessageID).FillWidth().MinHeight(30).Gap(8).AlignItems(n.Center).Children(func() {
						n.Icon(ctx, icons.Get("ListEndIcon", false)).Size(16, 16).Scale(-1, 1).
							TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
						preview := strings.Join(strings.Fields(item.Content), " ")
						if preview == "" {
							preview = tr.ChatQueueAttachmentsOnly()
						}
						details := []string{preview}
						var doc struct{ Images, Files, Contexts []json.RawMessage }
						if json.Unmarshal(item.Document, &doc) == nil {
							if count := len(doc.Images) + len(doc.Files); count > 0 {
								details = append(details, tr.ChatQueueAttachments(count))
							}
							if len(doc.Contexts) > 0 {
								details = append(details, tr.ChatQueueContexts(len(doc.Contexts)))
							}
						}
						summary := strings.Join(details, "\n")
						t.Tooltip(ctx, n.Text(ctx, preview).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize).Label(summary), summary).FontWeight(400)
						if t.Button(ctx, u.ButtonOptions{Label: tr.ChatQueueEdit(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy || view.draft == nil || view.composerMenu.importing || strings.TrimSpace(view.input) != "" || hasComposerContext(view) || view.presentedDraft().strip.hasAttachments, Children: func() { n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14) }}).Clicked() {
							d.chatQueueAction(view, "edit", item.MessageID)
						}
						if t.Button(ctx, u.ButtonOptions{Label: tr.ChatQueueRemove(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() { n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(14, 14) }}).Clicked() {
							d.chatQueueAction(view, "remove", item.MessageID)
						}
					})
				}
			})
		})
	})
}
