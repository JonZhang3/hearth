package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	n "github.com/egoist/mygo/ui"
)

type settingPickerState struct {
	color, initial                        n.Color
	hue, saturation, brightness           float64
	format                                int
	sampling, eyeFocused, needsPermission bool
	sampleGeneration                      uint64
}

func colorHSV(color n.Color) (h, s, v float64) {
	r, g, b := float64(color.R)/255, float64(color.G)/255, float64(color.B)/255
	v, lo := max(r, g, b), min(r, g, b)
	delta := v - lo
	if v > 0 {
		s = delta / v
	}
	if delta == 0 {
		return
	}
	switch v {
	case r:
		h = math.Mod((g-b)/delta, 6)
	case g:
		h = (b-r)/delta + 2
	default:
		h = (r-g)/delta + 4
	}
	h = math.Mod(h*60+360, 360)
	return
}
func hsvColor(h, s, v float64) n.Color {
	chroma := v * s
	segment := math.Mod(h+360, 360) / 60
	secondary := chroma * (1 - math.Abs(math.Mod(segment, 2)-1))
	r, g, b := 0.0, 0.0, 0.0
	switch {
	case segment < 1:
		r, g = chroma, secondary
	case segment < 2:
		r, g = secondary, chroma
	case segment < 3:
		g, b = chroma, secondary
	case segment < 4:
		g, b = secondary, chroma
	case segment < 5:
		r, b = secondary, chroma
	default:
		r, b = chroma, secondary
	}
	channel := func(x float64) uint8 { return uint8(math.Round(min(1, max(0, x+v-chroma)) * 255)) }
	return n.RGB(channel(r), channel(g), channel(b))
}
func pickerHex(color n.Color) string { return fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B) }

// settingColorPicker replaces Chromium's RGB/HSL/HEX chooser with native drawing.
// Only opaque colors are published; screen sampling is an explicit user action.
func (d *desktop) settingColorPicker(ctx *n.Context, value string, change func(string), closePicker func()) {
	t, tr := d.theme, d.tr
	root := t.Modal(n.Column(ctx).Width(232).Height(250).MinWidth(0).Gap(0).FontWeight(400).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize * 1.5).TextColor(t.Tokens.Color("popover-foreground")))
	state := n.Local(root, "color-picker", func() settingPickerState {
		color := n.Hex(value)
		h, s, v := colorHSV(color)
		return settingPickerState{color: color, initial: color, hue: h, saturation: s, brightness: v}
	})
	if pickerHex(state.color) != value {
		state.color = n.Hex(value)
		state.hue, state.saturation, state.brightness = colorHSV(state.color)
	}
	publish := func(color n.Color) {
		color.A = 255
		if color == state.color {
			return
		}
		state.color = color
		change(pickerHex(color))
		ctx.Invalidate()
	}
	setHSV := func(h, s, v float64) {
		state.hue = math.Mod(h+360, 360)
		state.saturation = min(1, max(0, s))
		state.brightness = min(1, max(0, v))
		publish(hsvColor(state.hue, state.saturation, state.brightness))
		ctx.Invalidate()
	}
	root.ObserveInput(func(event n.InputEvent) {
		if event.Kind == n.InputKeyDown && event.Key == n.KeyEnter && event.Mods == 0 && !state.eyeFocused {
			closePicker()
		}
	})
	root.Children(func() {
		well := n.Box(ctx).FillWidth().Height(137).Focusable().AutoFocus().Role(n.RoleSlider).Label(tr.ColorPickerLabel("well")).Range(0, 232*137, math.Round((1-state.brightness)*136)*231+math.Round(state.saturation*231)).Value(fmt.Sprintf("X: %.0f, Y: %.0f", state.saturation*231, (1-state.brightness)*136)).Cursor(n.CursorCrosshair)
		well.Dragged()
		if well.Pressed() {
			x, y, _ := well.PointerPosition()
			r := well.Bounds()
			if r.W > 1 && r.H > 1 {
				setHSV(state.hue, float64(x/(r.W-1)), 1-float64(y/(r.H-1)))
			}
		}
		step := float64(1)
		if ctx.Modifiers()&n.Shift != 0 {
			step = 20
		}
		if well.Shortcut(0, n.KeyRight) || well.Shortcut(n.Shift, n.KeyRight) {
			setHSV(state.hue, state.saturation+step/231, state.brightness)
		}
		if well.Shortcut(0, n.KeyLeft) || well.Shortcut(n.Shift, n.KeyLeft) {
			setHSV(state.hue, state.saturation-step/231, state.brightness)
		}
		if well.Shortcut(0, n.KeyUp) || well.Shortcut(n.Shift, n.KeyUp) {
			setHSV(state.hue, state.saturation, state.brightness+step/136)
		}
		if well.Shortcut(0, n.KeyDown) || well.Shortcut(n.Shift, n.KeyDown) {
			setHSV(state.hue, state.saturation, state.brightness-step/136)
		}
		well.Draw(func(p *n.Painter, r n.Rect) {
			p.FillGradient(r, n.LinearGradient{From: n.RGB(255, 255, 255), To: hsvColor(state.hue, 1, 1), Angle: 90}, 2)
			p.FillGradient(r, n.LinearGradient{From: n.Transparent, To: n.RGB(0, 0, 0), Angle: 180}, 2)
			x, y := r.X+float32(state.saturation)*(r.W-1), r.Y+float32(1-state.brightness)*(r.H-1)
			ring := n.Rect{X: x - 6, Y: y - 6, W: 12, H: 12}
			p.Stroke(ring, n.RGB(255, 255, 255), 6, 2)
			if well.FocusVisible() {
				p.Stroke(n.Rect{X: x - 8, Y: y - 8, W: 16, H: 16}, t.Tokens.Color("ring"), 8, 2)
			}
		})
		n.Row(ctx).FillWidth().Height(42).Padding(6, 4, 4, 4).Gap(5).AlignItems(n.Center).Children(func() {
			eye := t.Button(ctx, u.ButtonOptions{Label: tr.ColorPickerLabel("eyedropper"), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("ColorPickerIcon", false)).Size(20, 20) }}).Size(32, 32).Radius(2)
			state.eyeFocused = eye.Focused()
			if state.sampling {
				eye.Background(t.Tokens.Color("state-active"))
			}
			if eye.Clicked() && !state.sampling {
				state.sampling = true
				state.sampleGeneration++
				generation := state.sampleGeneration
				sample := d.sampleScreenColor
				if sample == nil {
					sample = func(done func(string, error)) {
						platform.SampleColor(tr.ColorPickerLabel("eyedropper"), tr.ColorPickerLabel("samplingHelp"), done)
					}
				}
				sample(func(color string, err error) {
					if generation != state.sampleGeneration {
						return
					}
					state.sampling = false
					state.needsPermission = errors.Is(err, platform.ErrScreenSamplingPermission)
					if err != nil && !state.needsPermission {
						if d.toasts != nil {
							d.toasts.Show(u.ToastError, tr.ColorPickerLabel("sampleError"), u.ToastOptions{})
						}
					} else if err == nil && color != "" {
						state.color = n.Hex(color)
						state.hue, state.saturation, state.brightness = colorHSV(state.color)
						change(color)
					}
					if d.window != nil {
						d.window.Invalidate()
					}
				})
			}
			n.Box(ctx).Size(32, 32).Radius(u.RadiusFull).Background(state.color).Border(1, t.Tokens.Color("edge"))
			hue := n.Box(ctx).Width(130).Height(32).Focusable().Role(n.RoleSlider).Label(tr.ColorPickerLabel("hueSlider")).Range(0, 359, state.hue)
			hue.Dragged()
			if hue.Pressed() {
				x, _, _ := hue.PointerPosition()
				setHSV(min(359, max(0, float64(x)/129*360)), state.saturation, state.brightness)
			}
			delta := 360.0 / 129
			if hue.Shortcut(0, n.KeyRight) || hue.Shortcut(0, n.KeyUp) {
				setHSV(state.hue+delta, state.saturation, state.brightness)
			}
			if hue.Shortcut(0, n.KeyLeft) || hue.Shortcut(0, n.KeyDown) {
				setHSV(state.hue-delta, state.saturation, state.brightness)
			}
			hue.Draw(func(p *n.Painter, r n.Rect) {
				for i := range 6 {
					p.FillGradient(n.Rect{X: r.X + r.W*float32(i)/6, Y: r.Y + 10, W: r.W/6 + .5, H: 12}, n.LinearGradient{From: hsvColor(float64(i)*60, 1, 1), To: hsvColor(float64(i+1)*60, 1, 1), Angle: 90}, 0)
				}
				x := r.X + float32(state.hue/360)*(r.W-1)
				p.Stroke(n.Rect{X: x - 8, Y: r.Y + 8, W: 16, H: 16}, n.RGB(255, 255, 255), 8, 2)
				if hue.FocusVisible() {
					p.Stroke(n.Rect{X: x - 10, Y: r.Y + 6, W: 20, H: 20}, t.Tokens.Color("ring"), 10, 2)
				}
			})
		})
		d.settingPickerChannels(ctx, state, publish)
		if state.needsPermission {
			root.NaturalHeight()
			n.Column(ctx).FillWidth().Padding(12).Gap(8).Role(n.RoleAlert).Children(func() {
				n.Text(ctx, tr.ColorPickerLabel("permissionDescription")).FillWidth().FontSize(t.CaptionFontSize())
				n.Row(ctx).FillWidth().Wrap().Gap(8).Children(func() {
					if d.settingButton(ctx, u.ButtonOptions{Label: tr.ColorPickerLabel("requestPermission"), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
						state.needsPermission = !platform.RequestScreenSamplingAccess()
					}
					if d.settingButton(ctx, u.ButtonOptions{Label: tr.ColorPickerLabel("openSettings"), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
						platform.OpenScreenSamplingSettings()
					}
				})
			})
		}
	})
	if root.OverlayShortcut(0, n.KeyEscape) {
		if state.color != state.initial {
			state.hue, state.saturation, state.brightness = colorHSV(state.initial)
			publish(state.initial)
		} else {
			closePicker()
		}
	}
}

func (d *desktop) settingPickerChannels(ctx *n.Context, state *settingPickerState, publish func(n.Color)) {
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Padding(4, 10, 0, 23).Gap(4).Children(func() {
		lightness := state.brightness * (1 - state.saturation/2)
		saturation := float64(0)
		if lightness > 0 && lightness < 1 {
			saturation = (state.brightness - lightness) / min(lightness, 1-lightness)
		}
		keys, values, labels, maximums := []string{"red", "green", "blue"}, []int{int(state.color.R), int(state.color.G), int(state.color.B)}, []string{"R", "G", "B"}, []int{255, 255, 255}
		if state.format == 1 {
			keys = []string{"hue", "saturation", "lightness"}
			values = []int{int(math.Round(state.hue)) % 360, int(math.Round(saturation * 100)), int(math.Round(lightness * 100))}
			labels = []string{"H", "S", "L"}
			maximums = []int{359, 100, 100}
		}
		n.Row(ctx).Width(171).Height(32).Gap(7).Children(func() {
			if state.format == 2 {
				field := n.Box(ctx).FillWidth()
				draft := n.Local(field, "hex", func() string { return pickerHex(state.color) })
				last := n.Local(field, "color", func() string { return pickerHex(state.color) })
				if *last != pickerHex(state.color) {
					*last = pickerHex(state.color)
					*draft = *last
				}
				field.Children(func() {
					input := d.settingPickerInput(ctx, draft, tr.ColorPickerLabel("hex"), 7)
					pickerSelectOnFocus(input, *draft)
					digits := strings.TrimPrefix(*draft, "#")
					if digits != "" {
						if v, err := strconv.ParseUint(digits, 16, 24); err == nil {
							publish(n.RGB(uint8(v>>16), uint8(v>>8), uint8(v)))
							*last = pickerHex(state.color)
						}
					}
					if input.FocusLeft() {
						*draft = pickerHex(state.color)
					}
				})
			} else {
				for index, key := range keys {
					field := n.Box(ctx.Key(key)).Grow(1).MinWidth(0)
					draft := n.Local(field, "channel", func() string {
						value := strconv.Itoa(values[index])
						if state.format == 1 && index > 0 {
							value += "%"
						}
						return value
					})
					last := n.Local(field, "channel-value", func() int { return values[index] })
					if *last != values[index] {
						*last = values[index]
						*draft = strconv.Itoa(values[index])
						if state.format == 1 && index > 0 {
							*draft += "%"
						}
					}
					field.Children(func() {
						limit := 3
						if state.format == 1 && index > 0 {
							limit = 4
						}
						input := d.settingPickerInput(ctx, draft, tr.ColorPickerLabel(key), limit)
						pickerSelectOnFocus(input, *draft)
						text := strings.TrimSuffix(*draft, "%")
						number, err := strconv.Atoi(text)
						if err == nil && number >= 0 && number <= maximums[index] && number != values[index] {
							if state.format == 0 {
								color := state.color
								switch index {
								case 0:
									color.R = uint8(number)
								case 1:
									color.G = uint8(number)
								case 2:
									color.B = uint8(number)
								}
								state.hue, state.saturation, state.brightness = colorHSV(color)
								publish(color)
							} else {
								h, s, l := state.hue, saturation, lightness
								switch index {
								case 0:
									h = float64(number)
								case 1:
									s = float64(number) / 100
								case 2:
									l = float64(number) / 100
								}
								v := l + s*min(l, 1-l)
								sv := 0.0
								if v > 0 {
									sv = 2 * (1 - l/v)
								}
								state.hue, state.saturation, state.brightness = h, sv, v
								publish(hsvColor(h, sv, v))
							}
							*last = number
						}
						if input.FocusLeft() {
							*draft = strconv.Itoa(values[index])
							if state.format == 1 && index > 0 {
								*draft += "%"
							}
						}
					})
				}
			}
		})
		format := d.theme.ButtonBase(ctx, false).Width(200).Height(24).Radius(2).Role(n.RoleStepper).Label(tr.ColorPickerLabel("format")).Range(1, 3, float64(state.format+1))
		if format.Hovered() {
			format.Background(t.Tokens.Color("state-hover"))
		}
		if format.Clicked() || format.Shortcut(0, n.KeyDown) || format.Shortcut(0, n.KeyRight) {
			state.format = (state.format + 1) % 3
			ctx.Invalidate()
			format.Focus()
		}
		if format.Shortcut(0, n.KeyUp) || format.Shortcut(0, n.KeyLeft) {
			state.format = (state.format + 2) % 3
			ctx.Invalidate()
		}
		format.Children(func() {
			n.Row(ctx).Width(171).Children(func() {
				if state.format == 2 {
					n.Text(ctx, "HEX").FillWidth().TextAlign(n.Center)
				} else {
					for _, label := range labels {
						n.Text(ctx, label).Grow(1).TextAlign(n.Center)
					}
				}
			})
			n.Icon(ctx, icons.Get("ArrowUpDownIcon", false)).Size(8, 12)
		})
	})
}

// Chromium selects a manual channel on first focus, retaining later caret clicks.
func pickerSelectOnFocus(input n.Element, value string) {
	focused := n.Local(input, "picker-selected-on-focus", func() bool { return false })
	if input.Focused() && !*focused {
		input.SetTextSelection(0, len(value))
	}
	*focused = input.Focused()
}

func (d *desktop) settingPickerInput(ctx *n.Context, value *string, label string, limit int) n.Element {
	t := d.theme
	input := n.TextInputBase(ctx, value).Label(label).FillWidth().MinWidth(0).Height(32).Padding(4, 8).Radius(2).MaxLength(limit).TextAlign(n.Center).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("foreground")).Background(t.Tokens.Color("popover")).Border(1, t.Tokens.Color("edge"))
	if input.Focused() {
		input.BorderColor(t.Tokens.Color("ring"))
	}
	input.FocusRing(false)
	return input
}
