package ui

import (
	"math"
	"slices"

	native "github.com/egoist/mygo/ui"
)

// MorphingTab describes component-owned interactions only. Document lifetime,
// preview promotion and unsaved-close decisions remain with the worktree owner.
type MorphingTab struct {
	ID, Label, Title string
	Disabled         bool
	Fixed            bool // Corresponds to reorderable=false, independent of selection.
	Unclosable       bool
}

// MorphingTabDragEvent is the native equivalent of the source rail's pointer
// event contract. Coordinates and source bounds are in window DIPs.
type MorphingTabDragEvent struct {
	Phase, ID              string
	X, Y, OffsetX, OffsetY float32
	SourceRect             native.Rect
}

// MorphingTabsCallbacks lets the worktree accept selection, ordering, preview
// promotion and close requests without moving product ownership into the rail.
type MorphingTabsCallbacks struct {
	OnValueChange func(string)
	OnOrderChange func(ids []string, movedID string)
	OnDoubleClick func(string)
	OnClose       func(string)
	// OnDrag returns true while an external coordinator owns this gesture.
	OnDrag func(MorphingTabDragEvent) bool
}

type morphingTabDrag struct {
	generation                        uint64
	pointer                           int64
	originX, originY, startLeft, left float32
	startIndex, targetIndex           int
	moved, external, finishing        bool
	railX, railShift                  float32 // rail origin at the press, and its movement since
	railTracked                       bool
	startOrder                        []string
	slots                             []MorphingTabSlot
	last                              MorphingTabDragEvent
}

// MorphingTabsState retains local order and a gesture snapshot across frames.
// Construct once with NewMorphingTabsState; call Sync when the parent's items
// change. Controlled selection is never written by the component.
type MorphingTabsState struct {
	items              map[string]MorphingTab
	order, previousIDs []string
	value              string
	controlledValue    string
	controlled         bool
	callbacks          MorphingTabsCallbacks
	drag               *morphingTabDrag
	suppressClick      bool
	generation         uint64
}

// NewMorphingTabsState uses the first item only when defaultValue is nil,
// preserving an explicitly empty value's enabled-item fallback.
func NewMorphingTabsState(items []MorphingTab, defaultValue *string) *MorphingTabsState {
	s := &MorphingTabsState{}
	if defaultValue != nil {
		s.value = *defaultValue
	} else if len(items) > 0 {
		s.value = items[0].ID
	}
	s.Sync(items, nil, MorphingTabsCallbacks{})
	return s
}

// Sync mirrors item reconciliation, including cancellation when a concurrent
// close or external move invalidates an in-flight ordering snapshot. A nil value
// is uncontrolled; a pointer to an empty string is controlled with no selection.
func (s *MorphingTabsState) Sync(items []MorphingTab, value *string, callbacks MorphingTabsCallbacks) {
	s.callbacks = callbacks
	s.controlled = value != nil
	if value != nil {
		s.controlledValue = *value
	}
	ids := make([]string, len(items))
	s.items = make(map[string]MorphingTab, len(items))
	for i, item := range items {
		ids[i], s.items[item.ID] = item.ID, item
	}
	if !slices.Equal(ids, s.previousIDs) {
		if s.drag != nil {
			s.FinishDrag(s.drag.pointer, true)
		}
		s.previousIDs = slices.Clone(ids)
		s.order = slices.Clone(ids)
	}
	current := s.currentValue()
	if _, exists := s.items[current]; current != "" && exists {
		return
	}
	if active := s.ActiveID(); active != "" && active != current {
		s.Select(active)
	}
}

func (s *MorphingTabsState) currentValue() string {
	if s.controlled {
		return s.controlledValue
	}
	return s.value
}

// Order returns a copy so callbacks cannot corrupt the active drag snapshot.
func (s *MorphingTabsState) Order() []string { return slices.Clone(s.order) }

// ActiveID resolves the active tab for controlled and uncontrolled state.
// An explicitly selected disabled item stays selected; it is not activatable.
func (s *MorphingTabsState) ActiveID() string {
	current := s.currentValue()
	if _, ok := s.items[current]; current != "" && ok {
		return current
	}
	first := ""
	for _, id := range s.order {
		if item, ok := s.items[id]; ok {
			if first == "" {
				first = id
			}
			if !item.Disabled {
				return id
			}
		}
	}
	return first
}

func (s *MorphingTabsState) Select(id string) {
	if item, ok := s.items[id]; ok && item.Disabled {
		return
	}
	if !s.controlled {
		s.value = id
	}
	if s.callbacks.OnValueChange != nil {
		s.callbacks.OnValueChange(id)
	}
}

// PointerDown mirrors the root capture handler, including presses on fixed
// tabs and close controls that do not start a reorder gesture.
func (s *MorphingTabsState) PointerDown() { s.suppressClick = false }

// Click consumes the synthesized click after a pointer reorder, preventing an
// inactive document from becoming selected just because it was rearranged.
func (s *MorphingTabsState) Click(id string) {
	if s.suppressClick {
		s.suppressClick = false
		return
	}
	if s.drag != nil && s.drag.last.ID == id && s.drag.moved {
		return
	}
	s.Select(id)
}

func (s *MorphingTabsState) DoubleClick(id string) {
	if item, ok := s.items[id]; ok && !item.Disabled && s.callbacks.OnDoubleClick != nil {
		s.callbacks.OnDoubleClick(id)
	}
}

// Close requests product-owned closure without removing or selecting any item.
func (s *MorphingTabsState) Close(id string) {
	if item, ok := s.items[id]; ok && !item.Unclosable && s.callbacks.OnClose != nil {
		s.callbacks.OnClose(id)
	}
}

// Arrow returns the requested focus target; selection remains controlled. The
// source advances one slot, including a disabled neighbour, rather than skipping.
func (s *MorphingTabsState) Arrow(id string, direction int, alt bool) string {
	index := slices.Index(s.order, id)
	if index < 0 || (direction != -1 && direction != 1) {
		return ""
	}
	if alt {
		next := index + direction
		item := s.items[id]
		if next < 0 || next >= len(s.order) || item.Disabled || item.Fixed || s.items[s.order[next]].Fixed {
			return ""
		}
		s.commit(moveTab(s.order, index, next), true, id)
		return ""
	}
	next := s.order[(index+direction+len(s.order))%len(s.order)]
	s.Select(next)
	return next
}

func moveTab(order []string, from, to int) []string {
	next := slices.Clone(order)
	id := next[from]
	next = append(next[:from], next[from+1:]...)
	next = slices.Insert(next, to, id)
	return next
}

func (s *MorphingTabsState) commit(order []string, notify bool, id string) {
	s.order = slices.Clone(order)
	if notify && s.callbacks.OnOrderChange != nil {
		s.callbacks.OnOrderChange(slices.Clone(order), id)
	}
}

// BeginDrag captures the slot geometry; resizes do not change the transaction's
// ordering thresholds midway through a pointer gesture.
func (s *MorphingTabsState) BeginDrag(id string, pointer int64, x, y float32, rect native.Rect, slots []MorphingTabSlot) bool {
	item, ok := s.items[id]
	index := slices.Index(s.order, id)
	if !ok || item.Disabled || item.Fixed || s.drag != nil || index < 0 || len(slots) != len(s.order) {
		return false
	}
	s.PointerDown()
	s.generation++
	left := slots[index].Left
	s.drag = &morphingTabDrag{pointer: pointer, originX: x, originY: y, startLeft: left, left: left, startIndex: index, targetIndex: index, startOrder: slices.Clone(s.order), slots: slices.Clone(slots), last: MorphingTabDragEvent{Phase: "start", ID: id, X: x, Y: y, OffsetX: x - rect.X, OffsetY: y - rect.Y, SourceRect: rect}}
	s.drag.generation = s.generation
	return true
}

// dropLeft gives the dragged tab's position after the intervening tabs shift.
func (d *morphingTabDrag) dropLeft(index int) float32 {
	slot := d.slots[index]
	if index > d.startIndex {
		return slot.Left + slot.Width - d.slots[d.startIndex].Width
	}
	return slot.Left
}

func (s *MorphingTabsState) MoveDrag(pointer int64, x, y float32) {
	d := s.drag
	if d == nil || d.finishing || d.pointer != pointer {
		return
	}
	// Measure the pointer against the rail, which can itself move mid-gesture.
	delta := x - d.originX - d.railShift
	if !d.moved && math.Hypot(float64(delta), float64(y-d.originY)) < 5 {
		return
	}
	if !d.moved {
		d.moved, s.suppressClick = true, true
		if s.callbacks.OnDrag != nil {
			s.callbacks.OnDrag(d.last)
		}
	}
	d.last.Phase, d.last.X, d.last.Y = "move", x, y
	external := s.callbacks.OnDrag != nil && s.callbacks.OnDrag(d.last)
	if external {
		d.external = true
		return
	}
	if d.external {
		d.targetIndex = d.startIndex
	}
	d.external = false
	low, high := d.startIndex, d.startIndex
	for low > 0 && !s.items[d.startOrder[low-1]].Fixed {
		low--
	}
	for high < len(d.startOrder)-1 && !s.items[d.startOrder[high+1]].Fixed {
		high++
	}
	d.left = max(d.dropLeft(low), min(d.dropLeft(high), d.startLeft+delta))
	// Use the midpoint between successive drop positions so each neighbor's
	// own width determines how far the dragged tab must move to pass it.
	target := d.startIndex
	for target < high && d.left > (d.dropLeft(target)+d.dropLeft(target+1))/2 {
		target++
	}
	for target > low && d.left < (d.dropLeft(target)+d.dropLeft(target-1))/2 {
		target--
	}
	d.targetIndex = target
}

// TrackRail reports the rail's window X for the current gesture. The first
// report is its origin; later ones keep the reorder delta relative to the
// rail when it moves, as when a sidebar animates beside it, while drag
// events keep reporting true window coordinates.
func (s *MorphingTabsState) TrackRail(x float32) {
	d := s.drag
	if d == nil {
		return
	}
	if !d.railTracked {
		d.railX, d.railTracked = x, true
	}
	d.railShift = x - d.railX
}

// FinishDrag starts settling but does not persist the new order. The renderer
// calls CompleteDrag only after the dragged and displaced springs have settled.
func (s *MorphingTabsState) FinishDrag(pointer int64, cancelled bool) {
	d := s.drag
	if d == nil || d.pointer != pointer || (d.finishing && !cancelled) {
		return
	}
	if !d.moved {
		s.drag = nil
		return
	}
	event := d.last
	event.Phase = "end"
	if cancelled {
		event.Phase = "cancel"
	}
	external := d.external
	if s.callbacks.OnDrag != nil {
		external = s.callbacks.OnDrag(event)
	}
	if cancelled || external {
		s.drag = nil
		return
	}
	d.finishing = true
}

// EndDrag includes the final window-level pointer coordinates even when the
// pointer was released outside the source rail without another move event.
func (s *MorphingTabsState) EndDrag(pointer int64, x, y float32, cancelled bool) {
	if s.drag != nil && s.drag.pointer == pointer {
		s.drag.last.X, s.drag.last.Y = x, y
	}
	s.FinishDrag(pointer, cancelled)
}

// CompleteDrag must be called only for the current settling gesture. The
// generation token prevents stale animation completions from committing a new
// drag even when the platform reuses the same mouse pointer identifier.
func (s *MorphingTabsState) CompleteDrag(generation uint64) {
	d := s.drag
	if d == nil || d.generation != generation || !d.finishing {
		return
	}
	s.drag = nil
	next := moveTab(d.startOrder, d.startIndex, d.targetIndex)
	s.commit(next, !slices.Equal(next, d.startOrder), d.last.ID)
}

// Cancel releases external gesture ownership when the rail unmounts.
func (s *MorphingTabsState) Cancel() {
	if d := s.drag; d != nil && d.moved && !d.finishing && s.callbacks.OnDrag != nil {
		event := d.last
		event.Phase = "cancel"
		s.callbacks.OnDrag(event)
	}
	s.drag = nil
}

// VisualIndex accounts for displaced tabs and a resolved ActiveInsertion.
func (s *MorphingTabsState) VisualIndex(index int, insertion *MorphingTabsInsertion) int {
	visual := index
	if d := s.drag; d != nil && d.moved && !d.external {
		if index == d.startIndex {
			visual = d.targetIndex
		} else if d.targetIndex > d.startIndex && index > d.startIndex && index <= d.targetIndex {
			visual = index - 1
		} else if d.targetIndex < d.startIndex && index >= d.targetIndex && index < d.startIndex {
			visual = index + 1
		}
	}
	if insertion != nil && visual >= insertion.Index {
		visual++
	}
	return visual
}

// MorphingTabsInsertion reserves space without inventing a synthetic document.
type MorphingTabsInsertion struct {
	SessionID, ID string
	Index         int
}

func (s *MorphingTabsState) ActiveInsertion(in *MorphingTabsInsertion) *MorphingTabsInsertion {
	if in == nil || slices.Contains(s.order, in.ID) || (s.drag != nil && s.drag.moved && !s.drag.external) {
		return nil
	}
	copy := *in
	copy.Index = max(0, min(len(s.order), copy.Index))
	return &copy
}
