package main

import (
	"math"
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
)

const sourceChangeRowHeight = 32

type sourceChangeList struct {
	rows, retained []sourceChangeRow
	moves          map[string]sourceChangeMove
	started        time.Time
	lastScroll     time.Time
	viewportHeight float64
	scrolled       bool
}

type sourceChangePose struct {
	y, x, opacity float32
	inert         bool
}

func (p sourceChangePose) apply(line n.Element) {
	line.Translate(p.x, p.y).Opacity(p.opacity)
	if p.inert {
		line.IgnoreInput(true).AccessHidden(true)
	}
}

type sourceChangeMove struct {
	from, to sourceChangePose
}

func (m *sourceChangeList) pose(key string, now time.Time, duration time.Duration, ease func(float32) float32) sourceChangePose {
	move, ok := m.moves[key]
	if !ok {
		return sourceChangePose{opacity: 1}
	}
	progress := ease(min(1, float32(now.Sub(m.started))/float32(duration)))
	return sourceChangePose{
		y:       move.from.y + (move.to.y-move.from.y)*progress,
		x:       move.from.x + (move.to.x-move.from.x)*progress,
		opacity: move.from.opacity + (move.to.opacity-move.from.opacity)*progress,
		inert:   move.to.inert,
	}
}

func (m *sourceChangeList) exiting(key string) bool { return m.moves[key].to.inert }

func (m *sourceChangeList) layout(ctx *n.Context, list *n.ListState, next []sourceChangeRow, duration time.Duration, ease func(float32) float32) []sourceChangeRow {
	now := ctx.Now()
	if m.scrolled {
		m.lastScroll, m.scrolled = now, false
	}
	animate := !ctx.Preferences().ReduceMotion && now.Sub(m.lastScroll) >= duration
	previous := m.rows
	displayed := previous
	if m.retained != nil {
		displayed = m.retained
	}
	sameRows := slices.EqualFunc(previous, next, func(a, b sourceChangeRow) bool { return a.key == b.key })
	m.rows = next
	if sameRows && animate && now.Sub(m.started) < duration {
		if m.retained != nil {
			ctx.AnimationFrame()
			return m.retained
		}
		if len(m.moves) > 0 {
			ctx.AnimationFrame()
		}
		return next
	}
	if sameRows && m.retained == nil {
		m.moves = nil
		return next
	}

	oldIndex, inset, ready := list.ScrollAnchor()
	nextIndices := make(map[string]int, len(next))
	for i, row := range next {
		nextIndices[row.key] = i
	}
	oldScroll, nextScroll := float64(0), float64(0)
	if ready && oldIndex < len(displayed) && len(next) > 0 {
		oldScroll = float64(oldIndex*sourceChangeRowHeight) + inset
		nextScroll = sourceChangeScrollTarget(displayed, nextIndices, oldIndex, oldScroll, m.viewportHeight)
	}

	// Keep collapsing children mounted until adjacent rows reach their destination.
	// On scrolling or an intervening layout change, settle directly into the new rows.
	retain := !sameRows && animate && ready && m.retained == nil && len(next) < len(previous) &&
		sourceChangeGroupCollapse(previous, next, nextIndices)
	if retain {
		first, last := list.Visible()
		for i, row := range displayed {
			to, survives := nextIndices[row.key]
			top := float64(to*sourceChangeRowHeight) - nextScroll
			if survives && top < m.viewportHeight && top+sourceChangeRowHeight > 0 && (i < first || i > last) {
				// Large collapses can reveal rows the list has not mounted. Apply
				// the final projection immediately so it can fill the viewport.
				retain, animate = false, false
				break
			}
		}
	}
	moves := map[string]sourceChangeMove{}
	if animate && !sameRows && len(previous) > 0 {
		for i, row := range displayed {
			to, survives := nextIndices[row.key]
			if !survives && !retain {
				continue
			}
			from := m.pose(row.key, now, duration, ease)
			oldTop := float32(float64(i*sourceChangeRowHeight) - oldScroll)
			if !survives {
				moves[row.key] = sourceChangeMove{from: from, to: sourceChangePose{x: -4, inert: true}}
				continue
			}
			newTop := float32(float64(to*sourceChangeRowHeight) - nextScroll)
			if retain {
				moves[row.key] = sourceChangeMove{from: from, to: sourceChangePose{y: newTop - oldTop, opacity: 1}}
			} else if offset := oldTop + from.y - newTop; offset != 0 || from.opacity != 1 {
				moves[row.key] = sourceChangeMove{from: sourceChangePose{y: offset, opacity: from.opacity}, to: sourceChangePose{opacity: 1}}
			}
		}
		if !retain {
			existing := make(map[string]bool, len(displayed))
			for _, row := range displayed {
				existing[row.key] = true
			}
			for _, row := range next {
				if !existing[row.key] && !row.group {
					moves[row.key] = sourceChangeMove{from: sourceChangePose{y: 3}, to: sourceChangePose{opacity: 1}}
				}
			}
		}
	}
	m.moves, m.started, m.retained = moves, now, nil
	if len(moves) > 0 {
		ctx.AnimationFrame()
	}
	if retain {
		m.retained = slices.Clone(displayed)
		for i, row := range m.retained {
			if index, survives := nextIndices[row.key]; survives {
				m.retained[i] = next[index]
			}
		}
		return m.retained
	}
	if ready && len(next) > 0 && (oldScroll != nextScroll || oldIndex >= len(next)) {
		index := int(nextScroll / sourceChangeRowHeight)
		list.RestoreScrollAnchor(index, nextScroll-float64(index*sourceChangeRowHeight))
	}
	return next
}

func sourceChangeGroupCollapse(previous, next []sourceChangeRow, indices map[string]int) bool {
	collapsed := map[string]bool{}
	survivors := 0
	for _, row := range previous {
		if index, ok := indices[row.key]; ok {
			if index != survivors {
				return false
			}
			survivors++
			if row.group && row.expanded && !next[index].expanded {
				collapsed[row.area] = true
			}
		} else if row.group || !collapsed[row.area] {
			return false
		}
	}
	return survivors == len(next) && len(collapsed) > 0
}

func sourceChangeScrollTarget(previous []sourceChangeRow, indices map[string]int, anchor int, scroll, height float64) float64 {
	target := scroll
	if next, ok := indices[previous[anchor].key]; ok {
		target += float64((next - anchor) * sourceChangeRowHeight)
	}
	return math.Max(0, math.Min(target, float64(len(indices)*sourceChangeRowHeight)-height))
}
