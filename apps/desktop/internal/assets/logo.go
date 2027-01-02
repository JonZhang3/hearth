// Package assets carries original product artwork for native rendering.
package assets

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	"image"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	native "github.com/egoist/mygo/ui"
)

//go:embed logo-animated.svg
var logoSource []byte

type svgNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []svgNode  `xml:",any"`
}

func (n svgNode) attr(key string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}
func (n *svgNode) set(key, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name.Local == key {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Local: key}, Value: value})
}

var logoTree = func() svgNode {
	var n svgNode
	if err := xml.Unmarshal(logoSource, &n); err != nil {
		panic(err)
	}
	return n
}()

// Flame returns the outline of the still logo as SVG paths, and the box they are
// drawn in: its left and top edge, width and height.
func Flame() (box [4]float64, paths []string) {
	for i, field := range strings.Fields(logoTree.attr("viewBox")) {
		box[i], _ = strconv.ParseFloat(field, 64) // The file is our own.
	}
	for _, group := range logoTree.Children {
		if group.attr("class") != "flm-static" {
			continue
		}
		for _, path := range group.Children {
			paths = append(paths, path.attr("d"))
		}
	}
	return box, paths
}

var svgNumbers = regexp.MustCompile(`[-+]?(?:\d*\.\d+|\d+\.?\d*)(?:[eE][-+]?\d+)?`)

type motionValues struct {
	literals []string
	values   [][]float64
}

var logoValues = map[string]motionValues{}

func init() {
	var visit func(svgNode)
	visit = func(n svgNode) {
		if n.XMLName.Local == "animate" || n.XMLName.Local == "animateTransform" {
			value := n.attr("values")
			frames := strings.Split(value, ";")
			var compiled motionValues
			for i, frame := range frames {
				matches := svgNumbers.FindAllStringIndex(frame, -1)
				numbers := make([]float64, len(matches))
				last := 0
				var literals []string
				for j, m := range matches {
					numbers[j], _ = strconv.ParseFloat(frame[m[0]:m[1]], 64)
					literals = append(literals, frame[last:m[0]])
					last = m[1]
				}
				literals = append(literals, frame[last:])
				if i == 0 {
					compiled.literals = literals
				} else if strings.Join(literals, "|") != strings.Join(compiled.literals, "|") {
					panic("logo animation has incompatible path topology")
				}
				compiled.values = append(compiled.values, numbers)
			}
			logoValues[value] = compiled
		}
		for _, child := range n.Children {
			visit(child)
		}
	}
	visit(logoTree)
}

func sampleAnimation(n svgNode, seconds float64) string {
	duration, err := strconv.ParseFloat(strings.TrimSuffix(n.attr("dur"), "s"), 64)
	if err != nil || duration <= 0 {
		panic("invalid logo animation duration")
	}
	phase := math.Mod(seconds, duration) / duration
	v := logoValues[n.attr("values")]
	position := phase * float64(len(v.values)-1)
	index := int(position)
	fraction := position - float64(index)
	if raw := n.attr("keyTimes"); raw != "" {
		times := strings.Split(raw, ";")
		for i := 0; i < len(times)-1; i++ {
			lo, _ := strconv.ParseFloat(times[i], 64)
			hi, _ := strconv.ParseFloat(times[i+1], 64)
			if phase >= lo && phase < hi {
				index = i
				fraction = (phase - lo) / (hi - lo)
				break
			}
		}
	}
	if n.attr("calcMode") == "spline" {
		spline := strings.Fields(strings.Split(n.attr("keySplines"), ";")[index])
		var controls [4]float32
		for i, s := range spline {
			value, _ := strconv.ParseFloat(s, 32)
			controls[i] = float32(value)
		}
		fraction = float64(native.CubicBezier(controls[0], controls[1], controls[2], controls[3])(float32(fraction)))
	}
	var out strings.Builder
	for i, a := range v.values[index] {
		out.WriteString(v.literals[i])
		out.WriteString(strconv.FormatFloat(a+(v.values[index+1][i]-a)*fraction, 'f', 5, 64))
	}
	out.WriteString(v.literals[len(v.literals)-1])
	return out.String()
}

func sampleNode(n svgNode, seconds float64, reduced bool) svgNode {
	n.Attrs = append([]xml.Attr(nil), n.Attrs...)
	children := n.Children
	n.Children = nil
	for _, child := range children {
		switch child.XMLName.Local {
		case "title", "desc", "style":
			continue
		case "animate":
			n.set(child.attr("attributeName"), sampleAnimation(child, seconds))
			continue
		case "animateTransform":
			n.set("transform", strings.TrimSpace(n.attr("transform")+" "+child.attr("type")+"("+sampleAnimation(child, seconds)+")"))
			continue
		}
		if child.attr("class") == "flm-motion" && reduced || child.attr("class") == "flm-static" && !reduced {
			continue
		}
		n.Children = append(n.Children, sampleNode(child, seconds, reduced))
	}
	return n
}

// LogoState caches the raster frames and texture used to draw the flame.
type LogoState struct {
	lastFrame int64
	reduced   bool
	pixels    [2]int
	frame     *native.Bitmap
	loop      [logoLoopFrames]*image.RGBA
}

const (
	logoFramesPerSecond = 60
	logoFrameInterval   = time.Second / logoFramesPerSecond
	// Both flames return to the same phase every six seconds (three and two).
	logoLoopSeconds = 6
	logoLoopFrames  = logoLoopSeconds * logoFramesPerSecond
	logoCacheLimit  = 8 << 20
)

// Render draws the static artwork when started is zero or motion is reduced.
func (s *LogoState) Render(c *native.Context, width float32, started time.Time) {
	static := started.IsZero() || c.Preferences().ReduceMotion
	native.Box(c).Size(width, width*774/615).AccessHidden(true).Draw(func(p *native.Painter, bounds native.Rect) {
		var elapsed time.Duration
		if !static {
			elapsed = max(0, p.Now().Sub(started))
		}
		// Round to the nearest sample so a slightly early display tick does not repeat a frame.
		frame := int64((elapsed%(logoLoopSeconds*time.Second)+logoFrameInterval/2)/logoFrameInterval) % logoLoopFrames
		pixels := [2]int{max(1, int(math.Round(float64(bounds.W*p.Scale())))), max(1, int(math.Round(float64(bounds.H*p.Scale()))))}
		if s.frame == nil || s.lastFrame != frame || s.reduced != static || s.pixels != pixels {
			s.updateFrame(frame, static, pixels)
		}
		p.Image(s.frame, bounds, native.Contain)
		if !static {
			p.AnimationFrameRate(logoFramesPerSecond)
		}
	})
}

func (s *LogoState) updateFrame(frame int64, reduced bool, pixels [2]int) {
	if s.pixels != pixels || s.reduced != reduced {
		clear(s.loop[:])
	}
	raster := s.loop[frame]
	if raster == nil {
		raster = renderLogoFrame(frame, reduced, pixels)
		if !reduced && pixels[0]*pixels[1]*4 <= logoCacheLimit/logoLoopFrames {
			s.loop[frame] = raster
		}
	}
	// Keep one texture identity as the logo moves, including after the loop
	// has warmed. A new SVG on every repaint would grow the picture cache.
	if s.frame == nil {
		s.frame = native.NewBitmap(raster)
	} else {
		s.frame.Update(raster)
	}
	s.lastFrame, s.reduced, s.pixels = frame, reduced, pixels
}

func renderLogoFrame(frame int64, reduced bool, pixels [2]int) *image.RGBA {
	node := sampleNode(logoTree, (time.Duration(frame) * logoFrameInterval).Seconds(), reduced)
	var buffer bytes.Buffer
	if err := xml.NewEncoder(&buffer).Encode(node); err != nil {
		panic(err)
	}
	svg, err := native.ParseSVG(buffer.Bytes())
	if err != nil {
		panic(fmt.Errorf("original logo frame: %w", err))
	}
	return svg.Image(pixels[0], pixels[1], nil)
}
