package main

import (
	"slices"
	"sort"
	"time"

	n "github.com/egoist/mygo/ui"
)

// chatTimelineGeometry describes the last presented layout of the transcript.
// MyGo may reserve physical scroll space below its last real row.
type chatTimelineGeometry struct {
	list                         *n.ListState
	count, first, last           int
	anchorRow                    int
	anchorID                     string
	height, topPadding           float64
	offset, inset, reservedSpace float64
	ready                        bool
}

func (g chatTimelineGeometry) rowTop(row int) float64 {
	return g.topPadding + g.list.RowsHeight(0, row)
}

// end is the offset that shows the last row.
func (g chatTimelineGeometry) end() float64 {
	return max(0, g.rowTop(g.count)-g.height)
}

// nearEnd reports whether the list shows its end, give or take slack DIPs:
// MyGo's end can differ from the laid-out end by a fraction of a DIP.
func (g chatTimelineGeometry) nearEnd(list *n.ListState, slack float64) bool {
	return list.AtEnd() || g.ready && g.contentGap() <= max(1, slack)
}

// chatTimelineAhead is how many viewports beyond the reader images load.
const chatTimelineAhead = 1.5

// chatHistoryAhead is how many viewports before either end of the loaded
// history the next page is read, so it is there before a fast scroll arrives.
const chatHistoryAhead = 8

// nearLoadedStart reports whether to read the page before the first loaded row.
func (g chatTimelineGeometry) nearLoadedStart() bool {
	return g.ready && g.offset < g.height*chatHistoryAhead
}

// nearLoadedEnd reports whether to read the page after the last loaded row.
func (g chatTimelineGeometry) nearLoadedEnd() bool {
	return g.ready && g.rowTop(g.count)-g.offset-g.height < g.height*chatHistoryAhead
}

func (g chatTimelineGeometry) contentGap() float64 {
	if !g.ready {
		return 0
	}
	// Unmeasured rows can contribute to positioning estimates, but may
	// not be the only reason to advertise content below the reader.
	if g.list.RowMeasured(g.count - 1) {
		return g.rowTop(g.count) - g.offset - g.height
	}
	known := g.rowTop(g.first) - g.offset - g.height
	for i := g.first; i < g.count && known < chatScrollButtonDistance; i++ {
		if g.list.RowMeasured(i) {
			known += g.list.RowsHeight(i, i+1)
		}
	}
	return known
}

func (g chatTimelineGeometry) scrollTo(target float64, useReservedSpace bool) {
	if !g.ready {
		return
	}
	end := g.rowTop(g.count) - g.height
	if useReservedSpace {
		end += g.reservedSpace
	}
	target = max(0, min(end, target))
	row := min(g.count-1, sort.Search(g.count, func(i int) bool { return g.rowTop(i+1) > target }))
	g.list.PreserveRowTop(row, g.rowTop(row)-target)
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

const chatScrollButtonDistance = 100 // DIP

// chatTimelineScroll owns the Chat's scroll intent. ListState and ListReading
// continue to measure rows and retain positions through reflow.
type chatTimelineScroll struct {
	layoutRows                []chatTurnRow
	layoutWindow              *chatHistoryWindow
	layoutHeader              int
	layoutWidth               float32
	geometry                  chatTimelineGeometry
	movementBase              chatTimelineGeometry
	reveal, jumpID            string
	followAfterReveal         string
	jumpFrom                  float64
	jumpStart                 time.Time
	held, departed            bool
	pointerDown, inputPending bool
	direction                 int
	inputAt                   time.Time
	inputFollowing            bool // the list showed its end, followed, when the pending input began
	tailID, source, parsed    string
	active, advancing         bool
	planCollapse              *chatPlanCollapse
}

type chatPlanReadingPosition struct {
	rowID     string
	offset    float64
	following bool
}

type chatPlanCollapse struct {
	position chatPlanReadingPosition
	from     float64
	started  time.Time
	motion   n.Animation
}

func (v *chatView) chatPlanReadingPosition() chatPlanReadingPosition {
	s := &v.scroll
	g := s.geometry
	row := v.markdownRow - 1
	if index := row - s.layoutHeader; g.ready && index >= 0 && index < len(s.layoutRows) && row >= g.first && row <= g.last {
		return chatPlanReadingPosition{
			rowID:     s.layoutRows[index].id,
			offset:    g.offset - g.rowTop(row),
			following: s.layoutWindow == nil && !s.held && !s.inputPending && g.nearEnd(&v.timeline, 1),
		}
	}
	return chatPlanReadingPosition{}
}

// Closing gives the scroll range back to the real transcript. The manual
// ListReading anchor used on opening can otherwise retain space past its end.
func (v *chatView) settleChatPlan(ctx *n.Context, opened chatPlanReadingPosition, motion n.Animation) {
	current := v.chatPlanReadingPosition()
	if current.rowID == "" {
		return
	}
	if opened.rowID != current.rowID {
		opened = current
	}
	v.cancelTimelinePosition()
	v.reading.Release()
	v.scroll.held = !opened.following
	if opened.following {
		v.scroll.departed = false
	}
	if ctx.Preferences().ReduceMotion {
		motion.Duration = 0
	}
	from := current.offset
	if distance := opened.offset - from; distance > v.scroll.geometry.height || distance < -v.scroll.geometry.height {
		from = opened.offset
	}
	v.scroll.planCollapse = &chatPlanCollapse{position: opened, from: from, started: ctx.Now(), motion: motion}
	ctx.Invalidate()
}

func (v *chatView) updateChatPlanCollapse(ctx *n.Context, g chatTimelineGeometry, p *chatTimelineProjection) bool {
	s := &v.scroll
	c := s.planCollapse
	if c == nil {
		return false
	}
	index := slices.IndexFunc(p.rows, func(row chatTurnRow) bool { return row.id == c.position.rowID })
	if index < 0 {
		s.planCollapse = nil
		return false
	}
	elapsed := ctx.Now().Sub(c.started)
	if c.position.following {
		v.timeline.ScrollToEnd()
	} else if g.ready {
		offset := c.position.offset
		if elapsed < c.motion.Duration {
			progress := c.motion.Ease(float32(elapsed) / float32(c.motion.Duration))
			offset = c.from + (offset-c.from)*float64(progress)
		}
		// MyGo clamps against the row heights measured in this layout.
		v.timeline.PreserveRowTop(index+p.historyRows, -offset)
	}
	if elapsed >= c.motion.Duration && g.ready {
		s.planCollapse = nil
	}
	ctx.AnimationFrame()
	return true
}

func (s *chatTimelineScroll) measure(ctx *n.Context, list *n.ListState, rows []chatTurnRow, header int, height, top, width float32, window *chatHistoryWindow, reservedSpace float64) chatTimelineGeometry {
	count := header + len(rows)
	first, last := list.Visible()
	row, inset, laidOut := list.ScrollAnchor()
	g := chatTimelineGeometry{list: list, count: count, first: first, last: last, height: float64(height), topPadding: float64(top), reservedSpace: reservedSpace, inset: inset, offset: s.geometry.offset}
	previous := s.geometry
	sameRows := len(rows) == len(s.layoutRows) &&
		(len(rows) == 0 || &rows[0] == &s.layoutRows[0] || slices.EqualFunc(rows, s.layoutRows, func(a, b chatTurnRow) bool { return a.id == b.id }))
	sameLayout := sameRows && s.layoutWindow == window && s.layoutHeader == header && s.layoutWidth == width &&
		previous.height == g.height && previous.topPadding == g.topPadding
	g.ready = laidOut && sameLayout && height > 0 && row >= 0 && row < count && list.RowMeasured(row)
	if g.ready {
		g.anchorRow = row
		if row >= header {
			g.anchorID = rows[row-header].id
		}
		g.offset = max(0, list.RowsHeight(0, row)+inset)
	} else if count > 0 && height > 0 && !sameLayout {
		ctx.AnimationFrame()
	}
	if s.layoutWindow != window {
		s.movementBase = chatTimelineGeometry{}
	}
	s.layoutRows, s.layoutHeader, s.layoutWidth, s.layoutWindow = rows, header, width, window
	s.geometry = g
	return g
}

func (v *chatView) beginSendScroll(id string) {
	if f := v.flight; f != nil {
		if f.id == id {
			return
		}
		v.endSendFlight()
	}
	if v.minimap.window == nil && !v.scroll.held && !v.scroll.inputPending && !v.scroll.pointerDown {
		v.scroll.reveal, v.scroll.followAfterReveal = id, ""
	}
}

// holdChatTitle gives a disclosure ownership of the viewport without turning
// a click or the resulting reflow into an upward navigation.
func (v *chatView) holdChatTitle(anchor n.Element) {
	v.cancelTimelinePosition()
	v.scroll.held, v.scroll.inputPending = true, false
	v.reading.Mark(anchor, true)
}

// holdChatReflow keeps a control in place while a change of presentation
// reflows the rows around it. A reader following the end keeps following it.
func (v *chatView) holdChatReflow(anchor n.Element) {
	s := &v.scroll
	if !s.held && v.minimap.window == nil && (s.active || s.geometry.nearEnd(&v.timeline, 1)) {
		return
	}
	v.holdChatTitle(anchor)
}

// holdChatBubble keeps the top of a user message's text in place as the message
// opens or closes, whatever the attachments above it do. Closing one whose top
// has scrolled away holds the button instead. The keyboard can reach the button
// out of view: with neither in view, the message comes into view.
func (v *chatView) holdChatBubble(frame, button n.Element, opening bool) {
	g := v.scroll.geometry
	top := v.timelineTop + min(chatTimelineFadeTop, float32(max(0, g.offset)))
	bottom := v.timelineTop + float32(g.height)
	text, control := frame.LayoutBounds().Y, button.LayoutBounds()
	textShows := text >= top && text < bottom
	controlShows := control.Y+control.H > top && control.Y < bottom
	switch {
	case textShows, opening && controlShows:
		v.holdChatTitle(frame)
	case controlShows:
		v.holdChatTitle(button)
	default:
		v.cancelTimelinePosition()
		v.scroll.held, v.scroll.inputPending = true, false
		v.timeline.ScrollTo(v.markdownRow-1, n.Start)
	}
}

func (v *chatView) cancelTimelinePosition() {
	v.cancelTimelineJump()
	v.scroll.followAfterReveal = ""
}

func (v *chatView) cancelTimelineJump() {
	v.scroll.reveal, v.scroll.jumpID = "", ""
	v.scroll.planCollapse = nil
	v.minimap.cancelQuestionJump()
}

func (v *chatView) returnToLatest() {
	v.resumeFollowing()
	v.leaveChatHistory()
	v.scroll.pointerDown = false
	v.timeline.ScrollToEnd()
	v.markdownWarmup = chatMarkdownWarmup{}
}

// resumeFollowing drops what holds the timeline away from its end.
func (v *chatView) resumeFollowing() {
	v.cancelTimelinePosition()
	v.scroll.held, v.scroll.departed, v.scroll.inputPending = false, false, false
}

// noteTimelineInput records intent; the layout confirms whether the main list
// actually moved. A wheel event over a nested scroll may never reach it.
func (v *chatView) noteTimelineInput(event n.InputEvent) {
	s := &v.scroll
	switch event.Kind {
	case n.InputPointerDown:
		if event.Button == 0 {
			v.cancelTimelineJump()
			s.pointerDown, s.inputPending = true, false
		}
		return
	case n.InputPointerUp:
		if event.Button == 0 {
			s.pointerDown = false
		}
		return
	}
	direction := 0
	switch {
	case event.Kind == n.InputScroll && event.Mods&n.Shift == 0:
		if event.DY < 0 {
			direction = -1
		} else if event.DY > 0 {
			direction = 1
		}
	case event.Kind == n.InputKeyDown:
		switch event.Key {
		case n.KeyUp, n.KeyPageUp, n.KeyHome:
			direction = -1
		case n.KeyDown, n.KeyPageDown, n.KeyEnd:
			direction = 1
		case n.KeySpace:
			direction = 1
			if event.Mods&n.Shift != 0 {
				direction = -1
			}
		}
	}
	if direction != 0 {
		if v.markdownWarmup.direction != direction {
			v.markdownWarmup = chatMarkdownWarmup{}
		}
		v.cancelTimelinePosition()
		v.reading.Navigate()
		s.awaitTimelineMovement(direction, event.Time)
	}
}

// awaitTimelineMovement waits for the layout to show whether input moved the
// list in direction, and remembers whether the reader was following the end.
func (s *chatTimelineScroll) awaitTimelineMovement(direction int, at time.Time) {
	if !s.inputPending {
		s.inputFollowing = !s.held && s.geometry.ready && s.geometry.list.AtEnd()
	}
	s.inputPending, s.direction, s.inputAt = true, direction, at
}

func (v *chatView) acceptTimelineMovement(ctx *n.Context, current chatTimelineGeometry) {
	s := &v.scroll
	previous := s.movementBase
	if current.ready {
		// An insertion can invalidate geometry for one frame. Keep the last
		// presented anchor so input applied in that frame is still observable.
		s.movementBase = current
	}
	if s.inputPending {
		// MyGo may lay out once before a wheel animation starts moving.
		remaining := 300*time.Millisecond - ctx.Now().Sub(s.inputAt)
		if remaining <= 0 {
			s.inputPending = false
			// Upward input that moved nothing, as over a nested scroll, leaves the
			// reader at the end, which may have grown while following paused.
			if s.inputFollowing && !s.held && v.minimap.window == nil {
				v.timeline.ScrollToEnd()
			}
		} else {
			ctx.After(remaining)
		}
	}
	if !previous.ready || !current.ready || !s.inputPending && !s.pointerDown {
		return
	}
	row := previous.anchorRow
	if previous.anchorID == "" {
		if row >= s.layoutHeader {
			return
		}
	} else if index := row - s.layoutHeader; index < 0 || index >= len(s.layoutRows) || s.layoutRows[index].id != previous.anchorID {
		index = slices.IndexFunc(s.layoutRows, func(item chatTurnRow) bool { return item.id == previous.anchorID })
		if index < 0 {
			return
		}
		row = index + s.layoutHeader
	}
	// Compare keyed positions using the current heights so inserts or reflow
	// above the reader do not count as user movement.
	movement := current.offset - (current.list.RowsHeight(0, row) + previous.inset)
	if movement < -.5 || movement > .5 {
		direction := 1
		if movement < 0 {
			direction = -1
		}
		if !s.inputPending || direction == s.direction {
			v.markdownWarmup.direction = direction
		}
	}
	if movement < -.5 && (!s.inputPending || s.direction < 0) {
		v.reading.Navigate()
		s.held, s.departed, s.inputPending = true, true, false
		s.followAfterReveal = ""
	}
	if (movement > .5 || s.inputPending && s.direction > 0) && current.contentGap() <= 1 && v.minimap.window == nil && (s.held || s.departed) {
		s.held, s.departed, s.inputPending = false, false, false
		// Subsequent layouts can follow MyGo's physical end again.
		if current.reservedSpace > 1 {
			v.reading.Release()
		}
		v.timeline.FollowEnd = true
		v.timeline.ResumeEndFollowing()
	}
}

func (v *chatView) updateTimelineFollow(ctx *n.Context, list n.Element, g chatTimelineGeometry, p *chatTimelineProjection) {
	s := &v.scroll
	// Only input upward can leave the end. Pausing for input toward it would let
	// go of an end that grows meanwhile, as at the tail of a trackpad's momentum.
	follow := p.window == nil && !s.held && (!s.inputPending || s.direction > 0)
	// Keep the List eligible to follow during a reflow. ListReading
	// holds the current position during selection and until reply text
	// overflows, without losing MyGo's eligibility to follow on release.
	v.timeline.FollowEnd = follow
	v.timeline.FollowAnimation = nil
	v.timeline.FollowMaxStep = 0
	v.reading.FollowTail = false
	if v.updateSendFlight(ctx, g, follow) {
		return
	}
	if v.updateChatPlanCollapse(ctx, g, p) {
		return
	}
	if g.ready && s.jumpID != "" {
		row := chatTimelineMessageRow(p, s.jumpID)
		if row < 0 {
			s.jumpID = ""
		} else {
			end := g.end()
			target := min(end, g.rowTop(row))
			// A row inside a reply has no space of its own above it, so it stops
			// below the fade at the timeline's top.
			if p.rows[row-p.historyRows].id == s.jumpID {
				target = max(0, target-chatTimelineFadeTop)
			}
			progress := min(1, max(0, float64(ctx.Now().Sub(s.jumpStart))/float64(250*time.Millisecond)))
			if ctx.Preferences().ReduceMotion {
				progress = 1
			}
			left := 1 - progress
			g.scrollTo(target+(s.jumpFrom-target)*left*left*left, false)
			if progress == 1 {
				s.jumpID = ""
				if target >= end-1 {
					s.awaitTimelineMovement(1, ctx.Now())
				}
			}
			ctx.AnimationFrame()
			return
		}
	}
	if s.reveal != "" && p.window == nil && g.ready {
		index := chatTimelineMessageRow(p, s.reveal)
		switch {
		case index < 0:
			s.reveal = ""
		case !v.timeline.RowMeasured(index):
			// A burst can append the message beyond the list's overscan.
			// Ask MyGo to materialize the row before using its height.
			v.timeline.ScrollIntoView(index)
			ctx.AnimationFrame()
			return
		default:
			id := s.reveal
			s.reveal = ""
			top, bottom := g.rowTop(index), g.rowTop(index+1)
			if top < g.offset || bottom > g.offset+g.height {
				if g.rowTop(g.count)-top <= g.height {
					// The prompt and the Turn's rows below it fit: show them
					// at the end, where the list keeps following the reply.
					v.timeline.ScrollToEnd()
					ctx.AnimationFrame()
					return
				}
				align := n.End
				if top < g.offset || bottom-top > g.height {
					align = n.Start
				}
				if bottom-top > g.height {
					s.followAfterReveal = id
				}
				v.timeline.ScrollTo(index, align)
				ctx.AnimationFrame()
				return
			}
		}
	}
	var id, source, parsed string
	parsePending := false
	if len(p.rows) > 0 {
		tail := p.rows[len(p.rows)-1]
		if tail.kind == "" && tail.entry != nil && tail.entry.message != nil && tail.entry.message.Role == "assistant" {
			id, source = tail.entry.message.ID, tail.entry.message.Content
			if state := v.markdown[id]; state != nil {
				parsed = state.parsed
				parsePending = state.busy || state.parsed != state.wanted
			}
		}
	}
	active := v.sending || p.snapshot.Thread.Status == "running"
	gap := g.contentGap()
	switch {
	case !follow:
		s.advancing = false
	case active || s.active:
		// Whatever the Turn appends or grows at the end is followed.
		s.advancing = true
	case id != "" && s.tailID == id && s.advancing && (source != s.source || parsed != s.parsed):
		// The final reply can still settle its text or layout after the Turn.
		s.advancing = true
	case !parsePending && g.ready && g.list.RowMeasured(g.count-1) && gap <= 1:
		s.advancing = false
	}
	s.tailID, s.source, s.parsed, s.active = id, source, parsed, active
	// ListReading keeps the reader's place while a row is held or the
	// pointer selects. Otherwise, a reader following the end keeps
	// following it as rows below the first visible one grow: estimated
	// heights measured, Markdown parsed, media loaded.
	if !follow || s.pointerDown {
		return
	}
	if s.followAfterReveal != "" && g.ready && v.revealOversizedTurnOutcome(ctx, g, p) {
		return
	}
	v.reading.FollowTail = true
	if s.advancing && gap > 1 {
		// Revealing the start of an oversized prompt leaves MyGo away from
		// the end. The first overflowing reply takes over that position.
		if s.followAfterReveal != "" {
			s.followAfterReveal = ""
			v.timeline.ScrollToEnd()
		}
		// What the Turn appends glides to the end; other growth snaps.
		v.timeline.FollowAnimation = &chatFollowAnimation
		clock := n.Local(list, "scroll-clock", func() chatScrollClock { return chatScrollClock{} })
		clock.advance(ctx.Now())
		v.timeline.FollowMaxStep = clock.followLimit(gap)
	}
}

// An oversized prompt can leave the latest Turn's outcome below the
// viewport even when the Turn never produced a reply to follow.
func (v *chatView) revealOversizedTurnOutcome(ctx *n.Context, g chatTimelineGeometry, p *chatTimelineProjection) bool {
	s := &v.scroll
	prompt := chatTimelineMessageRow(p, s.followAfterReveal) - p.historyRows
	if prompt < 0 {
		s.followAfterReveal = ""
		return false
	}
	turn := p.rows[prompt].entry.turnID()
	if turn == "" {
		return false
	}
	for index := prompt + 1; index < len(p.rows); index++ {
		entry := p.rows[index].entry
		if entry == nil || entry.activity == nil || entry.turnID() != turn ||
			(entry.activity.EventType != "turn.failed" && entry.activity.EventType != "chat.turn.stopped") {
			continue
		}
		row := index + p.historyRows
		if !v.timeline.RowMeasured(row) {
			v.timeline.ScrollTo(row, n.End)
			ctx.AnimationFrame()
			return true
		}
		s.followAfterReveal = ""
		top, bottom := g.rowTop(row), g.rowTop(row+1)
		if top >= g.offset && bottom <= g.offset+g.height+1 {
			return false
		}
		align := n.End
		if top < g.offset || bottom-top > g.height {
			align = n.Start
		}
		v.timeline.ScrollTo(row, align)
		ctx.AnimationFrame()
		return true
	}
	return false
}

// chatTimelineMessageRow finds the row of a message by the message's ID, or any
// row by its own.
func chatTimelineMessageRow(p *chatTimelineProjection, id string) int {
	index := slices.IndexFunc(p.rows, func(row chatTurnRow) bool { return row.id == "message:"+id || row.id == id })
	if index < 0 {
		return -1
	}
	return index + p.historyRows
}
