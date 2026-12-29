package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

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
	pending c.ProviderApplicationSettingsPatch
	// sending holds the changes of the save in flight.
	sending    c.ProviderApplicationSettingsPatch
	refreshing *string
	// queuedRefresh is a refresh asked for while another ran, such as after
	// a models.json save; an empty ID refreshes every instance.
	queuedRefresh     *string
	err, refreshError error
	cards             map[string]*providerSettingsCard
	// selected is the Provider instance whose detail page is open; empty
	// shows the list. tab is that page's section.
	selected, tab string
	// usageRead is the instance whose every account's usage was read when its
	// page opened, with the account in use where only that one can be read.
	usageRead   string
	agentModels agentModelsSettings
}

type providerSettingsCard struct {
	revealAccount bool
	account       string
	// envName, envValue and envPlain are the variable being added. A new
	// variable is sensitive unless marked plain.
	envName, envValue    string
	envPlain             bool
	showHiddenModels     bool
	customProviders      customProvidersSettings
	modelsList           n.ListState
	sortModel            string
	deleteDialog         u.DialogState
	deleteOpen, deleting bool
	pending              []c.ProviderSettingsPatch
	saving               bool
	err                  error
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

// unsavedProviderSetting returns the latest choice for a setting that is not
// saved yet, so its control shows the choice at once.
func (s *providerSettingsView) unsavedProviderSetting(key string) (json.RawMessage, bool) {
	if payload, ok := s.pending[key]; ok {
		return payload, true
	}
	payload, ok := s.sending[key]
	return payload, ok
}

func (d *desktop) flushProviderSettings() {
	s := &d.settings.providers
	if s.settings == nil || s.saving || s.loading || len(s.pending) == 0 {
		return
	}
	patch := s.pending
	s.sending, s.pending = patch, nil
	s.saving, s.err = true, nil
	d.runCloseWork(func() {
		saved, err := d.client.UpdateProviderApplicationSettings(context.Background(), patch)
		mygo.RunOnMain(func() {
			s.saving, s.sending, s.err = false, nil, err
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
		// The running refresh may have read files from before this request.
		queued := id
		if s.queuedRefresh != nil && *s.queuedRefresh != id {
			queued = ""
		}
		s.queuedRefresh = &queued
		return
	}
	s.refreshing, s.refreshError = &id, nil
	d.rereadSharedLogin()
	if id != "" {
		d.providerCard(id).customProviders.stale = true
	}
	go func() {
		var instanceID *string
		if id != "" {
			instanceID = &id
		}
		_, err := d.client.RefreshProviders(context.Background(), instanceID)
		mygo.RunOnMain(func() {
			s.refreshing, s.refreshError = nil, err
			d.loadSidebarProviderUpdates(context.Background())
			if queued := s.queuedRefresh; queued != nil {
				s.queuedRefresh = nil
				d.refreshProviderSettings(*queued)
			}
			d.window.Invalidate()
		})
	}()
}

// providerSettingsSection draws a titled panel; an empty title leaves the
// panel alone. The panel clips, so hovered rows keep its rounded corners.
func (d *desktop) providerSettingsSection(ctx *n.Context, title string, content func()) n.Element {
	return d.providerSettingsDescribedSection(ctx, title, "", nil, content)
}

// providerSettingsDescribedSection adds a description under the title, aligned
// with the title text and outside the panel, and action, if any, at the end
// of the title's row.
func (d *desktop) providerSettingsDescribedSection(ctx *n.Context, title, description string, action, content func()) n.Element {
	root := n.Column(ctx).FillWidth().Gap(10).Label(title)
	root.Children(func() {
		if title != "" {
			d.providerSettingsHeading(ctx, title, description, action)
		}
		panel := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, d.theme.Tokens.Color("edge")).Clip()
		panel.Children(content)
	})
	return root
}

// providerSettingsHeading is a section's title row and its description.
func (d *desktop) providerSettingsHeading(ctx *n.Context, title, description string, action func()) {
	n.Column(ctx).FillWidth().MinWidth(0).Gap(2).Children(func() {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).PaddingStart(4).Children(func() {
			n.Box(ctx).Size(12, 1).Background(d.theme.Tokens.Color("edge")).AccessHidden(true)
			n.Text(ctx, title).Grow(1).MinWidth(0).TextColor(d.theme.Tokens.Color("muted-foreground")).Role(n.RoleHeading).Level(2)
			if action != nil {
				action()
			}
		})
		if description != "" {
			n.Text(ctx, description).Wrap().PaddingStart(24).TextColor(d.theme.Tokens.Color("faint-foreground")).FontFeatures("tnum")
		}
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
		{id: "provider-default-chat-model", section: "providers", label: tr.SettingsProvidersDefaultChatModel(), description: tr.SettingsProvidersDefaultChatModelDescription(), control: func(ctx *n.Context) {
			// Without a choice it is the first available model.
			d.providerModelPicker(ctx, providerModelSetting{key: "defaultChatModel", label: tr.SettingsProvidersDefaultChatModel(), automatic: tr.SettingsModelsAutomatic(), saved: func(settings *c.ProviderApplicationSettings) *c.ModelSelection { return settings.DefaultChatModel }})
		}},
		{id: "provider-chat-title-model", section: "providers", label: tr.SettingsProvidersChatTitleModel(), description: tr.SettingsProvidersChatTitleModelDescription(), control: func(ctx *n.Context) {
			d.providerModelPicker(ctx, providerModelSetting{key: "chatTitleModel", label: tr.SettingsProvidersChatTitleModel(), automatic: tr.SettingsProvidersChatTitleModelDefault(), saved: func(settings *c.ProviderApplicationSettings) *c.ModelSelection { return settings.ChatTitleModel }})
		}},
		{id: "provider-prompt-suggestions", section: "providers", label: tr.SettingsProvidersPromptSuggestions(), description: tr.SettingsProvidersPromptSuggestionsDescription(), control: func(ctx *n.Context) {
			d.providerSettingSwitch(ctx, "promptSuggestions", tr.SettingsProvidersPromptSuggestions(), func(settings *c.ProviderApplicationSettings) bool { return settings.PromptSuggestions })
		}},
		{id: "provider-prompt-suggestion-model", section: "providers", label: tr.SettingsProvidersPromptSuggestionModel(), description: tr.SettingsProvidersPromptSuggestionModelDescription(), control: func(ctx *n.Context) {
			d.providerModelPicker(ctx, providerModelSetting{key: "promptSuggestionModel", label: tr.SettingsProvidersPromptSuggestionModel(), automatic: tr.SettingsProvidersChatTitleModelDefault(), saved: func(settings *c.ProviderApplicationSettings) *c.ModelSelection { return settings.PromptSuggestionModel }})
		}},
		{id: "provider-update-checks", section: "providers", label: tr.SettingsProvidersUpdateChecks(), description: tr.SettingsProvidersUpdateChecksDescription(), control: func(ctx *n.Context) {
			d.providerSettingSwitch(ctx, "checkForUpdates", tr.SettingsProvidersUpdateChecks(), func(settings *c.ProviderApplicationSettings) bool { return settings.CheckForUpdates })
		}},
		{id: "provider-usage-refresh", section: "providers", label: tr.SettingsProvidersUsageRefresh(), description: tr.SettingsProvidersUsageRefreshDescription(), control: func(ctx *n.Context) {
			d.providerSettingSwitch(ctx, "autoRefreshUsage", tr.SettingsProvidersUsageRefresh(), func(settings *c.ProviderApplicationSettings) bool { return settings.AutoRefreshUsage })
		}},
	}
}

// providerSettingSwitch stays usable while settings save, since changes queue.
func (d *desktop) providerSettingSwitch(ctx *n.Context, key, label string, saved func(*c.ProviderApplicationSettings) bool) {
	s := &d.settings.providers
	if s.settings == nil {
		return
	}
	value := saved(s.settings)
	if payload, ok := s.unsavedProviderSetting(key); ok {
		_ = json.Unmarshal(payload, &value)
	}
	if d.theme.Switch(ctx, &value, u.SwitchOptions{Label: label}).Changed() {
		d.saveProviderSetting(key, value)
	}
}

// providerModelSetting is a setting that names a model, or leaves the choice to
// what automatic describes.
type providerModelSetting struct {
	key, label, automatic string
	saved                 func(*c.ProviderApplicationSettings) *c.ModelSelection
}

// settingModelEntries lists the enabled Providers a setting can take a model of.
func (d *desktop) settingModelEntries() []c.ChatConfigurationProvider {
	entries := []c.ChatConfigurationProvider{}
	for _, entry := range d.sidebarProviders.entries {
		if entry.Config.Enabled && entry.Snapshot != nil {
			entries = append(entries, chatConfigurationProvider(entry))
		}
	}
	return entries
}

func (d *desktop) providerModelPicker(ctx *n.Context, setting providerModelSetting) {
	s, tr := &d.settings.providers, d.tr
	if s.settings == nil {
		return
	}
	key, label, current := setting.key, setting.label, setting.saved(s.settings)
	fallback := &modelPickerDefault{
		Label: setting.automatic, OtherLabel: tr.SettingsProvidersChooseOtherTitleModel(),
		Unavailable: tr.SettingsProvidersTitleModelUnavailable, Select: func() { d.saveProviderSetting(key, nil) },
	}
	if payload, ok := s.unsavedProviderSetting(key); ok {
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
			Entries:   d.settingModelEntries(),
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

var providerVersionPattern = regexp.MustCompile(`(?:^|\s)v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)`)

func providerVersionLabel(value string) string {
	if match := providerVersionPattern.FindStringSubmatch(value); len(match) > 1 {
		return "v" + match[1]
	}
	return strings.TrimSpace(value)
}

func (d *desktop) providerMaintenanceControl(ctx *n.Context, entry c.ProviderSettingsEntry, action string, method c.ProviderMaintenanceMethod) {
	t, tr, s := d.theme, d.tr, &d.sidebarProviders
	busy := s.busy[entry.Config.InstanceID]
	label, glyph, size := tr.SettingsProvidersUpdate(), "UploadCircle01Icon", "icon"
	if action == "install" {
		label, glyph, size = tr.SettingsProvidersInstall(), "", ""
		if busy {
			label = tr.SettingsProvidersInstalling()
		}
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
		button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: size, Disabled: s.updating || !method.Direct && method.CommandPreview == nil, Children: func() {
			if action == "install" {
				if busy {
					t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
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

		if action != "install" {
			t.Tooltip(ctx, button, label)
		}
		if button.Clicked() {
			if method.Direct {
				d.maintainProvider(entry, action, method.ID)
			} else if method.CommandPreview != nil {
				if err := mygo.Clipboard.Write(transfer.TextData(*method.CommandPreview)); err == nil {
					*copiedUntil = ctx.Now().Add(1500 * time.Millisecond)
					ctx.AnimationFrame()
				} else {
					d.toastError(d.tr.ErrorTitlesCopy(), err, "userErrors.settings")
				}
			}
		}
	})
}

func (d *desktop) providerAccountStatus(ctx *n.Context, card *providerSettingsCard, auth c.ProviderAuth) {
	d.providerStatusGroup(ctx, d.providerAuthItems(ctx, card, auth))
}

// providerAuthItems are the parts of the sign-in a Provider's check reads.
func (d *desktop) providerAuthItems(ctx *n.Context, card *providerSettingsCard, auth c.ProviderAuth) []func() {
	t, tr := d.theme, d.tr
	if auth.Account != card.account {
		card.account, card.revealAccount = auth.Account, false
	}
	if auth.Status != "authenticated" {
		return nil
	}
	muted := t.Tokens.Color("muted-foreground")
	var items []func()
	if auth.Account != "" {
		items = append(items, func() {
			n.Text(ctx, tr.SettingsProviderStatusConnectedAs()).Shrink(0).SingleLine().TextColor(muted)
			d.providerAccountReveal(ctx, auth.Account, &card.revealAccount).Shrink(0)
		})
	}
	if auth.Label != "" {
		items = append(items, func() { n.Text(ctx, auth.Label).Shrink(0).SingleLine().TextColor(muted) })
	}
	return items
}

// providerStatusGroup keeps the parts describing one sign-in on one line,
// apart from the status before them, so a narrow row moves them together.
func (d *desktop) providerStatusGroup(ctx *n.Context, items []func()) {
	if len(items) == 0 {
		return
	}
	t := d.theme
	n.Row(ctx.Key("sign-in")).Shrink(0).Gap(6).AlignItems(n.Center).Children(func() {
		for i, item := range items {
			if i > 0 {
				n.Box(ctx).Size(1, 14).Background(t.Tokens.Color("edge")).Shrink(0).AccessHidden(true)
			}
			item()
		}
	})
}

// providerDefaultAccountStatus describes the account new work signs in as when
// an instance has accounts of its own: its name, or its email kept blurred,
// its plan, and how many accounts there are.
func (d *desktop) providerDefaultAccountStatus(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard, state c.ProviderAccountState) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	var items []func()
	if state.ActiveAccountID == nil {
		// The Provider's own sign-in is the one its check reads.
		items = d.providerAuthItems(ctx, card, entry.Snapshot.Auth)
	} else if index := slices.IndexFunc(state.Accounts, func(account c.ProviderManagedAccountSummary) bool { return account.AccountID == *state.ActiveAccountID }); index >= 0 {
		account := state.Accounts[index]
		if account.Email != card.account {
			card.account, card.revealAccount = account.Email, false
		}
		name := d.providerAccountNames(state.Accounts)[index]
		items = append(items, func() {
			n.Text(ctx, tr.SettingsProviderStatusConnectedAs()).Shrink(0).SingleLine().TextColor(muted)
			switch {
			case name.name != "":
				n.Text(ctx, name.name).Shrink(0).SingleLine().TextColor(muted)
			case account.Email != "":
				d.providerAccountReveal(ctx, account.Email, &card.revealAccount).Shrink(0)
			default:
				n.Text(ctx, name.label).Shrink(0).SingleLine().TextColor(muted)
			}
		})
		usage := d.providerUsageFor(entry.Config.InstanceID, state.ActiveAccountID, ctx.Now())
		if plan := providerPlanName(entry.Config.Kind, usage.PlanType); plan != "" {
			items = append(items, func() { n.Text(ctx, plan).Shrink(0).SingleLine().TextColor(muted) })
		}
	}
	count := len(state.Accounts) + 1
	if c.ProviderSharesLogin(state.Provider) && state.ActiveAccountID != nil {
		// The Provider's own sign-in is one of them.
		count--
	}
	items = append(items, func() {
		n.Text(ctx, tr.SettingsProviderAccountsCount(count)).Shrink(0).SingleLine().FontFeatures("tnum").TextColor(muted)
	})
	d.providerStatusGroup(ctx, items)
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
	update := ""
	if needed := snapshot.NeededVersion; needed != nil {
		if update = tr.SettingsProviderStatusDetailsUpdateForFeatures("v" + *needed); snapshot.Status == "incompatible" {
			update = tr.SettingsProviderStatusDetailsUpdateToUse("v" + *needed)
		}
		if snapshot.Status == "incompatible" || snapshot.Status == "ready" {
			detail = update
		}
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
		return tr.SettingsProviderStatusAuthenticated(), "CheckmarkCircle02Icon", update
	default:
		if snapshot.Auth.Status != "not_required" && detail == "" {
			detail = tr.SettingsProviderStatusDetailsUnknownAuth()
		}
		return tr.SettingsProviderStatusAvailable(), "CheckmarkCircle02Icon", detail
	}
}
