package main

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// The pictures beside the pages are drawn in a frame of this size, which is
// scaled to the room they have. pictureMiddle is the frame's middle.
const (
	pictureWidth, pictureHeight = float32(590), float32(690)
	pictureMaxScale             = float32(1.5)
)

var pictureMiddle = n.Point{X: 320, Y: 420}

// onboardingStand is where Hearthling stands on each page's picture, and how
// tall it is there.
var onboardingStand = [onboardingSteps]struct{ x, y, height float32 }{
	onboardingAppearance: {208, 612, 176},
	onboardingAgents:     {320, 560, 130},
	onboardingProject:    {138, 193, 92},
}

// pictureInk paints one picture in the current theme.
type pictureInk struct {
	*n.Painter
	d *desktop

	canvas, paper, ink, muted, edge, line, primary, onPrimary n.Color
}

func (d *desktop) pictureInk(p *n.Painter) pictureInk {
	color := d.theme.Tokens.Color
	return pictureInk{
		Painter: p, d: d, canvas: color("canvas"), paper: color("background"), ink: color("foreground"), muted: color("muted-foreground"),
		edge: color("edge"), line: color("edge-strong"), primary: color("primary"), onPrimary: color("primary-foreground"),
	}
}

// gray is a neutral shape on the canvas: 0 is the canvas, 1 the text color.
func (i pictureInk) gray(share float32) n.Color { return i.canvas.Mix(i.ink, share) }

// box draws a piece of the interface: paper with a hairline.
func (i pictureInk) box(r n.Rect, radius float32, edge n.Color) {
	i.Fill(r, i.paper, radius)
	i.Stroke(r, edge, radius, 1)
}

// write draws text whose middle is at y, from x to the right.
func (i pictureInk) write(x, y float32, spans ...n.Span) (width float32) {
	_, height := i.MeasureText(0, spans...)
	width, _ = i.RichText(x, y-height/2, 0, spans...)
	return width
}

// write centers text at x.
func (i pictureInk) center(x, y float32, span n.Span) {
	width, _ := i.MeasureText(0, span)
	i.write(x-width/2, y, span)
}

// note draws a title and what it means, wrapped at width.
func (i pictureInk) note(x, y, width float32, title, detail string) {
	_, height := i.RichText(x, y, width, n.Span{Text: title, Size: 14, Weight: 500, Color: i.ink})
	i.RichText(x, y+height+1, width, n.Span{Text: detail, Size: 12.5, Color: i.muted})
}

func (i pictureInk) icon(name string, x, y, size float32, color n.Color) {
	i.Icon(icons.Get(name, false), n.Rect{X: x, Y: y - size/2, W: size, H: size}, color)
}

// onboardingPicture fills its parent with the picture of the current page, and
// stands Hearthling in it. bounds is where the parent is in the window: known
// here, so that the picture keeps up with a window that changes its size.
func (d *desktop) onboardingPicture(ctx *n.Context, bounds n.Rect) {
	t, s := d.theme, &d.onboarding
	// It plays in an inactive window too: that is what this window is until the
	// opening's has closed, and longer if the person has turned to another app.
	playing := !ctx.Preferences().ReduceMotion
	area := n.Box(ctx).Fill().Clip()
	scale := min(bounds.W/pictureWidth, bounds.H/pictureHeight, pictureMaxScale)
	place := func(x, y float32) n.Point {
		return n.Point{X: bounds.W/2 + (x-pictureMiddle.X)*scale, Y: bounds.H/2 + (y-pictureMiddle.Y)*scale}
	}

	area.Children(func() {
		picture := n.Box(ctx.Key(int(s.step))).Fill().Absolute().Top(0).Left(0)
		picture.AnimatePoseFrom(n.Pose{Fade: 1}, n.Pose{}, n.Animation{Duration: t.Tokens.Duration("motion-slow"), Ease: t.Tokens.Easing("easing-standard"), NonMotion: true})
		// Changes of color and state blend instead of jumping.
		blend := func(key string, on bool) float32 {
			target := float32(0)
			if on {
				target = 1
			}
			return picture.AnimateTo(key, target, n.Animation{Duration: 500 * time.Millisecond, Ease: t.Tokens.Easing("easing-standard"), NonMotion: true})
		}
		var draw func(i pictureInk)
		switch s.step {
		case onboardingAppearance:
			picture.AccessHidden(true)
			night := blend("night", t.Tokens.Dark)
			draw = func(i pictureInk) { i.room(s.clock, night) }
		case onboardingAgents:
			picture.AccessHidden(true)
			var agents []pictureAgent
			for _, entry := range d.sidebarProviders.entries {
				if entry.Config.Enabled {
					agents = append(agents, pictureAgent{entry, blend(entry.Config.InstanceID, d.onboardingAgentReady(entry))})
				}
			}
			draw = func(i pictureInk) { i.agents(s.clock, agents) }
		default:
			tr := d.tr
			picture.Role(n.RoleImage).Label(tr.OnboardingFlowProject() + ", " + tr.OnboardingFlowTask() + ", " + tr.OnboardingFlowReview() + ", " + tr.OnboardingFlowCommit())
			draw = func(i pictureInk) { i.flow() }
		}
		picture.Draw(func(p *n.Painter, r n.Rect) {
			if playing && s.step != onboardingProject {
				now := p.Now()
				s.clock += min(.1, float32(now.Sub(s.painted).Seconds()))
				s.painted = now
				p.AnimationFrameRate(30)
			}
			origin := place(0, 0)
			p.Transform(n.Scaling(scale, scale).Then(n.Translation(r.X+origin.X, r.Y+origin.Y)), 0, 0, func() { draw(d.pictureInk(p)) })
		})

		// Hearthling walks over when the page changes, but not when the window does.
		stand, motion := onboardingStand[s.step], t.Tokens.Animation("motion-slow", "easing-standard")
		foot := place(area.AnimateTo("x", stand.x, motion), area.AnimateTo("y", stand.y, motion))
		height := area.AnimateTo("height", stand.height, motion) * scale
		s.foot, s.height = n.Point{X: bounds.X + foot.X, Y: bounds.Y + foot.Y}, height
		// The opening draws it until it has landed here.
		if !d.preferences.Current.ShowHearthling || d.opening != nil && !d.opening.handed {
			return
		}
		figure := s.hearthling.Render(ctx.Key("hearthling"), assets.HearthlingView{Height: height, Playing: true}).
			Absolute().Left(foot.X - height*192/208/2).Top(foot.Y - height*assets.HearthlingFeet).KeepFocus().HitTest(s.hearthling.Hit)
		if figure.Clicked() {
			s.hearthling.Pet(ctx.Now())
		}
	})
}

func pictureSin(v float32) float32 { return float32(math.Sin(float64(v))) }

// room is a hearth under a window, by day in light mode and by night in dark
// mode. Someone says hello in the chosen language.
func (i pictureInk) room(clock, night float32) {
	const left, right, top, sill = 222, 418, 194, 440
	shade := func(day, dark string) n.Color { return n.Hex(day).Mix(n.Hex(dark), night) }
	pane := n.MustParsePath("M222 440V292C222 238 266 194 320 194C374 194 418 238 418 292V440Z")
	i.ClipPath(pane, func() {
		i.Fill(n.Rect{X: left, Y: top, W: right - left, H: sill - top}, shade("#e4eef6", "#20293a"), 0)
		// The sun sets as the moon rises.
		sun, moon := 270+night*190, 258+(1-night)*190
		i.FillPath((&n.Path{}).Circle(270, sun, 24), n.Hex("#ffc862"))
		i.FillPath(n.MustParsePath("M378 240A19 19 0 1 0 391 262A16 16 0 0 1 378 240Z"), n.Hex("#f1e6cf").Alpha(night*max(0, 1-(moon-258)/60)))
		for k, star := range [][2]float32{{262, 250}, {300, 226}, {334, 286}, {246, 312}, {356, 318}, {286, 284}} {
			i.FillPath((&n.Path{}).Circle(star[0], star[1], 1.7), n.Hex("#dfe6f2").Alpha(night*(.65+.35*pictureSin(clock*1.6+float32(k)*2))))
		}
		i.FillPath(n.MustParsePath("M210 400C260 354 300 360 340 388S410 400 430 382V460H210Z"), shade("#cfdfea", "#2c384d"))
		i.fir(372, 414, 26, shade("#a9c0ce", "#4b5d79"))
		i.fir(268, 424, 22, shade("#b8ccd8", "#415270"))
		i.FillPath(n.MustParsePath("M210 424C270 398 340 428 430 414V460H210Z"), shade("#f9fbfc", "#37455d"))
		for k := range 16 {
			seed := float32(k)
			_, fall := math.Modf(float64(clock*(.05+.012*float32(k%4)) + seed*.37))
			x := left + float32(math.Mod(float64(seed*61), right-left)) + 7*pictureSin(clock*.7+seed)
			i.FillPath((&n.Path{}).Circle(x, top+float32(fall)*(sill-top), 1.5+.4*float32(k%3)), shade("#ffffff", "#c9d4e6"))
		}
	})
	frame := i.gray(.15)
	i.StrokePath(pane, 7, frame)
	i.Fill(n.Rect{X: 316.5, Y: top, W: 7, H: sill - top}, frame, 0)
	i.Fill(n.Rect{X: left, Y: 326.5, W: right - left, H: 7}, frame, 0)
	i.Fill(n.Rect{X: 204, Y: 437, W: 232, H: 13}, frame, 4)

	i.Fill(n.Rect{X: 70, Y: 611, W: 500, H: 1.5}, i.line, .75)
	i.FillPath(n.MustParsePath("M94 640C94 629 195 620 320 620S546 629 546 640S445 660 320 660S94 651 94 640Z"), i.canvas.Mix(i.primary, .15))

	// The pot, and the plant in it.
	leaf := shade("#8fb79e", "#4d7a5f")
	i.Fill(n.Rect{X: 112, Y: 578, W: 42, H: 34}, i.gray(.16), 3)
	i.Fill(n.Rect{X: 132, Y: 524, W: 2, H: 54}, leaf, 0)
	i.FillPath(n.MustParsePath("M133 556C111 554 103 540 103 522C123 522 133 534 133 556Z"), leaf)
	i.FillPath(n.MustParsePath("M133 540C135 518 147 508 165 508C165 528 153 540 133 540Z"), leaf)

	// The fire keeps its own colors in every theme.
	const fireX, fireY = 396, 600
	flicker := 1 + .05*pictureSin(clock*7) + .03*pictureSin(clock*11.3)
	reach := 150 * flicker
	i.FillRadialGradient(n.Rect{X: fireX - reach, Y: fireY - 52 - reach, W: 2 * reach, H: 2 * reach}, n.RadialGradient{Radius: reach, Stops: []n.GradientStop{
		{Color: n.RGBA(255, 120, 40, .2+.1*night), At: 0}, {Color: n.RGBA(255, 120, 40, 0), At: 1},
	}}, 0)
	i.flame(fireX, fireY, 1, clock, shade("#d9480f", "#e2683a"))
	i.flame(fireX+2, fireY, .57, clock*1.25+2, shade("#ffb347", "#f8c07c"))
	for k := range 5 {
		_, rise := math.Modf(float64(clock*(.16+.03*float32(k)) + float32(k)*.29))
		up := float32(rise)
		i.FillPath((&n.Path{}).Circle(fireX+float32(k*13-26)+9*pictureSin(up*6+float32(k)), fireY-70-up*110, 2.2*(1-up)), n.Hex("#ff9a3c").Alpha(.9*pictureSin(up*math.Pi)))
	}
	for k, turn := range []float32{7, -7} {
		i.Transform(n.Rotation(turn), fireX, 597, func() {
			i.Fill(n.Rect{X: 348, Y: 590, W: 96, H: 14}, []n.Color{shade("#a97450", "#6b4a35"), shade("#bd8761", "#7d5840")}[k], 7)
		})
	}
	for k, x := range []float32{338, 367, 396, 425, 454} {
		i.Fill(n.Rect{X: x - 16, Y: 599, W: 32, H: 18}, i.gray(.26-.1*float32(k%2)), 9)
	}

	// The kettle.
	body, trim := i.gray(.27), i.gray(.18)
	i.StrokePath(n.MustParsePath("M492 568C496 543 536 543 540 568").Cap(n.RoundCap), 5, trim)
	i.StrokePath(n.MustParsePath("M484 594C470 590 468 576 459 572").Cap(n.RoundCap), 8, body)
	i.Fill(n.Rect{X: 501, Y: 560, W: 30, H: 7}, trim, 3.5)
	i.FillPath(n.MustParsePath("M492 612C483 612 478 606 478 598C478 578 494 565 516 565S554 578 554 598C554 606 549 612 540 612Z"), body)

	locale := i.d.tr.Locale
	i.hello(76, 296, "Hello", locale == "en", false)
	i.hello(108, 376, "你好", len(locale) > 1 && locale[:2] == "zh", false)
	i.hello(456, 258, "こんにちは", locale == "ja", true)
}

// fir draws a tree that stands at x and y.
func (i pictureInk) fir(x, y, size float32, color n.Color) {
	path := (&n.Path{}).MoveTo(x, y-size*2.3)
	for _, at := range [][2]float32{{.62, 1.25}, {.32, 1.25}, {.85, .4}, {-.85, .4}, {-.32, 1.25}, {-.62, 1.25}} {
		path.LineTo(x+size*at[0], y-size*at[1])
	}
	i.FillPath(path.Close(), color)
}

// flame draws one tongue of fire that sways above its foot at x and y.
func (i pictureInk) flame(x, y, size, clock float32, color n.Color) {
	at := func(dx, dy float32) (float32, float32) {
		up := -dy / 130
		dy *= 1 + .04*pictureSin(clock*6.1) + .03*pictureSin(clock*9.7)
		dx += up * up * (7*pictureSin(clock*3.4-up*2) + 3*pictureSin(clock*7.9-up*4))
		return x + dx*size, y + dy*size
	}
	path := &n.Path{}
	path.MoveTo(at(0, -130))
	curve := func(ax, ay, bx, by, cx, cy float32) {
		ax, ay = at(ax, ay)
		bx, by = at(bx, by)
		cx, cy = at(cx, cy)
		path.CubeTo(ax, ay, bx, by, cx, cy)
	}
	curve(30, -96, 44, -72, 44, -44)
	curve(44, -20, 24, 0, 0, 0)
	curve(-24, 0, -44, -20, -44, -44)
	curve(-44, -64, -35, -77, -24, -90)
	curve(-21, -76, -15, -70, -7, -67)
	curve(-11, -91, -10, -109, 0, -130)
	i.FillPath(path.Close(), color)
}

// hello draws a greeting as a speech bubble, in the accent color for the chosen
// language. Its tail is at the lower left or the lower right.
func (i pictureInk) hello(x, y float32, text string, chosen, tailLeft bool) {
	const height, padding = 44, 19
	span := n.Span{Text: text, Size: 16, Color: i.muted}
	if chosen {
		span.Color, span.Weight = i.onPrimary, 500
	}
	width, _ := i.MeasureText(0, span)
	r := n.Rect{X: x, Y: y, W: width + 2*padding, H: height}
	radii := [4]float32{22, 22, 7, 22}
	if tailLeft {
		radii = [4]float32{22, 22, 22, 7}
	}
	if chosen {
		i.FillRadii(r, radii, i.primary)
	} else {
		i.FillRadii(r, radii, i.edge)
		i.FillRadii(n.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, [4]float32{radii[0] - 1, radii[1] - 1, radii[2] - 1, radii[3] - 1}, i.paper)
	}
	i.write(x+padding, y+height/2, span)
}

// pictureAgent is an Agent and how far its line to Hearth is lit.
type pictureAgent struct {
	entry c.ProviderSettingsEntry
	lit   float32
}

// agents shows which Agents work through Hearth on the person's project.
func (i pictureInk) agents(clock float32, agents []pictureAgent) {
	// The lines keep the same small gap to Hearthling's flame as to its feet.
	const tile, hearthX, hearthY, feetY, projectY = 64, 320, 458, 567, 648
	any := float32(0)
	for k, agent := range agents {
		any = max(any, agent.lit)
		// The Agents stand in an arc over Hearthling.
		across := float32(0)
		if len(agents) > 1 {
			across = 2*float32(k)/float32(len(agents)-1) - 1
		}
		x, y := hearthX+across*224, 190+62*across*across
		// The flame rises to the right, and so do the ends of the lines.
		end := n.Point{X: hearthX + across*16, Y: hearthY - across*8}
		curve := [4]n.Point{{X: x, Y: y + 40}, {X: x, Y: y + 145}, {X: end.X, Y: 360}, end}
		path := (&n.Path{}).MoveTo(curve[0].X, curve[0].Y).CubeTo(curve[1].X, curve[1].Y, curve[2].X, curve[2].Y, curve[3].X, curve[3].Y).Cap(n.RoundCap)
		if agent.lit < 1 {
			i.StrokePath(path.Dash(0, 3, 6), 1.5, i.line.Alpha(1-agent.lit))
		}
		if agent.lit > 0 {
			i.StrokePath(path.Dash(0).Trim(0, agent.lit), 2, i.primary)
			_, share := math.Modf(float64(clock*.32 + float32(k)*.37))
			i.traveler(curve, float32(share), agent.lit)
		}

		r := n.Rect{X: x - tile/2, Y: y - tile/2, W: tile, H: tile}
		if agent.lit < 1 {
			i.StrokeDashed(r, i.line.Alpha(1-agent.lit), 16, 1)
		}
		if agent.lit > 0 {
			i.Fill(r, i.paper.Alpha(agent.lit), 16)
			i.Stroke(r, i.edge.Alpha(agent.lit), 16, 1)
		}
		logo := n.Rect{X: x - 14, Y: y - 14, W: 28, H: 28}
		i.Image(assets.ProviderMark(agent.entry.Config.Kind, i.d.theme.Tokens.Dark), logo, n.Contain)
		if agent.lit < 1 {
			i.Fill(logo, i.canvas.Alpha(.58*(1-agent.lit)), 0)
		}
		i.center(x, y-tile/2-17, n.Span{Text: agent.entry.Config.DisplayName, Size: 12, Color: i.muted})
	}
	lane := [4]n.Point{{X: hearthX, Y: feetY}, {X: hearthX, Y: feetY + 27}, {X: hearthX, Y: projectY - 27}, {X: hearthX, Y: projectY}}
	path := (&n.Path{}).MoveTo(hearthX, lane[0].Y).LineTo(hearthX, projectY).Cap(n.RoundCap)
	if any < 1 {
		i.StrokePath(path.Dash(0, 3, 6), 1.5, i.line.Alpha(1-any))
	}
	if any > 0 {
		i.StrokePath(path.Dash(0).Trim(0, any), 2, i.primary)
		_, share := math.Modf(float64(clock * .6))
		i.traveler(lane, float32(share), any)
	}

	// The box is as wide as its words in every language.
	tr := i.d.tr
	title, detail := n.Span{Text: tr.OnboardingAgentsProject(), Size: 14, Weight: 500, Color: i.ink}, n.Span{Text: tr.OnboardingAgentsProjectDescription(), Size: 12.5, Color: i.muted}
	titleWidth, _ := i.MeasureText(0, title)
	detailWidth, _ := i.MeasureText(0, detail)
	width := max(titleWidth, detailWidth) + 66
	left := hearthX - width/2
	i.box(n.Rect{X: left, Y: projectY, W: width, H: 64}, 12, i.edge)
	i.icon("Folder01Icon", left+17, projectY+32, 20, i.ink)
	i.write(left+49, projectY+22, title)
	i.write(left+49, projectY+43, detail)
}

// traveler draws a dot at a share of the way along a curve, as work under way.
func (i pictureInk) traveler(curve [4]n.Point, share, strength float32) {
	u := 1 - share
	a, b, c, d := u*u*u, 3*u*u*share, 3*u*share*share, share*share*share
	x := a*curve[0].X + b*curve[1].X + c*curve[2].X + d*curve[3].X
	y := a*curve[0].Y + b*curve[1].Y + c*curve[2].Y + d*curve[3].Y
	i.FillPath((&n.Path{}).Circle(x, y, 4), i.primary.Alpha(strength*min(1, 6*share, 6*u)))
}

// flow shows how work goes in Hearth, from the Project to the commit.
func (i pictureInk) flow() {
	const left, width, notes, notesWidth = 70, 290, 392, 212
	tr, code := i.d.tr, i.d.theme.CodeFont
	y := [4]float32{192, 336, 478, 680}
	for _, span := range [3][2]float32{{y[0] + 52, y[1]}, {y[1] + 46, y[2]}, {y[2] + 123, y[3]}} {
		i.StrokePath((&n.Path{}).MoveTo(112, span[0]+4).LineTo(112, span[1]-4).Cap(n.RoundCap).Dash(0, 3, 6), 1.5, i.line)
	}

	// This page adds the Project, so its step stands out.
	i.box(n.Rect{X: left, Y: y[0], W: width, H: 52}, 12, i.primary)
	i.icon("Folder01Icon", left+16, y[0]+26, 20, i.primary)
	i.write(left+48, y[0]+26, n.Span{Text: "Atlas", Size: 14, Weight: 500, Color: i.ink})
	i.write(left+width-50, y[0]+26, n.Span{Text: "main", Size: 12.5, Color: i.muted})

	i.box(n.Rect{X: left, Y: y[1], W: width, H: 46}, 14, i.edge)
	i.write(left+16, y[1]+23, n.Span{Text: tr.OnboardingFlowExample(), Size: 13.5, Color: i.ink})

	added, deleted := i.d.theme.Tokens.Color("git-added"), i.d.theme.Tokens.Color("git-deleted")
	diff := n.Rect{X: left, Y: y[2], W: width, H: 123}
	i.Clip(diff, 12, func() {
		i.Fill(diff, i.paper, 0)
		head := i.write(left+14, y[2]+17, n.Span{Text: "shortcuts.js", Size: 12.5, Color: i.ink})
		i.write(left+24+head, y[2]+17, n.Span{Text: "+2 ", Size: 12.5, Color: added}, n.Span{Text: "−1", Size: 12.5, Color: deleted})
		i.Fill(n.Rect{X: left, Y: y[2] + 34, W: width, H: 1}, i.edge, 0)
		for k, line := range []struct {
			text  string
			color n.Color
		}{{"  bind(window, {", i.ink}, {"-   k: null,", deleted}, {"+   k: openPalette,", added}, {"+   skipInputs: true,", added}} {
			top := y[2] + 35 + 22*float32(k)
			if k > 0 {
				i.Fill(n.Rect{X: left, Y: top, W: width, H: 22}, line.color.Alpha(.12), 0)
			}
			i.write(left+14, top+11, n.Span{Text: line.text, Font: code, Size: 12, Color: line.color})
		}
	})
	i.Stroke(diff, i.edge, 12, 1)

	i.box(n.Rect{X: left, Y: y[3], W: width, H: 52}, 12, i.edge)
	i.icon("GitCommitHorizontalIcon", left+16, y[3]+26, 20, i.ink)
	commit := n.Span{Text: tr.SourceControlCommit(), Size: 13, Color: i.ink}
	commitWidth, _ := i.MeasureText(0, commit)
	button := n.Rect{X: left + width - commitWidth - 36, Y: y[3] + 9, W: commitWidth + 28, H: 34}
	i.Clip(n.Rect{X: left, Y: y[3], W: button.X - left - 8, H: 52}, 0, func() {
		i.write(left+48, y[3]+26, n.Span{Text: tr.OnboardingFlowExampleCommit(), Size: 13.5, Color: i.ink})
	})
	// Outlined, so that nobody takes it for a button of this page.
	i.Stroke(button, i.line, 9, 1)
	i.write(button.X+14, y[3]+26, commit)

	i.note(notes, y[0]+6, notesWidth, tr.OnboardingFlowProject(), tr.OnboardingFlowProjectDescription())
	i.note(notes, y[1]+3, notesWidth, tr.OnboardingFlowTask(), tr.OnboardingFlowTaskDescription())
	i.note(notes, y[2]+40, notesWidth, tr.OnboardingFlowReview(), tr.OnboardingFlowReviewDescription())
	i.note(notes, y[3]+6, notesWidth, tr.OnboardingFlowCommit(), tr.OnboardingFlowCommitDescription())
}
