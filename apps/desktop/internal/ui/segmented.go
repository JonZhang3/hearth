package ui

import n "github.com/egoist/mygo/ui"

// SegmentedChoice preserves the single-choice ToggleGroup's roving keyboard focus.
func (t *Theme) SegmentedChoice(c *n.Context, selected *int, label string, disabled bool, labels ...string) n.Element {
	group := n.SegmentedBase(c, selected, len(labels))
	t.segmentedTrack(group.Track).Label(label).Row().Wrap().MaxWidthPercent(100).AlignSelf(n.Start).Children(func() {
		for i, text := range labels {
			item := group.Segment(i).Label(text).Disabled(disabled).Cursor(t.ActionCursor(disabled)).Height(32).PaddingX(12).FontSize(t.UIFontSize).FontWeight(500)
			t.segmentedItem(item, *selected == i, disabled)
			t.focus(item, false)
			item.Children(func() { n.Text(c, text) })
		}
	})
	return group.Track
}

func (t *Theme) segmentedTrack(track n.Element) n.Element {
	fill := t.Tokens.Color("state-hover")
	if t.Tokens.Dark {
		fill = t.Tokens.Color("sunken")
	}
	return track.Padding(2).Gap(2).Radius(RadiusLG).Background(fill)
}

func (t *Theme) segmentedItem(item n.Element, selected, disabled bool) {
	fill := n.Transparent
	switch {
	case selected:
		fill = t.Tokens.Color("raised")
	case !disabled && item.Hovered():
		fill = t.Tokens.Color("state-hover")
	}
	item.Radius(RadiusLG).Background(t.color(item, "segment-fill", fill, false)).TextColor(t.Tokens.Color("foreground"))
}
