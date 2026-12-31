package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	core "github.com/JonZhang3/hearth/internal/core"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type chatTimelineProjection struct {
	snapshot    *c.ChatThreadSnapshot
	live        *c.ChatThreadSnapshot
	stopping    bool
	rows        []chatTurnRow
	footers     map[string]chatResponseFooter
	anchors     []chatMinimapAnchor
	window      *chatHistoryWindow
	nextMessage string // Where the window ends; each newer page moves it.
	historyPage *c.ChatPage
	historyRows int
	turns       map[string]*chatTimelineTurn
	// The latest loaded turn that changed files.
	changedTurn string
}

// dropPendingSend forgets a send that will not reach the transcript as sent.
func (view *chatView) dropPendingSend() {
	view.beforeSend, view.pendingSendID, view.flight = nil, "", nil
}

// Show a sent message as soon as the Runtime persists it, without waiting for
// the Provider to start the turn. Only a message that already failed and is
// waiting to return to the Composer stays hidden, so it never flashes in.
func (view *chatView) settleSendTimeline(snapshot *c.ChatThreadSnapshot) {
	id := view.pendingSendID
	if id == "" {
		return
	}
	for _, sub := range snapshot.Thread.ComposerSubmissions {
		if sub.MessageID == id && sub.WasQueued {
			view.dropPendingSend()
			return
		}
	}
	if (view.beforeSend != nil && !sameChatHistory(view.beforeSend.Thread, snapshot.Thread)) || slices.Contains(snapshot.Thread.FailedComposerMessageIDs, id) {
		view.dropPendingSend()
		return
	}
	for _, m := range snapshot.Messages {
		if m.ID != id {
			continue
		}
		if view.holdsRow(id, time.Now()) {
			// The copy is still rising into the room made for the row.
			return
		}
		if m.TurnID == "" && m.Status == "failed" && slices.ContainsFunc(snapshot.Thread.ComposerSubmissions, func(s c.ChatComposerSubmission) bool { return s.MessageID == id && s.Recovery == "pending" }) {
			return
		}
		if m.Status == "failed" {
			view.dropPendingSend()
			return
		}
		view.beforeSend, view.pendingSendID = nil, ""
		view.beginSendScroll(id)
		return
	}
}

func (view *chatView) timelineSnapshot() *c.ChatThreadSnapshot {
	if view.beforeSend != nil {
		return view.beforeSend
	}
	return view.snapshot
}

func (view *chatView) emptyTimeline() bool {
	s := view.timelineSnapshot()
	if s.Thread.Status == "running" {
		return false
	}
	var replies []*c.ChatMessage
	for i := range s.Messages {
		msg := &s.Messages[i]
		if slices.Contains(s.Thread.FailedComposerMessageIDs, msg.ID) {
			continue
		}
		if msg.Role != "assistant" {
			return false
		}
		replies = append(replies, msg)
	}
	if len(replies) > 0 {
		recovered, rejected := chatUnsentTurns(s)
		failures := chatFailureReplies(s, recovered, rejected)
		if slices.ContainsFunc(replies, func(m *c.ChatMessage) bool { return !failures.repeatedBy(m) }) {
			return false
		}
	}
	return len(view.history.messages) == 0 && len(view.history.activities) == 0 &&
		!slices.ContainsFunc(s.Activities, func(a c.ChatActivity) bool {
			return a.ConfigurationNotice() || chatLimitStands(&s.Thread, &a)
		})
}

// Snapshots and completed pages are replaced on the main thread. Scrolling only
// changes the viewport, so the visible list and its minimap share one projection.
func (view *chatView) timelineProjection() *chatTimelineProjection {
	p := &view.projection
	snapshot := view.timelineSnapshot()
	history := &view.history
	window := view.minimap.window
	var live *c.ChatThreadSnapshot
	nextMessage := ""
	if window != nil {
		history, snapshot, nextMessage = &window.history, window.snapshot, window.nextMessage
		if window.nextMessage == "" && view.snapshot != nil && view.snapshot.SnapshotSequence >= snapshot.SnapshotSequence {
			live = view.snapshot
		}
	}
	stopping := view.stopping && (window == nil || live != nil)
	historyRows := 0
	if window == nil {
		if before, activity := history.nextPage(snapshot); before != nil || activity != nil {
			historyRows = 1
		}
	}
	if p.historyPage == history.page && p.window == window && p.nextMessage == nextMessage && p.stopping == stopping && p.historyRows == historyRows &&
		sameChatTimelineInputs(p.snapshot, snapshot) && sameChatTimelineInputs(p.live, live) {
		p.snapshot, p.live = snapshot, live
		return p
	}
	var turns map[string]*chatTimelineTurn
	if p.window == window && p.snapshot != nil && snapshot != nil &&
		p.snapshot.Thread.ID == snapshot.Thread.ID && sameChatHistory(p.snapshot.Thread, snapshot.Thread) {
		turns = p.turns
	}
	*p = chatTimelineProjection{snapshot: snapshot, live: live, historyPage: history.page, window: window, nextMessage: nextMessage, stopping: stopping, historyRows: historyRows}
	transcript := history.transcript(snapshot)
	if window != nil {
		if live != nil {
			live = view.history.transcript(live)
		}
		transcript = scopeChatHistoryTranscript(transcript, live)
		stopping = stopping && transcript.Thread.Status == "running"
	}
	for _, a := range transcript.Activities {
		if a.IsTurnDiff() && a.Payload["fileCount"] != 0 && a.Payload["fileCount"] != float64(0) {
			p.changedTurn = (chatTimelineEntry{activity: &a}).turnID()
		}
	}
	if p.projectTurns(transcript, stopping, turns) {
		return p
	}
	entries := chatTimelineEntries(transcript)
	p.footers = chatResponseFooters(transcript, entries)
	p.rows = projectChatTurnRows(transcript, entries, stopping)
	return p
}

// Compare the inputs to grouping, response footers and historical scoping.
// The rest of the snapshot belongs to the Composer or other Chat surfaces.
func sameChatTimelineInputs(before, after *c.ChatThreadSnapshot) bool {
	if before == after {
		return true
	}
	if before == nil || after == nil || !sameChatTranscript(before, after) {
		return false
	}
	left, right := before.Thread, after.Thread
	return before.Execution == after.Execution && left.ID == right.ID && left.Status == right.Status &&
		reflect.DeepEqual(left.ActiveTurnID, right.ActiveTurnID) && reflect.DeepEqual(left.LatestTurn, right.LatestTurn) &&
		bytes.Equal(left.AgentTurn, right.AgentTurn) && sameChatHistory(left, right) &&
		slices.Equal(left.HistoryExcludedMessageKeys, right.HistoryExcludedMessageKeys) &&
		slices.Equal(left.FailedComposerMessageIDs, right.FailedComposerMessageIDs) &&
		reflect.DeepEqual(left.ComposerSubmissions, right.ComposerSubmissions)
}

const chatColumnMaxWidth = 768

// chatComposerFade is the band above the Composer where the timeline fades
// out; the Composer lane reserves it as top padding.
const chatComposerFade = u.ScrollEdgeFadeBottom

// chatTimelineFadeTop is the most the timeline fades at its top edge.
const chatTimelineFadeTop = u.ScrollEdgeFadeTop

// Limit the fades to the Composer column. The list owns the full viewport,
// including the scrollbar and the scrollable margins beside the Composer.
func chatTimelineFade(ctx *n.Context, geometry chatTimelineGeometry, composerHeight, detailsWidth, gutter float32, background n.Color) {
	if geometry.height <= 0 {
		return
	}
	top := float32(min(geometry.height, chatTimelineFadeTop, geometry.offset))
	n.Column(ctx.Key("timeline-fades")).Absolute().Top(0).Bottom(0).Left(gutter).Right(detailsWidth + gutter).
		AlignItems(n.Center).PassThrough().AccessHidden(true).Children(func() {
		n.Box(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).FillHeight().PassThrough().Draw(func(p *n.Painter, r n.Rect) {
			clear := background.Alpha(0)
			if top > 0 {
				p.FillGradient(n.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, n.LinearGradient{Angle: 180, From: background, To: clear}, 0)
			}
			fade := min(chatComposerFade, composerHeight)
			y := r.Y + r.H - composerHeight
			if fade > 0 {
				p.FillGradient(n.Rect{X: r.X, Y: y, W: r.W, H: fade}, n.LinearGradient{Angle: 180, From: clear, To: background}, 0)
			}
			if composerHeight > fade {
				p.Fill(n.Rect{X: r.X, Y: y + fade, W: r.W, H: composerHeight - fade}, background, 0)
			}
		})
	})
}

func (d *desktop) chatTimeline(ctx *n.Context, view *chatView, detailsWidth, composerHeight, gutter float32) {
	t, tr := d.theme, d.tr
	d.refreshChatQuestions(ctx, view)
	d.takeForwarded(ctx, view)
	projection := view.timelineLayoutProjection()
	rows, footers, historyRows := projection.rows, projection.footers, projection.historyRows
	history := &view.history
	window := projection.window
	if view.markdownLayout.promoted && view.flight == nil {
		view.markdownLayout.promoted = false
		if window == nil && view.timeline.AtEnd() && !view.scroll.held && !view.scroll.inputPending && !view.scroll.pointerDown {
			// The former whole-message row just became many shorter rows.
			// Place the tail using those rows instead of the old height.
			view.reading.Release()
			view.timeline.ScrollToEnd()
		}
	}
	if window != nil {
		history = &window.history
	}
	before, activity := history.nextPage(projection.snapshot)
	hasEarlier := before != nil || activity != nil
	view.timeline.Reading = &view.reading
	frame := ctx.Now()
	view.markdownFrame = frame
	viewport := n.Box(ctx).Key("timeline").Fill().MinHeight(0)
	viewport.OnUnmount(func() {
		if view.markdownFrame.Equal(frame) {
			view.newMessages.left = true
			view.clearChatMarkdown()
			view.timeline.Key = nil // Release the row slice captured by ItemKey.
			view.timeline.CopyText = nil
			view.projection = chatTimelineProjection{}
			view.scroll.layoutRows = nil
			view.scroll.geometry = chatTimelineGeometry{}
			view.scroll.movementBase = chatTimelineGeometry{}
			view.scroll.pointerDown = false
		}
	}).Children(func() {
		rowCount := len(rows) + historyRows
		bounds := viewport.LayoutBounds()
		height := max(0, bounds.H-composerHeight)
		topPadding := float32(0)
		if window != nil {
			topPadding = 24
		}
		// The viewport owns the scrollbar; the insets only reserve room for
		// conversation content beside the Details and above the Composer.
		view.timeline.CopyText = func(i int) string {
			if i < historyRows || i >= rowCount {
				return ""
			}
			row := rows[i-historyRows]
			if row.markdown != nil {
				return row.markdown.text()
			}
			if row.kind != "" || row.entry == nil || row.entry.message == nil || row.entry.reasoning() {
				return ""
			}
			message := row.entry.message
			if result, ok := row.entry.commandResult(); ok {
				return result.Command
			}
			if message.Role == "user" {
				body, _, _ := core.ChatUserContent(message.Content)
				return body
			}
			return message.Content
		}
		list := n.List(ctx, &view.timeline, rowCount).Fill().MinHeight(0).
			Padding(topPadding, detailsWidth, composerHeight, 0).ItemKey(func(i int) any {
			if i < historyRows {
				return "earlier"
			}
			return rows[i-historyRows].id
		})
		view.timelineTop = list.LayoutBounds().Y
		scroll := &view.scroll
		geometry := scroll.measure(ctx, &view.timeline, rows, historyRows, height, topPadding, bounds.W-detailsWidth, window, view.reading.EndSpace())
		view.acceptTimelineMovement(ctx, geometry)
		if _, _, inside := list.PointerPosition(); !inside {
			scroll.pointerDown = false
		}
		view.updateNewMessages(ctx, projection, geometry)
		view.updateTimelineFollow(ctx, list, geometry, projection)
		view.markdownWarmup.update(geometry, rows, historyRows, scroll.layoutWidth, d.theme.UIFontSize)
		list.ObserveInput(func(event n.InputEvent) {
			switch event.Kind {
			case n.InputPointerDown, n.InputPointerUp, n.InputKeyDown:
				view.noteTimelineInput(event)
			}
		}).HandleInput(func(event n.InputEvent) bool {
			if event.Kind == n.InputScroll {
				view.noteTimelineInput(event)
			}
			return false
		})
		tailFade := d.theme.Tokens.Animation("motion-slow", "easing-standard")
		tail, tailFading := view.sendTailRow(ctx, rows, tailFade)
		hold := history.hold
		history.hold.placed = true
		if hold.placed {
			history.hold = chatHistoryHold{}
		}
		list.Rows(func(row n.ListRow) {
			ctx := row.Context
			if row.Index < historyRows {
				d.chatEarlierRow(ctx, view, window, history)
				return
			}
			index := row.Index - historyRows
			item := rows[index]
			top := float32(chatRowTopPadding(index))
			if window != nil {
				top = 0
			}
			bottom := chatRowBottomPadding(rows, index, index == len(rows)-1)
			if index == len(rows)-1 && tail < 0 {
				// Room for the row of a message on its way.
				bottom += view.sendRoom(ctx.Now())
			}
			surface := n.Column(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).AlignSelf(n.Center).Padding(top, 20, bottom, 20)
			if tail >= 0 && index >= tail {
				// What follows a sent message waits for it to land.
				if tailFading {
					surface.AnimatePose(n.Pose{}, tailFade)
				} else {
					surface.AnimatePose(n.Pose{Fade: 1}, tailFade)
				}
			}
			if hold.placed && hold.row == item.id {
				view.reading.Mark(surface, true)
			}
			surface.Children(func() {
				if window == nil && item.startsAt(view.newMessages.divider) {
					d.chatNewDivider(ctx)
				}
				view.markdownRow = row.Index + 1
				d.renderChatTurnRow(ctx, view, item, footers)
				view.markdownRow = 0
			})
		})
		for _, state := range view.markdown {
			if state.blockFrame.Equal(frame) && len(state.mediaKeys) != 0 {
				state.media.dropInterest(state, false)
			}
		}
		first, last := view.timeline.Visible()
		previousWindow := view.markdownWindow
		view.markChatMarkdownViewport(first, last)
		if view.markdownWindow != previousWindow {
			d.prepareNearbyReplies(view, rows, historyRows)
		}
		if !ctx.WindowHidden() {
			d.prefetchChatImages(view, geometry, rows, historyRows, frame)
		}
		// Both ends read on until enough is loaded around the reader. A page's
		// rows count once they are laid out.
		if hasEarlier && !history.failed && geometry.nearLoadedStart() {
			d.loadEarlierChatPage(view, window)
		}
		if window != nil && !window.newerFailed && geometry.nearLoadedEnd() {
			d.loadNewerChatPage(view, window)
		}
		chatTimelineFade(ctx, geometry, composerHeight, detailsWidth, gutter, t.Tokens.Color("background"))
		d.chatTimelineMinimap(ctx, view, projection, geometry, list.LayoutBounds().W, detailsWidth)
		if window != nil && first <= 1 && (history.loading || history.failed) {
			n.Box(ctx.Key("earlier-status")).Absolute().Top(0).Left(0).Right(detailsWidth).Center().PassThrough().Children(func() {
				d.chatEarlierRow(ctx, view, window, history)
			})
		}
		if !geometry.ready {
			return
		}
		attention := view.agentAttention(projection, geometry)
		returnable := window != nil || len(rows) > 0 && scroll.departed && geometry.contentGap() >= chatScrollButtonDistance
		if !returnable && !attention.hidden {
			return
		}
		n.Column(ctx.Key("timeline-actions")).Absolute().Bottom(composerHeight + 12).Left(0).Right(detailsWidth).PaddingX(20).AlignItems(n.Center).Gap(6).PassThrough().Children(func() {
			if attention.hidden && d.chatAttentionButton(ctx.Key("agent-attention"), view, attention).Clicked() {
				d.showAgentRequest(ctx, view, attention)
			}
			if !returnable {
				return
			}
			if window != nil && window.nextMessage != "" && window.newerFailed && view.timeline.AtEnd() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatTimelineLoadNewer(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
					d.loadNewerChatPage(view, window)
				}
			}
			responding := window == nil && (view.sending || view.snapshot != nil && view.snapshot.Thread.Status == "running")
			loading := window != nil && window.loadingNewer && last == rowCount-1
			button := d.chatScrollButton(ctx.Key("scroll-to-bottom"), responding, loading)
			// The button sits over the timeline but outside the List, so the
			// wheel would stop at it; hand the List what is scrolled over it.
			button.HandleInput(func(event n.InputEvent) bool {
				if event.Kind != n.InputScroll || event.Mods&n.Shift != 0 || event.DY == 0 {
					return false
				}
				view.noteTimelineInput(event)
				geometry.scrollTo(geometry.offset+float64(event.DY), true)
				return true
			})
			if button.Clicked() {
				view.returnToLatest()
				view.timeline.Focus(ctx)
			}
		})
	})
}

// chatScrollButton returns to the end of the timeline. While the agent responds
// it shows the Sidebar's working motion, telling a reader scrolled away that more
// is coming below, and its arrow again once the pointer or keyboard reaches it.
// While the reader waits at the end for the next page, it shows a spinner.
func (d *desktop) chatScrollButton(ctx *n.Context, responding, loading bool) n.Element {
	t := d.theme
	button := t.ButtonBase(ctx, false).Size(32, 32).Center().Radius(32 / 2.0).
		Label(d.tr.ChatScrollToBottom()).
		TextColor(t.Tokens.Color("foreground"))
	d.chatFloatingGlass(button)
	button.Children(func() {
		value, content := "arrow", u.SwapContent{Icon: "ArrowDown01Icon"}
		if loading {
			value, content = "loading", u.SwapContent{Render: func(ctx *n.Context) { t.Spinner(ctx, "") }}
		} else if responding && !button.Hovered() && !button.FocusVisible() {
			value, content = "working", u.SwapContent{Render: func(ctx *n.Context) {
				sidebarRoutineActivity(ctx, d.agentActivityColor("working"))
			}}
		}
		t.ActionSwapIcon(ctx, u.ActionSwapOptions{Value: value, Content: content})
	})
	return button
}

// chatRowBottomPadding is the space below a row, last when no row follows it.
func chatRowBottomPadding(rows []chatTurnRow, index int, last bool) float32 {
	item := rows[index]
	switch {
	case item.markdown != nil && !item.markdown.last():
		return chatMarkdownBlockGap
	case last:
		return 24
	case item.kind == "worked" && index+1 < len(rows) && rows[index+1].kind == "folded" && rows[index+1].headed:
		// The rows it folds open right below it and own the gap after them.
		return 0
	case item.kind == "folded":
		// Right below the header, folded rows own the gap the header gives
		// up; elsewhere they take no room while their Turn is collapsed.
		if item.headed {
			return chatFoldedGap
		}
		return 0
	case item.liveProcess && index+1 < len(rows) && rows[index+1].liveProcess:
		return chatProcessGap
	case (item.kind == "working" || item.kind == "worked") && index+1 < len(rows) && chatCommandResultRow(rows[index+1]):
		return 8
	case chatCommandResultRow(item):
		// Its line ends right above the reply.
		return 0
	case item.kind == "" && item.entry.message != nil && !item.entry.reasoning():
		return 16
	case index+1 < len(rows) && chatUserMessageRow(rows[index+1]):
		// A reply's footer separates its Turn from the next message; a Turn
		// ending without one, as on a failure, keeps the same separation.
		return chatTurnEndGap
	}
	return 8
}

// chatTurnEndGap is the space a reply and its footer leave before the next
// user message.
const chatTurnEndGap = 16 + 28

func chatUserMessageRow(row chatTurnRow) bool {
	return row.kind == "" && (row.markdown == nil || row.markdown.index == 0) && row.entry != nil && row.entry.message != nil && row.entry.message.Role == "user"
}

func chatRowTopPadding(index int) float64 {
	if index == 0 {
		return 24
	}
	return 0
}

func (d *desktop) chatEarlierRow(ctx *n.Context, view *chatView, window *chatHistoryWindow, history *chatHistoryState) {
	t, tr := d.theme, d.tr
	height := float32(40)
	if window != nil {
		height = 24
	}
	n.Row(ctx).FillWidth().Height(height).Center().Gap(6).Children(func() {
		if history.loading {
			t.Spinner(ctx, tr.ChatLoadingEarlier())
		} else if history.failed {
			n.Text(ctx, tr.ChatLoadEarlierFailed()).Role(n.RoleStatus)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
				d.loadEarlierChatPage(view, window)
			}
		}
	})
}

func (d *desktop) chatMessage(ctx *n.Context, view *chatView, message c.ChatMessage, footer *chatResponseFooter, changes func()) {
	d.chatMessagePart(ctx, view, message, footer, changes, nil)
}

func (d *desktop) chatMessagePart(ctx *n.Context, view *chatView, message c.ChatMessage, footer *chatResponseFooter, changes func(), block *chatTimelineMarkdownBlock) {
	t, tr := d.theme, d.tr
	original := message
	root := t.Message(ctx.Key(message.ID), u.MessageOptions{From: u.MessageFrom(message.Role), Label: message.Role + " message"}, func(root n.Element, scope u.MessageContext) {
		t.MessageContent(ctx, scope).Children(func() {
			if message.Role == "user" && !view.snapshot.Execution.TranscriptOnly() && chatMessageEditing(view, message.ID) {
				d.chatUserMessageEditor(ctx, view)
				d.chatUserMessageActions(ctx, view, message)
				return
			}
			hasAssistantImage := false
			if block == nil || block.index == 0 {
				hasAssistantImage = d.chatAssistantImages(ctx, view, message)
			}
			if message.Role == "user" {
				sent := view.sentText(message)
				body, names, wrapped := core.ChatUserContent(sent.body)
				d.chatUserAttachments(ctx.Key("message-attachments"), view, message, names)
				message.Content, message.Document = body, sent.typed
				if wrapped {
					message.Document = nil
				}
			}
			if (message.Role != "user" && !hasAssistantImage) || strings.TrimSpace(message.Content) != "" {
				t.MessageBubble(ctx, scope, "").Children(func() {
					variant := u.BubbleGhost
					if chatMessageInBubble(message) {
						variant = u.BubbleUser
					}
					bubble := t.MessageBubbleContent(ctx, scope, u.MessageBubbleOptions{Variant: variant}, func() {
						body := func() { d.chatMarkdownPart(ctx, view, message, block) }
						if message.Role == "user" && chatUserBubbleCollapses(message.Content) {
							t.MessageBubbleCollapsible(ctx, view.bubbleState(message.ID), tr.ChatShowFullMessage(), tr.ChatShowLess(), view.holdChatBubble, body)
						} else {
							body()
						}
					})
					d.lightMessage(ctx, view, message.ID, bubble)
				})
			}
			if block == nil || block.last() {
				d.chatUserWords(ctx, view, original)
				changes()
				if message.Role == "user" {
					d.chatMessageFooter(ctx, view, root, original, message.CreatedAt)
				} else if footer != nil {
					d.chatMessageFooter(ctx, view, root, *footer.message, footer.completedAt)
				}
			}
		})
	})
	if b := root.LayoutBounds(); b.W > 0 {
		view.messageColumn = b
	}
	d.chatSendFlightRow(ctx, view, root, original)
}

// bubbleState is the collapse of a long user message's bubble.
func (view *chatView) bubbleState(id string) *u.MessageBubbleState {
	if view.bubbles == nil {
		view.bubbles = map[string]*u.MessageBubbleState{}
	}
	state := view.bubbles[id]
	if state == nil {
		state = &u.MessageBubbleState{}
		if f := view.flight; f != nil && f.id == id {
			// The row takes over as tall as its copy.
			*state = f.collapse
		}
		view.bubbles[id] = state
	}
	return state
}

// chatUserBubbleCollapses reports whether a user message is long enough to
// show collapsed.
func chatUserBubbleCollapses(content string) bool {
	return len(utf16.Encode([]rune(content))) > 420 || strings.Count(content, "\n") > 5
}

// chatDividerNotice marks a point in the Chat that is not part of a reply.
// action can be nil.
func (d *desktop) chatDividerNotice(ctx *n.Context, glyph, label string, action func()) {
	t := d.theme
	divider := func() {
		n.Box(ctx).Width(0).MinWidth(24).Grow(1).Height(1).Background(t.Tokens.Color("border")).AccessHidden(true)
	}
	n.Row(ctx).FillWidth().MinHeight(32).Gap(8).AlignItems(n.Center).Children(func() {
		divider()
		n.Icon(ctx, icons.Get(glyph, false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		n.Text(ctx, label).FontSize(t.UIFontSize).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		if action != nil {
			action()
		}
		divider()
	})
}

// chatFloatingGlass draws a button that floats over the timeline.
func (d *desktop) chatFloatingGlass(button n.Element) {
	t := d.theme
	t.Tokens.Elevate(button, "floating")
	button.Draw(func(p *n.Painter, r n.Rect) {
		round := r.H / 2
		u.PaintGlass(p, r, round, [4]float32{round, round, round, round}, 12, t.Tokens.Color("popover"), .72)
		if button.Hovered() {
			p.Fill(r, t.Tokens.Color("state-hover"), round)
		}
		// The hairline lies just outside, so the glass keeps its full size.
		const line = .5
		p.Stroke(n.Rect{X: r.X - line, Y: r.Y - line, W: r.W + 2*line, H: r.H + 2*line}, t.Tokens.Color("edge-strong"), round+line, line)
	})
}

func (d *desktop) chatActivity(ctx *n.Context, view *chatView, activity c.ChatActivity, sendFailed bool) {
	t, tr := d.theme, d.tr
	if activity.Kind == "file" && view.snapshot != nil && view.snapshot.ImportedHistory && !view.snapshot.Execution.TranscriptOnly() {
		if name, _ := activity.Payload["filename"].(string); name != "" {
			path, _ := activity.Payload["path"].(string)
			d.historyFileCard(ctx, c.HistoryFileRequest{WorktreeID: view.worktreeID, ThreadID: activity.ThreadID, HistoryFileRef: c.HistoryFileRef{Item: activity.ItemID, Turn: activity.TurnID, Name: name, Path: path}})
			return
		}
	}
	if activity.EventType == "chat.agent.execution" || activity.EventType == "chat.agent.summary" {
		d.chatAgentActivity(ctx, view, activity)
		return
	}
	if activity.EventType == c.ChatModelChanged {
		entries := d.chatHostCatalog(view)
		provider, _ := activity.Payload["provider"].(string)
		name := func(key string) string {
			id, _ := activity.Payload[key].(string)
			if _, model := selectedChatModel(entries, c.ChatThreadConfigurationInput{ProviderInstanceID: provider, ModelID: id}); model != nil && model.Name != "" {
				return model.Name
			}
			return id
		}
		label := tr.ChatModelChanged(name("previous"), name("current"))
		d.chatDividerNotice(ctx, "PackageIcon", label, nil)
		return
	}
	if activity.EventType == c.ChatProviderChanged {
		d.chatDividerNotice(ctx, "PackageIcon", d.chatProviderNotice(view, &activity), nil)
		return
	}
	if activity.EventType == c.ChatAccountChanged || activity.EventType == c.ChatAccountsExhausted {
		d.chatDividerNotice(ctx, "UserCircleIcon", d.chatAccountNotice(view, &activity), nil)
		return
	}
	if activity.EventType == "chat.turn.stopped" {
		n.Text(ctx, tr.ChatStoppedAfter(chatTurnDuration(chatStoppedDuration(activity), false))).
			FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		return
	}
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	if activity.Kind == "user-input" {
		d.chatQuestionHistory(ctx, view, activity)
		return
	}
	if activity.Kind == "approval" {
		// The composer owns actionable requests. A transcript entry only
		// records the scope and the decision that was actually delivered.
		var presentation struct{ Description, Request string }
		_ = json.Unmarshal(activity.Interaction, &presentation)
		description := chatNamedToolLabel(presentation.Description)
		if description == presentation.Request && activity.Payload["provider"] != "opencode" {
			description = chatApprovalRequestLabel(description)
		}
		label := tr.ChatResponseApproval()
		if activity.Payload["expired"] == true {
			label += " · " + tr.ChatResponseRequestExpired()
		}
		if decision := toolText(activity.Payload["decision"]); decision != "" {
			label += " · " + d.chatApprovalLabel(decision)
		}
		d.chatProcessDisclosure(ctx, view, activity.ID, label, "", description != "", nil, func() { n.Text(ctx, description).FillWidth().Wrap().Selectable().FontSize(t.UIFontSize) })
		return
	}
	if activity.Kind == "notice" || activity.Kind == "provider-status" {
		n.Text(ctx, activity.Title+" · "+activity.Detail).FillWidth().Wrap().Selectable().Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.UIFontSize)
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
		if activity.Title == "Pi" {
			detail = "Pi · " + detail
		}
		if activity.Payload["reason"] == "rate-limit" {
			detail = tr.ToolRateLimited()
			if resets := chatFailureResets(tr, activity.Payload, ctx.Now()); resets != "" {
				detail += " " + resets
			}
		}
		if activity.Payload["reason"] == "history-gap" {
			detail = tr.ToolHistoryGap()
		}
		if activity.Payload["reason"] == c.ChatWarningPluginsMissing {
			detail = tr.ToolPluginsMissing()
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
		running := activity.Status == "running"
		label, glyph := tr.ChatComposerContextCompacted(), "SodaCanCrushedIcon"
		muted := t.Tokens.Color("muted-foreground")
		tone := muted
		// Only a finished compaction leaves a crushed can behind.
		switch activity.Status {
		case "unknown":
			label, glyph = tr.ChatResponseCompactionUnknown(), "SodaCanIcon"
		case "running":
			label = tr.ChatComposerCompactingContext()
		case "resolved", "interrupted":
			label, glyph = tr.ChatComposerContextCompactionStopped(), "SodaCanIcon"
		case "failed":
			label, glyph, tone = tr.ChatComposerContextCompactionFailed(), "AlertCircleIcon", t.Tokens.Color("destructive")
		}
		n.Row(ctx).FillWidth().MinHeight(32).Padding(4, 4, 4, 2).Border(1, n.Transparent).Gap(6).AlignItems(n.Center).Role(n.RoleStatus).Label(label).Children(func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				if running {
					compactionStomp(ctx, tone)
					return
				}
				n.Icon(ctx, icons.Get(glyph, false)).Size(16, 16).TextColor(tone).AccessHidden(true)
			})
			if running {
				t.ThinkingShimmer(ctx, label)
			} else {
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(tone).Shrink(0)
			}
			if (running || activity.Status == "failed") && activity.Detail != "" {
				n.Text(ctx, activity.Detail).SingleLine().MinWidth(0).TextColor(muted).FontSize(t.UIFontSize)
			}
		})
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
		if activity.EventType == "turn.failed" {
			if activity.Payload["reason"] == c.ChatFailureOpenCodeOutcomeUnknown {
				n.Text(ctx, tr.ChatFailureOutcomeUnknown()).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
				return
			}
			if chatUsageLimited(&activity) {
				n.Column(ctx).FillWidth().Gap(6).Children(func() {
					if sendFailed {
						n.Text(ctx, tr.ChatFailureUnsentMark()).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground")).Role(n.RoleStatus)
					}
					if activity.Payload["reason"] == c.ChatFailureOpenCodeFreeUsageLimit {
						d.chatDividerNotice(ctx, "AlertCircleIcon", tr.ChatFailureFreeUsageLimit(), nil)
						return
					}
					expanded := view.expanded[activity.ID]
					d.chatDividerNotice(ctx, "AlertCircleIcon", chatLimitNotice(tr, activity.Payload, ctx.Now()), func() {
						open := expanded
						t.DisclosureButton(ctx, tr.ChatResponseDetails(), &open).AlignSelf(n.Center).Shrink(0)
						view.expanded[activity.ID] = open
					})
					// The Provider's own words can name the plan or who to ask.
					if expanded {
						n.Text(ctx, detail).FillWidth().Wrap().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Selectable()
					}
				})
				return
			}
		}
		cause := chatFailureCause(tr, activity.Payload, ctx.Now())
		if activity.EventType == "turn.failed" && sendFailed && (cause == "" || view.snapshot != nil && view.snapshot.Thread.SideMode == c.ChatSideModeReadOnly) {
			if view.snapshot != nil && view.snapshot.Thread.SideMode == c.ChatSideModeReadOnly && detail != "" {
				n.Text(ctx, detail).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert).Selectable()
				return
			}

			// The toast already explained the failure; the kept message only
			// needs to read as unsent.
			n.Text(ctx, tr.ChatFailureUnsentMark()).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground")).Role(n.RoleStatus)
			return
		}
		if activity.EventType == "turn.failed" {
			label := tr.ChatFailureReply()
			if sendFailed {
				label = tr.ChatFailureUnsentMark()
			}
			if cause != "" {
				label += " · " + cause
			} else if archivedChatFailure(detail) {
				label += " · " + tr.ChatFailureArchived()
			}
			expanded := view.expanded[activity.ID]
			// The row keeps one height whether or not the reason needs a control.
			row := n.Row(ctx.Key(activity.ID)).FillWidth().MinHeight(28).Gap(6).AlignItems(n.Center)
			// Truncation is measured in the last frame: a reason first laid
			// out asks for one more build so its full-text control appears.
			measured := n.Local(row, "failure-measured", func() bool { return false })
			row.Children(func() {
				n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("destructive")).AccessHidden(true)
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus).Shrink(0)
				if detail == "" {
					return
				}
				// A short reason reads in place; a long one opens in full below.
				reasonText := strings.TrimSpace(detail)
				full := expanded || strings.Contains(reasonText, "\n")
				if expanded {
					// The reason is laid out anew on collapse and measured again.
					*measured = false
				} else {
					reason := n.Text(ctx, reasonText).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Selectable().
						FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground"))
					full = full || reason.Truncated()
					if !*measured {
						*measured = true
						ctx.After(0)
					}
				}
				if full {
					open := expanded
					t.DisclosureButton(ctx, tr.ChatResponseDetails(), &open).AlignSelf(n.Center).Shrink(0)
					view.expanded[activity.ID] = open
				}
			})
			if expanded {
				n.Text(ctx, detail).FillWidth().Wrap().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Selectable()
			}
			return
		}
		n.Text(ctx, detail).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
		return
	}

	row := n.Column(ctx).Key(activity.ID).FillWidth().Gap(6)
	disclosure := n.Local(row, "agent-disclosure", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	row.Children(func() {
		if t.Button(ctx, u.ButtonOptions{Label: activity.Title, Variant: u.ButtonGhost}).Clicked() {
			view.expanded[activity.ID] = !view.expanded[activity.ID]
		}
		t.AgentDisclosureWithOptions(ctx, disclosure, view.expanded[activity.ID], u.AgentDisclosureOptions{LazyMount: true}, func() {
			detail := activity.Detail
			if detail == "" {
				raw, _ := json.MarshalIndent(activity.Payload, "", "  ")
				detail = string(raw)
			}
			n.Text(ctx, detail).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize)
		})
	})
}

// chatFailureCause names why a Turn failed, if the Runtime knows, and when a
// usage limit ends.
func chatFailureCause(tr i18n.Translator, payload map[string]any, now time.Time) string {
	switch payload["reason"] {
	case c.ChatFailureUsageLimit:
		cause := tr.ChatFailureUsageLimit()
		if resets := chatFailureResets(tr, payload, now); resets != "" {
			cause += " · " + resets
		}
		return cause
	case c.ChatFailureSignIn:
		return tr.ChatFailureSignIn()
	case c.ChatFailureSessionMissing:
		return tr.ChatFailureSessionMissing()
	case c.ChatFailureProviderStart:
		return tr.ChatFailureProviderStart()
	case c.ChatFailureProviderBusy:
		return tr.ChatFailureProviderBusy()
	}
	return ""
}

// chatLimitNotice tells what lifts a usage limit. A larger plan does not lift
// every one.
func chatLimitNotice(tr i18n.Translator, payload map[string]any, now time.Time) string {
	resets, beyondPlan := chatFailureResetTime(payload, now), payload["beyondPlan"] == true
	if resets.IsZero() {
		if beyondPlan {
			return tr.ChatFailureUsageLimit()
		}
		return tr.ChatFailureLimitRetryLater()
	}
	when := providerUsageResetTime(tr.Locale, resets, now)
	if beyondPlan {
		return tr.ChatFailureLimitEndsAt(when)
	}
	return tr.ChatFailureLimitRetryAt(when)
}

func chatFailureResets(tr i18n.Translator, payload map[string]any, now time.Time) string {
	resets := chatFailureResetTime(payload, now)
	if resets.IsZero() {
		return ""
	}
	return providerUsageResetAt(tr, &resets, now)
}

// chatFailureResetTime is zero when the end of a limit is unknown or past.
func chatFailureResetTime(payload map[string]any, now time.Time) time.Time {
	text, _ := payload["resetsAt"].(string)
	resets, err := time.Parse(time.RFC3339, text)
	if err != nil || !resets.After(now) {
		return time.Time{}
	}
	return resets
}

func archivedChatFailure(detail string) bool {
	return strings.Contains(strings.ToLower(detail), " is archived")
}

// chatProviderNotice says which Provider and model a Chat went on with. One
// that was removed since is named by its ID.
func (d *desktop) chatProviderNotice(view *chatView, activity *c.ChatActivity) string {
	entries := d.chatHostCatalog(view)
	name := func(providerKey, modelKey string) string {
		provider, _ := activity.Payload[providerKey].(string)
		model, _ := activity.Payload[modelKey].(string)
		if entry, known := selectedChatModel(entries, c.ChatThreadConfigurationInput{ProviderInstanceID: provider, ModelID: model}); known != nil {
			provider, model = entry.DisplayName, cmp.Or(known.Name, model)
		} else if at := slices.IndexFunc(entries, func(e c.ChatConfigurationProvider) bool { return e.InstanceID == provider }); at >= 0 {
			provider = entries[at].DisplayName
		}
		if model == "" {
			return provider
		}
		return provider + " · " + model
	}
	return d.tr.ChatProviderChanged(name("previousProvider", "previous"), name("provider", "current"))
}

// chatAccountNotice says which account a Chat moved to, or that none could
// take over from one at its limit.
func (d *desktop) chatAccountNotice(view *chatView, activity *c.ChatActivity) string {
	tr := d.tr
	text := func(key string) string { value, _ := activity.Payload[key].(string); return value }
	if activity.EventType == c.ChatAccountChanged {
		// Accounts are named as the lists of the Chat's host name them,
		// while they exist.
		state, known := d.chatHostAccounts(view, text("provider"), 0)
		named := func(key, label string) string {
			id := text(key)
			if id == "" {
				return tr.SettingsProviderAccountsSystemDefault()
			}
			if name := text(label); name != "" && !slices.ContainsFunc(state.Accounts, func(a c.ProviderManagedAccountSummary) bool { return a.AccountID == id }) {
				return name
			}
			if !known {
				return tr.ChatComposerAccount()
			}
			return d.providerAccountLabel(state, &id)
		}
		previous, current := named("previousAccountId", "previous"), named("currentAccountId", "current")
		if activity.Payload["automatic"] == true {
			return tr.ChatAccountChanged(previous, current)
		}
		return tr.ChatAccountSwitched(previous, current)
	}
	if at, err := time.Parse(time.RFC3339Nano, text("resetsAt")); err == nil {
		return tr.ChatAccountsExhausted(providerAccountTime(at))
	}
	return tr.ChatAccountsExhaustedUnknown()
}
