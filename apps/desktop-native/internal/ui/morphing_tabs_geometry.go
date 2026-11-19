package ui

import (
	native "github.com/egoist/mygo/ui"
	"math"
)

// MorphingTabsLayout is shared by hit targets, animated positions and the liquid
// surface. Keeping one measurement prevents a compressed rail from separating
// the selected tab from its panel notch.
type MorphingTabsLayout struct {
	TabWidth, Gap, EndLeft, ToolbarWidth float32
	Slots                                []float32
}

// MeasureMorphingTabs preserves the source's three compression tiers: width,
// gap, then the minimum width itself. The caller supplies measured rail gap and
// start-control width; no product toolbar width is guessed here.
func MeasureMorphingTabs(surfaceWidth, headerWidth, startWidth, gap float32, count int, hasEnd bool) MorphingTabsLayout {
	reserved := float32(0)
	if hasEnd {
		reserved = 48
		if count > 0 {
			reserved += gap
		}
	}
	l := MorphingTabsLayout{TabWidth: 176, Gap: gap, ToolbarWidth: max(0, headerWidth-startWidth-float32(count)*176-float32(max(0, count-1))*gap-reserved)}
	if surfaceWidth != 0 && count > 0 {
		inner := surfaceWidth - reserved
		widthAt := func(g float32) float32 {
			return float32(math.Floor(float64((inner - g*float32(count-1)) / float32(count))))
		}
		switch {
		case widthAt(gap) >= 96:
			l.TabWidth = min(176, widthAt(gap))
		case count > 1 && widthAt(0) >= 96:
			l.TabWidth = 96
			l.Gap = max(0, float32(math.Floor(float64((inner-96*float32(count))/float32(count-1)))))
		default:
			l.TabWidth = max(0, widthAt(0))
			l.Gap = 0
		}
	}
	l.Slots = make([]float32, count)
	for i := range l.Slots {
		l.Slots[i] = float32(i) * (l.TabWidth + l.Gap)
	}
	l.EndLeft = float32(count) * (l.TabWidth + l.Gap)
	return l
}

// MorphingTabsLiquidPath ports every segment of liquidTabPath to native vector
// drawing. The path includes the panel's top twelve DIPs; its body is separate.
func MorphingTabsLiquidPath(originX, originY, left, surfaceWidth, tabWidth float32) *native.Path {
	left = max(0, min(surfaceWidth-tabWidth, left))
	right := left + tabWidth
	leftJoin, rightJoin := max(0, left-12), min(surfaceWidth, right+12)
	leftDepth, rightDepth := min(float32(12), left-leftJoin), min(float32(12), rightJoin-right)
	leftControl, rightControl := leftDepth*.55, rightDepth*.55
	leftRadius, rightRadius := min(float32(12), leftJoin), min(float32(12), surfaceWidth-rightJoin)
	p := new(native.Path)
	p.MoveTo(originX, originY+48).
		LineTo(originX, originY+36+leftRadius).
		QuadTo(originX, originY+36, originX+leftRadius, originY+36).
		LineTo(originX+leftJoin, originY+36).
		CubeTo(originX+leftJoin+leftControl, originY+36, originX+left, originY+36-leftDepth+leftControl, originX+left, originY+36-leftDepth).
		LineTo(originX+left, originY+10).
		QuadTo(originX+left, originY, originX+left+10, originY).
		LineTo(originX+right-10, originY).
		QuadTo(originX+right, originY, originX+right, originY+10).
		LineTo(originX+right, originY+36-rightDepth).
		CubeTo(originX+right, originY+36-rightDepth+rightControl, originX+rightJoin-rightControl, originY+36, originX+rightJoin, originY+36).
		LineTo(originX+surfaceWidth-rightRadius, originY+36).
		QuadTo(originX+surfaceWidth, originY+36, originX+surfaceWidth, originY+36+rightRadius).
		LineTo(originX+surfaceWidth, originY+48).Close()
	return p
}

// MorphingTabsDragSnapshot exposes animation targets without granting the
// renderer ownership of the ordering transaction.
type MorphingTabsDragSnapshot struct {
	Generation                 uint64
	ID                         string
	Left, TargetLeft           float32
	Moved, External, Finishing bool
}

func (s *MorphingTabsState) DragSnapshot() (MorphingTabsDragSnapshot, bool) {
	d := s.drag
	if d == nil {
		return MorphingTabsDragSnapshot{}, false
	}
	return MorphingTabsDragSnapshot{Generation: d.generation, ID: d.last.ID, Left: d.left, TargetLeft: d.slots[d.targetIndex], Moved: d.moved, External: d.external, Finishing: d.finishing}, true
}
