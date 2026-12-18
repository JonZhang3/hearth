package main

import (
	"encoding/json"
	"fmt"
	"math"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

type annotationToolbar struct {
	tool, shape, color, queued string
	width                      int
	moved, pickingColor        bool
	x, y                       float32
	shapes, widths             u.ContextMenuState
	bounds                     [4]float32
	liveWorld, canvasWorld     int
}

// Commands are ordered on the guest's UI connection and scoped to its isolated world.
func (d *desktop) annotationCommand(page *b.Page, world int, expression string) {
	if page == nil || world == 0 {
		return
	}
	d.browser.agentCall++
	msg, _ := json.Marshal(map[string]any{"id": d.browser.agentCall, "method": "Runtime.evaluate", "params": map[string]any{"contextId": world, "expression": expression}})
	page.Send(b.AutomationCommand, string(msg), 0)
}

func (d *desktop) brushCommand(s *browserAnnotationSession, action string) {
	if s.canvas != nil && s.showCanvas {
		t := &s.toolbar
		d.annotationCommand(s.canvas.guest.page, s.canvas.world, fmt.Sprintf("hearthAnnotation.brush(%q,%q,%d)", action, t.color, t.width))
	}
}

func (d *desktop) chooseAnnotationTool(p *browserPage, s *browserAnnotationSession, tool string) {
	t := &s.toolbar
	if tool == "select" && s.navigated {
		tool = "objects"
	}
	t.tool = tool
	if s.busy {
		t.queued = tool
		return
	}
	if tool != "select" && s.showCanvas {
		d.brushCommand(s, tool)
	} else {
		d.switchAnnotationTool(p, s, tool)
	}
	d.window.Invalidate()
}

func (d *desktop) browserAnnotationToolbar(ctx *n.Context, p *browserPage, viewport n.Rect) {
	s := p.annotation
	t, tr := &s.toolbar, d.tr
	drawing := t.tool != "select"
	if !drawing {
		t.pickingColor = false
		t.widths.Open = false
	}
	const gap, bridgeWidth, padding, edge = 2, 9, 4, 6
	sendLabel := tr.ChatSendShort()
	sendWidth := float32(math.Ceil(float64(d.theme.SmallButtonLabelWidth(ctx, sendLabel))))
	size := float32(30)
	var pending []terminalAnnotation
	if list := d.terminalAnnotations[s.terminal]; s.terminal != "" && list != nil {
		pending = list.items
	}
	if viewport.W > 0 {
		// Reserve room for all seven tools, the close button, and the text label.
		fixedWidth := sendWidth + 4*padding + 7*gap + bridgeWidth + 2*edge
		size = max(22, min(size, float32(math.Floor(float64((viewport.W-fixedWidth)/8)))))
	}
	h := size + 2*padding
	// The send slot remains visible in both selection and drawing modes.
	compactWidth := 5*size + sendWidth + 2*padding + 5*gap
	fullOptionsWidth := 2 * (size + gap)
	targetOptionsWidth := float32(0)
	if drawing {
		targetOptionsWidth = fullOptionsWidth
	}

	group := n.Row(ctx.Key("annotation-toolbar")).Absolute().Height(h).Gap(bridgeWidth).
		AlignItems(n.Center).Role(n.RoleToolbar).Label(tr.AnnotationDraw())
	optionsWidth := targetOptionsWidth
	initialized := n.Local(group, "width-initialized", func() bool { return false })
	if !*initialized || ctx.Preferences().ReduceMotion {
		group.Jump("options-width", targetOptionsWidth)
		*initialized = true
	} else {
		optionsWidth = group.AnimateTo("options-width", targetOptionsWidth, d.theme.Tokens.Animation("motion-base", "easing-standard"))
	}
	barWidth := compactWidth + optionsWidth
	w := barWidth + bridgeWidth + h
	compactGroupWidth := compactWidth + bridgeWidth + h
	fullGroupWidth := compactGroupWidth + fullOptionsWidth
	spanX, spanY := max(0, viewport.W-w-12), max(0, viewport.H-h-12)
	// Keep the primary tools under the pointer as brush settings appear.
	x := max(6, min((viewport.W-compactGroupWidth)/2, viewport.W-fullGroupWidth-6))
	y := max(6, viewport.H-h-16)
	if t.moved {
		x = 6 + t.x*spanX
		y = 6 + t.y*spanY
	}
	group.Width(w).Left(x).Top(y)
	dockTop, dockBottom := y, y+h
	if len(pending) > 0 {
		// The annotations float above the toolbar, or below it near the top.
		const chipGap = 6
		chipY, above := y-chipGap-annotationChipHeight, true
		if chipY < edge {
			chipY, above = y+h+chipGap, false
		}
		dockTop, dockBottom = min(dockTop, chipY), max(dockBottom, chipY+annotationChipHeight)
		n.Box(ctx.Key("pending-annotations")).Absolute().Left(x).Top(chipY).Radius(u.RadiusLG).
			Background(d.theme.Tokens.Color("popover")).Children(func() {
			d.terminalAnnotationChip(ctx.Key("pending-chip"), s.terminal, above)
		})
	}
	if viewport.W > 0 && viewport.H > 0 && !s.busy && optionsWidth == targetOptionsWidth {
		bounds := [4]float32{x / viewport.W, dockTop / viewport.H, (x + w) / viewport.W, dockBottom / viewport.H}
		cw := 0
		if s.canvas != nil {
			cw = s.canvas.world
		}
		if bounds != t.bounds || t.liveWorld != s.world || t.canvasWorld != cw {
			raw, _ := json.Marshal(bounds)
			expr := "hearthAnnotation.setDock(" + string(raw) + ")"
			if !s.navigated {
				d.annotationCommand(p.page, s.world, expr)
			}
			if cw != 0 {
				d.annotationCommand(s.canvas.guest.page, cw, expr)
			}
			t.bounds, t.liveWorld, t.canvasWorld = bounds, s.world, cw
		}
	}

	button := func(key, label, icon string, selected bool) n.Element {
		c := ctx.Key(key)
		el := d.theme.Button(c, u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Selected: selected, Size: "icon-sm", Children: func() {
			switch key {
			case "color":
				n.Box(c).Size(16, 16).Radius(16 / 2.0).Background(n.Hex(t.color))
			case "width":
				n.Box(c).Size(16, float32(t.width)).Radius(min(16, float32(t.width)) / 2).Background(d.theme.Tokens.Color("foreground"))
			default:
				n.Icon(c, icons.Get(icon, false)).Size(16, 16)
			}
		}}).Size(size, size)
		d.theme.Tooltip(c, el, label)
		return el
	}
	group.Children(func() {
		palette := d.theme.Tokens
		// Absolute siblings paint after in-flow controls unless explicitly lowered.
		surface := n.Box(ctx.Key("surface")).Absolute().Left(0).Top(0).Size(w, h).ZIndex(-1).
			IgnoreInput(true).AccessHidden(true)
		surface.Draw(func(p *n.Painter, r n.Rect) {
			path := annotationToolbarOutline(r, barWidth)
			p.FillPath(&path, palette.Color("popover"))
		})
		n.Box(ctx.Key("outline")).Absolute().Left(0).Top(0).Size(w, h).ZIndex(1).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
			path := annotationToolbarOutline(r, barWidth)
			p.StrokePath(&path, 1, palette.Color("edge"))
		})
		bar := n.Row(ctx.Key("tools")).Size(barWidth, h).Shrink(0).Padding(padding).Gap(gap).AlignItems(n.Center)
		bar.Children(func() {
			g := button("grip", tr.AnnotationMoveToolbar(), "DragDropVerticalIcon", false).Cursor(n.CursorGrab)
			dx, dy, down := g.Dragged()
			if down {
				g.Cursor(n.CursorGrabbing)
			}
			if g.Focused() {
				for _, k := range []struct {
					key  n.Key
					x, y float32
				}{{n.KeyLeft, -12, 0}, {n.KeyRight, 12, 0}, {n.KeyUp, 0, -12}, {n.KeyDown, 0, 12}} {
					if ctx.KeyDown(k.key) {
						dx += k.x
						dy += k.y
						down = true
					}
				}
			}
			if down && (dx != 0 || dy != 0) {
				t.moved = true
				t.x = max(0, min(1, (x+dx-6)/max(1, spanX)))
				t.y = max(0, min(1, (y+dy-6)/max(1, spanY)))
				ctx.Invalidate()
			}

			if button("select", tr.AnnotationSelect(), "CursorMagicSelection04Icon", !drawing).Clicked() {
				d.chooseAnnotationTool(p, s, "select")
			}
			if button("pen", tr.AnnotationPen(), "PaintBrush01Icon", t.tool == "pen").Clicked() {
				d.chooseAnnotationTool(p, s, "pen")
			}
			shapes := []u.ContextMenuAction{{ID: "line", Label: tr.AnnotationLine(), Icon: "MinusSignIcon"}, {ID: "arrow", Label: tr.AnnotationArrow(), Icon: "ArrowUpRight01Icon"}, {ID: "rect", Label: tr.AnnotationRect(), Icon: "SquareIcon"}, {ID: "ellipse", Label: tr.AnnotationEllipse(), Icon: "CircleIcon"}, {ID: "step", Label: tr.AnnotationStep(), Icon: "OneCircleIcon"}}
			icon := shapes[2].Icon
			for _, shape := range shapes {
				if shape.ID == t.shape {
					icon = shape.Icon
				}
			}
			shape := button("shape", tr.AnnotationShape(), icon, t.tool == t.shape)
			if shape.Clicked() && t.tool != t.shape {
				d.chooseAnnotationTool(p, s, t.shape)
			} else if id := d.theme.ContextMenu(ctx.Key("shape-menu"), &t.shapes, shape, shapes); id != "" {
				t.shape = id
				d.chooseAnnotationTool(p, s, id)
			}
			if button("text", tr.AnnotationText(), "TextIcon", t.tool == "text").Clicked() {
				d.chooseAnnotationTool(p, s, "text")
			}
			n.Row(ctx.Key("trailing")).Height(size).Shrink(0).AlignItems(n.Center).Children(func() {
				if optionsWidth > 0 {
					n.Box(ctx.Key("options")).Size(optionsWidth, size).Shrink(0).Clip().
						IgnoreInput(!drawing).AccessHidden(!drawing).Children(func() {
						n.Row(ctx).Absolute().Left(0).Top(0).Size(fullOptionsWidth, size).Gap(gap).Children(func() {
							color := button("color", tr.AnnotationColor(), "", false)
							if color.Clicked() {
								t.pickingColor = !t.pickingColor
							}
							d.colorPickerPopover(ctx, color, &t.pickingColor, tr.AnnotationColor(), t.color, func(value string) {
								t.color = value
								d.brushCommand(s, t.tool)
							}, nil)
							width := button("width", tr.AnnotationWidth(), "", false)
							var widths []u.ContextMenuAction
							for _, option := range []struct {
								value int
								label string
							}{{2, tr.AnnotationWidthThin()}, {4, tr.AnnotationWidthMedium()}, {8, tr.AnnotationWidthThick()}, {12, tr.AnnotationWidthExtraThick()}} {
								checked := option.value == t.width
								widths = append(widths, u.ContextMenuAction{
									ID: fmt.Sprint(option.value), Label: option.label, Checked: &checked,
									RenderIcon: func(c *n.Context) {
										n.Box(c).Size(16, 16).Shrink(0).Center().AccessHidden(true).Children(func() {
											n.Box(c).Size(16, float32(option.value)).Radius(min(16, float32(option.value)) / 2).
												Background(d.theme.Tokens.Color("foreground"))
										})
									},
								})
							}
							if id := d.theme.ContextMenu(ctx.Key("width-menu"), &t.widths, width, widths); id != "" {
								_, _ = fmt.Sscan(id, &t.width)
								d.brushCommand(s, t.tool)
							}
						})
					})
				}
				view := d.annotationOwner(s, false)
				canSend := view != nil && !s.busy && !composerSubmitBlocked(view) && view.presentedDraft().hasSendableContent()
				if s.terminal != "" {
					canSend = len(pending) > 0 && !s.busy && !d.terminalAnnotationsSending(s.terminal)
				}
				send := d.theme.Button(ctx.Key("send"), u.ButtonOptions{
					Label: sendLabel, Variant: u.ButtonDefault, Size: "xs", Disabled: !canSend,
				}).Width(sendWidth).Shrink(0)
				if send.Clicked() && canSend {
					if s.terminal != "" {
						d.sendTerminalAnnotations(p, s.terminal)
					} else {
						d.sendChat(view)
					}
				}
			})
		})
		closeCtx := ctx.Key("close")
		// The toolbar path already paints the shared surface behind this button.
		close := d.theme.Button(closeCtx, u.ButtonOptions{
			Label: tr.CommonClose(), Variant: u.ButtonGhost, Size: "icon-sm",
			Children: func() { n.Icon(closeCtx, icons.Get("Cancel01Icon", false)).Size(16, 16) },
		}).Size(h, h).Radius(h / 2).Shrink(0).TextColor(palette.Color("secondary-foreground"))
		if d.theme.Tooltip(closeCtx, close, tr.CommonClose()).Clicked() {
			d.closeAnnotation(p)
			ctx.Invalidate()
		}
	})
}

// annotationToolbarOutline traces the outside edge once, with no border across the join.
func annotationToolbarOutline(bounds n.Rect, barWidth float32) n.Path {
	x, top := bounds.X, bounds.Y
	bottom := top + bounds.H
	radius := min(u.RadiusLG, bounds.H/2)
	// Cubic control points approximate the circular corners used by Radius.
	cornerInset := radius * (1 - 0.55228475)
	barEnd := x + barWidth
	circleRadius := float64(bounds.H / 2)
	cx, cy := bounds.X+bounds.W-float32(circleRadius), top+float32(circleRadius)
	const joinHeight, neckHeight = 10, 4
	barJoinHeight := min(joinHeight, cy-top-radius)
	angle := math.Asin(joinHeight / circleRadius)
	joinX := cx - float32(circleRadius*math.Cos(angle))
	midX := (barEnd + joinX) / 2

	var path n.Path
	path.MoveTo(x+radius, top).
		LineTo(barEnd-radius, top).
		CubeTo(barEnd-cornerInset, top, barEnd, top+cornerInset, barEnd, top+radius).
		LineTo(barEnd, cy-barJoinHeight).
		CubeTo(barEnd, cy-neckHeight, midX, cy-neckHeight, joinX, cy-joinHeight)

	// Trace the button circle from the upper to the lower shoulder.
	angles := [...]float64{-math.Pi + angle, -math.Pi / 2, 0, math.Pi / 2, math.Pi - angle}
	for i := 1; i < len(angles); i++ {
		start, end := angles[i-1], angles[i]
		sinStart, cosStart := math.Sincos(start)
		sinEnd, cosEnd := math.Sincos(end)
		handle := 4.0 / 3 * math.Tan((end-start)/4)
		path.CubeTo(
			cx+float32(circleRadius*(cosStart-handle*sinStart)), cy+float32(circleRadius*(sinStart+handle*cosStart)),
			cx+float32(circleRadius*(cosEnd+handle*sinEnd)), cy+float32(circleRadius*(sinEnd-handle*cosEnd)),
			cx+float32(circleRadius*cosEnd), cy+float32(circleRadius*sinEnd),
		)
	}
	path.CubeTo(midX, cy+neckHeight, barEnd, cy+neckHeight, barEnd, cy+barJoinHeight).
		LineTo(barEnd, bottom-radius).
		CubeTo(barEnd, bottom-cornerInset, barEnd-cornerInset, bottom, barEnd-radius, bottom).
		LineTo(x+radius, bottom).
		CubeTo(x+cornerInset, bottom, x, bottom-cornerInset, x, bottom-radius).
		LineTo(x, top+radius).
		CubeTo(x, top+cornerInset, x+cornerInset, top, x+radius, top).Close()
	return path
}
