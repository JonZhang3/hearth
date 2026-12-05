package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	core "github.com/JonZhang3/hearth/internal/core"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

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
	historyPage *c.ChatPage
	historyRows int
	anchorID    string
	anchorIndex int
}

// Show a sent message as soon as the Runtime persists it, without waiting for
// the Provider to start the turn. Only a message that already failed and is
// waiting to return to the Composer stays hidden, so it never flashes in.
func (view *chatView) settleSendTimeline(snapshot *c.ChatThreadSnapshot) {
	if view.beforeSend == nil {
		return
	}
	id := view.pendingSendID
	for _, sub := range snapshot.Thread.ComposerSubmissions {
		if sub.MessageID == id && sub.WasQueued {
			view.beforeSend, view.pendingSendID = nil, ""
			return
		}
	}
	if !bytes.Equal(view.beforeSend.Thread.Branch, snapshot.Thread.Branch) || slices.Contains(snapshot.Thread.FailedComposerMessageIDs, id) {
		view.beforeSend, view.pendingSendID = nil, ""
		return
	}
	for _, m := range snapshot.Messages {
		if m.ID != id {
			continue
		}
		if m.TurnID == "" && m.Status == "failed" && slices.ContainsFunc(snapshot.Thread.ComposerSubmissions, func(s c.ChatComposerSubmission) bool { return s.MessageID == id && s.Recovery == "pending" }) {
			return
		}
		view.beforeSend, view.pendingSendID = nil, ""
		view.leaveChatHistory()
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
	for _, msg := range s.Messages {
		if !slices.Contains(s.Thread.FailedComposerMessageIDs, msg.ID) {
			return false
		}
	}
	return len(view.history.messages) == 0 && len(view.history.activities) == 0 &&
		!slices.ContainsFunc(s.Activities, func(a c.ChatActivity) bool { return a.EventType == c.ChatModelChanged })
}

// Snapshots and completed pages are replaced on the main thread. Scrolling only
// changes the viewport, so the visible list and its minimap share one projection.
func (view *chatView) timelineProjection() *chatTimelineProjection {
	p := &view.projection
	snapshot := view.timelineSnapshot()
	history := &view.history
	window := view.minimap.window
	var live *c.ChatThreadSnapshot
	if window != nil {
		history, snapshot = &window.history, window.snapshot
		if window.nextMessage == "" && view.snapshot != nil && view.snapshot.SnapshotSequence >= snapshot.SnapshotSequence {
			live = view.snapshot
		}
	}
	stopping := view.stopping && (window == nil || live != nil)
	if p.snapshot == snapshot && p.live == live && p.historyPage == history.page && p.window == window && p.stopping == stopping {
		return p
	}
	*p = chatTimelineProjection{snapshot: snapshot, live: live, historyPage: history.page, window: window, stopping: stopping}
	transcript := history.transcript(snapshot)
	if window != nil {
		if live != nil {
			live = view.history.transcript(live)
		}
		transcript = scopeChatHistoryTranscript(transcript, live)
		stopping = stopping && transcript.Thread.Status == "running"
	}
	entries := chatTimelineEntries(transcript)
	p.footers = chatResponseFooters(transcript, entries)
	p.rows = projectChatTurnRows(transcript, entries, stopping)
	if window == nil {
		if before, activity := history.nextPage(snapshot); before != nil || activity != nil {
			p.historyRows = 1
		}
	}
	return p
}

// Streaming can add several lines in one layout. A critically damped spring
// carries the current scroll velocity into each new end position.
var chatFollowAnimation = n.Animation{Spring: n.SpringOptions{Duration: 800 * time.Millisecond, Precision: .1}}

// Ignore an isolated stall when advancing an animation, but count subsequent
// slow frames at their actual cadence, up to 100 ms of progress per frame.
type chatScrollClock struct {
	frame, resumed time.Time
	interval       time.Duration
}

func (c *chatScrollClock) advance(now time.Time) time.Duration {
	delta := now.Sub(c.frame)
	if c.frame.IsZero() {
		delta = 0
	}
	if delta <= 0 {
		c.frame = now
		return 0
	}
	stalled := delta >= 100*time.Millisecond && delta >= 2*c.interval
	c.frame, c.interval = now, delta
	if stalled {
		c.resumed = now
		return 0
	}
	return min(delta, 100*time.Millisecond)
}

// Keep small adjustments gentle. For a large backlog, close a fraction of
// the remaining distance per second, easing back up to speed after a stall.
func (c *chatScrollClock) followLimit(gap float64) float64 {
	ramp := 1.0
	if !c.resumed.IsZero() {
		ramp = min(1, c.frame.Sub(c.resumed).Seconds()/.25)
	}
	scale := max(1, min(c.interval, 100*time.Millisecond).Seconds()*60)
	return 3 + ramp*(max(3, gap/12)*scale-3)
}

type chatSendScroll struct {
	positioned, interrupted bool
	handedOff               bool
	started                 bool
	elapsed                 time.Duration
	distance                float64
}

func (v *chatView) beginSendScroll(id string) {
	v.reading.Release()
	v.sendAnchor = id
	v.sendScroll = chatSendScroll{}
	v.minimap.jumpID = ""
}

// Position the submitted row itself: changing tool and reply heights below it
// must not move it while the trailing spacer still fills the viewport.
func (v *chatView) positionSend(ctx *n.Context, index, end int, height, padding float32, holdProcess bool, delta time.Duration, limit float64) {
	m, list := &v.sendScroll, &v.timeline
	if m.interrupted {
		if padding == 0 {
			m.handedOff = true
			ctx.AnimationFrame()
		}
		return
	}
	row, inset, ready := list.ScrollAnchor()
	if !ready {
		ctx.AnimationFrame()
		return
	}
	current := list.RowsHeight(0, row) + inset
	anchor := list.RowsHeight(0, index)
	if !m.started {
		m.started = true
		m.distance = max(0, anchor-current)
		delta = 0
	}
	if !m.positioned {
		m.elapsed += delta
		left := max(0, 1-float64(m.elapsed)/float64(300*time.Millisecond))
		offset := m.distance * left * left * left
		if offset > .5 && !ctx.Preferences().ReduceMotion {
			if offset <= float64(height) {
				list.PreserveRowTop(index, offset)
			} else {
				scrollChatOffset(list, index, max(0, anchor-offset))
			}
			ctx.AnimationFrame()
			return
		}
		m.positioned = true
		list.ScrollTo(index, n.Start)
		if padding == 0 {
			ctx.AnimationFrame()
		}
		return
	}
	// A transient tool preview can consume the remaining spacer. Keep
	// the submitted prompt in place until reply text needs end-following.
	if padding > 0 || holdProcess {
		// After initial placement ListReading owns reflows. A new request
		// would release its measured end space just as a tool row shrinks.
		list.FollowEnd = false
		return
	}

	// A measurement may use up the spacer while the end is still below the
	// viewport. Continue from the last layout rather than elapsed wall time.
	gap := list.RowsHeight(0, end) - float64(height) - current
	if gap <= 1 || ctx.Preferences().ReduceMotion {
		list.ScrollToEnd()
		m.handedOff = true
	} else {
		step := limit * min(1, delta.Seconds()*60)
		scrollChatOffset(list, end, current+min(step, gap))
	}
	ctx.AnimationFrame()
}

// holdChatTitle gives a disclosure ownership of the viewport until the reader navigates.
func (v *chatView) holdChatTitle(title n.Element) {
	v.sendScroll.interrupted, v.sendScroll.handedOff = true, true
	v.reading.Mark(title, true)
}

func scrollChatOffset(list *n.ListState, end int, target float64) {
	row := sort.Search(end, func(i int) bool { return list.RowsHeight(0, i+1) > target })
	list.RestoreScrollAnchor(row, target-list.RowsHeight(0, row))
}

// chatTimelineScrollTo scrolls the timeline so target DIPs of its count rows
// lie above the viewport, clamped to the range a viewport of height shows,
// and reports whether that reached the end.
// Unlike scrollChatOffset, which restores a reading position once rows are
// measured, it moves the timeline this frame, as the reader scrolls it.
func chatTimelineScrollTo(list *n.ListState, count int, height, topPadding float32, target float64) bool {
	top := func(row int) float64 { return list.RowsHeight(0, row) }
	end := top(count) + float64(topPadding-height)
	target = max(0, min(end, target))
	next := min(count-1, sort.Search(count, func(i int) bool { return top(i+1) > target }))
	list.PreserveRowTop(next, float64(topPadding)+top(next)-target)
	return target >= end-.5
}

const chatColumnMaxWidth = 768

// chatComposerFade is the band above the Composer where the timeline fades
// out; the Composer lane reserves it as top padding.
const chatComposerFade = u.ScrollEdgeFadeBottom

// chatTimelineFadeTop is the most the timeline fades at its top edge.
const chatTimelineFadeTop = u.ScrollEdgeFadeTop

// Limit the fades to the Composer column. The list owns the full viewport,
// including the scrollbar and the scrollable margins beside the Composer.
func chatTimelineFade(ctx *n.Context, timeline *n.ListState, height, composerHeight, detailsWidth, gutter float32, background n.Color) {
	if height <= 0 {
		return
	}
	var top float32
	if row, inset, ready := timeline.ScrollAnchor(); ready {
		top = float32(min(float64(height), chatTimelineFadeTop, max(0, timeline.RowsHeight(0, row)+inset)))
	}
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
	projection := view.timelineProjection()
	rows, footers, historyRows := projection.rows, projection.footers, projection.historyRows
	history := &view.history
	window := projection.window
	if window != nil {
		history = &window.history
	}
	before, activity := history.nextPage(projection.snapshot)
	hasEarlier := before != nil || activity != nil
	// The spacer positions a short turn; the list owns following and manual scrolling.
	view.timeline.FollowEnd = window == nil
	view.timeline.Reading = &view.reading
	view.timeline.EndReached = nil
	if window != nil {
		view.timeline.EndReached = func(_ int) {
			if !window.newerFailed {
				d.loadNewerChatPage(view, window)
			}
		}
	}
	frame := ctx.Now()
	view.markdownFrame = frame
	viewport := n.Box(ctx).Key("timeline").Fill().MinHeight(0)
	viewport.OnUnmount(func() {
		if view.markdownFrame.Equal(frame) {
			view.clearChatMarkdown()
			view.timeline.Key = nil // Release the row slice captured by ItemKey.
			view.timeline.CopyText = nil
			view.timeline.EndReached = nil
			view.projection = chatTimelineProjection{}
		}
	}).Children(func() {
		rowCount := len(rows) + historyRows
		bounds := viewport.LayoutBounds()
		height := max(0, bounds.H-composerHeight)
		anchorIndex := -1
		if view.sendAnchor != "" && window == nil {
			if projection.anchorID != view.sendAnchor {
				projection.anchorID = view.sendAnchor
				key := "message:" + view.sendAnchor
				projection.anchorIndex = slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.id == key })
				if i := projection.anchorIndex; i > 0 {
					previous := rows[i-1].entry
					if previous != nil && previous.activity != nil && previous.activity.EventType == c.ChatModelChanged && previous.ordinal == rows[i].entry.ordinal {
						projection.anchorIndex--
					}
				}
			}
			if projection.anchorIndex >= 0 {
				anchorIndex = projection.anchorIndex + historyRows
			}
		}
		anchored := window == nil && view.sendAnchor != "" && !view.sendScroll.handedOff
		if !anchored {
			anchorIndex = -1
		}
		// MyGo animates changes relative to the last row. Once the send
		// anchor releases, the growing reply must be the actual list end.
		listCount := rowCount
		if anchored {
			listCount++
		}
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
			if row.kind != "" || row.entry == nil || row.entry.message == nil || row.entry.reasoning() {
				return ""
			}
			message := row.entry.message
			if message.Role == "user" {
				body, _, _ := core.ChatUserContent(message.Content)
				return body
			}
			return message.Content
		}
		list := n.List(ctx, &view.timeline, listCount).Fill().MinHeight(0).
			Padding(topPadding, detailsWidth, composerHeight, 0).ItemKey(func(i int) any {
			if i < historyRows {
				return "earlier"
			}
			if i == rowCount {
				return "send-padding"
			}
			return rows[i-historyRows].id
		})
		// Restoring a transcript can remeasure long Markdown rows over several
		// frames. A running turn needs a baseline at its restored position
		// before the next snapshot can append text.
		type followState struct {
			snapshot               *c.ChatThreadSnapshot
			width, height          float32
			live                   bool
			tailID, source, parsed string
			advancing              bool
		}
		follow := n.Local(list, "stream-follow", func() followState {
			return followState{snapshot: projection.snapshot, height: -1}
		})
		clock := n.Local(list, "scroll-clock", func() chatScrollClock { return chatScrollClock{} })
		delta := clock.advance(frame)
		var endGap float64
		if row, inset, ready := view.timeline.ScrollAnchor(); ready && height > 0 {
			endGap = max(0, view.timeline.RowsHeight(row, listCount)-inset-float64(height))
		}
		updated := follow.snapshot != projection.snapshot
		active := window == nil && (view.sending || projection.snapshot.Thread.Status == "running")
		if window != nil {
			follow.live = false
		}
		if active {
			follow.live = true
		} else if !updated && (endGap <= 1 || !view.timeline.AtEnd()) {
			follow.live = false
		}
		// A tool preview, a refreshed change tree and a new piece of prose
		// all resize rows. Only arriving reply text grants forward movement.
		// Parsing can present that text a frame after the snapshot.
		var tailID, source, parsed string
		if window == nil && len(rows) > 0 {
			tail := rows[len(rows)-1]
			if tail.kind == "" && tail.entry != nil && tail.entry.message != nil && tail.entry.message.Role == "assistant" {
				m := tail.entry.message
				tailID, source = m.ID, m.Content
				if state := view.markdown[m.ID]; state != nil {
					parsed = state.parsed
				}
			}
		}
		if tailID == "" || !follow.live {
			follow.advancing = false
		} else if tailID != follow.tailID || source != follow.source || parsed != follow.parsed {
			follow.advancing = true
		} else if endGap <= 1 {
			follow.advancing = false
		}
		follow.tailID, follow.source, follow.parsed = tailID, source, parsed
		view.reading.FollowTail = follow.advancing
		// A resized viewport must expose the bottom immediately, even if a
		// stream is still active or its last movement is settling.
		view.timeline.FollowAnimation = nil
		if follow.live {
			if follow.width != bounds.W-detailsWidth || follow.height != height {
				ctx.AnimationFrame()
			} else if height > 0 {
				view.timeline.FollowAnimation = &chatFollowAnimation
			}
		}
		follow.snapshot, follow.width, follow.height = projection.snapshot, bounds.W-detailsWidth, height
		if anchored && list.PressedInside() {
			view.sendScroll.interrupted = true
		}
		view.timeline.FollowMaxStep = clock.followLimit(endGap)
		padding := float32(0)
		if anchorIndex >= 0 && height > 0 {
			// A row that just came below the anchor has only an estimated
			// height until it is laid out. A spacer too short for the real
			// rows lets the list follow its end and move the reading position
			// for a frame, so size it from the measured rows alone, which is
			// never too short, and again once every row is measured.
			// Once the measured rows fill the view the spacer is gone, so later
			// rows never need waiting for; a reader who scrolled away is not
			// followed either.
			var below float64
			pending := false
			for i := anchorIndex; i < rowCount && below < float64(height); i++ {
				if view.timeline.RowMeasured(i) {
					below += view.timeline.RowsHeight(i, i+1)
				} else {
					pending = true
				}
			}
			padding = max(0, height-float32(below))
			if padding > 0 && !view.sendScroll.interrupted {
				if pending {
					ctx.AnimationFrame()
				}
				// The spacer is sized from the last layout's heights, so a row
				// that grows this frame makes the content a little taller than
				// the view until the next build. Following the end then would
				// push the submitted row up between this frame's layout passes
				// and the next build would pull it back: the Chat shakes. The
				// spacer holds the place instead; positionSend hands off to
				// end-following once the rows fill the view.
				view.timeline.FollowEnd = false
			}
			view.positionSend(ctx, anchorIndex, rowCount, height, padding, active && tailID == "", delta, view.timeline.FollowMaxStep)
		} else if anchorIndex >= 0 && !view.sendScroll.interrupted {
			// Not laid out yet: nothing to follow before the anchor is placed.
			view.timeline.FollowEnd = false
			ctx.AnimationFrame()
		} else if anchorIndex >= 0 || anchored && view.sending {
			ctx.AnimationFrame()
		} else if anchored {
			view.sendAnchor = ""
			ctx.AnimationFrame()
		}
		list.ObserveInput(func(event n.InputEvent) {
			if event.Kind == n.InputPointerDown {
				view.noteTimelineInput(event)
			}
		}).HandleInput(func(event n.InputEvent) bool {
			if event.Kind != n.InputPointerDown {
				view.noteTimelineInput(event)
			}
			d.maybeLoadNewerChat(view, window, rowCount, event)
			return false
		})
		list.Rows(func(row n.ListRow) {
			ctx := row.Context
			if row.Index < historyRows {
				d.chatEarlierRow(ctx, view, window, history)
				return
			}
			if row.Index == rowCount {
				n.Box(ctx).Height(padding).AccessHidden(true)
				return
			}
			index := row.Index - historyRows
			item := rows[index]
			top := float32(chatRowTopPadding(index, item.id, view.sendAnchor))
			if window != nil {
				top = 0
			}
			bottom := float32(8)
			if item.kind == "" && item.entry.message != nil && !item.entry.reasoning() {
				bottom = 16
			}
			if index == len(rows)-1 {
				bottom = 24
			} else if item.liveProcess && rows[index+1].liveProcess {
				bottom = chatProcessGap
			}
			surface := n.Column(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).AlignSelf(n.Center).Padding(top, 20, bottom, 20)
			surface.Children(func() {
				view.markdownRow = row.Index + 1
				d.renderChatTurnRow(ctx, view, item, footers)
				view.markdownRow = 0
			})
		})
		first, last := view.timeline.Visible()
		previousWindow := view.markdownWindow
		view.markChatMarkdownViewport(first, last)
		if view.markdownWindow != previousWindow {
			d.prepareNearbyReplies(view, rows, historyRows)
		}
		// Visible reflects the previous layout until the prepended rows are measured.
		if history.restoring {
			history.restoring = false
			ctx.AnimationFrame()
		} else if (!anchored || view.sendScroll.interrupted) && hasEarlier && first <= 1 && last >= first && !history.failed && (!view.timeline.AtEnd() || window != nil) {
			d.loadEarlierChatPage(view, window)
		}
		chatTimelineFade(ctx, &view.timeline, height, composerHeight, detailsWidth, gutter, t.Tokens.Color("background"))
		d.chatTimelineMinimap(ctx, view, projection, listCount, list.LayoutBounds().W, height, detailsWidth, topPadding)
		if window != nil && first <= 1 && (history.loading || history.failed) {
			n.Box(ctx.Key("earlier-status")).Absolute().Top(0).Left(0).Right(detailsWidth).Center().PassThrough().Children(func() {
				d.chatEarlierRow(ctx, view, window, history)
			})
		}
		const scrollButtonDistance = 100 // DIP
		nearLatest := window == nil && max(endGap, view.reading.EndSpace()) < scrollButtonDistance
		if listCount == 0 || first > last || nearLatest || anchored && !view.sendScroll.positioned && !view.sendScroll.interrupted {
			return
		}
		n.Box(ctx).Absolute().Bottom(composerHeight + 12).Left(0).Right(detailsWidth).Center().PassThrough().Children(func() {
			if window != nil && window.newerFailed && view.timeline.AtEnd() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatTimelineLoadNewer(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
					d.loadNewerChatPage(view, window)
				}
				return
			}
			// While the agent responds, the button shows the Sidebar's working
			// motion, telling a reader scrolled away that more is coming below.
			responding := window == nil && (view.sending || view.snapshot != nil && view.snapshot.Thread.Status == "running")
			button := t.ButtonBase(ctx.Key("scroll-to-bottom"), false).Size(32, 32).Center().Radius(32 / 2.0).
				Label(tr.ChatScrollToBottom()).
				TextColor(t.Tokens.Color("foreground"))
			t.Tokens.Elevate(button, "floating")
			// The button sits over the timeline but outside the List, so the
			// wheel would stop at it; hand the List what is scrolled over it.
			button.HandleInput(func(event n.InputEvent) bool {
				if event.Kind != n.InputScroll || event.Mods&n.Shift != 0 || event.DY == 0 {
					return false
				}
				row, inset, ready := view.timeline.ScrollAnchor()
				if !ready {
					return false
				}
				view.noteTimelineInput(event)
				d.maybeLoadNewerChat(view, window, rowCount, event)
				if chatTimelineScrollTo(&view.timeline, listCount, height, topPadding, view.timeline.RowsHeight(0, row)+inset+float64(event.DY)) && event.DY > 0 {
					// Reaching the end follows it again, as wheeling the
					// List itself there does.
					if window == nil {
						view.timeline.ScrollToEnd()
					} else if !window.newerFailed {
						d.loadNewerChatPage(view, window)
					}
				}
				return true
			})
			button.Draw(func(p *n.Painter, r n.Rect) {
				round := r.H / 2
				u.PaintGlass(p, r, round, [4]float32{round, round, round, round}, 12, t.Tokens.Color("popover"), .72)
				if button.Hovered() {
					p.Fill(r, t.Tokens.Color("state-hover"), round)
				}
				p.Stroke(r, t.Tokens.Color("edge-strong"), round, 1)
			})
			button.Children(func() {
				if responding {
					sidebarRoutineActivity(ctx, "working", d.agentActivityColor("working"))
					return
				}
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16).AccessHidden(true)
			})
			if button.Clicked() {
				view.leaveChatHistory()
				view.sendAnchor = ""
				view.minimap.jumpID = ""
				view.timeline.ScrollToEnd()
			}
		})
	})
}

func chatRowTopPadding(index int, id, sendAnchor string) float64 {
	if index == 0 || id == "message:"+sendAnchor {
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
			n.Text(ctx, tr.ChatLoadingEarlier()).Role(n.RoleStatus)
		} else if history.failed {
			n.Text(ctx, tr.ChatLoadEarlierFailed()).Role(n.RoleStatus)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
				d.loadEarlierChatPage(view, window)
			}
		}
	})
}

func (d *desktop) chatMessage(ctx *n.Context, view *chatView, message c.ChatMessage, footer *chatResponseFooter, changes func()) {
	t, tr := d.theme, d.tr
	t.Message(ctx.Key(message.ID), u.MessageOptions{From: u.MessageFrom(message.Role), Label: message.Role + " message"}, func(root n.Element, scope u.MessageContext) {
		t.MessageContent(ctx, scope).Children(func() {
			if message.Role == "user" && !view.snapshot.Execution.TranscriptOnly() && chatMessageEditing(view, message.ID) {
				d.chatUserMessageEditor(ctx, view)
				d.chatUserMessageActions(ctx, view, message)
				return
			}
			original := message
			hasAssistantImage := d.chatAssistantImages(ctx, view, message)
			var attachmentNames []string
			if message.Role == "user" {
				body, names, wrapped := core.ChatUserContent(message.Content)
				if message.Direct {
					attachmentNames = names
				} else {
					d.chatUserAttachments(ctx.Key("message-attachments"), view, message, names)
				}
				message.Content = body
				if wrapped {
					message.Document = nil
				}
			}
			if message.Direct || (message.Role != "user" && !hasAssistantImage) || strings.TrimSpace(message.Content) != "" {
				t.MessageBubble(ctx, scope, "").Children(func() {
					variant := u.BubbleGhost
					if message.Role == "user" && message.Source != "agent-notification" {
						variant = u.BubbleSoft
					}
					t.MessageBubbleContent(ctx, scope, u.MessageBubbleOptions{Variant: variant}, func() {
						if message.Role == "user" && message.Direct {
							d.chatUserAttachments(ctx.Key("message-attachments"), view, original, attachmentNames)
						}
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
							t.MessageBubbleCollapsible(ctx, state, tr.ChatShowFullMessage(), tr.ChatShowLess(), view.holdChatTitle, body)
						} else if strings.TrimSpace(message.Content) != "" || !message.Direct {
							body()
						}
					})
				})
			}
			changes()
			if message.Role == "user" {
				d.chatMessageFooter(ctx, view, root, original, message.CreatedAt)
			} else if footer != nil {
				d.chatMessageFooter(ctx, view, root, *footer.message, footer.completedAt)
			}
		})
	})
}

func (d *desktop) chatActivity(ctx *n.Context, view *chatView, activity c.ChatActivity, sendFailed bool) {
	t, tr := d.theme, d.tr
	if activity.Kind == chatBrowserCompletionKind {
		row := n.Row(ctx).FillWidth().MinWidth(0).Height(28).Padding(2, 4, 2, 2).
			Gap(6).AlignItems(n.Center).TextColor(t.Tokens.Color("faint-foreground"))
		row.Children(func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				n.Icon(ctx, icons.Get("BrowserIcon", false)).Size(16, 16).AccessHidden(true)
			})
			title := n.Text(ctx, activity.Title).Grow(1).MinWidth(0).SingleLine().FontSize(t.UIFontSize).FontWeight(400)
			t.TooltipIfTruncated(ctx, row, title, activity.Title)
		})
		return
	}
	if activity.Kind == "file" && view.snapshot != nil && view.snapshot.ImportedHistory && !view.snapshot.Execution.TranscriptOnly() {
		if name, _ := activity.Payload["filename"].(string); name != "" {
			path, _ := activity.Payload["path"].(string)
			d.historyFileCard(ctx, c.HistoryFileRequest{WorktreeID: view.worktreeID, ThreadID: activity.ThreadID, HistoryFileRef: c.HistoryFileRef{Item: activity.ItemID, Turn: activity.TurnID, Name: name, Path: path}})
			return
		}
	}
	if activity.EventType == "chat.agent.execution" || activity.EventType == "chat.agent.summary" {
		var payload struct {
			Agent      c.ChatAgent
			Continued  bool
			Executions []struct {
				Agent     c.ChatAgent
				Continued bool
			}
		}
		raw, _ := json.Marshal(activity.Payload)
		if json.Unmarshal(raw, &payload) == nil {
			render := func(a c.ChatAgent, continued bool) {
				label := a.Title
				if continued {
					label = tr.ChatAgentsContinued() + " · " + label
				}
				if a.ID != "" && t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline}).Clicked() {
					d.openChatAgent(view.snapshot.Thread.WorktreeID, a)
				}
			}
			render(payload.Agent, payload.Continued)
			for _, e := range payload.Executions {
				render(e.Agent, e.Continued)
			}
		}
		return
	}
	if activity.EventType == c.ChatModelChanged {
		entries := d.chatCatalogEntries(view)
		provider, _ := activity.Payload["provider"].(string)
		name := func(key string) string {
			id, _ := activity.Payload[key].(string)
			if _, model := selectedChatModel(entries, c.ChatThreadConfigurationInput{ProviderInstanceID: provider, ModelID: id}); model != nil && model.Name != "" {
				return model.Name
			}
			return id
		}
		label := tr.ChatModelChanged(name("previous"), name("current"))
		muted := t.Tokens.Color("muted-foreground")
		divider := func() {
			n.Box(ctx).Width(0).Grow(1).Height(1).Background(t.Tokens.Color("border")).AccessHidden(true)
		}
		n.Row(ctx).FillWidth().MinHeight(32).Gap(8).AlignItems(n.Center).Role(n.RoleStatus).Label(label).Children(func() {
			divider()
			n.Icon(ctx, icons.Get("PackageIcon", false)).Size(14, 14).Shrink(0).TextColor(muted).AccessHidden(true)
			n.Text(ctx, label).FontSize(t.UIFontSize).MinWidth(0).TextColor(muted)
			divider()
		})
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
		var presentation struct{ Description string }
		_ = json.Unmarshal(activity.Interaction, &presentation)
		label := tr.ChatResponseApproval()
		if activity.Payload["expired"] == true {
			label += " · " + tr.ChatResponseRequestExpired()
		}
		if decision := toolText(activity.Payload["decision"]); decision != "" {
			label += " · " + d.chatApprovalLabel(decision)
		}
		d.chatProcessDisclosure(ctx, view, activity.ID, label, "", presentation.Description != "", func() { n.Text(ctx, presentation.Description).FillWidth().Wrap().Selectable().FontSize(t.UIFontSize) })
		return
	}
	if activity.Kind == "retry" {
		label := tr.ChatResponseWriterRetrying()
		if attempt, ok := activity.Payload["attempt"].(float64); ok {
			label += fmt.Sprintf(" · %d", int(attempt))
			if maximum, ok := activity.Payload["maxAttempts"].(float64); ok {
				label += fmt.Sprintf("/%d", int(maximum))
			}
		}
		if next, ok := activity.Payload["next"].(float64); ok && next > 0 {
			label += " · " + time.UnixMilli(int64(next)).Local().Format("15:04:05")
		}
		if activity.Detail != "" {
			label += " · " + activity.Detail
		}
		n.Text(ctx, label).FillWidth().Wrap().Selectable().Role(n.RoleStatus).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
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
		label, glyph := tr.ChatComposerContextCompacted(), "ShrinkIcon"
		muted := t.Tokens.Color("muted-foreground")
		tone := muted
		switch activity.Status {
		case "unknown":
			label = tr.ChatResponseCompactionUnknown()
		case "running":
			label = tr.ChatComposerCompactingContext()
		case "resolved", "interrupted":
			label = tr.ChatComposerContextCompactionStopped()
		case "failed":
			label, glyph, tone = tr.ChatComposerContextCompactionFailed(), "AlertCircleIcon", t.Tokens.Color("destructive")
		}
		n.Row(ctx).FillWidth().MinHeight(32).Padding(4, 4, 4, 2).Border(1, n.Transparent).Gap(6).AlignItems(n.Center).Role(n.RoleStatus).Label(label).Children(func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				icon := n.Icon(ctx, icons.Get(glyph, false)).Size(16, 16).TextColor(tone).AccessHidden(true)
				if running && !ctx.Preferences().ReduceMotion {
					start := n.Local(icon, "pulse", func() time.Time { return ctx.Now() })
					icon.Opacity(float32(.75 + .25*math.Cos(math.Pi*ctx.Now().Sub(*start).Seconds())))
				}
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
			var alert string
			switch activity.Payload["reason"] {
			case c.ChatFailureOpenCodeFreeUsageLimit:
				alert = tr.ChatFailureFreeUsageLimit()
			case c.ChatFailureOpenCodeOutcomeUnknown:
				alert = tr.ChatFailureOutcomeUnknown()
			}
			if alert != "" {
				n.Text(ctx, alert).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
				return
			}
		}
		if activity.EventType == "turn.failed" && sendFailed {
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
			if archivedChatFailure(detail) {
				label += " · " + tr.ChatFailureArchived()
			}
			n.Row(ctx).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("destructive")).AccessHidden(true)
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
				if detail != "" {
					button := t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseDetails(), Variant: u.ButtonGhost, Size: "sm"})
					button.Expanded(view.expanded[activity.ID])
					if button.Clicked() {
						view.expanded[activity.ID] = !view.expanded[activity.ID]
					}
				}
			})
			if view.expanded[activity.ID] {
				n.Text(ctx, detail).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Selectable()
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

func archivedChatFailure(detail string) bool {
	return strings.Contains(strings.ToLower(detail), " is archived")
}

// noteTimelineInput records the reader taking over the timeline: scrolling,
// navigating or pressing it stops send positioning and minimap jumps, and
// going down rearms end-following once the end shows.
func (view *chatView) noteTimelineInput(event n.InputEvent) {
	wheel := event.Kind == n.InputScroll && event.Mods&n.Shift == 0
	key := event.Kind == n.InputKeyDown
	navigation := key && (event.Key == n.KeyUp || event.Key == n.KeyDown || event.Key == n.KeyPageUp || event.Key == n.KeyPageDown || event.Key == n.KeyHome || event.Key == n.KeyEnd || event.Key == n.KeySpace)
	if wheel || navigation || event.Kind == n.InputPointerDown {
		view.reading.Navigate()
		view.sendScroll.interrupted = true
		view.minimap.jumpID = ""
	}
	if view.minimap.loadingID != "" && (wheel && !event.Momentum || navigation || event.Kind == n.InputPointerDown) {
		view.minimap.cancelQuestionJump()
	}
	down := wheel && event.DY > 0 && !event.Momentum ||
		key && (event.Key == n.KeyDown || event.Key == n.KeyPageDown || event.Key == n.KeyEnd)
	if down {
		if view.timeline.AtEnd() && view.reading.EndSpace() >= 1 {
			view.reading.Release()
			view.timeline.ScrollToEnd()
			return
		}
		view.timeline.ResumeEndFollowing()
	}
}
