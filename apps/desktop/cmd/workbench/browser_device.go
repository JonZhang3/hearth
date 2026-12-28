package main

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	browserDeviceMode = c.BrowserViewportModeDevice
	browserDeviceMin  = c.BrowserViewportMinSize
	browserDeviceMax  = c.BrowserViewportMaxSize
	deviceGutter      = 12
	browserZoomMin    = .25
	browserZoomMax    = 5
)

var browserDevicePresets = [...]struct {
	id, label     string
	width, height int
}{
	{"4k", "4K", 3840, 2160},
	{"qhd", "QHD", 2560, 1440},
	{"full-hd", "Full HD", 1920, 1080},
	{"laptop", "", 1440, 900},
	{"surface-pro-7", "Surface Pro 7", 912, 1368},
	{"ipad-pro-11", "iPad Pro 11″", 834, 1194},
	{"ipad-air", "iPad Air", 820, 1180},
	{"ipad-mini", "iPad Mini", 768, 1024},
	{"iphone-15-pro-max", "iPhone 15 Pro Max", 430, 932},
	{"iphone-15-pro", "iPhone 15 Pro", 393, 852},
	{"pixel-8", "Pixel 8", 412, 915},
	{"galaxy-s23", "Galaxy S23", 360, 780},
	{"iphone-se", "iPhone SE", 375, 667},
}

type browserDeviceState struct {
	menu, zoomMenu u.ContextMenuState
	areaW, areaH   float32
	pageZoom       float64
	// interfaceZoom is the zoom of the window that shows the page, 0 before one has.
	interfaceZoom  float64
	ready, reapply bool
	retried        bool
	call           int
	applied, sent  b.ViewportMetrics
	timer          *time.Timer
}

var browserDeviceScales = [...]int{50, 75, 100, 125, 150, 200}

func (s *browserDeviceState) resetGuest() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.call, s.ready, s.reapply, s.retried = 0, false, false, false
	s.pageZoom = 0
	s.applied, s.sent = b.ViewportMetrics{}, b.ViewportMetrics{}
}

func validBrowserDeviceSize(size int) bool {
	return size >= browserDeviceMin && size <= browserDeviceMax
}

func restoreBrowserViewport(v c.BrowserViewport) c.BrowserViewport {
	if v.Mode != browserDeviceMode {
		v.Mode = "fill"
	}
	if !validBrowserDeviceSize(v.Width) || !validBrowserDeviceSize(v.Height) {
		return c.BrowserViewport{Mode: "fill"}
	}
	if !slices.Contains(browserDeviceScales[:], v.ScalePercent) {
		v.ScalePercent = 0
	}
	for _, preset := range browserDevicePresets {
		if v.PresetID == preset.id {
			return v
		}
	}
	v.PresetID = ""
	return v
}

func (d *desktop) toggleBrowserDeviceToolbar(page *browserPage) {
	v := page.tab.Viewport
	if v.Mode == browserDeviceMode {
		v.Mode = "fill"
		page.device.menu.Open = false
		page.device.zoomMenu.Open = false
	} else {
		v.Mode = browserDeviceMode
		if v.Width == 0 || v.Height == 0 {
			v.Width = min(browserDeviceMax, max(browserDeviceMin, int(page.device.areaW)))
			v.Height = min(browserDeviceMax, max(browserDeviceMin, int(page.device.areaH)))
		}
	}
	d.setBrowserViewport(page, v, true)
}

func (d *desktop) setBrowserViewport(page *browserPage, v c.BrowserViewport, save bool) {
	if v == page.tab.Viewport {
		return
	}
	page.tab.Viewport = v
	if save {
		d.saveBrowserSoon(page)
	}
	if page.visible && page.device.ready {
		page.syncPageZoom(false)
	}
	d.syncBrowserDevice(page)
	d.window.Invalidate()
}

func (d *desktop) selectBrowserDevicePreset(page *browserPage, id string) {
	v := page.tab.Viewport
	if id == "responsive" {
		v.PresetID = ""
	}
	for _, preset := range browserDevicePresets {
		if id == preset.id {
			v.PresetID, v.Width, v.Height = preset.id, preset.width, preset.height
			break
		}
	}
	if v == page.tab.Viewport {
		return
	}
	// Let the page lay out at the new viewport's full CSS dimensions.
	page.tab.Zoom, v.ScalePercent = 1, 0
	d.setBrowserViewport(page, v, true)
}

func browserDeviceMetrics(v c.BrowserViewport, areaW, areaH float32) b.ViewportMetrics {
	if v.Mode != browserDeviceMode || areaW <= 2*deviceGutter || areaH <= 2*deviceGutter {
		return b.ViewportMetrics{}
	}
	scale := min(1, float64(areaW-2*deviceGutter)/float64(v.Width), float64(areaH-2*deviceGutter)/float64(v.Height))
	return b.ViewportMetrics{Width: v.Width, Height: v.Height, Scale: scale}
}

// The guest's compositor scale can change independently of the fitted frame
// and Chromium's page zoom, which affects the page's CSS viewport.
func (p *browserPage) browserDeviceRenderMetrics() b.ViewportMetrics {
	s := &p.device
	metrics := browserDeviceMetrics(p.tab.Viewport, s.areaW, s.areaH)
	if percent := p.tab.Viewport.ScalePercent; percent > 0 && metrics.Width > 0 {
		metrics.Scale = float64(percent) / 100
	}
	return metrics
}

// surfaceZoom is how many units of the page's view one unit of the interface
// covers. A native view, as on macOS, lays its page out in the window's DIPs, so
// the page has to zoom with the interface. An offscreen page is drawn into the
// zoomed interface and needs nothing.
func (p *browserPage) surfaceZoom() float64 {
	if p.page == nil || p.page.Surface == nil || p.device.interfaceZoom == 0 {
		return 1
	}
	return p.device.interfaceZoom
}

// syncInterfaceZoom keeps the page in step with the zoom of its window.
func (p *browserPage) syncInterfaceZoom(zoom float32) {
	if p.device.interfaceZoom == float64(zoom) {
		return
	}
	p.device.interfaceZoom = float64(zoom)
	p.syncPageZoom(false)
	if s := p.annotation; s != nil && s.canvas != nil && s.canvas.guest != nil && s.canvas.guest.page != nil {
		s.canvas.guest.page.Send(b.Zoom, "", s.capturedTab.Zoom*p.surfaceZoom())
	}
}

func (p *browserPage) syncPageZoom(force bool) {
	if p.page == nil {
		return
	}
	zoom := p.tab.Zoom
	if p.tab.Viewport.Mode != browserDeviceMode {
		// A device keeps its own layout size; its metrics scale it instead.
		zoom *= p.surfaceZoom()
	}
	if force || p.device.pageZoom != zoom {
		if p.device.pageZoom != zoom {
			p.clearBrowserPointer()
		}
		p.device.pageZoom = zoom
		p.page.Send(b.Zoom, "", zoom)
	}
}

// Unmounted tabs retain a usable guest surface without taking window focus.
func (p *browserPage) updateBrowserAgentSurface() {
	zoom := float32(p.surfaceZoom())
	width, height := int(p.device.areaW*zoom), int(p.device.areaH*zoom)
	if width < 1 || height < 1 {
		width, height = 1024, 768
	}
	p.page.Send(b.BackgroundSurface, fmt.Sprintf("%d %d", width, height), 0)
}

func (p *browserPage) browserDeviceUpdate() (b.ViewportMetrics, bool) {
	metrics := p.browserDeviceRenderMetrics()
	if p.tab.Viewport.Mode == browserDeviceMode && (!p.visible || metrics.Width == 0) {
		if p.agentOwner == "" {
			return metrics, false
		}
		if metrics.Width == 0 {
			metrics = b.ViewportMetrics{Width: p.tab.Viewport.Width, Height: p.tab.Viewport.Height, Scale: 1}
		}
	}
	metrics.Scale *= p.surfaceZoom()
	return metrics, p.device.reapply || metrics != p.device.applied
}

func (d *desktop) syncBrowserDevice(page *browserPage) {
	s := &page.device
	if page.page == nil || !s.ready || s.call != 0 {
		return
	}
	if _, changed := page.browserDeviceUpdate(); !changed {
		return
	}
	d.browser.agentCall++
	id := d.browser.agentCall
	s.call = id
	// Let the current frame finish positioning the embedded view before CEF
	// sends the corresponding renderer update.
	go mygo.RunOnMain(func() {
		if s.call != id {
			return
		}
		metrics, changed := page.browserDeviceUpdate()
		if !changed {
			s.call = 0
			return
		}
		if s.sent != metrics {
			s.retried = false
		}
		s.sent = metrics
		s.timer = time.AfterFunc(1500*time.Millisecond, func() {
			mygo.RunOnMain(func() { d.finishBrowserDeviceRequest(page, id, false) })
		})
		page.page.SetViewport(id, metrics)
	})
}

func (d *desktop) finishBrowserDeviceRequest(page *browserPage, id int, success bool) {
	s := &page.device
	if id == 0 || id != s.call {
		return
	}
	s.timer.Stop()
	s.timer = nil
	s.call = 0
	if success {
		s.applied = s.sent
		s.reapply, s.retried = false, false
		d.syncBrowserDevice(page)
		return
	}
	s.reapply = true
	if desired, _ := page.browserDeviceUpdate(); desired != s.sent || !s.retried {
		// The request may have arrived despite the error. Reconcile the latest
		// desired state, including a clear, before treating the preview as failed.
		s.retried = true
		d.syncBrowserDevice(page)
		return
	}
	log.Printf("Browser device viewport request failed (layout %dx%d)", s.sent.Width, s.sent.Height)
	if s.sent.Width == 0 {
		// A clear can fail if Chromium is closing or its renderer has gone away.
		// Reapply the current preference the next time the page reports ready.
		s.ready = false
		if page.tab.Viewport.Mode == browserDeviceMode {
			d.toggleBrowserDeviceToolbar(page)
		}
	} else {
		// The timed-out request may still reach Chromium. Queue a clear even
		// when we have not received an acknowledgement for the override.
		if page.tab.Viewport.Mode == browserDeviceMode {
			d.toggleBrowserDeviceToolbar(page)
		}
		d.syncBrowserDevice(page)
	}
	if d.toasts != nil {
		d.toasts.Show(u.ToastError, d.tr.BrowserViewportFailed(), u.ToastOptions{})
	}
	d.window.Invalidate()
}

func (d *desktop) browserDeviceToolbar(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	v := page.tab.Viewport
	s := &page.device
	metrics := page.browserDeviceRenderMetrics()
	const iconButtonWidth = 28
	compact := s.areaW < 600
	fieldWidth, gap, padding := float32(76), float32(4), float32(8)
	selectorPadding, chevron := float32(12), float32(14)
	if compact {
		digits, _ := ctx.MeasureText(0, n.Span{Text: "8888", Font: t.UIFont, Size: t.UIFontSize})
		fieldWidth = float32(math.Ceil(float64(digits))) + 28
		gap, padding, selectorPadding, chevron = 3, 6, 4, 12
	}
	percentWidth, _ := ctx.MeasureText(0, n.Span{Text: "888%", Font: t.UIFont, Size: t.UIFontSize, Weight: 500})
	timesWidth, _ := ctx.MeasureText(0, n.Span{Text: "×", Font: t.UIFont, Size: t.UIFontSize})
	controlsWidth := 2*fieldWidth + iconButtonWidth + percentWidth + chevron + 2*selectorPadding + 4 + timesWidth + 4*gap
	presetWidth := s.areaW - controlsWidth - iconButtonWidth - 2*(padding+gap)
	if !compact {
		presetWidth = (s.areaW - controlsWidth - 2*(padding+gap)) / 2
	}
	twoRows := presetWidth < 2*selectorPadding+chevron+4
	if twoRows {
		presetWidth = s.areaW - iconButtonWidth - 2*padding - gap
	}
	toolbar := n.Grid(ctx).FillWidth().Shrink(0).Gap(gap).Padding(4, padding).
		AlignItems(n.Center).Background(t.Tokens.Color("raised"))
	toolbar.ColumnTracks(n.Fr(1), n.FitContent(), n.Fr(1))
	if compact {
		toolbar.ColumnTracks(n.Fr(1), n.FitContent(), n.FitContent())
	}
	if twoRows {
		toolbar.ColumnTracks(n.Fr(1), n.FitContent())
	}
	toolbar.Children(func() {
		label := tr.BrowserResponsive()
		checked := v.PresetID == ""
		actions := []u.ContextMenuAction{{ID: "responsive", Label: label, Checked: &checked}}
		for _, preset := range browserDevicePresets {
			title := preset.label
			if preset.id == "laptop" {
				title = tr.BrowserDeviceLaptop()
			}
			selected := v.PresetID == preset.id
			if selected {
				label = title
			}
			actions = append(actions, u.ContextMenuAction{ID: preset.id, Label: title, Checked: &selected})
		}
		var presetText n.Element
		showPresetName := twoRows || presetWidth >= 2*selectorPadding+chevron+20
		trigger := t.Button(ctx.Key("preset"), u.ButtonOptions{
			Label: label, Size: "sm", Variant: u.ButtonOutline, Popup: n.PopupMenu, Expanded: s.menu.Open,
			Children: func() {
				n.Row(ctx).MinWidth(0).Shrink(1).Gap(4).AlignItems(n.Center).Children(func() {
					if showPresetName {
						presetText = n.Text(ctx, label).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").FontSize(t.UIFontSize)
					}
					n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(chevron, chevron).Shrink(0).AccessHidden(true)
				})
			},
		}).MinWidth(0).MaxWidth(max(24, presetWidth)).PaddingX(selectorPadding).ColumnStart(1).RowStart(1).JustifySelf(n.Start)
		t.TooltipWithOptions(ctx.Key("preset-tooltip"), trigger, label, u.TooltipOptions{Side: n.AnchorBottom, Hidden: s.menu.Open || (showPresetName && !presetText.Truncated())})
		if action := t.ContextMenu(ctx, &s.menu, trigger, actions); action != "" {
			d.selectBrowserDevicePreset(page, action)
		}
		controls := n.Row(ctx.Key("preview-controls")).Gap(gap).AlignItems(n.Center).JustifySelf(n.Center).
			ColumnStart(2).RowStart(1)
		if twoRows {
			controls.ColumnStart(1).ColumnSpan(2).RowStart(2).FillWidth().Justify(n.Center).Wrap()
		}
		controls.Children(func() {
			d.browserDeviceSizeInput(ctx.Key("width"), page, true, tr.BrowserViewportWidth(), fieldWidth, compact)
			n.Text(ctx, "×").FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
			d.browserDeviceSizeInput(ctx.Key("height"), page, false, tr.BrowserViewportHeight(), fieldWidth, compact)
			if d.browserButton(ctx.Key("rotate"), tr.BrowserRotateViewport(), "ScreenRotationIcon", false) {
				next := page.tab.Viewport
				next.Width, next.Height = next.Height, next.Width
				d.setBrowserViewport(page, next, true)
			}
			d.browserDeviceScaleMenu(ctx.Key("scale"), page, metrics, selectorPadding, chevron)
		})
		closeButton := n.Box(ctx.Key("close")).ColumnStart(3).RowStart(1).JustifySelf(n.End)
		if twoRows {
			closeButton.ColumnStart(2)
		}
		closeButton.Children(func() {
			if d.browserButton(ctx.Key("close"), tr.BrowserHideDeviceToolbar(), "Cancel01Icon", false) {
				d.toggleBrowserDeviceToolbar(page)
			}
		})
	})
	n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(t.Tokens.Color("edge"))
}

func (d *desktop) browserDeviceScaleMenu(ctx *n.Context, page *browserPage, metrics b.ViewportMetrics, padding, chevron float32) {
	t, tr := d.theme, d.tr
	menu := &page.device.zoomMenu
	menu.FitContent, menu.MinWidth = true, 136
	selected := page.tab.Viewport.ScalePercent
	display := 100
	if metrics.Scale > 0 {
		display = max(1, int(math.Round(100*metrics.Scale)))
	}
	percent := fmt.Sprintf("%d%%", display)
	trigger := t.Button(ctx.Key("trigger"), u.ButtonOptions{
		Label: tr.BrowserPreviewScale(percent), Size: "sm", Variant: u.ButtonGhost,
		Popup: n.PopupMenu, Expanded: menu.Open,
		Children: func() {
			n.Row(ctx).Gap(4).AlignItems(n.Center).Children(func() {
				n.Text(ctx, percent).FontSize(t.UIFontSize).FontFeatures("tnum")
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(chevron, chevron).AccessHidden(true)
			})
		},
	}).PaddingX(padding).Shrink(0)
	fit := selected == 0
	actions := []u.ContextMenuAction{{ID: "0", Label: tr.BrowserPreviewFit(), Checked: &fit}}
	for _, scale := range browserDeviceScales {
		checked := scale == selected
		actions = append(actions, u.ContextMenuAction{ID: strconv.Itoa(scale), Label: fmt.Sprintf("%d%%", scale), Checked: &checked})
	}
	if action := t.ContextMenu(ctx, menu, trigger, actions); action != "" {
		v := page.tab.Viewport
		v.ScalePercent, _ = strconv.Atoi(action)
		d.setBrowserViewport(page, v, true)
	}
}

func (d *desktop) browserDeviceSizeInput(ctx *n.Context, page *browserPage, horizontal bool, label string, width float32, compact bool) {
	value := page.tab.Viewport.Height
	if horizontal {
		value = page.tab.Viewport.Width
	}
	field := n.Box(ctx).Width(width).Shrink(0)
	draft := n.Local(field, "draft", func() string { return strconv.Itoa(value) })
	previous := n.Local(field, "value", func() int { return value })
	if *previous != value {
		*draft, *previous = strconv.Itoa(value), value
	}
	field.Children(func() {
		input := d.theme.NumberInput(ctx, draft, u.NumberFieldOptions{
			FieldOptions: u.FieldOptions{Label: label}, Min: browserDeviceMin, Max: browserDeviceMax, Step: 1, Compact: compact,
		}).Height(28).FontSize(d.theme.UIFontSize).FontFeatures("tnum")
		if input.Shortcut(0, n.KeyEscape) {
			*draft = strconv.Itoa(value)
			return
		}
		if input.Submitted() || input.FocusLeft() {
			size, err := strconv.Atoi(strings.TrimSpace(*draft))
			if err != nil || !validBrowserDeviceSize(size) {
				*draft = strconv.Itoa(value)
				return
			}
			*draft = strconv.Itoa(size)
			if size != value {
				d.resizeBrowserDevice(page, horizontal, size, true)
			}
		}
	})
}

func (d *desktop) resizeBrowserDevice(page *browserPage, horizontal bool, size int, save bool) {
	v := page.tab.Viewport
	if horizontal {
		v.Width = size
	} else {
		v.Height = size
	}
	v.PresetID = ""
	d.setBrowserViewport(page, v, save)
}

func (d *desktop) browserDeviceArea(ctx *n.Context, page *browserPage, viewport n.Element, active bool, content func()) {
	s := &page.device
	bounds := viewport.LayoutBounds()
	if bounds.W != s.areaW || bounds.H != s.areaH {
		s.areaW, s.areaH = bounds.W, bounds.H
		ctx.AnimationFrame()
	}
	metrics := browserDeviceMetrics(page.tab.Viewport, s.areaW, s.areaH)
	w, h := s.areaW, s.areaH
	if metrics.Width > 0 {
		w = float32(math.Ceil(float64(metrics.Width) * metrics.Scale))
		h = float32(math.Ceil(float64(metrics.Height) * metrics.Scale))
		viewport.Background(d.theme.Tokens.Color("well"))
	}
	x, y := (s.areaW-w)/2, (s.areaH-h)/2
	frame := n.Box(ctx.Key("preview-frame")).Absolute()
	if metrics.Width > 0 {
		frame.Left(x).Top(y).Size(w, h)
	} else {
		// The area's size is last frame's. Without an emulated device the page
		// fills the area in this layout, so a viewport that just resized, such as
		// when another view's Sidebar appears, never shows a stale-width frame.
		frame.Fill()
	}
	frame.Children(func() {
		content()
		if active && page.annotation != nil {
			d.browserAnnotationToolbar(ctx.Key("annotation-toolbar"), page, frame.Bounds())
		}
	})
	if metrics.Width > 0 && page.tab.Viewport.PresetID == "" {
		const corner = deviceGutter
		inset := min(w/2, corner/2)
		d.browserDeviceHandle(ctx.Key("left"), page, metrics, n.Rect{X: x - 8, Y: y, W: 8, H: h}, -1, false)
		d.browserDeviceHandle(ctx.Key("right"), page, metrics, n.Rect{X: x + w, Y: y, W: 8, H: h}, 1, false)
		d.browserDeviceHandle(ctx.Key("bottom"), page, metrics, n.Rect{X: x + inset, Y: y + h, W: w - 2*inset, H: 8}, 0, true)
		d.browserDeviceHandle(ctx.Key("bottom-left"), page, metrics, n.Rect{X: x + inset - corner, Y: y + h, W: corner, H: corner}, -1, true)
		d.browserDeviceHandle(ctx.Key("bottom-right"), page, metrics, n.Rect{X: x + w - inset, Y: y + h, W: corner, H: corner}, 1, true)
	}
	d.syncBrowserDevice(page)
}

func (d *desktop) browserDeviceHandle(ctx *n.Context, page *browserPage, metrics b.ViewportMetrics, bounds n.Rect, directionX int, resizeHeight bool) {
	resizeWidth := directionX != 0
	corner := resizeWidth && resizeHeight
	size, label, axis, cursor := metrics.Height, d.tr.BrowserViewportHeight(), n.Horizontal, n.CursorResizeRow
	if resizeWidth {
		size, label, axis, cursor = metrics.Width, d.tr.BrowserViewportWidth(), n.Vertical, n.CursorResizeColumn
	}
	if corner {
		label, cursor = d.tr.BrowserResizeViewportBottomRight(), n.CursorResizeNWSE
		if directionX < 0 {
			label, cursor = d.tr.BrowserResizeViewportBottomLeft(), n.CursorResizeNESW
		}
	}
	handle := n.Box(ctx).Absolute().Left(bounds.X).Top(bounds.Y).Size(bounds.W, bounds.H).ZIndex(1).
		Role(n.RoleSeparator).Label(label).Focusable().Cursor(cursor)
	if !corner {
		handle.Orientation(axis).Range(browserDeviceMin, browserDeviceMax, float64(size))
	}
	type dragState struct {
		active, changed      bool
		width, height, scale float64
	}
	drag := n.Local(handle, "drag", func() dragState { return dragState{} })
	if dx, dy, down := handle.Dragged(); down {
		v := page.tab.Viewport
		if !drag.active {
			drag.active, drag.scale = true, metrics.Scale
			drag.width, drag.height = float64(v.Width), float64(v.Height)
		}
		// The preview stays centered, so moving one edge changes the size
		// by twice the distance the pointer moved along that axis.
		if resizeWidth {
			drag.width = max(browserDeviceMin, min(browserDeviceMax, drag.width+2*float64(dx)*float64(directionX)/drag.scale))
			v.Width = int(math.Round(drag.width))
		}
		if resizeHeight {
			drag.height = max(browserDeviceMin, min(browserDeviceMax, drag.height+2*float64(dy)/drag.scale))
			v.Height = int(math.Round(drag.height))
		}
		if v != page.tab.Viewport {
			drag.changed = true
			d.setBrowserViewport(page, v, false)
		}
	} else if drag.active {
		drag.active = false
		if drag.changed {
			d.saveBrowserSoon(page)
			drag.changed = false
		}
	}
	v := page.tab.Viewport
	if resizeWidth {
		if handle.Shortcut(0, n.KeyLeft) {
			v.Width -= 8 * directionX
		}
		if handle.Shortcut(0, n.KeyRight) {
			v.Width += 8 * directionX
		}
	}
	if resizeHeight {
		if handle.Shortcut(0, n.KeyUp) {
			v.Height -= 8
		}
		if handle.Shortcut(0, n.KeyDown) {
			v.Height += 8
		}
	}
	v.Width = max(browserDeviceMin, min(browserDeviceMax, v.Width))
	v.Height = max(browserDeviceMin, min(browserDeviceMax, v.Height))
	if v != page.tab.Viewport {
		d.setBrowserViewport(page, v, true)
	}
	color := d.theme.Tokens.Color("edge-strong")
	if handle.Hovered() {
		color = d.theme.Tokens.Color("muted-foreground")
	}
	if handle.FocusVisible() || drag.active {
		color = d.theme.Tokens.Color("primary")
	}
	if corner {
		handle.Draw(func(p *n.Painter, r n.Rect) {
			x, direction := r.X, float32(directionX)
			if directionX < 0 {
				x += r.W
			}
			p.StrokePolyline([][2]float32{{x + 2*direction, r.Y + 8}, {x + 8*direction, r.Y + 2}}, 2, color)
			p.StrokePolyline([][2]float32{{x + 6*direction, r.Y + 10}, {x + 10*direction, r.Y + 6}}, 2, color)
		})
		return
	}
	x, y, w, h := bounds.X, bounds.Y, bounds.W, bounds.H
	for _, offset := range []float32{1, 5} {
		line := n.Box(ctx).Absolute().Radius(1).Background(color).PassThrough()
		if resizeWidth {
			length := min(24, h)
			line.Left(x+offset).Top(y+(h-length)/2).Size(2, length)
		} else {
			length := min(24, w)
			line.Left(x+(w-length)/2).Top(y+offset).Size(length, 2)
		}
	}
}
