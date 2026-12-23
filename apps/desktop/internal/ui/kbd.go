package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
	"regexp"
)

var arrowKeyPattern = regexp.MustCompile(`ArrowUp|ArrowDown|ArrowLeft|ArrowRight|[↑↓←→⇥↵]`)
var arrowKeyIcons = map[string]string{
	"ArrowUp": "ArrowUp01Icon", "↑": "ArrowUp01Icon", "ArrowDown": "ArrowDown01Icon", "↓": "ArrowDown01Icon",
	"ArrowLeft": "ArrowLeft01Icon", "←": "ArrowLeft01Icon", "ArrowRight": "ArrowRight01Icon", "→": "ArrowRight01Icon",
	"⇥": "ArrowRight03Icon", "↵": "CornerDownLeftIcon",
}

// Kbd renders direction, Tab and Return keys using the original Hugeicons rather than font arrows.
// Tooltip context reverses the token colors exactly as the source component does.
func (t *Theme) Kbd(c *native.Context, keys string, inTooltip bool) native.Element {
	p := t.Tokens
	fill, foreground, border := p.Color("raised"), p.Color("muted-foreground"), p.Color("edge")
	if inTooltip {
		amount := float32(.2)
		if p.Dark {
			amount = .1
		}
		fill, foreground, border = p.Color("background").Alpha(amount), p.Color("background"), native.Transparent
	}
	e := native.Row(c).Height(20).MinWidth(20).Shrink(0).Center().Gap(4).PaddingX(4).Radius(RadiusMD).Border(1, border).Background(fill).TextColor(foreground).FontSize(t.CaptionFontSize()).FontWeight(500).PassThrough()
	matches := arrowKeyPattern.FindAllStringIndex(keys, -1)
	if len(matches) > 0 {
		e.Label(keys)
	}
	e.Children(func() {
		start := 0
		for _, match := range matches {
			if match[0] > start {
				native.Text(c, keys[start:match[0]])
			}
			native.Icon(c, icons.Get(arrowKeyIcons[keys[match[0]:match[1]]], false)).Size(12, 12).AccessHidden(true)
			start = match[1]
		}
		if start < len(keys) {
			native.Text(c, keys[start:])
		}
	})
	return e
}

// KbdGroup keeps a single inline sequence of keyboard hints.
func KbdGroup(c *native.Context, children func()) native.Element {
	return native.Row(c).Gap(4).Children(children)
}
