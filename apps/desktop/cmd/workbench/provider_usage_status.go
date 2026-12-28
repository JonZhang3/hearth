package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

type providerUsageView struct {
	values                                   []c.ProviderAccountUsage
	open, refreshing, resetting, confirmOpen bool
	loaded                                   bool
	// wantRefresh asks for a read for the panel just opened, once no other
	// request is running.
	wantRefresh     bool
	lastOpenRefresh time.Time
	popover         u.MorphPopoverState
	confirm         u.DialogState
	offer           *c.CodexResetCreditInput
}

func (d *desktop) mountProviderUsage() func() {
	ctx, cancel := context.WithCancel(context.Background())
	off := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		if value := envelope.Event.ProviderUsage; value != nil {
			mygo.RunOnMain(func() {
				if ctx.Err() == nil && d.window != nil {
					d.applyProviderUsage(*value)
					d.window.Invalidate()
				}
			})
		}
	})
	return func() { cancel(); off() }
}

// The summary changes when a window resets. The open panel also shows
// calendar-relative reset times and a countdown for reset credit expiry.
func providerUsageNextChange(values []c.ProviderAccountUsage, now time.Time, detailsOpen bool) time.Duration {
	var next time.Duration
	consider := func(step time.Duration) {
		if step > 0 && (next == 0 || step < next) {
			next = step
		}
	}
	if detailsOpen {
		year, month, day := now.Date()
		consider(time.Date(year, month, day+1, 0, 0, 0, 0, now.Location()).Sub(now))
	}
	for _, value := range values {
		for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
			if window != nil && window.ResetsAt != nil {
				consider(window.ResetsAt.Sub(now))
			}
		}
		if credits := value.ResetCredits; detailsOpen && credits != nil && credits.NextExpiresAt != nil && credits.NextExpiresAt.After(now) {
			// The expiry countdown rounds up to whole minutes.
			step := credits.NextExpiresAt.Sub(now) % time.Minute
			if step == 0 {
				step = time.Minute
			}
			consider(step)
		}
	}
	if next == 0 {
		return 0
	}
	return max(next, time.Second) + 50*time.Millisecond
}

func sameProviderUsageAccount(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (d *desktop) applyProviderUsage(value c.ProviderAccountUsage) {
	view := &d.providerUsage
	index := slices.IndexFunc(view.values, func(other c.ProviderAccountUsage) bool {
		return other.ProviderInstanceID == value.ProviderInstanceID && sameProviderUsageAccount(other.AccountID, value.AccountID)
	})
	if index < 0 {
		view.values = append(view.values, value)
	} else if !value.UpdatedAt.Before(view.values[index].UpdatedAt) {
		view.values[index] = value
	}
}

// providerUsageFor returns the reading as of the frame time, so every label in
// one frame agrees on which windows have reset.
func (d *desktop) providerUsageFor(instance string, account *string, now time.Time) c.ProviderAccountUsage {
	for _, value := range d.providerUsage.values {
		if value.ProviderInstanceID == instance && sameProviderUsageAccount(value.AccountID, account) {
			return providerUsageCurrent(value, now, d.providerUsageOnRequest())
		}
	}
	return c.ProviderAccountUsage{}
}

// providerPlanName gives the short subscription name shown beside a Provider's
// quota. Product names stay untranslated; an unreported plan shows nothing.
func providerPlanName(kind string, plan *string) string {
	if plan == nil {
		return ""
	}
	value := strings.ToLower(strings.TrimSpace(*plan))
	names := map[string]string{
		"free": "Free", "go": "Go", "plus": "Plus", "pro": "Pro", "team": "Team",
		"business": "Business", "enterprise": "Enterprise", "edu": "Edu",
	}
	switch kind {
	case "codex":
		names["pro"], names["prolite"] = "Pro 20x", "Pro 5x"
		names["self_serve_business_usage_based"] = "Business"
		names["enterprise_cbp_usage_based"] = "Enterprise"
	case "claude":
		names["max"], names["max5"], names["max20"] = "Max", "Max 5x", "Max 20x"
	}
	if name, ok := names[value]; ok {
		return name
	}
	if value == "" || value == "unknown" || strings.ContainsAny(value, "_ ") {
		return ""
	}
	return strings.ToUpper(value[:1]) + value[1:]
}

// providerUsageCurrent clears windows that reset since the last reading: their
// usage starts over, and the Runtime refreshes them shortly after the reset.
// Until then a Claude window shows as not started, since its next window only
// begins with the next message. When usage is read only on request, no refresh
// follows and what was used since the reset is unknown, so the window is dropped.
func providerUsageCurrent(value c.ProviderAccountUsage, now time.Time, onRequest bool) c.ProviderAccountUsage {
	expired := false
	reset := func(window *c.ProviderUsageWindow) *c.ProviderUsageWindow {
		if window == nil || window.ResetsAt == nil || window.ResetsAt.After(now) {
			return window
		}
		expired = true
		if onRequest {
			return nil
		}
		return &c.ProviderUsageWindow{WindowMinutes: window.WindowMinutes}
	}
	value.Session, value.Weekly = reset(value.Session), reset(value.Weekly)
	if expired && value.Session == nil && value.Weekly == nil && value.Status == "ok" {
		value.Status = c.ProviderUsageUnread
	}
	return value
}

// providerUsageNotStarted reports a Claude window whose clock has not started:
// Claude reports no reset time until the first message opens the window.
func providerUsageNotStarted(value c.ProviderAccountUsage, window *c.ProviderUsageWindow) bool {
	return value.Provider == "claude" && window != nil && window.ResetsAt == nil && window.UsedPercent == 0
}

// providerUsageUnread reports an account that has no current reading.
func providerUsageUnread(value c.ProviderAccountUsage) bool {
	return value.Status == "" || value.Status == c.ProviderUsageUnread
}

// providerUsageOnRequest reports that automatic refresh is off.
func (d *desktop) providerUsageOnRequest() bool {
	settings := d.settings.providers.settings
	return settings != nil && !settings.AutoRefreshUsage
}

func (d *desktop) requestProviderUsage(input c.ProviderUsageRefresh, list bool) {
	view := &d.providerUsage
	if view.refreshing {
		return
	}
	view.refreshing = true
	method := "provider.accounts.usage.refresh"
	var request any = input
	if list {
		method, request = "provider.accounts.usage.list", struct{}{}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		var values []c.ProviderAccountUsage
		err := d.client.Request(ctx, method, request, &values)
		mygo.RunOnMain(func() {
			view.refreshing = false
			view.loaded = view.loaded || err == nil
			if err != nil && !list {
				d.toastError(d.tr.ProviderUsageRefreshFailed(), err, "errors.generic")
			}
			for _, value := range values {
				d.applyProviderUsage(value)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) workbenchStatus(ctx *n.Context) {
	n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Children(func() {
		entries := slices.DeleteFunc(slices.Clone(d.sidebarProviders.entries), func(entry c.ProviderSettingsEntry) bool {
			return !entry.Config.Enabled || !c.ProviderReportsUsage(entry.Config.Kind)
		})
		n.Row(ctx.Key("provider-lane")).Grow(1).MinWidth(0).AlignItems(n.Center).Children(func() {
			d.providerUsageStatus(ctx.Key("provider-usage"), entries)
		})
		d.downloadStatusButton(ctx.Key("downloads"))
		d.resourceUsageSummary(ctx.Key("resources"))
	})
}

// providerUsageStatus draws the quota summary for the providers whose active
// account reports a quota window.
func (d *desktop) providerUsageStatus(ctx *n.Context, entries []c.ProviderSettingsEntry) {
	t, tr, view := d.theme, d.tr, &d.providerUsage
	if len(entries) == 0 {
		return
	}
	accounts := &d.settings.providers.accounts
	if accounts.values == nil && accounts.err == nil {
		d.loadProviderAccounts()
	}
	if !view.loaded && !view.refreshing && view.lastOpenRefresh.IsZero() {
		view.lastOpenRefresh = time.Now().Add(-time.Minute)
		d.requestProviderUsage(c.ProviderUsageRefresh{}, true)
	}
	width, height := ctx.Size()
	type quotaSummary struct {
		entry   c.ProviderSettingsEntry
		window  *c.ProviderUsageWindow
		name    string
		percent string
	}
	settings := &d.settings.providers
	if settings.settings == nil && settings.err == nil {
		d.loadProviderSettings()
	}
	// With automatic refresh off, only the read at startup comes by itself.
	// Opening the panel is how a Provider gets another one, so it stays in the
	// trigger without a reading.
	onRequest, unread := d.providerUsageOnRequest(), false
	summaries := make([]quotaSummary, 0, len(entries))
	descriptions := make([]string, 0, len(entries))
	for _, entry := range entries {
		value := d.providerEntryUsage(entry, ctx.Now())
		unread = unread || providerUsageUnread(value)
		window := tightestProviderUsageWindow(value)
		if window == nil {
			if onRequest {
				summaries = append(summaries, quotaSummary{entry: entry})
			}
			continue
		}
		percent := fmt.Sprintf("%d", int(math.Round(100-window.UsedPercent)))
		summaries = append(summaries, quotaSummary{entry: entry, window: window, name: providerUsageWindowShortName(tr, window, window == value.Session), percent: percent})
		descriptions = append(descriptions, entry.Config.DisplayName+" "+providerUsageWindowName(tr, window, window == value.Session)+" "+tr.ProviderUsageRemainingPercent(percent))
	}
	if len(summaries) == 0 {
		// Without quota data the bar shows nothing for these providers. Drop a
		// pending return to the panel too, or it would reopen once data returns.
		view.open = false
		if !view.confirmOpen && !view.resetting {
			view.offer = nil
		}
		d.providerResetConfirm(ctx.Key("reset-confirm"))
		return
	}
	anchor := t.Button(ctx.Key("trigger"), u.ButtonOptions{Label: tr.ProviderUsageTitle(), Variant: u.ButtonGhost, Size: "sm", Expanded: view.open, Popup: n.PopupDialog, Children: func() {
		n.Row(ctx).MinWidth(0).Gap(12).AlignItems(n.Center).Clip().Children(func() {
			for _, item := range summaries {
				config := item.entry.Config
				n.Row(ctx.Key(config.InstanceID)).Gap(5).AlignItems(n.Center).Shrink(0).AccessHidden(true).Children(func() {
					assets.ProviderLogo(ctx, config.Kind, t.Tokens.Dark).Size(16, 16)
					if item.window != nil {
						// Four sizes below the small button's own text, but still readable
						// at the smallest interface size.
						label := func(text string) {
							n.Text(ctx, text).SingleLine().FontSize(max(8, t.UIFontSize-5.2)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
						}
						tone := t.Tokens.Color("foreground")
						if item.window.Low() {
							tone = d.providerUsageTone(item.window)
						}
						n.Row(ctx).Gap(4).AlignItems(n.Baseline).Children(func() {
							label(item.name)
							n.Text(ctx, item.percent+"%").SingleLine().FontFeatures("tnum").TextColor(tone)
							label(tr.ProviderUsageRemaining())
						})
					}
				})
			}
		})
	}}).MinWidth(0).FontWeight(400).Description(strings.Join(descriptions, " · "))
	// Return to the same quota panel after canceling or resolving its confirmation.
	if view.offer != nil && !view.confirmOpen && !view.resetting {
		view.offer = nil
		view.open = true
	}
	if anchor.Clicked() {
		view.open = !view.open
		view.wantRefresh = view.open
	}
	if !view.open {
		view.wantRefresh = false
	}
	if view.wantRefresh && !view.refreshing {
		view.wantRefresh = false
		// Opening the panel is a request to see usage, so it reads the active
		// accounts even with automatic refresh off.
		if unread || time.Since(view.lastOpenRefresh) >= time.Minute {
			view.lastOpenRefresh = time.Now()
			d.requestProviderUsage(c.ProviderUsageRefresh{}, false)
		}
	}
	if next := providerUsageNextChange(view.values, ctx.Now(), view.open); next > 0 {
		ctx.After(next)
	}
	t.MorphPopover(ctx, &view.popover, anchor, &view.open, min(384, width-16), tr.ProviderUsageTitle(), func() {
		n.Column(ctx).FillWidth().Children(func() {
			n.Row(ctx).FillWidth().Height(40).PaddingStart(16).PaddingEnd(10).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ProviderUsageTitle()).Grow(1).MinWidth(0).SingleLine().
					FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				if d.providerRefreshButton(ctx, tr.ProviderUsageRefreshAll(), "icon-sm", view.refreshing, view.refreshing) {
					d.requestProviderUsage(c.ProviderUsageRefresh{AllAccounts: true}, false)
				}
			})
			n.Scroll(ctx).FillWidth().MaxHeight(min(544, max(160, height-112))).Children(func() {
				for i, entry := range entries {
					if i > 0 {
						n.Box(ctx.Key(entry.Config.InstanceID + "-separator")).FillWidth().PaddingX(16).AccessHidden(true).Children(func() {
							n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
						})
					}
					d.providerQuotaGroup(ctx.Key(entry.Config.InstanceID), entry)
				}
			})
		})
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, Unpadded: true, Above: true})
	d.providerResetConfirm(ctx.Key("reset-confirm"))
}

func (d *desktop) providerQuotaGroup(ctx *n.Context, entry c.ProviderSettingsEntry) {
	view, tr, t := &d.providerUsage, d.tr, d.theme
	id := entry.Config.InstanceID
	accounts := &d.settings.providers.accounts
	index := slices.IndexFunc(accounts.values, func(state c.ProviderAccountState) bool { return state.ProviderInstanceID == id })
	n.Column(ctx).FillWidth().PaddingStart(16).PaddingEnd(10).PaddingY(12).Gap(14).Children(func() {
		hasAccounts := c.ProviderSupportsAccounts(entry.Config.Kind)
		if index < 0 && hasAccounts {
			n.Text(ctx, tr.ProviderUsageUnavailable()).TextColor(t.Tokens.Color("muted-foreground"))
			return
		}
		state := c.ProviderAccountState{ProviderInstanceID: id}
		if index >= 0 {
			state = accounts.values[index]
		}
		active := state.ActiveAccountID
		value := d.providerUsageFor(id, active, ctx.Now())
		row := accounts.rows[id]
		if row == nil {
			if accounts.rows == nil {
				accounts.rows = make(map[string]*providerAccountRow)
			}
			row = &providerAccountRow{revealed: make(map[string]bool)}
			accounts.rows[id] = row
		}
		n.Row(ctx).FillWidth().MinHeight(28).Gap(4).AlignItems(n.Center).Children(func() {
			assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(16, 16).MarginEnd(4).Shrink(0).AccessHidden(true)
			n.Text(ctx, entry.Config.DisplayName).Shrink(0).SingleLine().FontWeight(500)
			n.Row(ctx).Grow(1).MinWidth(0).Children(func() {
				if hasAccounts {
					d.providerQuotaAccountPicker(ctx.Key("account"), state, row, providerPlanName(entry.Config.Kind, value.PlanType), view.resetting)
				}
			})
			if d.providerRefreshButton(ctx, tr.ProviderUsageRefreshProvider(entry.Config.DisplayName), "icon-sm", value.Status == "fetching", view.resetting || view.refreshing || value.Status == "fetching") {
				d.requestProviderUsage(c.ProviderUsageRefresh{ProviderInstanceID: &id, AccountID: &active}, false)
			}
		})
		n.Column(ctx).FillWidth().PaddingEnd(6).Gap(14).Children(func() {
			d.providerQuotaDetails(ctx, id, active, value, row.busy, true)
		})
	})
}

// providerQuotaAccountPicker shows the selected account's plan beside its name,
// so the plan reads as that account's, not the Provider's.
func (d *desktop) providerQuotaAccountPicker(ctx *n.Context, state c.ProviderAccountState, row *providerAccountRow, plan string, resetting bool) {
	t, tr := d.theme, d.tr
	const systemAccount = "system"
	selected := systemAccount
	if state.ActiveAccountID != nil {
		selected = *state.ActiveAccountID
	}
	// Accounts appear by worktree or organization name, never as email text.
	systemName := providerAccountName{label: tr.SettingsProviderAccountsSystemDefault(), name: tr.SettingsProviderAccountsSystemDefault()}
	names := map[string]providerAccountName{systemAccount: systemName}
	option := func(id string, name providerAccountName, account *string) u.SelectOption {
		names[id] = name
		window := tightestProviderUsageWindow(d.providerUsageFor(state.ProviderInstanceID, account, ctx.Now()))
		return u.SelectOption{Value: id, Label: name.label, Render: func(ctx *n.Context, item n.Element) {
			item.Gap(8)
			providerAccountNameText(ctx, name)
			if window != nil {
				n.Text(ctx, fmt.Sprintf("%d%%", int(math.Round(100-window.UsedPercent)))).FontFeatures("tnum").TextColor(d.providerUsageTone(window)).Shrink(0)
			}
		}}
	}
	var options []u.SelectOption
	if state.ActiveAccountID == nil || !c.ProviderSharesLogin(state.Provider) {
		options = append(options, option(systemAccount, systemName, nil))
	}
	for i, name := range d.providerAccountNames(state.Accounts) {
		options = append(options, option(state.Accounts[i].AccountID, name, &state.Accounts[i].AccountID))
	}
	t.SelectChoiceWithOptions(ctx, &selected, options, u.SelectChoiceOptions{
		Label: tr.ProviderUsageAccount(), Ghost: true, Small: true, Inline: true, PanelWidth: 288, ChevronSize: 12,
		// Labels can repeat, so render the selected account by its value.
		RenderValue: func(ctx *n.Context, label string) {
			name, ok := names[selected]
			if !ok {
				name = providerAccountName{label: label, name: label}
			}
			// Name and plan share one row so the plan sits right after the name.
			n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				if name.name != "" {
					n.Text(ctx, name.name).MinWidth(0).SingleLine()
				}
				if name.masked != "" {
					n.Text(ctx, name.masked).MinWidth(0).SingleLine().Blur(2).AccessHidden(true)
				}
				if plan != "" {
					t.Badge(ctx.Key("plan"), u.BadgeOptions{Label: plan, Variant: u.ButtonSecondary})
				}
			})
		},
		Disabled: row.busy || resetting, Controlled: true, OnValueChange: func(next []string) {
			if len(next) == 0 || next[0] == selected {
				return
			}
			var account *string
			if next[0] != systemAccount {
				account = &next[0]
			}
			d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
				result, err := d.client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: state.ProviderInstanceID, AccountID: account})
				if err != nil {
					mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesSwitchAccount(), err, "userErrors.settings") })
				}
				return result, err
			})
		},
	})
}

// providerQuotaDetails draws each limit window of an account. offer adds
// the Codex reset-credit offer, whose confirmation the status bar owns.
func (d *desktop) providerQuotaDetails(ctx *n.Context, instance string, account *string, value c.ProviderAccountUsage, selecting, offer bool) {
	t, tr, view := d.theme, d.tr, &d.providerUsage
	for i, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
		if window == nil {
			continue
		}
		name := providerUsageWindowName(tr, window, i == 0)
		n.Column(ctx.Key(i)).FillWidth().Gap(8).Children(func() {
			n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(10).Children(func() {
				n.Text(ctx, name).Grow(1).MinWidth(0).Wrap()
				reset := providerUsageResetAt(tr, window.ResetsAt, ctx.Now())
				if providerUsageNotStarted(value, window) {
					reset = tr.ProviderUsageNotStarted()
				}
				if reset != "" {
					n.Text(ctx, reset).SingleLine().Shrink(0).FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
				tone := t.Tokens.Color("foreground")
				if window.Low() {
					tone = d.providerUsageTone(window)
				}
				n.Text(ctx, fmt.Sprintf("%d%%", int(math.Round(100-window.UsedPercent)))).
					SingleLine().Shrink(0).MinWidth(34).TextAlign(n.End).FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(tone)
			})
			d.providerQuotaBar(ctx, window, name)
		})
	}
	if value.Session == nil && value.Weekly == nil || value.Status == "error" || value.Status == "unavailable" {
		if value.Status == "fetching" && value.Error == nil {
			t.Skeleton(ctx.Key("session-loading")).FillWidth().Height(44).AccessHidden(true)
			t.Skeleton(ctx.Key("weekly-loading")).FillWidth().Height(44).AccessHidden(true)
		} else {
			message := tr.ProviderUsageUnavailable()
			if providerUsageUnread(value) {
				message = tr.ProviderUsageNotRead()
			}
			n.Text(ctx, message).Wrap().Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
		}
	}
	if credits := value.ResetCredits; offer && credits != nil && credits.AvailableCount > 0 {
		n.Row(ctx.Key("credits")).FillWidth().MinWidth(0).Padding(10, 12).Gap(12).AlignItems(n.Center).
			Radius(u.RadiusLG).Background(t.Tokens.Color("well")).Border(1, t.Tokens.Color("edge")).Children(func() {
			n.Column(ctx).Grow(1).MinWidth(0).Gap(3).Children(func() {
				n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(ctx, tr.ProviderUsageResetCreditItem()).MinWidth(0).SingleLine()
					if credits.AvailableCount > 1 {
						n.Text(ctx, tr.ProviderUsageResetCreditsAvailable(credits.AvailableCount)).Shrink(0).SingleLine().
							FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
				caption := func(ctx *n.Context, text string) {
					n.Text(ctx, text).FillWidth().Wrap().FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
				if len(credits.AvailableCredits) == 0 {
					detail := tr.ProviderUsageResetCreditDetailsUnavailable()
					if expiry := providerUsageCountdown(credits.NextExpiresAt, ctx.Now()); expiry != "" {
						detail = tr.ProviderUsageResetCreditNextExpiry(expiry)
					}
					caption(ctx, detail)
				}
				for i, credit := range credits.AvailableCredits {
					detail := tr.ProviderUsageResetCreditDateUnavailable()
					if credit.ExpiresAt != nil {
						stamp := credit.ExpiresAt.Local()
						date := "MMMd"
						if stamp.Year() != ctx.Now().In(stamp.Location()).Year() {
							date = "yMMMd"
						}
						detail = tr.ProviderUsageResetCreditExpiresAt(providerUsageLocalDateTime(tr.Locale, stamp, date))
					}
					caption(ctx.Key(i), detail)
				}
			})
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProviderUsageResetCreditUse(), Variant: u.ButtonOutline, Size: "xs", Disabled: view.resetting || selecting || credits.OfferRevision == ""}).Shrink(0).Clicked() {
				view.offer = &c.CodexResetCreditInput{ProviderInstanceID: instance, AccountID: account, OfferRevision: credits.OfferRevision}
				view.open, view.confirmOpen = false, true
			}
		})
	}
}

func (d *desktop) providerResetConfirm(ctx *n.Context) {
	view, t, tr := &d.providerUsage, d.theme, d.tr
	options := u.AlertDialogOptions{Title: tr.ProviderUsageResetCreditConfirmTitle(), Description: tr.ProviderUsageResetCreditConfirmDescription(),
		AllowDismiss: func(u.DialogDismissReason) bool { return !view.resetting }}
	t.AlertDialogContent(ctx, &view.confirm, &view.confirmOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &view.confirmOpen, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: view.resetting})
			label := tr.ProviderUsageResetCreditConfirm()
			if view.resetting {
				label = tr.ProviderUsageResetCreditUsing()
			}
			if t.AlertDialogAction(ctx, &view.confirmOpen, options, u.ButtonOptions{Label: label, Disabled: view.resetting}, true).Clicked() && view.offer != nil {
				d.consumeProviderReset(*view.offer)
			}
		})
	})
}

func (d *desktop) consumeProviderReset(input c.CodexResetCreditInput) {
	view, tr := &d.providerUsage, d.tr
	view.resetting = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		var result c.CodexResetCreditResult
		err := d.client.Request(ctx, "provider.accounts.usage.consumeCodexReset", input, &result)
		mygo.RunOnMain(func() {
			view.resetting = false
			var message string
			kind := u.ToastError
			switch {
			case err != nil:
				message = tr.ProviderUsageResetCreditRequestFailed()
			case result.Status == "rejected":
				kind = u.ToastWarning
				message = map[string]string{"accountChanged": tr.ProviderUsageResetCreditRejectedAccountChanged(), "accountMissing": tr.ProviderUsageResetCreditRejectedAccountMissing(), "offerChanged": tr.ProviderUsageResetCreditRejectedOfferChanged(), "offerUnavailable": tr.ProviderUsageResetCreditRejectedOfferUnavailable()}[result.Reason]
			default:
				kind = u.ToastWarning
				if result.Outcome == "reset" || result.Outcome == "alreadyRedeemed" {
					kind = u.ToastSuccess
				}
				message = map[string]string{"reset": tr.ProviderUsageResetCreditOutcomeReset(), "nothingToReset": tr.ProviderUsageResetCreditOutcomeNothingToReset(), "noCredit": tr.ProviderUsageResetCreditOutcomeNoCredit(), "alreadyRedeemed": tr.ProviderUsageResetCreditOutcomeAlreadyRedeemed()}[result.Outcome]
			}
			if result.Snapshot != nil {
				d.applyProviderUsage(*result.Snapshot)
			}
			if err == nil {
				view.confirmOpen = false
			}
			if message != "" {
				d.toasts.Show(kind, message, u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	}()
}

// providerEntryUsage returns the usage of the provider's active account.
func (d *desktop) providerEntryUsage(entry c.ProviderSettingsEntry, now time.Time) c.ProviderAccountUsage {
	id := entry.Config.InstanceID
	var account *string
	for _, state := range d.settings.providers.accounts.values {
		if state.ProviderInstanceID == id {
			account = state.ActiveAccountID
			break
		}
	}
	return d.providerUsageFor(id, account, now)
}

// providerUsageWindowName names a limit window by its length; session tells
// an unsized window apart.
func providerUsageWindowName(tr i18n.Translator, window *c.ProviderUsageWindow, session bool) string {
	switch minutes := window.WindowMinutes; {
	case minutes == 300:
		return tr.ProviderUsageSessionLimit()
	case minutes == 10080:
		return tr.ProviderUsageWeeklyLimit()
	case minutes > 0 && minutes%1440 == 0:
		return tr.ProviderUsageWindowDays(minutes / 1440)
	case minutes > 0:
		return tr.ProviderUsageWindowHours(int(math.Round(float64(minutes) / 60)))
	case session:
		return tr.ProviderUsageSessionLimit()
	default:
		return tr.ProviderUsageWeeklyLimit()
	}
}

// providerUsageWindowShortName is providerUsageWindowName for the status bar.
func providerUsageWindowShortName(tr i18n.Translator, window *c.ProviderUsageWindow, session bool) string {
	switch minutes := window.WindowMinutes; {
	case minutes == 10080 || minutes <= 0 && !session:
		return tr.ProviderUsageWeeklyShort()
	case minutes <= 0:
		return tr.ProviderUsageWindowHoursShort(5)
	case minutes%1440 == 0:
		return tr.ProviderUsageWindowDaysShort(minutes / 1440)
	default:
		return tr.ProviderUsageWindowHoursShort(int(math.Round(float64(minutes) / 60)))
	}
}

func tightestProviderUsageWindow(value c.ProviderAccountUsage) *c.ProviderUsageWindow {
	if value.Session == nil || value.Weekly != nil && value.Weekly.UsedPercent > value.Session.UsedPercent {
		return value.Weekly
	}
	return value.Session
}

func (d *desktop) providerUsageTone(window *c.ProviderUsageWindow) n.Color {
	token := "muted-foreground"
	switch {
	case window.UsedPercent > 90:
		token = "destructive"
	case window.Low():
		token = "warning-foreground"
	}
	return d.theme.Tokens.Color(token)
}

func (d *desktop) providerQuotaBar(ctx *n.Context, window *c.ProviderUsageWindow, label string) n.Element {
	const trackHeight = 4
	t := d.theme
	remaining := 100 - window.UsedPercent
	fill := d.providerUsageTone(window)
	if remaining >= 20 {
		lightness := float32(.60)
		if t.Tokens.Dark {
			lightness = .74
		}
		fill = n.Oklch(lightness, .1, 165)
	}
	bar := n.Box(ctx).FillWidth().Height(trackHeight).Radius(trackHeight/2).Clip().Background(t.Tokens.Color("state-selected")).
		Role(n.RoleMeter).Label(label).Range(0, 100, remaining)
	amount := bar.AnimateTo("remaining", float32(remaining), t.Tokens.Animation("motion-emphasis", "easing-standard"))
	bar.Children(func() {
		n.Box(ctx).Height(trackHeight).WidthPercent(amount).Radius(trackHeight / 2).Background(fill).AccessHidden(true)
	})
	return bar
}

// Hide the usage countdown after the window expires.
func providerUsageCountdown(resetsAt *time.Time, now time.Time) string {
	if resetsAt == nil || !resetsAt.After(now) {
		return ""
	}
	minutes := int(math.Ceil(resetsAt.Sub(now).Minutes()))
	switch {
	case minutes >= 24*60:
		return fmt.Sprintf("%dd %dh", minutes/(24*60), minutes/60%24)
	case minutes >= 60:
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func providerUsageResetAt(tr i18n.Translator, resetsAt *time.Time, now time.Time) string {
	if resetsAt == nil {
		return ""
	}
	return tr.ProviderUsageResetsAt(providerUsageResetTime(tr.Locale, *resetsAt, now))
}

// providerUsageResetTime leaves out the date today and shortens it this week.
func providerUsageResetTime(locale string, resetsAt, now time.Time) string {
	stamp := resetsAt.In(now.Location())
	year, month, day := now.Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	skeleton := "yMd"
	if !stamp.Before(today) && stamp.Before(today.AddDate(0, 0, 1)) {
		skeleton = ""
	} else if !stamp.Before(today) && stamp.Before(today.AddDate(0, 0, 7)) {
		skeleton = "E"
	}
	return providerUsageLocalDateTime(locale, stamp, skeleton)
}

func providerUsageLocalDateTime(locale string, stamp time.Time, dateSkeleton string) string {
	clock := intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: "Hm"})
	if dateSkeleton == "" {
		return clock
	}
	return intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: dateSkeleton}) + " " + clock
}
