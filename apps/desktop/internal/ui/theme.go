// Package ui contains native counterparts of packages/ui components.
package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	native "github.com/egoist/mygo/ui"
	"maps"
)

// Theme supplies product tokens, independent UI/code typography and motion.
// Callers retain the instance until appearance or typography preferences change.
type Theme struct {
	// PointerCursor is an explicit product preference; nil retains the default.
	PointerCursor *bool
	// InputObserver sees window and portal input without taking its ownership.
	InputObserver            func(native.InputEvent)
	Tokens                   *design.Tokens
	Appearance               design.Palette
	AppearanceSeries         string
	SyntaxTheme              string
	UIFontSize, CodeFontSize float32
	UIFont, CodeFont         string
	TerminalFont             string
	UIMonospaceFont          string
	native                   native.Theme
	transient                *transientOverlayState
	modalPresent             bool
}

// ActionCursor selects the hover cursor for ordinary clickable product controls.
func (t *Theme) ActionCursor(disabled bool) native.Cursor {
	if !disabled && (t.PointerCursor == nil || *t.PointerCursor) {
		return native.CursorPointer
	}
	return native.CursorDefault
}

// DragCursor shows an open hand over an element the pointer can drag, and a
// closed one from the press until the release, wherever the pointer goes.
func DragCursor(e native.Element) native.Element {
	if e.IsDisabled() {
		return e.Cursor(native.CursorDefault)
	}
	if button, pressed := e.PressedButton(); pressed && button == 0 || e.Dragging() {
		return e.Cursor(native.CursorGrabbing)
	}
	return e.Cursor(native.CursorGrab)
}

// ButtonBase gives custom buttons the same cursor policy as themed buttons.
func (t *Theme) ButtonBase(c *native.Context, disabled bool) native.Element {
	return native.ButtonBase(c).Disabled(disabled).Cursor(t.ActionCursor(disabled))
}

// NewTheme uses the original default typography; sizes are DIPs, not physical pixels.
func NewTheme(dark bool, overrides map[string]string) *Theme {
	mode := design.Light
	if dark {
		mode = design.Dark
	}
	resolved := design.ResolveAppearance(design.DefaultAppearance(), mode)
	applied := resolved.AppliedTokens
	maps.Copy(applied, overrides)
	theme := &Theme{Tokens: design.New(dark, applied), SyntaxTheme: resolved.Colors.Syntax, Appearance: resolved.Colors, AppearanceSeries: "hearth"}
	theme.SetTypography(design.DefaultTypography())
	return theme
}

// NewThemeForAppearance rebuilds tokens from defaults so switching families cannot
// retain colors from the previous family or from a removed customization.
func NewThemeForAppearance(dark bool, preferences design.AppearancePreferences) *Theme {
	mode := design.Light
	if dark {
		mode = design.Dark
	}
	resolved := design.ResolveAppearance(preferences, mode)
	theme := &Theme{Tokens: design.New(dark, resolved.AppliedTokens), SyntaxTheme: resolved.Colors.Syntax, Appearance: resolved.Colors, AppearanceSeries: preferences.Series}
	theme.SetTypography(design.DefaultTypography())
	return theme
}

// SetTypography updates only rendering preferences. Input/editor owners and
// their undo, selection and session state stay mounted across the change.
func (t *Theme) SetTypography(preferences design.Typography) {
	t.UIFontSize = float32(design.ClampFontSize(float64(preferences.UISize), design.MinUIFontSize, design.MaxUIFontSize))
	t.CodeFontSize = float32(design.ClampFontSize(float64(preferences.CodeSize), design.MinCodeFontSize, design.MaxCodeFontSize))
	t.UIFont = design.FontFamilyStack(preferences.UIFamilies, design.DefaultUIFontFamily)
	t.UIMonospaceFont = design.FontFamilyStack(preferences.UIFamilies, design.DefaultCodeFontFamily)
	t.CodeFont = design.FontFamilyStack(preferences.CodeFamilies, design.DefaultCodeFontFamily)
	t.TerminalFont = design.FontFamilyStack(preferences.CodeFamilies, design.DefaultTerminalFontFamily)
}

// Apply sets text-input, selection and focus semantics without using default widget chrome.
func (t *Theme) Apply(c *native.Context) {
	p := t.Tokens
	t.native = native.Theme{
		Dark: p.Dark, Background: p.Color("canvas"), Surface: p.Color("raised"),
		SurfaceHover: p.Color("raised-hover"), SurfacePressed: p.Color("sunken"),
		Border: p.Color("edge"), Text: p.Color("foreground"), TextMuted: p.Color("muted-foreground"),
		Accent: p.Color("primary"), AccentHover: p.Color("primary-emphasis"), AccentPressed: p.Color("primary-press"),
		AccentText: p.Color("primary-foreground"), InactiveAccent: p.Color("primary"),
		Danger: p.Color("destructive"), Warning: p.Color("warning"), Success: p.Color("success"),
		Selection: p.Color("selection"), Focus: p.Color("ring").Alpha(.7), FocusRingWidth: 1.5, FocusRingOffset: 2,
		Scrollbar: p.Color("scrollbar-thumb"), ScrollbarWidth: 6, Radius: RadiusLG, Spacing: 4,
		FontSize: t.UIFontSize, Font: t.UIFont, AntialiasedText: true,
		TooltipDelay: -1,
	}
	c.SetTheme(&t.native)
}

func (t *Theme) color(e native.Element, key string, target native.Color, active bool) native.Color {
	duration := "motion-base"
	if active {
		duration = "motion-fast"
	}
	return e.AnimateColor(key, target, t.Tokens.Animation(duration, "easing-standard"))
}

func (t *Theme) focus(e native.Element, invalid bool) {
	color := t.Tokens.Color("ring").Alpha(.7)
	if invalid {
		color = t.Tokens.Color("destructive").Alpha(.35)
	}
	e.FocusRingColor(color).FocusRingOffset(2).FocusRing(e.FocusVisible())
}

// outerBorder adds an outline without taking space from the element's content.
func outerBorder(e native.Element, radius, width float32, color native.Color) native.Element {
	return e.DrawOver(func(p *native.Painter, box native.Rect) {
		edge := native.Rect{X: box.X - width, Y: box.Y - width, W: box.W + 2*width, H: box.H + 2*width}
		p.Stroke(edge, color, radius+width, width)
	})
}
