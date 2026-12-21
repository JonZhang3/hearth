package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

const (
	providerTabOverview      = "overview"
	providerTabModels        = "models"
	providerTabConfiguration = "configuration"
)

// providerSettingsPage shows the Provider list, or the detail page of the
// selected Provider.
func (d *desktop) providerSettingsPage(ctx *n.Context, width float32) {
	s := &d.settings.providers
	if s.settings == nil && s.err == nil {
		d.loadProviderSettings()
	}
	if s.cards == nil {
		s.cards = make(map[string]*providerSettingsCard)
	}
	usage := &d.providerUsage
	if !usage.loaded && !usage.refreshing && usage.lastOpenRefresh.IsZero() {
		usage.lastOpenRefresh = time.Now().Add(-time.Minute)
		d.requestProviderUsage(c.ProviderUsageRefresh{}, true)
	}
	if next := providerUsageNextChange(usage.values, ctx.Now(), false); next > 0 {
		ctx.After(next)
	}
	entries := d.sidebarProviders.entries
	d.routeProviderSettingsReveal(entries)
	if s.selected != "" {
		for _, entry := range entries {
			if entry.Config.InstanceID == s.selected {
				d.providerDetailPage(ctx.Key("provider-detail-"+s.selected), entry, width)
				return
			}
		}
		// A deleted Provider, or one no longer listed, returns to the list.
		if !d.sidebarProviders.loading {
			s.selected = ""
		}
	}
	d.providerListPage(ctx.Key("provider-list"), entries, width)
}

// routeProviderSettingsReveal opens the detail page and section that hold a
// setting found by search.
func (d *desktop) routeProviderSettingsReveal(entries []c.ProviderSettingsEntry) {
	s, reveal := &d.settings.providers, d.settings.reveal
	if !strings.HasPrefix(reveal, "provider-") {
		return
	}
	// General rows share the prefix; they are on the list page.
	for _, row := range d.providerGeneralRows() {
		if row.id == reveal {
			s.selected = ""
			return
		}
	}
	// Instance IDs may share a prefix, as codex and codex-work do.
	instance := ""
	for _, entry := range entries {
		id := entry.Config.InstanceID
		if strings.HasPrefix(reveal, "provider-"+id+"-") && len(id) > len(instance) {
			instance = id
		}
	}
	if instance == "" {
		s.selected = ""
		return
	}
	d.openProviderDetail(instance)
	switch strings.TrimPrefix(reveal, "provider-"+instance+"-") {
	case "status", "accounts":
		s.tab = providerTabOverview
	case "models":
		s.tab = providerTabModels
	default:
		s.tab = providerTabConfiguration
	}
}

func (d *desktop) openProviderDetail(instance string) {
	s := &d.settings.providers
	if s.selected == instance {
		return
	}
	s.selected, s.tab = instance, ""
	// The detail page opens at its top.
	delete(d.settings.scroll, "providers/"+instance)
}

func (d *desktop) providerCard(id string) *providerSettingsCard {
	s := &d.settings.providers
	if s.cards == nil {
		s.cards = make(map[string]*providerSettingsCard)
	}
	card := s.cards["provider-"+id]
	if card == nil {
		card = &providerSettingsCard{}
		s.cards["provider-"+id] = card
	}
	return card
}

func (d *desktop) providerSettingsProblems(ctx *n.Context) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	d.settingsFileProblems(ctx, "providers")
	for _, err := range []error{s.err, s.refreshError, d.sidebarProviders.err} {
		if err != nil {
			t.FieldError(ctx, tr.UserError(err, "userErrors.settings"))
		}
	}
	if s.settings != nil && s.settings.ConfigError != "" {
		t.FieldError(ctx, s.settings.ConfigError)
	}
	if s.settings == nil && s.err != nil {
		if d.settingButton(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost, Disabled: s.loading}).Clicked() {
			d.loadProviderSettings()
		}
	}
}

func (d *desktop) providerListPage(ctx *n.Context, entries []c.ProviderSettingsEntry, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.SettingsSectionsProviders()).Grow(1).MinWidth(0).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2 * 1.2).FontWeight(600).LetterSpacing(-.025 * t.UIFontSize * 2).Role(n.RoleHeading).Level(1)
			lastChecked := ""
			for _, entry := range entries {
				if entry.Snapshot != nil && entry.Snapshot.Status != "checking" && entry.Snapshot.CheckedAt > lastChecked {
					lastChecked = entry.Snapshot.CheckedAt
				}
			}
			if checked, err := time.Parse(time.RFC3339, lastChecked); err == nil {
				n.Text(ctx, tr.SettingsProvidersLastChecked(checked.Local().Format("15:04"))).MinWidth(0).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			}
			if d.providerRefreshButton(ctx, tr.SettingsProvidersRefreshAll(), "icon", s.refreshing != nil && *s.refreshing == "", s.refreshing != nil) {
				d.refreshProviderSettings("")
			}
		})
		d.providerSettingsProblems(ctx)
		d.providerSettingsSection(ctx, tr.SettingsProvidersGeneral(), func() {
			for i, row := range d.providerGeneralRows() {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key(row.id + "-edge"))
				}
				d.settingRow(ctx, row, width)
			}
		})
		d.providerSettingsSection(ctx, tr.SettingsSectionsProviders(), func() {
			if len(entries) == 0 {
				label := tr.SettingsProvidersEmpty()
				if d.sidebarProviders.loading {
					label = tr.SettingsProvidersLoading()
				}
				n.Text(ctx, label).Padding(16).Role(n.RoleStatus)
			}
			for i, entry := range entries {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key(entry.Config.InstanceID + "-edge"))
				}
				d.providerListRow(ctx.Key(entry.Config.InstanceID), entry)
			}
		})
	})
}

// providerMaintenanceAction is the install or update an enabled Provider
// offers, if any.
func providerMaintenanceAction(entry c.ProviderSettingsEntry) string {
	if !entry.Config.Enabled || entry.Snapshot == nil || entry.Snapshot.Status == "checking" {
		return ""
	}
	if !entry.Snapshot.Installed {
		return "install"
	}
	if entry.Maintenance.UpdateAvailable {
		return "update"
	}
	return ""
}

// providerStatusColors returns the status dot and status text colors.
func (d *desktop) providerStatusColors(glyph string) (dot, text n.Color) {
	t := d.theme
	dot, text = t.Tokens.Color("faint-foreground"), t.Tokens.Color("muted-foreground")
	switch glyph {
	case "CheckmarkCircle02Icon":
		dot = t.Tokens.Color("success")
	case "AlertCircleIcon", "CancelCircleIcon":
		dot, text = t.Tokens.Color("destructive"), t.Tokens.Color("destructive")
	}
	return dot, text
}

func (d *desktop) providerStatusDot(ctx *n.Context, color n.Color) {
	n.Box(ctx).Size(8, 8).Shrink(0).Radius(4).Background(color).AccessHidden(true)
}

// providerVersion shows the installed version, and the latest one when an
// update is available.
func (d *desktop) providerVersion(ctx *n.Context, entry c.ProviderSettingsEntry, action string) {
	t := d.theme
	if entry.Snapshot == nil || entry.Snapshot.Version == nil {
		return
	}
	n.Text(ctx, providerVersionLabel(*entry.Snapshot.Version)).SingleLine().FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
	if action == "update" && entry.Maintenance.LatestVersion != nil {
		n.Icon(ctx, icons.Get("ArrowRight02Icon", true)).Size(12, 12).TextColor(t.Tokens.Color("faint-foreground")).AccessHidden(true)
		n.Text(ctx, providerVersionLabel(*entry.Maintenance.LatestVersion)).SingleLine().FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
	}
}

// providerListRow opens the Provider's detail page when any part of it is
// clicked, except its own controls.
func (d *desktop) providerListRow(ctx *n.Context, entry c.ProviderSettingsEntry) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	id := entry.Config.InstanceID
	card := d.providerCard(id)
	action := providerMaintenanceAction(entry)
	method := preferredProviderMaintenanceMethod(entry, action)
	status, glyph, _ := d.providerSettingsStatus(entry)
	dot, color := d.providerStatusColors(glyph)
	row := n.Row(ctx).FillWidth().MinWidth(0).MinHeight(60).Padding(10, 12, 10, 20).Gap(12).AlignItems(n.Center).
		Cursor(t.ActionCursor(false))
	if row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	if row.Clicked() {
		d.openProviderDetail(id)
	}
	row.Children(func() {
		assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(20, 20).Shrink(0).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
				n.Text(ctx, entry.Config.DisplayName).MinWidth(0).SingleLine().FontWeight(500)
				d.providerVersion(ctx, entry, action)
				if action == "update" && method != nil {
					d.providerMaintenanceControl(ctx, entry, action, *method)
				}
			})
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(6).Children(func() {
				d.providerStatusDot(ctx, dot)
				n.Text(ctx, status).Shrink(0).SingleLine().TextColor(color).Role(n.RoleStatus)
				if entry.Snapshot != nil && entry.Config.Enabled && entry.Snapshot.Status != "checking" {
					d.providerAccountStatus(ctx, card, entry.Snapshot.Auth)
				} else {
					card.account, card.revealAccount = "", false
				}
			})
		})
		if entry.Config.Enabled {
			d.providerListUsage(ctx.Key("usage"), entry)
		}
		if action == "install" && method != nil {
			d.providerMaintenanceControl(ctx, entry, action, *method)
		}
		enabled := entry.Config.Enabled
		if t.Switch(ctx.Key("enabled"), &enabled, u.SwitchOptions{Label: tr.SettingsProvidersEnabled(), Disabled: card.saving}).Description(entry.Config.DisplayName).Changed() {
			d.saveProviderConfig(id, "enabled", enabled)
		}
		label := tr.SettingsProvidersOpenDetails(entry.Config.DisplayName)
		button := d.settingButton(ctx.Key("open"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Children: func() {
			n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).AccessHidden(true)
		}}).TextColor(t.Tokens.Color("muted-foreground"))
		if button.Clicked() {
			d.openProviderDetail(id)
		}
	})
	if card.err != nil && s.selected == "" {
		t.FieldError(ctx, tr.UserError(card.err, "userErrors.settings"))
	}
}

// providerListUsage shows how much of the tightest limit window is left,
// matching the status bar summary.
func (d *desktop) providerListUsage(ctx *n.Context, entry c.ProviderSettingsEntry) {
	t, tr := d.theme, d.tr
	value := d.providerEntryUsage(entry, ctx.Now())
	window := tightestProviderUsageWindow(value)
	if window == nil {
		return
	}
	name := providerUsageWindowName(tr, window, window == value.Session)
	n.Row(ctx).Width(112).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() {
		n.Box(ctx).Grow(1).MinWidth(0).Children(func() {
			d.providerQuotaBar(ctx, window, entry.Config.DisplayName+" "+name)
		})
		n.Text(ctx, fmt.Sprintf("%d%%", int(math.Round(100-window.UsedPercent)))).SingleLine().Shrink(0).MinWidth(34).TextAlign(n.End).
			FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(d.providerUsageTone(window)).AccessHidden(true)
	})
}

func (d *desktop) providerDetailPage(ctx *n.Context, entry c.ProviderSettingsEntry, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	id := entry.Config.InstanceID
	card := d.providerCard(id)
	action := providerMaintenanceAction(entry)
	method := preferredProviderMaintenanceMethod(entry, action)
	accounts, hasAccounts := d.providerAccountState(id)
	usage := d.providerUsageFor(id, accounts.ActiveAccountID, ctx.Now())
	hasUsage := hasAccounts && (usage.Session != nil || usage.Weekly != nil || usage.Status == "fetching")
	manualUpdate := action == "update" && method != nil && !method.Direct && method.CommandPreview != nil
	n.Column(ctx).FillWidth().Gap(24).Children(func() {
		// The back button sits outside the trail, nudged left so the trail
		// keeps the page's leading edge clear of the button's padding.
		n.Row(ctx).FillWidth().MinWidth(0).Gap(4).AlignItems(n.Center).Margin(0, 0, 0, -6).Children(func() {
			label := tr.CommonBack()
			back := d.settingButton(ctx.Key("back"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
				n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true)
			}}).TextColor(t.Tokens.Color("muted-foreground"))
			if t.Tooltip(ctx, back, label).Clicked() {
				s.selected = ""
			}
			d.providerDetailBreadcrumb(ctx, entry)
		})
		status, glyph, detail := d.providerSettingsStatus(entry)
		dot, color := d.providerStatusColors(glyph)
		header := n.Row(ctx).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Center).TabStop(false).Label(entry.Config.DisplayName)
		if d.settings.reveal == "provider-"+id+"-status" {
			header.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
			d.settings.reveal = ""
		}
		header.Children(func() {
			assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(32, 32).Shrink(0).AccessHidden(true)
			n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(10).Wrap().Children(func() {
					size := t.UIFontSize * 1.5
					n.Text(ctx, entry.Config.DisplayName).MinWidth(0).SingleLine().FontSize(size).FixedLineHeight(size * 1.25).FontWeight(600).LetterSpacing(-.02 * size).Role(n.RoleHeading).Level(1)
					d.providerVersion(ctx, entry, action)
					if action == "update" && method != nil {
						d.providerMaintenanceControl(ctx, entry, action, *method)
					}
				})
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(6).Wrap().Children(func() {
					d.providerStatusDot(ctx, dot)
					n.Text(ctx, status).SingleLine().TextColor(color).Role(n.RoleStatus)
					if detail != "" {
						d.settingInlineCodeText(ctx, detail).MinWidth(0).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
			})
			if action == "install" && method != nil {
				d.providerMaintenanceControl(ctx, entry, action, *method)
			}
			pending := s.refreshing != nil && (*s.refreshing == "" || *s.refreshing == id)
			if d.providerRefreshButton(ctx.Key("refresh"), tr.SettingsProvidersRefresh(), "icon", pending, s.refreshing != nil || !entry.Config.Enabled) {
				d.refreshProviderSettings(id)
			}
			enabled := entry.Config.Enabled
			if t.Switch(ctx.Key("enabled"), &enabled, u.SwitchOptions{Label: tr.SettingsProvidersEnabled(), Disabled: card.saving}).Changed() {
				d.saveProviderConfig(id, "enabled", enabled)
			}
		})
		d.providerSettingsProblems(ctx)
		if view := &d.settings.providers.accounts; view.err != nil {
			t.FieldError(ctx, tr.UserError(view.err, "userErrors.settings"))
			if d.settingButton(ctx.Key("accounts-retry"), u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost, Disabled: view.loading}).AlignSelf(n.Start).Clicked() {
				d.loadProviderAccounts()
			}
		}
		if card.err != nil {
			t.FieldError(ctx, tr.UserError(card.err, "userErrors.settings"))
		}
		tabs := []u.TabItem{}
		if hasAccounts || manualUpdate {
			tabs = append(tabs, u.TabItem{Value: providerTabOverview, Label: tr.SettingsProvidersOverview(), Content: func(ctx *n.Context) {
				d.providerOverviewTab(ctx, entry, accounts, hasAccounts, usage, hasUsage, method, manualUpdate)
			}})
		}
		tabs = append(tabs,
			u.TabItem{Value: providerTabModels, Label: tr.SettingsProvidersModels(), Content: func(ctx *n.Context) {
				n.Column(ctx).FillWidth().Gap(24).Children(func() {
					d.settingsProviderModels(ctx, entry, card, width)
					// An instance attached to a server uses that server's files.
					if entry.Config.Kind == "pi" || entry.Config.Kind == "opencode" && entry.Config.ServerURL == nil {
						d.settingsCustomProviders(ctx.Key("custom-providers"), entry, card)
					}
				})
			}},
			u.TabItem{Value: providerTabConfiguration, Label: tr.SettingsProvidersConfiguration(), Content: func(ctx *n.Context) {
				d.providerConfigurationTab(ctx, entry, card, width)
			}},
		)
		// Only a chosen tab is kept: while Overview is missing, as before the
		// accounts load, the page shows its first tab without remembering it.
		shown := s.tab
		if !slices.ContainsFunc(tabs, func(tab u.TabItem) bool { return tab.Value == shown }) {
			shown = tabs[0].Value
		}
		before := shown
		t.Tabs(ctx.Key("sections"), &shown, tabs, u.TabsOptions{Label: entry.Config.DisplayName})
		if shown != before {
			s.tab = shown
		}
	})
	// A revealed setting this page does not show is dropped.
	if strings.HasPrefix(d.settings.reveal, "provider-"+id+"-") {
		d.settings.reveal = ""
	}
}

func (d *desktop) providerDetailBreadcrumb(ctx *n.Context, entry c.ProviderSettingsEntry) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	breadcrumb := t.Breadcrumb(ctx, tr.SettingsSectionsProviders())
	breadcrumb.Children(func() {
		t.BreadcrumbList(ctx).Children(func() {
			t.BreadcrumbItem(ctx).Children(func() {
				if t.BreadcrumbLink(ctx, tr.SettingsSectionsProviders()).Clicked() {
					s.selected = ""
				}
			})
			t.BreadcrumbSeparator(ctx, nil)
			t.BreadcrumbItem(ctx).Children(func() {
				t.BreadcrumbPage(ctx, entry.Config.DisplayName)
			})
		})
	})
}

func (d *desktop) providerOverviewTab(ctx *n.Context, entry c.ProviderSettingsEntry, accounts c.ProviderAccountState, hasAccounts bool, usage c.ProviderAccountUsage, hasUsage bool, method *c.ProviderMaintenanceMethod, manualUpdate bool) {
	t, tr := d.theme, d.tr
	id := entry.Config.InstanceID
	n.Column(ctx).FillWidth().Gap(24).Children(func() {
		if manualUpdate {
			d.providerSettingsSection(ctx.Key("manual-update"), tr.SettingsProvidersManualUpdate(), func() {
				n.Column(ctx).FillWidth().Padding(14, 16).Gap(6).Children(func() {
					n.Text(ctx, tr.SettingsProvidersManualUpdateDescription()).Wrap()
					n.Text(ctx, *method.CommandPreview).Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize)
				})
			})
		}
		if hasUsage {
			row := d.providerAccountRowFor(id)
			d.providerSettingsSection(ctx.Key("usage"), tr.ProviderUsageTitle(), func() {
				n.Column(ctx).FillWidth().Padding(16).Gap(14).Children(func() {
					d.providerQuotaDetails(ctx, id, accounts.ActiveAccountID, usage, row.busy, false)
				})
			})
		}
		if hasAccounts {
			section := d.providerSettingsSection(ctx.Key("accounts"), tr.SettingsProvidersAccounts(), func() {
				d.providerAccountsGroup(ctx, accounts, d.providerAccountRowFor(id))
			}).TabStop(false)
			if d.settings.reveal == "provider-"+id+"-accounts" {
				section.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
				d.settings.reveal = ""
			}
		}
	})
}

func (d *desktop) providerConfigurationTab(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard, width float32) {
	n.Column(ctx).FillWidth().Gap(24).Children(func() {
		d.providerSettingsSection(ctx.Key("fields"), "", func() {
			for i, field := range d.providerConfigFields(entry.Config) {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key(field.key + "-edge"))
				}
				if field.key == "terminalLaunchArgs" {
					field.additions = entry.TerminalAdditions
					if settings := d.settings.providers.settings; settings != nil && !settings.AgentStatusHooksEnabled {
						// The launch carries no status hooks while they are off.
						field.additions = slices.DeleteFunc(slices.Clone(field.additions), func(a c.TerminalLaunchAddition) bool { return a.Purpose == "status" })
					}
				}
				d.providerConfigRow(ctx, entry.Config, field, width)
			}
			d.providerSettingsDivider(ctx.Key("environment-edge"))
			d.providerEnvironmentSettings(ctx, entry.Config, card, width)
		})
		if !entry.IsDefault {
			d.providerDeleteControl(ctx.Key("delete"), entry, card)
		}
	})
}

func (d *desktop) providerSettingsSearchRows() []settingRow {
	tr := d.tr
	rows := d.providerGeneralRows()
	for _, entry := range d.sidebarProviders.entries {
		id := "provider-" + entry.Config.InstanceID
		keywords := []string{entry.Config.DisplayName, entry.Config.Kind}
		rows = append(rows, settingRow{id: id + "-status", section: "providers", label: tr.SettingsProvidersAvailability(), keywords: keywords, searchOnly: true})
		if _, ok := d.providerAccountState(entry.Config.InstanceID); ok {
			rows = append(rows, settingRow{id: id + "-accounts", section: "providers", label: tr.SettingsProviderAccountsTitle(), description: tr.SettingsProviderAccountsDescription(), keywords: keywords, searchOnly: true})
		}
		rows = append(rows,
			settingRow{id: id + "-models", section: "providers", label: tr.SettingsProvidersModels(), keywords: keywords, searchOnly: true},
			settingRow{id: id + "-environment", section: "providers", label: tr.SettingsProvidersEnvironment(), description: tr.SettingsProvidersEnvironmentDescription(), keywords: keywords, searchOnly: true},
		)
		for _, field := range d.providerConfigFields(entry.Config) {
			rows = append(rows, settingRow{id: id + "-" + field.key, section: "providers", label: field.label, description: field.description, keywords: keywords, searchOnly: true})
		}
	}
	return rows
}
