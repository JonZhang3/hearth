package markdownrender

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// that Pele's CSS variables take, and the fonts of its labels.
type mermaidStyle struct {
	bg, fg, muted, line, surface, surfaceAlt, border, accent, danger ui.Color
	// sans is the labels' font, "" for the window's; mono and monoWeight
	// are those of their code.
	sans, mono string
	monoWeight int
}

// font is the font of a label's text in Pele's style, of its bits:
// bold, italic, code, and the smaller text of a subscript or superscript.
func (st mermaidStyle) font(size float32, style int) ui.Font {
	f := ui.Font{Family: st.sans, Size: size, Weight: 400}
	if style&pelebold != 0 {
		f.Weight = 700
	}
	f.Italic = style&peleItalic != 0
	if style&peleMono != 0 {
		f.Family, f.Weight = st.mono, st.monoWeight
	}
	if style&(peleSub|peleSup) != 0 {
		f.Size *= mermaidSmaller
	}
	return f
}

// The bits of a text's style that Pele measures it in.
const (
	pelebold   = 1
	peleItalic = 2
	peleMono   = 4
	peleSub    = 8
	peleSup    = 16
)

// mermaidSmaller is the size of a subscript or a superscript, of the
// text's.
const mermaidSmaller = 0.8

type mermaidLabel struct {
	text  string
	font  ui.Font
	x, y  float32
	angle float32
	color ui.Color
}

var svgViewBox = regexp.MustCompile(`\sviewBox="([^"]*)"`)

// mermaidRun is a run of a label's text in one style.
type mermaidRun struct {
	text  string
	size  float32
	style int
	color ui.Color
}

// mermaidText is a chunk of a label's text, the runs that follow each
// other from x, y, its baseline, placed as anchor says: "start",
// "middle" or "end". m places it in the diagram.
type mermaidText struct {
	m      affine
	x, y   float32
	anchor string
	runs   []mermaidRun
}

// shape shapes the runs of the chunk, and places them in the diagram.
func (t mermaidText) shape(st mermaidStyle) []mermaidLabel {
	type piece struct {
		text   string
		font   ui.Font
		x, top float32
		color  ui.Color
	}
	var pieces []piece
	pen := float32(0)
	for _, r := range t.runs {
		if r.text == "" {
			continue
		}
		f := st.font(r.size, r.style)
		l := ui.ShapeText(r.text, f, 0)
		w, h := l.Size()
		m := f.Metrics()
		// The baseline is where the line's room above the ascent ends,
		// that room half of what it has besides the ascent and descent.
		base := (h-m.Ascent-m.Descent)/2 + m.Ascent
		shift := float32(0)
		switch {
		case r.style&peleSub != 0:
			shift = r.size * 0.2
		case r.style&peleSup != 0:
			shift = -r.size * 0.35
		}
		pieces = append(pieces, piece{r.text, f, pen, shift - base, r.color})
		pen += w
	}
	left := t.x
	switch t.anchor {
	case "middle":
		left -= pen / 2
	case "end":
		left -= pen
	}
	angle := float32(math.Atan2(float64(t.m.b), float64(t.m.a)) * 180 / math.Pi)
	if math.Abs(float64(angle)) < 0.01 {
		angle = 0
	}
	labels := make([]mermaidLabel, 0, len(pieces))
	for _, p := range pieces {
		x, y := t.m.apply(left+p.x, t.y+p.top)
		labels = append(labels, mermaidLabel{text: p.text, font: p.font, x: x, y: y, angle: angle, color: p.color})
	}
	return labels
}

// affine is a 2D transform, as SVG's matrix(a b c d e f).
type affine struct{ a, b, c, d, e, f float32 }

var identity = affine{a: 1, d: 1}

// then is m followed by n.
func (m affine) then(n affine) affine {
	return affine{
		a: n.a*m.a + n.c*m.b, b: n.b*m.a + n.d*m.b,
		c: n.a*m.c + n.c*m.d, d: n.b*m.c + n.d*m.d,
		e: n.a*m.e + n.c*m.f + n.e, f: n.b*m.e + n.d*m.f + n.f,
	}
}

func (m affine) apply(x, y float32) (float32, float32) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

// parseTransform parses an SVG transform, a list of translate, scale,
// rotate, skewX, skewY and matrix, into the transform it makes.
func parseTransform(s string) affine {
	m := identity
	for {
		open := strings.IndexByte(s, '(')
		end := strings.IndexByte(s, ')')
		if open < 0 || end < open {
			return m
		}
		name := strings.TrimSpace(strings.Trim(s[:open], " ,\t\n"))
		var n []float32
		for _, f := range strings.FieldsFunc(s[open+1:end], func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
			if v, err := strconv.ParseFloat(f, 32); err == nil {
				n = append(n, float32(v))
			}
		}
		arg := func(i int, def float32) float32 {
			if i < len(n) {
				return n[i]
			}
			return def
		}
		var t affine
		switch name {
		case "translate":
			t = affine{a: 1, d: 1, e: arg(0, 0), f: arg(1, 0)}
		case "scale":
			t = affine{a: arg(0, 1), d: arg(1, arg(0, 1))}
		case "rotate":
			sin, cos := math.Sincos(float64(arg(0, 0)) * math.Pi / 180)
			cx, cy := arg(1, 0), arg(2, 0)
			t = affine{a: 1, d: 1, e: -cx, f: -cy}.
				then(affine{a: float32(cos), b: float32(sin), c: float32(-sin), d: float32(cos)}).
				then(affine{a: 1, d: 1, e: cx, f: cy})
		case "skewX":
			t = affine{a: 1, c: float32(math.Tan(float64(arg(0, 0)) * math.Pi / 180)), d: 1}
		case "skewY":
			t = affine{a: 1, b: float32(math.Tan(float64(arg(0, 0)) * math.Pi / 180)), d: 1}
		case "matrix":
			t = affine{arg(0, 1), arg(1, 0), arg(2, 0), arg(3, 1), arg(4, 0), arg(5, 0)}
		default:
			t = identity
		}
		// Each transform of the list applies within those before it.
		m = t.then(m)
		s = s[end+1:]
	}
}

// pelePalette is the value of Pele's CSS variables in a style, those it
// leaves out falling back to Pele's own.
func (st mermaidStyle) pelePalette() map[string]string {
	return map[string]string{
		"--pele-bg": hexColor(st.bg), "--pele-fg": hexColor(st.fg), "--pele-muted": hexColor(st.muted),
		"--pele-line": hexColor(st.line), "--pele-surface": hexColor(st.surface),
		"--pele-surface-alt": hexColor(st.surfaceAlt), "--pele-border": hexColor(st.border),
		"--pele-accent": hexColor(st.accent), "--pele-critical": hexColor(st.danger),
		"--pele-error": hexColor(st.danger),
	}
}

func hexColor(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// mermaidFrame is what an element of Pele's SVG passes on to those
// within it: where it is, and its fill and text's style.
type mermaidFrame struct {
	m                  affine
	fill               string
	size               float32
	bold, italic, mono bool
	anchor             string
	shift              int
	x, y, dy           string
	preserve           bool
	// under is the fill a node's or a subgraph's style gave its
	// shape, which its labels are drawn on, transparent for none;
	// ownFill says the text's style gave it its fill.
	under   ui.Color
	ownFill bool
}

// mermaidSVG makes what MyGo draws of the SVG Pele drew: its colors, which
// are CSS variables, those of st, and its text taken out of it, as the
// chunks of text that the window's text draws.
func mermaidSVG(svg string, st mermaidStyle) ([]byte, []mermaidText, error) {
	vars := st.pelePalette()
	resolve := func(v string) string { return cssResolve(v, vars) }
	var (
		out   bytes.Buffer
		texts []mermaidText
		stack = []mermaidFrame{{m: identity, size: 16, anchor: "start"}}
		// text is the chunk being read of the text element read, and penX
		// and penY where its next run goes.
		text       *mermaidText
		penX, penY float32
		inText     int
	)
	dec := xml.NewDecoder(strings.NewReader(svg))
	dec.Strict = false
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			top := stack[len(stack)-1]
			f := top
			f.x, f.y, f.dy = "", "", ""
			styleAttr := ""
			for _, at := range t.Attr {
				if at.Name.Local == "style" && at.Name.Space == "" {
					styleAttr = at.Value
				}
			}
			decls := cssDecls(styleAttr)
			if len(stack) == 1 {
				// The root's custom properties are Pele's short names of
				// its variables, as --_bg for --pele-bg.
				for _, d := range decls {
					if strings.HasPrefix(d[0], "--") {
						vars[d[0]] = d[1]
					}
				}
			}
			prop := func(name string) (string, bool) {
				for _, d := range decls {
					if d[0] == name {
						return resolve(d[1]), true
					}
				}
				for _, at := range t.Attr {
					if at.Name.Local == name && at.Name.Space == "" {
						return resolve(at.Value), true
					}
				}
				return "", false
			}
			if v, ok := prop("fill"); ok {
				f.fill = v
			}
			// A shape filled by its style, as style and classDef fill
			// it, is what the labels of its group are drawn on, and a
			// text filled by it has the color they gave it.
			for _, d := range decls {
				switch {
				case d[0] != "fill":
				case t.Name.Local == "text" || inText > 0:
					f.ownFill = true
				case len(stack) > 1:
					u := cssParseColor(resolve(d[1]), ui.Color{})
					if v, ok := prop("fill-opacity"); ok {
						if n, err := strconv.ParseFloat(v, 32); err == nil {
							u = u.Alpha(float32(n))
						}
					}
					stack[len(stack)-1].under = u
				}
			}
			// A size "smaller" is a subscript's or a superscript's, which
			// their style makes smaller.
			if v, ok := prop("font-size"); ok {
				if n, ok := cssLength(v); ok {
					f.size = n
				}
			}
			if v, ok := prop("font"); ok {
				for _, w := range strings.Fields(v) {
					if n, ok := cssLength(w); ok {
						f.size = n
					}
				}
			}
			if v, ok := prop("font-weight"); ok {
				// A variable Pele leaves unset, as its --_w, is its bold.
				f.bold = v == "" || cssBold(v)
			}
			if v, ok := prop("font-style"); ok {
				f.italic = v == "italic" || v == "oblique"
			}
			if v, ok := prop("font-family"); ok && inText > 0 {
				f.mono = strings.Contains(v, "mono") || v == st.mono
			}
			if v, ok := prop("text-anchor"); ok {
				f.anchor = v
			}
			if v, ok := prop("baseline-shift"); ok {
				switch v {
				case "sub":
					f.shift = peleSub
				case "super":
					f.shift = peleSup
				}
			}
			if v, ok := prop("transform"); ok {
				f.m = parseTransform(v).then(top.m)
			}
			for _, at := range t.Attr {
				switch at.Name.Local {
				case "x":
					f.x = at.Value
				case "y":
					f.y = at.Value
				case "dy":
					f.dy = at.Value
				case "space":
					f.preserve = at.Value == "preserve"
				}
			}
			stack = append(stack, f)
			if t.Name.Local == "text" || inText > 0 {
				if t.Name.Local == "text" {
					texts = append(texts, mermaidText{m: f.m, anchor: f.anchor})
					text = &texts[len(texts)-1]
					penX, penY = 0, 0
				}
				inText++
				x, xok := cssLength(f.x)
				y, yok := cssLength(f.y)
				dy, _ := cssLength(f.dy)
				if yok {
					penY = y
				}
				penY += dy
				if xok || yok && t.Name.Local != "text" {
					if !xok {
						x = penX
					}
					if len(text.runs) > 0 {
						texts = append(texts, mermaidText{m: text.m, anchor: f.anchor})
						text = &texts[len(texts)-1]
					}
					text.x, text.y, text.anchor = x, penY, f.anchor
					penX = x
				}
				if len(text.runs) == 0 {
					text.y = penY
				}
				continue
			}
			out.WriteByte('<')
			out.WriteString(xmlName(t.Name))
			var keep []string
			for _, d := range decls {
				switch {
				case strings.HasPrefix(d[0], "--"):
				case d[0] == "rx" || d[0] == "ry":
					// MyGo takes a rect's corners from its attributes.
					if n, ok := cssLength(resolve(d[1])); ok {
						fmt.Fprintf(&out, ` %s="%g"`, d[0], n)
					}
				default:
					keep = append(keep, d[0]+":"+resolve(d[1]))
				}
			}
			for _, at := range t.Attr {
				if at.Name.Local == "style" && at.Name.Space == "" {
					if len(keep) > 0 {
						fmt.Fprintf(&out, ` style="%s"`, xmlEscape(strings.Join(keep, ";")))
					}
					continue
				}
				fmt.Fprintf(&out, ` %s="%s"`, xmlName(at.Name), xmlEscape(resolve(at.Value)))
			}
			out.WriteByte('>')
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			if inText > 0 {
				inText--
				continue
			}
			out.WriteString("</" + xmlName(t.Name) + ">")
		case xml.CharData:
			if inText == 0 {
				xmlEscapeTo(&out, string(t))
				continue
			}
			f := stack[len(stack)-1]
			s := string(t)
			if !f.preserve {
				s = strings.Join(strings.Fields(s), " ")
			}
			if s == "" {
				continue
			}
			style := f.shift
			if f.bold {
				style |= pelebold
			}
			if f.italic {
				style |= peleItalic
			}
			if f.mono {
				style |= peleMono
			}
			text.runs = append(text.runs, mermaidRun{text: s, size: f.size, style: style, color: f.color(st)})
		}
	}
	return out.Bytes(), texts, nil
}

// labelContrast is the least contrast a label keeps with the fill a
// style gave its shape, below which it is drawn in another color.
const labelContrast = 3

// color is the color of a frame's text: its fill, or, when the style of
// its shape gave that a fill the fill of the diagram reads poorly on,
// whichever of the theme's text and background reads better on it.
func (f mermaidFrame) color(st mermaidStyle) ui.Color {
	c := cssParseColor(f.fill, st.fg)
	if f.ownFill || f.under.A == 0 {
		return c
	}
	u := f.under.Over(st.bg)
	if contrast(c.Over(st.bg), u) >= labelContrast {
		return c
	}
	if contrast(st.fg, u) >= contrast(st.bg, u) {
		return st.fg
	}
	return st.bg
}

func xmlName(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	xmlEscapeTo(&b, s)
	return b.String()
}

func xmlEscapeTo(b *bytes.Buffer, s string) { _ = xml.EscapeText(b, []byte(s)) }

// cssDecls splits a style attribute into its declarations, name and value.
func cssDecls(s string) [][2]string {
	var decls [][2]string
	for _, d := range strings.Split(s, ";") {
		name, value, ok := strings.Cut(d, ":")
		if name = strings.TrimSpace(name); ok && name != "" {
			decls = append(decls, [2]string{name, strings.TrimSpace(value)})
		}
	}
	return decls
}

// cssResolve replaces the var() of a CSS value with the values of vars,
// or their fallbacks, and mixes the colors of its color-mix().
func cssResolve(v string, vars map[string]string) string {
	return cssResolveDepth(v, vars, 0)
}

func cssResolveDepth(v string, vars map[string]string, depth int) string {
	if depth > 8 || !strings.Contains(v, "(") {
		return v
	}
	for _, fn := range []string{"var(", "color-mix("} {
		for {
			i := strings.Index(v, fn)
			if i < 0 {
				break
			}
			end := cssClose(v, i+len(fn))
			if end < 0 {
				return v
			}
			args := cssArgs(v[i+len(fn) : end])
			var with string
			if fn == "var(" {
				name := strings.TrimSpace(args[0])
				if val, ok := vars[name]; ok {
					with = cssResolveDepth(val, vars, depth+1)
				} else if len(args) > 1 {
					with = cssResolveDepth(strings.Join(args[1:], ","), vars, depth+1)
				}
			} else {
				with = cssMix(args, vars, depth)
			}
			v = v[:i] + strings.TrimSpace(with) + v[end+1:]
		}
	}
	return v
}

// cssClose returns where the parenthesis open before at closes, or -1.
func cssClose(s string, at int) int {
	depth := 1
	for i := at; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// cssArgs splits the arguments of a CSS function at its commas, not those
// of the functions within it.
func cssArgs(s string) []string {
	var args []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, s[from:i])
				from = i + 1
			}
		}
	}
	return append(args, s[from:])
}

// cssMix mixes the two colors of color-mix(in srgb, a p%, b q%).
func cssMix(args []string, vars map[string]string, depth int) string {
	if len(args) != 3 {
		return ""
	}
	color := func(s string) (ui.Color, float32, bool) {
		s = cssResolveDepth(strings.TrimSpace(s), vars, depth+1)
		pct := float32(-1)
		if i := strings.LastIndexByte(s, ' '); i > 0 && strings.HasSuffix(s, "%") {
			if n, err := strconv.ParseFloat(s[i+1:len(s)-1], 32); err == nil {
				pct, s = float32(n)/100, strings.TrimSpace(s[:i])
			}
		}
		c, ok := cssHex(s)
		return c, pct, ok
	}
	a, pa, okA := color(args[1])
	b, pb, okB := color(args[2])
	if !okA || !okB {
		return ""
	}
	switch {
	case pa < 0 && pb < 0:
		pa = 0.5
	case pa < 0:
		pa = 1 - pb
	}
	return hexColor(a.Mix(b, 1-pa))
}

// cssHex parses a color as #rgb, #rgba, #rrggbb or #rrggbbaa.
func cssHex(s string) (ui.Color, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "#") {
		return ui.Color{}, false
	}
	h := s[1:]
	if len(h) == 3 || len(h) == 4 {
		var b strings.Builder
		for _, ch := range h {
			b.WriteRune(ch)
			b.WriteRune(ch)
		}
		h = b.String()
	}
	if len(h) != 6 && len(h) != 8 {
		return ui.Color{}, false
	}
	n, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return ui.Color{}, false
	}
	if len(h) == 6 {
		n = n<<8 | 0xff
	}
	return ui.Color{R: uint8(n >> 24), G: uint8(n >> 16), B: uint8(n >> 8), A: uint8(n)}, true
}

// cssParseColor is the color of a fill, def when it is none it reads.
func cssParseColor(s string, def ui.Color) ui.Color {
	if c, ok := cssHex(s); ok {
		return c
	}
	if c, ok := cssNamed[strings.ToLower(strings.TrimSpace(s))]; ok {
		return c
	}
	if strings.HasPrefix(s, "rgb") {
		if open, end := strings.IndexByte(s, '('), strings.IndexByte(s, ')'); open > 0 && end > open {
			var n []float64
			for _, f := range strings.FieldsFunc(s[open+1:end], func(r rune) bool { return r == ',' || r == ' ' || r == '/' }) {
				v, err := strconv.ParseFloat(strings.TrimSuffix(f, "%"), 64)
				if err != nil {
					return def
				}
				n = append(n, v)
			}
			if len(n) >= 3 {
				alpha := float32(1)
				if len(n) > 3 {
					alpha = float32(n[3])
				}
				return ui.RGBA(uint8(n[0]), uint8(n[1]), uint8(n[2]), alpha)
			}
		}
	}
	return def
}

// cssNamed are the color names a diagram's style is likely to give.
var cssNamed = map[string]ui.Color{
	"black": ui.Hex("#000000"), "white": ui.Hex("#ffffff"), "red": ui.Hex("#ff0000"),
	"green": ui.Hex("#008000"), "blue": ui.Hex("#0000ff"), "yellow": ui.Hex("#ffff00"),
	"orange": ui.Hex("#ffa500"), "purple": ui.Hex("#800080"), "gray": ui.Hex("#808080"),
	"grey": ui.Hex("#808080"), "pink": ui.Hex("#ffc0cb"), "brown": ui.Hex("#a52a2a"),
}

// cssLength parses a length in pixels, as "12", "12px" or "12.5".
func cssLength(s string) (float32, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "px")
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 32)
	return float32(n), err == nil
}

// cssBold reports whether a font-weight is bold: bold, bolder, or 600
// and up.
func cssBold(v string) bool {
	switch v {
	case "bold", "bolder":
		return true
	}
	n, err := strconv.Atoi(v)
	return err == nil && n >= 600
}
func contrast(a, b ui.Color) float64 {
	luminance := func(c ui.Color) float64 {
		linear := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= .04045 {
				return x / 12.92
			}
			return math.Pow((x+.055)/1.055, 2.4)
		}
		return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + .05) / (min(x, y) + .05)
}

// DiagramTheme holds the colors and font used by the native preview.
type DiagramTheme struct {
	Background, Text, Muted, Surface, Edge, Accent, Error ui.Color
	Font, CodeFont                                        string
}

// Figure contains an SVG and the native text labels drawn over it.
type Figure struct {
	svg           *ui.SVG
	labels        []mermaidLabel
	Width, Height float32
	Ascent, Depth float32
}

func (f *Figure) Draw(p *ui.Painter, r ui.Rect, color ui.Color) {
	if f.Ascent != 0 || f.Depth != 0 {
		p.Icon(f.svg, r, color)
		return
	}
	p.Image(f.svg, r, ui.FillBox)
	if len(f.labels) == 0 || f.Width <= 0 {
		return
	}
	scale := r.W / f.Width
	for _, label := range f.labels {
		font := label.font
		font.Size *= scale
		layout := ui.ShapeText(label.text, font, 0)
		x, y := r.X+label.x*scale, r.Y+label.y*scale
		if label.angle == 0 {
			p.TextLayout(layout, x, y, label.color)
		} else {
			p.Transform(ui.Rotation(label.angle), x, y, func() { p.TextLayout(layout, x, y, label.color) })
		}
	}
}

// RenderDiagram converts CSS colors and SVG text into native drawing data.
func RenderDiagram(ctx context.Context, source string, theme DiagramTheme) (*Figure, error) {
	style := mermaidStyle{bg: theme.Background, fg: theme.Text, muted: theme.Muted, line: theme.Muted,
		surface: theme.Surface, surfaceAlt: theme.Accent.Alpha(.18).Over(theme.Background), border: theme.Edge,
		accent: theme.Accent, danger: theme.Error, sans: theme.Font, mono: theme.CodeFont, monoWeight: 400}
	raw, err := diagramEngine.svgContext(ctx, source, func(text string, size float64, styleBits int) float64 {
		if math.IsNaN(size) || math.IsInf(size, 0) || len(text) > 64<<10 {
			return 0
		}
		width, _ := ui.ShapeText(text, style.font(float32(max(1, min(size, 256))), styleBits), 0).Size()
		return float64(width)
	})
	if err != nil {
		return nil, err
	}
	shapes, texts, err := mermaidSVG(raw, style)
	if err != nil {
		return nil, err
	}
	svg, err := ui.ParseSVG(shapes)
	if err != nil {
		return nil, err
	}
	w, h := svg.Size()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid diagram dimensions")
	}
	figure := &Figure{svg: svg, Width: w, Height: h}
	for _, text := range texts {
		figure.labels = append(figure.labels, text.shape(style)...)
	}
	return figure, nil
}
