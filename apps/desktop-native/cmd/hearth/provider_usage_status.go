package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

type providerUsageView struct {
	values                                   []c.ProviderAccountUsage
	open, refreshing, resetting, confirmOpen bool
	loaded                                   bool
	lastOpenRefresh                          time.Time
	popover                                  u.MorphPopoverState
	confirm                                  u.DialogState
	offer                                    *c.CodexResetCreditInput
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

// providerUsageNextChange returns how long until a shown quota label changes:
// a countdown crossing a whole minute (window resets and the reset-credit
// expiry), a window resetting, or local midnight changing a weekday reset
// label. It is never zero, so a rebuild cannot spin.
func providerUsageNextChange(values []c.ProviderAccountUsage, now time.Time) time.Duration {
	year, month, day := now.Date()
	next := time.Date(year, month, day+1, 0, 0, 0, 0, now.Location()).Sub(now)
	consider := func(at *time.Time) {
		if at == nil || !at.After(now) {
			return
		}
		// Countdowns round up to whole minutes, so they change at each minute
		// boundary measured back from the target time.
		step := at.Sub(now) % time.Minute
		if step == 0 {
			step = time.Minute
		}
		next = min(next, step)
	}
	for _, value := range values {
		for _, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
			if window != nil {
				consider(window.ResetsAt)
			}
		}
		if value.ResetCredits != nil {
			consider(value.ResetCredits.NextExpiresAt)
		}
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
			return providerUsageCurrent(value, now)
		}
	}
	return c.ProviderAccountUsage{}
}

// providerUsageCurrent clears windows that reset since the last reading: their
// usage starts over, and the Runtime refreshes them shortly after the reset.
// Until then a Claude window shows as not started, since its next window only
// begins with the next message.
func providerUsageCurrent(value c.ProviderAccountUsage, now time.Time) c.ProviderAccountUsage {
	reset := func(window *c.ProviderUsageWindow) *c.ProviderUsageWindow {
		if window == nil || window.ResetsAt == nil || window.ResetsAt.After(now) {
			return window
		}
		return &c.ProviderUsageWindow{WindowMinutes: window.WindowMinutes}
	}
	value.Session, value.Weekly = reset(value.Session), reset(value.Weekly)
	return value
}

// providerUsageNotStarted reports a Claude window whose clock has not started:
// Claude reports no reset time until the first message opens the window.
func providerUsageNotStarted(value c.ProviderAccountUsage, window *c.ProviderUsageWindow) bool {
	return value.Provider == "claude" && window != nil && window.ResetsAt == nil && window.UsedPercent == 0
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
				d.toasts.Show(u.ToastError, d.tr.ProviderUsageRefreshFailed(), u.ToastOptions{})
			}
			for _, value := range values {
				d.applyProviderUsage(value)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) workbenchStatus(ctx *n.Context) {
	row := n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center)
	available := workbenchStatusWidth(ctx, row)
	resourceWidth := n.Local(row, "resource-width", func() float32 { return 0 })
	row.Children(func() {
		entries := slices.DeleteFunc(slices.Clone(d.sidebarProviders.entries), func(entry c.ProviderSettingsEntry) bool {
			return !entry.Config.Enabled || (entry.Config.Kind != "codex" && entry.Config.Kind != "claude")
		})
		left := n.Row(ctx.Key("provider-lane")).Grow(1).MinWidth(0).AlignItems(n.Center)
		leftWidth := workbenchStatusWidth(ctx, left)
		shown := 0
		left.Children(func() {
			shown = d.providerUsageStatus(ctx.Key("provider-usage"), entries, leftWidth)
		})
		var quotaMinimum float32
		if shown > 0 {
			quotaMinimum = 26 + float32(shown)*24 + float32(shown-1)*12
		}
		d.sourceStatusBar(ctx.Key("source-status"), max(0, available-*resourceWidth-quotaMinimum))
		*resourceWidth = workbenchStatusWidth(ctx, d.resourceUsageSummary(ctx.Key("resources")))
	})
}

// LayoutBounds reports the previous frame. Request one more frame when a
// sibling, a font preference, or the sidebar changes the allocated width.
func workbenchStatusWidth(ctx *n.Context, element n.Element) float32 {
	width := element.LayoutBounds().W
	previous := n.Local(element, "status-width", func() float32 { return -1 })
	if width != *previous {
		*previous = width
		ctx.AnimationFrame()
	}
	return width
}

// providerUsageStatus draws the quota summary and returns how many providers
// it shows: only those whose active account reports a quota window.
func (d *desktop) providerUsageStatus(ctx *n.Context, entries []c.ProviderSettingsEntry, available float32) int {
	t, tr, view := d.theme, d.tr, &d.providerUsage
	if len(entries) == 0 {
		return 0
	}
	accounts := &d.settings.providers.accounts
	if accounts.values == nil && accounts.err == nil {
		d.loadProviderAccounts()
	}
	if !view.loaded && !view.refreshing && view.lastOpenRefresh.IsZero() {
		view.lastOpenRefresh = time.Now().Add(-time.Minute)
		d.requestProviderUsage(c.ProviderUsageRefresh{}, true)
	}
	// Rebuild when a shown countdown or reset label changes; the toolkit owns
	// the timer and its lifetime.
	ctx.After(providerUsageNextChange(view.values, ctx.Now()))
	width, height := ctx.Size()
	type quotaLabel struct {
		window *c.ProviderUsageWindow
		text   string
	}
	type quotaSummary struct {
		value c.ProviderAccountUsage
		tight *c.ProviderUsageWindow
		short string
		full  []quotaLabel
	}
	summaries := make([]quotaSummary, len(entries))
	shown := 0
	var shortWidth, fullWidth float32
	measure := func(text string) float32 {
		size, _ := ctx.MeasureText(0, n.Span{Text: text, Font: t.UIFont, Size: t.UIFontSize - 1.2, Weight: 400})
		return size
	}
	for i, entry := range entries {
		item := &summaries[i]
		item.value = d.providerEntryUsage(entry, ctx.Now())
		item.tight = tightestProviderUsageWindow(item.value)
		if item.tight == nil {
			continue
		}
		shown++
		item.short = d.providerUsageWindowLabel(item.tight, "")
		shortWidth += 16 + 5 + measure(item.short)
		fullWidth += 16 + 5 + 48
		for _, window := range []*c.ProviderUsageWindow{item.value.Session, item.value.Weekly} {
			if window == nil {
				continue
			}
			if len(item.full) != 0 {
				fullWidth += 5 + measure("·")
			}
			countdown := providerUsageCountdown(window.ResetsAt, ctx.Now())
			if providerUsageNotStarted(item.value, window) {
				countdown = tr.ProviderUsageNotStartedShort()
			}
			label := d.providerUsageWindowLabel(window, countdown)
			item.full = append(item.full, quotaLabel{window, label})
			fullWidth += 5 + measure(label)
		}
	}
	if shown == 0 {
		// Without quota data the bar shows nothing for these providers. Drop a
		// pending return to the panel too, or it would reopen once data returns.
		view.open = false
		if !view.confirmOpen && !view.resetting {
			view.offer = nil
		}
		d.providerResetConfirm(ctx.Key("reset-confirm"))
		return 0
	}
	// Trigger padding and the gaps between the providers it shows.
	shortWidth += float32(26 + (shown-1)*12)
	fullWidth += float32(26 + (shown-1)*12)
	anchor := t.Button(ctx.Key("trigger"), u.ButtonOptions{Label: tr.ProviderUsageTitle(), Variant: u.ButtonGhost, Size: "sm", Expanded: view.open, Popup: n.PopupDialog, Children: func() {
		n.Row(ctx).MinWidth(0).Gap(12).AlignItems(n.Center).Clip().Children(func() {
			for i, entry := range entries {
				id := entry.Config.InstanceID
				item := summaries[i]
				if item.tight == nil {
					continue
				}
				n.Row(ctx.Key(id)).Gap(5).AlignItems(n.Center).Shrink(0).Children(func() {
					if available < shortWidth {
						d.providerQuotaRing(ctx, entry.Config.Kind, item.value)
						return
					}
					assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(16, 16).AccessHidden(true)
					if available < fullWidth {
						n.Text(ctx, item.short).SingleLine().FontFeatures("tnum").TextColor(d.providerUsageTone(item.tight))
						return
					}
					d.providerQuotaBar(ctx.Key("summary-bar"), item.tight, tr.ProviderUsageTitle()).Width(48).AccessHidden(true)
					for index, label := range item.full {
						if index > 0 {
							n.Text(ctx, "·").TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
						}
						n.Text(ctx, label.text).SingleLine().FontFeatures("tnum").TextColor(d.providerUsageTone(label.window))
					}
				})
			}
		})
	}}).MinWidth(0).FontWeight(400)
	// Return to the same quota panel after canceling or resolving its confirmation.
	if view.offer != nil && !view.confirmOpen && !view.resetting {
		view.offer = nil
		view.open = true
	}
	if anchor.Clicked() {
		view.open = !view.open
		if view.open && time.Since(view.lastOpenRefresh) >= time.Minute {
			view.lastOpenRefresh = time.Now()
			d.requestProviderUsage(c.ProviderUsageRefresh{AllAccounts: true}, false)
		}
	}
	t.MorphPopover(ctx, &view.popover, anchor, &view.open, min(384, width-16), tr.ProviderUsageTitle(), func() {
		n.Column(ctx).FillWidth().Children(func() {
			n.Row(ctx).FillWidth().Height(40).PaddingStart(16).PaddingEnd(10).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ProviderUsageTitle()).Grow(1).MinWidth(0).SingleLine().
					FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				if d.providerRefreshButton(ctx, tr.ProviderUsageRefreshAll(), view.refreshing, view.refreshing) {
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
	return shown
}

func (d *desktop) providerQuotaGroup(ctx *n.Context, entry c.ProviderSettingsEntry) {
	view, tr, t := &d.providerUsage, d.tr, d.theme
	id := entry.Config.InstanceID
	accounts := &d.settings.providers.accounts
	index := slices.IndexFunc(accounts.values, func(state c.ProviderAccountState) bool { return state.ProviderInstanceID == id })
	n.Column(ctx).FillWidth().PaddingStart(16).PaddingEnd(10).PaddingY(12).Gap(14).Children(func() {
		if index < 0 {
			n.Text(ctx, tr.ProviderUsageUnavailable()).TextColor(t.Tokens.Color("muted-foreground"))
			return
		}
		state := accounts.values[index]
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
				d.providerQuotaAccountPicker(ctx.Key("account"), state, row, view.resetting)
			})
			if d.providerRefreshButton(ctx, tr.ProviderUsageRefreshProvider(entry.Config.DisplayName), value.Status == "fetching", view.resetting || view.refreshing || value.Status == "fetching") {
				d.requestProviderUsage(c.ProviderUsageRefresh{ProviderInstanceID: &id, AccountID: &active}, false)
			}
		})
		n.Column(ctx).FillWidth().PaddingEnd(6).Gap(14).Children(func() {
			d.providerQuotaDetails(ctx, id, active, value, row.busy)
		})
	})
}

func (d *desktop) providerQuotaAccountPicker(ctx *n.Context, state c.ProviderAccountState, row *providerAccountRow, resetting bool) {
	t, tr := d.theme, d.tr
	const systemAccount = "system"
	selected := systemAccount
	if state.ActiveAccountID != nil {
		selected = *state.ActiveAccountID
	}
	// Accounts appear by workspace or organization name, never as email text.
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
	options := []u.SelectOption{option(systemAccount, systemName, nil)}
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
			providerAccountNameText(ctx, name).TextColor(t.Tokens.Color("muted-foreground"))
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
					mygo.RunOnMain(func() { d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.settings"), u.ToastOptions{}) })
				}
				return result, err
			})
		},
	})
}

func (d *desktop) providerQuotaDetails(ctx *n.Context, instance string, account *string, value c.ProviderAccountUsage, selecting bool) {
	t, tr, view := d.theme, d.tr, &d.providerUsage
	for i, window := range []*c.ProviderUsageWindow{value.Session, value.Weekly} {
		if window == nil {
			continue
		}
		name := tr.ProviderUsageSessionLimit()
		if i == 1 {
			name = tr.ProviderUsageWeeklyLimit()
		}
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
			n.Text(ctx, tr.ProviderUsageUnavailable()).Wrap().Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
		}
	}
	if credits := value.ResetCredits; credits != nil && credits.AvailableCount > 0 {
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

func tightestProviderUsageWindow(value c.ProviderAccountUsage) *c.ProviderUsageWindow {
	if value.Session == nil || value.Weekly != nil && value.Weekly.UsedPercent > value.Session.UsedPercent {
		return value.Weekly
	}
	return value.Session
}

func (d *desktop) providerQuotaRing(ctx *n.Context, kind string, value c.ProviderAccountUsage) {
	t := d.theme
	window := tightestProviderUsageWindow(value)
	if window == nil {
		assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(16, 16).AccessHidden(true)
		return
	}
	n.Box(ctx).Size(21, 21).AlignItems(n.Center).Justify(n.Center).AccessHidden(true).Draw(func(p *n.Painter, bounds n.Rect) {
		path := new(n.Path).Circle(bounds.X+bounds.W/2, bounds.Y+bounds.H/2, 9).Cap(n.RoundCap)
		p.StrokePath(path, 1.5, t.Tokens.Color("state-selected"))
		p.StrokePath(path.Trim(0, float32((100-window.UsedPercent)/100)), 1.5, d.providerUsageTone(window))
	}).Children(func() {
		assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(11, 11)
	})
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
	bar := n.Box(ctx).FillWidth().Height(4).Radius(u.RadiusFull).Clip().Background(t.Tokens.Color("state-selected")).
		Role(n.RoleMeter).Label(label).Range(0, 100, remaining)
	amount := bar.AnimateTo("remaining", float32(remaining), t.Tokens.Animation("motion-emphasis", "easing-standard"))
	bar.Children(func() {
		n.Box(ctx).Height(4).WidthPercent(amount).Radius(u.RadiusFull).Background(fill).AccessHidden(true)
	})
	return bar
}

func (d *desktop) providerUsageWindowLabel(window *c.ProviderUsageWindow, countdown string) string {
	label := fmt.Sprintf("%s %d%%", d.tr.ProviderUsageRemaining(), int(math.Round(100-window.UsedPercent)))
	if countdown != "" {
		label += " " + countdown
	}
	return label
}

// Match the Electron summary, including silence after a window has expired.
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
	stamp := resetsAt.In(now.Location())
	year, month, day := now.Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	skeleton := "yMd"
	if !stamp.Before(today) && stamp.Before(today.AddDate(0, 0, 1)) {
		skeleton = ""
	} else if !stamp.Before(today) && stamp.Before(today.AddDate(0, 0, 7)) {
		skeleton = "E"
	}
	return tr.ProviderUsageResetsAt(providerUsageLocalDateTime(tr.Locale, stamp, skeleton))
}

func providerUsageLocalDateTime(locale string, stamp time.Time, dateSkeleton string) string {
	clock := intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: "Hm"})
	if dateSkeleton == "" {
		return clock
	}
	return intl.FormatDate(locale, stamp, intl.DateOptions{Skeleton: dateSkeleton}) + " " + clock
}
