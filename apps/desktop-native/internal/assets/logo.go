// Package assets carries original product artwork for native rendering.
package assets

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	native "github.com/egoist/mygo/ui"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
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

// LogoState owns the SVG document timeline. Both flames retain their original
// independent path, gradient, sway durations and additive transform order.
type LogoState struct {
	started   time.Time
	lastFrame int64
	reduced   bool
	frame     *native.SVG
}

func (s *LogoState) Render(c *native.Context, width float32) {
	if s.started.IsZero() {
		s.started = c.Now()
	}
	reduced := c.Preferences().ReduceMotion
	elapsed := c.Now().Sub(s.started)
	frame := elapsed.Nanoseconds()
	if reduced {
		frame = 0
	}
	if s.frame == nil || s.lastFrame != frame || s.reduced != reduced {
		n := sampleNode(logoTree, elapsed.Seconds(), reduced)
		var buffer bytes.Buffer
		encoder := xml.NewEncoder(&buffer)
		if err := encoder.Encode(n); err != nil {
			panic(err)
		}
		var err error
		s.frame, err = native.ParseSVG(buffer.Bytes())
		if err != nil {
			panic(fmt.Errorf("original logo frame: %w", err))
		}
		s.lastFrame, s.reduced = frame, reduced
	}
	native.Image(c, s.frame).Size(width, width*774/615).AccessHidden(true)
	if !reduced {
		c.AnimationFrame()
	}
}
