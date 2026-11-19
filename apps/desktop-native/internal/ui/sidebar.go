package ui

import native "github.com/egoist/mygo/ui"

// SidebarMenuButton reproduces the shared sidebar component, including its
// rectangular selection surface rather than the standalone Button capsule.
func (t *Theme) SidebarMenuButton(c *native.Context, label string, selected, disabled bool, children func()) native.Element {
	e := native.ButtonBase(c).Label(label).Disabled(disabled).DimDisabled(false).
		FillWidth().Height(32).Padding(8).Gap(8).Radius(10).FontSize(t.UIFontSize).
		FontWeight(400).AlignItems(native.Center).Justify(native.Start)
	background, foreground := native.Transparent, t.Tokens.Color("sidebar-foreground")
	if e.Hovered() && !disabled {
		background, foreground = t.Tokens.Color("state-hover"), t.Tokens.Color("sidebar-accent-foreground")
	}
	if selected {
		background, foreground = t.Tokens.Color("raised"), t.Tokens.Color("sidebar-accent-foreground")
		e.FontWeight(500)
		t.Tokens.Elevate(e, "whisper")
	}
	if e.Pressed() && !disabled {
		foreground = t.Tokens.Color("sidebar-accent-foreground")
	}
	e.Background(t.color(e, "fill", background, e.Pressed())).TextColor(foreground)
	if disabled {
		e.Opacity(.5)
	}
	t.focus(e, false)
	e.FocusRingOffset(-2)
	e.Children(children)
	return e
}

func (t *Theme) SidebarGroupLabel(c *native.Context, label string) native.Element {
	return native.Row(c).FillWidth().Height(32).PaddingX(8).AlignItems(native.Center).
		FontSize(t.UIFontSize - 2).FontWeight(500).TextColor(t.Tokens.Color("faint-foreground")).
		Children(func() { native.Text(c, label) })
}
