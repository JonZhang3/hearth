package ui

import n "github.com/egoist/mygo/ui"

// Empty and its slots retain the shared source layout without prescribing business actions.
func (t *Theme) Empty(ctx *n.Context) n.Element {
	return n.Column(ctx).FillWidth().MinWidth(0).Grow(1).AlignItems(n.Center).Justify(n.Center).Gap(16).Radius(RadiusXL).Padding(24).TextAlign(n.Center)
}
func (t *Theme) EmptyHeader(ctx *n.Context) n.Element {
	return n.Column(ctx).MaxWidth(384).MinWidth(0).AlignItems(n.Center).Gap(8)
}
func (t *Theme) EmptyMedia(ctx *n.Context, icon bool) n.Element {
	e := n.Box(ctx).Shrink(0).Margin(0, 0, 8, 0).Center()
	if icon {
		e.Size(32, 32).Radius(RadiusLG).Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("foreground"))
	}
	return e
}
func (t *Theme) EmptyTitle(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).FontWeight(500).LetterSpacing(-.025 * t.UIFontSize).Balance()
}
func (t *Theme) EmptyDescription(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FontSize(t.UIFontSize).LineHeight(1.625).TextColor(t.Tokens.Color("muted-foreground")).Balance()
}
func (t *Theme) EmptyContent(ctx *n.Context) n.Element {
	return n.Column(ctx).FillWidth().MaxWidth(384).MinWidth(0).AlignItems(n.Center).Gap(10).FontSize(t.UIFontSize)
}
