package main

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

type providerSettingsView struct {
	accounts        providerAccountsView
	settings        *c.ProviderApplicationSettings
	loading, saving bool
	// pending holds changes made while settings load or save; the latest
	// value per key is sent once that request finishes.
	pending           c.ProviderApplicationSettingsPatch
	refreshing        *string
	err, refreshError error
	cards             map[string]*providerSettingsCard
}

type providerSettingsCard struct {
	expanded, revealAccount bool
	account                 string
	envTarget, envSource    string
	showHiddenModels        bool
	modelsList              n.ListState
	sortModel               string
	disclosure              u.DisclosureState
	deleteDialog            u.DialogState
	deleteOpen, deleting    bool
	pending                 []c.ProviderSettingsPatch
	saving                  bool
	err                     error
}

func (d *desktop) loadProviderSettings() {
	s := &d.settings.providers
	if s.loading || s.saving {
		return
	}
	s.loading = true
	go func() {
		settings, err := d.client.GetProviderApplicationSettings(context.Background())
		mygo.RunOnMain(func() {
			s.loading, s.err = false, err
			if err == nil {
				s.settings = settings
			}
			d.flushProviderSettings()
			d.window.Invalidate()
		})
	}()
}

// saveProviderSetting queues a setting change and sends it, merging changes
// made during an in-flight load or save into the next request so none are lost.
func (d *desktop) saveProviderSetting(key string, value any) {
	s := &d.settings.providers
	if s.settings == nil {
		return
	}
	payload, err := json.Marshal(value)
	if err != nil {
		s.err = err
		return
	}
	if s.pending == nil {
		s.pending = c.ProviderApplicationSettingsPatch{}
	}
	s.pending[key] = payload
	d.flushProviderSettings()
}

func (d *desktop) flushProviderSettings() {
	s := &d.settings.providers
	if s.settings == nil || s.saving || s.loading || len(s.pending) == 0 {
		return
	}
	patch := s.pending
	s.pending = nil
	s.saving, s.err = true, nil
	d.runCloseWork(func() {
		saved, err := d.client.UpdateProviderApplicationSettings(context.Background(), patch)
		mygo.RunOnMain(func() {
			s.saving, s.err = false, err
			if err == nil {
				s.settings = saved
			}
			d.flushProviderSettings()
			d.window.Invalidate()
		})
	})
}

func (d *desktop) refreshProviderSettings(id string) {
	s := &d.settings.providers
	if s.refreshing != nil {
		return
	}
	s.refreshing, s.refreshError = &id, nil
	go func() {
		var instanceID *string
		if id != "" {
			instanceID = &id
		}
		_, err := d.client.RefreshProviders(context.Background(), instanceID)
		mygo.RunOnMain(func() {
			s.refreshing, s.refreshError = nil, err
			d.loadSidebarProviderUpdates(context.Background())
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) providerSettingsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	if s.settings == nil && s.err == nil {
		d.loadProviderSettings()
	}
	if s.cards == nil {
		s.cards = make(map[string]*providerSettingsCard)
	}
	entries := d.sidebarProviders.entries
	n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
		n.Text(ctx, tr.SettingsSectionsProviders()).Grow(1).MinWidth(0).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2 * 1.2).FontWeight(600).LetterSpacing(-.025 * t.UIFontSize * 2).Role(n.RoleHeading).Level(1)
		lastChecked := ""
		for _, entry := range entries {
			if entry.Snapshot != nil && entry.Snapshot.Status != "checking" && entry.Snapshot.CheckedAt > lastChecked {
				lastChecked = entry.Snapshot.CheckedAt
			}
		}
		if checked, err := time.Parse(time.RFC3339, lastChecked); err == nil {
			n.Text(ctx, tr.SettingsProvidersLastChecked(checked.Local().Format("15:04"))).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
		}
		if d.providerRefreshButton(ctx, tr.SettingsProvidersRefreshAll(), "icon", s.refreshing != nil && *s.refreshing == "", s.refreshing != nil) {
			d.refreshProviderSettings("")
		}
	})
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
			d.providerSettingsCard(ctx, entry, width)
		}
	})
	n.Column(ctx.Key("provider-accounts-section")).FillWidth().Children(func() {
		section := n.Box(ctx).FillWidth().MinWidth(0).TabStop(false).Label(tr.SettingsProviderAccountsTitle())
		if d.settings.reveal == "provider-accounts" {
			section.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
			d.settings.reveal = ""
		}
		section.Children(func() {
			d.providerSettingsSection(ctx, tr.SettingsProviderAccountsTitle(), func() {
				d.providerAccountsSettings(ctx, entries)
			})
		})
	})
}

func (d *desktop) providerSettingsSection(ctx *n.Context, title string, content func()) {
	n.Column(ctx).FillWidth().Gap(10).Children(func() {
		n.Row(ctx).AlignItems(n.Center).Gap(8).PaddingX(4).Children(func() {
			n.Box(ctx).Size(12, 1).Background(d.theme.Tokens.Color("edge")).AccessHidden(true)
			n.Text(ctx, title).TextColor(d.theme.Tokens.Color("muted-foreground")).Role(n.RoleHeading).Level(2)
		})
		panel := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, d.theme.Tokens.Color("edge"))
		panel.Children(content)
	})
}

func (d *desktop) providerSettingsDivider(ctx *n.Context) {
	n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(d.theme.Tokens.Color("edge")).AccessHidden(true)
}

func (d *desktop) providerRefreshButton(ctx *n.Context, label, size string, pending, disabled bool) bool {
	t := d.theme
	button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: size, Disabled: disabled, Children: func() {
		t.RefreshIcon(ctx, pending)
	}}).Busy(pending)
	return t.Tooltip(ctx, button, label).Clicked()
}

func (d *desktop) providerGeneralRows() []settingRow {
	tr := d.tr
	return []settingRow{
		{id: "provider-default-chat-model", section: "providers", label: tr.SettingsProvidersDefaultChatModel(), description: tr.SettingsProvidersDefaultChatModelDescription(), control: func(ctx *n.Context) { d.providerDefaultModel(ctx, false) }},
		{id: "provider-chat-title-model", section: "providers", label: tr.SettingsProvidersChatTitleModel(), description: tr.SettingsProvidersChatTitleModelDescription(), control: func(ctx *n.Context) { d.providerDefaultModel(ctx, true) }},
		{id: "provider-agent-status-hooks", section: "providers", label: tr.SettingsAgentStatusHooksTitle(), description: tr.SettingsAgentStatusHooksDescription(), control: func(ctx *n.Context) {
			s := &d.settings.providers
			if s.settings == nil {
				return
			}
			value := s.settings.AgentStatusHooksEnabled
			if d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsAgentStatusHooksTitle(), Disabled: s.saving || s.loading}).Changed() {
				d.saveProviderSetting("agentStatusHooksEnabled", value)
			}
		}},
		{id: "provider-update-checks", section: "providers", label: tr.SettingsProvidersUpdateChecks(), description: tr.SettingsProvidersUpdateChecksDescription(), control: func(ctx *n.Context) {
			s := &d.settings.providers
			if s.settings == nil {
				return
			}
			value := s.settings.CheckForUpdates
			if d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsProvidersUpdateChecks(), Disabled: s.saving || s.loading}).Changed() {
				d.saveProviderSetting("checkForUpdates", value)
			}
		}},
	}
}

func (d *desktop) providerDefaultModel(ctx *n.Context, title bool) {
	s, tr := &d.settings.providers, d.tr
	if s.settings == nil {
		return
	}
	key, label, current := "defaultChatModel", tr.SettingsProvidersDefaultChatModel(), s.settings.DefaultChatModel
	// Without a choice the default Chat model is the first available one.
	fallback := &modelPickerDefault{
		Label: tr.SettingsModelsAutomatic(), OtherLabel: tr.SettingsProvidersChooseOtherTitleModel(),
		Unavailable: tr.SettingsProvidersTitleModelUnavailable, Select: func() { d.saveProviderSetting(key, nil) },
	}
	if title {
		key, label, current = "chatTitleModel", tr.SettingsProvidersChatTitleModel(), s.settings.ChatTitleModel
		fallback = &modelPickerDefault{
			Label: tr.SettingsProvidersChatTitleModelDefault(), OtherLabel: tr.SettingsProvidersChooseOtherTitleModel(),
			Unavailable: tr.SettingsProvidersTitleModelUnavailable, Select: func() { d.saveProviderSetting(key, nil) },
		}
	}
	entries := []c.ChatConfigurationProvider{}
	for _, entry := range d.sidebarProviders.entries {
		if entry.Config.Enabled && entry.Snapshot != nil {
			entries = append(entries, chatConfigurationProvider(entry))
		}
	}
	if payload, ok := s.pending[key]; ok {
		// A queued choice wins over the last saved one.
		current = nil
		_ = json.Unmarshal(payload, &current)
	}
	var selection c.ModelSelection
	if current != nil {
		selection = *current
	}
	owner := settingControl(ctx)
	state := n.Local(owner, "model-picker", func() modelPickerState { return modelPickerState{} })
	owner.Children(func() {
		d.modelPicker(ctx, state, modelPickerOptions{
			Entries:   entries,
			Selection: selection,
			Loading:   d.sidebarProviders.loading,
			Outline:   true,
			Label:     label,
			Default:   fallback,
			Choose: func(entry c.ChatConfigurationProvider, model c.ProviderModel) {
				d.saveProviderSetting(key, core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: model.ID}, model))
			},
			Change: func(next c.ModelSelection) { d.saveProviderSetting(key, next) },
		})
	})
}

func (d *desktop) providerSettingsSearchRows() []settingRow {
	rows := d.providerGeneralRows()
	rows = append(rows, settingRow{id: "provider-accounts", section: "providers", label: d.tr.SettingsProviderAccountsTitle(), description: d.tr.SettingsProviderAccountsDescription(), searchOnly: true})
	for _, entry := range d.sidebarProviders.entries {
		id := "provider-" + entry.Config.InstanceID
		keywords := []string{entry.Config.DisplayName, entry.Config.Kind}
		rows = append(rows,
			settingRow{id: id + "-status", section: "providers", label: d.tr.SettingsProvidersAvailability(), keywords: keywords, searchOnly: true},
			settingRow{id: id + "-models", section: "providers", label: d.tr.SettingsProvidersModels(), keywords: keywords, searchOnly: true},
		)
		rows = append(rows, settingRow{id: id + "-environment", section: "providers", label: d.tr.SettingsProvidersEnvironment(), description: d.tr.SettingsProvidersEnvironmentDescription(), keywords: keywords, searchOnly: true})

		for _, field := range d.providerConfigFields(entry.Config) {
			rows = append(rows, settingRow{id: id + "-" + field.key, section: "providers", label: field.label, description: field.description, keywords: keywords, searchOnly: true})
		}
	}
	return rows
}

func (d *desktop) providerSettingsCard(ctx *n.Context, entry c.ProviderSettingsEntry, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	id := "provider-" + entry.Config.InstanceID
	card := s.cards[id]
	if card == nil {
		card = &providerSettingsCard{}
		s.cards[id] = card
	}
	if strings.HasPrefix(d.settings.reveal, id+"-") && d.settings.reveal != id+"-status" {
		card.expanded = true
	}
	n.Column(ctx.Key(id)).FillWidth().MinWidth(0).Children(func() {
		header := n.Row(ctx).FillWidth().Padding(14, 20).Gap(12).AlignItems(n.Center).TabStop(false).Label(entry.Config.DisplayName)
		if d.settings.reveal == id+"-status" {
			header.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
			d.settings.reveal = ""
		}
		action := ""
		if entry.Config.Enabled && entry.Snapshot != nil && entry.Snapshot.Status != "checking" {
			if !entry.Snapshot.Installed {
				action = "install"
			} else if entry.Maintenance.UpdateAvailable {
				action = "update"
			}
		}
		method := preferredProviderMaintenanceMethod(entry, action)
		status, glyph, detail := d.providerSettingsStatus(entry)
		color := t.Tokens.Color("muted-foreground")
		dot := t.Tokens.Color("faint-foreground")
		switch glyph {
		case "CheckmarkCircle02Icon":
			dot = t.Tokens.Color("success")
		case "AlertCircleIcon", "CancelCircleIcon":
			dot, color = t.Tokens.Color("destructive"), t.Tokens.Color("destructive")
		}
		header.Children(func() {
			// The dot and logo share the title line, so they stay centered on it
			// whatever height its buttons give it; the status line starts under the name.
			n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(6).Children(func() {
					n.Box(ctx).Size(12, 12).Shrink(0).AlignItems(n.Center).Justify(n.Center).Children(func() {
						n.Box(ctx).Size(8, 8).Radius(u.RadiusXS).Background(dot).AccessHidden(true)
					})
					assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(16, 16).Margin(0, 6, 0, 6).Shrink(0)
					if d.settingButton(ctx.Key("name"), u.ButtonOptions{Label: entry.Config.DisplayName, Variant: u.ButtonGhost, Expanded: card.expanded}).MinWidth(0).Padding(0).Radius(u.RadiusXS).Background(n.Transparent).Expanded(card.expanded).Clicked() {
						card.expanded = !card.expanded
					}
					if entry.Snapshot != nil && entry.Snapshot.Version != nil {
						n.Text(ctx, providerVersionLabel(*entry.Snapshot.Version)).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
						if action == "update" && entry.Maintenance.LatestVersion != nil {
							n.Icon(ctx, icons.Get("ArrowRight02Icon", true)).Size(12, 12).TextColor(t.Tokens.Color("faint-foreground")).AccessHidden(true)
							n.Text(ctx, providerVersionLabel(*entry.Maintenance.LatestVersion)).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
						}
					}
					if action == "update" && method != nil {
						d.providerMaintenanceControl(ctx, entry, action, *method)
					}
				})
				n.Row(ctx).MinWidth(0).Padding(0, 0, 0, 12+6+6+16+6+6).AlignItems(n.Center).Gap(6).Wrap().Children(func() {
					n.Icon(ctx, icons.Get(glyph, false)).Size(14, 14).TextColor(color).Shrink(0).AccessHidden(true)
					n.Text(ctx, status).SingleLine().TextColor(color).Role(n.RoleStatus)
					if detail != "" {
						d.settingInlineCodeText(ctx, detail).MinWidth(0).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
					}
					if entry.Snapshot != nil && entry.Config.Enabled && entry.Snapshot.Status != "checking" {
						d.providerAccountStatus(ctx, card, entry.Snapshot.Auth)
					} else {
						card.account, card.revealAccount = "", false
					}
				})
			})
			if action == "install" && method != nil {
				d.providerMaintenanceControl(ctx, entry, action, *method)
			}
			pending := s.refreshing != nil && (*s.refreshing == "" || *s.refreshing == entry.Config.InstanceID)
			if d.providerRefreshButton(ctx.Key("refresh"), tr.SettingsProvidersRefresh(), "icon", pending, s.refreshing != nil || !entry.Config.Enabled) {
				d.refreshProviderSettings(entry.Config.InstanceID)
			}
			enabled := entry.Config.Enabled
			if t.Switch(ctx.Key("enabled"), &enabled, u.SwitchOptions{Label: tr.SettingsProvidersEnabled(), Disabled: card.saving}).Changed() {
				d.saveProviderConfig(entry.Config.InstanceID, "enabled", enabled)
			}
			label := tr.SettingsProvidersExpand()
			if card.expanded {
				label = tr.SettingsProvidersCollapse()
			}
			button := d.settingButton(ctx.Key("disclosure"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Expanded: card.expanded, Children: func() {
				chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14)
				angle := float32(0)
				if card.expanded {
					angle = 180
				}
				chevron.Rotate(chevron.AnimateTo("expanded", angle, t.Tokens.Animation("motion-base", "easing-standard")))
			}})
			if t.Tooltip(ctx, button, label).Clicked() {
				card.expanded = !card.expanded
			}
		})
		if card.err != nil {
			t.FieldError(ctx, tr.UserError(card.err, "userErrors.settings"))
		}
		t.Disclosure(ctx, &card.disclosure, card.expanded, func() {
			n.Column(ctx).FillWidth().Background(t.Tokens.Color("sunken")).Radius(u.RadiusLG).Children(func() {
				for i, field := range d.providerConfigFields(entry.Config) {
					if i > 0 {
						d.providerSettingsDivider(ctx.Key(field.key + "-edge"))
					}
					d.providerConfigRow(ctx, entry.Config, field, width)
				}

				d.providerSettingsDivider(ctx.Key("environment-edge"))
				d.providerEnvironmentSettings(ctx, entry.Config, card, width)
				if action == "update" && method != nil && !method.Direct && method.CommandPreview != nil {
					n.Column(ctx).Padding(12, 16).Gap(6).FillWidth().Children(func() {
						n.Text(ctx, tr.SettingsProvidersManualUpdateDescription()).Wrap()
						n.Text(ctx, *method.CommandPreview).Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize)
					})
				}
				d.providerSettingsDivider(ctx.Key("models-edge"))
				d.settingsProviderModels(ctx, entry, card, width)
				if !entry.IsDefault {
					d.providerSettingsDivider(ctx.Key("delete-edge"))
					d.providerDeleteControl(ctx, entry, card)
				}
			})
		})
	})
}

var providerVersionPattern = regexp.MustCompile(`(?:^|\s)v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)`)

func providerVersionLabel(value string) string {
	if match := providerVersionPattern.FindStringSubmatch(value); len(match) > 1 {
		return "v" + match[1]
	}
	return strings.TrimSpace(value)
}

func (d *desktop) providerMaintenanceControl(ctx *n.Context, entry c.ProviderSettingsEntry, action string, method c.ProviderMaintenanceMethod) {
	t, tr, s := d.theme, d.tr, &d.sidebarProviders
	label, glyph, size := tr.SettingsProvidersUpdate(), "UploadCircle01Icon", "icon"
	if action == "install" {
		label, glyph, size = tr.SettingsProvidersInstall(), "", ""
	} else if entry.Maintenance.LatestVersion != nil {
		label = tr.SettingsProviderStatusUpdateTo(providerVersionLabel(*entry.Maintenance.LatestVersion))
	}
	if !method.Direct && action == "update" {
		label, glyph = tr.SettingsProvidersManualUpdate(), "Copy01Icon"
	}
	anchor := n.Box(ctx.Key(entry.Config.InstanceID + "-" + action)).Shrink(0)
	started := n.Local(anchor, "attention-start", func() time.Time { return ctx.Now() })
	copiedUntil := n.Local(anchor, "copied-until", func() time.Time { return time.Time{} })
	anchor.Children(func() {
		busy := s.busy[entry.Config.InstanceID]
		button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: size, Disabled: s.updating || !method.Direct && method.CommandPreview == nil, Children: func() {
			if action == "install" {
				if busy {
					t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
				}
				n.Text(ctx, label).SingleLine()
				return
			}
			iconName := glyph
			if busy {
				iconName = "Loading03Icon"
			} else if ctx.Now().Before(*copiedUntil) {
				iconName = "Tick02Icon"
				ctx.After(copiedUntil.Sub(ctx.Now()))
			}
			if busy {
				u.SpinningIcon(ctx, icons.Get(iconName, true), time.Second).Size(14, 14).AccessHidden(true)
			} else {
				n.Icon(ctx, icons.Get(iconName, true)).Size(14, 14).AccessHidden(true)
			}
		}})
		if action == "update" {
			foreground := n.RGB(0, 153, 102)
			if t.Tokens.Dark {
				foreground = n.RGB(52, 211, 153)
				if button.Hovered() {
					foreground = n.RGB(110, 231, 183)
				}
			} else if button.Hovered() {
				foreground = n.RGB(0, 122, 85)
			}
			button.Radius(u.RadiusXS).TextColor(foreground)
			if elapsed := ctx.Now().Sub(*started); !ctx.Preferences().ReduceMotion && elapsed < 2700*time.Millisecond {
				phase := float32(elapsed%(900*time.Millisecond)) / float32(900*time.Millisecond)
				if phase < .45 {
					phase /= .45
				} else {
					phase = (1 - phase) / .55
				}
				lift := t.Tokens.Easing("easing-standard")(phase)
				button.Translate(0, -lift).Opacity(.7 + .3*lift)
				ctx.AnimationFrame()
			}
		}

		if t.Tooltip(ctx, button, label).Clicked() {
			if method.Direct {
				d.maintainProvider(entry, action, method.ID)
			} else if method.CommandPreview != nil {
				if err := mygo.Clipboard.Write(transfer.TextData(*method.CommandPreview)); err == nil {
					*copiedUntil = ctx.Now().Add(1500 * time.Millisecond)
					ctx.AnimationFrame()
				} else {
					d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.settings"), u.ToastOptions{})
				}
			}
		}
	})
}

func (d *desktop) providerAccountStatus(ctx *n.Context, card *providerSettingsCard, auth c.ProviderAuth) {
	t, tr := d.theme, d.tr
	if auth.Account != card.account {
		card.account, card.revealAccount = auth.Account, false
	}
	if auth.Status != "authenticated" || (auth.Account == "" && auth.Label == "") {
		return
	}
	divider := func() {
		n.Box(ctx).Size(1, 14).Background(t.Tokens.Color("edge")).Shrink(0).AccessHidden(true)
	}
	if auth.Account != "" {
		divider()
		n.Text(ctx, tr.SettingsProviderStatusConnectedAs()).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
		d.providerAccountReveal(ctx, auth.Account, &card.revealAccount)
	}
	if auth.Label != "" {
		divider()
		n.Text(ctx, auth.Label).SingleLine().MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
	}
}

// providerAccountReveal shows an account email blurred until the user toggles
// it. The blurred layer only receives the redacted substitute text.
func (d *desktop) providerAccountReveal(ctx *n.Context, email string, revealed *bool) n.Element {
	t, tr := d.theme, d.tr
	label, value := tr.SettingsProviderStatusRevealAccount(), redactProviderAccount(email)
	if *revealed {
		label, value = tr.SettingsProviderStatusHideAccount(), email
	}
	button := t.ButtonBase(ctx, false).Label(label).Role(n.RoleToggleButton).Checked(*revealed).
		MinWidth(0).Radius(u.RadiusXS).FontSize(t.UIFontSize).FontWeight(400)
	button.FocusRingColor(t.Tokens.Color("ring")).FocusRingOffset(2).FocusRing(button.FocusVisible())
	color := t.Tokens.Color("muted-foreground")
	if button.Hovered() {
		color = t.Tokens.Color("foreground")
	}
	button.Children(func() {
		account := n.Text(ctx, value).MinWidth(0).TextColor(color)
		if *revealed {
			account.Wrap()
		} else {
			account.SingleLine().Blur(2).AccessHidden(true)
		}
	})
	if t.Tooltip(ctx, button, label).Clicked() {
		*revealed = !*revealed
	}
	return button
}

// Redact the account identifier before sending substitute text to the blurred layer.
func redactProviderAccount(value string) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	state := uint32(0x811c9dc5)
	for _, unit := range utf16.Encode([]rune(value)) {
		state = (state ^ uint32(unit)) * 0x01000193
	}
	var masked strings.Builder
	masked.Grow(len(value))
	for _, r := range value {
		if strings.ContainsRune("@._-", r) {
			masked.WriteRune(r)
			continue
		}
		state = (state ^ (state >> 13)) * 0x85ebca6b
		state = (state ^ (state >> 16)) * 0xc2b2ae35
		index := int64(int32(state))
		if index < 0 {
			index = -index
		}
		masked.WriteByte(alphabet[index%int64(len(alphabet))])
	}
	return masked.String()
}

// settingInlineCodeText renders `command` runs in catalog messages as inline
// code, matching chat Markdown, instead of showing the literal backticks.
func (d *desktop) settingInlineCodeText(ctx *n.Context, text string) n.Element {
	parts := strings.Split(text, "`")
	if len(parts) < 3 {
		return n.Text(ctx, text)
	}
	t := d.theme
	// An odd number of backticks leaves the last run unclosed; it stays
	// plain text with its backtick, as written.
	unclosed := len(parts)%2 == 0
	e := n.Text(ctx, "")
	e.Children(func() {
		for i, part := range parts {
			if unclosed && i == len(parts)-1 {
				n.RichText(ctx, n.Span{Text: "`" + part})
				continue
			}
			if part == "" {
				continue
			}
			if i%2 == 0 {
				n.RichText(ctx, n.Span{Text: part})
				continue
			}
			code := t.InlineCodeSpan(part)
			code.Color = t.Tokens.Color("foreground")
			n.RichText(ctx, code)
		}
	})
	return e
}

func (d *desktop) providerSettingsStatus(entry c.ProviderSettingsEntry) (label, glyph, detail string) {
	tr := d.tr
	if !entry.Config.Enabled {
		return tr.SettingsProviderStatusDisabled(), "InformationCircleIcon", ""
	}
	snapshot := entry.Snapshot
	if snapshot == nil || snapshot.Status == "checking" {
		return tr.SettingsProviderStatusChecking(), "InformationCircleIcon", ""
	}
	if snapshot.Message != nil {
		detail = *snapshot.Message
	}
	switch {
	case !snapshot.Installed:
		return tr.SettingsProviderStatusNotFound(), "CancelCircleIcon", detail
	case snapshot.Auth.Status == "unauthenticated" || snapshot.Status == "unauthenticated":
		if snapshot.Auth.LoginCommand != "" {
			detail = tr.SettingsProviderStatusDetailsLogin(snapshot.Auth.LoginCommand)
		}
		return tr.SettingsProviderStatusNotAuthenticated(), "AlertCircleIcon", detail
	case snapshot.Status == "incompatible":
		return tr.SettingsProviderStatusIncompatible(), "AlertCircleIcon", detail
	case snapshot.Status == "error" || snapshot.Status == "unavailable":
		return tr.SettingsProviderStatusUnavailable(), "CancelCircleIcon", detail
	case snapshot.Auth.Status == "authenticated":
		return tr.SettingsProviderStatusAuthenticated(), "CheckmarkCircle02Icon", ""
	default:
		if snapshot.Auth.Status != "not_required" && detail == "" {
			detail = tr.SettingsProviderStatusDetailsUnknownAuth()
		}
		return tr.SettingsProviderStatusAvailable(), "CheckmarkCircle02Icon", detail
	}
}
