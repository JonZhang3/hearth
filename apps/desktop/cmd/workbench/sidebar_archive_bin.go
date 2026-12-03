package main

import (
	"math"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// Archive animation times are measured in seconds from when the row leaves the Sidebar.
const (
	archiveBinWidth, archiveBinHeight = 64, 58
	// archiveBinMouthX and archiveBinMouthY are where the capsule enters,
	// nudged toward the side the raised lid leaves open.
	archiveBinMouthX, archiveBinMouthY = archiveBinWidth/2 + 4, 26
	// archiveLidAngle is the open lid's angle around its left hinge, and
	// archiveLidLift the foreshortening of its rise in the top-down view.
	archiveLidAngle = 68 * math.Pi / 180
	archiveLidLift  = .85

	archiveLidOpens   = .16 // after the bin appears
	archiveShrinks    = .14 // the row narrowing into a capsule
	archiveThrowEnds  = .86 // the capsule's flight ends .72 later
	archiveLidCloses  = .16
	archiveSquish     = .26
	archiveBinLingers = .24
	archiveBinHides   = .2
	archiveEnds       = archiveThrowEnds + archiveLidCloses + archiveSquish + archiveBinLingers + archiveBinHides
)

// archiveBinPose is how the bin shows at a moment of an archive.
type archiveBinPose struct {
	opacity, lift float32
	// scaleX and scaleY size it around the middle of its bottom.
	scaleX, scaleY float32
	// lid is 0 closed and 1 open; its spring may overshoot.
	lid float32
}

// restingBin is the bin in place, at opacity, with its lid open by lid.
func restingBin(opacity, lid float32) archiveBinPose {
	return archiveBinPose{opacity: opacity, scaleX: 1, scaleY: 1, lid: lid}
}

// The workbench's springs and curves (motion's defaults where it names none).
var (
	archiveRise      = n.SpringOptions{Stiffness: 520, Damping: 30, Mass: .8}
	archiveLidSpring = n.SpringOptions{Stiffness: 380, Damping: 20, Mass: .6}
	archiveEaseOut   = n.CubicBezier(0, 0, .58, 1)
	archiveLidShuts  = n.CubicBezier(.55, 0, 1, .45)
	archiveBinSinks  = n.CubicBezier(.4, 0, 1, 1)
	// archiveLidOpen is how open the lid is as the capsule lands.
	archiveLidOpen = archiveSpringAt(archiveLidSpring, archiveThrowEnds-archiveLidOpens)

	archiveSquishTimes = []float32{0, .35, .7, 1}
	archiveSquishY     = []float32{1, .88, 1.04, 1}
	archiveSquishX     = []float32{1, 1.06, .98, 1}
)

// archiveSpringAt returns how far a spring of o has gone toward its target
// t seconds after it started: past 1 while it overshoots.
func archiveSpringAt(o n.SpringOptions, t float32) float32 {
	if t <= 0 {
		return 0
	}
	return float32(o.Progress(time.Duration(t * float32(time.Second))))
}

// archiveKeyframes interpolates values at times (fractions of the step),
// easing out each segment, as motion's keyframes with ease "easeOut".
func archiveKeyframes(p float32, values, times []float32) float32 {
	for i := 1; i < len(times); i++ {
		if p <= times[i] {
			k := archiveEaseOut((p - times[i-1]) / (times[i] - times[i-1]))
			return values[i-1] + (values[i]-values[i-1])*k
		}
	}
	return values[len(values)-1]
}

// archiveBinAt returns the bin's pose t seconds into a successful archive:
// it rises into place as its lid springs open, closes once the capsule is
// in, squishes as it lands, and sinks away.
func archiveBinAt(t float32) archiveBinPose {
	p := restingBin(min(1, max(0, t/.16)), 0)
	rise := archiveSpringAt(archiveRise, t)
	p.lift, p.scaleX, p.scaleY = 16*(1-rise), .8+.2*rise, .8+.2*rise
	switch closing := t - archiveThrowEnds; {
	case closing < 0:
		p.lid = archiveSpringAt(archiveLidSpring, t-archiveLidOpens)
	case closing < archiveLidCloses:
		p.lid = archiveLidOpen * (1 - archiveLidShuts(closing/archiveLidCloses))
	}
	if squish := (t - archiveThrowEnds - archiveLidCloses) / archiveSquish; squish > 0 && squish < 1 {
		p.scaleY *= archiveKeyframes(squish, archiveSquishY, archiveSquishTimes)
		p.scaleX *= archiveKeyframes(squish, archiveSquishX, archiveSquishTimes)
	}
	if hide := (t - (archiveEnds - archiveBinHides)) / archiveBinHides; hide > 0 {
		k := archiveBinSinks(min(1, hide))
		p.opacity *= 1 - k
		p.lift += 12 * k
		p.scaleX *= 1 - .1*k
		p.scaleY *= 1 - .1*k
	}
	return p
}

// sidebarArchiveBin paints the bin at (x, y) in two layers, its back and its
// front wall, with inside painted between them, so a capsule falling in
// passes behind the rim.
func (d *desktop) sidebarArchiveBin(ctx *n.Context, x, y float32, pose archiveBinPose, inside func()) {
	t := d.theme
	dark := t.Tokens.Dark
	color := t.Tokens.Color("secondary")
	edge := t.Tokens.Color("sidebar-foreground").Alpha(.2)
	// tone is c at the workbench's alpha for the light or the dark theme.
	tone := func(c n.Color, light, darkAlpha float32) n.Color {
		if dark {
			return c.Alpha(darkAlpha)
		}
		return c.Alpha(light)
	}
	black, white := n.RGB(0, 0, 0), n.RGB(255, 255, 255)
	shade := func(light, darkAlpha float32) n.Color { return tone(black, light, darkAlpha) }
	shine := func(light, darkAlpha float32) n.Color { return tone(white, light, darkAlpha) }
	vertical := func(from, to n.Color) n.LinearGradient {
		return n.LinearGradient{Angle: 180, From: from, To: to}
	}
	// layer is one of the bin's two layers, which move together: they rise,
	// scale and squish around the middle of the bin's bottom.
	layer := func(children func()) {
		n.Box(ctx).Absolute().Left(x).Top(y).Width(archiveBinWidth).Height(archiveBinHeight).
			IgnoreInput(true).AccessHidden(true).Opacity(pose.opacity).TransformOrigin(.5, 1).
			Scale(pose.scaleX, pose.scaleY).Translate(0, pose.lift).Children(children)
	}
	piece := func(left, top, width, height float32) n.Element {
		return n.Box(ctx).Absolute().Left(left).Top(top).Width(width).Height(height)
	}
	opened := min(1, max(0, pose.lid))
	layer(func() {
		// The grounding shadow stays behind every falling capsule.
		piece(14, archiveBinHeight-3, archiveBinWidth-28, 4).Radius(u.RadiusXS).Background(shade(.12, .3)).Blur(2)
		// The back wall, and the opening seen slightly from above.
		piece(6, 20, archiveBinWidth-12, archiveBinHeight-22).Radius(u.RadiusSM).Background(color).
			Shadow(0, 2, 5, -2, black.Alpha(.16))
		piece(8, 22, archiveBinWidth-16, 10).Radius(u.RadiusXS).Opacity(min(1, opened*1.6)).
			LinearGradient(vertical(shade(.45, .7), shade(.2, .4)))
		// The lid is the box's top face, flipping open on its left edge
		// like a flap: it narrows as its right edge rises.
		angle := float64(pose.lid) * archiveLidAngle
		skew := float32(math.Atan(-archiveLidLift*math.Tan(angle)) * 180 / math.Pi)
		lid := piece(6, 20, archiveBinWidth-12, 12).Radius(u.RadiusXS).Background(color).Border(1, edge).Clip().
			TransformOrigin(0, .5).Scale(float32(math.Cos(angle)), 1).Skew(0, skew)
		lid.Children(func() {
			piece(0, 0, archiveBinWidth-12, 12).LinearGradient(vertical(shine(.45, .15), shine(.1, .05)))
			piece(0, 0, archiveBinWidth-12, 12).Opacity(opened).
				LinearGradient(n.LinearGradient{Angle: 90, From: shade(.3, .25), To: shade(.1, .05)})
		})
	})
	if inside != nil {
		inside()
	}
	layer(func() {
		// The front wall hides the lower half of what falls in.
		front := piece(6, 31, archiveBinWidth-12, archiveBinHeight-33).Radius(u.RadiusXS, u.RadiusXS, u.RadiusSM, u.RadiusSM).Background(color).Border(1, edge).Clip()
		front.Children(func() {
			piece(0, 0, archiveBinWidth-12, archiveBinHeight-33).LinearGradient(vertical(shine(.25, .1), shade(.05, 0)))
			handle := piece((archiveBinWidth-12-22)/2, 7, 22, 5).Radius(u.RadiusXS).InsetShadow(0, 1, 1, 0, shade(.25, .4))
			if dark {
				handle.Background(black.Alpha(.35))
			} else {
				handle.Background(t.Tokens.Color("sidebar-foreground").Alpha(.25))
			}
		})
	})
}
