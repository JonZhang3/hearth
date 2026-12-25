package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// NoticeOptions describes a failure that belongs to a dialog, panel or page.
// A failure of one input uses FieldError under that input instead.
type NoticeOptions struct {
	// Title names what failed. It is empty where the surroundings already do.
	Title string
	// Text gives the reason and the next step.
	Text string
	// Detail is technical information, folded behind DetailLabel.
	Detail      string
	DetailLabel string
	CopyLabel   string
	Copy        func()
	// Neutral marks something worth knowing that stopped nothing.
	Neutral bool
}

// Notice is the one inline style for operation failures. Only the icon and a
// light fill carry the tone, so long text stays readable.
func (t *Theme) Notice(ctx *n.Context, o NoticeOptions) n.Element {
	key, icon := "destructive", "AlertCircleIcon"
	if o.Neutral {
		key, icon = "muted-foreground", "InformationCircleIcon"
	}
	tone := t.Tokens.Color(key)
	root := n.Row(ctx).FillWidth().MinWidth(0).Padding(8, 10).Gap(8).AlignItems(n.Start).Radius(RadiusLG).
		Background(tone.Alpha(.07)).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Role(n.RoleAlert)
	open := n.Local(root, "details", func() bool { return false })
	root.Children(func() {
		n.Box(ctx).Size(16, 16).Shrink(0).Translate(0, (t.UIFontSize+6-16)/2).Children(func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(tone).AccessHidden(true)
		})
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			body := t.Tokens.Color("foreground")
			if o.Title != "" {
				n.Text(ctx, o.Title).FillWidth().Wrap().TextColor(body)
				body = t.Tokens.Color("muted-foreground")
			}
			if o.Text != "" {
				n.Text(ctx, o.Text).FillWidth().Wrap().Selectable().TextColor(body)
			}
			if o.Detail == "" {
				return
			}
			n.Row(ctx).AlignItems(n.Center).Gap(4).Children(func() {
				t.DisclosureButton(ctx, o.DetailLabel, open)
				if *open && o.Copy != nil && t.Button(ctx.Key("copy"), ButtonOptions{Label: o.CopyLabel, Variant: ButtonText, Size: "sm"}).PaddingX(4).Clicked() {
					o.Copy()
				}
			})
			if *open {
				n.Scroll(ctx.Key("detail")).FillWidth().MaxHeight(160).Children(func() {
					n.Text(ctx, o.Detail).FillWidth().Wrap().Selectable().Font(t.CodeFont).FontSize(t.CaptionFontSize()).
						LineHeight(1.5).TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
		})
	})
	return root
}
