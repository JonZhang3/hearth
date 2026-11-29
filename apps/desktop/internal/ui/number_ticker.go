package ui

import (
	"math"
	"strconv"
	"strings"
	"time"

	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

// NumberTickerOptions preserves formatting independently of decorative digits.
// Immediate disables the default first reveal on 60% viewport intersection.
type NumberTickerOptions struct {
	Pad               int
	Duration, Stagger time.Duration
	Immediate, Blur   bool
	Prefix, Suffix    string
	Locale            string
	Format            func(float64) string
}

type numberTickerState struct {
	armed, entered bool
	started        time.Time
}

// NumberTicker keys digits by place value so changing 99 to 100 retains the
// two existing rolls. Assistive technology sees one complete formatted number.
func (t *Theme) NumberTicker(ctx *n.Context, value float64, o NumberTickerOptions) n.Element {
	duration, stagger := o.Duration, o.Stagger
	if duration == 0 {
		duration = 900 * time.Millisecond
	}
	if stagger == 0 {
		stagger = 40 * time.Millisecond
	}
	rounded := math.Floor(value + .5)
	text := strconv.FormatFloat(rounded, 'f', -1, 64)
	if o.Format != nil {
		text = o.Format(rounded)
	} else if o.Locale != "" {
		text = intl.FormatNumber(o.Locale, rounded, intl.NumberOptions{})
	}
	if padding := o.Pad - len([]rune(text)); padding > 0 {
		text = strings.Repeat("0", padding) + text
	}
	root := n.Row(ctx).AlignItems(n.Center).FontSize(t.UIFontSize).FontFeatures("tnum").Role(n.RoleText).Label(o.Prefix + text + o.Suffix)
	state := n.Local(root, "ticker", func() numberTickerState { return numberTickerState{} })
	if !state.armed && (o.Immediate || root.InViewAmount(.6)) {
		state.armed, state.started = true, ctx.Now()
	}
	glyphs := []rune(text)
	if state.armed && ctx.Now().Sub(state.started) >= duration+time.Duration(len(glyphs))*stagger {
		state.entered = true
	}
	if state.armed && !state.entered {
		ctx.AnimationFrame()
	}
	root.Children(func() {
		if o.Prefix != "" {
			n.Text(ctx, o.Prefix).AccessHidden(true)
		}
		for i, glyph := range glyphs {
			if glyph < '0' || glyph > '9' {
				n.Text(ctx, string(glyph)).AccessHidden(true)
				continue
			}
			cell := n.Box(ctx.Key(len(glyphs) - 1 - i)).Height(t.UIFontSize * 1.1).Clip().AccessHidden(true)
			width, _ := ctx.MeasureText(10000, n.Span{Text: "0", Size: t.UIFontSize, Font: t.UIFont, Features: "tnum"})
			cell.Width(width)
			digit := float32(0)
			if state.armed {
				digit = float32(glyph - '0')
			}
			delay := time.Duration(0)
			if !state.entered {
				delay = time.Duration(i) * stagger
			}
			animation := n.Animation{Duration: duration, Delay: delay, Ease: n.CubicBezier(.16, 1, .3, 1)}
			// Every digit begins at zero, including a new leading place value.
			initial := n.Local(cell, "initial", func() bool { return false })
			if !*initial {
				cell.Jump("digit", 0)
				*initial = true
			}
			y := cell.AnimateTo("digit", digit, animation)
			cell.Children(func() {
				column := n.Column(ctx).Absolute().Left(0).Right(0).Top(0).Translate(0, -y*t.UIFontSize*1.1)
				if o.Blur && !ctx.Preferences().ReduceMotion {
					last := n.Local(cell, "blur-digit", func() float32 { return -1 })
					if *last != digit {
						*last = digit
						column.Jump("blur", 10)
					}
					column.Blur(column.AnimateTo("blur", 0, n.Animation{Duration: min(duration*3/4, 320*time.Millisecond), Delay: delay, Ease: n.CubicBezier(.16, 1, .3, 1)}))
				}
				column.Children(func() {
					for number := range 10 {
						n.Text(ctx, strconv.Itoa(number)).Height(t.UIFontSize * 1.1).LineHeight(1).TextAlign(n.Center)
					}
				})
			})
		}
		if o.Suffix != "" {
			n.Text(ctx, o.Suffix).AccessHidden(true)
		}
	})
	return root
}
