package main

import (
	"context"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// systemAccountOption is the option value of the Provider's own sign-in;
// Hearth's accounts use their IDs, which are UUIDs.
const systemAccountOption = "system"

// providerAccountOption is the option value of an account.
func providerAccountOption(id *string) string {
	if id == nil {
		return systemAccountOption
	}
	return *id
}

// providerAccountFromOption is the account an option value stands for.
func providerAccountFromOption(value string) *string {
	if value == systemAccountOption {
		return nil
	}
	return &value
}

// providerAccountOptions lists the accounts of an instance for a select: the
// Provider's own sign-in, then Hearth's. mark is a quiet note at the end of an
// account's row, "" for none. The names are by option value.
func (d *desktop) providerAccountOptions(state c.ProviderAccountState, mark func(*string) string) ([]u.SelectOption, map[string]providerAccountName) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	names := map[string]providerAccountName{}
	option := func(id *string, name providerAccountName, detail string) u.SelectOption {
		value, note := providerAccountOption(id), mark(id)
		names[value] = name
		return u.SelectOption{Value: value, Label: name.label, Description: detail, Render: func(ctx *n.Context, item n.Element) {
			n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
				providerAccountNameText(ctx, name).FillWidth()
				if detail != "" {
					n.Text(ctx, detail).FillWidth().FontSize(t.CaptionFontSize()).TextColor(muted)
				}
			})
			if note != "" {
				n.Text(ctx, note).Shrink(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(muted)
			}
		}}
	}
	system := tr.SettingsProviderAccountsSystemDefault()
	options := []u.SelectOption{option(nil, providerAccountName{label: system, name: system}, "")}
	// Accounts appear by worktree or organization name, never as email text.
	for i, name := range d.providerAccountNames(state.Accounts) {
		detail := ""
		if state.Accounts[i].AuthStatus != "authenticated" {
			detail = tr.ChatComposerAccountNeedsSignIn()
		}
		options = append(options, option(&state.Accounts[i].AccountID, name, detail))
	}
	return options, names
}

// accountProject is the Project whose own accounts apply to work in a
// Worktree. There is none for Chats without a Project, nor on an SSH host,
// whose work uses the accounts kept there.
func (d *desktop) accountProject(worktree string) string {
	project, _ := d.worktreeByID(worktree)
	if project == nil || project.Standalone() {
		return ""
	}
	if host, ok := d.chatWorktreeHost(worktree); !ok || host.ConnectionProfileID != nil {
		return ""
	}
	return project.Project.ID
}

// accountProjectNames names the Projects whose new work starts on an account.
func (d *desktop) accountProjectNames(instance, account string) []string {
	state, _ := d.providerAccountState(instance)
	var names []string
	for _, project := range d.namedProjects() {
		if id, set := state.ProjectAccount(project.Project.ID); set && id != nil && *id == account {
			names = append(names, project.Project.Name)
		}
	}
	return names
}

// setProjectAccount saves the account new work of a Project starts on.
func (d *desktop) setProjectAccount(input c.ProviderAccountProjectInput) {
	row := d.providerAccountRowFor(input.ProviderInstanceID)
	if row.busy {
		return
	}
	row.busy = true
	d.runCloseWork(func() {
		state, err := d.client.SetProjectProviderAccount(context.Background(), input)
		mygo.RunOnMain(func() {
			row.busy = false
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.settings"), u.ToastOptions{})
			}
			d.applyProviderAccount(state)
			d.window.Invalidate()
		})
	})
}

// projectSettingsAccounts chooses, per Provider, the account new work of a
// Project starts on. It lists the Providers in use that have accounts to
// choose from, and shows nothing without one.
func (d *desktop) projectSettingsAccounts(ctx *n.Context, project string, width float32) {
	var entries []c.ProviderSettingsEntry
	for _, entry := range d.sidebarProviders.entries {
		state, ok := d.providerAccountState(entry.Config.InstanceID)
		if ok && entry.Config.Enabled && len(state.Accounts) > 0 && !c.ProviderSharesLogin(state.Provider) {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return
	}
	t, tr := d.theme, d.tr
	d.settingsGroupCard(ctx, tr.SettingsProviderAccountsTitle(), nil, func() {
		for i, entry := range entries {
			if i > 0 {
				t.Separator(ctx, false, true)
			}
			d.projectAccountRow(ctx, project, entry.Config, width)
		}
	})
}

// projectAccountRow chooses a Project's account of one Provider. Its first
// item follows the Provider's default and names it.
func (d *desktop) projectAccountRow(ctx *n.Context, project string, config c.ProviderSettingsConfig, width float32) {
	const followDefault = "default"
	t, tr := d.theme, d.tr
	state, _ := d.providerAccountState(config.InstanceID)
	account, set := state.ProjectAccount(project)
	accounts, names := d.providerAccountOptions(state, func(*string) string { return "" })
	defaultName := names[providerAccountOption(state.ActiveAccountID)]
	followName := func(ctx *n.Context) {
		n.Text(ctx, tr.SettingsProviderAccountsFollowDefault()).Shrink(0).SingleLine().FontWeight(400)
		providerAccountNameText(ctx, defaultName).TextColor(t.Tokens.Color("muted-foreground"))
	}
	accounts[0].SeparatorBefore = true
	options := slices.Concat([]u.SelectOption{{Value: followDefault, Label: tr.SettingsProviderAccountsFollowDefault(), Description: defaultName.label, Render: func(ctx *n.Context, _ n.Element) {
		n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() { followName(ctx) })
	}}}, accounts)
	value, description := followDefault, ""
	if set {
		value, description = providerAccountOption(account), tr.SettingsProviderAccountsProjectNoSwitch()
	}
	d.settingRow(ctx, settingRow{id: "project-account:" + config.InstanceID, label: config.DisplayName, description: description, stacked: width < 640, control: func(ctx *n.Context) {
		d.settingSelect(ctx, &value, options, u.SelectChoiceOptions{
			Label: config.DisplayName, Controlled: true, Disabled: d.providerAccountRowFor(config.InstanceID).busy,
			RenderValue: func(ctx *n.Context, _ string) {
				n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
					assets.ProviderLogo(ctx, config.Kind, t.Tokens.Dark).Size(14, 14).Shrink(0).AccessHidden(true)
					if !set {
						followName(ctx)
						return
					}
					providerAccountNameText(ctx, names[value]).FontWeight(400)
				})
			},
			OnValueChange: func(next []string) {
				if len(next) != 1 || next[0] == value {
					return
				}
				input := c.ProviderAccountProjectInput{ProviderInstanceID: config.InstanceID, ProjectID: project, FollowDefault: next[0] == followDefault}
				if !input.FollowDefault {
					input.AccountID = providerAccountFromOption(next[0])
				}
				d.setProjectAccount(input)
			},
		})
	}}, width)
}
