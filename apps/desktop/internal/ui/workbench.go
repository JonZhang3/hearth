package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
	"runtime"
	"time"
)

// WorkbenchSlots keep mounted feature owners outside the shell. In particular,
// resizing or collapsing navigation must never reconstruct editors or sessions.
// Main owns the original ViewTabLayout, including the right tools area.
type WorkbenchSlots struct {
	Sidebar func()
	Main    func(app.ShellWidths)
	Status  func()
}

// WorkbenchState is transient pointer state; durable choices live in ShellLayout.
type WorkbenchState struct {
	resizing    bool
	dragWidth   float32
	mobileOpen  bool
	mobileSheet DialogState
}

// CloseSheet closes the sheet that holds the Sidebar in a narrow window.
func (s *WorkbenchState) CloseSheet() { s.mobileOpen = false }

type WorkbenchOptions struct {
	Layout       *app.ShellLayout
	Translate    i18n.Translator
	ToolsVisible bool
	ToolsWidth   app.ToolsWidth
	FullScreen   bool
	// TitleBar is the height of the window's own title bar above the
	// Workbench, which holds the Sidebar toggle, or 0 on macOS, whose window
	// buttons sit over the Sidebar.
	TitleBar float32
	// Shortcut handling belongs to the application dispatcher so Settings and
	// modal scopes can suppress worktree commands without losing shell state.
	ToggleRequested bool
}

// WorkbenchPanelRadius rounds the inset content panel concentric with the
// first tab of a rail that begins at its corner.
const WorkbenchPanelRadius = RadiusMD + morphingTabInset

// WorkbenchStatusHeight is the status area's height along the window's
// bottom edge, which floating content stays above.
const WorkbenchStatusHeight float32 = 32

// WindowTitleBarHeight is the height of the title bar Hearth draws across the
// window on Windows and Linux: that of the window buttons, which share it.
const WindowTitleBarHeight float32 = 32

// The macOS window buttons keep their place and size when the interface zooms.
// These are in the window's DIPs.
const (
	windowButtonsCenter float32 = 26 // from the top of the window
	windowButtonsEnd    float32 = 88 // where a control beside them starts
)

// WindowButtonsDrop is how much lower than at full size the macOS window
// buttons sit in a zoomed-out interface, in its DIPs. A row beside them moves
// down by it. It is 0 in full screen, which hides them, and elsewhere.
func WindowButtonsDrop(c *native.Context) float32 {
	if runtime.GOOS != "darwin" || c.TitleBar().Height == 0 {
		return 0
	}
	return max(0, windowButtonsCenter/c.Zoom()-windowButtonsCenter)
}

// WindowButtonsEnd is where a control beside the macOS window buttons starts,
// in the interface's DIPs.
func WindowButtonsEnd(c *native.Context) float32 { return windowButtonsEnd / c.Zoom() }

// WorkbenchPanelInset is the canvas shown around the content panel, which a
// narrow window leaves out.
func WorkbenchPanelInset(windowWidth float32) float32 {
	if windowWidth < 768 {
		return 0
	}
	return 8
}

// Workbench arranges the canvas, inset and status area around the resize boundary.
func (t *Theme) Workbench(c *native.Context, state *WorkbenchState, o WorkbenchOptions, slots WorkbenchSlots) {
	if state == nil || o.Layout == nil || slots.Sidebar == nil || slots.Main == nil || slots.Status == nil {
		panic("workbench requires layout and retained feature owners")
	}
	width, _ := c.Size()
	// SidebarProvider's media query belongs to the window, whereas toolbar
	// overflow and Composer compaction belong to their own measured containers.
	mobile := width < 768
	toggle := func() {
		if mobile {
			state.mobileOpen = !state.mobileOpen
		} else {
			o.Layout.Toggle()
		}
	}
	if o.ToggleRequested {
		toggle()
	}
	if !mobile {
		state.mobileOpen = false
	}
	if state.resizing && (mobile || !o.Layout.Open) {
		state.resizing = false
	}
	// Resolve every consumer from the same live width. The persisted preference
	// remains untouched until the pointer gesture ends.
	sizing := *o.Layout
	if state.resizing {
		sizing.Width = state.dragWidth
	}
	widths := sizing.Resolve(width, o.ToolsVisible, o.ToolsWidth)
	contentWidth := widths.Sidebar
	if !sizing.Open {
		// Closing clips a retained, expanded-width sidebar rather than squeezing its
		// contents or resolving against a closed sidebar's zero maximum.
		sizing.Open = true
		contentWidth = sizing.Resolve(width, o.ToolsVisible, o.ToolsWidth).Sidebar
	}
	if mobile {
		widths.Sidebar = 0
	}
	root := native.Row(c).Key("workbench").Fill().Padding(o.TitleBar, 0, 0, 0).Background(t.Tokens.Color("canvas"))
	root.Children(func() {
		target := widths.Sidebar
		shown := target
		if mobile {
			shown = 0
		} else if state.resizing {
			// Keep the animation channel at the pointer position, so releasing the
			// gesture cannot animate backwards from the pre-drag width.
			shown = root.Jump("sidebar-width", target)
		} else {
			shown = root.AnimateTo("sidebar-width", target, native.Animation{Duration: 200 * time.Millisecond, Ease: native.Linear})
		}
		// The clipped container remains present when collapsed, retaining scroll
		// ownership while removing hidden descendants from keyboard navigation.
		native.Box(c).Key("sidebar-clip").Width(shown).MinWidth(0).MaxWidth(shown).FillHeight().Shrink(0).Clip().Children(func() {
			// The sheet of a narrow window builds the same Sidebar, whose controls
			// one frame can hold only once.
			if !mobile {
				native.Column(c).Key("sidebar").Width(contentWidth).FillHeight().
					Hidden(!o.Layout.Open && shown == 0).Children(slots.Sidebar)
			}
		})
		inset, drop := WorkbenchPanelInset(width), WindowButtonsDrop(c)
		start := float32(0)
		if !o.Layout.Open {
			start = inset
		}
		start = root.AnimateTo("inset-start", start, native.Animation{Duration: 200 * time.Millisecond, Ease: native.Linear})
		native.Column(c).Key("workbench-content").Grow(1).MinWidth(0).FillHeight().Children(func() {
			top := inset + drop
			if o.TitleBar > 0 {
				top = 0
			}
			spacing := native.Box(c).Key("inset-spacing").Grow(1).MinHeight(0).FillWidth().Padding(top, inset, 0, start)
			spacing.Children(func() {
				panel := native.Column(c).Key("worktree-content").Fill().MinWidth(0).MinHeight(0).Radius(WorkbenchPanelRadius).
					Background(t.Tokens.Color("background")).Clip()
				t.Tokens.Elevate(panel, "whisper")
				if mobile {
					panel.Radius(0).NoShadow()
				}
				panel.Children(func() { slots.Main(widths) })
			})
			if !mobile && o.TitleBar == 0 {
				// The canvas inset above the rail is part of the title-bar hit region.
				native.Box(c).Key("worktree-top-drag").Absolute().Left(0).Right(0).Top(0).Height(8 + drop).DragWindow()
			}
			native.Row(c).Key("status").Height(WorkbenchStatusHeight).Shrink(0).FillWidth().AlignItems(native.Center).Justify(native.End).Children(slots.Status)
		})
		if !mobile && o.Layout.Open {
			t.shellResize(c, state, o, widths, shown)
		}
		if o.TitleBar == 0 {
			x := float32(12)
			if !o.FullScreen {
				x = WindowButtonsEnd(c)
			}
			native.Row(c).Key("sidebar-trigger-position").Absolute().Left(x).Top(12 + drop).Children(func() {
				if t.SidebarToggle(c, o.Translate.NavigationToggleSidebar(), o.Layout.Open, false).Clicked() {
					toggle()
					c.Invalidate()
				}
			})
		}
		if mobile {
			t.SheetContent(c, &state.mobileSheet, &state.mobileOpen, SheetOptions{DialogOptions: DialogOptions{Title: o.Translate.NavigationToggleSidebar(), HideCloseButton: true}, Side: SheetLeft, Width: 288}, func(panel native.Element) {
				panel.Background(t.Tokens.Color("sidebar")).Gap(0).Children(slots.Sidebar)
			})
		}
	})
}

// SidebarToggle is the button that shows and hides the Sidebar.
func (t *Theme) SidebarToggle(c *native.Context, label string, open, disabled bool) native.Element {
	icon := "PanelLeftCloseIcon"
	if open {
		icon = "PanelLeftOpenIcon"
	}
	return t.Button(c, ButtonOptions{Label: label, Variant: ButtonGhost, Size: "icon-sm", Disabled: disabled, Children: func() {
		native.Icon(c, icons.Get(icon, false)).Size(16, 16).TextColor(t.Tokens.Color("icon"))
	}})
}

func (t *Theme) shellResize(c *native.Context, state *WorkbenchState, o WorkbenchOptions, widths app.ShellWidths, shown float32) {
	e := native.Box(c).Key("sidebar-resize").Absolute().Left(shown-4).Top(o.TitleBar).Bottom(0).Width(8).
		Role(native.RoleSeparator).Orientation(native.Vertical).Label(o.Translate.NavigationResizeSidebar()).
		Range(208, float64(widths.MaxSidebar), float64(widths.Sidebar)).Focusable().Cursor(native.CursorResizeColumn)
	if dx, _, pressed := e.Dragged(); pressed {
		if !state.resizing {
			state.dragWidth = app.ClampShellWidth(shown, widths.MaxSidebar)
			state.resizing = true
		}
		// Retain pointer overshoot, like source startWidth + (clientX - startX).
		// Resolve/commit clamp the visible width without losing that pointer origin.
		state.dragWidth += dx
		c.Invalidate()
	} else if state.resizing {
		// Pointer cancellation also commits the last applied width, as the source
		// pointercancel/lostpointercapture handlers do. No deferred write survives.
		state.resizing = false
		o.Layout.CommitWidth(state.dragWidth, widths.MaxSidebar)
		c.Invalidate()
	}
	for _, key := range []native.Key{native.KeyLeft, native.KeyRight, native.KeyHome, native.KeyEnd} {
		if e.Shortcut(0, key) {
			value := widths.Sidebar
			switch key {
			case native.KeyLeft:
				value -= 8
			case native.KeyRight:
				value += 8
			case native.KeyHome:
				value = 208
			case native.KeyEnd:
				value = min(420, widths.MaxSidebar)
			}
			o.Layout.CommitWidth(value, widths.MaxSidebar)
			c.Invalidate()
		}
	}
	t.ResizeHighlight(c, e, e.Hovered() || e.FocusVisible(), state.resizing).Left(shown - 1)
}

// ResizeHighlight draws the vertical gradient line shared by sidebar resize
// handles: faded at rest, shown on hover or focus, and solid while dragging.
// Callers position the returned absolute line beside their handle.
func (t *Theme) ResizeHighlight(c *native.Context, handle native.Element, active, resizing bool) native.Element {
	opacity, alpha := float32(0), float32(.85)
	if active {
		opacity = .9
	}
	if resizing {
		opacity, alpha = 1, 1
	}
	opacity = handle.AnimateTo("highlight", opacity, t.Tokens.Animation("motion-base", "easing-standard"))
	return native.Box(c).Absolute().TopPercent(5).HeightPercent(90).Width(2).Radius(2 / 2.0).PassThrough().
		Opacity(opacity).LinearGradient(native.LinearGradient{Angle: 180, Stops: []native.GradientStop{
		{Color: native.Transparent, At: 0}, {Color: t.Tokens.Color("primary").Alpha(alpha), At: .5}, {Color: native.Transparent, At: 1},
	}})
}
