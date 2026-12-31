package ui

import (
	"embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

//go:embed emoji/*.json
var emojiFiles embed.FS

type emojiEntry struct {
	Names    []string `json:"n"`
	Code     string   `json:"u"`
	Variants []string `json:"v"`
}
type emojiCatalog struct {
	Categories map[string]struct {
		Name string `json:"name"`
	} `json:"categories"`
	Emojis map[string][]emojiEntry `json:"emojis"`
}

var emojiNavigation = func() map[string]*n.SVG {
	data, err := emojiFiles.ReadFile("emoji/navigation.json")
	if err != nil {
		panic(err)
	}
	raw := map[string]string{}
	if err = json.Unmarshal(data, &raw); err != nil {
		panic(err)
	}
	icons := map[string]*n.SVG{}
	for key, svg := range raw {
		icons[key] = n.MustParseSVG([]byte(svg))
	}
	return icons
}()
var emojiCatalogs = func() map[string]emojiCatalog {
	result := map[string]emojiCatalog{}
	for _, locale := range []string{"", "-zh", "-zh-hant", "-ja"} {
		data, err := emojiFiles.ReadFile("emoji/emojis" + locale + ".json")
		if err != nil {
			panic(err)
		}
		var catalog emojiCatalog
		if err = json.Unmarshal(data, &catalog); err != nil {
			panic(err)
		}
		result[locale] = catalog
	}
	return result
}()

const emojiColumns = 10

// emojiCategories are the categories of the catalogs in the order of the picker. The
// place of each is also the name of its icon.
var emojiCategories = []string{"smileys_people", "animals_nature", "food_drink", "travel_places", "activities", "objects", "symbols", "flags"}

// emojiRow is a row of the picker: the heading of a category, or up to emojiColumns
// emojis of it.
type emojiRow struct {
	category string
	emojis   []emojiEntry
}

// emojiRows lays out the emojis with a name that contains query.
func emojiRows(catalog emojiCatalog, query string) []emojiRow {
	var rows []emojiRow
	query = strings.ToLower(strings.TrimSpace(query))
	for _, category := range emojiCategories {
		var found []emojiEntry
		for _, e := range catalog.Emojis[category] {
			if slices.ContainsFunc(e.Names, func(name string) bool { return strings.Contains(strings.ToLower(name), query) }) {
				found = append(found, e)
			}
		}
		if len(found) == 0 {
			continue
		}
		rows = append(rows, emojiRow{category: category})
		for emojis := range slices.Chunk(found, emojiColumns) {
			rows = append(rows, emojiRow{category: category, emojis: emojis})
		}
	}
	return rows
}

// emojiPlace is a row of the picker and a column in it.
type emojiPlace struct{ row, column int }

// emojiNextTo is the place reached from one by a key: along the emojis in order, or up
// and down in the same column. It is the place itself where there is no other.
func emojiNextTo(rows []emojiRow, from emojiPlace, key n.Key) emojiPlace {
	step := 1
	if key == n.KeyLeft || key == n.KeyUp {
		step = -1
	}
	if key == n.KeyLeft || key == n.KeyRight {
		if to := from.column + step; to >= 0 && to < len(rows[from.row].emojis) {
			return emojiPlace{from.row, to}
		}
	}
	for row := from.row + step; row >= 0 && row < len(rows); row += step {
		last := len(rows[row].emojis) - 1
		switch {
		case last < 0: // A heading.
		case key == n.KeyLeft:
			return emojiPlace{row, last}
		case key == n.KeyRight:
			return emojiPlace{row, 0}
		default:
			return emojiPlace{row, min(from.column, last)}
		}
	}
	return from
}

// ProjectIconPickerState is the state of the popup. The surrounding form saves the
// preference, which the picker changes with every choice.
type ProjectIconPickerState struct {
	Open bool
	// Picture says that an automatic icon shows as the Project's own picture, which has
	// no color to choose.
	Picture           bool
	popover           MorphPopoverState
	tab, query, color string
	list              n.ListState
	// rows are the emojis found for rowsQuery in rowsLocale.
	rows                  []emojiRow
	rowsLocale, rowsQuery string
	// focus is the emoji to focus once its row is built, as only rows in view are.
	focus *emojiPlace
}

// ProjectIconPicker edits the source icon and emoji catalogs without a WebView.
func (t *Theme) ProjectIconPicker(ctx *n.Context, s *ProjectIconPickerState, value *c.ProjectIconPreference, tr i18n.Translator, disabled bool, preview func()) {
	trigger := t.Button(ctx, ButtonOptions{Label: tr.NavigationProjectIconChoose(), Variant: ButtonGhost, Size: "icon-xs", Disabled: disabled, Expanded: s.Open, Popup: n.PopupDialog, Children: preview})
	if trigger.Clicked() {
		if s.tab == "" {
			s.tab = "emoji"
			s.color = "neutral"
			if value.Kind == "icon" {
				s.tab = "icons"
			}
		}
		if value.Kind == "icon" {
			s.color = value.Color
		}
		s.Open = !s.Open
	}
	t.MorphPopover(ctx, &s.popover, trigger, &s.Open, 390, tr.NavigationProjectIconChoose(), func() {
		selectValue := func(v c.ProjectIconPreference) { *value = v; s.Open = false; trigger.Focus() }
		n.Column(ctx).FillWidth().Shrink(1).MinHeight(0).Padding(4).Gap(8).Children(func() {
			n.Row(ctx).FillWidth().Gap(4).Role(n.RoleTabList).Label(tr.NavigationProjectIconChoose()).Children(func() {
				for _, tab := range []struct{ id, label string }{{"emoji", tr.NavigationProjectIconEmoji()}, {"icons", tr.NavigationProjectIconIcons()}} {
					variant := ButtonGhost
					if s.tab == tab.id {
						variant = ButtonSecondary
					}
					b := t.Button(ctx, ButtonOptions{Label: tab.label, Variant: variant, Size: "sm", Disabled: !s.Open}).Role(n.RoleTab).AccessSelected(s.tab == tab.id).FontWeight(400)
					if b.Clicked() {
						s.tab = tab.id
						s.query = ""
					}
				}
				n.Box(ctx).Grow(1)
				if t.Button(ctx, ButtonOptions{Label: tr.NavigationProjectIconClear(), Variant: ButtonGhost, Size: "sm", Disabled: !s.Open || value.Kind == "automatic"}).FontWeight(400).Clicked() {
					selectValue(c.ProjectIconPreference{Kind: "automatic"})
				}
			})
			if s.tab == "icons" {
				t.Input(ctx, &s.query, FieldOptions{Label: tr.NavigationProjectIconSearchIcons(), Placeholder: tr.NavigationProjectIconSearchIcons()})
				n.Row(ctx).FillWidth().Justify(n.SpaceBetween).Padding(0, 4).Label(tr.NavigationProjectIconColor()).Children(func() {
					for _, color := range []string{"neutral", "red", "orange", "amber", "green", "blue", "violet", "pink"} {
						b := t.ButtonBase(ctx, !s.Open).Key(color).Label(tr.ProjectIconColor(color)).Size(32, 32).Radius(32 / 2.0).Center().AccessSelected(s.color == color)
						if s.color == color {
							b.Background(t.Tokens.Color("state-selected"))
						}
						t.focus(b, false)
						b.Children(func() { n.Box(ctx).Size(20, 20).Radius(20 / 2.0).Background(t.projectIconSwatch(color)) })
						if b.Clicked() {
							s.color = color
							// The color applies to the icon that shows, which is the folder without a
							// choice. An emoji or a picture stays until an icon is chosen.
							if value.Kind == "icon" {
								value.Color = color
							} else if value.Kind == "automatic" && !s.Picture {
								*value = c.ProjectIconPreference{Kind: "icon", Name: "folder", Color: color}
							}
						}
					}
				})
				n.Scroll(ctx).FillWidth().MaxHeight(256).Children(func() {
					n.Grid(ctx).FillWidth().Columns(8).Gap(4).Padding(4).Children(func() {
						for _, icon := range projectIconOptions {
							label := tr.ProjectIconName(icon.name)
							if !strings.Contains(strings.ToLower(icon.name+" "+label), strings.ToLower(strings.TrimSpace(s.query))) {
								continue
							}
							b := t.ButtonBase(ctx, !s.Open).Key(icon.name).Label(label).Height(36).Radius(RadiusMD).Center()
							if value.Kind == "icon" && value.Name == icon.name {
								b.Background(t.Tokens.Color("state-selected"))
							} else if b.Hovered() {
								b.Background(t.Tokens.Color("state-hover"))
							}
							t.focus(b, true)
							v := c.ProjectIconPreference{Kind: "icon", Name: icon.name, Color: s.color}
							b.Children(func() { t.ProjectIcon(ctx, v, false) })
							if b.Clicked() {
								selectValue(v)
							}
						}
					})
				})
			} else {
				t.emojiPicker(ctx, s, tr, func(glyph string) { selectValue(c.ProjectIconPreference{Kind: "emoji", Value: glyph}) })
			}
		})
	}, MorphPopoverOptions{Radius: RadiusXL, CollisionPadding: 12, TrapFocus: true})
}

// emojiPicker searches and lists the emojis. Only the rows in view are built, as all of
// the emojis take longer than a frame.
func (t *Theme) emojiPicker(ctx *n.Context, s *ProjectIconPickerState, tr i18n.Translator, choose func(glyph string)) {
	search := t.Input(ctx.Key("emoji-search"), &s.query, FieldOptions{Label: tr.NavigationProjectIconSearchEmoji(), Placeholder: tr.NavigationProjectIconSearchEmoji()}).AutoFocus()
	locale := ""
	if tr.Locale == "ja" {
		locale = "-ja"
	} else if tr.Locale == "zh-TW" || tr.Locale == "zh-HK" {
		locale = "-zh-hant"
	} else if strings.HasPrefix(tr.Locale, "zh") {
		locale = "-zh"
	}
	catalog := emojiCatalogs[locale]
	if s.rows == nil || s.rowsLocale != locale || s.rowsQuery != s.query {
		s.rows, s.rowsLocale, s.rowsQuery = emojiRows(catalog, s.query), locale, s.query
		s.list, s.focus = n.ListState{}, nil
	}
	// focus brings an emoji into view, so that the next frame builds and focuses it.
	focus := func(place emojiPlace) {
		s.focus = &place
		s.list.ScrollIntoView(place.row)
		ctx.AnimationFrame()
	}
	if len(s.rows) > 0 && !search.Composing() && search.Shortcut(0, n.KeyDown) {
		focus(emojiPlace{row: 1})
	}
	// The category at the top of the list is the current one.
	current := ""
	if top, _, _ := s.list.ScrollAnchor(); top < len(s.rows) {
		current = s.rows[top].category
	}
	n.Row(ctx).FillWidth().Justify(n.SpaceBetween).Children(func() {
		for i, category := range emojiCategories {
			row := slices.IndexFunc(s.rows, func(row emojiRow) bool { return row.category == category })
			b := t.ButtonBase(ctx, !s.Open || row < 0).Label(catalog.Categories[category].Name).Size(36, 32).Radius(RadiusMD).Center().AccessSelected(category == current)
			if category == current {
				b.Background(t.Tokens.Color("state-selected"))
			} else if b.Hovered() {
				b.Background(t.Tokens.Color("state-hover"))
			}
			t.focus(b, true)
			b.Children(func() { n.Icon(ctx, emojiNavigation[strconv.Itoa(i)]).Size(20, 20) })
			if b.Clicked() {
				s.list.ScrollTo(row, n.Start)
			}
		}
	})
	n.List(ctx, &s.list, len(s.rows)).FillWidth().Height(330).Shrink(1).MinHeight(0).Rows(func(item n.ListRow) {
		ctx, row := item.Context, s.rows[item.Index]
		if row.emojis == nil {
			n.Text(ctx, catalog.Categories[row.category].Name).Padding(8, 4).FillWidth()
			return
		}
		n.Grid(ctx).FillWidth().Columns(emojiColumns).Children(func() {
			for column, entry := range row.emojis {
				label := entry.Code
				if len(entry.Names) > 0 {
					label = entry.Names[len(entry.Names)-1]
				}
				place, glyph := emojiPlace{item.Index, column}, emojiGlyph(entry.Code)
				b := t.ButtonBase(ctx, !s.Open).Key(entry.Code).Label(label).Height(36).Radius(RadiusMD).Center()
				if s.focus != nil && *s.focus == place {
					s.focus = nil
					b.Focus()
				}
				if b.Hovered() || b.Focused() {
					b.Background(t.Tokens.Color("state-hover"))
				}
				t.focus(b, true)
				if b.Focused() {
					for _, key := range []n.Key{n.KeyLeft, n.KeyRight, n.KeyUp, n.KeyDown} {
						if !b.Shortcut(0, key) {
							continue
						}
						if next := emojiNextTo(s.rows, place, key); next != place {
							focus(next)
						} else if key == n.KeyUp {
							search.Focus()
						}
					}
				}
				b.Children(func() { n.Text(ctx, glyph).FontSize(20) })
				if b.Clicked() {
					choose(glyph)
				}
			}
		})
	})
}

func emojiGlyph(code string) string {
	var b strings.Builder
	for _, part := range strings.Split(code, "-") {
		r, err := strconv.ParseInt(part, 16, 32)
		if err == nil {
			b.WriteRune(rune(r))
		}
	}
	return b.String()
}
