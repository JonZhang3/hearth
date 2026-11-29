package ui

import n "github.com/egoist/mygo/ui"

// SegmentedChoice preserves the single-choice ToggleGroup's roving keyboard focus.
func (t *Theme) SegmentedChoice(c *n.Context, selected *int, label string, disabled bool, labels ...string) n.Element {
	group := n.SegmentedBase(c, selected, len(labels))
	fill := t.Tokens.Color("state-hover")
	if t.Tokens.Dark {
		fill = t.Tokens.Color("sunken")
	}
	group.Track.Label(label).Row().Wrap().MaxWidthPercent(100).Padding(2).Gap(2).Radius(Radius2XL).Background(fill).AlignSelf(n.Start).Children(func() {
		for i, text := range labels {
			item := group.Segment(i).Label(text).Disabled(disabled).Cursor(t.ActionCursor(disabled)).Height(32).PaddingX(12).Radius(RadiusFull).FontSize(t.UIFontSize).FontWeight(500)
			background := n.Transparent
			if item.Hovered() {
				background = t.Tokens.Color("state-hover")
			}
			if *selected == i {
				background = t.Tokens.Color("raised")
				t.Tokens.Elevate(item, "raised")
			}
			item.Background(t.color(item, "fill", background, false)).TextColor(t.Tokens.Color("foreground"))
			t.focus(item, false)
			item.Children(func() { n.Text(c, text) })
		}
	})
	return group.Track
}
