package ui

import (
	"slices"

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

// Tabs switches between panels using MyGo's native tab keyboard and accessibility behavior.
func (t *Theme) Tabs(c *n.Context, value *string, items []TabItem, o TabsOptions) n.Element {
	root := n.Column(c).FillWidth().MinWidth(0).Gap(16)
	if len(items) == 0 {
		return root
	}
	index := n.Local(root, "tab-index", func() int { return 0 })
	root.Children(func() {
		*index = max(0, slices.IndexFunc(items, func(item TabItem) bool { return item.Value == *value }))
		tabs := n.TabsBase(c.Key("list"), index, len(items))
		triggers := make([]n.Element, len(items))
		t.styleTabTrack(tabs.List).AlignSelf(n.Start).AlignItems(n.Center).Padding(tabTrackPadding).Label(o.Label).Children(func() {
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
			if selected {
				t.styleTabFill(trigger, t.Tokens.Color("raised"), "raised")
			}
			t.styleTabTrigger(trigger, selected, o.Disabled, trigger.Hovered())
			t.focus(trigger, false)
			trigger.Children(func() { n.Text(c, items[i].Label).MaxLines(1) })
		}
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
	return e.Height(tabTrackHeight).Radius(RadiusLG).Background(t.Tokens.Color("muted"))
}

func (t *Theme) styleTabFill(e n.Element, fill n.Color, elevation string) {
	edge := "edge"
	if elevation == "floating" {
		edge = "edge-strong"
	}
	e.Radius(RadiusMD).Background(fill).Border(1, t.Tokens.Color(edge))
	t.Tokens.Elevate(e, elevation)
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
