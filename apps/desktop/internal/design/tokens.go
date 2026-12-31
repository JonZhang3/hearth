// Package design resolves Hearth's original semantic tokens for native drawing.
package design

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo/ui"
	"maps"
	"strconv"
	"strings"
	"time"
)

//go:embed tokens.json
var tokenData []byte

// Tokens is an immutable palette. Construct a new instance when preferences change.
// Overrides are CSS custom-property values from the original theme catalog.
type Tokens struct {
	Dark      bool
	values    map[string]string
	colors    map[string]ui.Color
	shadows   map[string][]Shadow
	easings   map[string]ui.Easing
	durations map[string]time.Duration
}

// New resolves the same base, appearance and palette order as the desktop CSS.
func New(dark bool, overrides map[string]string) *Tokens {
	var source struct{ Base, Dark, Aliases map[string]string }
	if err := json.Unmarshal(tokenData, &source); err != nil {
		panic(err)
	}
	values := source.Base
	maps.Copy(values, source.Aliases)
	if dark {
		maps.Copy(values, source.Dark)
	}
	for name, value := range overrides {
		values[strings.TrimPrefix(name, "--")] = value
	}
	t := &Tokens{Dark: dark, values: values, colors: map[string]ui.Color{}, shadows: map[string][]Shadow{},
		easings: map[string]ui.Easing{}, durations: map[string]time.Duration{}}
	// Resolve once, outside frame construction; unknown syntax must fail visibly.
	for name := range values {
		if strings.HasPrefix(name, "color-") {
			t.colors[name[6:]] = parseColor(t.resolve(values[name], 0))
		}
		if strings.HasPrefix(name, "shadow-") {
			t.shadows[name[7:]] = parseShadows(t.resolve(values[name], 0))
		}
		if strings.HasPrefix(name, "easing-") || strings.HasPrefix(name, "ease-") {
			t.easings[name] = parseEasing(t.resolve(values[name], 0))
		}
		if strings.HasPrefix(name, "motion-") {
			t.durations[name] = parseDuration(t.resolve(values[name], 0))
		}
	}
	return t
}

// Color returns a semantic Tailwind color, without the color- prefix.
func (t *Tokens) Color(name string) ui.Color {
	if c, ok := t.colors[name]; ok {
		return c
	}
	return parseColor(t.Value(name))
}

// Value resolves a custom property, including nested var() fallbacks.
func (t *Tokens) Value(name string) string {
	v, ok := t.values[strings.TrimPrefix(name, "--")]
	if !ok {
		panic("unknown Hearth token: " + name)
	}
	return t.resolve(v, 0)
}

func (t *Tokens) resolve(value string, depth int) string {
	if depth > 64 {
		panic("cyclic Hearth token: " + value)
	}
	for {
		start := strings.Index(value, "var(")
		if start < 0 {
			return strings.TrimSpace(value)
		}
		end, nesting := start+4, 1
		for ; end < len(value) && nesting > 0; end++ {
			if value[end] == '(' {
				nesting++
			}
			if value[end] == ')' {
				nesting--
			}
		}
		if nesting != 0 {
			panic("unclosed token: " + value)
		}
		args := split(value[start+4:end-1], ',')
		replacement, ok := t.values[strings.TrimPrefix(args[0], "--")]
		if !ok {
			if len(args) != 2 {
				panic("unknown Hearth token: " + args[0])
			}
			replacement = args[1]
		}
		value = value[:start] + t.resolve(replacement, depth+1) + value[end:]
	}
}

// Duration returns a motion token in native time units.
func (t *Tokens) Duration(name string) time.Duration {
	if d, ok := t.durations[strings.TrimPrefix(name, "--")]; ok {
		return d
	}
	return parseDuration(t.Value(name))
}

func parseDuration(value string) time.Duration {
	v, err := time.ParseDuration(value)
	if err != nil {
		panic(err)
	}
	return v
}

// Easing preserves cubic curves and the original sampled CSS spring, including overshoot.
func (t *Tokens) Easing(name string) ui.Easing {
	if e, ok := t.easings[strings.TrimPrefix(name, "--")]; ok {
		return e
	}
	return parseEasing(t.Value(name))
}

func parseEasing(v string) ui.Easing {
	if strings.HasPrefix(v, "cubic-bezier(") {
		a := split(inner(v), ',')
		if len(a) != 4 {
			panic(v)
		}
		return ui.CubicBezier(number(a[0]), number(a[1]), number(a[2]), number(a[3]))
	}
	if strings.HasPrefix(v, "linear(") {
		a := split(inner(v), ',')
		samples := make([]float32, len(a))
		for i := range a {
			samples[i] = number(a[i])
		}
		return func(progress float32) float32 {
			x := max(0, min(1, progress)) * float32(len(samples)-1)
			i := min(int(x), len(samples)-2)
			return samples[i] + (samples[i+1]-samples[i])*(x-float32(i))
		}
	}
	panic("unsupported Hearth easing: " + v)
}

// Animation resolves theme timing tokens. MyGo handles OS reduced-motion preferences.
func (t *Tokens) Animation(duration, easing string) ui.Animation {
	return ui.Animation{Duration: t.Duration(duration), Ease: t.Easing(easing)}
}

// Shadow preserves every inset and outer layer of an original CSS elevation.
type Shadow struct {
	X, Y, Blur, Spread float32
	Color              ui.Color
	Inset              bool
}

// Elevate applies all layers, instead of substituting the platform widget shadow.
// "whisper" may draw a hairline that stands in for a border; a surface with its
// own border takes "raised" instead, so that its edge is not drawn twice.
func (t *Tokens) Elevate(e ui.Element, name string) {
	e.NoShadow()
	layers, ok := t.shadows[name]
	if !ok {
		panic("unknown Hearth elevation: " + name)
	}
	// CSS lists the topmost shadow first; MyGo paints in call order.
	for i := len(layers) - 1; i >= 0; i-- {
		s := layers[i]
		if s.Inset {
			e.InsetShadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
		} else {
			e.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
		}
	}
}

// PaintElevation is Elevate for a surface drawn with a Painter, which has no
// inset shadows: it takes only elevations made of outer layers.
func (t *Tokens) PaintElevation(p *ui.Painter, r ui.Rect, radius float32, name string) {
	layers, ok := t.shadows[name]
	if !ok {
		panic("unknown Hearth elevation: " + name)
	}
	for i := len(layers) - 1; i >= 0; i-- {
		s := layers[i]
		if s.Inset {
			panic("inset Hearth elevation cannot be painted: " + name)
		}
		p.Shadow(r, radius, s.X, s.Y, s.Blur, s.Spread, s.Color)
	}
}

func parseShadows(value string) []Shadow {
	var result []Shadow
	for _, layer := range split(value, ',') {
		parts := split(layer, ' ')
		s := Shadow{}
		if parts[0] == "inset" {
			s.Inset = true
			parts = parts[1:]
		}
		if len(parts) < 4 || len(parts) > 5 {
			panic("unsupported shadow: " + layer)
		}
		s.X, s.Y, s.Blur = length(parts[0]), length(parts[1]), length(parts[2])
		if len(parts) == 5 {
			s.Spread = length(parts[3])
		}
		s.Color = parseColor(parts[len(parts)-1])
		result = append(result, s)
	}
	return result
}

func parseColor(value string) ui.Color {
	value = strings.TrimSpace(value)
	switch value {
	case "transparent":
		return ui.Transparent
	case "white":
		return ui.RGB(255, 255, 255)
	case "black":
		return ui.RGB(0, 0, 0)
	}
	if strings.HasPrefix(value, "#") {
		return ui.Hex(value)
	}
	if strings.HasPrefix(value, "color-mix(") {
		args := split(inner(value), ',')
		if len(args) != 3 {
			panic(value)
		}
		a, aw := weightedColor(args[1])
		b, bw := weightedColor(args[2])
		if aw < 0 && bw < 0 {
			aw, bw = .5, .5
		} else if aw < 0 {
			aw = 1 - bw
		} else if bw < 0 {
			bw = 1 - aw
		}
		sum := aw + bw
		if sum <= 0 {
			panic(value)
		}
		alpha := min(sum, 1)
		if args[0] == "in oklab" {
			return a.MixOklab(b, bw/sum).Alpha(alpha)
		}
		if args[0] != "in srgb" {
			panic("unsupported color space: " + value)
		}
		// CSS interpolation is premultiplied; ui.Color.Mix is straight-alpha.
		x, y := aw*float32(a.A)/255, bw*float32(b.A)/255
		if x+y == 0 {
			return ui.Transparent
		}
		channel := func(p, q uint8) uint8 { return uint8((float32(p)*x+float32(q)*y)/(x+y) + .5) }
		return ui.RGBA(channel(a.R, b.R), channel(a.G, b.G), channel(a.B, b.B), (x+y)/sum*alpha)
	}
	if strings.HasPrefix(value, "oklch(") || strings.HasPrefix(value, "rgb(") {
		args := split(inner(value), '/')
		fields := strings.Fields(args[0])
		if len(fields) != 3 {
			panic(value)
		}
		var c ui.Color
		if strings.HasPrefix(value, "oklch(") {
			c = ui.Oklch(number(fields[0]), number(fields[1]), number(fields[2]))
		} else {
			c = ui.RGB(uint8(number(fields[0])), uint8(number(fields[1])), uint8(number(fields[2])))
		}
		if len(args) == 2 {
			c = c.Alpha(number(args[1]))
		}
		return c
	}
	panic("unsupported Hearth color: " + value)
}

func weightedColor(value string) (ui.Color, float32) {
	parts := split(value, ' ')
	if len(parts) == 2 && strings.HasSuffix(parts[1], "%") {
		return parseColor(parts[0]), number(parts[1])
	}
	return parseColor(value), -1
}
func inner(value string) string { return value[strings.IndexByte(value, '(')+1 : len(value)-1] }
func number(value string) float32 {
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "%"), 32)
	if err != nil {
		panic(fmt.Errorf("invalid token number %q: %w", value, err))
	}
	if strings.HasSuffix(value, "%") {
		v /= 100
	}
	return float32(v)
}
func length(value string) float32 { return number(strings.TrimSuffix(value, "px")) }

// split respects nested functions, so color-mix commas are not shadow separators.
func split(value string, delimiter byte) []string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i < len(value); i++ {
		if value[i] == '(' {
			depth++
		}
		if value[i] == ')' {
			depth--
		}
		if value[i] == delimiter && depth == 0 {
			if p := strings.TrimSpace(value[start:i]); p != "" {
				parts = append(parts, p)
			}
			start = i + 1
		}
	}
	if p := strings.TrimSpace(value[start:]); p != "" {
		parts = append(parts, p)
	}
	return parts
}
