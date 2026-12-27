package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// pluginSettingsView is the plugin list and, while one is selected, its page.
type pluginSettingsView struct {
	entries []c.ServicePlugin
	// stale asks for another read after the one that is loading.
	loading, stale bool
	err            error
	subscribed     bool
	query          string
	filter         string          // "all" or "added"
	selected       string          // The ID of the plugin whose page is open.
	allSkills      bool            // The page lists every Skill.
	openSkills     map[string]bool // The unfolded ones, by name.
	toolGroups     map[string]*pluginToolGroup
	copied         time.Time // The server's address was copied until then.
	pending        map[string]bool
	// scanning tells that Runtime is asking the agents for their own servers,
	// which takes seconds.
	scanning bool
	menu     u.ContextMenuState
	// accountMenus are the menus of the accounts, by their ID.
	accountMenus map[string]*u.ContextMenuState
	dialog       pluginDialog
	reader       pluginSkillReader
}

// pluginCopy is what Hearth itself says about a plugin.
type pluginCopy struct {
	tagline, about string
	examples       []string
	skills         map[string]string // One line by Skill name.
}

func (d *desktop) pluginCopy(id string) pluginCopy {
	tr := d.tr
	switch id {
	case "supabase":
		return pluginCopy{
			tagline: tr.SettingsPluginsServicesSupabaseTagline(), about: tr.SettingsPluginsServicesSupabaseAbout(),
			examples: []string{tr.SettingsPluginsServicesSupabaseExamplesTables(), tr.SettingsPluginsServicesSupabaseExamplesLogs(), tr.SettingsPluginsServicesSupabaseExamplesSecurity()},
			skills:   map[string]string{"supabase": tr.SettingsPluginsServicesSupabaseSkillsSupabase(), "supabase-postgres-best-practices": tr.SettingsPluginsServicesSupabaseSkillsPostgres()},
		}
	case "github":
		return pluginCopy{
			tagline: tr.SettingsPluginsServicesGithubTagline(), about: tr.SettingsPluginsServicesGithubAbout(),
			examples: []string{tr.SettingsPluginsServicesGithubExamplesReview(), tr.SettingsPluginsServicesGithubExamplesChecks(), tr.SettingsPluginsServicesGithubExamplesIssues()},
		}
	case "cloudflare":
		return pluginCopy{
			tagline: tr.SettingsPluginsServicesCloudflareTagline(), about: tr.SettingsPluginsServicesCloudflareAbout(),
			examples: []string{tr.SettingsPluginsServicesCloudflareExamplesDeploy(), tr.SettingsPluginsServicesCloudflareExamplesDns(), tr.SettingsPluginsServicesCloudflareExamplesErrors()},
			skills: map[string]string{
				"agents-sdk":                   tr.SettingsPluginsServicesCloudflareSkillsAgentsSdk(),
				"artifacts":                    tr.SettingsPluginsServicesCloudflareSkillsArtifacts(),
				"basin":                        tr.SettingsPluginsServicesCloudflareSkillsBasin(),
				"cf-cli":                       tr.SettingsPluginsServicesCloudflareSkillsCfCli(),
				"cloudflare":                   tr.SettingsPluginsServicesCloudflareSkillsCloudflare(),
				"cloudflare-app-bootstrap":     tr.SettingsPluginsServicesCloudflareSkillsCloudflareAppBootstrap(),
				"cloudflare-email-service":     tr.SettingsPluginsServicesCloudflareSkillsCloudflareEmailService(),
				"cloudflare-one":               tr.SettingsPluginsServicesCloudflareSkillsCloudflareOne(),
				"cloudflare-one-migrations":    tr.SettingsPluginsServicesCloudflareSkillsCloudflareOneMigrations(),
				"durable-objects":              tr.SettingsPluginsServicesCloudflareSkillsDurableObjects(),
				"flagship":                     tr.SettingsPluginsServicesCloudflareSkillsFlagship(),
				"frameworks-on-cloudflare":     tr.SettingsPluginsServicesCloudflareSkillsFrameworksOnCloudflare(),
				"gateway-workers":              tr.SettingsPluginsServicesCloudflareSkillsGatewayWorkers(),
				"k2":                           tr.SettingsPluginsServicesCloudflareSkillsK2(),
				"nextjs-on-cloudflare":         tr.SettingsPluginsServicesCloudflareSkillsNextjsOnCloudflare(),
				"programmable-flow-protection": tr.SettingsPluginsServicesCloudflareSkillsProgrammableFlowProtection(),
				"sandbox-migrate-to-next":      tr.SettingsPluginsServicesCloudflareSkillsSandboxMigrateToNext(),
				"sandbox-next":                 tr.SettingsPluginsServicesCloudflareSkillsSandboxNext(),
				"sandbox-stable":               tr.SettingsPluginsServicesCloudflareSkillsSandboxStable(),
				"turnstile-spin":               tr.SettingsPluginsServicesCloudflareSkillsTurnstileSpin(),
				"web-perf":                     tr.SettingsPluginsServicesCloudflareSkillsWebPerf(),
				"workers-best-practices":       tr.SettingsPluginsServicesCloudflareSkillsWorkersBestPractices(),
				"workers-development":          tr.SettingsPluginsServicesCloudflareSkillsWorkersDevelopment(),
				"workers-profiling":            tr.SettingsPluginsServicesCloudflareSkillsWorkersProfiling(),
				"wrangler":                     tr.SettingsPluginsServicesCloudflareSkillsWrangler(),
			},
		}
	}
	return pluginCopy{}
}

// enterPlugins refreshes the page when it opens. Runtime decides whether the
// last look for new versions is recent enough.
func (d *desktop) enterPlugins() {
	d.loadPlugins()
	if d.client == nil {
		return
	}
	go func() {
		// Finding one publishes plugins.changed. No answer changes nothing here.
		_ = d.client.Request(context.Background(), "plugins.checkUpdates", map[string]any{}, nil)
	}()
	d.scanPlugins()
}

// recheckPlugins follows what the user did on a service's page meanwhile, such
// as choosing repositories, while its state is on screen.
func (d *desktop) recheckPlugins() {
	waiting := d.settings.open && d.settings.section == "plugins" && slices.ContainsFunc(d.settings.plugins.entries, func(plugin c.ServicePlugin) bool {
		return slices.ContainsFunc(plugin.Accounts, func(account c.ServicePluginAccount) bool { return account.State == c.ServicePluginNoRepositories })
	})
	waiting = waiting || slices.ContainsFunc(d.chatServices.plugins, func(plugin c.ChatPlugin) bool { return plugin.Account.State == c.ServicePluginNoRepositories })
	if waiting {
		go func() { _ = d.client.Request(context.Background(), "plugins.checkUpdates", map[string]any{}, nil) }()
	}
}

// scanPlugins looks for the servers the agents have of their own. What each
// agent has shows as soon as it is known.
func (d *desktop) scanPlugins() {
	s := &d.settings.plugins
	if s.scanning {
		return
	}
	s.scanning = true
	go func() {
		var entries []c.ServicePlugin
		err := d.client.Request(context.Background(), "plugins.scan", map[string]any{}, &entries)
		mygo.RunOnMain(func() {
			s.scanning = false
			if err == nil {
				s.entries = entries
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) loadPlugins() {
	s := &d.settings.plugins
	if d.client == nil {
		return
	}
	if !s.subscribed {
		s.subscribed = true
		d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
			if event.Event.Type == "plugins.changed" {
				mygo.RunOnMain(func() {
					if d.settings.open && d.settings.section == "plugins" {
						d.loadPlugins()
					}
				})
			}
		})
	}
	if s.loading {
		s.stale = true
		return
	}
	s.loading, s.stale = true, false
	go func() {
		var entries []c.ServicePlugin
		err := d.client.Request(context.Background(), "plugins.list", map[string]any{}, &entries)
		mygo.RunOnMain(func() {
			s.loading, s.err = false, err
			if err == nil {
				s.entries = entries
			}
			if s.stale {
				d.loadPlugins()
			}
			d.window.Invalidate()
		})
	}()
}

// changePlugin asks Runtime for one change and shows the plugin it returns.
// done, when set, runs after a change that succeeded.
func (d *desktop) changePlugin(method string, in c.ServicePluginRequest, done func(c.ServicePlugin)) {
	s := &d.settings.plugins
	if d.client == nil || s.pending[in.ID] {
		return
	}
	if s.pending == nil {
		s.pending = map[string]bool{}
	}
	s.pending[in.ID] = true
	go func() {
		var plugin c.ServicePlugin
		err := d.client.Request(context.Background(), "plugins."+method, in, &plugin)
		mygo.RunOnMain(func() {
			delete(s.pending, in.ID)
			if err != nil {
				d.pluginError(err)
				// A switch already shows what was asked for.
				d.loadPlugins()
			} else {
				if i := s.index(in.ID); i >= 0 {
					s.entries[i] = plugin
				}
				if done != nil {
					done(plugin)
				}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) pluginError(err error) {
	var failure *c.RuntimeError
	if errors.As(err, &failure) && failure.Code == "PLUGIN_DOWNLOAD_FAILED" {
		d.toasts.Show(u.ToastError, d.tr.ErrorTitlesTogglePlugin(), u.ToastOptions{Description: d.skillUpdateReason(failure.Message)})
		return
	}
	d.toastError(d.tr.ErrorTitlesTogglePlugin(), err, "userErrors.settings")
}

func (s *pluginSettingsView) index(id string) int {
	return slices.IndexFunc(s.entries, func(p c.ServicePlugin) bool { return p.ID == id })
}

// openPlugin shows a plugin's page.
func (d *desktop) openPlugin(plugin c.ServicePlugin) {
	s := &d.settings.plugins
	s.selected, s.allSkills, s.openSkills, s.toolGroups = plugin.ID, false, nil, nil
	delete(d.settings.scroll, "plugins/"+plugin.ID)
}

// showPlugin opens the settings at a plugin's page.
func (d *desktop) showPlugin(ctx *n.Context, plugin string) {
	d.selectSettingsSection("plugins", "")
	d.showSettings(ctx)
	d.openPlugin(c.ServicePlugin{ID: plugin})
}

// reconnectPlugin opens the page of a plugin and signs in to an account again.
func (d *desktop) reconnectPlugin(ctx *n.Context, plugin, account string) {
	d.showPlugin(ctx, plugin)
	d.changePlugin("connect", c.ServicePluginRequest{ID: plugin, Account: account}, nil)
}

func (d *desktop) pluginCategoryLabel(category string) string {
	if category == plugins.CategoryCode {
		return d.tr.SettingsPluginsCategoriesCode()
	}
	return d.tr.SettingsPluginsCategoriesCloud()
}

func (d *desktop) pluginIcon(ctx *n.Context, id string, size float32) {
	t := d.theme
	mark, color := assets.ServiceIcon(id, t.Tokens.Color("foreground"))
	n.Box(ctx).Size(size, size).Shrink(0).Radius(size * .25).Center().Background(color.Alpha(.12)).AccessHidden(true).Children(func() {
		if mark == nil {
			n.Icon(ctx, icons.Get("PuzzleIcon", false)).Size(size/2, size/2).TextColor(t.Tokens.Color("icon"))
			return
		}
		n.Icon(ctx, mark).Size(size*.55, size*.55).TextColor(color)
	})
}

// pluginMark is an icon that stands for a word.
func (d *desktop) pluginMark(ctx *n.Context, icon, label, color string, size float32) {
	mark := n.Box(ctx.Key(icon)).Size(size, size).Shrink(0).Role(n.RoleImage).Label(label)
	mark.Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(size, size).TextColor(d.theme.Tokens.Color(color)).AccessHidden(true)
	})
	d.theme.Tooltip(ctx, mark, label)
}

// pluginMarks follow a plugin's name: that it is official, and in the list which
// agents reach the service without it.
func (d *desktop) pluginMarks(ctx *n.Context, plugin c.ServicePlugin, size float32, agents bool) {
	t, tr := d.theme, d.tr
	d.pluginMark(ctx, "CheckmarkBadge01Icon", tr.SettingsPluginsOfficial(), "info", size)
	if !agents {
		return
	}
	var kinds, names []string
	for _, own := range pluginOwnServers(plugin) {
		if plugin.Added() && !own[0].Kept {
			continue
		}
		names = append(names, own[0].ProviderName)
		if !slices.Contains(kinds, own[0].ProviderKind) {
			kinds = append(kinds, own[0].ProviderKind)
		}
	}
	if len(kinds) == 0 {
		return
	}
	label := tr.SettingsPluginsOwnFound(formatChatToolSummary(tr.Locale, names))
	marks := n.Row(ctx.Key("agents")).Shrink(0).Gap(6).AlignItems(n.Center).Role(n.RoleImage).Label(label)
	marks.Children(func() {
		for _, kind := range kinds {
			assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(size-2, size-2).Shrink(0).AccessHidden(true)
		}
	})
	t.Tooltip(ctx, marks, label)
}

// pluginStatus tells at the right whether the user added the plugin, or that it
// needs them.
func (d *desktop) pluginStatus(ctx *n.Context, plugin c.ServicePlugin) {
	expired := slices.ContainsFunc(plugin.Accounts, func(account c.ServicePluginAccount) bool { return account.State == c.ServicePluginSignInRequired })
	switch {
	case expired:
		d.pluginState(ctx, "Alert02Icon", d.tr.SettingsPluginsSignInRequired(), "warning-foreground")
	case plugin.Added():
		d.pluginState(ctx, "Tick02Icon", d.tr.SettingsPluginsAdded(), "success")
	}
}

// pluginState is a word, with an icon in the same color if there is one.
func (d *desktop) pluginState(ctx *n.Context, icon, label, color string) {
	t := d.theme
	n.Row(ctx.Key("status")).Shrink(0).Gap(4).AlignItems(n.Center).TextColor(t.Tokens.Color(color)).Children(func() {
		if icon != "" {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
		}
		n.Text(ctx, label).SingleLine()
	})
}

// pluginOwnServers groups the servers the agents have of their own by agent.
func pluginOwnServers(plugin c.ServicePlugin) [][]c.ServiceDuplicate {
	var groups [][]c.ServiceDuplicate
	for _, entry := range plugin.Own {
		i := slices.IndexFunc(groups, func(group []c.ServiceDuplicate) bool { return group[0].ProviderInstanceID == entry.ProviderInstanceID })
		if i < 0 {
			groups = append(groups, nil)
			i = len(groups) - 1
		}
		groups[i] = append(groups[i], entry)
	}
	return groups
}

func (d *desktop) settingsPluginsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	if s.entries == nil && !s.loading && s.err == nil {
		d.enterPlugins()
	}
	defer d.pluginDialogs(ctx)
	defer d.pluginSkillDialog(ctx)
	if i := s.index(s.selected); i >= 0 {
		d.pluginPage(ctx, s.entries[i], width)
		return
	}
	if s.filter == "" {
		s.filter = "all"
	}
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Row(ctx).FillWidth().Gap(16).Wrap().AlignItems(n.Center).Children(func() {
			n.Column(ctx).Grow(1).MinWidth(200).Children(func() {
				d.settingsPageTitle(ctx, tr.SettingsSectionsPlugins(), "plugins-overview")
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
		t.ToggleGroupSingle(ctx, &s.filter, []u.ToggleGroupItem{filterItem("all", tr.SettingsPluginsAll()), filterItem("added", tr.SettingsPluginsAdded())}, u.ToggleGroupOptions{
			Label: tr.SettingsPluginsFilter(), Controlled: true, Spacing: &spacing, Segmented: &segmented,
			OnValueChange: func(next []string) {
				if len(next) > 0 {
					s.filter = next[0]
				}
			},
		})
		switch {
		case s.entries == nil && s.err != nil:
			d.errorNotice(ctx, s.err, "userErrors.settings")
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonOutline}).Clicked() {
				s.err = nil
				d.loadPlugins()
			}
		case s.entries == nil:
			n.Row(ctx).FillWidth().Gap(14).Padding(12, 0).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
				t.SkeletonRadius(ctx, u.RadiusXL).Size(44, 44)
				n.Column(ctx).Grow(1).Gap(8).Children(func() {
					t.Skeleton(ctx).Width(128).Height(16)
					t.Skeleton(ctx).WidthPercent(50).Height(16)
				})
			})
		default:
			d.pluginGroups(ctx, width)
		}
	})
}

// pluginGroups lists the plugins that match the search and filter. A group
// without one is left out.
func (d *desktop) pluginGroups(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	query := normalizeSearch(s.query)
	found := false
	for _, category := range plugins.Categories {
		label := d.pluginCategoryLabel(category)
		var group []c.ServicePlugin
		for _, plugin := range s.entries {
			text := normalizeSearch(plugin.Name + " " + d.pluginCopy(plugin.ID).tagline + " " + label)
			if plugin.Category == category && (s.filter == "all" || plugin.Added()) && strings.Contains(text, query) {
				group = append(group, plugin)
			}
		}
		if len(group) == 0 {
			continue
		}
		found = true
		n.Column(ctx.Key("plugins-" + category)).FillWidth().Gap(8).Role(n.RoleGroup).Label(label).Children(func() {
			n.Text(ctx, label).FontWeight(600).Role(n.RoleHeading).Level(2)
			// Rows reach past the page's edges by their own padding, so their
			// icons line up with the headings.
			n.Row(ctx).Wrap().GapX(16).GapY(4).Margin(0, -12).Children(func() {
				for _, plugin := range group {
					d.pluginRow(ctx, plugin, d.pluginColumn(width+24, 16))
				}
			})
		})
	}
	if !found {
		n.Text(ctx, tr.SettingsPluginsNoResults()).FillWidth().Padding(48, 0).TextAlign(n.Center).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
	}
}

// pluginColumn is the width of one of two columns, or of the only one where
// two are too narrow.
func (d *desktop) pluginColumn(width, gap float32) float32 {
	if width < 560 {
		return width
	}
	return (width - gap) / 2
}

func (d *desktop) pluginRow(ctx *n.Context, plugin c.ServicePlugin, width float32) {
	t, tr := d.theme, d.tr
	row := t.ButtonBase(ctx.Key(plugin.ID), false).Row().Width(width).Padding(12).Gap(14).AlignItems(n.Center).Justify(n.Start).Radius(u.RadiusLG).Label(plugin.Name)
	if row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	row.Children(func() {
		d.pluginIcon(ctx, plugin.ID, 44)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
				n.Text(ctx, plugin.Name).MinWidth(0).SingleLine().FontWeight(500)
				d.pluginMarks(ctx, plugin, 16, true)
				if plugin.Update != nil {
					n.Text(ctx, tr.SettingsPluginsUpdateAvailable()).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("primary-text"))
				}
			})
			tagline := n.Text(ctx, d.pluginCopy(plugin.ID).tagline).FillWidth().SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			t.TooltipIfTruncated(ctx, tagline, tagline, d.pluginCopy(plugin.ID).tagline)
		})
		d.pluginStatus(ctx, plugin)
	})
	if row.Clicked() {
		d.openPlugin(plugin)
	}
}

// pluginDate reads the date of a version, which is a commit's.
func pluginDate(version c.ServicePluginVersion) (time.Time, bool) {
	date, err := time.Parse(time.RFC3339, version.Date)
	return date.Local(), err == nil
}
