package ui

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	n "github.com/egoist/mygo/ui"
)

// CommandItem carries a stable action ID separately from its searchable text.
// A selection requests the action; the feature still owns mutation and closure.
type CommandItem struct {
	ID, Value, Group, Label, Shortcut string
	Keywords                          []string
	Disabled                          bool
	Content                           func()
}

type CommandState struct {
	Selected  string
	query     string
	listKey   string
	navigated bool
}

// commandListKey keys the results by CommandOptions.ListKey.
type commandListKey struct{ value string }

// commandPointer is where the pointer was last seen to move, in window
// coordinates. It is known once the results have been laid out.
type commandPointer struct {
	x, y  float32
	known bool
}

// movedTo records the pointer's position and reports whether it moved there.
// Converting coordinates while a panel is scaled changes them slightly.
func (p *commandPointer) movedTo(x, y float32) bool {
	const tolerance = .1
	if p.known && max(x-p.x, p.x-x, y-p.y, p.y-y) < tolerance {
		return false
	}
	moved := p.known
	*p = commandPointer{x, y, true}
	return moved
}

type CommandOptions struct {
	// Input keeps the caller's retained field (for example Settings' InputGroup)
	// as the command input rather than replacing it when results appear.
	Input                            func(*n.Context, *string) n.Element
	Inline, HideEmpty, PreserveFocus bool
	Label, Placeholder, Empty        string
	Disabled, Loop, NoFilter         bool
	// NoInput drops the search field for a short fixed list. An invisible
	// focus owner keeps arrow, Home/End and Enter navigation.
	NoInput           bool
	PreferFirstResult bool
	// Initial stays the active option until the user moves or searches, also
	// when its item arrives late. Until then Enter chooses nothing.
	Initial              string
	MinHeight, MaxHeight float32
	// ListAtEdge gives the scrollbar its own gutter at the panel edge.
	ListAtEdge bool
	// FadeEdges indicates clipped results in a command dialog.
	FadeEdges bool
	// ListKey names what the results are drawn from, such as a chosen category.
	// Another key starts over at the first result, scrolled to the top.
	ListKey string
	// Transparent lets an enclosing panel supply the background.
	Transparent bool
	// Virtualize mounts only visible rows in large lists. GroupDescription identifies
	// the owning group for accessibility when its heading is a separate virtual row.
	Virtualize       bool
	GroupDescription func(string) string
	// GroupView builds a named group when its stable key differs from its visible heading.
	GroupView                func(*n.Context, string) n.Element
	StartContent, EndContent func()
	// Focus gives the input the focus back, as after a press on what opened
	// the list. Back is called for Left while there is no query.
	Focus                              bool
	Back                               func()
	BeforeInput, BeforeList, AfterList func()
	// Step is called with -1 or 1 for Left or Right where the caret has nowhere
	// to go: at the start or the end of the query, so on both sides without one.
	Step func(delta int)
	// InputFooter draws below the default search field, above the line that
	// divides the field from the results.
	InputFooter func()
	Filter      func(value, query string, keywords []string) float64
}

// Command lets the arrow keys move the active option
// while focus, text selection, composition and undo stay with the search input.
func (t *Theme) Command(ctx *n.Context, state *CommandState, query *string, items []CommandItem, o CommandOptions) string {
	chosen := ""
	const inset = 4
	root := n.Column(ctx).FillWidth().MinWidth(0).Radius(RadiusXL).Padding(inset).TextColor(t.Tokens.Color("popover-foreground")).FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize + 6)
	if o.Inline {
		// The caller's input can paint its focus ring outside the inline layout.
		root.Padding(0).Radius(0)
	} else {
		root.Clip()
		if !o.Transparent {
			root.Background(t.Tokens.Color("popover"))
		}
		if o.ListAtEdge {
			root.PaddingX(0)
		}
	}
	withInset := func(content func()) {
		if content == nil {
			return
		}
		if o.ListAtEdge && !o.Inline {
			n.Column(ctx).FillWidth().MinWidth(0).PaddingX(inset).Children(content)
		} else {
			content()
		}
	}
	root.Children(func() {
		withInset(o.BeforeInput)
		var input n.Element
		withInset(func() {
			if o.NoInput {
				input = n.Box(ctx).Key("command-keys").Size(0, 0).Focusable().TabStop(true).FocusRing(false).Label(o.Label)
			} else if o.Input != nil {
				input = o.Input(ctx, query)
			} else {
				input = t.commandInput(ctx, query, o.Label, o.Placeholder, o.StartContent, o.EndContent, o.InputFooter)
			}
		})
		input.Disabled(o.Disabled).Role(n.RoleComboBox).HasPopup(n.PopupListBox).Expanded(true).AutoComplete(n.AutoCompleteList)
		if !o.PreserveFocus {
			input.AutoFocus()
		}
		if o.Focus {
			input.Focus()
		}
		if o.Back != nil && *query == "" {
			if !o.NoInput {
				// The input takes the key, though its caret has nowhere to go.
				input.OnTextKey(func(key n.TextKey) bool {
					if key.Key != n.KeyLeft || key.Mods != 0 {
						return false
					}
					o.Back()
					return true
				})
			} else if input.Shortcut(0, n.KeyLeft) {
				o.Back()
			}
		}
		if o.Step != nil {
			start, end := input.TextSelection()
			length, composing := len([]rune(*query)), input.Composing()
			input.HandleInput(func(event n.InputEvent) bool {
				// A held key stops at the edge of the text instead of stepping on.
				if event.Kind != n.InputKeyDown || event.Mods != 0 || event.Repeat || composing || o.Disabled || start != end {
					return false
				}
				switch {
				case event.Key == n.KeyLeft && start == 0:
					o.Step(-1)
				case event.Key == n.KeyRight && end == length:
					o.Step(1)
				default:
					return false
				}
				return true
			})
		}
		type ranked struct {
			item  *CommandItem
			score float64
		}
		visible := []ranked{}
		filter := o.Filter
		if filter == nil {
			filter = commandScore
		}
		for i := range items {
			item := &items[i]
			score := float64(1)
			if !o.NoFilter && *query != "" {
				score = filter(item.Value, *query, item.Keywords)
			}
			if score > 0 {
				visible = append(visible, ranked{item, score})
			}
		}
		if !o.NoFilter && *query != "" {
			slices.SortStableFunc(visible, func(a, b ranked) int { return cmp.Compare(b.score, a.score) })
		}
		groups := []string{}
		byGroup := make(map[string][]*CommandItem)
		for _, row := range visible {
			group := row.item.Group
			if _, ok := byGroup[group]; !ok {
				groups = append(groups, group)
			}
			byGroup[group] = append(byGroup[group], row.item)
		}
		active := make([]string, 0, len(visible))
		for _, group := range groups {
			for _, item := range byGroup[group] {
				if !item.Disabled && !o.Disabled {
					active = append(active, item.ID)
				}
			}
		}
		queryChanged := state.query != *query || state.listKey != o.ListKey
		if queryChanged {
			state.query, state.listKey, state.Selected, state.navigated = *query, o.ListKey, "", false
		}
		if !slices.Contains(active, state.Selected) || !state.navigated && o.PreferFirstResult {
			state.Selected = ""
			if len(active) > 0 {
				state.Selected = active[0]
			}
		}
		if o.Initial != "" && !state.navigated && *query == "" {
			state.Selected = ""
			if slices.Contains(active, o.Initial) {
				state.Selected = o.Initial
			}
		}
		move := func(delta int) {
			if len(active) == 0 {
				return
			}
			i := slices.Index(active, state.Selected) + delta
			if o.Loop {
				i = (i + len(active)) % len(active)
			} else {
				i = max(0, min(len(active)-1, i))
			}
			state.Selected = active[i]
		}
		navigated := false
		if !input.Composing() && !o.Disabled {
			if input.Shortcut(0, n.KeyDown) || input.Shortcut(n.Ctrl, n.KeyN) || input.Shortcut(n.Ctrl, n.KeyJ) {
				move(1)
				navigated = true
			}
			if input.Shortcut(0, n.KeyUp) || input.Shortcut(n.Ctrl, n.KeyP) || input.Shortcut(n.Ctrl, n.KeyK) {
				move(-1)
				navigated = true
			}
			if len(active) > 0 && input.Shortcut(0, n.KeyHome) {
				state.Selected, navigated = active[0], true
			}
			if len(active) > 0 && input.Shortcut(0, n.KeyEnd) {
				state.Selected, navigated = active[len(active)-1], true
			}
			submitted := input.Submitted() || o.NoInput && input.Shortcut(0, n.KeyEnter)
			if submitted && slices.Contains(active, state.Selected) {
				chosen = state.Selected
			}
		}
		state.navigated = state.navigated || navigated && len(active) > 0
		withInset(o.BeforeList)
		// Above this size the results already fill the picker's viewport.
		virtual := o.Virtualize && len(visible) > 32
		// An unnamed group has no heading row.
		headings := 0
		for _, group := range groups {
			if group != "" {
				headings++
			}
		}
		var scroll *n.ListState
		var list n.Element
		listCtx := ctx.Key(commandListKey{o.ListKey})
		if virtual {
			viewport := n.Column(listCtx.Key("virtual-results")).FillWidth()
			scroll = n.Local(viewport, "scroll", func() n.ListState { return n.ListState{} })
			viewport.Children(func() {
				list = n.List(ctx, scroll, len(visible)+headings).
					FillWidth().Height(o.MaxHeight).Role(n.RoleListBox).Label(o.Label)
			})
		} else {
			list = t.CommandList(listCtx, o.Label, o.MinHeight, o.MaxHeight)
		}
		if o.FadeEdges {
			DialogScrollEdges(list, t.Tokens.Color("popover"))
		}
		if o.ListAtEdge {
			gutter := (n.ScrollbarStyle{}).Resolve(ctx.Theme()).TrackWidth
			if !o.Inline {
				list.PaddingStart(inset)
			}
			list.PaddingEnd(gutter)
		}
		input.Controls(list)
		// The first option and arrow navigation stay active until the pointer
		// actually moves. The position belongs to the root, as another ListKey
		// puts a new list under a resting pointer.
		pointer := n.Local(root, "pointer", func() commandPointer { return commandPointer{} })
		pointerMoved := false
		if root.LayoutBounds().W > 0 {
			x, y, _ := root.PointerPosition()
			pointerMoved = pointer.movedTo(root.LocalToWindow(x, y))
		}
		groupView := o.GroupView
		if groupView == nil {
			groupView = t.CommandGroup
		}
		var selectedRow n.Element
		option := func(ctx *n.Context, item CommandItem) {
			e := t.CommandOption(ctx.Key(item.ID), item, o.Disabled)
			if virtual {
				description := item.Group
				if o.GroupDescription != nil {
					description = o.GroupDescription(item.Group)
				}
				e.Description(description)
			}
			if pointerMoved && !navigated && !item.Disabled && !o.Disabled && e.Hovered() {
				state.Selected, state.navigated = item.ID, true
			}
			if e.Clicked() {
				input.Focus()
				state.Selected, chosen = item.ID, item.ID
			}
			if state.Selected == item.ID {
				selectedRow = e
			}
		}
		if virtual {
			type listRow struct {
				group string
				item  *CommandItem
			}
			rows := make([]listRow, 0, len(visible)+headings)
			type headingKey struct{ Group string }
			keys := make([]any, 0, cap(rows))
			selectedIndex := 0
			for _, group := range groups {
				if group != "" {
					rows = append(rows, listRow{group: group})
					keys = append(keys, headingKey{group})
				}
				for _, item := range byGroup[group] {
					if item.ID == state.Selected {
						selectedIndex = len(rows)
					}
					rows = append(rows, listRow{group: group, item: item})
					keys = append(keys, item.ID)
				}
			}
			// ListState retains its key function between frames.
			list.ItemKey(func(i int) any { return keys[i] })
			if navigated {
				scroll.ScrollIntoView(selectedIndex)
			} else if queryChanged {
				scroll.ScrollTo(0, n.Start)
			}
			list.Rows(func(row n.ListRow) {
				r := rows[row.Index]
				if r.item == nil {
					groupView(row.Context.Key(r.group), r.group)
					return
				}
				// The ends of the list keep the inset of a mounted group. A heading
				// brings its own at the top.
				var top, bottom float32
				if row.Index == 0 {
					top = inset
				}
				if row.Index == len(rows)-1 {
					bottom = inset
				}
				n.Box(row.Context).FillWidth().Padding(top, inset, bottom, inset).Children(func() {
					option(row.Context, *r.item)
				})
			})
		} else {
			list.Children(func() {
				n.Column(ctx.Key("command-results")).FillWidth().Children(func() {
					if len(visible) == 0 && !o.HideEmpty {
						t.CommandEmpty(ctx, o.Empty)
					}
					for _, group := range groups {
						groupView(ctx.Key(group), group).Children(func() {
							for _, item := range byGroup[group] {
								option(ctx, *item)
							}
						})
					}
				})
			})
		}
		if selectedRow.Valid() {
			selectedRow.AccessSelected(true).Background(t.Tokens.Color("state-hover"))
			input.ActiveDescendant(selectedRow)
			if navigated && !virtual {
				selectedRow.ScrollIntoView()
			}
		}
		withInset(o.AfterList)
	})
	return chosen
}

// CommandDialogOptions configures the modal and its placement.
type CommandDialogOptions struct {
	DialogOptions
	Centered bool // Use the dialog's centered layout instead of its one-third-height anchor.
}

// CommandDialog renders a modal with an edge-to-edge command surface.
func (t *Theme) CommandDialog(ctx *n.Context, state *DialogState, open *bool, options CommandDialogOptions, content func(n.Element)) {
	t.DialogContent(ctx, state, open, options.DialogOptions, func(panel n.Element) {
		if !options.Centered {
			panel.Absolute().LeftPercent(50).TopPercent(100.0/3).TranslatePercent(-50, 0)
		}
		panel.Padding(0).Gap(0).Clip()
		content(panel)
	})
}

func (t *Theme) CommandInput(ctx *n.Context, value *string, label, placeholder string, start func()) n.Element {
	return t.commandInput(ctx, value, label, placeholder, start, nil, nil)
}

// commandInput draws the search field with its line below. The optional start
// replaces the search icon, end follows the text, and footer sits between the
// field and the line.
func (t *Theme) commandInput(ctx *n.Context, value *string, label, placeholder string, start, end, footer func()) n.Element {
	var input n.Element
	frame := n.Column(ctx).FillWidth().BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border"))
	frame.Children(func() {
		// The line below completes the field's height of 44.
		row := n.Row(ctx).FillWidth().Height(43).AlignItems(n.Center)
		row.Children(func() {
			n.Box(ctx).Absolute().Left(12).TopPercent(50).TranslatePercent(0, -50).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				if start != nil {
					start()
				} else {
					n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				}
			})
			input = t.Input(ctx, value, FieldOptions{Label: label, Placeholder: placeholder, Bare: true}).FillWidth().Height(44).Padding(0, 12, 0, 40)
			// Search can sit flush against a clipped panel edge.
			t.fieldFocusRing(input, input, false, -2)
			if end != nil {
				row.PaddingEnd(8)
				input.Width(0).Grow(1)
				end()
			}
		})
		if footer != nil {
			footer()
		}
	})
	return input
}
func (t *Theme) CommandList(ctx *n.Context, label string, minimum, maximum float32) n.Element {
	if maximum <= 0 {
		maximum = 288
	}
	return n.Scroll(ctx).Column().FillWidth().MinHeight(minimum).MaxHeight(maximum).Role(n.RoleListBox).Label(label)
}
func (t *Theme) CommandEmpty(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FillWidth().PaddingY(32).TextAlign(n.Center).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
}
func (t *Theme) CommandGroup(ctx *n.Context, heading string) n.Element {
	group := n.Column(ctx).FillWidth().Padding(4).Role(n.RoleGroup).Label(heading)
	if heading != "" {
		group.Children(func() {
			n.Text(ctx, heading).Padding(6, 8).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground"))
		})
	}
	return group
}
func (t *Theme) CommandOption(ctx *n.Context, item CommandItem, disabled bool) n.Element {
	e := n.Row(ctx).Label(item.Label).Role(n.RoleOption).AccessSelected(false).Disabled(item.Disabled || disabled).Cursor(t.ActionCursor(item.Disabled || disabled)).DimDisabled(false).FillWidth().Padding(10, 12).Radius(RadiusLG).Gap(12).AlignItems(n.Center).FontSize(t.UIFontSize)
	if item.Disabled || disabled {
		e.Opacity(.5)
	}
	e.Children(func() {
		if item.Content != nil {
			item.Content()
		} else {
			n.Text(ctx, item.Label)
		}
		if item.Shortcut != "" {
			n.Box(ctx).Grow(1)
			t.CommandShortcut(ctx, item.Shortcut)
		}
	})
	return e
}
func (t *Theme) CommandSeparator(ctx *n.Context) n.Element {
	return t.Separator(ctx, false, true).MarginX(-4)
}
func (t *Theme) CommandShortcut(ctx *n.Context, text string) n.Element {
	return n.Text(ctx, text).FontSize((t.UIFontSize - 2)).LetterSpacing((t.UIFontSize - 2) * .1).TextColor(t.Tokens.Color("muted-foreground"))
}

func commandNormalize(text string) []rune {
	return []rune(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, strings.ToLower(text)))
}
