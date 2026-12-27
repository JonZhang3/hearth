package main

import (
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// chatPluginDetails lists the plugins the Chat used in its details card, and
// whether they are still connected. A row opens the plugin's page, where the
// user can connect it again.
func (d *desktop) chatPluginDetails(ctx *n.Context) {
	w, t, tr := &d.chatServices, d.theme, d.tr
	target, ok := d.chatServicesDemand()
	if !ok || !sameChat(target, w.target) || len(w.plugins) == 0 {
		return
	}
	muted := t.Tokens.Color("muted-foreground")
	motion := t.Tokens.Animation("motion-slow", "easing-standard")
	group := n.Column(ctx.Key(target.ThreadID)).FillWidth().Shrink(0).Gap(chatDetailsRowGap)
	if w.pluginsAppear {
		w.pluginsAppear = false
		group.Jump("height", 0)
		group.Jump("opacity", 0)
	}
	// The group opens to its new height, and what is below it moves along. It
	// clips only on the way, as that would cut the rows' focus rings.
	height := chatDetailsSeparatorHeight + float32(len(w.plugins)+1)*(chatDetailsRowHeight+chatDetailsRowGap)
	if ctx.Preferences().ReduceMotion {
		group.Jump("height", height)
		group.Jump("opacity", 1)
	} else {
		if shown := group.AnimateTo("height", height, motion); shown != height {
			group.Height(shown).Clip()
		}
		group.Opacity(group.AnimateTo("opacity", 1, motion))
	}
	group.Children(func() {
		d.chatDetailsSeparator(ctx)
		n.Row(ctx).FillWidth().Shrink(0).Height(chatDetailsRowHeight).PaddingX(14).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.ChatDetailsPlugins()).SingleLine().Grow(1).MinWidth(0).TextColor(muted).Role(n.RoleHeading)
		})
		for _, plugin := range w.plugins {
			d.chatPluginRow(ctx, plugin, n.ElementTransition{Position: true, Enter: &n.Motion{Collapse: true}, Animation: &motion})
		}
	})
}

// chatPluginRow shows one account of a plugin. With transition it comes in
// among the other rows and moves when the last used account changes.
func (d *desktop) chatPluginRow(ctx *n.Context, plugin c.ChatPlugin, transition n.ElementTransition) {
	t := d.theme
	row := n.Row(ctx.Key(plugin.Account.ID)).FillWidth().Shrink(0).Height(chatDetailsRowHeight).PaddingX(14).Gap(6).AlignItems(n.Center).Transition(transition)
	icon, state, color := d.pluginAccountState(plugin.Account.State)
	label, account := d.chatPluginLabel(plugin)
	if d.chatPressableRow(row, label+", "+state) {
		d.showPlugin(ctx, plugin.ID)
	}
	row.Children(func() {
		mark, brand := d.pluginGlyph(plugin.ID, t.Tokens.Color("foreground"))
		n.Icon(ctx, mark).Size(16, 16).Shrink(0).TextColor(brand).AccessHidden(true)
		name := n.Text(ctx, plugin.Name).SingleLine().MinWidth(0)
		if account == "" {
			name.Grow(1)
		} else {
			name.Shrink(0)
			// The account gives way to the state.
			n.Text(ctx, account).SingleLine().Grow(1).Basis(0).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
		}
		d.pluginState(ctx, icon, state, color)
	})
	if account != "" {
		t.TooltipWithOptions(ctx.Key("tip-"+plugin.Account.ID), row, label, u.TooltipOptions{})
	}
}

// chatPluginLabel names an account of a plugin. account is empty if the plugin
// has no other one.
func (d *desktop) chatPluginLabel(plugin c.ChatPlugin) (label, account string) {
	if plugin.Number == 0 {
		return plugin.Name, ""
	}
	if account = plugin.Account.Name; account == "" {
		account = d.tr.SettingsPluginsAccountsUnnamed(strconv.Itoa(plugin.Number))
	}
	return plugin.Name + " (" + account + ")", account
}

// pluginGlyph is a plugin's mark and its color, or a general one. text is the
// color of a mark that has none of its own.
func (d *desktop) pluginGlyph(plugin string, text n.Color) (*n.SVG, n.Color) {
	if mark, brand := assets.ServiceIcon(plugin, text); mark != nil {
		return mark, brand
	}
	return icons.Get("PuzzleIcon", false), d.theme.Tokens.Color("icon")
}

// pluginAccountState tells how an account of a plugin is doing: an icon, a word
// and the color of both.
func (d *desktop) pluginAccountState(state string) (icon, label, color string) {
	tr := d.tr
	switch state {
	case c.ServicePluginConnected:
		return "Tick02Icon", tr.SettingsPluginsAccountsConnected(), "success"
	case c.ServicePluginLimited:
		return "Alert02Icon", tr.SettingsPluginsPermissionMissing(), "warning-foreground"
	case c.ServicePluginNoRepositories:
		return "Alert02Icon", tr.SettingsPluginsRepositoriesNone(), "warning-foreground"
	case c.ServicePluginSignInRequired:
		return "Alert02Icon", tr.SettingsPluginsAccountsExpired(), "warning-foreground"
	case c.ServicePluginSigningIn:
		return "", tr.SettingsPluginsAccountsSigningIn(), "muted-foreground"
	}
	return "", tr.SettingsPluginsAccountsDisconnected(), "muted-foreground"
}
