package main

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type agentRingMotion struct {
	flow, wave, comet, dash, gap, drift, anchor float64
	anchored, close                             bool
}

var agentRingMotions = map[string]agentRingMotion{
	"connecting":         {flow: 1, comet: 1, dash: 62, gap: 38, drift: 42},
	"working":            {flow: 1, wave: 1, comet: 1, dash: 78, gap: 22, drift: 25},
	"waiting-input":      {wave: 1, dash: 78, gap: 22, drift: 25},
	"waiting-permission": {wave: 1, dash: 78, gap: 22, drift: 25},
	"plan-ready":         {dash: 16, gap: 9, anchor: 8, anchored: true},
	"done":               {dash: 100, close: true},
	"failed":             {dash: 90, gap: 10, anchor: -5, anchored: true},
	"interrupted":        {dash: 38, gap: 12, anchor: -6, anchored: true},
}

type agentRingTween struct {
	from, to float64
	start    time.Time
	duration time.Duration
}
type agentRingState struct {
	activity    string
	initialized bool
	values      [6]float64 // flow, wave, comet, dash, gap, offset
	tweens      map[int]agentRingTween
	last        time.Time
	time, drift float64
}

func (s *agentRingState) set(activity string, now time.Time, reduce bool) {
	motion, visible := agentRingMotions[activity]
	if !visible {
		s.initialized = false
		s.activity = activity
		return
	}
	if s.initialized && s.activity == activity && !reduce {
		return
	}
	initial := !s.initialized
	s.initialized = true
	s.activity = activity
	s.drift = motion.drift
	if s.tweens == nil {
		s.tweens = map[int]agentRingTween{}
	}
	targets := map[int]float64{0: motion.flow, 1: motion.wave, 2: motion.comet, 3: motion.dash, 4: motion.gap}
	if motion.close {
		targets[5] = s.values[5] + s.values[4]/2
	} else if motion.anchored {
		targets[5] = motion.anchor + 100*math.Round((s.values[5]-motion.anchor)/100)
	}
	for channel, to := range targets {
		if initial || reduce {
			s.values[channel] = to
			delete(s.tweens, channel)
			continue
		}
		duration := 250 * time.Millisecond
		if channel == 0 && to < s.values[0] {
			duration = 380 * time.Millisecond
		}
		s.tweens[channel] = agentRingTween{from: s.values[channel], to: to, start: now, duration: duration}
	}
	s.last = now
}

func (s *agentRingState) tick(now time.Time, reduce bool) bool {
	if reduce {
		s.last = now
		return false
	}
	dt := max(0, min(.05, now.Sub(s.last).Seconds()))
	s.last = now
	for channel, tween := range s.tweens {
		if channel == 5 {
			continue
		}
		t := min(1, max(0, float64(now.Sub(tween.start))/float64(tween.duration)))
		s.values[channel] = tween.from + (tween.to-tween.from)*(1-math.Pow(1-t, 4))
		if t >= 1 {
			delete(s.tweens, channel)
		}
	}
	s.time += dt * s.values[0]
	if tween, anchoring := s.tweens[5]; anchoring {
		t := min(1, max(0, float64(now.Sub(tween.start))/float64(tween.duration)))
		s.values[5] = tween.from + (tween.to-tween.from)*(1-math.Pow(1-t, 4))
		if t >= 1 {
			delete(s.tweens, 5)
		}
	} else {
		s.values[5] -= dt * s.values[0] * s.drift
	}
	return len(s.tweens) > 0 || s.values[0] > 0
}

type ringPoint struct{ x, y, dx, dy float64 }

// ringPath ports the source's 72 cubic segments and travelling harmonics.
// Its measured arc length supplies SVG pathLength=100 semantics to native dashes.
// The geometry is authored on a 24-point box and scaled to rect.
func (s *agentRingState) ringPath(rect n.Rect) (n.Path, float64) {
	scale := float64(rect.W) / 24
	const tau = 2 * math.Pi
	start := math.Mod(math.Mod(-s.values[5], 100)+100, 100)
	radiusAt := func(angle float64) float64 {
		if s.values[1] <= .001 || s.values[3] <= 0 {
			return 10.3
		}
		along := math.Mod(math.Mod((angle+math.Pi/2)/tau*100-start, 100)+100, 100)
		envelope := 0.0
		if along < s.values[3] {
			envelope = math.Pow(math.Sin(math.Pi*along/s.values[3]), 1.5)
		}
		return 10.3 + s.values[1]*.42*envelope*(.62*math.Sin(3*angle-2.2*s.time)+.38*math.Sin(5*angle+1.4*s.time))
	}
	point := func(angle float64) ringPoint {
		radius := radiusAt(angle)
		slope := (radiusAt(angle+.001) - radiusAt(angle-.001)) / .002
		radius, slope = radius*scale, slope*scale
		return ringPoint{12*scale + radius*math.Cos(angle), 12*scale + radius*math.Sin(angle), slope*math.Cos(angle) - radius*math.Sin(angle), slope*math.Sin(angle) + radius*math.Cos(angle)}
	}
	var path n.Path
	previous := point(-math.Pi / 2)
	path.MoveTo(rect.X+float32(previous.x), rect.Y+float32(previous.y))
	length := 0.0
	const step = tau / 72
	// Five-point Gaussian quadrature measures each cubic without replacing it
	// with a polygon; waves retain the source's normalized dash/gap lengths.
	nodes := [5]float64{0, -.5384693101056831, .5384693101056831, -.906179845938664, .906179845938664}
	weights := [5]float64{.5688888888888889, .4786286704993665, .4786286704993665, .2369268850561891, .2369268850561891}
	for i := 1; i <= 72; i++ {
		next := point(-math.Pi/2 + float64(i)*step)
		x1, y1 := previous.x+previous.dx*step/3, previous.y+previous.dy*step/3
		x2, y2 := next.x-next.dx*step/3, next.y-next.dy*step/3
		path.CubeTo(rect.X+float32(x1), rect.Y+float32(y1), rect.X+float32(x2), rect.Y+float32(y2), rect.X+float32(next.x), rect.Y+float32(next.y))
		for j, node := range nodes {
			t := (node + 1) / 2
			u := 1 - t
			dx := 3*u*u*(x1-previous.x) + 6*u*t*(x2-x1) + 3*t*t*(next.x-x2)
			dy := 3*u*u*(y1-previous.y) + 6*u*t*(y2-y1) + 3*t*t*(next.y-y2)
			length += weights[j] * math.Hypot(dx, dy) / 2
		}
		previous = next
	}
	path.Close().Cap(n.RoundCap).Dash(float32(s.values[5]*length/100), float32(s.values[3]*length/100), float32(s.values[4]*length/100))
	return path, length
}

// paint advances and strokes the ring inside rect, requesting another frame
// while it moves. The stroke stays 1.5 points at every size.
func (s *agentRingState) paint(painter *n.Painter, rect n.Rect, color n.Color, reduced bool) {
	moving := s.tick(painter.Now(), reduced)
	path, _ := s.ringPath(rect)
	if s.values[2] > .01 && s.values[4] > .5 {
		start := math.Mod(math.Mod(-s.values[5], 100)+100, 100)
		tail := color.Alpha(float32(color.A) / 255 * float32(1-.7*s.values[2]))
		painter.StrokePathConicGradient(&path, 1.5, n.ConicGradient{Angle: float32(start * 3.6), Stops: []n.GradientStop{{Color: tail, At: 0}, {Color: color, At: float32(s.values[3] / 100)}, {Color: color, At: float32((s.values[3]*3.6 + 12) / 360)}, {Color: tail, At: float32((s.values[3]*3.6 + 14) / 360)}}})
	} else {
		painter.StrokePath(&path, 1.5, color)
	}
	if moving {
		painter.AnimationFrame()
	}
}

func (d *desktop) chatTabStatusIcon(ctx *n.Context, tab *c.ChatTab) {
	activity, kind := "idle", ""
	if d.notifications.chats != nil {
		if state, ok := d.notifications.chats.Lookup(tab.ThreadID); ok {
			activity = state.Activity
			if activity == "done" && d.notifications.unread[tab.ThreadID] == "" {
				activity = "idle"
			}
			kind = d.notificationProviderKind(state.Snapshot.Thread)
		}
	}
	if view := d.chat.views[tab.ThreadID]; kind == "" && view != nil && view.snapshot != nil {
		kind = d.notificationProviderKind(view.snapshot.Thread)
	}
	d.agentStatusIcon(ctx.Key("agent-status:"+tab.ThreadID), activity, kind, "Chat01Icon")
}

func (d *desktop) agentStatusIcon(ctx *n.Context, activity, kind, fallback string) {
	root := n.Box(ctx).Size(20, 20).Shrink(0)
	label := d.agentActivityLabel(activity)
	if activity != "idle" {
		root.Role(n.RoleImage).Label(label).Description(label)
	}
	state := n.Local(root, "ring", func() agentRingState { return agentRingState{} })
	reduced := ctx.Preferences().ReduceMotion
	state.set(activity, ctx.Now(), reduced)
	color := d.agentActivityColor(activity)
	color = root.AnimateColor("activity-color", color, d.theme.Tokens.Animation("motion-emphasis", "easing-standard"))
	root.Children(func() {
		n.Box(ctx).Absolute().Left(3).Top(3).Size(14, 14).Children(func() {
			if kind != "" {
				assets.ProviderLogo(ctx, kind, d.theme.Tokens.Dark).Size(14, 14)
			} else {
				n.Icon(ctx, icons.Get(fallback, false)).Size(14, 14)
			}
		})
		if activity != "idle" {
			n.Box(ctx).Absolute().Left(-2).Top(-2).Size(24, 24).PassThrough().AccessHidden(true).Draw(func(painter *n.Painter, rect n.Rect) {
				state.paint(painter, rect, color, reduced)
			})
		}
	})
}

func (d *desktop) notificationProviderKind(thread c.ChatThread) string {
	if thread.ProviderInstanceID != nil {
		for _, entry := range d.chat.catalog {
			if entry.InstanceID == *thread.ProviderInstanceID {
				return entry.Kind
			}
		}
	}
	return ""
}

func (d *desktop) agentActivityLabel(activity string) string {
	switch activity {
	case "connecting":
		return d.tr.NavigationAgentActivityConnecting()
	case "working":
		return d.tr.NavigationAgentActivityWorking()
	case "waiting-input":
		return d.tr.NavigationAgentActivityWaitingInput()
	case "waiting-permission":
		return d.tr.NavigationAgentActivityWaitingPermission()
	case "plan-ready":
		return d.tr.NavigationAgentActivityPlanReady()
	case "done":
		return d.tr.NavigationAgentActivityDone()
	case "failed":
		return d.tr.NavigationAgentActivityFailed()
	case "interrupted":
		return d.tr.NavigationAgentActivityInterrupted()
	}
	return d.tr.NavigationAgentActivityUnknown()
}

func (d *desktop) agentActivityColor(activity string) n.Color {
	color := d.theme.Tokens.Color("muted-foreground")
	switch activity {
	case "connecting", "working":
		color = d.theme.Tokens.Color("color-sky-600")
		if d.theme.Tokens.Dark {
			color = d.theme.Tokens.Color("color-sky-300").Alpha(.8)
		}
	case "waiting-input", "waiting-permission":
		color = d.theme.Tokens.Color("color-amber-600")
		if d.theme.Tokens.Dark {
			color = d.theme.Tokens.Color("color-amber-300").Alpha(.9)
		}
	case "plan-ready":
		color = d.theme.Tokens.Color("color-violet-600")
		if d.theme.Tokens.Dark {
			color = d.theme.Tokens.Color("color-violet-300").Alpha(.9)
		}
	case "done":
		color = d.theme.Tokens.Color("color-emerald-600")
		if d.theme.Tokens.Dark {
			color = d.theme.Tokens.Color("color-emerald-300").Alpha(.9)
		}
	case "failed":
		color = d.theme.Tokens.Color("destructive")
	case "interrupted":
		color = d.theme.Tokens.Color("color-orange-600")
		if d.theme.Tokens.Dark {
			color = d.theme.Tokens.Color("color-orange-300").Alpha(.9)
		}
	}
	return color
}
