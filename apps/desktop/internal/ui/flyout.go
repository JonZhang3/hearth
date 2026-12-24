package ui

import (
	"time"

	n "github.com/egoist/mygo/ui"
)

// FlyoutState is the panel open beside one of a popover's rows, if any.
type FlyoutState struct {
	// Open names the row whose panel shows.
	Open  string
	hover string
	since time.Time
	// settled is set once the pointer had its effect on the row it rests on,
	// so a panel closed by Escape stays closed under it.
	settled bool
	refocus bool
	// left names the row whose panel closed with nothing else opened, which
	// takes the focus back.
	left   string
	height float32
}

const (
	// flyoutDelay lets the pointer cross other rows on its way to a panel.
	flyoutDelay = 150 * time.Millisecond
	flyoutGap   = 8
	flyoutEdge  = 8
)

// Show opens the panel of a row, or closes the one open for an empty id.
func (s *FlyoutState) Show(id string) {
	if s.Open == id {
		s.refocus = id != ""
		return
	}
	if s.left = ""; id == "" {
		s.left = s.Open
	}
	s.Open, s.height, s.refocus = id, 0, false
}

// Refocus reports once that the person pressed the row of a panel that was
// open already, whose content then takes the focus back.
func (s *FlyoutState) Refocus() bool {
	refocus := s.refocus
	s.refocus = false
	return refocus
}

// FlyoutRoom is the width a panel can have beside row, on its wider side.
func (t *Theme) FlyoutRoom(c *n.Context, row n.Element) float32 {
	width, _ := c.Size()
	b := row.Bounds()
	return max(b.X, width-b.X-b.W) - flyoutGap - flyoutEdge
}

// FlyoutRow opens the panel of id as the pointer rests on row or presses it,
// and for Right while it has the focus. A row without a panel closes the one
// of another. It reports a press or key instead when the panel has no room.
func (t *Theme) FlyoutRow(c *n.Context, s *FlyoutState, id string, row n.Element, panel, fits bool) bool {
	if s.left == id {
		s.left = ""
		row.Focus()
	}
	target := ""
	if panel && fits {
		target = id
	}
	if c.Preferences().Hover() && row.Hovered() {
		if s.hover != id {
			s.hover, s.since, s.settled = id, c.Now(), false
		}
		if !s.settled {
			if wait := flyoutDelay - c.Now().Sub(s.since); wait > 0 {
				c.After(wait)
			} else if s.settled = true; s.Open != target {
				s.Show(target)
			}
		}
	} else if s.hover == id {
		s.hover = ""
	}
	if !panel {
		return false
	}
	row.HasPopup(n.PopupDialog).Expanded(s.Open == id)
	if !row.Clicked() && !row.Shortcut(0, n.KeyRight) {
		return false
	}
	if s.settled = true; fits {
		s.Show(id)
	}
	return !fits
}

// Flyout shows the panel of id beside row, on the side with room, while it is
// open. It keeps the height it had, so a search field in it does not move as
// results come and go.
func (t *Theme) Flyout(c *n.Context, s *FlyoutState, id string, row n.Element, width float32, label string, content func()) {
	if s.Open != id {
		return
	}
	visible := true
	n.PopoverBase(c, row, &visible, func(panel n.Element) {
		t.observeTransientInput(panel)
		t.PopoverSurface(c, panel, RadiusXL)
		panel.Key(label).Column().Width(width).Role(n.RoleDialog).Label(label).FontSize(t.UIFontSize).
			AttachTo(row, n.AnchorTopEnd, n.AnchorTopStart).Margin(0, 0, 0, flyoutGap).AttachEdgeMargin(flyoutEdge)
		s.height = max(s.height, panel.LayoutBounds().H)
		panel.MinHeight(s.height)
		t.Tokens.Elevate(panel, "floating")
		content()
	})
	if !visible && s.Open == id {
		s.Show("")
		c.Invalidate()
	}
}
