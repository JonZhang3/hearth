package main

import (
	"cmp"
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

// pluginSkillsShown is how many Skills a plugin's page lists at first.
const pluginSkillsShown = 5

// Every part of a plugin's page is a block in the same color, with this padding.
// Its labels, such as "Address", share one column.
const pluginBlockPadding, pluginLabelWidth = 18, 140

// pluginIndent sets a row off from the one it belongs to. An arrow that folds
// the row stands in that space.
const pluginIndent = 24

// pluginRowGap is the space between a row of a block and the line next to it.
const pluginRowGap = 12

// pluginRows lays out the rows of a block, one below the other with a line
// between them.
func (d *desktop) pluginRows(ctx *n.Context, count int, row func(i int)) {
	n.Column(ctx).FillWidth().Gap(pluginRowGap).Children(func() {
		for i := range count {
			if i > 0 {
				d.theme.Separator(ctx.Key("line-"+strconv.Itoa(i)), false, true)
			}
			row(i)
		}
	})
}

// pluginBlock is one part of a plugin's page. Its title stands above it.
func (d *desktop) pluginBlock(ctx *n.Context, key, title string, content func()) {
	t := d.theme
	n.Column(ctx.Key(key)).FillWidth().Gap(12).Children(func() {
		n.Text(ctx, title).FontWeight(600).Role(n.RoleHeading).Level(2)
		n.Column(ctx).FillWidth().Gap(14).Padding(pluginBlockPadding).Radius(u.RadiusXL).Background(t.Tokens.Color("sunken")).Children(content)
	})
}

// pluginPage shows one plugin and everything the user can do with it.
func (d *desktop) pluginPage(ctx *n.Context, plugin c.ServicePlugin, width float32) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	n.Column(ctx.Key("plugin-" + plugin.ID)).FillWidth().Gap(28).Children(func() {
		n.Column(ctx).FillWidth().Gap(20).Children(func() {
			label := tr.SettingsSectionsPlugins()
			back := t.Button(ctx.Key("back"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", MutedForeground: true, Children: func() {
				n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, label).SingleLine()
			}}).AlignSelf(n.Start).Margin(0, 0, 0, -14)
			if back.Clicked() {
				s.selected = ""
			}
			d.pluginHeader(ctx, plugin)
			if plugin.Code != nil && !plugin.Added() { // Otherwise it stands with the accounts.
				n.Column(ctx.Key("code")).FillWidth().Padding(pluginBlockPadding).Radius(u.RadiusXL).Background(t.Tokens.Color("sunken")).Children(func() { d.pluginCode(ctx, plugin) })
			}
			d.pluginProblem(ctx, plugin)
		})
		d.pluginBlock(ctx, "about", tr.SettingsPluginsAbout(), func() {
			n.Text(ctx, plugin.About).FillWidth().Wrap().FixedLineHeight(t.UIFontSize * 1.7)
			d.pluginExamples(ctx, plugin, plugin.Examples)
		})
		d.pluginBlock(ctx, "server", tr.SettingsPluginsServer(), func() { d.pluginServer(ctx, plugin) })
		if len(plugin.Tools) > 0 {
			d.pluginBlock(ctx, "tools", tr.SettingsPluginsToolsTitle(), func() { d.pluginTools(ctx, plugin) })
		}
		if own := pluginOwnServers(plugin); len(own) > 0 {
			d.pluginBlock(ctx, "own", tr.SettingsPluginsOwnTitle(), func() {
				// Nothing can be chosen when every agent always uses its own.
				if !plugin.Added() && slices.ContainsFunc(plugin.Own, func(entry c.ServiceDuplicate) bool { return !entry.Fixed }) {
					n.Text(ctx, tr.SettingsPluginsOwnDefault()).FillWidth().Wrap().TextColor(t.Tokens.Color("muted-foreground"))
				}
				d.pluginOwn(ctx, plugin, own)
			})
		}
		if plugin.Repository == "" {
			return
		}
		d.pluginSkills(ctx, plugin)
		n.Row(ctx.Key("source")).FillWidth().Gap(12).Wrap().AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
			if plugin.Version != nil {
				if date, ok := pluginDate(*plugin.Version); ok {
					n.Text(ctx, tr.SettingsPluginsVersion(intl.FormatDate(tr.Locale, date, intl.DateOptions{Skeleton: "yMd"}))).SingleLine()
					n.Text(ctx, "·").AccessHidden(true)
				}
			}
			if plugin.License != "" {
				n.Text(ctx, plugin.License).SingleLine()
				n.Text(ctx, "·").AccessHidden(true)
			}
			d.pluginLink(ctx, tr.SettingsPluginsRepository(), plugin.Repository)
		})
	})
}

// pluginLink opens a page in the user's browser.
func (d *desktop) pluginLink(ctx *n.Context, label, address string) {
	link := d.theme.ButtonBase(ctx.Key(address), false).Row().Gap(3).AlignItems(n.Center).Label(label).Role(n.RoleLink)
	hovered := link.Hovered()
	link.Children(func() {
		text := n.Text(ctx, label).SingleLine()
		if hovered {
			text.Underline().UnderlineOffset(4)
		}
		n.Icon(ctx, icons.Get("ArrowUpRight01Icon", false)).Size(14, 14).AccessHidden(true)
	})
	if link.Clicked() {
		_ = mygo.Shell.OpenExternal(address)
	}
}

func (d *desktop) pluginHeader(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	n.Row(ctx.Key("header")).FillWidth().MinWidth(0).Gap(16).Wrap().AlignItems(n.Center).Children(func() {
		d.pluginIcon(ctx, plugin.ID, 48)
		n.Column(ctx).Grow(1).Basis(0).MinWidth(180).Gap(2).Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
				size := t.UIFontSize * 1.6
				n.Text(ctx, plugin.Name).MinWidth(0).SingleLine().FontSize(size).FixedLineHeight(size * 1.25).FontWeight(600).LetterSpacing(-.02 * size).Role(n.RoleHeading).Level(1)
				d.pluginMarks(ctx, plugin, 18, false)
			})
			n.Row(ctx).FillWidth().MinWidth(0).GapX(8).GapY(2).Wrap().AlignItems(n.Center).TextColor(muted).Children(func() {
				status := ""
				switch plugin.State {
				case c.ServicePluginDownloading:
					status = tr.SettingsPluginsDownloading()
				case c.ServicePluginSigningIn:
					if plugin.Code == nil { // Otherwise it stands with the code.
						status = tr.SettingsPluginsSigningIn()
					}
				}
				if status != "" {
					t.Spinner(ctx, status).Size(14, 14).AccessHidden(true)
					n.Text(ctx, status).Role(n.RoleStatus)
					return
				}
				n.Text(ctx, tr.SettingsPluginsProvided(plugin.Developer)).SingleLine()
				if plugin.Update != nil && plugin.Version != nil {
					if date, ok := pluginDate(plugin.Update.ServicePluginVersion); ok {
						n.Text(ctx, "·").AccessHidden(true)
						n.Text(ctx, tr.SettingsPluginsUpdateFrom(intl.FormatDate(tr.Locale, date, intl.DateOptions{Skeleton: "MMMd"}))).SingleLine()
					}
					if strings.HasPrefix(plugin.Repository, "https://github.com/") {
						d.pluginLink(ctx, tr.SettingsPluginsViewChanges(), strings.TrimSuffix(plugin.Repository, ".git")+"/compare/"+plugin.Version.Commit+"..."+plugin.Update.Commit)
					}
				}
			})
		})
		n.Row(ctx.Key("actions")).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() { d.pluginActions(ctx, plugin) })
	})
}

// pluginActions are the buttons for the plugin's state. The main one is last.
func (d *desktop) pluginActions(ctx *n.Context, plugin c.ServicePlugin) {
	s, tr := &d.settings.plugins, d.tr
	busy := s.pending[plugin.ID] || pluginSigningIn(plugin)
	change := func(method string) { d.changePlugin(method, c.ServicePluginRequest{ID: plugin.ID}, nil) }
	if plugin.State == c.ServicePluginDownloading || plugin.State == c.ServicePluginSigningIn {
		if plugin.Code == nil && d.pluginButton(ctx, tr.CommonCancel(), "Cancel01Icon", u.ButtonOutline, busy) {
			change("cancel")
		}
		return
	}
	if !plugin.Added() {
		label, icon := tr.SettingsPluginsConnect(), "Link01Icon"
		if plugin.Failure != "" && plugin.Failure != c.ServicePluginRevokeFailed {
			label, icon = tr.SettingsPluginsRetry(), "RefreshIcon"
		}
		if d.pluginButton(ctx, label, icon, u.ButtonDefault, busy) {
			change("connect")
		}
		return
	}
	connected := plugin.State == c.ServicePluginConnected
	d.pluginStatus(ctx, plugin)
	d.pluginMenu(ctx, plugin, busy)
	if plugin.Update != nil && !plugin.Damaged && d.pluginButton(ctx, tr.SettingsPluginsUpdate(), "Download01Icon", u.ButtonOutline, busy) {
		d.updatePlugin(plugin, "")
	}
	if !connected {
		if len(plugin.Accounts) > 0 && d.pluginButton(ctx, tr.SettingsPluginsReconnect(), "Link01Icon", u.ButtonDefault, busy) {
			d.changePlugin("connect", c.ServicePluginRequest{ID: plugin.ID, Account: plugin.Accounts[0].ID}, nil)
		}
		return
	}
	if d.pluginButton(ctx, tr.SettingsPluginsUse(), "Chat01Icon", u.ButtonDefault, !d.canStartChat()) {
		d.usePlugin(ctx, tr.SettingsPluginsUsePrompt(plugin.Name))
	}
}

func (d *desktop) pluginButton(ctx *n.Context, label, icon string, variant u.ButtonVariant, disabled bool) bool {
	return d.theme.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Variant: variant, Disabled: disabled, InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
		n.Text(ctx, label).SingleLine()
	}}).Clicked()
}

// pluginMenu holds what is rarely done to the plugin itself.
func (d *desktop) pluginMenu(ctx *n.Context, plugin c.ServicePlugin, busy bool) {
	s, tr := &d.settings.plugins, d.tr
	var actions []u.ContextMenuAction
	if plugin.Previous != nil {
		actions = append(actions, u.ContextMenuAction{ID: "restore", Label: tr.SettingsPluginsRestore(), Icon: "Undo02Icon"}, u.ContextMenuAction{})
	}
	actions = append(actions, u.ContextMenuAction{ID: "remove", Label: tr.SettingsPluginsRemove(), Icon: "Delete02Icon", Destructive: true})
	switch d.pluginMoreMenu(ctx, &s.menu, "icon", actions, busy) {
	case "remove":
		s.dialog.show("remove", plugin)
	case "restore":
		d.changePlugin("restore", c.ServicePluginRequest{ID: plugin.ID}, nil)
	}
}

// pluginMoreMenu is a "more" button with its menu. It returns the chosen action.
func (d *desktop) pluginMoreMenu(ctx *n.Context, state *u.ContextMenuState, size string, actions []u.ContextMenuAction, busy bool) string {
	t, label := d.theme, d.tr.CommonMoreActions()
	trigger := t.Button(ctx.Key("more"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: size, Popup: n.PopupMenu, Expanded: state.Open, Disabled: busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
	}})
	t.Tooltip(ctx, trigger, label)
	state.AlignEnd = true
	return t.ContextMenu(ctx, state, trigger, actions)
}

// pluginProblem explains what keeps the plugin from working.
func (d *desktop) pluginProblem(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	if !plugin.Added() { // Otherwise it stands with the accounts.
		d.pluginFailure(ctx, plugin)
	}
	if plugin.Damaged {
		n.Column(ctx.Key("damaged")).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
			t.Notice(ctx, u.NoticeOptions{Text: tr.SettingsPluginsDamaged()})
			if d.pluginButton(ctx, tr.SettingsPluginsDownloadAgain(), "Download01Icon", u.ButtonOutline, d.settings.plugins.pending[plugin.ID]) {
				d.changePlugin("repair", c.ServicePluginRequest{ID: plugin.ID}, nil)
			}
		})
	}
}

// pluginFailure tells why the last attempt to connect did not finish.
func (d *desktop) pluginFailure(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	switch plugin.Failure {
	case "":
	case c.ServicePluginSignInFailed:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresSignIn()})
	case c.ServicePluginSameAccount:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresSameAccount(plugin.Name), Neutral: true})
	case c.ServicePluginOtherAccount:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresOtherAccount()})
	case c.ServicePluginRevokeFailed:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresRevoke(plugin.Name)})
	case c.ServicePluginStorageFailed:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresStorage()})
	default:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: d.skillUpdateReason(plugin.Failure)})
	}
}

// pluginLabelRow is a row of a block whose label stands in the common column.
func (d *desktop) pluginLabelRow(ctx *n.Context, label string, content func()) {
	n.Row(ctx.Key(label)).FillWidth().MinWidth(0).MinHeight(20).Gap(16).AlignItems(n.Center).Children(func() {
		n.Text(ctx, label).Width(pluginLabelWidth).Shrink(0).SingleLine().TextColor(d.theme.Tokens.Color("muted-foreground"))
		content()
	})
}

// pluginAccountRow is a labeled row that belongs to an account. What follows its
// label stays in the common column.
func (d *desktop) pluginAccountRow(ctx *n.Context, label string, content func()) {
	n.Row(ctx.Key(label)).FillWidth().MinWidth(0).MinHeight(20).PaddingStart(pluginIndent).Gap(16).AlignItems(n.Center).Children(func() {
		n.Text(ctx, label).Width(pluginLabelWidth - pluginIndent).Shrink(0).SingleLine().TextColor(d.theme.Tokens.Color("muted-foreground"))
		content()
	})
}

// pluginCode is everything about a sign-in with a code: it shows the code the
// user has to type on the service's page, takes them there with the code in the
// clipboard, and waits until they are done or cancel.
func (d *desktop) pluginCode(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().MinWidth(0).GapX(16).GapY(12).Wrap().AlignItems(n.Center).Children(func() {
		n.Column(ctx).Grow(1).Basis(0).MinWidth(180).Gap(4).Children(func() {
			title := tr.SettingsPluginsCodeTitle(plugin.Name)
			n.Row(ctx).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
				t.Spinner(ctx, title).Size(14, 14).Shrink(0).AccessHidden(true)
				n.Text(ctx, title).Role(n.RoleStatus).Grow(1).Basis(0).MinWidth(0).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
			})
			size := t.UIFontSize * 1.6
			n.Text(ctx, plugin.Code.Code).SingleLine().Selectable().FontSize(size).FixedLineHeight(size * 1.25).FontWeight(600).FontFeatures("tnum").LetterSpacing(.06 * size)
		})
		n.Row(ctx).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() {
			if d.pluginButton(ctx, tr.CommonCancel(), "Cancel01Icon", u.ButtonGhost, d.settings.plugins.pending[plugin.ID]) {
				d.changePlugin("cancel", c.ServicePluginRequest{ID: plugin.ID}, nil)
			}
			if d.pluginButton(ctx, tr.SettingsPluginsCodeOpen(plugin.Name), "Copy01Icon", u.ButtonDefault, false) {
				mygo.Clipboard.WriteText(plugin.Code.Code)
				_ = mygo.Shell.OpenExternal(plugin.Code.URL)
			}
		})
	})
}

// pluginSigningIn reports whether the user is signing in to the added plugin.
// The browser serves one sign-in at a time.
func pluginSigningIn(plugin c.ServicePlugin) bool {
	return plugin.AddingAccount || slices.ContainsFunc(plugin.Accounts, func(account c.ServicePluginAccount) bool { return account.State == c.ServicePluginSigningIn })
}

// pluginServer tells which server the plugin's tools come from, and manages the
// accounts they are used with.
func (d *desktop) pluginServer(ctx *n.Context, plugin c.ServicePlugin) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	d.pluginLabelRow(ctx, tr.SettingsPluginsAddress(), func() {
		n.Row(ctx).Grow(1).Basis(0).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
			n.Text(ctx, plugin.Endpoint).MinWidth(0).SingleLine().Selectable()
			d.pluginCopyAddress(ctx, plugin.Endpoint)
		})
	})
	if !plugin.Added() {
		d.pluginLabelRow(ctx, tr.SettingsPluginsAuthorization(), func() {
			n.Text(ctx, tr.SettingsPluginsAuthorizationNeeded()).MinWidth(0).SingleLine()
		})
		if plugin.ReadOnlyOption {
			d.pluginLabelRow(ctx, tr.SettingsPluginsReadOnly(), func() {
				n.Text(ctx, tr.SettingsPluginsReadOnlyDefault()).MinWidth(0).SingleLine()
			})
		}
		return
	}
	for i, account := range plugin.Accounts {
		t.Separator(ctx.Key("line-"+account.ID), false, true)
		n.Column(ctx.Key(account.ID)).FillWidth().Gap(pluginRowGap).Children(func() { d.pluginAccount(ctx, plugin, i) })
	}
	t.Separator(ctx.Key("line"), false, true)
	if plugin.AddingAccount && plugin.Code != nil {
		d.pluginCode(ctx, plugin)
		return
	}
	n.Row(ctx.Key("add")).FillWidth().MinWidth(0).Gap(12).AlignItems(n.Center).Children(func() {
		if plugin.AddingAccount {
			d.pluginBrowserWait(ctx, plugin.ID)
			return
		}
		if d.pluginAccountButton(ctx, tr.SettingsPluginsAccountsAdd(), "Add01Icon", s.pending[plugin.ID] || pluginSigningIn(plugin)) {
			d.changePlugin("connect", c.ServicePluginRequest{ID: plugin.ID}, nil)
		}
	})
	d.pluginFailure(ctx, plugin)
}

// pluginAccount shows one account: whether its sign-in still holds, and whether
// the service may change things with it.
func (d *desktop) pluginAccount(ctx *n.Context, plugin c.ServicePlugin, i int) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	account, busy := plugin.Accounts[i], s.pending[plugin.ID] || pluginSigningIn(plugin)
	change := func(method string) {
		d.changePlugin(method, c.ServicePluginRequest{ID: plugin.ID, Account: account.ID}, nil)
	}
	// The name has no label, which would leave it too little room.
	n.Row(ctx.Key("account")).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Center).Children(func() {
		name := d.pluginAccountName(plugin, i)
		n.Row(ctx).Grow(1).Basis(0).MinWidth(0).Children(func() {
			text := n.Text(ctx, name).MinWidth(0).SingleLine().FontWeight(500)
			t.TooltipIfTruncated(ctx, text, text, name)
		})
		n.Row(ctx).Shrink(0).Gap(12).AlignItems(n.Center).Children(func() {
			label, icon, action := tr.SettingsPluginsReconnect(), "Link01Icon", "connect"
			switch account.State {
			case c.ServicePluginSigningIn:
				if plugin.Code == nil { // Otherwise it stands below the name.
					d.pluginBrowserWait(ctx, plugin.ID)
				}
				return
			case c.ServicePluginConnected:
				label = "" // Nothing is left to do, so the menu has the rest.
			case c.ServicePluginLimited:
				label = tr.SettingsPluginsGrant()
			case c.ServicePluginNoRepositories:
				label, icon, action = tr.SettingsPluginsRepositoriesChoose(), "ArrowUpRight01Icon", "install"
			}
			mark, state, color := d.pluginAccountState(account.State)
			d.pluginState(ctx, mark, state, color)
			run := func(action string) {
				if action == "install" {
					_ = mygo.Shell.OpenExternal(plugin.ResourcesURL)
					return
				}
				change(action)
			}
			if label != "" && d.pluginAccountButton(ctx, label, icon, busy) {
				run(action)
			}
			disconnect := u.ContextMenuAction{ID: "disconnect", Label: tr.SettingsPluginsDisconnect(), Icon: "LinkOffIcon"}
			var actions []u.ContextMenuAction
			switch account.State {
			case c.ServicePluginConnected:
				actions = append(actions, u.ContextMenuAction{ID: "connect", Label: tr.SettingsPluginsReconnect(), Icon: "RefreshIcon"}, disconnect)
			case c.ServicePluginLimited, c.ServicePluginNoRepositories:
				actions = append(actions, disconnect)
			}
			if len(plugin.Accounts) > 1 { // The last one goes with the plugin.
				actions = append(actions, u.ContextMenuAction{ID: "removeAccount", Label: tr.SettingsPluginsAccountsRemove(), Icon: "Delete02Icon", Destructive: true})
			}
			if len(actions) == 0 {
				return
			}
			menu := s.accountMenus[account.ID]
			if menu == nil {
				menu = &u.ContextMenuState{}
				if s.accountMenus == nil {
					s.accountMenus = map[string]*u.ContextMenuState{}
				}
				s.accountMenus[account.ID] = menu
			}
			action = ""
			n.Row(ctx).Margin(0, -6, 0, -6).Children(func() { // Its dots end where the row does.
				action = d.pluginMoreMenu(ctx, menu, "icon-sm", actions, busy)
			})
			switch action {
			case "connect", "disconnect":
				run(action)
			case "removeAccount":
				s.dialog.show("removeAccount", plugin)
				s.dialog.account, s.dialog.name = account.ID, name
			}
		})
	})
	if account.State == c.ServicePluginSigningIn && plugin.Code != nil {
		n.Row(ctx.Key("code")).FillWidth().PaddingStart(pluginIndent).Children(func() { d.pluginCode(ctx, plugin) })
	}
	if plugin.ReadOnlyOption {
		d.pluginReadOnly(ctx, plugin, i)
	}
	d.pluginResources(ctx, plugin, account)
}

// pluginReadOnly is the switch that keeps an account from changing anything.
func (d *desktop) pluginReadOnly(ctx *n.Context, plugin c.ServicePlugin, i int) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	account := plugin.Accounts[i]
	d.pluginAccountRow(ctx, tr.SettingsPluginsReadOnly(), func() {
		n.Text(ctx, tr.SettingsPluginsReadOnlyDescription(plugin.Name)).Grow(1).Basis(0).MinWidth(0).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
		readOnly := account.Access == c.ServiceAccessRead
		if !t.Switch(ctx, &readOnly, u.SwitchOptions{Label: tr.SettingsPluginsReadOnly(), Disabled: s.pending[plugin.ID]}).Changed() {
			return
		}
		if readOnly {
			d.setPluginAccess(plugin.ID, account.ID, c.ServiceAccessRead)
			return
		}
		s.dialog.show("write", plugin)
		s.dialog.account, s.dialog.name = account.ID, plugin.Name
		if len(plugin.Accounts) > 1 {
			s.dialog.name = d.pluginAccountName(plugin, i)
		}
	})
}

// pluginAccountName is the account's name, or its number if the service did not
// tell it.
func (d *desktop) pluginAccountName(plugin c.ServicePlugin, i int) string {
	if name := plugin.Accounts[i].Name; name != "" {
		return name
	}
	return d.tr.SettingsPluginsAccountsUnnamed(strconv.Itoa(i + 1))
}

// pluginBrowserWait shows that the user has to go on in the browser.
func (d *desktop) pluginBrowserWait(ctx *n.Context, plugin string) {
	status := d.tr.SettingsPluginsSigningIn()
	d.theme.Spinner(ctx, status).Size(14, 14).AccessHidden(true)
	n.Text(ctx, status).Role(n.RoleStatus).MinWidth(0).SingleLine().TextColor(d.theme.Tokens.Color("muted-foreground"))
	if d.pluginAccountButton(ctx, d.tr.CommonCancel(), "Cancel01Icon", d.settings.plugins.pending[plugin]) {
		d.changePlugin("cancel", c.ServicePluginRequest{ID: plugin}, nil)
	}
}

// pluginAccountButton is a small button inside a block.
func (d *desktop) pluginAccountButton(ctx *n.Context, label, icon string, disabled bool) bool {
	return d.theme.Button(ctx.Key(icon), u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: disabled, InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
		n.Text(ctx, label).SingleLine()
	}}).Shrink(0).Clicked()
}

// setPluginAccess limits an account to reading, or no longer. The switch shows
// it while Runtime asks the service what it offers then.
func (d *desktop) setPluginAccess(id, account, access string) {
	s := &d.settings.plugins
	if i := s.index(id); i >= 0 {
		for j := range s.entries[i].Accounts {
			if s.entries[i].Accounts[j].ID == account {
				s.entries[i].Accounts[j].Access = access
			}
		}
	}
	d.changePlugin("setAccess", c.ServicePluginRequest{ID: id, Account: account, Access: access}, nil)
}

// pluginCopyAddress copies the server's address and shows for a moment that it did.
func (d *desktop) pluginCopyAddress(ctx *n.Context, address string) {
	s, t, label := &d.settings.plugins, d.theme, d.tr.ChatResponseCopy()
	button := t.Button(ctx.Key("copy"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
		if remaining := s.copied.Sub(ctx.Now()); remaining > 0 {
			n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("success")).AccessHidden(true)
			ctx.After(remaining)
			return
		}
		n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(16, 16).AccessHidden(true)
	}}).Shrink(0).MarginY(-4) // The row keeps the height of its text.
	if t.Tooltip(ctx, button, label).Clicked() {
		mygo.Clipboard.WriteText(address)
		s.copied = ctx.Now().Add(1600 * time.Millisecond)
		ctx.Invalidate()
	}
}

// pluginToolGroup is a folded or open group of tools on a plugin's page.
type pluginToolGroup struct {
	open       bool
	disclosure u.DisclosureState
}

// pluginTools lists what the service offers, first the tools that only read. A
// permission is set for a group or for one tool.
func (d *desktop) pluginTools(ctx *n.Context, plugin c.ServicePlugin) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	first := true
	for _, group := range []struct{ id, label string }{{c.ServiceToolsRead, tr.SettingsPluginsToolsRead()}, {c.ServiceToolsWrite, tr.SettingsPluginsToolsWrite()}} {
		var tools []c.ServicePluginTool
		permission := "" // What the group's tools have in common, if anything.
		for _, tool := range plugin.Tools {
			if tool.Group != group.id {
				continue
			}
			if len(tools) == 0 {
				permission = tool.Permission
			} else if permission != tool.Permission {
				permission = ""
			}
			tools = append(tools, tool)
		}
		if len(tools) == 0 {
			continue
		}
		view := s.toolGroups[group.id]
		if view == nil {
			view = &pluginToolGroup{}
			if s.toolGroups == nil {
				s.toolGroups = map[string]*pluginToolGroup{}
			}
			s.toolGroups[group.id] = view
		}
		if !first {
			t.Separator(ctx.Key("line-"+group.id), false, true)
		}
		first = false
		n.Column(ctx.Key("tools-" + group.id)).FillWidth().Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).Gap(12).AlignItems(n.Center).Children(func() {
				header := t.ButtonBase(ctx.Key("header"), false).Row().Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(n.Center).Justify(n.Start).Label(group.label).Expanded(view.open)
				header.Children(func() {
					icon := "ArrowRight01Icon"
					if view.open {
						icon = "ArrowDown01Icon"
					}
					n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(muted).AccessHidden(true)
					n.Text(ctx, group.label).SingleLine().FontWeight(500)
					n.Text(ctx, strconv.Itoa(len(tools))).FontFeatures("tnum").TextColor(muted)
				})
				if header.Clicked() {
					view.open = !view.open
				}
				d.pluginPermission(ctx, plugin.ID, group.label, permission, c.ServicePluginRequest{Group: group.id})
			})
			// What unfolds is cut off at its edges, so it leaves room for the
			// controls that reach past the row.
			n.Column(ctx).Margin(0, -12, 0, 0).Children(func() {
				t.Disclosure(ctx, &view.disclosure, view.open, func() {
					// The tools line up with the group's name, right of its arrow.
					n.Column(ctx).FillWidth().Gap(pluginRowGap).Padding(pluginRowGap, 12, 4, pluginIndent).Children(func() {
						t.Separator(ctx, false, true)
						d.pluginRows(ctx, len(tools), func(i int) { d.pluginTool(ctx, plugin.ID, tools[i]) })
					})
				})
			})
		})
	}
}

// pluginTool is one tool with its permission.
func (d *desktop) pluginTool(ctx *n.Context, plugin string, tool c.ServicePluginTool) {
	t := d.theme
	name := cmp.Or(tool.Title, tool.Name)
	n.Row(ctx.Key(tool.Name)).FillWidth().MinWidth(0).Gap(24).AlignItems(n.Center).Children(func() {
		about := n.Column(ctx).Grow(1).Basis(0).MinWidth(0).Gap(2)
		if tool.Permission == c.ServiceToolOff {
			about.Opacity(.5)
		}
		about.Children(func() {
			n.Text(ctx, name).FillWidth().SingleLine()
			if tool.Description != "" {
				// Services write for models, so only the first sentence is for people.
				full := strings.Join(strings.Fields(tool.Description), " ")
				line := firstSentence(full)
				text := n.Text(ctx, line).FillWidth().Wrap().MaxLines(2).Ellipsis("…").TextColor(t.Tokens.Color("muted-foreground"))
				t.TooltipWithOptions(ctx, text, full, u.TooltipOptions{Hidden: line == full && !text.Truncated()})
			}
		})
		d.pluginPermission(ctx, plugin, name, tool.Permission, c.ServicePluginRequest{Tool: tool.Name})
	})
}

// sentenceEnd is where one English sentence ends and another one starts. A single
// letter before the period belongs to an abbreviation, such as "e.g.".
var sentenceEnd = regexp.MustCompile("[a-zA-Z0-9)`]{2}[.!?] [A-Z`]")

// firstSentence returns text up to the end of its first sentence.
func firstSentence(text string) string {
	if end := sentenceEnd.FindStringIndex(text); end != nil {
		return text[:end[0]+3]
	}
	return text
}

// pluginPermission chooses what agents may do with the tool or group in change.
// An empty value stands for a group whose tools differ.
func (d *desktop) pluginPermission(ctx *n.Context, plugin, label, value string, change c.ServicePluginRequest) {
	t, tr := d.theme, d.tr
	t.SelectChoiceWithOptions(ctx.Key("permission"), &value, []u.SelectOption{
		{Value: c.ServiceToolAllow, Label: tr.SettingsPluginsToolsAllow(), Description: tr.SettingsPluginsToolsAllowDescription(), Icon: "CheckmarkCircle01Icon"},
		{Value: c.ServiceToolFollow, Label: tr.SettingsPluginsToolsFollow(), Description: tr.SettingsPluginsToolsFollowDescription(), Icon: "Message01Icon"},
		{Value: c.ServiceToolAsk, Label: tr.SettingsPluginsToolsAsk(), Description: tr.SettingsPluginsToolsAskDescription(), Icon: "HandIcon"},
		{Value: c.ServiceToolOff, Label: tr.SettingsPluginsToolsOff(), Description: tr.SettingsPluginsToolsOffDescription(), Icon: "UnavailableIcon"},
	}, u.SelectChoiceOptions{Label: tr.SettingsPluginsToolsPermission(label), Placeholder: tr.SettingsPluginsToolsMixed(), Controlled: true, Inline: true, Small: true, Ghost: true, AlignEnd: true, PanelWidth: 260, Disabled: d.settings.plugins.pending[plugin],
		RenderValue: func(ctx *n.Context, text string) {
			// Only a permission the user set stands out.
			shown := n.Text(ctx, text).Grow(1).MinWidth(0).SingleLine()
			if value == "" || value == c.ServiceToolFollow {
				shown.TextColor(t.Tokens.Color("muted-foreground"))
			}
		},
		OnValueChange: func(next []string) {
			if len(next) > 0 && next[0] != value {
				change.ID, change.Permission = plugin, next[0]
				d.changePlugin("setToolPermission", change, nil)
			}
		},
	}).Shrink(0).Margin(-4, -12, -4, 0) // Its arrow ends where the row does.
}

// pluginOwn lists the agents that have the service without the plugin. Once it
// is added, the user chooses for each which of the two it uses.
func (d *desktop) pluginOwn(ctx *n.Context, plugin c.ServicePlugin, own [][]c.ServiceDuplicate) {
	t, tr := d.theme, d.tr
	// here and elsewhere describe the plugin's connection and an agent's own.
	readOnly := false
	var names []string
	for i, account := range plugin.Accounts {
		readOnly = readOnly || plugin.ReadOnlyOption && account.Access == c.ServiceAccessRead
		names = append(names, d.pluginAccountName(plugin, i))
	}
	here, elsewhere := formatChatToolSummary(tr.Locale, names), tr.SettingsPluginsOwnUseOwnDescription()
	if readOnly {
		elsewhere = tr.SettingsPluginsOwnUnrestricted()
	}
	if plugin.ReadOnlyOption && len(names) == 1 {
		access := tr.SettingsPluginsAccessWrite()
		if readOnly {
			access = tr.SettingsPluginsAccessRead()
		}
		here = tr.SettingsPluginsOwnUsePluginDescription(here, access)
	}
	d.pluginRows(ctx, len(own), func(i int) {
		entries := own[i]
		agent := entries[0]
		line := d.pluginOwnLine(entries)
		if plugin.Added() {
			switch {
			case agent.Fixed:
				line = tr.SettingsPluginsOwnFixed(line)
			case !agent.Kept:
				line = tr.SettingsPluginsOwnUnused(line)
			case readOnly:
				line = tr.SettingsPluginsOwnUnrestricted() // The choice tells where it comes from.
			}
		}
		n.Row(ctx.Key(agent.ProviderInstanceID)).FillWidth().MinWidth(0).Gap(12).AlignItems(n.Center).Children(func() {
			d.pluginAgent(ctx, agent, line)
			if !plugin.Added() || agent.Fixed {
				return
			}
			value := "plugin"
			if agent.Kept {
				value = "own"
			}
			t.SelectChoiceWithOptions(ctx.Key("use"), &value, []u.SelectOption{
				{Value: "plugin", Label: tr.SettingsPluginsOwnUsePlugin(), Description: here},
				{Value: "own", Label: d.pluginOwnSource(entries), Description: elsewhere},
			}, u.SelectChoiceOptions{Label: agent.ProviderName, Controlled: true, Inline: true, Small: true, Ghost: true, AlignEnd: true, PanelWidth: 260, Disabled: d.settings.plugins.pending[plugin.ID], OnValueChange: func(next []string) {
				if len(next) == 0 || (next[0] == "own") == agent.Kept {
					return
				}
				// Every choice is sent, with the one for this agent changed.
				var kept []c.ServiceDuplicate
				for _, entry := range plugin.Own {
					keep := entry.Kept
					if entry.ProviderInstanceID == agent.ProviderInstanceID {
						keep = next[0] == "own"
					}
					if keep && !entry.Fixed {
						kept = append(kept, entry)
					}
				}
				d.changePlugin("setOwn", c.ServicePluginRequest{ID: plugin.ID, Own: kept}, nil)
			}}).Shrink(0).Margin(0, -12, 0, 0) // Its arrow ends where the row does.
		})
	})
}

// pluginAgent names an agent, with a line about its own servers.
func (d *desktop) pluginAgent(ctx *n.Context, agent c.ServiceDuplicate, line string) {
	t := d.theme
	assets.ProviderLogo(ctx, agent.ProviderKind, t.Tokens.Dark).Size(20, 20).Shrink(0).AccessHidden(true)
	n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
		n.Text(ctx, agent.ProviderName).FillWidth().SingleLine()
		n.Text(ctx, line).FillWidth().Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
	})
}

// pluginOwnSource names where an agent's own servers come from, as a choice.
func (d *desktop) pluginOwnSource(entries []c.ServiceDuplicate) string {
	tr, first := d.tr, entries[0]
	if slices.ContainsFunc(entries, func(entry c.ServiceDuplicate) bool { return entry.Kind != first.Kind }) {
		return tr.SettingsPluginsOwnUseOwn()
	}
	switch {
	case first.Kind == c.ServiceDuplicateConnector && first.ProviderKind == "codex":
		return tr.SettingsPluginsOwnUseApp()
	case first.Kind == c.ServiceDuplicateConnector:
		return tr.SettingsPluginsOwnUseConnector()
	case first.Kind == c.ServiceDuplicatePlugin:
		return tr.SettingsPluginsOwnUseInstalled()
	}
	return tr.SettingsPluginsOwnUseMcp()
}

// pluginOwnLine names the servers of one agent.
func (d *desktop) pluginOwnLine(entries []c.ServiceDuplicate) string {
	tr := d.tr
	var names []string
	for _, entry := range entries {
		switch entry.Kind {
		case c.ServiceDuplicateConnector:
			if entry.ProviderKind == "codex" {
				names = append(names, tr.SettingsPluginsOwnApp(entry.Name))
			} else {
				names = append(names, tr.SettingsPluginsOwnConnector(entry.Name))
			}
		case c.ServiceDuplicatePlugin:
			names = append(names, tr.SettingsPluginsOwnPlugin(entry.Name))
		default:
			names = append(names, tr.SettingsPluginsOwnMcp(entry.Name))
		}
	}
	return formatChatToolSummary(tr.Locale, names)
}

// pluginExamples start a new Chat once the agents can do what they ask for.
func (d *desktop) pluginExamples(ctx *n.Context, plugin c.ServicePlugin, examples []string) {
	if len(examples) == 0 {
		return
	}
	t := d.theme
	usable := plugin.State == c.ServicePluginConnected && d.canStartChat()
	n.Column(ctx.Key("examples")).FillWidth().Gap(8).Children(func() {
		n.Text(ctx, d.tr.SettingsPluginsTry()).SingleLine().TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleHeading).Level(3)
		n.Row(ctx).FillWidth().Gap(8).Wrap().Children(func() {
			for _, example := range examples {
				fill := t.Tokens.Color("raised")
				body := func() {
					if usable { // The icon tells that a click starts a Chat.
						n.Icon(ctx, icons.Get("Chat01Icon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
					}
					n.Text(ctx, example).MinWidth(0).SingleLine()
				}
				if !usable {
					n.Row(ctx.Key(example)).MaxWidthPercent(100).Padding(6, 14).Radius(16).Background(fill).Children(body)
					continue
				}
				badge := t.ButtonBase(ctx.Key(example), false).Row().AlignItems(n.Center).Gap(6).MaxWidthPercent(100).Padding(6, 14).Radius(16).Label(example)
				if badge.Hovered() {
					// It has to differ from the block, which can have the color of "raised-hover".
					fill = t.Tokens.Color("state-active").Over(fill)
				}
				badge.Background(fill).Children(body)
				if badge.Clicked() {
					d.usePlugin(ctx, example)
				}
			}
		})
	})
}

// usePlugin leaves Settings for a new Chat with text for the user to send.
func (d *desktop) usePlugin(ctx *n.Context, text string) {
	d.closeSettings(ctx)
	// The Composer takes the focus, not what had it before Settings opened.
	d.settings.returnFocus = false
	d.createChatWith(text)
}

// The rows of a plugin's Skills are as high as their controls, and their names
// share one column.
const pluginSkillRowHeight, pluginSkillNameWidth = 24, 190

// pluginSkills lists the plugin's Skills. A long list starts with the first ones
// and has a button that shows all of them, or only the first ones again.
func (d *desktop) pluginSkills(ctx *n.Context, plugin c.ServicePlugin) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	skills := plugin.Skills
	if !s.allSkills && len(skills) > pluginSkillsShown {
		skills = skills[:pluginSkillsShown]
	}
	n.Column(ctx.Key("skills-part")).FillWidth().Gap(8).Children(func() {
		d.pluginBlock(ctx, "skills", tr.SettingsSectionsSkills(), func() {
			if len(skills) == 0 {
				d.pluginSkillsMissing(ctx, plugin)
			}
			d.pluginRows(ctx, len(skills), func(i int) {
				d.pluginSkill(ctx, plugin, skills[i])
			})
		})
		if len(plugin.Skills) <= pluginSkillsShown {
			return
		}
		label, icon := tr.SettingsPluginsShowAll(len(plugin.Skills)), "ArrowDown01Icon"
		if s.allSkills {
			label, icon = tr.ChatShowLess(), "ArrowUp01Icon"
		}
		if t.Button(ctx.Key("all"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
			n.Text(ctx, label).SingleLine().FontFeatures("tnum")
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
		}}).AlignSelf(n.End).Expanded(s.allSkills).Clicked() {
			s.allSkills = !s.allSkills
		}
	})
}

// pluginSkillsMissing stands for the Skills of a plugin that is not added while
// Runtime reads them, or tells that it could not.
func (d *desktop) pluginSkillsMissing(ctx *n.Context, plugin c.ServicePlugin) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	n.Row(ctx).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
		if s.readFailed {
			n.Text(ctx, tr.SettingsPluginsSkillsFailed()).Role(n.RoleStatus).Grow(1).Basis(0).MinWidth(0).Wrap().TextColor(muted)
			if d.pluginAccountButton(ctx, tr.SettingsPluginsRetry(), "RefreshIcon", false) {
				d.readPlugin(plugin.ID)
			}
			return
		}
		status := tr.SettingsPluginsSkillsReading()
		t.Spinner(ctx, status).Size(14, 14).Shrink(0).AccessHidden(true)
		n.Text(ctx, status).Role(n.RoleStatus).MinWidth(0).SingleLine().TextColor(muted)
	})
}

// pluginSkill is one Skill of the plugin. It unfolds to its whole description
// and its file, which exists once the plugin was added.
func (d *desktop) pluginSkill(ctx *n.Context, plugin c.ServicePlugin, skill c.ServicePluginSkill) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	open := s.openSkills[skill.Name]
	row := n.Column(ctx.Key(skill.Name)).FillWidth()
	// The row moves between the height of one line and that of its content, as
	// last measured. It clips only on the way, as that would cut the focus rings.
	measured := n.Local(row, "measured", func() float32 { return pluginSkillRowHeight })
	target := float32(0)
	if open {
		target = 1
	}
	if ctx.Preferences().ReduceMotion {
		row.Jump("open", target)
	}
	progress := row.AnimateTo("open", target, t.Tokens.Animation("motion-slow", "easing-standard"))
	moving := progress != target
	if moving {
		row.Height(pluginSkillRowHeight + (*measured-pluginSkillRowHeight)*progress).Clip()
	}
	row.Children(func() {
		content := n.Column(ctx).FillWidth().Shrink(0).Gap(10)
		content.Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).Gap(12).AlignItems(n.Start).Children(func() {
				header := t.ButtonBase(ctx.Key("header"), false).Row().Justify(n.Start).Label(skill.Name).Expanded(open)
				header.Grow(1).Basis(0).MinWidth(0).Gap(12).AlignItems(n.Start).Children(func() {
					n.Icon(ctx, icons.Get("BookOpen02Icon", false)).Size(16, 16).Shrink(0).MarginY(4).TextColor(muted).AccessHidden(true)
					name := n.Text(ctx, skill.Name).Width(pluginSkillNameWidth).Shrink(0).SingleLine().FixedLineHeight(pluginSkillRowHeight)
					t.TooltipIfTruncated(ctx, name, name, skill.Name)
					about := n.Text(ctx, skill.Description).Grow(1).Basis(0).MinWidth(0).FixedLineHeight(pluginSkillRowHeight).TextColor(muted)
					if open || moving {
						about.Wrap()
					} else {
						about.SingleLine()
					}
				})
				toggled := header.Clicked()
				n.Row(ctx).Shrink(0).Height(pluginSkillRowHeight).Gap(12).AlignItems(n.Center).Children(func() {
					if len(skill.Shadowed) > 0 {
						note := n.Text(ctx, tr.SettingsPluginsShadowed()).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
						t.Tooltip(ctx, note, tr.SettingsPluginsShadowedDescription(formatChatToolSummary(tr.Locale, skill.Shadowed)))
					}
					if plugin.Added() {
						d.pluginSkillSwitch(ctx, plugin.ID, skill)
					}
					icon := "ArrowRight01Icon"
					if open {
						icon = "ArrowDown01Icon"
					}
					// It does what the header does, which the keyboard and a screen
					// reader use.
					arrow := t.ButtonBase(ctx.Key("arrow"), false).TabStop(false).AccessHidden(true)
					arrow.Children(func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(muted) })
					toggled = arrow.Clicked() || toggled
				})
				if toggled {
					if s.openSkills == nil {
						s.openSkills = map[string]bool{}
					}
					s.openSkills[skill.Name] = !open
				}
			})
			if plugin.SkillsFolder == "" || !open && !moving {
				return
			}
			n.Row(ctx.Key("file")).FillWidth().MinWidth(0).PaddingStart(28).Gap(12).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.SettingsPluginsSkillFile()).Width(pluginSkillNameWidth).Shrink(0).SingleLine().TextColor(muted)
				file := "skills/" + skill.Name + "/SKILL.md"
				link := t.ButtonBase(ctx.Key("open"), false).MinWidth(0).Label(file).TextColor(t.Tokens.Color("primary-text"))
				hovered := link.Hovered()
				link.Children(func() {
					text := n.Text(ctx, file).MinWidth(0).SingleLine()
					if hovered {
						text.Underline().UnderlineOffset(4)
					}
				})
				if link.Clicked() {
					d.openPluginSkill(plugin, skill)
				}
			})
		})
		if height := content.Bounds().H; height > 0 && height != *measured {
			*measured = height
			ctx.AnimationFrame()
		}
	})
}

// pluginSkillSwitch turns a Skill on or off for every agent.
func (d *desktop) pluginSkillSwitch(ctx *n.Context, plugin string, skill c.ServicePluginSkill) {
	s, enabled := &d.settings.plugins, skill.Enabled
	if !d.theme.Switch(ctx, &enabled, u.SwitchOptions{Label: skill.Name, Disabled: s.pending[plugin]}).Changed() {
		return
	}
	// Show the change while Runtime saves it.
	if i := s.index(plugin); i >= 0 {
		for j := range s.entries[i].Skills {
			if s.entries[i].Skills[j].Name == skill.Name {
				s.entries[i].Skills[j].Enabled = enabled
			}
		}
	}
	d.changePlugin("setSkillEnabled", c.ServicePluginRequest{ID: plugin, Skill: skill.Name, Enabled: enabled}, nil)
}

// pluginSkillReader is the window that shows a Skill's SKILL.md. The file is not
// edited there: agents only get the files as they were downloaded.
type pluginSkillReader struct {
	state u.DialogState
	menu  u.ContextMenuState
	open  bool
	skill c.ServicePluginSkill
	path  string // Where the file is on this computer.
	// markdown is the file once it was read. request tells a late answer apart.
	markdown string
	loading  bool
	err      error
	request  int
}

// openPluginSkill shows the SKILL.md of one of the plugin's Skills.
func (d *desktop) openPluginSkill(plugin c.ServicePlugin, skill c.ServicePluginSkill) {
	r := &d.settings.plugins.reader
	r.open, r.skill, r.path = true, skill, filepath.Join(plugin.SkillsFolder, skill.Name, "SKILL.md")
	r.markdown, r.err, r.loading = "", nil, true
	r.menu = u.ContextMenuState{Width: 208}
	r.request++
	request := r.request
	go func() {
		var result struct{ Markdown string }
		err := d.client.Request(context.Background(), "plugins.readSkill", c.ServicePluginRequest{ID: plugin.ID, Skill: skill.Name}, &result)
		mygo.RunOnMain(func() {
			if r.request != request {
				return
			}
			r.loading, r.err, r.markdown = false, err, result.Markdown
			d.window.Invalidate()
		})
	}()
}

// pluginSkillDialog is the window of openPluginSkill.
func (d *desktop) pluginSkillDialog(ctx *n.Context) {
	r, tr := &d.settings.plugins.reader, d.tr
	d.skillWindow(ctx, &r.state, &r.open, r.skill.Name, func() {
		d.skillWindowHead(ctx, r.skill.Name, r.skill.Description, 48, nil)
	}, func() {
		actions := []u.ContextMenuAction{
			{ID: "reveal", Label: tr.SettingsSkillsReveal(), Icon: "FolderOpenIcon"},
			{ID: "copy", Label: tr.SettingsSkillsCopyMarkdown(), Icon: "Copy01Icon", Disabled: r.markdown == ""},
		}
		switch d.pluginMoreMenu(ctx, &r.menu, "icon", actions, false) {
		case "reveal":
			mygo.Shell.ShowItemInFolder(r.path)
		case "copy":
			ctx.WriteClipboard(r.markdown)
			d.toasts.Show(u.ToastSuccess, tr.SettingsSkillsCopySucceeded(), u.ToastOptions{})
		}
	}, func() {
		d.skillWindowText(ctx, r.loading, r.err, r.markdown, r.skill.Description)
	})
}

// updatePlugin installs the new version. Runtime answers with what it may do
// that the present one may not, and waits until the user confirmed that.
func (d *desktop) updatePlugin(plugin c.ServicePlugin, confirmed string) {
	d.changePlugin("update", c.ServicePluginRequest{ID: plugin.ID, Confirmed: confirmed}, func(plugin c.ServicePlugin) {
		if plugin.Update != nil && len(plugin.Update.Permissions) > 0 {
			d.settings.plugins.dialog.show("update", plugin)
		}
	})
}

// pluginDialog is the question a change waits for.
type pluginDialog struct {
	state u.DialogState
	open  bool
	kind  string // "update", "write", "removeAccount" or "remove"
	// plugin stays as it was asked about while the dialog closes.
	plugin c.ServicePlugin
	// account is the ID of the one that "write" and "removeAccount" are about,
	// and name what the dialog calls it.
	account, name string
}

func (p *pluginDialog) show(kind string, plugin c.ServicePlugin) {
	p.open, p.kind, p.plugin = true, kind, plugin
}

func (d *desktop) pluginDialogs(ctx *n.Context) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	p := &s.dialog
	plugin := p.plugin
	var title, action string
	var texts, list []string
	variant := u.ButtonDefault
	var confirm func()
	var revoke []string // What is left to the user after signing out.
	if !plugin.Revokes {
		revoke = []string{tr.SettingsPluginsRemoveRevoke(plugin.Name)}
	}
	switch p.kind {
	case "update":
		title, action, texts = tr.SettingsPluginsUpdatePermissionsTitle(), tr.SettingsPluginsUpdate(), []string{tr.SettingsPluginsUpdatePermissionsDescription()}
		for _, permission := range plugin.Update.Permissions {
			if permission.Script != "" {
				list = append(list, tr.SettingsPluginsUpdatePermissionsScript(permission.Skill, permission.Script))
			} else {
				list = append(list, tr.SettingsPluginsUpdatePermissionsTools(permission.Skill, permission.Tools))
			}
		}
		confirm = func() { d.updatePlugin(plugin, plugin.Update.Commit) }
	case "write":
		title, action, texts = tr.SettingsPluginsWriteTitle(p.name), tr.SettingsPluginsWriteConfirm(), []string{tr.SettingsPluginsWriteDescription()}
		confirm = func() { d.setPluginAccess(plugin.ID, p.account, c.ServiceAccessWrite) }
	case "removeAccount":
		title, action, variant = tr.SettingsPluginsRemoveTitle(p.name), tr.SettingsPluginsRemove(), u.ButtonDestructive
		texts = append([]string{tr.SettingsPluginsAccountsRemoveDescription()}, revoke...)
		confirm = func() {
			d.changePlugin("removeAccount", c.ServicePluginRequest{ID: plugin.ID, Account: p.account}, nil)
		}
	case "remove":
		title, action, variant = tr.SettingsPluginsRemoveTitle(plugin.Name), tr.SettingsPluginsRemove(), u.ButtonDestructive
		text := tr.SettingsPluginsRemoveDescription()
		if plugin.Repository == "" {
			text = tr.SettingsPluginsRemoveToolsDescription()
		}
		texts = append([]string{text}, revoke...)
		confirm = func() {
			d.changePlugin("remove", c.ServicePluginRequest{ID: plugin.ID}, nil)
		}
	default:
		return
	}
	options := u.AlertDialogOptions{Title: title, Description: strings.Join(append(slices.Clone(texts), list...), "\n")}
	options.Footer = func() {
		t.AlertDialogCancel(ctx, &p.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
		if t.AlertDialogAction(ctx.Key("confirm"), &p.open, options, u.ButtonOptions{Label: action, Variant: variant}, false).Clicked() {
			confirm()
		}
	}
	t.AlertDialogContent(ctx.Key("plugin-dialog"), &p.state, &p.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, title)
			for i, text := range texts {
				t.AlertDialogDescription(ctx.Key("text-"+strconv.Itoa(i)), text)
			}
		})
		if len(list) == 0 {
			return
		}
		n.Scroll(ctx.Key("list")).FillWidth().MaxHeight(200).Children(func() {
			n.Column(ctx).FillWidth().Gap(6).Children(func() {
				for i, line := range list {
					n.Text(ctx.Key(strconv.Itoa(i)), line).FillWidth().Wrap()
				}
			})
		})
	})
}
