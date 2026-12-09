package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	core "github.com/JonZhang3/hearth/internal/core"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// A message sent from the Composer flies out of it. A copy of the message,
// drawn over the Composer, starts where its text was typed and rises, its
// bubble narrowing from the Composer's width to its own. A transcript with
// room below its last row takes the copy straight to where the row lands.
// Otherwise the copy rests just above the Composer: once the Runtime adds the
// message, its row lies hidden under the Composer while the transcript holds
// still, then the transcript scrolls the row into view, the copy easing onto
// it. Either way the copy then gives way to the row.

type chatSendPhase uint8

const (
	chatSendLaunching chatSendPhase = iota // the copy lays out unseen
	chatSendRising
	chatSendScrolling
)

// chatSendFlightLimit ends a flight whose message never arrives.
const chatSendFlightLimit = 10 * time.Second

// chatSendLaunchBuilds bounds the builds a copy may take to lay out.
const chatSendLaunchBuilds = 6

// chatSendRestGap is how far above the Composer the copy rests.
const chatSendRestGap = 12

type chatSendFlight struct {
	id             string
	phase          chatSendPhase
	begun, started time.Time
	body           string
	hasBubble      bool
	attachments    bool           // the copy waits for the message to show its attachments
	message        *c.ChatMessage // set once the Runtime adds it
	names          []string       // the message's attachment names
	column         n.Rect         // the transcript's message column
	text           n.Rect         // the Composer's text when sent
	restBottom     float32        // where the copy's bottom rests, clear of the Composer
	land           float32        // where the row will land, if it can be known; else -1
	rest, bubble   n.Rect         // the copy and its bubble at rest
	dx, dy         float32        // from the bubble at rest to the Composer's text
	startWidth     float32        // the bubble's width as it leaves the Composer
	row            n.Rect         // the hidden row while the transcript holds
	scrollFrom     float64
	scrolled       float32
	unseen         int         // builds the copy has laid out without a size
	progress       float32     // of the scroll, eased
	rise, far      n.Animation // a short rise, and the longest
	scroll         n.Animation
}

// chatSendFar is the rise that takes the longest.
const chatSendFar = 480

// launchSendFlight starts the flight of a message sent from the Composer to
// an idle Chat, so that it neither waits in the queue nor joins a running Turn.
func (d *desktop) launchSendFlight(view *chatView, id, body string, attachments bool) {
	view.flight = nil
	s := &view.scroll
	shown, _, _ := core.ChatUserContent(body)
	hasBubble := strings.TrimSpace(shown) != ""
	if !hasBubble && !attachments || view.minimap.window != nil || s.pointerDown || view.emptyTimeline() || chatUserBubbleCollapses(shown) ||
		view.composerText.W <= 0 || view.composerBox.H <= 0 || view.messageColumn.W <= 0 {
		return
	}
	// Sending returns the reader to the end. A new row past the bottom of
	// the list would not be laid out, so a reader far from the end is
	// taken there first.
	view.resumeFollowing()
	land := float32(-1)
	if g := s.geometry; !g.nearEnd(&view.timeline, float64(view.composerHeight)-chatSendRestGap) {
		view.timeline.ScrollToEnd()
	} else if g.ready && g.count > 0 && g.list.RowMeasured(g.count-1) {
		// The row will follow the last one where the list stands now, which
		// gives up the space it keeps below the end.
		land = view.timelineTop + float32(g.rowTop(g.count)-g.offset)
		if rows := s.layoutRows; len(rows) > 0 {
			last := len(rows) - 1
			land -= chatRowBottomPadding(rows, last, true) - chatRowBottomPadding(rows, last, false)
		}
	}
	t := d.theme
	f := &chatSendFlight{
		id: id, begun: time.Now(), body: shown, hasBubble: hasBubble, attachments: attachments,
		column: view.messageColumn, text: view.composerText, restBottom: view.composerBox.Y - chatSendRestGap, land: land,
		rise:   t.Tokens.Animation("motion-emphasis", "easing-device"),
		far:    t.Tokens.Animation("motion-device", "easing-device"),
		scroll: t.Tokens.Animation("motion-slow", "easing-device"),
	}
	view.flight = f
	// The limit ends a flight that nothing else wakes.
	time.AfterFunc(chatSendFlightLimit, func() {
		mygo.RunOnMain(func() {
			if view.flight == f && d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

// revealSendFlight ends the flight, revealing its row as an ordinary send.
func (v *chatView) revealSendFlight() {
	if f := v.flight; f != nil {
		v.flight = nil
		v.scroll.reveal, v.scroll.followAfterReveal = f.id, ""
	}
}

// chatSendTail is what follows a sent message, such as the Turn's status:
// it waits unseen while the message flies, then fades in once it lands.
type chatSendTail struct {
	id     string
	landed time.Time
}

// landSendFlight gives the transcript back once the copy is on its row.
func (v *chatView) landSendFlight(now time.Time) {
	v.sendTail = chatSendTail{id: v.flight.id, landed: now}
	v.flight = nil
	v.timeline.ResumeEndFollowing()
}

// sendTailRow returns the first row that waits on the sent message, or -1,
// and whether those rows fade in now.
func (v *chatView) sendTailRow(ctx *n.Context, rows []chatTurnRow, fade n.Animation) (int, bool) {
	id, fading := "", false
	switch {
	case v.flight != nil:
		id = v.flight.id
	case v.sendTail.id != "":
		if ctx.Now().Sub(v.sendTail.landed) >= fade.Duration {
			v.sendTail = chatSendTail{}
			return -1, false
		}
		id, fading = v.sendTail.id, true
		ctx.After(fade.Duration - ctx.Now().Sub(v.sendTail.landed))
	default:
		return -1, false
	}
	i := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.id == "message:"+id })
	if i < 0 {
		return -1, false
	}
	return i + 1, fading
}

// updateSendFlight holds or scrolls the transcript for the flight and reports
// whether the flight owns the viewport in this frame.
func (v *chatView) updateSendFlight(ctx *n.Context, g chatTimelineGeometry, follow bool) bool {
	f := v.flight
	if f == nil {
		return false
	}
	if !follow {
		// The reader took the viewport: the row shows where it is.
		v.flight = nil
		return false
	}
	now := ctx.Now()
	if now.Sub(f.begun) > chatSendFlightLimit {
		v.revealSendFlight()
		return false
	}
	switch f.phase {
	case chatSendRising:
		if now.Sub(f.started) < f.rise.Duration || f.row.H <= 0 || !g.ready {
			break
		}
		f.phase, f.started, f.scrollFrom = chatSendScrolling, now, g.offset
		if abs32(f.row.Y-f.rest.Y) < 1 && abs32(f.row.X-f.rest.X) < 1 && g.end()-g.offset < 1 {
			// The copy landed on the row.
			v.landSendFlight(now)
			return false
		}
		fallthrough
	case chatSendScrolling:
		end := g.end()
		progress := min(1, float32(now.Sub(f.started))/float32(f.scroll.Duration))
		if progress >= 1 {
			// The row shows in place of the copy in this frame.
			g.scrollTo(end, false)
			v.landSendFlight(now)
			return false
		}
		f.progress = f.scroll.Ease(progress)
		target := f.scrollFrom + (end-f.scrollFrom)*float64(f.progress)
		g.scrollTo(target, false)
		f.scrolled = float32(target - f.scrollFrom)
		ctx.AnimationFrame()
	}
	v.timeline.FollowEnd = false
	return true
}

// chatSendFlightRow hides the flight's row and measures where it lies.
func (d *desktop) chatSendFlightRow(ctx *n.Context, view *chatView, root n.Element, message c.ChatMessage) {
	f := view.flight
	if f == nil || f.id != message.ID {
		return
	}
	if f.message == nil {
		m := message
		_, f.names, _ = core.ChatUserContent(m.Content)
		f.message = &m
	}
	// The row moves with the list until the scroll starts from where it is.
	if f.phase != chatSendScrolling {
		if b := root.LayoutBounds(); b.H > 0 {
			f.row = b
		} else {
			ctx.Invalidate()
		}
	}
	root.Opacity(0)
}

// chatSendCopy draws the flight's copy of the message over the Composer.
func (d *desktop) chatSendCopy(ctx *n.Context, view *chatView, frame n.Element) {
	f := view.flight
	if f == nil || f.attachments && f.message == nil {
		return
	}
	if ctx.Preferences().ReduceMotion {
		view.revealSendFlight()
		return
	}
	t := d.theme
	now := ctx.Now()
	launched := f.depart(now)
	if launched {
		ctx.After(f.rise.Duration)
	}
	origin := frame.LayoutBounds()
	ghost := n.Column(ctx.Key("send-copy:" + f.id)).Absolute().Width(f.column.W).AlignItems(n.End).Gap(6).
		IgnoreInput(true).AccessHidden(true)
	switch f.phase {
	case chatSendScrolling:
		// Ease from rest onto the row as the transcript scrolls it into view.
		x := f.rest.X + (f.row.X-f.rest.X)*f.progress
		y := f.rest.Y + (f.row.Y-f.scrolled-f.rest.Y)*f.progress
		ghost.Left(x - origin.X).Top(y - origin.Y)
	default:
		ghost.Left(f.column.X - origin.X)
		if f.rest.H > 0 {
			ghost.Top(f.restTop() - origin.Y)
		} else {
			ghost.Bottom(origin.Y + origin.H - f.restBottom)
		}
		if b := ghost.LayoutBounds(); b.H > 0 {
			f.rest = b
		}
	}
	if f.phase == chatSendLaunching {
		if f.unseen++; f.unseen > chatSendLaunchBuilds {
			view.revealSendFlight()
			return
		}
		ghost.Opacity(0)
		ctx.Invalidate()
	}
	fill := t.Tokens.Color("muted")
	ghost.Children(func() {
		if f.attachments {
			attachments := n.Column(ctx.Key("attachments")).AlignItems(n.End)
			f.pose(attachments, n.Pose{Y: f.dy, Fade: 1}, launched, now)
			attachments.Children(func() { d.chatUserAttachments(ctx.Key("send-copy-attachments"), view, *f.message, f.names) })
		}
		if !f.hasBubble {
			return
		}
		bubble := t.MessageBubbleText(n.Column(ctx.Key("bubble")))
		if f.phase == chatSendLaunching {
			f.bubble = bubble.LayoutBounds()
		}
		f.pose(bubble, n.Pose{X: f.dx, Y: f.dy}, launched, now)
		bubble.Draw(func(p *n.Painter, r n.Rect) {
			// The bubble narrows from the Composer's text onto its own.
			e := float32(1)
			if f.phase == chatSendRising {
				if k := float32(p.Now().Sub(f.started)) / float32(f.rise.Duration); k < 1 {
					e = f.rise.Ease(max(0, k))
					p.AnimationFrame()
				}
			}
			w := f.startWidth + (r.W-f.startWidth)*e
			p.Fill(n.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, fill.Alpha(min(1, e*1.5)), u.Radius2XL)
		}).Children(func() { n.Text(ctx, f.body) })
	})
}

// depart starts the rise once the copy has been laid out at rest, from the
// Composer's text, and reports whether it did.
func (f *chatSendFlight) depart(now time.Time) bool {
	if f.phase != chatSendLaunching || f.rest.H <= 0 || f.hasBubble && f.bubble.W <= 0 {
		return false
	}
	// The copy may have been laid out before it was placed: it leaves for
	// where it rests now.
	top := f.restTop()
	if f.hasBubble {
		f.dx = f.text.X - (f.bubble.X + u.MessageBubblePadX)
		f.dy = f.text.Y - (top + f.bubble.Y - f.rest.Y + u.MessageBubblePadY)
		f.startWidth = f.text.W + 2*u.MessageBubblePadX
	} else {
		f.dy = f.text.Y - top
	}
	// A longer way takes longer, up to the far rise.
	k := min(1, max(0, (abs32(f.dy)-f.text.H)/chatSendFar))
	f.rise.Duration += time.Duration(k * float32(f.far.Duration-f.rise.Duration))
	f.phase, f.started = chatSendRising, now
	return true
}

// restTop is where the copy's top rests: on the row's landing, or clear of
// the Composer when the row would land under it.
func (f *chatSendFlight) restTop() float32 {
	top := f.restBottom - f.rest.H
	if f.land >= 0 {
		top = min(top, f.land)
	}
	return top
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// pose moves e from where it left, on the frame it departs, and keeps it
// moving on each rebuild while it rises.
func (f *chatSendFlight) pose(e n.Element, from n.Pose, launched bool, now time.Time) {
	switch {
	case launched:
		e.AnimatePoseFrom(from, n.Pose{}, f.rise)
	case f.phase == chatSendRising && now.Sub(f.started) < f.rise.Duration:
		e.AnimatePose(n.Pose{}, f.rise)
	}
}
