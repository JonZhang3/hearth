package ui

import (
	"math"
	"strconv"
	"time"

	n "github.com/egoist/mygo/ui"
)

// NumberFieldOptions adds the HTML number input's bounded step semantics to the
// shared Input appearance. Text remains owned by the caller, including drafts.
type NumberFieldOptions struct {
	FieldOptions
	Min, Max, Step float64
	Compact        bool // Use reduced padding and height in toolbars.
}
type numberPress struct {
	down bool
	next time.Time
}

var numberUp = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="8" viewBox="0 0 16 8"><path d="M4 6L8 2L12 6Z" fill="currentColor"/></svg>`))
var numberDown = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="8" viewBox="0 0 16 8"><path d="M4 2L8 6L12 2Z" fill="currentColor"/></svg>`))

// NumberInput keeps the retained text/IME owner while adding numeric keyboard,
// pointer-repeat and accessibility stepping. It returns the actual input so
// callers retain their existing blur, submit and typography handling.
func (t *Theme) NumberInput(c *n.Context, text *string, o NumberFieldOptions) n.Element {
	if o.Step <= 0 {
		o.Step = 1
	}
	height, startPad, endPad := float32(32), float32(12), float32(28)
	spinnerRight, spinnerTop := float32(12), float32(8)
	if o.Compact {
		height, startPad, endPad = 28, 5, 21
		spinnerRight, spinnerTop = 3, 6
	}
	var input n.Element
	root := n.Box(c).FillWidth().MinWidth(0).Height(height)
	root.Children(func() {
		input = t.Input(c, text, o.FieldOptions).Padding(4, endPad, 4, startPad).Role(n.RoleStepper)
		value, err := strconv.ParseFloat(*text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			value = o.Min
		}
		input.Range(o.Min, o.Max, math.Max(o.Min, math.Min(o.Max, value))).Step(o.Step)
		stepNumber := func(direction float64) {
			if o.Disabled || o.ReadOnly {
				return
			}
			current, err := strconv.ParseFloat(*text, 64)
			if err != nil || math.IsNaN(current) || math.IsInf(current, 0) {
				current = 0
			}
			scaled := (current - o.Min) / o.Step
			position := math.Floor(scaled+1e-9) + 1
			if direction < 0 {
				position = math.Ceil(scaled-1e-9) - 1
			}
			next := math.Max(o.Min, math.Min(o.Max, o.Min+position*o.Step))
			*text = strconv.FormatFloat(next, 'f', -1, 64)
		}
		step := func(direction float64) { stepNumber(direction); input.Focus(); c.Invalidate() }
		focused := input.Focused()
		input.HandleInput(func(event n.InputEvent) bool {
			if event.Kind != n.InputScroll || !focused || o.Disabled || o.ReadOnly || event.Mods&n.Ctrl != 0 {
				return false
			}
			if event.DY > 0 {
				stepNumber(-1)
			} else if event.DY < 0 {
				stepNumber(1)
			}
			return true
		})
		if input.Shortcut(0, n.KeyUp) {
			step(1)
		}
		if input.Shortcut(0, n.KeyDown) {
			step(-1)
		}
		// Chromium exposes its compact inner spin button on hover or keyboard focus;
		// it is part of the input, not an extra pair of tab stops.
		visible := root.Hovered() || input.Focused()
		spinner := n.Column(c).Absolute().Right(spinnerRight).Top(spinnerTop).Size(16, 16).Background(t.Tokens.Color("state-hover"))
		if !visible || o.Disabled || o.ReadOnly {
			spinner.Invisible()
		}
		spinner.Children(func() {
			for _, part := range []struct {
				direction float64
				glyph     *n.SVG
			}{{1, numberUp}, {-1, numberDown}} {
				button := t.ButtonBase(c, o.Disabled || o.ReadOnly).Size(16, 8).Padding(0).Radius(0).Border(0, n.Transparent).Background(n.Transparent).TabStop(false).AccessHidden(true)
				press := n.Local(button, "number-press", func() numberPress { return numberPress{} })
				if button.Hovered() {
					button.Background(t.Tokens.Color("state-active"))
				}
				button.Children(func() { n.Icon(c, part.glyph).Size(16, 8).TextColor(t.Tokens.Color("foreground")) })
				held := button.Pressed() && button.PressedInside()
				wasDown := press.down
				if held {
					if !press.down {
						press.down = true
						press.next = c.Now().Add(500 * time.Millisecond)
						step(part.direction)
					} else if !c.Now().Before(press.next) {
						press.next = c.Now().Add(50 * time.Millisecond)
						step(part.direction)
					}
					c.After(max(time.Millisecond, press.next.Sub(c.Now())))
				} else {
					press.down = false
				}
				if button.Clicked() && !wasDown && !held {
					step(part.direction)
				}
			}
		})
	})
	return input
}
