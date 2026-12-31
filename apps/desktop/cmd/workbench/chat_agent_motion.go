package main

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

const (
	// agentRingBox is the box that agentRingState draws in, so that the ring runs
	// just outside an Agent's avatar.
	agentRingBox float32 = 33.5
	// agentRingReach is how far the ring goes beyond the avatar.
	agentRingReach float32 = 3.5
	// A finished Agent's ring stays closed for a moment before it fades.
	agentRingDoneHold = 900 * time.Millisecond
	agentRingDoneFade = 400 * time.Millisecond
	// agentRingPulse is the period in which the ring of a waiting Agent dims.
	agentRingPulse = 2 * time.Second
)

// agentAvatarRing is the ring around an Agent's avatar.
type agentAvatarRing struct {
	motion   agentRingState
	status   string
	finished time.Time // when the Agent finished in view, or zero
}

// agentRingActivity names the motion that stands for an Agent's status. An Agent
// that was stopped or is idle has none.
func agentRingActivity(status string) string {
	switch status {
	case "pending":
		return "connecting"
	case "running":
		return "working"
	case "waiting":
		return "waiting-input"
	case "completed":
		return "done"
	case "failed":
		return "failed"
	}
	return ""
}

// agentRingedAvatar is an Agent's avatar in a ring that tells how its work stands.
// The ring of an Agent that finishes closes and fades; one that had finished
// before it came into view has no ring.
func (d *desktop) agentRingedAvatar(ctx *n.Context, face agentFace, status string) {
	root := n.Box(ctx.Key("avatar")).Size(agentRowAvatar, agentRowAvatar).Shrink(0)
	ring := n.Local(root, "ring", func() agentAvatarRing { return agentAvatarRing{status: status} })
	now, reduced := ctx.Now(), ctx.Preferences().ReduceMotion
	if ring.status != status {
		ring.finished = time.Time{}
		if status == "completed" && !reduced {
			ring.finished = now
		}
		ring.status = status
	}
	activity := agentRingActivity(status)
	if activity == "done" {
		// Built again once it has faded, which removes the ring and ends its repaints.
		if left := agentRingDoneHold + agentRingDoneFade - now.Sub(ring.finished); left > 0 {
			ctx.After(left)
		} else {
			activity = ""
		}
	}
	ring.motion.set(activity, now, reduced)
	color := root.AnimateColor("color", d.agentActivityColor(activity), d.theme.Tokens.Animation("motion-emphasis", "easing-standard"))
	root.Children(func() {
		d.agentAvatar(ctx, face)
		if activity == "" {
			return
		}
		const inset = (agentRowAvatar - agentRingBox) / 2
		n.Box(ctx.Key("ring")).Absolute().Left(inset).Top(inset).Size(agentRingBox, agentRingBox).PassThrough().
			Role(n.RoleImage).Label(d.agentStatusLabel(status)).Draw(func(p *n.Painter, r n.Rect) {
			strength := float32(1)
			switch {
			case activity == "done":
				strength = 1 - float32(p.Now().Sub(ring.finished)-agentRingDoneHold)/float32(agentRingDoneFade)
				p.AnimationFrameRate(60)
			case activity == "waiting-input" && !reduced:
				strength = 1 - .55*agentMotionWave(p.Now(), agentRingPulse)
				p.AnimationFrameRate(30)
			}
			if strength = min(1, strength); strength > 0 {
				ring.motion.paint(p, r, color.Alpha(float32(color.A)/255*strength), reduced)
			}
		})
	})
}

// agentMotionWave goes from 0 to 1 and back once per period.
func agentMotionWave(now time.Time, period time.Duration) float32 {
	at := float64(now.UnixNano()%int64(period)) / float64(period)
	return float32(1-math.Cos(2*math.Pi*at)) / 2
}

// agentActionIcon shows what an Agent does right now: a glass that looks around, a
// pencil that writes, or another icon that dims in turn. It moves in paint only,
// and stands still with reduced motion.
func agentActionIcon(ctx *n.Context, name string) {
	const size = 14
	icon := n.Box(ctx).Size(size, size).Shrink(0).AccessHidden(true)
	svg, reduced := icons.Get(name, false), ctx.Preferences().ReduceMotion
	icon.Draw(func(p *n.Painter, r n.Rect) {
		color := p.TextColor()
		if reduced {
			p.Icon(svg, r, color)
			return
		}
		p.AnimationFrameRate(30)
		switch name {
		case "Search01Icon":
			const orbit, period = 1.25, 1800 * time.Millisecond
			angle := 2 * math.Pi * float64(p.Now().UnixNano()%int64(period)) / float64(period)
			r.X += orbit * float32(math.Cos(angle))
			r.Y += orbit * float32(math.Sin(angle))
			p.Icon(svg, r, color)
		case "PencilLineIcon":
			wave := agentMotionWave(p.Now(), time.Second)
			r.X += 1.5 * wave
			r.Y -= .75 * wave
			p.IconTurned(svg, r, color, -10*wave)
		default:
			wave := agentMotionWave(p.Now(), 1400*time.Millisecond)
			p.Icon(svg, r, color.Alpha(float32(color.A)/255*(1-.6*wave)))
		}
	})
}
