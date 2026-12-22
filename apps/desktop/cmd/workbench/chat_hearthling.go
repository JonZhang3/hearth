package main

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// hearthlingLongPaste is how many characters pasted at once startle Hearthling.
const hearthlingLongPaste = 300

// hearthlingDrag moves Hearthling along the Composer. Place follows the pointer
// past the ends, so it comes back where the pointer does.
type hearthlingDrag struct {
	down         bool
	moved, place float32
}

// lifted tells a drag from a click that slips a little.
func (h *hearthlingDrag) lifted() bool { return h.down && h.moved > 3 }

// chatHearthling stands the companion on whatever tops the Composer lane. It
// takes no room, only its body takes the pointer, and it gives way to requests
// that replace the Composer and to its action menu, whose translucent surface
// would show it blurred.
func (d *desktop) chatHearthling(ctx *n.Context, view *chatView, laneWidth, gutter float32) {
	// Taken even when nobody is there to react.
	cue, typed := view.hearthlingCue, view.composerTyped
	view.hearthlingCue, view.composerTyped = assets.HearthlingNone, false
	const height, width, minLaneWidth = float32(56), float32(56) * 192 / 208, 560
	if !d.preferences.Current.ShowHearthling || laneWidth < minLaneWidth {
		return
	}
	activity, _ := pendingChatInteraction(view)
	_, plan := activeChatPlan(view)
	request := activity != nil || plan != nil
	shown := !request && !view.composerMenu.opened

	// The clip ends one point behind the border the feet stand on, so the body
	// never shows through a fading Composer. The headroom leaves space to hop.
	const headroom = 24
	// Beside the body there is room to bend over and for the laptop.
	const beside = 28
	ground := height * assets.HearthlingFeet
	slot := n.Box(ctx).Absolute().Top(1-ground-headroom).Size(width+2*beside, ground+headroom).
		Clip().ZIndex(-1).PassThrough().AccessHidden(true)
	presence := n.Local(slot, "presence", func() assets.HearthlingPresence { return assets.HearthlingPresence{} })
	// While Tabs change, the Chat that leaves and the one that comes are both
	// built. Each has its own companion, and the new one goes on from the last.
	mounted := false
	companion := n.Local(slot, "companion", func() assets.HearthlingState {
		mounted = true
		if d.hearthling == nil {
			return assets.HearthlingState{}
		}
		return d.hearthling.Continue()
	})
	if mounted {
		d.hearthling = companion
		// What happened before this Chat was in view is old news.
		cue, typed = assets.HearthlingNone, false
	}
	drag := n.Local(slot, "drag", func() hearthlingDrag { return hearthlingDrag{} })
	now, reduced := ctx.Now(), ctx.Preferences().ReduceMotion
	if d.hearthlingArrives {
		d.hearthlingArrives = false
		presence.Arrive()
	}
	if reduced {
		target := float32(0)
		if shown {
			target = 1
		}
		opacity := slot.AnimateTo("opacity", target, n.Animation{Duration: 150 * time.Millisecond, Ease: n.EaseOut, NonMotion: true})
		slot.Opacity(opacity)
		// Keep standing until the fade ends.
		shown = opacity > 0
	}
	presence.Present(now, shown, request, reduced)

	running := view.snapshot.Thread.Status == "running"
	// Only a Turn that ends in view gets a reaction, and not one that was stopped.
	ran := n.Local(slot, "running", func() bool { return running })
	if *ran && !running {
		switch view.snapshot.Thread.Status {
		case "idle":
			cue = assets.HearthlingCheer
		case "failed":
			cue = assets.HearthlingFail
		}
	}
	*ran = running
	if cue != assets.HearthlingNone && shown {
		companion.React(now, cue)
	}
	if typed {
		if caret, ok := view.composerRich.editor.doc.CaretRect(); ok {
			companion.Watch(now, n.Point{X: view.composerText.X + caret.X, Y: view.composerText.Y + caret.Y})
		}
	}

	travel := min(laneWidth-2*gutter, chatColumnMaxWidth) - 2*16 - width
	slot.Children(func() {
		figure := companion.Render(ctx, assets.HearthlingView{Height: height, Playing: ctx.WindowActive(), Working: running, Presence: presence}).
			Absolute().Left(beside).Top(headroom).KeepFocus().
			HitTest(func(x, y float32, r n.Rect) bool { return shown && assets.HearthlingHit(x, y, r) })
		u.DragCursor(figure)
		if figure.Clicked() && drag.moved <= 3 {
			companion.Pet(now)
		}
		if dx, dy, down := figure.Dragged(); down {
			if !drag.down {
				*drag = hearthlingDrag{down: true, place: d.preferences.Current.HearthlingPlace}
			}
			drag.moved += float32(math.Abs(float64(dx)) + math.Abs(float64(dy)))
			drag.place -= dx / travel
			velocity, _ := figure.DragVelocity()
			companion.Hold(now, drag.lifted(), velocity)
		} else if drag.down {
			lifted := drag.lifted()
			drag.down = false
			companion.Hold(now, false, 0)
			if lifted {
				place := min(1, max(0, drag.place))
				d.preferences.Update(func(p *app.Preferences) { p.HearthlingPlace = place })
			}
		} else {
			drag.moved = 0
		}
	})
	place := d.preferences.Current.HearthlingPlace
	if drag.lifted() {
		place = min(1, max(0, drag.place))
	}
	side := float32(-1)
	if place > .5 {
		side = 1
	}
	companion.Stand(side)
	slot.Right(16 + place*travel - beside)
}
