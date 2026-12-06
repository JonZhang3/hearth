package ui

import "slices"

const (
	morphingTabMaxWidth           = 176
	morphingTabMinCompressedWidth = 96
	morphingTabEndWidth           = 48
)

// MorphingTabSlot describes a tab's geometry relative to the rail.
type MorphingTabSlot struct {
	Left, Width float32
}

// MorphingTabsLayout keeps hit targets and animated positions aligned when the
// tab rail compresses.
type MorphingTabsLayout struct {
	Gap, EndLeft, ToolbarWidth float32
	Slots                      []MorphingTabSlot
}

// MeasureMorphingTabs fits the preferred widths in visual order. It narrows
// long tabs first, then reduces gaps, then compresses all remaining widths.
func MeasureMorphingTabs(surfaceWidth, headerWidth, startWidth, gap float32, widths []float32, hasEnd bool) MorphingTabsLayout {
	count := len(widths)
	gaps := float32(max(0, count-1))
	reserved := float32(0)
	if hasEnd {
		reserved = morphingTabEndWidth
		if count > 0 {
			reserved += gap
		}
	}
	var preferred, minimum float32
	for _, width := range widths {
		preferred += width
		minimum += min(width, morphingTabMinCompressedWidth)
	}
	l := MorphingTabsLayout{Gap: gap, ToolbarWidth: max(0, headerWidth-startWidth-preferred-gaps*gap-reserved), Slots: make([]MorphingTabSlot, count)}
	baseScale, extraScale := float32(1), float32(1)
	var slotFloor float32
	if surfaceWidth != 0 && count > 0 {
		available := max(0, surfaceWidth-reserved)
		if gaps > 0 {
			l.Gap = min(gap, max(0, available-minimum)/gaps)
		}
		budget := max(0, available-l.Gap*gaps)
		if budget < minimum {
			// Reserve a share for each tab's input targets before handing
			// remaining space to longer labels.
			slotFloor = min(2*(tabCloseSize+tabCloseInset), budget/float32(count))
			var reservedFloor float32
			for _, width := range widths {
				reservedFloor += min(width, slotFloor)
			}
			baseScale, extraScale = max(0, budget-reservedFloor)/(minimum-reservedFloor), 0
		} else if budget < preferred {
			extraScale = (budget - minimum) / (preferred - minimum)
		}
	}
	for i, width := range widths {
		base := min(width, morphingTabMinCompressedWidth)
		floor := min(base, slotFloor)
		width = floor + (base-floor)*baseScale + (width-base)*extraScale
		l.Slots[i] = MorphingTabSlot{Left: l.EndLeft, Width: width}
		l.EndLeft += width + l.Gap
	}
	return l
}

func (l MorphingTabsLayout) dragSlots(insertion *MorphingTabsInsertion) []MorphingTabSlot {
	if insertion == nil {
		return l.Slots
	}
	// A local reorder hides the incoming placeholder. Capture only document slots.
	index := insertion.Index
	shift := l.Slots[index].Width + l.Gap
	slots := slices.Delete(slices.Clone(l.Slots), index, index+1)
	for i := index; i < len(slots); i++ {
		slots[i].Left -= shift
	}
	return slots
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
	return MorphingTabsDragSnapshot{Generation: d.generation, ID: d.last.ID, Left: d.left, TargetLeft: d.dropLeft(d.targetIndex), Moved: d.moved, External: d.external, Finishing: d.finishing}, true
}
