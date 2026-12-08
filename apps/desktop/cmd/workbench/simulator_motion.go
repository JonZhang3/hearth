package main

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// Use the near edge of the inner display to match the cover during handoff.
const simulatorDuoHandoffAngle = 55

type simulatorPreviewPose struct {
	simulatorFrameLayout
	rotation float32
}

type simulatorPreviewMotion struct {
	from, to simulatorPreviewPose
	area     n.Rect
	zoom     float64
	began    time.Time
	duration time.Duration
}

func (m *simulatorPreviewMotion) moving(now time.Time) bool {
	return now.Sub(m.began) < m.duration
}

func (m *simulatorPreviewMotion) pose(now time.Time, ease func(float32) float32) simulatorPreviewPose {
	if !m.moving(now) {
		return m.to
	}
	t := ease(float32(now.Sub(m.began)) / float32(m.duration))
	mix := func(from, to float32) float32 { return from + (to-from)*t }
	rect := func(from, to n.Rect) n.Rect {
		return n.Rect{X: mix(from.X, to.X), Y: mix(from.Y, to.Y), W: mix(from.W, to.W), H: mix(from.H, to.H)}
	}
	pose := m.to
	pose.panel = rect(m.from.panel, pose.panel)
	pose.screen = rect(m.from.screen, pose.screen)
	pose.short = mix(m.from.short, pose.short)
	pose.hinge = float64(mix(float32(m.from.hinge), float32(pose.hinge)))
	pose.rotation = mix(m.from.rotation, 0)
	return pose
}

func (m *simulatorPreviewMotion) retarget(now time.Time, layout simulatorFrameLayout, area n.Rect, zoom float64, direct bool, duration time.Duration, ease func(float32) float32) simulatorPreviewPose {
	target := simulatorPreviewPose{simulatorFrameLayout: layout}
	previous := m.to
	// A scroll can move the paint origin without changing the pose. Follow it immediately.
	if previous.screen.W == layout.screen.W && previous.screen.H == layout.screen.H &&
		area.W == m.area.W && area.H == m.area.H && zoom == m.zoom {
		dx, dy := area.X-m.area.X, area.Y-m.area.Y
		if dx != 0 || dy != 0 {
			for _, pose := range []*simulatorPreviewPose{&previous, &m.from, &m.to} {
				pose.screen.X += dx
				pose.screen.Y += dy
				pose.panel.X += dx
				pose.panel.Y += dy
			}
		}
	}
	m.area, m.zoom = area, zoom
	if duration == 0 || previous.short == 0 || target.short == 0 {
		m.from, m.to, m.duration = target, target, 0
		return target
	}
	if direct {
		m.from.hinge, m.to.hinge, previous.hinge = target.hinge, target.hinge, target.hinge
	}
	if target != previous {
		from := m.pose(now, ease)
		// The device's turns, which the bezel shows, include those an
		// application did not follow.
		delta := (from.turns + from.extra - target.turns - target.extra) & 3
		if from.duoInner == target.duoInner && delta == 0 && (from.turns != target.turns || from.extra != target.extra) {
			// The application followed the device, which keeps its place and
			// finishes any turn still under way.
			if m.moving(now) && m.from.rotation != 0 {
				carried := target
				carried.rotation = m.from.rotation
				m.from, m.to = carried, target
				return m.pose(now, ease)
			}
			m.from, m.to, m.duration = target, target, 0
			return target
		}
		if from.duoInner == target.duoInner && delta != 0 {
			// Rotate the incoming image from the previous physical orientation.
			turns := (delta+2)%4 - 2
			from.rotation += float32(turns * 90)
		}
		if from.duoInner != target.duoInner || from.turns != target.turns || from.extra != target.extra {
			scale := from.short / target.short
			if from.duoInner != target.duoInner {
				if target.duoInner {
					from.hinge = simulatorDuoHandoffAngle
				}
				incoming := target
				incoming.hinge = from.hinge
				scale = from.duoEdgeHeight() / incoming.duoEdgeHeight()
			}
			// Keep the incoming aspect ratio and take off from the last displayed center.
			x, y := from.screen.X+from.screen.W/2, from.screen.Y+from.screen.H/2
			rect := func(r n.Rect) n.Rect {
				w, h := r.W*scale, r.H*scale
				return n.Rect{X: x - w/2, Y: y - h/2, W: w, H: h}
			}
			from.screen, from.panel, from.short = rect(target.screen), rect(target.panel), target.short*scale
		}
		if from == target {
			m.from, m.to, m.duration = target, target, 0
		} else {
			m.from, m.to, m.began, m.duration = from, target, now, duration
		}
	}
	return m.pose(now, ease)
}

// The inner panel's outer edges project closer to the viewer than the hinge.
func (p simulatorPreviewPose) duoEdgeHeight() float32 {
	if !p.duoInner {
		return p.panel.H
	}
	_, distance, _, sine := p.duoProjection()
	return p.panel.H / (1 - p.panel.W/2*sine/distance)
}
