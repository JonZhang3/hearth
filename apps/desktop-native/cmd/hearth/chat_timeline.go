package main

import (
	"encoding/json"
	"errors"
	core "github.com/JonZhang3/hearth/internal/core"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) chatTimeline(ctx *n.Context, view *chatView, detailsWidth, composerHeight float32) {
	t, tr := d.theme, d.tr
	transcript := view.history.transcript(view.snapshot)
	if pending := view.pendingMessage; pending != nil && !slices.ContainsFunc(transcript.Messages, func(m c.ChatMessage) bool { return m.ID == pending.ID }) {
		display := *transcript
		display.Messages = append(slices.Clip(display.Messages), *pending)
		transcript = &display
	}
	entries := chatTimelineEntries(transcript)
	footers := chatResponseFooters(transcript, entries)
	rows := projectChatTurnRows(transcript, entries, view.stopping)
	historyRows := 0
	if before, activity := view.history.nextPage(view.snapshot); before != nil || activity != nil {
		historyRows = 1
	}
	anchored := view.sendAnchor != ""
	view.timeline.FollowEnd = !anchored
	view.timeline.FollowAnimation = &n.Animation{Duration: 150 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}
	frame := ctx.Now()
	view.markdownFrame = frame
	n.Box(ctx).Key("timeline").Fill().MinHeight(0).OnUnmount(func() {
		if view.markdownFrame.Equal(frame) {
			view.clearChatMarkdown()
		}
	}).Children(func() {
		rowCount := len(rows) + historyRows
		// The viewport owns the scrollbar; the insets only reserve room for
		// conversation content beside the Details and above the Composer.
		list := n.List(ctx, &view.timeline, rowCount+1).Fill().MinHeight(0).
			Padding(0, detailsWidth, composerHeight, 0).ItemKey(func(i int) any {
			if i < historyRows {
				return "earlier"
			}
			if i == rowCount {
				return "send-padding"
			}
			return rows[i-historyRows].id
		})
		height := max(0, list.LayoutBounds().H-composerHeight)
		anchorIndex := -1
		if anchored {
			for i, row := range rows {
				if row.id == "message:"+view.sendAnchor {
					anchorIndex = i + historyRows
					break
				}
			}
		}
		padding := float32(0)
		if anchorIndex >= 0 && height > 0 {
			padding = max(0, height-float32(view.timeline.RowsHeight(anchorIndex, rowCount)))
			if !view.sendPositioned {
				view.timeline.ScrollTo(anchorIndex, n.Start)
				view.sendPositioned = true
			}
			if padding == 0 && view.timeline.AtEnd() {
				view.timeline.FollowEnd = true
			}
		} else if anchorIndex >= 0 || anchored && view.sending {
			ctx.AnimationFrame()
		} else if anchored {
			view.sendAnchor = ""
			ctx.AnimationFrame()
		}
		list.HandleInput(func(event n.InputEvent) bool {
			wheel := event.Kind == n.InputScroll && event.Mods&n.Shift == 0
			key := event.Kind == n.InputKeyDown
			if wheel || key || event.Kind == n.InputPointerDown {
				view.minimap.jumpID = ""
			}
			up := wheel && event.DY < 0 || key && (event.Key == n.KeyUp || event.Key == n.KeyPageUp || event.Key == n.KeyHome)
			if up && view.sendAnchor != "" {
				view.sendAnchor = ""
				d.window.Invalidate()
			}
			down := wheel && event.DY > 0 && !event.Momentum ||
				key && (event.Key == n.KeyDown || event.Key == n.KeyPageDown || event.Key == n.KeyEnd)
			if down {
				view.timeline.ResumeEndFollowing()
			}
			return false
		})
		list.Rows(func(row n.ListRow) {
			ctx := row.Context
			if row.Index < historyRows {
				d.chatEarlierRow(ctx, view)
				return
			}
			if row.Index == rowCount {
				n.Box(ctx).Height(padding).AccessHidden(true)
				return
			}
			index := row.Index - historyRows
			item := rows[index]
			top, bottom := float32(0), float32(8)
			if index == 0 || item.id == "message:"+view.sendAnchor {
				top = 24
			}
			if item.kind == "" && item.entry.message != nil && !item.entry.reasoning() {
				bottom = 16
			}
			if index == len(rows)-1 {
				bottom = 24
			}
			surface := n.Column(ctx).FillWidth().MaxWidth(768).AlignSelf(n.Center).Padding(top, 20, bottom, 20)
			if fade := view.minimap.highlight(ctx, item.id, row.Index, &view.timeline); fade > 0 {
				color := t.Tokens.Color("accent")
				surface.Background(color.Alpha(fade))
			}
			surface.Children(func() {
				view.markdownRow = row.Index + 1
				d.renderChatTurnRow(ctx, view, item, footers, func() {
					_, rowTop := row.Element().LocalToWindow(0, 0)
					_, viewportTop := list.LocalToWindow(0, 0)
					view.timeline.PreserveRowTop(row.Index, float64(rowTop-viewportTop))
				})
				view.markdownRow = 0
			})
		})
		first, last := view.timeline.Visible()
		view.markChatMarkdownViewport(first, last)
		if historyRows > 0 && first <= 1 && last >= first && !view.history.failed && !view.timeline.AtEnd() {
			d.loadEarlierChat(view)
		}
		d.chatTimelineMinimap(ctx, view, rows, historyRows, list.LayoutBounds().W, height, detailsWidth)
		if first > last || view.timeline.AtEnd() || anchored && last >= rowCount-1 {
			return
		}
		n.Box(ctx).Absolute().Bottom(composerHeight + 12).Left(0).Right(detailsWidth).Center().PassThrough().Children(func() {
			button := t.Button(ctx, u.ButtonOptions{Label: tr.ChatScrollToBottom(), Variant: u.ButtonSecondary, Size: "icon-sm", Children: func() {
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16)
			}}).Radius(999)
			t.Tokens.Elevate(button, "raised")
			if button.Clicked() {
				view.sendAnchor = ""
				view.minimap.jumpID = ""
				view.timeline.ScrollToEnd()
			}
		})
	})
}

func (d *desktop) chatEarlierRow(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Height(40).Center().Gap(6).Children(func() {
		if view.history.loading {
			t.Spinner(ctx, tr.ChatLoadingEarlier())
			n.Text(ctx, tr.ChatLoadingEarlier()).Role(n.RoleStatus)
		} else if view.history.failed {
			n.Text(ctx, tr.ChatLoadEarlierFailed()).Role(n.RoleStatus)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
				d.loadEarlierChat(view)
			}
		}
	})
}

func (d *desktop) chatMessage(ctx *n.Context, view *chatView, message c.ChatMessage, footer *chatResponseFooter) {
	t, tr := d.theme, d.tr
	t.Message(ctx.Key(message.ID), u.MessageOptions{From: u.MessageFrom(message.Role), Label: message.Role + " message"}, func(root n.Element, scope u.MessageContext) {
		t.MessageContent(ctx, scope).Children(func() {
			if message.Role == "user" && !view.snapshot.Capabilities["remoteHistory"] && chatMessageEditing(view, message.ID) {
				d.chatUserMessageEditor(ctx, view)
				d.chatUserMessageActions(ctx, view, message)
				return
			}
			if message.Role == "user" {
				body, names, wrapped := core.ChatUserContent(message.Content)
				d.chatAttachments(ctx.Key("message-attachments"), view, message.ThreadID, message.Content, message.Document, false, false, names...)
				message.Content = body
				if wrapped {
					message.Document = nil
				}
			}
			if message.Role != "user" || strings.TrimSpace(message.Content) != "" {
				t.MessageBubble(ctx, scope, "").Children(func() {
					variant := u.BubbleGhost
					if message.Role == "user" && message.Source != "agent-notification" {
						variant = u.BubbleSoft
					}
					surface := t.MessageBubbleContent(ctx, scope, u.MessageBubbleOptions{Variant: variant}, func() {
						body := func() { d.chatMarkdown(ctx, view, message) }
						if message.Role == "user" && (len(utf16.Encode([]rune(message.Content))) > 420 || strings.Count(message.Content, "\n") > 5) {
							if view.bubbles == nil {
								view.bubbles = map[string]*u.MessageBubbleState{}
							}
							state := view.bubbles[message.ID]
							if state == nil {
								state = &u.MessageBubbleState{}
								view.bubbles[message.ID] = state
							}
							t.MessageBubbleCollapsible(ctx, state, tr.ChatShowFullMessage(), tr.ChatShowLess(), body)
						} else {
							body()
						}
					})
					if message.Status == "failed" {
						surface.TextColor(t.Tokens.Color("destructive"))
					}
				})
			}
			if message.Role == "user" {
				d.chatMessageFooter(ctx, view, root, message, message.CreatedAt)
			} else if footer != nil {
				d.chatMessageFooter(ctx, view, root, footer.message, footer.completedAt)
			}
		})
	})
}

func (d *desktop) chatActivity(ctx *n.Context, view *chatView, activity c.ChatActivity) {
	t, tr := d.theme, d.tr
	if activity.EventType == "chat.turn.stopped" {
		n.Text(ctx, tr.ChatStoppedAfter(chatTurnDuration(chatStoppedDuration(activity), false))).
			FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		return
	}
	if activity.EventType == "codex.diff.updated" {
		path, _ := activity.Payload["firstPath"].(string)
		count, _ := activity.Payload["fileCount"].(float64)
		if path != "" && count > 0 && t.Button(ctx, u.ButtonOptions{Label: tr.DiffViewerTurnFiles(int(count)), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
			turn := activity.LogicalTurnID
			d.sourceOpenDiff(view.snapshot.Thread.WorkspaceID, c.GitDiffSource{Kind: "chat-activity", ThreadID: activity.ThreadID, ActivityID: activity.ID, TurnID: &turn, Path: path})
		}
		return
	}
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	if activity.Kind == "user-input" {
		d.chatQuestionHistory(ctx, view, activity)
		return
	}
	if activity.Kind == "warning" {
		var payload struct {
			Description string `json:"description"`
		}
		_ = json.Unmarshal(activity.Interaction, &payload)
		detail := payload.Description
		if detail == "" {
			detail = activity.Detail
		}
		t.Alert(ctx, u.AlertOptions{Variant: u.AlertWarning, Icon: func() { n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(16, 16) }, Content: func() {
			t.AlertTitle(ctx, tr.ChatResponseWarning())
			if detail != "" {
				t.AlertDescription(ctx, u.AlertWarning, detail)
			}
		}})
		return
	}
	if activity.Kind == "compaction" {
		label := tr.ChatComposerContextCompacted()
		switch activity.Status {
		case "running":
			label = tr.ChatComposerCompactingContext()
		case "interrupted":
			label = tr.ChatComposerContextCompactionStopped()
		case "failed":
			label = tr.ChatComposerContextCompactionFailed()
		}
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			if activity.Status == "running" {
				t.Spinner(ctx, label)
			}
			n.Text(ctx, label).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		})
		if activity.Status == "failed" && activity.Detail != "" {
			n.Text(ctx, tr.UserError(errors.New(activity.Detail), "userErrors.chat")).TextColor(t.Tokens.Color("muted-foreground"))
		}
		return
	}

	if activity.Kind == "error" {
		detail := activity.Detail
		var interaction struct{ Description string }
		if json.Unmarshal(activity.Interaction, &interaction) == nil && interaction.Description != "" {
			detail = interaction.Description
		}
		if detail == "" {
			detail = activity.Title
		}
		n.Text(ctx, detail).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
		return
	}

	row := n.Column(ctx).Key(activity.ID).FillWidth().Gap(6)
	disclosure := n.Local(row, "agent-disclosure", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	row.Children(func() {
		label := activity.Title
		if activity.Kind == "approval" {
			label = tr.ChatResponseApproval()
		}
		if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost}).Clicked() {
			view.expanded[activity.ID] = !view.expanded[activity.ID]
		}
		t.AgentDisclosure(ctx, disclosure, view.expanded[activity.ID], func() {
			if activity.Kind == "approval" {
				for _, key := range []string{"command", "path", "reason", "message"} {
					if text, ok := activity.Payload[key].(string); ok && text != "" {
						n.Text(ctx, text).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize)
					}
				}
				if rules, _ := activity.Payload["alwaysPatterns"].(string); rules != "" {
					n.Text(ctx, tr.ChatPermissionOpenCodeRules()).FontSize(t.UIFontSize)
					n.Text(ctx, rules).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize)
				}
				if value, ok := activity.Payload["decision"].(string); ok {
					labels := map[string]string{"accept": tr.ChatResponseAccept(), "acceptForSession": tr.ChatResponseAcceptForSession(), "acceptAlways": tr.ChatResponseAcceptAlways(), "decline": tr.ChatResponseDecline(), "cancel": tr.ChatResponseCancel()}
					text := labels[value]
					if text == "" {
						text = tr.ChatResponseAnswered()
					}
					n.Text(ctx, text).FontSize(t.UIFontSize)
				}
				return
			}
			detail := activity.Detail
			if detail == "" {
				raw, _ := json.MarshalIndent(activity.Payload, "", "  ")
				detail = string(raw)
			}
			n.Text(ctx, detail).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize)
		})
	})
}
