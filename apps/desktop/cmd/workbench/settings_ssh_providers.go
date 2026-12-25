package main

import (
	"cmp"
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

type sshBinaryField struct {
	text    string
	focused bool
}
type sshProviderDialog struct {
	host            c.ExecutionHost
	entries         []c.ProviderSettingsEntry
	accounts        []c.ProviderAccountState
	fields          map[string]*sshBinaryField
	login           string           // The instance being signed in.
	message         i18n.UserMessage // What failed.
	signIn          providerSignIn
	adding, backend string // The Pi instance an account is being added to, and its model provider.
	apiKey          bool   // It signs in with an API key.
}

// Each operation retains its originating host, including after a reconnect.
func (d *desktop) sshProviderRequest(v *sshProviderDialog, method string, input any) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.busy = true
	v.message = i18n.UserMessage{}
	release := d.authorizeSSH([]string{*v.host.ConnectionProfileID})
	ctx, cancel := context.WithCancel(context.Background())
	if method == "provider.accounts.add" {
		go d.sshProviderProgress(ctx, v, v.login)
	}
	go func() {
		defer cancel()
		var err error
		if method != "" {
			_, err = d.client.RequestHostProvider(ctx, v.host, method, input)
		}
		var entries []c.ProviderSettingsEntry
		var accounts []c.ProviderAccountState
		if err == nil {
			entries, err = d.client.ListHostProviders(ctx, v.host)
		}
		if err == nil {
			accounts, err = d.client.ListHostProviderAccounts(ctx, v.host)
		}
		mygo.RunOnMain(func() {
			release()
			s.busy = false
			v.login, v.signIn = "", providerSignIn{}
			switch {
			case sshSignInCanceled(err):
				// Without signing in to the host the dialog has nothing to show.
				if v.entries == nil && s.providers == v && s.mode == "providers" {
					s.mode = ""
				}
			case err != nil:
				v.message = d.tr.ExplainError(err, "userErrors.ssh")
			default:
				v.entries, v.accounts = entries, accounts
				for _, item := range entries {
					id := item.Config.InstanceID
					if f := v.fields[id]; f == nil || !f.focused {
						v.fields[id] = &sshBinaryField{text: item.Config.BinaryPath}
					}
				}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) sshProviderProgress(ctx context.Context, v *sshProviderDialog, id string) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p, err := d.client.HostProviderAccountLoginProgress(ctx, v.host, c.ProviderAccountMutationInput{ProviderInstanceID: id})
			if err != nil || p == nil {
				continue
			}
			mygo.RunOnMain(func() {
				state := &v.signIn
				if v.login == id && (state.prompt != p.Text || state.active != p.Active || state.secret != p.Secret) {
					state.prompt, state.active, state.secret = p.Text, p.Active, p.Secret
					d.window.Invalidate()
				}
			})
		}
	}
}

func providerMissingRank(entry c.ProviderSettingsEntry) int {
	if entry.Snapshot != nil && !entry.Snapshot.Installed {
		return 1
	}
	return 0
}

func (d *desktop) sshProvidersBody(ctx *n.Context, v *sshProviderDialog) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	_, height := ctx.Size()
	t.DialogScrollBody(ctx, u.DialogScrollBodyOptions{}).MaxHeight(height * .6).Children(func() {
		n.Column(ctx).FillWidth().PaddingX(16).Gap(16).Children(func() {
			if v.message.Text != "" {
				d.failureNotice(ctx, "", v.message)
			} else if v.entries == nil {
				n.Row(ctx).FillWidth().Height(64).Justify(n.Center).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					t.Spinner(ctx, tr.SettingsProvidersLoading()).Size(16, 16)
				})
			}
			// Installed Providers come first; the others only need their path.
			entries := slices.Clone(v.entries)
			slices.SortStableFunc(entries, func(a, b c.ProviderSettingsEntry) int {
				return cmp.Compare(providerMissingRank(a), providerMissingRank(b))
			})
			for _, entry := range entries {
				conf := entry.Config
				id := conf.InstanceID
				n.Column(ctx.Key(id)).FillWidth().Radius(u.RadiusMD).Padding(12).Border(1, t.Tokens.Color("edge")).Gap(8).Children(func() {
					n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Children(func() {
						assets.ProviderLogo(ctx, conf.Kind, t.Tokens.Dark).Size(16, 16).Shrink(0).AccessHidden(true)
						n.Text(ctx, conf.DisplayName).MinWidth(0).SingleLine().FontWeight(500)
						n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
							status, glyph, _ := d.providerSettingsStatus(entry)
							dot, color := d.providerStatusColors(glyph)
							d.providerStatusDot(ctx, dot)
							n.Text(ctx, status).SingleLine().TextColor(color)
						})
						if t.Button(ctx, u.ButtonOptions{Label: tr.SshSync(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
							d.sshProviderRequest(v, "provider.refresh", map[string]string{"instanceId": id})
						}
					})
					f := v.fields[id]
					input := t.Input(ctx, &f.text, u.FieldOptions{Label: tr.SshProviderBinary(), Disabled: s.busy})
					focused := input.Focused()
					if (input.FocusLeft() || input.Submitted()) && strings.TrimSpace(f.text) != "" && strings.TrimSpace(f.text) != conf.BinaryPath {
						d.sshProviderRequest(v, "provider.update", map[string]any{"patch": map[string]string{"instanceId": id, "binaryPath": strings.TrimSpace(f.text)}})
					}
					f.focused = focused
					if providerMissingRank(entry) != 0 {
						return
					}
					if v.login == id {
						d.providerAccountLoginControls(ctx.Key("sign-in"), conf.Kind, id, v.host, &v.signIn, func(err error) {
							v.message = i18n.UserMessage{}
							if err != nil {
								v.message = tr.ExplainError(err, "userErrors.ssh")
							}
						})
						return
					}
					for _, state := range v.accounts {
						if state.ProviderInstanceID != id || c.ProviderSharesLogin(state.Provider) {
							// A host has no vault for copies of a shared sign-in.
							continue
						}
						selectAccount := func(ctx *n.Context, label string, account *string) {
							variant := u.ButtonOutline
							if account == nil && state.ActiveAccountID == nil || account != nil && state.ActiveAccountID != nil && *account == *state.ActiveAccountID {
								variant = u.ButtonSecondary
							}
							if t.Button(ctx, u.ButtonOptions{Label: label, Variant: variant, Disabled: s.busy}).Grow(1).Clicked() {
								d.sshProviderRequest(v, "provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: id, AccountID: account})
							}
						}
						label := tr.SettingsProviderAccountsSystemDefault()
						if state.SystemDefault.Email != nil {
							label += " · " + *state.SystemDefault.Email
						}
						selectAccount(ctx, label, nil)
						names := d.providerAccountNames(state.Accounts)
						for i, a := range state.Accounts {
							n.Row(ctx.Key(a.AccountID)).FillWidth().Gap(8).Children(func() {
								label := names[i].label
								if a.Name == nil && a.Email != "" {
									label = a.Email
								}
								selectAccount(ctx, label, &a.AccountID)
								if t.Button(ctx, u.ButtonOptions{Label: tr.SshRemove(), Variant: u.ButtonGhost, Disabled: s.busy}).Clicked() {
									d.sshProviderRequest(v, "provider.accounts.remove", c.ProviderAccountTargetInput{ProviderInstanceID: id, AccountID: a.AccountID})
								}
							})
						}
						signIn := func(add c.ProviderAccountAddInput) {
							add.ProviderInstanceID = id
							v.login, v.signIn = id, startedProviderSignIn()
							d.sshProviderRequest(v, "provider.accounts.add", add)
						}
						if v.adding == id {
							add, submitted := d.accountBackendFields(ctx.Key("backend"), &v.backend, &v.apiKey, s.busy)
							cancelled := false
							n.Row(ctx).FillWidth().Gap(8).Justify(n.End).Children(func() {
								cancelled = t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked()
								if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProviderAccountsSignIn(), Disabled: s.busy || add == nil}).Clicked() {
									submitted = true
								}
							})
							submitted = submitted && add != nil && !s.busy
							if submitted || cancelled {
								v.adding, v.backend, v.apiKey = "", "", false
							}
							if submitted {
								signIn(*add)
							}
						} else if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProviderAccountsAdd(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
							// Pi signs in to one model provider at a time.
							if conf.Kind == "pi" {
								v.adding, v.backend, v.apiKey = id, "", false
							} else {
								signIn(c.ProviderAccountAddInput{})
							}
						}
						return
					}
					n.Text(ctx, tr.SshHostToolsAuthentication()).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
				})
			}
		})
	})
}
