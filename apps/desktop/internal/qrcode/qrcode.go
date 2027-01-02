// Package qrcode draws the QR code that a phone scans to pair with this computer.
// It is round, and the flame of Hearth shows in it: made of the modules themselves,
// so that nothing covers the code.
package qrcode

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	n "github.com/egoist/mygo/ui"
	encoder "github.com/skip2/go-qrcode"
)

// Lengths are in modules, the small squares of a QR code.
const (
	// eyeSize is that of the three marks in the corners.
	eyeSize = 7
	// flameHeight is the share of the code that the flame takes.
	flameHeight = .96
	// flameShare is how much of a module the flame has to cover to color it.
	flameShare = .45
	// dotRadius is that of a module outside of the flame.
	dotRadius = .4
	// quiet keeps the sparks away from the code, as readers look for its edge.
	quiet = 1
	// margin is between the outermost sparks and the edge of the picture.
	margin = .3
	// samples is how many points along each side of a module are looked up.
	samples = 12
)

// The code is the same in light and dark themes, on a white ground, as many
// readers do not take a light code on a dark one.
const (
	ink  = "#3a3330"
	glow = "#ffe8da" // The ground of the flame, light enough to read as white.
)

// The flame runs from top to bottom through these colors, as red, green, blue.
var flameTop, flameBottom = [3]float64{249, 115, 22}, [3]float64{217, 45, 32}

// Draw returns the code for text. Its sparks depend on text alone, so they stand
// still while the code is shown.
func Draw(text string) (*n.SVG, error) {
	code, err := encoder.New(text, encoder.Medium)
	if err != nil {
		return nil, err
	}
	code.DisableBorder = true
	return n.ParseSVG([]byte(markup(code.Bitmap(), text)))
}

// markup draws the dark modules of a code, which is as wide as it is high.
func markup(dark [][]bool, text string) string {
	size := len(dark)
	inFlame, flame := flameModules(size)
	// isEye tells the corner marks, which are drawn as a whole.
	isEye := func(x, y int) bool {
		return x < eyeSize && y < eyeSize || x >= size-eyeSize && y < eyeSize || x < eyeSize && y >= size-eyeSize
	}
	burns := func(x, y int) bool {
		return x >= 0 && y >= 0 && x < size && y < size && dark[y][x] && inFlame[y][x] && !isEye(x, y)
	}
	var dots, fire, eyes strings.Builder
	for y := range size {
		for x := range size {
			switch {
			case burns(x, y):
				fire.WriteString(joined(x, y, burns))
			case dark[y][x] && !isEye(x, y):
				fmt.Fprintf(&dots, `<circle cx="%d.5" cy="%d.5" r="%g"/>`, x, y, dotRadius)
			}
		}
	}
	for _, eye := range [][3]int{{0, 0, 0}, {size - eyeSize, 0, 1}, {0, size - eyeSize, 3}} {
		x, y := float64(eye[0]), float64(eye[1])
		// The mark in the middle has one sharp corner, like a small flame.
		middle := [4]float64{1.45, 1.45, 1.45, 1.45}
		middle[eye[2]] = .3
		fmt.Fprintf(&eyes, `<path fill="%s" fill-rule="evenodd" d="%s%s"/><path fill="url(#flame)" d="%s"/>`, ink,
			rounded(x, y, 7, [4]float64{2.6, 2.6, 2.6, 2.6}), rounded(x+1, y+1, 5, [4]float64{1.7, 1.7, 1.7, 1.7}), rounded(x+2, y+2, 3, middle))
	}
	sparks, edge := sparks(size, text)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="%[1]g %[1]g %[2]g %[2]g">`+
		`<defs><linearGradient id="flame" gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="%[3]g" y2="%[4]d"><stop stop-color="%[5]s"/><stop offset="1" stop-color="%[6]s"/></linearGradient></defs>`+
		`%[7]s<g fill="%[8]s">%[9]s</g><g fill="%[10]s">%[11]s</g><path fill="url(#flame)" d="%[12]s"/>%[13]s</svg>`,
		-edge, float64(size)+2*edge, float64(size)*.35, size, flameColor(0), flameColor(1), sparks, glow, flame, ink, dots.String(), fire.String(), eyes.String())
}

// flameModules tells which modules of a code the flame covers, and returns the
// flame itself at its place.
func flameModules(size int) ([][]bool, string) {
	box, paths := assets.Flame()
	left, top, width, height := box[0], box[1], box[2], box[3]
	scale := float64(size) * flameHeight / height
	var shape strings.Builder
	fmt.Fprintf(&shape, `<g transform="translate(%g %g) scale(%g) translate(%g %g)">`, (float64(size)-width*scale)/2, (float64(size)-height*scale)/2, scale, -left, -top)
	for _, path := range paths {
		fmt.Fprintf(&shape, `<path d="%s"/>`, path)
	}
	shape.WriteString(`</g>`)
	picture := n.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %[1]d %[1]d">%[2]s</svg>`, size, shape.String())).Image(size*samples, size*samples, nil)
	covered := make([][]bool, size)
	for y := range size {
		covered[y] = make([]bool, size)
		for x := range size {
			sum := 0
			for i := range samples * samples {
				sum += int(picture.RGBAAt(x*samples+i%samples, y*samples+i/samples).A)
			}
			covered[y][x] = float64(sum) > flameShare*255*samples*samples
		}
	}
	return covered, shape.String()
}

// joined draws one module that melts into its neighbors in the flame.
func joined(x, y int, burns func(x, y int) bool) string {
	up, down, left, right := burns(x, y-1), burns(x, y+1), burns(x-1, y), burns(x+1, y)
	corner := func(a, b bool) float64 {
		if a || b {
			return 0
		}
		return .5
	}
	return rounded(float64(x), float64(y), 1, [4]float64{corner(up, left), corner(up, right), corner(down, right), corner(down, left)})
}

// rounded is the path of a square with a radius for each corner, clockwise from
// the top left.
func rounded(x, y, size float64, r [4]float64) string {
	arc := func(radius, dx, dy float64) string {
		if radius == 0 {
			return ""
		}
		return fmt.Sprintf("a%[1]g %[1]g 0 0 1 %[2]g %[3]g", radius, dx*radius, dy*radius)
	}
	return fmt.Sprintf("M%g %gH%g%sV%g%sH%g%sV%g%sz", x+r[0], y, x+size-r[1], arc(r[1], 1, 1), y+size-r[2], arc(r[2], -1, 1), x+r[3], arc(r[3], -1, -1), y+r[0], arc(r[0], 1, -1))
}

// sparks fills the circle around a code with dots that carry nothing, and become
// fewer, smaller and paler towards its edge. It also returns how far they reach
// out of the code.
func sparks(size int, text string) (string, float64) {
	seed := fnv.New64a()
	_, _ = seed.Write([]byte(text))
	random := rand.New(rand.NewPCG(seed.Sum64(), 0))
	center := float64(size) / 2
	radius := center * math.Sqrt2
	reach := int(math.Ceil(radius - center))
	var dots strings.Builder
	for y := -reach; y < size+reach; y++ {
		for x := -reach; x < size+reach; x++ {
			dx, dy := float64(x)+.5-center, float64(y)+.5-center
			if math.Hypot(dx, dy) > radius || x >= -quiet && x < size+quiet && y >= -quiet && y < size+quiet {
				continue
			}
			// How far out the dot is, from 0 to 1.
			far := (max(math.Abs(dx), math.Abs(dy)) - center) / (radius - center)
			if random.Float64() < .7-.38*far {
				fmt.Fprintf(&dots, `<circle cx="%d.5" cy="%d.5" r="%.2f" fill="%s" fill-opacity="%.2f"/>`, x, y, .42-.2*far, flameColor(float64(y)/float64(size)), .85-.5*far)
			}
		}
	}
	return dots.String(), radius - center + margin
}

// flameColor is the color at a height from 0 to 1.
func flameColor(at float64) string {
	at = min(1, max(0, at))
	mix := func(i int) int { return int(math.Round(flameTop[i] + (flameBottom[i]-flameTop[i])*at)) }
	return fmt.Sprintf("#%02x%02x%02x", mix(0), mix(1), mix(2))
}
