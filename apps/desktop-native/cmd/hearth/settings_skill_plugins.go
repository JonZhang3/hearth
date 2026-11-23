package main

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

// skillPluginSettingsView follows plugins-settings.tsx: bundled plugins grouped
// by category, filtered and searched, each with a details dialog.
type skillPluginSettingsView struct {
	entries    []c.PluginSummary
	loading    bool
	err        error
	subscribed bool
	query      string
	filter     string // "all" or "enabled"
	pending    map[string]bool
	artwork    pluginArtwork
	detail     *c.PluginDetail
	detailOpen bool
	dialog     u.DialogState
	license    bool
}

var pluginCategories = []string{"development", "productivity", "design", "other"}

func (d *desktop) loadSkillPlugins(id string, enabled bool) {
	s := &d.settings.skillPlugins
	if d.client == nil {
		return
	}
	if !s.subscribed {
		s.subscribed = true
		d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
			if event.Event.Type == "plugins.changed" {
				mygo.RunOnMain(func() {
					if d.settings.open && d.settings.section == "plugins" {
						d.loadSkillPlugins("", false)
					}
				})
			}
		})
	}
	method := "plugins.list"
	params := map[string]any{}
	if id != "" {
		method = "plugins.setEnabled"
		params["pluginId"], params["enabled"] = id, enabled
		if s.pending == nil {
			s.pending = map[string]bool{}
		}
		s.pending[id] = true
	} else if s.loading {
		return
	} else {
		s.loading = true
	}
	go func() {
		var entries []c.PluginSummary
		err := d.client.Request(context.Background(), method, params, &entries)
		mygo.RunOnMain(func() {
			if id != "" {
				delete(s.pending, id)
				if err != nil {
					// A failed toggle keeps the list; the original reports it as a toast.
					d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.settings"), u.ToastOptions{})
				}
			} else {
				s.loading, s.err = false, err
			}
			if err == nil {
				s.entries = entries
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) readSkillPlugin(id string) {
	s := &d.settings.skillPlugins
	go func() {
		var detail c.PluginDetail
		err := d.client.Request(context.Background(), "plugins.read", map[string]any{"pluginId": id}, &detail)
		mygo.RunOnMain(func() {
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.settings"), u.ToastOptions{})
			} else {
				s.detail, s.detailOpen, s.license = &detail, true, false
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) pluginDescription(p c.PluginSummary) string {
	if slices.ContainsFunc(p.Components, func(component c.PluginComponent) bool {
		return component.QuickAction != nil && *component.QuickAction == "simplify"
	}) {
		return d.tr.ChatComposerSimplifyDescription()
	}
	return p.Description
}

func pluginName(p c.PluginSummary) string {
	if p.DisplayName != nil {
		return *p.DisplayName
	}
	return p.Name
}

func (d *desktop) pluginCategoryLabel(category string) string {
	tr := d.tr
	switch category {
	case "development":
		return tr.SettingsPluginsCategoriesDevelopment()
	case "productivity":
		return tr.SettingsPluginsCategoriesProductivity()
	case "design":
		return tr.SettingsPluginsCategoriesDesign()
	}
	return tr.SettingsPluginsCategoriesOther()
}

func (d *desktop) pluginIcon(ctx *n.Context, p c.PluginSummary) {
	s, t := &d.settings.skillPlugins, d.theme
	if p.Icon != nil {
		if image := s.artwork.image(*p.Icon); image != nil {
			n.Image(ctx, image).Size(48, 48).Shrink(0).Radius(u.RadiusXL).Clip().Fit(n.Cover).AccessHidden(true)
			return
		}
	}
	n.Box(ctx).Size(48, 48).Shrink(0).Radius(u.RadiusXL).Center().Background(t.Tokens.Color("muted")).Border(1, t.Tokens.Color("edge")).AccessHidden(true).Children(func() {
		n.Icon(ctx, icons.Get("PuzzleIcon", false)).Size(24, 24).TextColor(t.Tokens.Color("muted-foreground"))
	})
}

func (d *desktop) settingsSkillPluginsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.skillPlugins, d.theme, d.tr
	if s.entries == nil && !s.loading && s.err == nil {
		d.loadSkillPlugins("", false)
	}
	if s.filter == "" {
		s.filter = "all"
	}
	query := normalizeSearch(s.query)
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Row(ctx).FillWidth().Gap(16).Wrap().AlignItems(n.End).Children(func() {
			n.Column(ctx).Grow(1).MinWidth(240).Gap(8).Children(func() {
				d.settingsPageTitle(ctx, tr.SettingsSectionsPlugins(), "plugins-overview")
				n.Text(ctx, tr.SettingsPluginsDescription()).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
			})
			label := tr.SettingsPluginsSearch()
			t.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
				g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(12)
				g.Input(&s.query, u.FieldOptions{Label: label, Placeholder: label})
			}).Width(256).MaxWidthPercent(100)
		})
		filterItem := func(value, label string) u.ToggleGroupItem {
			return u.ToggleGroupItem{Value: value, Label: label, Render: func(c *n.Context) { n.Text(c, label).FontWeight(400).SingleLine() }}
		}
		spacing, segmented := float32(8), false
		t.ToggleGroupSingle(ctx, &s.filter, []u.ToggleGroupItem{filterItem("all", tr.SettingsPluginsAll()), filterItem("enabled", tr.SettingsPluginsEnabled())}, u.ToggleGroupOptions{
			Label: tr.SettingsPluginsFilter(), Controlled: true, Spacing: &spacing, Segmented: &segmented,
			OnValueChange: func(next []string) {
				if len(next) > 0 {
					s.filter = next[0]
				}
			},
		})
		switch {
		case s.err != nil:
			n.Text(ctx, tr.UserError(s.err, "userErrors.settings")).Padding(24, 0).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonOutline}).Clicked() {
				s.err = nil
				d.loadSkillPlugins("", false)
			}
		case s.entries == nil:
			n.Column(ctx).FillWidth().Gap(24).Role(n.RoleStatus).Children(func() {
				for range 2 {
					n.Row(ctx).FillWidth().Gap(14).Padding(12, 0).AlignItems(n.Center).Children(func() {
						t.Skeleton(ctx).Size(48, 48).Radius(u.RadiusXL)
						n.Column(ctx).Grow(1).Gap(8).Children(func() {
							t.Skeleton(ctx).Width(128).Height(16)
							t.Skeleton(ctx).WidthPercent(75).Height(16)
						})
					})
				}
			})
		default:
			any := false
			for _, category := range pluginCategories {
				var group []c.PluginSummary
				for _, p := range s.entries {
					own := "other"
					if p.Category != nil {
						own = *p.Category
					}
					text := normalizeSearch(strings.Join([]string{pluginName(p), p.Name, d.pluginDescription(p), d.pluginCategoryLabel(category)}, " "))
					if own == category && (s.filter == "all" || p.Enabled) && (query == "" || strings.Contains(text, query)) {
						group = append(group, p)
					}
				}
				if len(group) == 0 {
					continue
				}
				any = true
				d.pluginCategorySection(ctx, category, group, width)
			}
			if !any {
				n.Text(ctx, tr.SettingsPluginsNoResults()).FillWidth().Padding(48, 0).TextAlign(n.Center).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
			}
		}
	})
	d.pluginDetailDialog(ctx)
}

func (d *desktop) pluginCategorySection(ctx *n.Context, category string, group []c.PluginSummary, width float32) {
	s, t, tr := &d.settings.skillPlugins, d.theme, d.tr
	n.Column(ctx.Key("plugins-" + category)).FillWidth().Gap(16).Role(n.RoleGroup).Label(d.pluginCategoryLabel(category)).Children(func() {
		n.Row(ctx).Gap(8).AlignItems(n.Baseline).Children(func() {
			n.Text(ctx, d.pluginCategoryLabel(category)).FontWeight(500).Role(n.RoleHeading).Level(2)
			n.Text(ctx, strconv.Itoa(len(group))).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
		})
		// Two columns from the container width the original switches at (@2xl).
		columns := 1
		if width >= 672 {
			columns = 2
		}
		n.Row(ctx).FillWidth().Wrap().GapX(40).GapY(8).Children(func() {
			for _, p := range group {
				name := pluginName(p)
				row := n.Row(ctx.Key(p.ID)).Gap(12).Padding(12).AlignItems(n.Center).Radius(u.RadiusLG).MinWidth(0)
				if columns == 2 {
					row.Width((width - 40) / 2)
				} else {
					row.FillWidth()
				}
				if row.Hovered() || row.FocusWithin() {
					row.Background(t.Tokens.Color("state-hover"))
				}
				if d.settings.reveal == "plugin-"+p.ID {
					row.TabStop(false).Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
					d.settings.reveal = ""
				}
				row.Children(func() {
					open := t.ButtonBase(ctx, false).Grow(1).MinWidth(0).Gap(14).AlignItems(n.Center).Radius(u.RadiusLG).Label(tr.SettingsPluginsDetailsFor(name))
					open.Children(func() {
						d.pluginIcon(ctx, p)
						n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
							n.Text(ctx, name).FillWidth().SingleLine().FontWeight(500)
							n.Text(ctx, d.pluginDescription(p)).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
						})
					})
					if open.Clicked() {
						d.readSkillPlugin(p.ID)
					}
					enabled := p.Enabled
					if t.Switch(ctx, &enabled, u.SwitchOptions{Label: name, Disabled: s.pending[p.ID]}).Changed() {
						d.loadSkillPlugins(p.ID, enabled)
					}
				})
			}
		})
	})
}

var frontMatter = regexp.MustCompile(`^---\s*\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)`)

func (d *desktop) pluginDetailDialog(ctx *n.Context) {
	s, t, tr := &d.settings.skillPlugins, d.theme, d.tr
	if !s.detailOpen || s.detail == nil {
		s.detailOpen = false
		return
	}
	detail := *s.detail
	parts := []string{detail.Version}
	if detail.License != nil {
		parts = append(parts, *detail.License)
	}
	parts = append(parts, tr.SettingsPluginsBundled())
	opts := u.DialogOptions{Title: pluginName(detail.PluginSummary), Description: strings.Join(slices.DeleteFunc(parts, func(v string) bool { return v == "" }), " · "), CloseLabel: tr.CommonClose(), Width: 768, Scrollable: true}
	openLink := &md.Options{OnLink: func(url string) {
		if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
			_ = mygo.Shell.OpenExternal(url)
		}
	}}
	t.DialogContent(ctx, &s.dialog, &s.detailOpen, opts, func(_ n.Element) {
		t.DialogHeader(ctx).Children(func() {
			d.pluginIcon(ctx, detail.PluginSummary)
			t.DialogTitle(ctx, opts.Title)
			t.DialogDescription(ctx, opts.Description)
		})
		n.Column(ctx).FillWidth().Gap(24).Children(func() {
			var skills []string
			for _, component := range detail.Components {
				skills = append(skills, "Skill /hearth-"+detail.Name+":"+component.Invocation)
			}
			n.Text(ctx, strings.Join(skills, ", ")).FillWidth()
			md.View(ctx.Key("markdown"), strings.TrimSpace(frontMatter.ReplaceAllString(detail.Markdown, "")), openLink).FillWidth()
			if detail.Upstream != nil {
				md.View(ctx.Key("upstream"), *detail.Upstream, openLink).FillWidth()
			}
			if detail.LicenseText != nil {
				name := "LICENSE"
				if detail.License != nil {
					name = *detail.License
				}
				if t.Button(ctx, u.ButtonOptions{Label: name, Variant: u.ButtonGhost, Expanded: s.license}).Justify(n.Start).Clicked() {
					s.license = !s.license
				}
				if s.license {
					n.Text(ctx, *detail.LicenseText).FillWidth().Wrap()
				}
			}
		})
	})
}

func (d *desktop) revealSkillOwner(id string) {
	s := &d.settings.skillPlugins
	if !slices.ContainsFunc(s.entries, func(p c.PluginSummary) bool { return p.ID == id }) {
		s.entries, s.err = nil, nil
	}
	s.query, s.filter = "", "all"
	d.selectSettingsSection("plugins", "plugin-"+id)
}
