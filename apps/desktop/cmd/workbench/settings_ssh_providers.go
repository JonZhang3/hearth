package main

import (
	"context"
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
	host                           c.ExecutionHost
	entries                        []c.ProviderSettingsEntry
	accounts                       []c.ProviderAccountState
	fields                         map[string]*sshBinaryField
	login, progress, code, message string
	sending                        bool
	adding, backend                string // The Pi instance an account is being added to, and its model provider.
	apiKey, visible                bool   // It signs in with an API key; the sign-in's answers can be shown.
}

// Each operation retains its originating host, including after a reconnect.
func (d *desktop) sshProviderRequest(v *sshProviderDialog, method string, input any) {
	s := &d.settings.ssh
	if s.busy {
		return
	}
	s.busy = true
	v.message = ""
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
			v.login, v.progress, v.code, v.visible = "", "", "", false
			if err != nil {
				v.message = d.tr.UserError(err, "userErrors.ssh")
			} else {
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
				if v.login == id && (v.progress != p.Text || v.visible == p.Secret) {
					v.progress, v.visible = p.Text, !p.Secret
					d.window.Invalidate()
				}
			})
		}
	}
}

func (d *desktop) sshProvidersBody(ctx *n.Context, v *sshProviderDialog) {
	s, tr, t := &d.settings.ssh, d.tr, d.theme
	_, height := ctx.Size()
	t.DialogScrollBody(ctx, u.DialogScrollBodyOptions{}).MaxHeight(height * .6).Children(func() {
		n.Column(ctx).FillWidth().PaddingX(16).Gap(16).Children(func() {
			if v.message != "" {
				t.FieldError(ctx, v.message)
			}
			for _, entry := range v.entries {
				conf := entry.Config
				id := conf.InstanceID
				n.Column(ctx.Key(id)).FillWidth().Radius(u.RadiusMD).Padding(12).Border(1, t.Tokens.Color("edge")).Gap(8).Children(func() {
					n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Children(func() {
						n.Text(ctx, conf.DisplayName).Grow(1)
						if t.Button(ctx, u.ButtonOptions{Label: tr.SshSync(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
							d.sshProviderRequest(v, "provider.refresh", map[string]string{"instanceId": id})
						}
					})
					n.Text(ctx, conf.BinaryPath).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
					f := v.fields[id]
					input := t.Input(ctx, &f.text, u.FieldOptions{Label: tr.SshProviderBinary(), Disabled: s.busy})
					focused := input.Focused()
					if (input.FocusLeft() || input.Submitted()) && strings.TrimSpace(f.text) != "" && strings.TrimSpace(f.text) != conf.BinaryPath {
						d.sshProviderRequest(v, "provider.update", map[string]any{"patch": map[string]string{"instanceId": id, "binaryPath": strings.TrimSpace(f.text)}})
					}
					f.focused = focused
					for _, state := range v.accounts {
						if state.ProviderInstanceID != id {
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
						status := state.SystemDefault.AuthStatus
						if state.SystemDefault.Email != nil {
							status = *state.SystemDefault.Email
						}
						selectAccount(ctx, tr.SettingsProviderAccountsSystemDefault()+" · "+status, nil)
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
							v.login = id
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
			if v.login != "" {
				if v.progress != "" {
					n.Text(ctx, v.progress).Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize)
				}
				n.Row(ctx).FillWidth().Gap(8).Children(func() {
					i := t.Input(ctx, &v.code, u.FieldOptions{Label: tr.SshAuthenticationCode()}).Grow(1)
					if !v.visible {
						i.Password()
					}
					// A blank answer accepts what Pi proposes.
					blank := v.progress != "" && slices.ContainsFunc(v.entries, func(entry c.ProviderSettingsEntry) bool {
						return entry.Config.InstanceID == v.login && entry.Config.Kind == "pi"
					})
					answerable := !v.sending && (v.code != "" || blank)
					if t.Button(ctx, u.ButtonOptions{Label: tr.SshContinue(), Disabled: !answerable}).Clicked() || i.Submitted() && answerable {
						d.sshProviderLoginControl(v, false)
					}
				})
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: v.sending}).Clicked() {
					d.sshProviderLoginControl(v, true)
				}
			}
		})
	})
}

func (d *desktop) sshProviderLoginControl(v *sshProviderDialog, cancel bool) {
	if v.sending {
		return
	}
	id, code := v.login, v.code
	v.code = ""
	v.sending = true
	go func() {
		var err error
		if cancel {
			_, err = d.client.CancelHostProviderAccountLogin(context.Background(), v.host, c.ProviderAccountMutationInput{ProviderInstanceID: id})
		} else {
			err = d.client.SendHostProviderAccountLoginInput(context.Background(), v.host, c.ProviderAccountLoginInput{ProviderInstanceID: id, Value: code})
		}
		mygo.RunOnMain(func() {
			v.sending = false
			if v.login == id && err != nil {
				v.message = d.tr.UserError(err, "userErrors.ssh")
			}
			d.window.Invalidate()
		})
	}()
}
