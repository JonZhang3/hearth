package ui

import (
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"
)

const (
	tabTrackHeight   = 32
	tabTrackPadding  = 3
	tabTriggerHeight = tabTrackHeight - 2*tabTrackPadding - 1
	tabTriggerGap    = 6
	tabLabelWeight   = 500
)

// TabItem pairs a stable value with the content it displays when selected.
type TabItem struct {
	Value, Label string
	Content      func(*n.Context)
}

// TabsOptions controls the compact tab list and reports changes to its bound value.
type TabsOptions struct {
	Label         string
	Disabled      bool
	OnValueChange func(string)
}

// tabIndicator slides the selected tab's fill from where it last showed. Its
// boxes are relative to the track, so moving the track itself animates nothing.
type tabIndicator struct {
	value       string
	started     time.Time
	from, shown n.Rect
}

// Tabs switches between panels using MyGo's native tab keyboard and accessibility behavior.
// Without any Content, as for a filter, it is only as wide as its tabs.
func (t *Theme) Tabs(c *n.Context, value *string, items []TabItem, o TabsOptions) n.Element {
	root := n.Column(c).MinWidth(0).MaxWidthPercent(100).Gap(16)
	if slices.ContainsFunc(items, func(item TabItem) bool { return item.Content != nil }) {
		root.FillWidth()
	}
	if len(items) == 0 {
		return root
	}
	index := n.Local(root, "tab-index", func() int { return 0 })
	root.Children(func() {
		*index = max(0, slices.IndexFunc(items, func(item TabItem) bool { return item.Value == *value }))
		tabs := n.TabsBase(c.Key("list"), index, len(items))
		triggers := make([]n.Element, len(items))
		t.styleTabTrack(tabs.List).Wrap().MaxWidthPercent(100).AlignSelf(n.Start).AlignItems(n.Center).Padding(tabTrackPadding).Label(o.Label).Children(func() {
			for i, item := range items {
				trigger := tabs.Tab(i).Height(tabTriggerHeight).Label(item.Label).Disabled(o.Disabled).Cursor(t.ActionCursor(o.Disabled))
				triggers[i] = trigger
			}
		})
		changed := tabs.List.Changed()
		active := items[*index]
		if changed && !o.Disabled && active.Value != *value {
			*value = active.Value
			if o.OnValueChange != nil {
				o.OnValueChange(active.Value)
			}
		}
		for i, trigger := range triggers {
			selected := i == *index
			trigger.Border(1, n.Transparent)
			t.styleTabTrigger(trigger, selected, o.Disabled, trigger.Hovered())
			t.focus(trigger, false)
			trigger.Children(func() { n.Text(c, items[i].Label).MaxLines(1) })
		}
		t.slideTabFill(c, tabs.List, triggers[*index], active.Value, o.Disabled)
		if active.Content != nil {
			activeTab := triggers[*index]
			ctx := c.Key("panel")
			panel := n.Column(ctx).FillWidth().MinWidth(0).Gap(16).Role(n.RoleTabPanel).LabelledBy(activeTab)
			activeTab.Controls(panel)
			panel.Children(func() { active.Content(ctx) })
		}
	})
	return root
}

func (t *Theme) styleTabTrack(e n.Element) n.Element {
	return e.MinHeight(tabTrackHeight).Radius(RadiusLG).Background(t.Tokens.Color("muted"))
}

// slideTabFill paints the selected tab's fill on the track, under every label,
// and slides it when the selection changes. A resize moves it at once.
func (t *Theme) slideTabFill(c *n.Context, track, selected n.Element, value string, disabled bool) {
	s := n.Local(track, "indicator", func() tabIndicator { return tabIndicator{value: value} })
	if s.value != value {
		s.value = value
		s.started = time.Time{}
		if s.shown.W > 0 && !c.Preferences().ReduceMotion {
			s.from, s.started = s.shown, c.Now()
		}
	}
	motion := t.Tokens.Animation("motion-emphasis", "easing-standard")
	fill, edge := t.Tokens.Color("raised"), t.Tokens.Color("edge")
	if disabled {
		fill, edge = fill.Alpha(.5), edge.Alpha(.5)
	}
	track.Draw(func(p *n.Painter, r n.Rect) {
		// Layout is done when painting starts, so this is the tab's place in this frame.
		tab := selected.LayoutBounds()
		box := n.Rect{X: tab.X - r.X, Y: tab.Y - r.Y, W: tab.W, H: tab.H}
		if elapsed := p.Now().Sub(s.started); !s.started.IsZero() && elapsed < motion.Duration {
			progress := motion.Ease(float32(elapsed) / float32(motion.Duration))
			box.X = s.from.X + (box.X-s.from.X)*progress
			box.Y = s.from.Y + (box.Y-s.from.Y)*progress
			box.W = s.from.W + (box.W-s.from.W)*progress
			p.AnimationFrameRate(120)
		}
		s.shown = box
		box.X, box.Y = box.X+r.X, box.Y+r.Y
		if !disabled {
			t.Tokens.PaintElevation(p, box, RadiusMD, "raised")
		}
		p.Fill(box, fill, RadiusMD)
		p.Stroke(box, edge, RadiusMD, 1)
	})
}

// styleTabFloating is the fill of a tab lifted by a drag.
func (t *Theme) styleTabFloating(e n.Element) {
	e.Radius(RadiusMD).Background(t.Tokens.Color("raised")).Border(1, t.Tokens.Color("edge-strong"))
	t.Tokens.Elevate(e, "floating")
}

func (t *Theme) styleTabTrigger(e n.Element, active, disabled, hovered bool) {
	foreground := t.Tokens.Color("foreground")
	if !active && (disabled || !hovered) {
		if t.Tokens.Dark {
			foreground = t.Tokens.Color("muted-foreground")
		} else {
			foreground = foreground.Alpha(.6)
		}
	}
	e.Center().Padding(2, 6).Gap(tabTriggerGap).Radius(RadiusMD).FontSize(t.UIFontSize).FontWeight(tabLabelWeight).
		DimDisabled(false).TextColor(t.color(e, "foreground", foreground, false))
	if disabled {
		e.Opacity(.5)
	}
}
