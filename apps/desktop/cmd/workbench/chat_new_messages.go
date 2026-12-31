package main

import (
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// chatReplyPlace is a place in the text of an agent's reply: the message and the
// bytes of it that come before.
type chatReplyPlace struct {
	message string
	offset  int
}

// chatNewMessages remembers for as long as Hearth runs how much of a Chat the user
// has seen, and where the divider above what came later stands. The user leaves a
// Chat by showing something else or by turning to another window.
type chatNewMessages struct {
	seen     chatReplyPlace // the end of the last reply seen, or nothing yet
	divider  chatReplyPlace // the first text after the divider, or nothing
	question string         // the user's last message, whose sending ends the divider
	away     bool           // the window lost the focus since the last build
	left     bool           // the Chat went out of view since the last build
	arriving bool           // the reader is to be taken to the divider once its row is there
	settling bool           // the reader was taken there and the timeline is not laid out yet
}

// replyMessage is the message of a row that shows an agent's reply, or nil.
func (row chatTurnRow) replyMessage() *c.ChatMessage {
	if row.kind != "" || row.entry == nil || row.entry.message == nil || row.entry.message.Role != "assistant" || row.entry.reasoning() {
		return nil
	}
	return row.entry.message
}

// asksAgent reports whether the row shows a message that the user wrote.
func (row chatTurnRow) asksAgent() bool {
	return chatUserMessageRow(row) && chatQuestionMessage(*row.entry.message)
}

// startsAt reports whether the row begins with the text at place. A long reply has
// a row for each of its blocks, and place can be inside one of them.
func (row chatTurnRow) startsAt(place chatReplyPlace) bool {
	message := row.replyMessage()
	if message == nil || message.ID != place.message {
		return false
	}
	if row.markdown == nil {
		return place.offset == 0
	}
	block := row.markdown
	return block.start >= place.offset && (block.index == 0 || block.plan.blocks[block.index-1].start < place.offset)
}

// endOfReplies is the end of the last reply among rows.
func endOfReplies(rows []chatTurnRow) chatReplyPlace {
	for _, row := range slices.Backward(rows) {
		if message := row.replyMessage(); message != nil {
			return chatReplyPlace{message.ID, len(message.Content)}
		}
	}
	return chatReplyPlace{}
}

// firstUnseen finds the first reply after what was seen, or the rest of a long one
// that went on. There is none if the user has sent a message since, as all of the
// answer to it is new.
func firstUnseen(rows []chatTurnRow, seen chatReplyPlace) chatReplyPlace {
	// A finished Turn folds its earlier replies.
	shows := func(row chatTurnRow) bool {
		message := row.replyMessage()
		return message != nil && message.ID == seen.message
	}
	last := -1
	for i, row := range slices.Backward(rows) {
		if shows(row) || slices.ContainsFunc(row.members, shows) {
			last = i
			break
		}
	}
	if seen.message == "" || last < 0 {
		return chatReplyPlace{}
	}
	rest := chatReplyPlace{}
	if row := rows[last]; shows(row) && len(row.replyMessage().Content) > seen.offset {
		// Only the blocks of a long reply have rows of their own, which come once it
		// is parsed.
		if rest = seen; row.markdown != nil {
			return rest
		}
	}
	for _, row := range rows[last+1:] {
		if row.asksAgent() {
			break
		}
		if message := row.replyMessage(); message != nil {
			return chatReplyPlace{message: message.ID}
		}
	}
	return rest
}

// updateNewMessages keeps the divider and what the user has seen up to date with
// the timeline.
func (view *chatView) updateNewMessages(ctx *n.Context, p *chatTimelineProjection, g chatTimelineGeometry) {
	s := &view.newMessages
	if view.agentTranscript || p.window != nil {
		return
	}
	if s.divider.message == "" {
		s.arriving = false
	}
	if s.settling && g.ready {
		// All that is new fits, so the end of the timeline shows and is followed.
		if s.settling = false; g.contentGap() <= 1 {
			view.resumeFollowing()
			view.reading.Release()
			view.timeline.ScrollToEnd()
		}
	}
	question := ""
	for _, row := range slices.Backward(p.rows) {
		if row.asksAgent() {
			question = row.entry.message.ID
			break
		}
	}
	// A divider stays where it is until there is something newer.
	mark := func() {
		if unseen := firstUnseen(p.rows, s.seen); unseen.message != "" {
			s.divider = unseen
		}
	}
	if !ctx.WindowActive() {
		// It is there before the user looks at the window again.
		if s.away = true; !s.left {
			mark()
		}
		return
	}
	switch {
	case s.left:
		if view.loading || view.snapshot == nil || view.snapshot.SnapshotSequence < view.wantedSequence {
			return // What is new may not be here yet.
		}
		s.divider = chatReplyPlace{}
		mark()
		s.arriving = s.divider.message != "" && !view.scroll.departed
	case s.away:
		mark()
	case question != s.question:
		s.divider = chatReplyPlace{}
	}
	s.left, s.away, s.question = false, false, question
	if s.arriving {
		view.showNewMessages(p)
	}
	if !view.scroll.departed || s.settling {
		s.seen = endOfReplies(p.rows)
	}
}

// showNewMessages takes a reader who was at the end of the timeline to the divider,
// or as close to it as the timeline goes.
func (view *chatView) showNewMessages(p *chatTimelineProjection) {
	s := &view.newMessages
	index := slices.IndexFunc(p.rows, func(row chatTurnRow) bool { return row.startsAt(s.divider) })
	if index < 0 || view.scroll.departed || view.scroll.held {
		// A reply that is parsed and has no such row is too short for one.
		state := view.markdown[s.divider.message]
		s.arriving = index < 0 && !view.scroll.departed && !view.scroll.held && (state == nil || state.parsed != state.wanted)
		return
	}
	view.cancelTimelinePosition()
	view.reading.Navigate()
	view.scroll.held, view.scroll.departed = true, true
	view.timeline.PreserveRowTop(index+p.historyRows, chatTimelineFadeTop)
	s.arriving, s.settling = false, true
}

// chatNewDivider marks the replies that came while the user was elsewhere.
func (d *desktop) chatNewDivider(ctx *n.Context) {
	t := d.theme
	color := t.Tokens.Color("primary")
	line := func() {
		n.Box(ctx).Grow(1).Height(1).MinWidth(24).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
			path := new(n.Path).MoveTo(r.X, r.Y+r.H/2).LineTo(r.X+r.W, r.Y+r.H/2).Dash(0, 4, 4)
			p.StrokePath(path, 1, color.Alpha(float32(color.A)/255*.6))
		})
	}
	n.Row(ctx.Key("new-messages")).FillWidth().Height(20).Margin(4, 0, 12, 0).Gap(10).AlignItems(n.Center).Children(func() {
		line()
		n.Text(ctx, d.tr.ChatNewMessages()).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).FontWeight(500).TextColor(color).Role(n.RoleStatus)
		line()
	})
}
