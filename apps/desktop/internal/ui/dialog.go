package ui

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// DialogDismissReason identifies the original close event so a caller can retain
// its busy/dirty policy without duplicating dismissal inside control callbacks.
type DialogDismissReason string

const (
	DialogEscape      DialogDismissReason = "escape"
	DialogOutside     DialogDismissReason = "outside"
	DialogCloseButton DialogDismissReason = "close-button"
)

// DialogState owns presence only; the caller remains the owner of the open value.
// Keep one state for each mounted dialog and continue calling DialogContent while
// closed so the exit can finish before modal ownership and focus are released.
type DialogState struct {
	present, target bool
	started         time.Time
	from, progress  float32
}

// DialogOptions corresponds to the shared content and caller-specific overrides.
type DialogOptions struct {
	Title, Description, CloseLabel string
	HideCloseButton                bool
	Scrollable                     bool
	AnimateHeight                  bool   // Animate intrinsic height changes in non-scrolling styled dialogs.
	HeightMotion                   string // Duration token of AnimateHeight. Empty is motion-base.
	FlushBody                      bool   // Place an independent scroll body against its fixed sections.
	Unpadded                       bool   // Let the content reach the panel's edges.
	// Width is the caller's maximum-width override. Zero keeps sm:max-w-sm.
	Width float32
	// AllowDismiss returns false to prevent this close event, as preventDefault does.
	AllowDismiss func(DialogDismissReason) bool
	footer       func() native.Element
}

const dialogInset, dialogGap = 16, 16

// ScrollEdgeFadeTop and ScrollEdgeFadeBottom are the maximum fade depths in DIPs.
const ScrollEdgeFadeTop, ScrollEdgeFadeBottom = 32, 40

func dismissDialog(c *native.Context, open *bool, o DialogOptions, reason DialogDismissReason) {
	if *open && (o.AllowDismiss == nil || o.AllowDismiss(reason)) {
		*open = false
		c.AnimationFrame()
	}
}

func (s *DialogState) update(c *native.Context, open, animated bool) bool {
	return s.updateDuration(c, open, animated, 100*time.Millisecond)
}
func (s *DialogState) updateDuration(c *native.Context, open, animated bool, duration time.Duration) bool {
	now := c.Now()
	if open && !s.present {
		s.present = true
		s.progress = 0
		s.from = 0
		s.target = true
		s.started = now
	}
	if !s.present {
		return false
	}
	if open != s.target {
		s.from = s.progress
		s.target = open
		s.started = now
	}
	target := float32(0)
	if open {
		target = 1
	}
	elapsed := now.Sub(s.started)
	if !animated || c.Preferences().ReduceMotion || elapsed >= duration {
		s.progress = target
		if !open {
			s.present = false
			return false
		}
	} else {
		fraction := float32(elapsed) / float32(duration)
		// tw-animate-css uses CSS ease when no --tw-ease is specified.
		eased := native.CubicBezier(.25, .1, .25, 1)(fraction)
		s.progress = s.from + (target-s.from)*float32(eased)
		c.AnimationFrame()
	}
	return true
}

var dialogBackdrop = func() *shader.Shader {
	s, err := shader.Compile(`package main
func Fragment(dst vec4, pos vec2) vec4 {
 b := backdropSample(pos)
 return vec4(b.rgb * 0.9, 0.1 + b.a * 0.9)
}`)
	if err != nil {
		panic(err)
	}
	return s
}()

// DialogContent draws the original modal surface, retaining its live subtree
// through the exit animation. Modal input isolation and focus restoration are
// supplied by MyGo's overlay scope, not by application business callbacks.
func (t *Theme) DialogContent(c *native.Context, s *DialogState, open *bool, o DialogOptions, content func(panel native.Element)) {
	t.dialogSurface(c, s, open, o, true, nil, content)
}

// DialogSurface supplies modal behavior without default chrome. Specialized
// dialogs provide their own overlay drawing and panel layout, as in the source.
func (t *Theme) DialogSurface(c *native.Context, s *DialogState, open *bool, o DialogOptions, overlay func(native.Element), content func(native.Element)) {
	t.dialogSurface(c, s, open, o, false, overlay, content)
}

// DialogPortal keeps overlays in their presenting native window.
func (t *Theme) DialogPortal(c *native.Context, children func()) { native.Overlay(c, children) }

// DialogOverlay draws the original blurred, ten-percent black backdrop. It does
// not own focus or dismissal; the enclosing modal surface owns those policies.
func (t *Theme) DialogOverlay(c *native.Context, opacity float32) native.Element {
	return native.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Opacity(opacity).AccessHidden(true).PassThrough().Draw(func(p *native.Painter, r native.Rect) {
		// Blurring the window on the CPU takes seconds a frame.
		if !p.Accelerated() {
			p.Fill(r, native.RGBA(0, 0, 0, .1), 0)
			return
		}
		dialogBackdrop.Draw(p, r, shader.Options{BackdropBlur: 4})
	})
}

func (t *Theme) dialogSurface(c *native.Context, s *DialogState, open *bool, o DialogOptions, styled bool, overlay func(native.Element), content func(native.Element)) {
	if !s.update(c, *open, styled) {
		return
	}
	w, h := c.Size()
	gap, inset := float32(dialogGap), float32(dialogInset)
	if o.FlushBody || o.Unpadded {
		gap = 0
	}
	if o.Unpadded {
		inset = 0
	}
	heightMotion := o.HeightMotion
	if heightMotion == "" {
		heightMotion = "motion-base"
	}
	width := w - 32
	if w >= 640 {
		maximum := o.Width
		if maximum <= 0 {
			maximum = 384
		}
		width = min(width, maximum)
	}
	t.DialogPortal(c, func() {
		back := t.Modal(native.Box(c).Key(s).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center())
		outside := back.Pressed() && back.PressedInside()
		escape := back.OverlayShortcut(0, native.KeyEscape)
		if escape {
			dismissDialog(c, open, o, DialogEscape)
		}
		back.Children(func() {
			if styled {
				t.DialogOverlay(c, s.progress)
			}
			if overlay != nil {
				overlay(back)
			}
			// Positioned backdrop children paint after ordinary flow children unless
			// the panel explicitly occupies the next stacking level.
			var panel native.Element
			var scrollPosition *native.ScrollState
			background := t.Tokens.Color("popover")
			if o.Scrollable {
				panel = native.Scroll(c).Column()
				if styled {
					panel.MaxHeight(max(0, h-2*dialogInset))
					scrollPosition = native.Local(panel, "dialog-scroll-position", func() native.ScrollState { return native.ScrollState{} })
					panel.TrackScroll(scrollPosition)
				}
			} else {
				panel = native.Column(c)
			}
			panel.ZIndex(1).Role(native.RoleDialog).Label(o.Title).Description(o.Description)
			t.observeTransientInput(panel)
			if styled {
				panel.Width(max(0, width)).MinWidth(0).Gap(gap).Padding(inset).Radius(RadiusXL).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).TextColor(t.Tokens.Color("popover-foreground")).Background(background)
				t.Tokens.Elevate(panel, "overlay")
				outerBorder(panel, RadiusXL, 1, t.Tokens.Color("edge-strong"))
				panel.Opacity(s.progress).Scale(.95+.05*s.progress, .95+.05*s.progress)
			}
			// Consume empty panel clicks so they cannot dismiss through the backdrop.
			_ = panel.Clicked()
			panel.Children(func() {
				if content != nil && styled && o.AnimateHeight && !o.Scrollable {
					// Only the viewport flexes with the panel. The body keeps its natural
					// height for measurement and the footer stays in flow below it.
					var bodyHeight float32
					native.Column(c.Key("dialog-viewport")).MinHeight(0).Grow(1).Shrink(1).Clip().Children(func() {
						body := native.Column(c.Key("dialog-body")).FillWidth().MinWidth(0).Shrink(0).Gap(dialogGap)
						body.Children(func() { content(panel) })
						bodyHeight = dialogMeasuredHeight(c, body)
					})
					frameHeight := 2 * inset
					if o.footer != nil {
						footer := o.footer().Shrink(0)
						// The footer's negative bottom margin spans the panel inset.
						frameHeight += gap + dialogMeasuredHeight(c, footer) - dialogInset
					}
					if bodyHeight > 0 {
						height := panel.AnimateTo("dialog-height", bodyHeight+frameHeight, t.Tokens.Animation(heightMotion, "easing-standard"))
						if !c.Preferences().ReduceMotion {
							panel.Height(max(height, frameHeight)).Clip()
						}
					}
				} else {
					if content != nil {
						content(panel)
					}
					if o.footer != nil {
						o.footer().Shrink(0)
					}
				}
				if scrollPosition != nil {
					// Keep the fades above scrolling content and below the fixed close button.
					native.Box(c.Key("dialog-scroll-edges")).Absolute().Top(0).Right(0).Bottom(0).Left(0).
						IgnoreInput(true).AccessHidden(true).Draw(func(p *native.Painter, r native.Rect) {
						paintDialogScrollEdges(p, r, scrollPosition, background)
					})
				}
				if styled && !o.HideCloseButton {
					label := o.CloseLabel
					if label == "" {
						label = "Close"
					}
					close := t.Button(c, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon-sm", Children: func() { native.Icon(c, icons.Get("Cancel01Icon", true)).Size(16, 16).AccessHidden(true) }}).Absolute().Top(8).Right(8)
					if close.Clicked() {
						dismissDialog(c, open, o, DialogCloseButton)
					}
				}
			})
			if outside {
				dismissDialog(c, open, o, DialogOutside)
			}
		})
	})
}

// DialogScrollBodyOptions matches custom panel surfaces and horizontal insets.
type DialogScrollBodyOptions struct {
	Unpadded   bool
	Background native.Color
}

// DialogScrollBody fills the width between the fixed sections of a FlushBody dialog.
// Its children provide horizontal insets. Vertical padding keeps the first and last
// controls clear of the fade bands at the scroll limits.
func (t *Theme) DialogScrollBody(c *native.Context, o DialogScrollBodyOptions) native.Element {
	const edgeBand = 16
	background := o.Background
	if background == native.Transparent {
		background = t.Tokens.Color("popover")
	}
	viewport := native.Scroll(c).MinHeight(0).AlignSelf(native.Stretch).Shrink(1).PaddingY(edgeBand).
		DrawOver(func(p *native.Painter, r native.Rect) {
			paintVerticalScrollFades(p, r, edgeBand, edgeBand, background)
		})
	if !o.Unpadded {
		viewport.MarginX(-dialogInset)
	}
	return viewport
}

// DialogScrollEdges gives a dialog viewport with a custom surface the standard overflow fades.
func DialogScrollEdges(viewport native.Element, background native.Color) native.Element {
	position := native.Local(viewport, "dialog-scroll-position", func() native.ScrollState { return native.ScrollState{} })
	return viewport.TrackScroll(position).DrawOver(func(p *native.Painter, r native.Rect) {
		paintDialogScrollEdges(p, r, position, background)
	})
}

// ScrollEndEdge fades only the lower edge of a viewport, for a list whose headings
// stay at its top.
func ScrollEndEdge(viewport native.Element, background native.Color) native.Element {
	position := native.Local(viewport, "scroll-end-position", func() native.ScrollState { return native.ScrollState{} })
	return viewport.TrackScroll(position).DrawOver(func(p *native.Painter, r native.Rect) {
		paintVerticalScrollFades(p, r, 0, min(ScrollEdgeFadeBottom, position.MaxY-position.Y), background)
	})
}

func paintDialogScrollEdges(p *native.Painter, r native.Rect, position *native.ScrollState, background native.Color) {
	paintVerticalScrollFades(p, r, min(ScrollEdgeFadeTop, position.Y), min(ScrollEdgeFadeBottom, position.MaxY-position.Y), background)
}

func paintVerticalScrollFades(p *native.Painter, r native.Rect, top, bottom float32, background native.Color) {
	clear := background.Alpha(0)
	if top = min(top, r.H/2); top > 0 {
		p.FillGradient(native.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, native.LinearGradient{Angle: 180, From: background, To: clear}, 0)
	}
	if bottom = min(bottom, r.H/2); bottom > 0 {
		p.FillGradient(native.Rect{X: r.X, Y: r.Y + r.H - bottom, W: r.W, H: bottom}, native.LinearGradient{Angle: 180, From: clear, To: background}, 0)
	}
}

func dialogMeasuredHeight(c *native.Context, element native.Element) float32 {
	height := element.LayoutBounds().H
	element.DrawOver(func(_ *native.Painter, r native.Rect) {
		if r.H != height {
			c.Invalidate()
		}
	})
	return height
}

// DialogTrigger retains the supplied Button variant and opens the caller's state.
func (t *Theme) DialogTrigger(c *native.Context, open *bool, o ButtonOptions) native.Element {
	e := t.Button(c, o).HasPopup(native.PopupDialog).Expanded(*open)
	if e.Clicked() {
		// Unlike a platform button, the source DialogTrigger is the explicit
		// focus-return target even when opened with the pointer.
		e.Focus()
		*open = true
		c.AnimationFrame()
	}
	return e
}

// DialogClose renders a caller-supplied close control with the same close policy.
func (t *Theme) DialogClose(c *native.Context, open *bool, dialog DialogOptions, button ButtonOptions) native.Element {
	e := t.Button(c, button)
	if e.Clicked() {
		dismissDialog(c, open, dialog, DialogCloseButton)
	}
	return e
}

// DialogHeader allows its column to shrink so long paths can wrap.
func (t *Theme) DialogHeader(c *native.Context) native.Element {
	return native.Column(c).MinWidth(0).Gap(8)
}

// DialogTitle retains heading semantics and the original text-base/leading-none.
func (t *Theme) DialogTitle(c *native.Context, text string) native.Element {
	return native.Text(c, text).MinWidth(0).FontSize(t.TitleFontSize()).FixedLineHeight(t.UIFontSize + 2).FontWeight(500).Role(native.RoleHeading).Level(2)
}

// DialogDescription is separate from the title and uses the muted text tier.
func (t *Theme) DialogDescription(c *native.Context, text string) native.Element {
	return native.Text(c, text).MinWidth(0).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
}

// DialogFooter preserves mobile reverse stacking and the desktop trailing row.
func (t *Theme) DialogFooter(c *native.Context) native.Element {
	return t.dialogFooter(c, false)
}

func (t *Theme) dialogFooter(c *native.Context, smallAlert bool) native.Element {
	w, _ := c.Size()
	e := native.Column(c)
	if smallAlert || w >= 640 {
		e.Row().Justify(native.End)
	} else {
		e.Reverse()
	}
	return e.Gap(8).Margin(0, -dialogInset, -dialogInset, -dialogInset).Padding(12, dialogInset).Radius(0, 0, RadiusXL, RadiusXL).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge"))
}
