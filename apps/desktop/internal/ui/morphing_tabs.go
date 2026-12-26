package ui

import (
	"math"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
)

const morphingTabLabelWeight = 400

// MorphingTabsItem keeps content and visual overrides beside the source item
// metadata. Persistent editors and terminals belong in PanelOverlay, as in the
// original worktree layout, rather than in the swapping Content subtree.
type MorphingTabsItem struct {
	MorphingTab
	Icon, Content                   func(*native.Context)
	ContentIdentity                 string // Matches EmptyContentIdentity when a new tab takes over the same content.
	UnsavedDescription              string // Localized state shown in the close slot and announced on the tab.
	UnsavedColor                    string // Token of that state's dot: warning, unless set.
	Lightweight                     bool
	KeepPreviousPanel               bool // Keep the outgoing surface under this item while it fades in.
	NoTooltip                       bool // Never show the label as a tooltip, as for a long Chat title.
	StyleTab, StyleIcon, StyleLabel func(native.Element)
}

// MorphingTabsOptions provides the original composition boundaries. Style hooks
// replace caller class overrides without inserting product logic into the rail.
type MorphingTabsOptions struct {
	Items                                                   []MorphingTabsItem
	Value, DefaultValue                                     *string
	Callbacks                                               MorphingTabsCallbacks
	AriaLabel                                               string
	CloseLabel                                              func(string) string
	EmptyContentIdentity                                    string
	SingleTitleID                                           string // Shows a passive title when this is the only active tab.
	StartContent, TabEndContent, EmptyContent, PanelOverlay func(*native.Context)
	// SkipExit drops the panel that stops being active in this build at once,
	// so its content never lays out at a width meant for the next one.
	SkipExit                                                                      bool
	EndContent                                                                    func(*native.Context, float32)
	RenderTab                                                                     func(MorphingTabsItem, func())
	Insertion                                                                     *MorphingTabsInsertion
	OnInsertionRect                                                               func(*MorphingTabsInsertionRect)
	StyleRoot, StyleRail, StyleTab, StyleIcon, StyleLabel, StyleClose, StylePanel func(native.Element)
}

type MorphingTabsInsertionRect struct {
	MorphingTabsInsertion
	native.Rect
}

type morphingPanel struct {
	item                 MorphingTabsItem
	key                  any
	exitAt               time.Time
	instant, initialized bool
}

// MorphingTabsView retains render presence and focus requests, while State
// retains interaction transactions. Keep one view for each worktree rail.
type MorphingTabsView struct {
	State                   *MorphingTabsState
	focusID, previousActive string
	panels                  map[string]*morphingPanel
	panelOrder              []string
	initialized             bool
	settlingGeneration      uint64
	settledAt               time.Time
	underlay                *string
	insertion               *MorphingTabsInsertionRect
}

var tabsGlide = native.SpringOptions{Stiffness: 700, Damping: 50, Mass: .5, Precision: .01}
var tabsPress = native.Animation{Spring: native.SpringOptions{Stiffness: 500, Damping: 30, Mass: .6}, NonMotion: true}
var tabsEase = native.CubicBezier(.16, 1, .3, 1)

func styleTabs(e native.Element, hooks ...func(native.Element)) {
	for _, hook := range hooks {
		if hook != nil {
			hook(e)
		}
	}
}

// MyGo exposes committed bounds to builders. Request a new build when painting
// observes different layout bounds, like the source ResizeObserver; otherwise a
// single resize without further input could leave stale slot measurements.
func observeTabsSize(c *native.Context, e native.Element) {
	previous := e.Bounds()
	e.DrawOver(func(_ *native.Painter, current native.Rect) {
		if current.W != previous.W || current.H != previous.H {
			c.Invalidate()
		}
	})
}

// MorphingTabsHeaderHeight is the height of the shared tab rail in DIPs.
const MorphingTabsHeaderHeight = 36

const (
	morphingTabInset    = 3
	morphingTabGap      = 2
	morphingTabHeight   = MorphingTabsHeaderHeight - 2*morphingTabInset
	morphingTabIconSize = 16
	tabCloseSize        = 24
	tabCloseInset       = 2
	tabCloseTitleGap    = 2
)

func morphingTabPadding(hasIcon bool) (leading, trailing float32) {
	leading, trailing = 8, 6
	if hasIcon {
		leading = 6
	}
	return leading, trailing
}

// MorphingTabs draws the tab rail and panel with keyed native input targets.
// It neither creates documents nor saves worktree ordering itself.
func (t *Theme) MorphingTabs(c *native.Context, v *MorphingTabsView, o MorphingTabsOptions) native.Element {
	metadata := make([]MorphingTab, len(o.Items))
	items := make(map[string]MorphingTabsItem, len(o.Items))
	for i, item := range o.Items {
		metadata[i] = item.MorphingTab
		items[item.ID] = item
	}
	if v.State == nil {
		v.State = NewMorphingTabsState(metadata, o.DefaultValue)
	}
	s := v.State
	s.Sync(metadata, o.Value, o.Callbacks)
	active := s.ActiveID()
	// The rail shares the panel's fill, so the header reads as part of the panel
	// and not of the window's canvas behind it.
	root := native.Column(c).Fill().MinWidth(0).MinHeight(0).Clip().Background(t.Tokens.Color("background")).TextColor(t.Tokens.Color("foreground"))
	styleTabs(root, o.StyleRoot)
	root.ObserveInput(func(ev native.InputEvent) {
		if ev.Kind == native.InputPointerDown {
			s.PointerDown()
		}
	})
	if s.drag != nil && c.Shortcut(0, native.KeyEscape) {
		s.FinishDrag(s.drag.pointer, true)
	}
	var activeButton native.Element
	showPlainTitle := false
	root.Children(func() {
		// Only empty rail space moves the window. Interactive descendants keep
		// their own tab, close and creation gestures before this ancestor.
		header := native.Row(c.Key("header")).FillWidth().Height(MorphingTabsHeaderHeight).Shrink(0).DragWindow()
		observeTabsSize(c, header)
		header.Children(func() {
			// The rule sits outside the layout, so it does not move the tabs.
			native.Box(c.Key("rule")).Absolute().Left(0).Right(0).Bottom(0).Height(1).
				BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).PassThrough().AccessHidden(true)
			startWidth := float32(0)
			if o.StartContent != nil {
				start := native.Row(c.Key("start")).Height(MorphingTabsHeaderHeight).Shrink(0).AlignItems(native.Center).ZIndex(40)
				start.Children(func() { o.StartContent(c) })
				observeTabsSize(c, start)
				startWidth = start.Bounds().W
			}
			surface := native.Box(c.Key("surface")).Grow(1).MinWidth(0).Height(MorphingTabsHeaderHeight).PaddingY(morphingTabInset)
			observeTabsSize(c, surface)
			count := len(s.order)
			insertion := s.ActiveInsertion(o.Insertion)
			if insertion != nil {
				count++
			}
			var railInsets float32
			if count > 0 {
				railInsets = 2 * morphingTabInset
			}
			width := surface.Bounds().W
			if width == 0 {
				c.AnimationFrame()
			} else {
				width = max(1, width-railInsets)
			}
			preferredWidths := make([]float32, count)
			fontSize := t.CaptionFontSize()
			for index, id := range s.order {
				item := items[id]
				hasIcon := item.Icon != nil
				leading, trailing := morphingTabPadding(hasIcon)
				// Fit the title with the close button revealed so hovering a short
				// tab does not truncate its title or move its neighbors.
				if o.Callbacks.OnClose != nil && !item.Unclosable {
					trailing = max(trailing, tabCloseSize+tabCloseInset+tabCloseTitleGap)
				}
				padding := leading + trailing
				if hasIcon {
					padding += morphingTabIconSize + tabTriggerGap
				}
				label, _, _ := strings.Cut(item.Label, "\n")
				textWidth, _ := c.MeasureText(0, native.Span{Text: label, Font: t.UIFont, Size: fontSize, Weight: morphingTabLabelWeight})
				preferredWidths[s.VisualIndex(index, insertion)] = min(morphingTabMaxWidth, padding+float32(math.Ceil(float64(textWidth))))
			}
			if insertion != nil {
				preferredWidths[insertion.Index] = morphingTabMaxWidth
			}
			layout := MeasureMorphingTabs(width, header.Bounds().W-railInsets, startWidth, morphingTabGap, preferredWidths, o.TabEndContent != nil)
			drag, dragged := s.DragSnapshot()
			// While a tab follows the pointer, the tabs it passes are not hovered.
			reordering := dragged && drag.Moved && !drag.External
			displacedSettled, draggedSettled := true, false
			renderTabs := func() {
				label := o.AriaLabel
				if label == "" {
					label = "Tabs"
				}
				rail := native.Box(c.Key("rail")).Fill().Role(native.RoleTabList).Orientation(native.Horizontal).Label(label).ZIndex(30)
				styleTabs(rail, o.StyleRail)
				rail.Children(func() {
					for index, id := range s.order {
						item, ok := items[id]
						if !ok {
							continue
						}
						build := func() {
							slot := layout.Slots[s.VisualIndex(index, insertion)]
							target := slot.Left
							wrapper := native.Box(c.Key(id)).Absolute().Left(morphingTabInset).Top(0).Width(slot.Width).FillHeight()
							isDragging := dragged && drag.Moved && !drag.External && drag.ID == id
							left := wrapper.Spring("left", target, tabsGlide)
							if isDragging && !drag.Finishing {
								left = wrapper.Jump("left", drag.Left)
							}
							selected := id == active
							if isDragging {
								wrapper.ZIndex(30)
								draggedSettled = wrapper.Settled("left")
							} else if selected {
								wrapper.ZIndex(20)
							} else {
								wrapper.ZIndex(1)
							}
							if !isDragging && (math.Abs(float64(left-target)) >= .5 || math.Abs(float64(wrapper.Velocity("left"))) >= 10) {
								displacedSettled = false
							}
							wrapper.Translate(left, 0)
							hovered := wrapper.Hovered() && !reordering
							wrapper.Children(func() {
								if selected {
									layer := native.Box(c.Key("tab-fill")).Absolute().Fill().PassThrough().AccessHidden(true)
									if isDragging {
										t.styleTabFill(layer, t.Tokens.Color("raised"), "floating")
									} else {
										// The token draws the tab's only edge: a fine outline, with a
										// soft shadow in light themes. A border would double it.
										layer.Radius(RadiusMD).Background(t.Tokens.Color("raised"))
										t.Tokens.Elevate(layer, "tab")
									}
								}
								leading, trailing := morphingTabPadding(item.Icon != nil)
								selectWidth := slot.Width
								button := t.ButtonBase(c.Key("tab"), item.Disabled).Absolute().Left(0).Top(0).FillHeight().MinWidth(0).Role(native.RoleTab).Label(item.Label).AccessSelected(selected).TabStop(selected).ZIndex(10).FocusRing(false).Clip()
								if o.Callbacks.OnClose != nil && !item.Unclosable {
									selectWidth, trailing = t.morphingTabClose(c, s, o, item, slot.Width, trailing, hovered)
								}
								button.Width(selectWidth)
								tabHovered := hovered && !item.Disabled
								t.styleTabTrigger(button, selected, item.Disabled, tabHovered)
								if !selected && tabHovered {
									wrapper.Radius(RadiusMD).Background(t.Tokens.Color("state-hover"))
								}
								button.Justify(native.Start).Padding(2, trailing, 2, leading)
								if selected {
									activeButton = button
								}
								if !item.Disabled && !item.Fixed {
									DragCursor(button)
								}
								styleTabs(button, o.StyleTab, item.StyleTab)
								if button.FocusVisible() {
									button.DrawOver(func(p *native.Painter, r native.Rect) {
										p.Stroke(r, t.Tokens.Color("ring").Alpha(.7), RadiusMD, 1.5)
									})
								}
								if button.Clicked() {
									button.Focus()
									s.Click(id)
								}
								if v.focusID == id {
									button.Focus()
									v.focusID = ""
								}
								// Input arrives relative to the box this build places, at the
								// stationary surface plus this build's left. Bounds read while
								// building lag one frame behind a dragged tab, which fed back
								// into the drag and made the tab stutter at half speed.
								origin := surface.Bounds()
								bounds := native.Rect{X: origin.X + morphingTabInset + left, Y: origin.Y + morphingTabInset, W: slot.Width, H: morphingTabHeight}
								button.HandleInput(func(ev native.InputEvent) bool {
									x, y := bounds.X+ev.X, bounds.Y+ev.Y
									switch ev.Kind {
									case native.InputKeyDown:
										if ev.Key == native.KeyLeft || ev.Key == native.KeyRight {
											direction := 1
											if ev.Key == native.KeyLeft {
												direction = -1
											}
											v.focusID = s.Arrow(id, direction, ev.Mods&native.Alt != 0)
											return true
										}
									case native.InputPointerDown:
										if ev.Button != 0 {
											return false
										}
										v.focusID = id
										if s.BeginDrag(id, 0, x, y, bounds, layout.dragSlots(insertion)) {
											s.TrackRail(origin.X)
										}
										return true
									case native.InputPointerMove:
										if ev.Button != 0 {
											return false
										}
										s.TrackRail(origin.X)
										s.MoveDrag(0, x, y)
										return true
									case native.InputPointerUp:
										if ev.Button != 0 {
											return false
										}
										moving := s.drag != nil && s.drag.moved
										s.EndDrag(0, x, y, ev.Canceled)
										if !ev.Canceled && !moving && ev.X >= 0 && ev.X < selectWidth && ev.Y >= 0 && ev.Y < bounds.H {
											s.Click(id)
											if ev.Clicks == 2 {
												s.DoubleClick(id)
											}
										}
										return true
									}
									return false
								})
								var labelText native.Element
								button.Children(func() { labelText = t.morphingTabLabel(c, o, item, false) })
								// Only add a tooltip that says something the tab does not:
								// unsaved state, a distinct title, or a label cut off by width.
								// It stays mounted while hidden so an open one can exit.
								title, hidden := item.UnsavedDescription, false
								if title == "" && item.Title != "" && item.Title != item.Label {
									title = item.Title
								}
								if title == "" {
									title, hidden = item.Label, !labelText.Truncated()
								}
								t.TooltipWithOptions(c, button, title, TooltipOptions{Hidden: hidden || reordering || item.NoTooltip})
							})
						}
						if o.RenderTab != nil {
							o.RenderTab(item, build)
						} else {
							build()
						}
					}
					if o.TabEndContent != nil {
						end := native.Row(c.Key("tab-end")).Absolute().Left(0).Top(0).Width(morphingTabEndWidth).FillHeight().AlignItems(native.Center).Justify(native.Start).ZIndex(40)
						end.Translate(end.Spring("left", layout.EndLeft+railInsets, tabsGlide), 0).Children(func() { o.TabEndContent(c) })
					}
				})
			}
			surface.Children(func() {
				if o.SingleTitleID == "" {
					renderTabs()
					return
				}
				motion := t.Tokens.Animation("motion-base", "easing-emphasized")
				if c.Preferences().ReduceMotion {
					motion.Duration = -1
				}
				// MyGo keeps the outgoing view as a paint-only copy and
				// resumes from its current opacity if the mode changes again.
				fade := native.ElementTransition{Duration: motion.Duration, Ease: motion.Ease,
					Position: true, Enter: &native.Motion{}, Exit: &native.Motion{}}
				if active == o.SingleTitleID && count == 1 && insertion == nil {
					v.focusID = ""
					showPlainTitle = true
					title := native.Row(c.Key("single-title")).Fill().MinWidth(0).Padding(0, 12).
						AlignItems(native.Center).Gap(6).PassThrough().Transition(fade)
					title.Children(func() { t.morphingTabLabel(c, o, items[active], true) })
					return
				}
				native.Box(c.Key("header-tabs")).Fill().MinWidth(0).Transition(fade).Children(renderTabs)
			})
			if insertion != nil {
				r := surface.Bounds()
				slot := layout.Slots[insertion.Index]
				v.reportInsertion(o, &MorphingTabsInsertionRect{MorphingTabsInsertion: *insertion, Rect: native.Rect{X: r.X + morphingTabInset + slot.Left, Y: r.Y + morphingTabInset, W: slot.Width, H: morphingTabHeight}})
			} else {
				v.reportInsertion(o, nil)
			}
			if dragged && drag.Finishing {
				if v.settlingGeneration != drag.Generation {
					v.settlingGeneration = drag.Generation
					v.settledAt = time.Time{}
				}
				if draggedSettled && v.settledAt.IsZero() {
					v.settledAt = c.Now()
				}
				if draggedSettled && (displacedSettled || c.Now().Sub(v.settledAt) > 500*time.Millisecond) {
					s.CompleteDrag(drag.Generation)
					c.AnimationFrame()
				}
			}
			if o.EndContent != nil {
				native.Row(c.Key("end")).Height(MorphingTabsHeaderHeight).Shrink(0).AlignItems(native.Center).ZIndex(40).Children(func() { o.EndContent(c, layout.ToolbarWidth) })
			}
		})
		panel := native.Box(c.Key("panel")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Clip().Role(native.RoleGroup).Background(t.Tokens.Color("background"))
		styleTabs(panel, o.StylePanel)
		if activeButton.Valid() {
			panel.LabelledBy(activeButton)
			activeButton.Controls(panel)
		} else if showPlainTitle {
			// LabelledBy would turn the title into a click target in the window drag region.
			panel.Label(items[active].Label)
		}
		panel.Children(func() {
			if o.PanelOverlay != nil {
				// The source renders this slot directly. An extra stacking container
				// would trap retained editors behind the transient content surface.
				o.PanelOverlay(c)
			}
			v.renderPanels(c, items, active, o)
		})
	})
	return root
}

// morphingTabClose animates the title inset and close affordance together.
// The close hit target and the selection target stay disjoint while it opens.
func (t *Theme) morphingTabClose(c *native.Context, s *MorphingTabsState, o MorphingTabsOptions, item MorphingTabsItem, width, trailing float32, hovered bool) (selectWidth, titlePadding float32) {
	label := "Close " + item.Label
	if o.CloseLabel != nil {
		label = o.CloseLabel(item.Label)
	}
	close := t.ButtonBase(c.Key("close"), false).Absolute().Top((morphingTabHeight - tabCloseSize) / 2.0).Height(tabCloseSize).
		Radius(RadiusSM).Center().Label(label).ZIndex(20).Clip()
	showClose := hovered || close.FocusVisible() || close.Pressed()
	progress := close.AnimateTo("reveal", boolFloat(showClose), t.Tokens.Animation("motion-fast", "easing-standard"))

	// Leave at least half of even a compressed tab available for selection.
	inset := min(tabCloseInset, width/4)
	closeWidth := min(tabCloseSize, width/2-inset)
	revealWidth := progress * (closeWidth + inset)
	selectWidth = width
	titlePadding = trailing + revealWidth - progress*(trailing-tabCloseTitleGap)
	if showClose {
		selectWidth -= revealWidth
		titlePadding -= revealWidth
	} else {
		close.PassThrough()
	}
	// Keep a stable keyboard target while hidden and a growing pointer target
	// while visible. The fading control gives pointer input back immediately.
	if !showClose && progress == 0 {
		close.Right(inset).Width(closeWidth)
	} else {
		close.Right(progress * inset).Width(progress * closeWidth)
	}
	fg, bg := t.Tokens.Color("muted-foreground"), native.Transparent
	if close.Hovered() {
		fg, bg = t.Tokens.Color("foreground"), t.Tokens.Color("state-hover")
	}
	if close.Pressed() {
		bg = t.Tokens.Color("state-active")
	}
	close.Opacity(progress).TextColor(t.color(close, "fg", fg, false)).Background(t.color(close, "bg", bg, false))
	t.focus(close, false)
	styleTabs(close, o.StyleClose)
	close.Children(func() {
		native.Icon(c, icons.Get("Cancel01Icon", false)).Size(14, 14).PassThrough().AccessHidden(true)
	})
	if showClose && close.Clicked() {
		s.Close(item.ID)
	}

	if item.UnsavedDescription != "" {
		dotSize := min(float32(8), closeWidth)
		dotRight := min(trailing, width/4)
		titlePadding += (1 - progress) * (dotSize + dotRight)
		color := item.UnsavedColor
		if color == "" {
			color = "warning"
		}
		native.Box(c.Key("unsaved")).Absolute().Right(dotRight).Top((morphingTabHeight-dotSize)/2).
			Size(dotSize, dotSize).Radius(RadiusXS).Opacity(1 - progress).ZIndex(20).
			Background(t.Tokens.Color(color)).PassThrough().AccessHidden(true)
	}
	return selectWidth, titlePadding
}

func (t *Theme) morphingTabLabel(c *native.Context, o MorphingTabsOptions, item MorphingTabsItem, passive bool) native.Element {
	iconSize := float32(morphingTabIconSize)
	if passive {
		iconSize = 20
	}
	if item.Icon != nil {
		icon := native.Box(c.Key("icon")).Size(iconSize, iconSize).Shrink(0).Center().AccessHidden(true)
		styleTabs(icon, o.StyleIcon, item.StyleIcon)
		icon.Children(func() { item.Icon(c) })
	}
	label := native.Text(c.Key("label"), item.Label).MinWidth(0).MaxLines(1).
		Font(t.UIFont).FontSize(t.CaptionFontSize()).FontWeight(morphingTabLabelWeight).LineHeight(1.25)
	styleTabs(label, o.StyleLabel, item.StyleLabel)
	return label
}

func indexOf(ids []string, id string) int {
	for i, v := range ids {
		if v == id {
			return i
		}
	}
	return -1
}

func (v *MorphingTabsView) reportInsertion(o MorphingTabsOptions, next *MorphingTabsInsertionRect) {
	if next == nil && v.insertion == nil || next != nil && v.insertion != nil && *next == *v.insertion {
		return
	}
	v.insertion = next
	if o.OnInsertionRect != nil {
		o.OnInsertionRect(next)
	}
}

// Unmount cancels cross-rail ownership and releases a reported insertion slot.
// The worktree calls it when disposing this view, not when changing active tabs.
func (v *MorphingTabsView) Unmount(onInsertionRect func(*MorphingTabsInsertionRect)) {
	if v.State != nil {
		v.State.Cancel()
	}
	if v.insertion != nil && onInsertionRect != nil {
		onInsertionRect(nil)
	}
	v.insertion = nil
}

func (v *MorphingTabsView) renderPanels(c *native.Context, items map[string]MorphingTabsItem, active string, o MorphingTabsOptions) {
	if v.panels == nil {
		v.panels = make(map[string]*morphingPanel)
	}
	item, exists := items[active]
	if exists && v.previousActive == "" && item.Content != nil && item.ContentIdentity != "" {
		if panel := v.panels[""]; panel != nil && panel.item.ContentIdentity == item.ContentIdentity && v.panels[active] == nil {
			// Move the active panel to the tab without changing the mounted
			// subtree's key or allowing the empty content to render again.
			delete(v.panels, "")
			v.panels[active] = panel
			v.panelOrder[indexOf(v.panelOrder, "")] = active
			v.previousActive = active
		}
	}
	_, previousExists := items[v.previousActive]
	removed := o.SkipExit || v.previousActive != "" && !previousExists
	if !v.initialized || active != v.previousActive {
		if v.underlay != nil && *v.underlay != active && *v.underlay != v.previousActive {
			delete(v.panels, *v.underlay)
		}
		v.underlay = nil
		if item.KeepPreviousPanel && !removed && v.panels[v.previousActive] != nil {
			previous := v.previousActive
			v.underlay = &previous
		}
		for id, p := range v.panels {
			if id != active && p.exitAt.IsZero() {
				if removed {
					delete(v.panels, id)
				} else {
					p.exitAt = c.Now()
				}
			}
		}
	}
	if !exists {
		item = MorphingTabsItem{Content: o.EmptyContent, ContentIdentity: o.EmptyContentIdentity}
	}
	if item.Content == nil {
		delete(v.panels, active)
	} else if panel := v.panels[active]; panel != nil {
		panel.exitAt = time.Time{}
		panel.item = item
	} else {
		panel := &morphingPanel{item: item, key: "content:" + active, instant: !v.initialized || removed}
		if active == "" {
			// A later blank page can open while a promoted panel is still mounted.
			panel.key = panel
		}
		v.panels[active] = panel
		v.panelOrder = append(v.panelOrder, active)
	}
	v.previousActive, v.initialized = active, true
	kept := v.panelOrder[:0]
	for _, id := range v.panelOrder {
		p := v.panels[id]
		if p == nil {
			continue
		}
		exitDuration := 120 * time.Millisecond
		if p.item.Lightweight || c.Preferences().ReduceMotion {
			exitDuration = 80 * time.Millisecond
		}
		held := v.underlay != nil && *v.underlay == id
		if !held && !p.exitAt.IsZero() && c.Now().Sub(p.exitAt) >= exitDuration {
			delete(v.panels, id)
			continue
		}
		kept = append(kept, id)
		e := native.Box(c.Key(p.key)).Absolute().Fill().MinWidth(0).MinHeight(0)
		if id == active {
			e.ZIndex(1)
		} else {
			// Outgoing content remains mounted only for its visual exit. It must not
			// receive keyboard, pointer or accessibility actions for the next Tab.
			e.IgnoreInput(true).AccessHidden(true)
		}
		motion := tabsPress
		if p.item.Lightweight {
			motion = native.Animation{Duration: 80 * time.Millisecond, Ease: tabsEase, NonMotion: true}
		} else if c.Preferences().ReduceMotion {
			motion = native.Animation{Duration: 120 * time.Millisecond, Ease: tabsEase, NonMotion: true}
		}
		opacity, y := float32(1), float32(0)
		if !p.initialized {
			startOpacity, startY := float32(0), float32(8)
			if p.instant {
				startOpacity, startY = 1, 0
			}
			if p.item.Lightweight || c.Preferences().ReduceMotion {
				startY = 0
			}
			e.Jump("opacity", startOpacity)
			e.Jump("y", startY)
			p.initialized = true
		}
		if held {
			e.Jump("opacity", 1)
			e.Jump("y", 0)
		} else if !p.exitAt.IsZero() {
			opacity = 0
			motion = native.Animation{Duration: exitDuration, Ease: tabsEase, NonMotion: true}
			if !p.item.Lightweight && !c.Preferences().ReduceMotion {
				y = -5
			}
			c.AnimationFrame()
		}
		e.Opacity(e.AnimateTo("opacity", opacity, motion)).Translate(0, e.AnimateTo("y", y, motion)).Children(func() { p.item.Content(c) })
		if id == active && v.underlay != nil && e.Settled("opacity") {
			v.underlay = nil
			c.AnimationFrame()
		}
	}
	v.panelOrder = kept
}
