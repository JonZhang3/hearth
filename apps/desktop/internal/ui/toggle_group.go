package ui

import (
	"slices"

	n "github.com/egoist/mygo/ui"
)

// ToggleGroupItem retains its value identity when items are reordered.
type ToggleGroupItem struct {
	Value, Label string
	Disabled     bool
	Render       func(*n.Context)
}

// ToggleGroupOptions follows the shared group rather than imposing radio
// selection: single-choice groups allow their selected item to be deselected.
type ToggleGroupOptions struct {
	Label, Size                 string
	Outline, Disabled, Vertical bool
	Wrap                        bool
	Spacing                     *float32
	Segmented                   *bool
	// Controlled lets the owner accept or reject a requested selection.
	Controlled    bool
	OnValueChange func([]string)
}

// ToggleGroupSingle maps the source's type="single", including its empty value.
func (t *Theme) ToggleGroupSingle(c *n.Context, value *string, items []ToggleGroupItem, o ToggleGroupOptions) n.Element {
	values := []string{}
	if *value != "" {
		values = append(values, *value)
	}
	return t.toggleGroup(c, values, items, o, false, func(next []string) {
		if !o.Controlled {
			*value = ""
			if len(next) > 0 {
				*value = next[0]
			}
		}
		if o.OnValueChange != nil {
			o.OnValueChange(next)
		}
	})
}

// ToggleGroupMultiple changes only the selected item; keyboard navigation moves
// focus without silently enabling another formatting or filtering action.
func (t *Theme) ToggleGroupMultiple(c *n.Context, values *[]string, items []ToggleGroupItem, o ToggleGroupOptions) n.Element {
	return t.toggleGroup(c, *values, items, o, true, func(next []string) {
		if !o.Controlled {
			*values = slices.Clone(next)
		}
		if o.OnValueChange != nil {
			o.OnValueChange(next)
		}
	})
}

func (t *Theme) toggleGroup(c *n.Context, values []string, items []ToggleGroupItem, o ToggleGroupOptions, multiple bool, change func([]string)) n.Element {
	spacing := float32(2)
	if o.Spacing != nil {
		spacing = *o.Spacing
	}
	segmented := !multiple
	if o.Segmented != nil {
		segmented = *o.Segmented
	}
	orientation := n.Horizontal
	root := n.Row(c).AlignItems(n.Center).AlignSelf(n.Start).Role(n.RoleGroup).Label(o.Label).Gap(spacing * 4).Radius(RadiusFull)
	if o.Wrap {
		root.Wrap()
	}
	if o.Vertical {
		orientation = n.Vertical
		root.Column().AlignItems(n.Stretch).Radius(RadiusXL)
	}
	if multiple {
		root.Role(n.RoleToolbar)
	} else {
		root.Role(n.RoleRadioGroup)
	}
	root.FocusGroup(orientation)
	if segmented {
		fill := t.Tokens.Color("state-hover")
		if t.Tokens.Dark {
			fill = t.Tokens.Color("sunken")
		}
		root.Padding(2).Gap(2).Background(fill)
		if !o.Vertical {
			root.Wrap().MaxWidthPercent(100).Radius(Radius2XL)
		}
	}
	root.Children(func() {
		for i, item := range items {
			selected := slices.Contains(values, item.Value)
			before := selected
			ctx := c.Key(item.Value)
			e := t.Toggle(ctx, &selected, ToggleOptions{Label: item.Label, Size: o.Size, Outline: o.Outline, Disabled: o.Disabled || item.Disabled, Children: func() {
				if item.Render != nil {
					item.Render(ctx)
				} else {
					n.Text(ctx, item.Label).MaxLines(1)
				}
			}})
			if !multiple {
				e.Role(n.RoleRadio).Checked(before)
			}
			if segmented {
				fill := n.Transparent
				if e.Hovered() {
					fill = t.Tokens.Color("state-hover")
				}
				if before {
					fill = t.Tokens.Color("raised")
					t.Tokens.Elevate(e, "raised")
				} else {
					e.NoShadow()
				}
				e.Background(t.color(e, "group-fill", fill, false)).TextColor(t.Tokens.Color("foreground"))
				if o.Outline {
					e.Border(1, n.Transparent)
				}
			}
			if spacing == 0 {
				e.Radius(0).PaddingX(8)
				first, last := float32(0), float32(0)
				if i == 0 {
					first = 999
					if o.Vertical {
						first = 10
					}
				}
				if i == len(items)-1 {
					last = 999
					if o.Vertical {
						last = 10
					}
				}
				if o.Vertical {
					e.Radius(first, first, last, last)
				} else {
					e.Radius(first, last, last, first)
				}
			}
			if selected != before {
				next := slices.Clone(values)
				if multiple {
					if selected {
						next = append(next, item.Value)
					} else {
						next = slices.DeleteFunc(next, func(v string) bool { return v == item.Value })
					}
				} else {
					next = nil
					if selected {
						next = []string{item.Value}
					}
				}
				change(next)
			}
		}
	})
	return root
}
