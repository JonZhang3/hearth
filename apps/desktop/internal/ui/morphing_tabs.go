package ui

import (
	"math"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
)

// MorphingTabsItem keeps content and visual overrides beside the source item
// metadata. Persistent editors and terminals belong in PanelOverlay, as in the
// original worktree layout, rather than in the swapping Content subtree.
type MorphingTabsItem struct {
	MorphingTab
	Icon, Content                   func(*native.Context)
	ContentIdentity                 string // Matches EmptyContentIdentity when a new tab takes over the same content.
	UnsavedDescription              string // Localized state shown in the close slot and announced on the tab.
	Lightweight                     bool
	KeepPreviousPanel               bool // Keep the outgoing surface under this item while it fades in.
	NoTooltip                       bool // Never show the label as a tooltip, as for a long Chat title.
	StyleTab, StyleIcon, StyleLabel func(native.Element)
}

// MorphingTabsOptions provides the original composition boundaries. Style hooks
// replace caller class overrides without inserting product logic into the rail.
type MorphingTabsOptions struct {
	Items                                                                         []MorphingTabsItem
	Value, DefaultValue                                                           *string
	Callbacks                                                                     MorphingTabsCallbacks
	AriaLabel                                                                     string
	CloseLabel                                                                    func(string) string
	EmptyContentIdentity                                                          string
	SingleTitleID                                                                 string // Shows a passive title when this is the only active tab.
	StartContent, TabEndContent, EmptyContent, PanelOverlay                       func(*native.Context)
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

// MorphingTabs draws the continuous rail/panel surface with keyed native input
// targets. It neither creates documents nor saves worktree ordering itself.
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
	root := native.Column(c).Fill().MinWidth(0).MinHeight(0).Clip().Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("foreground"))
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
			startWidth := float32(0)
			if o.StartContent != nil {
				start := native.Row(c.Key("start")).Height(36).Shrink(0).AlignItems(native.Center).ZIndex(40)
				start.Children(func() { o.StartContent(c) })
				observeTabsSize(c, start)
				startWidth = start.Bounds().W
			}
			surface := native.Box(c.Key("surface")).Grow(1).MinWidth(0).Height(36)
			observeTabsSize(c, surface)
			count := len(s.order)
			insertion := s.ActiveInsertion(o.Insertion)
			if insertion != nil {
				count++
			}
			layout := MeasureMorphingTabs(surface.Bounds().W, header.Bounds().W, startWidth, 4, count, o.TabEndContent != nil)
			if surface.Bounds().W == 0 {
				c.AnimationFrame()
			}
			drag, dragged := s.DragSnapshot()
			// While a tab follows the pointer, the tabs it passes are not hovered.
			reordering := dragged && drag.Moved && !drag.External
			positions := make(map[string]float32, len(s.order))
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
							target := layout.Slots[s.VisualIndex(index, o.Insertion)]
							wrapper := native.Box(c.Key(id)).Absolute().Left(0).Top(0).Width(layout.TabWidth).Height(36)
							isDragging := dragged && drag.Moved && !drag.External && drag.ID == id
							left := wrapper.Spring("left", target, tabsGlide)
							if isDragging && !drag.Finishing {
								left = wrapper.Jump("left", drag.Left)
							}
							positions[id] = left
							if isDragging {
								wrapper.ZIndex(30)
								draggedSettled = wrapper.Settled("left")
							} else if id == active {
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
								if id == active && isDragging {
									// The liquid surface paints under the rail, so the dragged
									// selected tab needs its own top to hide the tabs it crosses.
									native.Box(c.Key("lift")).Absolute().Fill().Radius(RadiusLG, RadiusLG, 0, 0).Background(t.Tokens.Color("background")).PassThrough().AccessHidden(true)
								}
								if id != active {
									layer := native.Box(c.Key("hover")).Absolute().Fill().Radius(RadiusLG).PassThrough().AccessHidden(true)
									if isDragging {
										// Opaque from the first moved frame, so the lifted tab never
										// shows the labels underneath while a fill fades in.
										layer.Background(t.Tokens.Color("background"))
										t.Tokens.Elevate(layer, "floating")
									} else {
										fill := native.Transparent
										if hovered {
											fill = t.Tokens.Color("state-hover")
										}
										layer.Background(layer.AnimateColor("fill", fill, t.Tokens.Animation("motion-slow", "easing-standard")))
									}
								}
								button := t.ButtonBase(c.Key("tab"), item.Disabled).Fill().MinWidth(0).Role(native.RoleTab).Label(item.Label).AccessSelected(id == active).TabStop(id == active).DimDisabled(false).Padding(0, 32, 0, 12).Justify(native.Start).Gap(6).Radius(RadiusLG, RadiusLG, 0, 0).ZIndex(10).FocusRing(false).Clip()
								if id == active {
									activeButton = button
								}
								if !item.Disabled && !item.Fixed {
									button.Cursor(native.CursorGrab)
									if isDragging {
										button.Cursor(native.CursorGrabbing)
									}
								}
								foreground := t.Tokens.Color("muted-foreground")
								if id == active || isDragging || button.Hovered() && !reordering {
									foreground = t.Tokens.Color("foreground")
								}
								button.TextColor(t.color(button, "foreground", foreground, false))
								styleTabs(button, o.StyleTab, item.StyleTab)
								if button.FocusVisible() {
									button.DrawOver(func(p *native.Painter, r native.Rect) {
										p.Stroke(native.Rect{X: r.X + 4, Y: r.Y + 4, W: max(0, r.W-8), H: max(0, r.H-8)}, t.Tokens.Color("ring").Alpha(.7), 6, 1.5)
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
								capturedSlots := append([]float32(nil), layout.Slots[:len(s.order)]...)
								// Input arrives relative to the box this build places, at the
								// stationary surface plus this build's left. Bounds read while
								// building lag one frame behind a dragged tab, which fed back
								// into the drag and made the tab stutter at half speed.
								origin := surface.Bounds()
								bounds := native.Rect{X: origin.X + left, Y: origin.Y, W: layout.TabWidth, H: 36}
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
										if s.BeginDrag(id, 0, x, y, bounds, capturedSlots) {
											s.TrackRail(origin.X)
										}
										return true
									case native.InputPointerMove:
										if ev.Button != 0 {
											return false
										}
										s.TrackRail(origin.X)
										s.MoveDrag(0, x, y, layout.TabWidth)
										return true
									case native.InputPointerUp:
										if ev.Button != 0 {
											return false
										}
										moving := s.drag != nil && s.drag.moved
										s.EndDrag(0, x, y, ev.Canceled)
										if !ev.Canceled && !moving && ev.X >= 0 && ev.X < bounds.W && ev.Y >= 0 && ev.Y < bounds.H {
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
								button.Children(func() { labelText = t.morphingTabLabel(c, o, item) })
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
								if o.Callbacks.OnClose != nil && !item.Unclosable {
									label := "Close " + item.Label
									if o.CloseLabel != nil {
										label = o.CloseLabel(item.Label)
									}
									close := t.ButtonBase(c.Key("close"), false).Absolute().Right(6).Top(6).Size(24, 24).Radius(24 / 2.0).Center().Label(label).ZIndex(20)
									fg, bg := t.Tokens.Color("muted-foreground"), native.Transparent
									if close.Hovered() {
										fg, bg = t.Tokens.Color("foreground"), t.Tokens.Color("state-hover")
									}
									if close.Pressed() {
										bg = t.Tokens.Color("state-active")
									}
									close.TextColor(t.color(close, "fg", fg, false)).Background(t.color(close, "bg", bg, false))
									showUnsaved := item.UnsavedDescription != "" && !close.Hovered() && !close.Pressed() && !close.FocusVisible()
									if !showUnsaved && id != active && !hovered && !isDragging && !close.FocusVisible() {
										close.Opacity(0)
									}
									t.focus(close, false)
									styleTabs(close, o.StyleClose)
									close.Children(func() {
										if showUnsaved {
											native.Box(c).Size(8, 8).Radius(RadiusXS).Background(t.Tokens.Color("warning")).AccessHidden(true)
										} else {
											native.Icon(c, icons.Get("Cancel01Icon", false)).Size(14, 14).AccessHidden(true)
										}
									})
									if close.Clicked() {
										s.Close(id)
									}
								}
							})
						}
						if o.RenderTab != nil {
							o.RenderTab(item, build)
						} else {
							build()
						}
					}
					if o.TabEndContent != nil {
						end := native.Box(c.Key("tab-end")).Absolute().Left(0).Top(0).Size(48, 36).PaddingX(8).Center().ZIndex(40)
						end.Translate(end.Spring("left", layout.EndLeft, tabsGlide), 0).Children(func() { o.TabEndContent(c) })
					}
				})
				if left, ok := positions[active]; ok {
					if !dragged || !drag.Moved || drag.External {
						left = surface.Spring("surface-left", layout.Slots[s.VisualIndex(indexOf(s.order, active), o.Insertion)], tabsGlide)
					} else {
						surface.Jump("surface-left", left)
					}
					native.Box(c.Key("liquid")).Absolute().Left(0).Top(0).FillWidth().Height(48).PassThrough().AccessHidden(true).Draw(func(p *native.Painter, r native.Rect) {
						p.FillPath(MorphingTabsLiquidPath(r.X, r.Y, left, r.W, layout.TabWidth), t.Tokens.Color("background"))
					})
				}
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
					title.Children(func() { t.morphingTabLabel(c, o, items[active]) })
					return
				}
				native.Box(c.Key("header-tabs")).Fill().MinWidth(0).Transition(fade).Children(renderTabs)
			})
			if insertion != nil {
				r := surface.Bounds()
				v.reportInsertion(o, &MorphingTabsInsertionRect{MorphingTabsInsertion: *insertion, Rect: native.Rect{X: r.X + layout.Slots[insertion.Index], Y: r.Y, W: layout.TabWidth, H: 36}})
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
				native.Row(c.Key("end")).Height(36).Shrink(0).AlignItems(native.Center).ZIndex(40).Children(func() { o.EndContent(c, layout.ToolbarWidth) })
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
			v.renderPanels(c, items, active, o.EmptyContent, o.EmptyContentIdentity)
		})
	})
	return root
}

func (t *Theme) morphingTabLabel(c *native.Context, o MorphingTabsOptions, item MorphingTabsItem) native.Element {
	if item.Icon != nil {
		icon := native.Box(c.Key("icon")).Size(20, 20).Shrink(0).Center().AccessHidden(true)
		styleTabs(icon, o.StyleIcon, item.StyleIcon)
		icon.Children(func() { item.Icon(c) })
	}
	label := native.Text(c.Key("label"), item.Label).MinWidth(0).MaxLines(1).PaddingEnd(2).
		FontSize(t.CaptionFontSize()).FontWeight(400).LineHeight(1.25)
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

func (v *MorphingTabsView) renderPanels(c *native.Context, items map[string]MorphingTabsItem, active string, empty func(*native.Context), emptyIdentity string) {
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
	removed := v.previousActive != "" && !previousExists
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
		item = MorphingTabsItem{Content: empty, ContentIdentity: emptyIdentity}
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
