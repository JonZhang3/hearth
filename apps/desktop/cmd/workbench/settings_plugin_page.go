package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
)

// pluginSkillsShown is how many Skills a plugin's page lists at first.
const pluginSkillsShown = 4

// pluginPage shows one plugin and everything the user can do with it.
func (d *desktop) pluginPage(ctx *n.Context, plugin c.ServicePlugin, width float32) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	copy := d.pluginCopy(plugin.ID)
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
			d.pluginProblem(ctx, plugin)
		})
		n.Column(ctx).FillWidth().Gap(20).Children(func() {
			t.Separator(ctx, false, true)
			d.pluginAccount(ctx, plugin, width)
			t.Separator(ctx, false, true)
		})
		heading := func(text string) {
			n.Text(ctx, text).FontWeight(600).Role(n.RoleHeading).Level(2)
		}
		if own := pluginOwnServers(plugin); len(own) > 0 {
			n.Column(ctx.Key("own")).FillWidth().Gap(12).Children(func() {
				n.Column(ctx).FillWidth().Gap(4).Children(func() {
					heading(tr.SettingsPluginsOwnTitle())
					// Nothing can be chosen when every agent always uses its own.
					if slices.ContainsFunc(plugin.Own, func(entry c.ServiceDuplicate) bool { return !entry.Fixed }) {
						text := tr.SettingsPluginsOwnDefault()
						if plugin.Added() {
							text = tr.SettingsPluginsOwnDescription(plugin.Name)
						}
						n.Text(ctx, text).FillWidth().Wrap().TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
				d.pluginOwn(ctx, plugin, own, width)
			})
		}
		n.Column(ctx.Key("about")).FillWidth().Gap(8).Children(func() {
			heading(tr.SettingsPluginsAbout())
			n.Text(ctx, copy.about).FillWidth().Wrap().FixedLineHeight(t.UIFontSize * 1.7)
		})
		n.Column(ctx.Key("examples")).FillWidth().Gap(10).Children(func() {
			heading(tr.SettingsPluginsExamples())
			d.pluginExamples(ctx, plugin, copy.examples)
		})
		n.Column(ctx.Key("skills")).FillWidth().Gap(12).Children(func() {
			n.Row(ctx).Gap(8).AlignItems(n.Baseline).Children(func() {
				heading(tr.SettingsSectionsSkills())
				if len(plugin.Skills) > pluginSkillsShown {
					n.Text(ctx, strconv.Itoa(len(plugin.Skills))).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
			d.pluginSkills(ctx, plugin, copy.skills, width)
		})
		n.Row(ctx.Key("source")).FillWidth().Gap(12).Wrap().AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
			if plugin.Version != nil {
				if date, ok := pluginDate(*plugin.Version); ok {
					n.Text(ctx, tr.SettingsPluginsVersion(intl.FormatDate(tr.Locale, date, intl.DateOptions{Skeleton: "yMd"}))).SingleLine()
					n.Text(ctx, "·").AccessHidden(true)
				}
			}
			n.Text(ctx, plugin.License).SingleLine()
			n.Text(ctx, "·").AccessHidden(true)
			d.pluginLink(ctx, tr.SettingsPluginsRepository(), "https://github.com/"+plugin.Repository)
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
		d.pluginIcon(ctx, plugin.ID, 56)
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
					status = tr.SettingsPluginsSigningIn()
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
					d.pluginLink(ctx, tr.SettingsPluginsViewChanges(), "https://github.com/"+plugin.Repository+"/compare/"+plugin.Version.Commit+"..."+plugin.Update.Commit)
				}
			})
		})
		n.Row(ctx.Key("actions")).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() { d.pluginActions(ctx, plugin) })
	})
}

// pluginActions are the buttons for the plugin's state. The main one is last.
func (d *desktop) pluginActions(ctx *n.Context, plugin c.ServicePlugin) {
	s, tr := &d.settings.plugins, d.tr
	busy := s.pending[plugin.ID]
	change := func(method string) { d.changePlugin(method, c.ServicePluginRequest{ID: plugin.ID}, nil) }
	if plugin.State == c.ServicePluginDownloading || plugin.State == c.ServicePluginSigningIn {
		if d.pluginButton(ctx, tr.CommonCancel(), "Cancel01Icon", u.ButtonOutline, busy) {
			change("cancel")
		}
		return
	}
	if !plugin.Added() {
		label, icon := tr.SettingsPluginsConnect(), "Link01Icon"
		if plugin.Failure != "" {
			label, icon = tr.SettingsPluginsRetry(), "RefreshIcon"
		}
		if d.pluginButton(ctx, label, icon, u.ButtonDefault, busy) {
			change("connect")
		}
		return
	}
	connected := plugin.State == c.ServicePluginConnected
	d.pluginStatus(ctx, plugin)
	d.pluginMenu(ctx, plugin, connected, busy)
	if plugin.Update != nil && !plugin.Damaged && d.pluginButton(ctx, tr.SettingsPluginsUpdate(), "Download01Icon", u.ButtonOutline, busy) {
		d.updatePlugin(plugin, "")
	}
	if !connected {
		if d.pluginButton(ctx, tr.SettingsPluginsReconnect(), "Link01Icon", u.ButtonDefault, busy) {
			change("connect")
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

func (d *desktop) pluginMenu(ctx *n.Context, plugin c.ServicePlugin, connected, busy bool) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	label := tr.CommonMoreActions()
	trigger := t.Button(ctx.Key("more"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Popup: n.PopupMenu, Expanded: s.menu.Open, Disabled: busy, Children: func() {
		n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
	}})
	t.Tooltip(ctx, trigger, label)
	var actions []u.ContextMenuAction
	if plugin.Previous != nil {
		actions = append(actions, u.ContextMenuAction{ID: "restore", Label: tr.SettingsPluginsRestore(), Icon: "Undo02Icon"})
	}
	if connected {
		actions = append(actions, u.ContextMenuAction{ID: "connect", Label: tr.SettingsPluginsReconnect(), Icon: "RefreshIcon"},
			u.ContextMenuAction{ID: "disconnect", Label: tr.SettingsPluginsDisconnect(), Icon: "LinkOffIcon"})
	}
	if len(actions) > 0 {
		actions = append(actions, u.ContextMenuAction{})
	}
	actions = append(actions, u.ContextMenuAction{ID: "remove", Label: tr.SettingsPluginsRemove(), Icon: "Delete02Icon", Destructive: true})
	s.menu.AlignEnd = true
	switch action := t.ContextMenu(ctx, &s.menu, trigger, actions); action {
	case "remove":
		s.dialog.show("remove", plugin)
	case "restore", "connect", "disconnect":
		d.changePlugin(action, c.ServicePluginRequest{ID: plugin.ID}, nil)
	}
}

// pluginProblem explains what keeps the plugin from working.
func (d *desktop) pluginProblem(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	switch plugin.Failure {
	case "":
	case c.ServicePluginSignInFailed:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresSignIn()})
	case c.ServicePluginStorageFailed:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: tr.SettingsPluginsFailuresStorage()})
	default:
		t.Notice(ctx.Key("failure"), u.NoticeOptions{Text: d.skillUpdateReason(plugin.Failure)})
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

// pluginAccount is the row of facts about the connection.
func (d *desktop) pluginAccount(ctx *n.Context, plugin c.ServicePlugin, width float32) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	column := width/3 - 16
	if width < 480 {
		column = width
	}
	fact := func(label string, value func()) {
		n.Column(ctx.Key(label)).Width(column).MinWidth(0).Gap(4).Children(func() {
			n.Text(ctx, label).SingleLine().FontSize(t.CaptionFontSize()).TextColor(muted)
			n.Row(ctx).FillWidth().MinWidth(0).MinHeight(24).AlignItems(n.Center).Children(value)
		})
	}
	n.Row(ctx.Key("facts")).FillWidth().GapX(24).GapY(16).Wrap().AlignItems(n.Start).Children(func() {
		fact(tr.SettingsPluginsAccount(), func() {
			account, color := plugin.Account, t.Tokens.Color("foreground")
			switch {
			case plugin.State != c.ServicePluginConnected && plugin.State != c.ServicePluginSignInRequired:
				account, color = tr.SettingsPluginsDisconnected(), muted
			case account == "" && plugin.State == c.ServicePluginConnected:
				account = tr.SettingsPluginsConnected()
			case account == "":
				account = "—"
			}
			text := n.Text(ctx, account).MinWidth(0).SingleLine().TextColor(color)
			t.TooltipIfTruncated(ctx, text, text, account)
		})
		fact(tr.SettingsPluginsAuthorization(), func() {
			status := tr.SettingsPluginsAuthorizationNeeded()
			if plugin.State == c.ServicePluginConnected {
				status = tr.SettingsPluginsAuthorizationSignedIn()
			}
			n.Text(ctx, status).MinWidth(0).SingleLine()
		})
		fact(tr.SettingsPluginsAccess(), func() { d.pluginAccess(ctx, plugin) })
	})
}

func (d *desktop) pluginAccess(ctx *n.Context, plugin c.ServicePlugin) {
	t, tr := d.theme, d.tr
	if !plugin.ReadOnlyOption {
		n.Text(ctx, tr.SettingsPluginsAccessAtSignIn()).MinWidth(0).SingleLine()
		return
	}
	if !plugin.Added() {
		n.Text(ctx, tr.SettingsPluginsAccessRead()).SingleLine()
		return
	}
	access := plugin.Access
	control := t.SelectChoiceWithOptions(ctx.Key("access"), &access, []u.SelectOption{
		{Value: c.ServiceAccessRead, Label: tr.SettingsPluginsAccessRead()},
		{Value: c.ServiceAccessWrite, Label: tr.SettingsPluginsAccessWrite()},
	}, u.SelectChoiceOptions{Label: tr.SettingsPluginsAccess(), Controlled: true, Inline: true, Small: true, Ghost: true, Disabled: d.settings.plugins.pending[plugin.ID], OnValueChange: func(next []string) {
		if len(next) == 0 || next[0] == plugin.Access {
			return
		}
		if next[0] == c.ServiceAccessWrite {
			d.settings.plugins.dialog.show("write", plugin)
			return
		}
		d.changePlugin("setAccess", c.ServicePluginRequest{ID: plugin.ID, Access: next[0]}, nil)
	}})
	// Its text lines up with the label, and the row keeps its height.
	control.Margin(-2, 0, -2, -12)
}

// pluginOwn lists the agents that have the service without the plugin. Once it
// is added, the user chooses for each which of the two it uses.
func (d *desktop) pluginOwn(ctx *n.Context, plugin c.ServicePlugin, own [][]c.ServiceDuplicate, width float32) {
	t, tr := d.theme, d.tr
	// here and elsewhere describe the plugin's connection and an agent's own.
	readOnly := plugin.ReadOnlyOption && plugin.Access == c.ServiceAccessRead
	here, elsewhere := plugin.Account, tr.SettingsPluginsOwnUseOwnDescription()
	if plugin.ReadOnlyOption {
		access := tr.SettingsPluginsAccessWrite()
		if readOnly {
			access, elsewhere = tr.SettingsPluginsAccessRead(), tr.SettingsPluginsOwnUnrestricted()
		}
		here = access
		if plugin.Account != "" {
			here = tr.SettingsPluginsOwnUsePluginDescription(plugin.Account, access)
		}
	}
	n.Row(ctx).FillWidth().Wrap().GapX(40).GapY(12).Children(func() {
		for _, entries := range own {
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
			n.Row(ctx.Key(agent.ProviderInstanceID)).Width(d.pluginColumn(width, 40)).MinWidth(0).Gap(12).AlignItems(n.Center).Children(func() {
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
		}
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
	t := d.theme
	_, brand := assets.ServiceIcon(plugin.ID)
	usable := plugin.State == c.ServicePluginConnected && d.canStartChat()
	n.Row(ctx).FillWidth().Gap(8).Wrap().Children(func() {
		for _, example := range examples {
			fill := brand.Alpha(.1)
			body := func() { n.Text(ctx, example).MinWidth(0).SingleLine() }
			if !usable {
				n.Row(ctx.Key(example)).MaxWidthPercent(100).Padding(6, 14).Radius(16).Background(fill).Children(body)
				continue
			}
			badge := t.ButtonBase(ctx.Key(example), false).Row().MaxWidthPercent(100).Padding(6, 14).Radius(16).Label(example)
			if badge.Hovered() {
				fill = brand.Alpha(.18)
			}
			badge.Background(fill).Children(body)
			if badge.Clicked() {
				d.usePlugin(ctx, example)
			}
		}
	})
}

// usePlugin leaves Settings for a new Chat with text for the user to send.
func (d *desktop) usePlugin(ctx *n.Context, text string) {
	d.closeSettings(ctx)
	// The Composer takes the focus, not what had it before Settings opened.
	d.settings.returnFocus = false
	d.createChatWith(text)
}

func (d *desktop) pluginSkills(ctx *n.Context, plugin c.ServicePlugin, lines map[string]string, width float32) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	skills := plugin.Skills
	if !s.allSkills && len(skills) > pluginSkillsShown {
		skills = skills[:pluginSkillsShown]
	}
	muted := t.Tokens.Color("muted-foreground")
	n.Row(ctx).FillWidth().Wrap().GapX(40).GapY(16).Children(func() {
		for _, skill := range skills {
			line := lines[skill.Name]
			if line == "" {
				line = skill.Description
			}
			n.Row(ctx.Key(skill.Name)).Width(d.pluginColumn(width, 40)).MinWidth(0).Gap(16).AlignItems(n.Center).Children(func() {
				n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Row(ctx).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
						n.Text(ctx, skill.Name).MinWidth(0).SingleLine()
						if len(skill.Shadowed) > 0 {
							note := n.Text(ctx, tr.SettingsPluginsShadowed()).Shrink(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
							t.Tooltip(ctx, note, tr.SettingsPluginsShadowedDescription(formatChatToolSummary(tr.Locale, skill.Shadowed)))
						}
					})
					text := n.Text(ctx, line).FillWidth().SingleLine().TextColor(muted)
					t.TooltipIfTruncated(ctx, text, text, line)
				})
				if !plugin.Added() {
					return
				}
				enabled := skill.Enabled
				if t.Switch(ctx, &enabled, u.SwitchOptions{Label: skill.Name, Disabled: s.pending[plugin.ID]}).Changed() {
					// Show the change while Runtime saves it.
					if i := s.index(plugin.ID); i >= 0 {
						for j := range s.entries[i].Skills {
							if s.entries[i].Skills[j].Name == skill.Name {
								s.entries[i].Skills[j].Enabled = enabled
							}
						}
					}
					d.changePlugin("setSkillEnabled", c.ServicePluginRequest{ID: plugin.ID, Skill: skill.Name, Enabled: enabled}, nil)
				}
			})
		}
	})
	if len(skills) < len(plugin.Skills) {
		if t.Button(ctx.Key("all-skills"), u.ButtonOptions{Label: tr.SettingsPluginsShowAll(), Variant: u.ButtonGhost, Size: "sm", MutedForeground: true}).AlignSelf(n.Start).Margin(0, 0, 0, -10).Clicked() {
			s.allSkills = true
		}
	}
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
	kind  string // "update", "write" or "remove"
	// plugin stays as it was asked about while the dialog closes.
	plugin c.ServicePlugin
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
		title, action, texts = tr.SettingsPluginsWriteTitle(plugin.Name), tr.SettingsPluginsWriteConfirm(), []string{tr.SettingsPluginsWriteDescription()}
		confirm = func() {
			d.changePlugin("setAccess", c.ServicePluginRequest{ID: plugin.ID, Access: c.ServiceAccessWrite}, nil)
		}
	case "remove":
		title, action, variant = tr.SettingsPluginsRemoveTitle(plugin.Name), tr.SettingsPluginsRemove(), u.ButtonDestructive
		texts = []string{tr.SettingsPluginsRemoveDescription(), tr.SettingsPluginsRemoveRevoke(plugin.Name)}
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
