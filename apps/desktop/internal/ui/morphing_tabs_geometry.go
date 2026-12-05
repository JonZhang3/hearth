package ui

import "math"

// MorphingTabsLayout keeps hit targets and animated positions aligned when the
// tab rail compresses.
type MorphingTabsLayout struct {
	TabWidth, Gap, EndLeft, ToolbarWidth float32
	Slots                                []float32
}

// MeasureMorphingTabs compresses in three stages: width,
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
