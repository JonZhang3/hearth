package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	n "github.com/egoist/mygo/ui"
	"time"
)

type SheetSide string

const (
	SheetRight  SheetSide = "right"
	SheetLeft   SheetSide = "left"
	SheetTop    SheetSide = "top"
	SheetBottom SheetSide = "bottom"
)

type SheetOptions struct {
	DialogOptions
	Side SheetSide
	// Width overrides the source's default 75% side sheet, as Sidebar's
	// mobile 18rem content does. Zero retains the ordinary Sheet breakpoint.
	Width float32
}

// SheetContent preserves the source's independent modal ownership and 40-DIP side entrance.
// The caller keeps invoking it while closed, retaining its exit and focus-return scope.
func (t *Theme) SheetContent(ctx *n.Context, state *DialogState, open *bool, o SheetOptions, content func(n.Element)) {
	if !state.updateDuration(ctx, *open, true, 200*time.Millisecond) {
		return
	}
	width, _ := ctx.Size()
	n.Overlay(ctx, func() {
		backdrop := t.Modal(n.Box(ctx).Key(state).Absolute().Fill())
		outside := backdrop.Pressed() && backdrop.PressedInside()
		if backdrop.OverlayShortcut(0, n.KeyEscape) {
			dismissDialog(ctx, open, o.DialogOptions, DialogEscape)
		}
		backdrop.Children(func() {
			t.SheetOverlay(ctx, state.progress)
			panel := n.Column(ctx).Absolute().ZIndex(1).Gap(16).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).Role(n.RoleDialog).Label(o.Title).Description(o.Description).Opacity(state.progress)
			distance := float32(40) * (1 - state.progress)
			switch o.Side {
			case SheetTop:
				panel.Left(0).Right(0).Top(0).BorderWidth(0, 0, 1, 0)
				if !ctx.Preferences().ReduceMotion {
					panel.Translate(0, -distance)
				}
			case SheetBottom:
				panel.Left(0).Right(0).Bottom(0).BorderWidth(1, 0, 0, 0)
				if !ctx.Preferences().ReduceMotion {
					panel.Translate(0, distance)
				}
			default:
				maximum := width * .75
				if width >= 640 {
					maximum = min(maximum, 384)
				}
				if o.Width > 0 {
					maximum = o.Width
				}
				panel.Top(0).Bottom(0).Width(maximum)
				if o.Side == SheetLeft {
					panel.Left(0).BorderWidth(0, 1, 0, 0)
					if !ctx.Preferences().ReduceMotion {
						panel.Translate(-distance, 0)
					}
				} else {
					panel.Right(0).BorderWidth(0, 0, 0, 1)
					if !ctx.Preferences().ReduceMotion {
						panel.Translate(distance, 0)
					}
				}
			}
			panel.BorderColor(t.Tokens.Color("edge"))
			t.observeTransientInput(panel)
			t.Tokens.Elevate(panel, "overlay")
			_ = panel.Clicked()
			panel.Children(func() {
				content(panel)
				if !o.HideCloseButton {
					label := o.CloseLabel
					if label == "" {
						label = "Close"
					}
					if t.Button(ctx, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", true)).Size(16, 16) }}).Absolute().Top(12).Right(12).Clicked() {
						dismissDialog(ctx, open, o.DialogOptions, DialogCloseButton)
					}
				}
			})
			if outside {
				dismissDialog(ctx, open, o.DialogOptions, DialogOutside)
			}
		})
	})
}
func (t *Theme) SheetTrigger(ctx *n.Context, open *bool, o ButtonOptions) n.Element {
	return t.DialogTrigger(ctx, open, o)
}
func (t *Theme) SheetClose(ctx *n.Context, open *bool, o SheetOptions, button ButtonOptions) n.Element {
	return t.DialogClose(ctx, open, o.DialogOptions, button)
}
func (t *Theme) SheetPortal(ctx *n.Context, content func()) { t.DialogPortal(ctx, content) }
func (t *Theme) SheetOverlay(ctx *n.Context, opacity float32) n.Element {
	return t.DialogOverlay(ctx, opacity)
}
func (t *Theme) SheetHeader(ctx *n.Context) n.Element { return n.Column(ctx).Padding(16).Gap(2) }
func (t *Theme) SheetFooter(ctx *n.Context) n.Element {
	return n.Column(ctx).Padding(16).Gap(8).Grow(1).Justify(n.End)
}
func (t *Theme) SheetTitle(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FontSize(t.TitleFontSize()).FixedLineHeight(t.UIFontSize + 10).FontWeight(500).TextColor(t.Tokens.Color("foreground")).Role(n.RoleHeading).Level(2)
}
func (t *Theme) SheetDescription(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
}
