package main

import (
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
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
	// These share the prefix; they are on the list page.
	if reveal == agentModelsRow {
		s.selected = ""
		return
	}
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
	d.rereadSharedLogin()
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
	s, tr := &d.settings.providers, d.tr
	d.settingsFileProblems(ctx, "providers")
	for _, err := range []error{s.err, s.refreshError, d.sidebarProviders.err} {
		if err != nil {
			d.errorNotice(ctx, err, "userErrors.settings")
		}
	}
	if s.settings != nil && s.settings.ConfigError != "" {
		d.failureNotice(ctx, tr.SettingsConfigProblems(), i18n.UserMessage{Text: s.settings.ConfigError})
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
		d.agentModelsSection(ctx.Key("agent-models"), width)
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
		title := func() {
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
				n.Text(ctx, entry.Config.DisplayName).MinWidth(0).SingleLine().FontWeight(500)
				d.providerVersion(ctx, entry, action)
				if action == "update" && method != nil {
					d.providerMaintenanceControl(ctx, entry, action, *method)
				}
			})
		}
		condition := func() {
			n.Row(ctx).Shrink(0).Gap(6).AlignItems(n.Center).Children(func() {
				d.providerStatusDot(ctx, dot)
				n.Text(ctx, status).Shrink(0).SingleLine().TextColor(color).Role(n.RoleStatus)
			})
		}
		signIn := func() {
			if entry.Snapshot == nil || !entry.Config.Enabled || entry.Snapshot.Status == "checking" {
				card.account, card.revealAccount = "", false
			} else if state, ok := d.providerAccountState(id); ok && len(state.Accounts) > 0 {
				d.providerDefaultAccountStatus(ctx, entry, card, state)
			} else {
				d.providerAccountStatus(ctx, card, entry.Snapshot.Auth)
			}
		}
		var usage func(*n.Context)
		if entry.Config.Enabled {
			usage = d.providerListUsage(entry, ctx.Now())
		}
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			if usage != nil {
				// The limits sit beside the short lines, so the sign-in has
				// the row's whole width and is never cut short by them.
				n.Row(ctx).FillWidth().MinWidth(0).Gap(12).AlignItems(n.Center).Children(func() {
					n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
						title()
						condition()
					})
					usage(ctx.Key("usage"))
				})
				signIn()
				return
			}
			title()
			// The line wraps rather than cutting any part of it short; the
			// sign-in's parts move to the next line together.
			n.Row(ctx).FillWidth().MinWidth(0).Wrap().AlignItems(n.Center).Gap(12).Children(func() {
				condition()
				signIn()
			})
		})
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
		d.errorNotice(ctx, card.err, "userErrors.settings")
	}
}

// providerListUsage draws how much of the default account's limits is left,
// as its card on the detail page does; nil when that is unknown.
func (d *desktop) providerListUsage(entry c.ProviderSettingsEntry, now time.Time) func(*n.Context) {
	const width = 240
	tr := d.tr
	name := entry.Config.DisplayName
	state, hasAccounts := d.providerAccountState(entry.Config.InstanceID)
	if until, exhausted := providerAccountsExhausted(entry.Config, state, now); hasAccounts && exhausted {
		// No account can take over, so nothing is left whatever the default
		// account's own windows say.
		tip := tr.ChatAccountsExhaustedUnknown()
		if until != nil {
			tip = tr.ChatAccountsExhausted(providerAccountTime(*until))
		}
		return func(ctx *n.Context) {
			n.Row(ctx).Width(width).Shrink(0).Children(func() {
				d.providerQuotaLine(ctx.Key("exhausted"), "", name+" "+tip, tip, &c.ProviderUsageWindow{UsedPercent: 100})
			})
		}
	}
	value := d.providerEntryUsage(entry, now)
	if tightestProviderUsageWindow(value) == nil {
		return nil
	}
	account := ""
	if hasAccounts && len(state.Accounts) > 0 {
		account = d.providerAccountLabel(state, state.ActiveAccountID)
	}
	return func(ctx *n.Context) { d.providerQuotaLines(ctx, value, name, account, width) }
}

// providerAccountsExhausted reports an instance that switches accounts on
// its own with none left to work on: the default account and every one
// switching may pick wait for their limits. until is when the first one can
// work again.
func providerAccountsExhausted(config c.ProviderSettingsConfig, state c.ProviderAccountState, now time.Time) (*time.Time, bool) {
	if config.AccountSwitching != c.ProviderAccountSwitchingAutomatic || len(state.Accounts) == 0 {
		return nil, false
	}
	var until *time.Time
	for _, entry := range providerAccountRotation(state) {
		if active := entry.AccountID == nil && state.ActiveAccountID == nil || entry.AccountID != nil && state.ActiveAccountID != nil && *entry.AccountID == *state.ActiveAccountID; entry.Paused && !active {
			// Switching never picks it.
			continue
		}
		if entry.CooldownUntil == nil {
			return nil, false
		}
		at, err := time.Parse(time.RFC3339Nano, *entry.CooldownUntil)
		if err != nil || !at.After(now) {
			return nil, false
		}
		if until == nil || at.Before(*until) {
			until = &at
		}
	}
	return until, true
}

func (d *desktop) providerDetailPage(ctx *n.Context, entry c.ProviderSettingsEntry, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	id := entry.Config.InstanceID
	card := d.providerCard(id)
	action := providerMaintenanceAction(entry)
	method := preferredProviderMaintenanceMethod(entry, action)
	accounts, hasAccounts := d.providerAccountState(id)
	usage := d.providerUsageFor(id, accounts.ActiveAccountID, ctx.Now())
	// With more than one account each account's row shows its own usage.
	hasUsage := (hasAccounts || !c.ProviderSupportsAccounts(entry.Config.Kind)) && len(accounts.Accounts) == 0 && (usage.Session != nil || usage.Weekly != nil || usage.Status == "fetching")
	read := id
	if active := accounts.ActiveAccountID; active != nil && c.ProviderSharesLogin(entry.Config.Kind) {
		// Only the account in use can be read, so each one is read as it comes into use.
		read += "/" + *active
	}
	if hasAccounts && len(accounts.Accounts) > 0 && c.ProviderReportsUsage(entry.Config.Kind) && s.usageRead != read && !d.providerUsage.refreshing {
		s.usageRead = read
		d.requestProviderUsage(c.ProviderUsageRefresh{ProviderInstanceID: &id, AllAccounts: true}, false)
	}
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
			d.errorNotice(ctx, view.err, "userErrors.settings")
			if d.settingButton(ctx.Key("accounts-retry"), u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost, Disabled: view.loading}).AlignSelf(n.Start).Clicked() {
				d.loadProviderAccounts()
			}
		}
		if card.err != nil {
			d.errorNotice(ctx, card.err, "userErrors.settings")
		}
		tabs := []u.TabItem{}
		if hasAccounts || hasUsage || manualUpdate {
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
			row := d.providerAccountRowFor(id)
			section := d.providerSettingsDescribedSection(ctx.Key("accounts"), tr.SettingsProvidersAccounts(), "", func() {
				d.providerAccountAddButton(ctx, accounts, row)
			}, func() {
				d.providerAccountsGroup(ctx, entry.Config, accounts, row)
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
	rows := append(d.providerGeneralRows(), settingRow{id: agentModelsRow, section: "providers", label: tr.SettingsProvidersAgentModels(), description: tr.SettingsProvidersAgentModelsDescription(), searchOnly: true})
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
