package ui

// Corner radii in DIPs, named after the original Tailwind scale so native
// surfaces keep the same steps as packages/ui. The base --radius is 0.625rem
// (10px); sm/md/xl/2xl/3xl are its 0.6/0.8/1.4/1.8/2.2 multiples. Use one of
// these instead of a literal so related surfaces cannot drift apart.
const (
	RadiusXS   float32 = 4   // rounded: checkbox marks, small icons, inline chips
	RadiusSM   float32 = 6   // rounded-sm: compact controls
	RadiusMD   float32 = 8   // rounded-md: small buttons, list rows in dense menus
	RadiusLG   float32 = 10  // rounded-lg: default buttons, rows, inputs
	RadiusXL   float32 = 14  // rounded-xl / card: cards, popovers, menus
	Radius2XL  float32 = 18  // rounded-2xl / panel: panels, message bubbles, large cards
	Radius3XL  float32 = 22  // rounded-3xl: composer and other hero surfaces
	RadiusFull float32 = 999 // rounded-full: pills, avatars, dots
)

// Font size steps relative to the UI size preference, matching the original
// text-xs/text-[13px]/text-base ratios at the default 14px.

// CaptionFontSize is secondary metadata: counts, timestamps, hints.
func (t *Theme) CaptionFontSize() float32 { return t.UIFontSize - 2 }

// SmallFontSize is compact control text one step below body.
func (t *Theme) SmallFontSize() float32 { return t.UIFontSize - 1 }

// TitleFontSize is a section or dialog title.
func (t *Theme) TitleFontSize() float32 { return t.UIFontSize + 2 }
