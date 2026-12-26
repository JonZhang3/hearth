package main

import (
	"cmp"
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
const pluginSkillsShown = 4

// Every part of a plugin's page is a block in the same color, with this padding.
// Its labels, such as "Address", share one column.
const pluginBlockPadding, pluginLabelWidth = 18, 140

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

// pluginBlock is one part of a plugin's page. Its title stands above it, with
// a count unless that is zero.
func (d *desktop) pluginBlock(ctx *n.Context, key, title string, count int, content func()) {
	t := d.theme
	n.Column(ctx.Key(key)).FillWidth().Gap(12).Children(func() {
		n.Row(ctx).Gap(8).AlignItems(n.Baseline).Children(func() {
			n.Text(ctx, title).FontWeight(600).Role(n.RoleHeading).Level(2)
			if count > 0 {
				n.Text(ctx, strconv.Itoa(count)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		n.Column(ctx).FillWidth().Gap(14).Padding(pluginBlockPadding).Radius(u.RadiusXL).Background(t.Tokens.Color("sunken")).Children(content)
	})
}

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
		d.pluginBlock(ctx, "about", tr.SettingsPluginsAbout(), 0, func() {
			n.Text(ctx, copy.about).FillWidth().Wrap().FixedLineHeight(t.UIFontSize * 1.7)
			d.pluginExamples(ctx, plugin, copy.examples)
		})
		d.pluginBlock(ctx, "server", tr.SettingsPluginsServer(), 0, func() { d.pluginServer(ctx, plugin) })
		if len(plugin.Tools) > 0 {
			d.pluginBlock(ctx, "tools", tr.SettingsPluginsToolsTitle(), 0, func() { d.pluginTools(ctx, plugin) })
		}
		if own := pluginOwnServers(plugin); len(own) > 0 {
			d.pluginBlock(ctx, "own", tr.SettingsPluginsOwnTitle(), 0, func() {
				// Nothing can be chosen when every agent always uses its own.
				if !plugin.Added() && slices.ContainsFunc(plugin.Own, func(entry c.ServiceDuplicate) bool { return !entry.Fixed }) {
					n.Text(ctx, tr.SettingsPluginsOwnDefault()).FillWidth().Wrap().TextColor(t.Tokens.Color("muted-foreground"))
				}
				d.pluginOwn(ctx, plugin, own)
			})
		}
		skills := 0
		if len(plugin.Skills) > pluginSkillsShown {
			skills = len(plugin.Skills)
		}
		d.pluginBlock(ctx, "skills", tr.SettingsSectionsSkills(), skills, func() { d.pluginSkills(ctx, plugin, copy.skills) })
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

// pluginServer tells which account and server the plugin's tools come from.
func (d *desktop) pluginServer(ctx *n.Context, plugin c.ServicePlugin) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	row := func(label string, content func()) {
		n.Row(ctx.Key(label)).FillWidth().MinWidth(0).MinHeight(20).Gap(16).AlignItems(n.Center).Children(func() {
			n.Text(ctx, label).Width(pluginLabelWidth).Shrink(0).SingleLine().TextColor(muted)
			content()
		})
	}
	if plugin.Account != "" {
		row(tr.SettingsPluginsAccount(), func() {
			text := n.Text(ctx, plugin.Account).MinWidth(0).SingleLine()
			t.TooltipIfTruncated(ctx, text, text, plugin.Account)
		})
	}
	row(tr.SettingsPluginsAuthorization(), func() {
		status := tr.SettingsPluginsAuthorizationNeeded()
		if plugin.State == c.ServicePluginConnected {
			status = tr.SettingsPluginsAuthorizationSignedIn()
		}
		n.Text(ctx, status).MinWidth(0).SingleLine()
	})
	row(tr.SettingsPluginsAddress(), func() {
		n.Row(ctx).Grow(1).Basis(0).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
			n.Text(ctx, plugin.Endpoint).MinWidth(0).SingleLine().Selectable()
			d.pluginCopyAddress(ctx, plugin.Endpoint)
		})
	})
	if !plugin.ReadOnlyOption || !plugin.Added() {
		return
	}
	row(tr.SettingsPluginsReadOnly(), func() {
		n.Text(ctx, tr.SettingsPluginsReadOnlyDescription(plugin.Name)).Grow(1).Basis(0).MinWidth(0).Wrap().TextColor(muted)
		readOnly := plugin.Access == c.ServiceAccessRead
		if !t.Switch(ctx, &readOnly, u.SwitchOptions{Label: tr.SettingsPluginsReadOnly(), Disabled: s.pending[plugin.ID]}).Changed() {
			return
		}
		if readOnly {
			d.setPluginAccess(plugin.ID, c.ServiceAccessRead)
		} else {
			s.dialog.show("write", plugin)
		}
	})
}

// setPluginAccess limits the plugin to reading, or no longer. The switch shows
// it while Runtime asks the service what it offers then.
func (d *desktop) setPluginAccess(id, access string) {
	s := &d.settings.plugins
	if i := s.index(id); i >= 0 {
		s.entries[i].Access = access
	}
	d.changePlugin("setAccess", c.ServicePluginRequest{ID: id, Access: access}, nil)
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
					n.Column(ctx).FillWidth().Gap(pluginRowGap).Padding(pluginRowGap, 12, 4, 24).Children(func() {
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
	t := d.theme
	usable := plugin.State == c.ServicePluginConnected && d.canStartChat()
	n.Row(ctx).FillWidth().Gap(8).Wrap().Children(func() {
		for _, example := range examples {
			fill := t.Tokens.Color("raised")
			body := func() { n.Text(ctx, example).MinWidth(0).SingleLine() }
			if !usable {
				n.Row(ctx.Key(example)).MaxWidthPercent(100).Padding(6, 14).Radius(16).Background(fill).Children(body)
				continue
			}
			badge := t.ButtonBase(ctx.Key(example), false).Row().MaxWidthPercent(100).Padding(6, 14).Radius(16).Label(example)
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
}

// usePlugin leaves Settings for a new Chat with text for the user to send.
func (d *desktop) usePlugin(ctx *n.Context, text string) {
	d.closeSettings(ctx)
	// The Composer takes the focus, not what had it before Settings opened.
	d.settings.returnFocus = false
	d.createChatWith(text)
}

func (d *desktop) pluginSkills(ctx *n.Context, plugin c.ServicePlugin, lines map[string]string) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	skills := plugin.Skills
	if !s.allSkills && len(skills) > pluginSkillsShown {
		skills = skills[:pluginSkillsShown]
	}
	muted := t.Tokens.Color("muted-foreground")
	d.pluginRows(ctx, len(skills), func(i int) {
		skill := skills[i]
		line := lines[skill.Name]
		if line == "" {
			line = skill.Description
		}
		n.Row(ctx.Key(skill.Name)).FillWidth().MinWidth(0).Gap(24).AlignItems(n.Center).Children(func() {
			n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
				n.Row(ctx).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(ctx, skill.Name).MinWidth(0).SingleLine()
					if len(skill.Shadowed) > 0 {
						note := n.Text(ctx, tr.SettingsPluginsShadowed()).Shrink(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
						t.Tooltip(ctx, note, tr.SettingsPluginsShadowedDescription(formatChatToolSummary(tr.Locale, skill.Shadowed)))
					}
				})
				text := n.Text(ctx, line).FillWidth().Wrap().MaxLines(2).Ellipsis("…").TextColor(muted)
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
		confirm = func() { d.setPluginAccess(plugin.ID, c.ServiceAccessWrite) }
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
