package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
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
	// Width overrides the default side sheet width. Zero uses the standard layout.
	Width float32
}

// SheetContent owns its modal state and uses a 40-DIP entrance offset.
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
func (t *Theme) SheetOverlay(ctx *n.Context, opacity float32) n.Element {
	return t.DialogOverlay(ctx, opacity)
}
