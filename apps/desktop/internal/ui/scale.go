package ui

// Shared corner radii in DIPs. Reuse these tokens across related surfaces.
const (
	RadiusXS  float32 = 4  // rounded: checkbox marks, small icons, inline chips
	RadiusSM  float32 = 6  // rounded-sm: compact controls
	RadiusMD  float32 = 8  // rounded-md: small buttons, list rows in dense menus
	RadiusLG  float32 = 10 // rounded-lg: default buttons, rows, inputs
	RadiusXL  float32 = 14 // rounded-xl / card: cards, popovers, menus
	Radius2XL float32 = 18 // rounded-2xl / panel: panels, composer, message bubbles, large cards
	Radius3XL float32 = 22 // rounded-3xl: message editor and question panels
)

// PopupTriggerGap is the distance in DIPs between a trigger and its popup.
const PopupTriggerGap float32 = 4

// Font size steps scale with the UI size preference.

// CaptionFontSize is secondary metadata: counts, timestamps, hints.
func (t *Theme) CaptionFontSize() float32 { return t.UIFontSize - 2 }

// SmallFontSize is compact control text one step below body.
func (t *Theme) SmallFontSize() float32 { return t.UIFontSize - 1 }

// TitleFontSize is a section or dialog title.
func (t *Theme) TitleFontSize() float32 { return t.UIFontSize + 2 }
