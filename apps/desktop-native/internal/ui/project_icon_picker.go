package ui

import (
	"embed"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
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

// ProjectIconPickerState owns uncommitted picker state. The surrounding form
// remains responsible for saving its preference; dismissing this popup never writes.
type ProjectIconPickerState struct {
	Open              bool
	popover           MorphPopoverState
	tab, query, color string
	category          string
	scroll            n.ScrollState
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
				s.color = value.Color
			}
		}
		s.Open = !s.Open
	}
	t.MorphPopover(ctx, &s.popover, trigger, &s.Open, 390, tr.NavigationProjectIconChoose(), func() {
		selectValue := func(v c.ProjectIconPreference) { *value = v; s.Open = false; trigger.Focus() }
		n.Column(ctx).FillWidth().Padding(4).Gap(8).Children(func() {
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
						b := n.ButtonBase(ctx).Key(color).Label(tr.ProjectIconColor(color)).Size(32, 32).Radius(999).Center().AccessSelected(s.color == color).Disabled(!s.Open)
						if s.color == color {
							b.Background(t.Tokens.Color("state-selected"))
						}
						t.focus(b, false)
						b.Children(func() { n.Box(ctx).Size(20, 20).Radius(999).Background(t.projectIconSwatch(color)) })
						if b.Clicked() {
							s.color = color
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
							b := n.ButtonBase(ctx).Key(icon.name).Label(label).Height(36).Radius(8).Center().Disabled(!s.Open)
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
				search := t.Input(ctx.Key("emoji-search"), &s.query, FieldOptions{Label: tr.NavigationProjectIconSearchEmoji(), Placeholder: tr.NavigationProjectIconSearchEmoji()}).AutoFocus()
				const columns = 10
				var choices []n.Element
				var rowStarts []int
				targetRow, targetColumn := -1, 0
				next := -1
				if !search.Composing() && search.Shortcut(0, n.KeyDown) {
					next = 0
				}
				locale := ""
				if tr.Locale == "ja" {
					locale = "-ja"
				} else if tr.Locale == "zh-TW" || tr.Locale == "zh-HK" {
					locale = "-zh-hant"
				} else if strings.HasPrefix(tr.Locale, "zh") {
					locale = "-zh"
				}
				catalog := emojiCatalogs[locale]
				categories := []string{"smileys_people", "animals_nature", "food_drink", "travel_places", "activities", "objects", "symbols", "flags"}
				n.Row(ctx).FillWidth().Justify(n.SpaceBetween).Children(func() {
					for i, category := range categories {
						icon := emojiNavigation[strconv.Itoa(i)]
						b := n.ButtonBase(ctx).Label(catalog.Categories[category].Name).Size(24, 24).Center().Disabled(!s.Open)
						b.Children(func() { n.Icon(ctx, icon).Size(16, 16) })
						if b.Clicked() {
							s.category = category
						}
					}
				})
				n.Scroll(ctx).FillWidth().Height(330).TrackScroll(&s.scroll).Children(func() {
					n.Column(ctx).FillWidth().Children(func() {
						for _, category := range categories {
							entries := []emojiEntry{}
							query := strings.ToLower(strings.TrimSpace(s.query))
							for _, e := range catalog.Emojis[category] {
								for _, name := range e.Names {
									if strings.Contains(strings.ToLower(name), query) {
										entries = append(entries, e)
										break
									}
								}
							}
							if len(entries) == 0 {
								continue
							}
							heading := n.Text(ctx, catalog.Categories[category].Name).Padding(8, 4).FillWidth()
							if s.category == category {
								heading.ScrollIntoView()
								s.category = ""
							}
							n.Grid(ctx).FillWidth().Columns(columns).Children(func() {
								for i, entry := range entries {
									column := i % columns
									if column == 0 {
										rowStarts = append(rowStarts, len(choices))
									}
									label := entry.Code
									if len(entry.Names) > 0 {
										label = entry.Names[len(entry.Names)-1]
									}
									glyph := emojiGlyph(entry.Code)
									b := n.ButtonBase(ctx).Key(entry.Code).Label(label).Height(36).Radius(8).Center().Disabled(!s.Open)
									if b.Hovered() || b.Focused() {
										b.Background(t.Tokens.Color("state-hover"))
									}
									t.focus(b, true)
									if b.Focused() {
										index := len(choices)
										switch {
										case b.Shortcut(0, n.KeyLeft):
											next = max(0, index-1)
										case b.Shortcut(0, n.KeyRight):
											next = index + 1
										case b.Shortcut(0, n.KeyUp):
											if len(rowStarts) == 1 {
												search.Focus()
											} else {
												targetRow, targetColumn = len(rowStarts)-2, column
											}
										case b.Shortcut(0, n.KeyDown):
											targetRow, targetColumn = len(rowStarts), column
										}
									}
									choices = append(choices, b)
									b.Children(func() { n.Text(ctx, glyph).FontSize(20) })
									if b.Clicked() {
										selectValue(c.ProjectIconPreference{Kind: "emoji", Value: glyph})
									}
								}
							})
						}
					})
				})
				if targetRow >= 0 && targetRow < len(rowStarts) {
					end := len(choices)
					if targetRow+1 < len(rowStarts) {
						end = rowStarts[targetRow+1]
					}
					next = min(rowStarts[targetRow]+targetColumn, end-1)
				}
				if next >= 0 && len(choices) > 0 {
					choices[min(next, len(choices)-1)].Focus().ScrollIntoView()
				}
			}
		})
	}, MorphPopoverOptions{Radius: 16, CollisionPadding: 12, TrapFocus: true})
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
