package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type providerAccountsView struct {
	values  []c.ProviderAccountState
	rows    map[string]*providerAccountRow
	loading bool
	err     error
}

type providerAccountRow struct {
	busy, login, active, cancelling bool
	prompt, input                   string
	revealed                        map[string]bool
	remove                          *c.ProviderManagedAccountSummary
	removeOpen                      bool
	dialog                          u.DialogState
	err                             error
}

func (d *desktop) loadProviderAccounts() {
	view := &d.settings.providers.accounts
	if view.loading {
		return
	}
	view.loading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		values, err := d.client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "local"})
		mygo.RunOnMain(func() {
			view.loading, view.err = false, err
			if err == nil {
				view.values = values
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) applyProviderAccount(state *c.ProviderAccountState) {
	if state == nil {
		return
	}
	view := &d.settings.providers.accounts
	index := slices.IndexFunc(view.values, func(value c.ProviderAccountState) bool { return value.ProviderInstanceID == state.ProviderInstanceID })
	if index < 0 {
		view.values = append(view.values, *state)
	} else {
		view.values[index] = *state
	}
	if state.Provider == "claude" {
		mcp := &d.settings.mcp
		if inventory, ok := mcp.inventory[state.ProviderInstanceID]; ok {
			inventory.AccountConnectors = nil
			inventory.AccountConnectorsUnavailable = false
			mcp.inventory[state.ProviderInstanceID] = inventory
		}
		mcp.inventoryRevision++
		mcp.dirty = true
	}
	for _, chat := range d.chat.views {
		chat.configuration.accountLoaded = time.Time{}
		chat.invalidateSessionAccess()
	}
}

func (d *desktop) providerAccountsSettings(ctx *n.Context, entries []c.ProviderSettingsEntry) {
	view, tr, t := &d.settings.providers.accounts, d.tr, d.theme
	if view.values == nil && view.err == nil {
		d.loadProviderAccounts()
	}
	if view.rows == nil {
		view.rows = make(map[string]*providerAccountRow)
	}
	n.Text(ctx, tr.SettingsProviderAccountsDescription()).Padding(14, 20).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
	if view.err != nil {
		t.FieldError(ctx, tr.UserError(view.err, "userErrors.settings"))
		if t.Button(ctx, u.ButtonOptions{Label: tr.CommonRefresh(), Variant: u.ButtonGhost, Disabled: view.loading}).Clicked() {
			d.loadProviderAccounts()
		}
	}
	for _, entry := range entries {
		id := entry.Config.InstanceID
		index := slices.IndexFunc(view.values, func(value c.ProviderAccountState) bool { return value.ProviderInstanceID == id })
		if index < 0 {
			continue
		}
		row := view.rows[id]
		if row == nil {
			row = &providerAccountRow{revealed: make(map[string]bool)}
			view.rows[id] = row
		}
		state := view.values[index]
		n.Box(ctx.Key(id + "-separator")).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
		d.providerAccountsGroup(ctx.Key(id), entry.Config, state, row)
	}
}

func (d *desktop) providerAccountsGroup(ctx *n.Context, config c.ProviderSettingsConfig, state c.ProviderAccountState, row *providerAccountRow) {
	tr, t := d.tr, d.theme
	instance := state.ProviderInstanceID
	n.Column(ctx).FillWidth().Padding(20).Gap(12).Children(func() {
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			assets.ProviderLogo(ctx, config.Kind, t.Tokens.Dark).Size(20, 20).Shrink(0).AccessHidden(true)
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				n.Text(ctx, config.DisplayName).SingleLine().FontWeight(500)
				n.Text(ctx, tr.SettingsProviderAccountsAccountCount(len(state.Accounts))).TextColor(t.Tokens.Color("muted-foreground"))
			})
			label := tr.SettingsProviderAccountsAdd()
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: row.busy, InlineStart: true, Children: func() {
				n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, label)
			}}).Shrink(0).Clicked() {
				d.startProviderAccountLogin(row, c.ProviderAccountTargetInput{ProviderInstanceID: instance})
			}
		})
		if row.err != nil {
			var timeout providerAccountLoginTimeout
			if errors.As(row.err, &timeout) {
				t.FieldError(ctx, tr.SettingsProviderAccountsLoginTimedOut())
			} else {
				t.FieldError(ctx, tr.UserError(row.err, "userErrors.settings"))
			}
		}
		if row.login {
			d.providerAccountLoginControls(ctx.Key("login"), instance, row)
		}
		systemLabel := tr.SettingsProviderAccountsUnknownStatus()
		if state.SystemDefault.Label != nil {
			systemLabel = *state.SystemDefault.Label
		}
		d.providerAccountChoice(ctx.Key("system"), row, instance, "", tr.SettingsProviderAccountsSystemDefault(), state.SystemDefault.Email, systemLabel, state.ActiveAccountID == nil, nil)
		for _, account := range state.Accounts {
			detail := tr.SettingsProviderAccountsUnknownStatus()
			if parsed, err := time.Parse(time.RFC3339, account.LastAuthenticatedAt); err == nil {
				detail = tr.SettingsProviderAccountsLastAuthenticated(parsed.Local().Format("2006-01-02 15:04"))
			}
			if account.AuthStatus == "reauthentication_required" {
				detail = tr.ChatComposerAccountNeedsSignIn()
			}
			if account.WorkspaceName != nil {
				detail = *account.WorkspaceName + " · " + detail
			} else if account.OrganizationName != nil {
				detail = *account.OrganizationName + " · " + detail
			}
			d.providerAccountChoice(ctx.Key(account.AccountID), row, instance, account.AccountID, "", &account.Email, detail, state.ActiveAccountID != nil && *state.ActiveAccountID == account.AccountID, &account)
		}
		d.providerAccountRemoveDialog(ctx.Key("remove"), instance, row)
	})
}

func (d *desktop) providerAccountChoice(ctx *n.Context, row *providerAccountRow, instance, key, title string, email *string, detail string, active bool, managed *c.ProviderManagedAccountSummary) {
	tr, t := d.tr, d.theme
	n.Row(ctx).FillWidth().MinWidth(0).Padding(10, 12).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).AlignItems(n.Center).Gap(4).Children(func() {
		reveal := func() n.Element {
			revealed := row.revealed[key]
			element := d.providerAccountReveal(ctx.Key("email"), *email, &revealed)
			row.revealed[key] = revealed
			return element
		}
		n.Column(ctx).MinWidth(0).Grow(1).Margin(0, 12, 0, 0).Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
				if title != "" {
					n.Text(ctx, title).MinWidth(0).SingleLine().FontWeight(500)
				} else if email != nil {
					reveal()
				}
				if active {
					t.Badge(ctx, u.BadgeOptions{Variant: u.ButtonSecondary, InlineStart: true, Children: func() {
						n.Icon(ctx, icons.Get("CheckmarkCircle02Icon", false)).Size(12, 12).AccessHidden(true)
						n.Text(ctx, tr.SettingsProviderAccountsActive()).SingleLine().FontWeight(400)
					}})
				}
			})
			if title != "" && email != nil {
				// On its own line the toggle keeps its natural width at the start.
				reveal().AlignSelf(n.Start)
			} else {
				n.Text(ctx, detail).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if !active && t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProviderAccountsUse(), Variant: u.ButtonGhost, Disabled: row.busy}).Shrink(0).Clicked() {
			var accountID *string
			if key != "" {
				accountID = &key
			}
			d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
				return d.client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: instance, AccountID: accountID})
			})
		}
		if managed != nil {
			action := func(label, icon string) bool {
				button := t.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: row.busy, Children: func() {
					n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
				}}).Shrink(0)
				return t.Tooltip(ctx, button, label).Clicked()
			}
			if action(tr.SettingsProviderAccountsReauthenticate(), "Login03Icon") {
				d.startProviderAccountLogin(row, c.ProviderAccountTargetInput{ProviderInstanceID: instance, AccountID: key})
			}
			if action(tr.SettingsProviderAccountsRemove(), "Delete02Icon") {
				row.remove, row.removeOpen = managed, true
			}
		}
	})
}

func (d *desktop) mutateProviderAccount(row *providerAccountRow, action func(context.Context) (*c.ProviderAccountState, error)) {
	row.busy, row.err = true, nil
	d.runCloseWork(func() {
		state, err := action(context.Background())
		mygo.RunOnMain(func() {
			row.busy, row.err = false, err
			d.applyProviderAccount(state)
			d.window.Invalidate()
		})
	})
}

type providerAccountLoginTimeout struct{}

func (providerAccountLoginTimeout) Error() string { return "Provider sign-in timed out" }

func (d *desktop) startProviderAccountLogin(row *providerAccountRow, target c.ProviderAccountTargetInput) {
	row.login, row.active, row.cancelling, row.prompt, row.input = true, false, false, "", ""
	request := c.ProviderAccountMutationInput{ProviderInstanceID: target.ProviderInstanceID}
	d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
		progress, stop := context.WithCancel(ctx)
		defer stop()
		go d.pollProviderAccountLogin(progress, request, row)
		var result *c.ProviderAccountLoginResult
		var err error
		if target.AccountID == "" {
			result, err = d.client.AddProviderAccount(ctx, request)
		} else {
			result, err = d.client.ReauthenticateProviderAccount(ctx, target)
		}
		stop()
		mygo.RunOnMain(func() {
			row.login, row.active, row.cancelling, row.prompt, row.input = false, false, false, "", ""
		})
		if err != nil {
			return nil, err
		}
		if result.Status == "timed_out" {
			return nil, providerAccountLoginTimeout{}
		}
		return result.State, nil
	})
}

func (d *desktop) pollProviderAccountLogin(ctx context.Context, request c.ProviderAccountMutationInput, row *providerAccountRow) {
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			progress, err := d.client.ProviderAccountLoginProgress(probe, request)
			cancel()
			if err == nil {
				mygo.RunOnMain(func() {
					if ctx.Err() == nil {
						row.prompt, row.active = progress.Text, progress.Active
						d.window.Invalidate()
					}
				})
			}
		}
	}
}

func (d *desktop) providerAccountLoginControls(ctx *n.Context, instance string, row *providerAccountRow) {
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Gap(6).Children(func() {
		if row.prompt != "" {
			n.Scroll(ctx).FillWidth().MaxHeight(140).Children(func() {
				n.Text(ctx, row.prompt).FillWidth().Wrap().Selectable()
			})
		}
		n.Row(ctx).FillWidth().Wrap().Gap(6).AlignItems(n.Center).Children(func() {
			label := tr.SettingsProviderAccountsLoginInput()
			t.Input(ctx, &row.input, u.FieldOptions{Label: label, Placeholder: label, Disabled: !row.active || row.cancelling}).Password().Grow(1)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseSubmit(), Variant: u.ButtonOutline, Disabled: !row.active || row.cancelling || strings.TrimSpace(row.input) == ""}).Clicked() {
				input := c.ProviderAccountLoginInput{ProviderInstanceID: instance, Value: strings.TrimSpace(row.input)}
				row.input = ""
				go func() {
					if err := d.client.SendProviderAccountLoginInput(context.Background(), input); err != nil {
						mygo.RunOnMain(func() {
							if row.login {
								row.err = err
								d.window.Invalidate()
							}
						})
					}
				}()
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonGhost, Disabled: !row.active || row.cancelling}).Clicked() {
				row.cancelling = true
				go func() {
					result, err := d.client.CancelProviderAccountLogin(context.Background(), c.ProviderAccountMutationInput{ProviderInstanceID: instance})
					mygo.RunOnMain(func() {
						if row.login && (err != nil || !result.Cancelled) {
							row.cancelling, row.err = false, err
							d.window.Invalidate()
						}
					})
				}()
			}
		})
	})
}

func (d *desktop) providerAccountRemoveDialog(ctx *n.Context, instance string, row *providerAccountRow) {
	if row.remove == nil {
		return
	}
	t, tr := d.theme, d.tr
	account := *row.remove
	// Name the account without the redacted email, which reads as noise in prose.
	email := providerAccountDisplayName(account)
	if email == "" && row.revealed[account.AccountID] {
		email = account.Email
	} else if email == "" {
		email = tr.SettingsProviderAccountsThisAccount()
	}
	detail := tr.SettingsProviderAccountsRemoveDescription(email)
	if account.Provider == "codex" {
		detail = tr.SettingsProviderAccountsRemoveCodexDescription(email)
	}
	options := u.AlertDialogOptions{Title: tr.SettingsProviderAccountsRemoveTitle(), Description: detail}
	t.AlertDialogContent(ctx, &row.dialog, &row.removeOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &row.removeOpen, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &row.removeOpen, options, u.ButtonOptions{Label: tr.SettingsProviderAccountsRemove(), Variant: u.ButtonDestructive, Disabled: row.busy}, true).Clicked() {
				row.removeOpen = false
				d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
					return d.client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: instance, AccountID: account.AccountID})
				})
			}
		})
	})
}

// providerAccountDisplayName is the workspace or organization a managed
// account belongs to, or "" when the Provider reports neither.
func providerAccountDisplayName(account c.ProviderManagedAccountSummary) string {
	switch {
	case account.WorkspaceName != nil && *account.WorkspaceName != "":
		return *account.WorkspaceName
	case account.OrganizationName != nil && *account.OrganizationName != "":
		return *account.OrganizationName
	}
	return ""
}

// providerAccountName labels a managed account in account pickers without
// showing its email as text.
type providerAccountName struct {
	label  string // accessible and typeahead label
	name   string // visible workspace or organization name, if any
	masked string // redacted email, drawn blurred when the name is missing or shared
}

// providerAccountNames names accounts by workspace or organization. A missing
// name gets a numbered label, and a name shared by several accounts keeps a
// blurred email beside it so the choices stay distinguishable.
func (d *desktop) providerAccountNames(accounts []c.ProviderManagedAccountSummary) []providerAccountName {
	counts := map[string]int{}
	for _, account := range accounts {
		counts[providerAccountDisplayName(account)]++
	}
	names := make([]providerAccountName, len(accounts))
	for i, account := range accounts {
		name := providerAccountDisplayName(account)
		names[i] = providerAccountName{label: name, name: name}
		if name == "" {
			names[i].label = d.tr.SettingsProviderAccountsUnnamed(strconv.Itoa(i + 1))
		}
		if name == "" || counts[name] > 1 {
			names[i].masked = redactProviderAccount(account.Email)
		}
	}
	return names
}

// providerAccountNameText draws a picker account name. Color set on the
// returned row reaches both texts through the native text tree.
func providerAccountNameText(ctx *n.Context, account providerAccountName) n.Element {
	row := n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center)
	row.Children(func() {
		if account.name != "" {
			n.Text(ctx, account.name).MinWidth(0).SingleLine()
		}
		if account.masked != "" {
			n.Text(ctx, account.masked).MinWidth(0).SingleLine().Blur(2).AccessHidden(true)
		}
	})
	return row
}
