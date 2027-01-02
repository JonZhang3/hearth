package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type mcpSettingsView struct {
	providers                               []c.ProviderSettingsEntry
	inventory                               map[string]c.McpInventory
	failures                                map[string]error
	query, filter                           string
	loading, dirty, subscribed, initialized bool
	toggling                                map[string]bool
	inventoryRevision                       uint64
	err                                     error
	editor                                  mcpSettingsEditor
	authStates                              map[string]string
	authPending                             map[string]bool
	oauthPrompt                             mcpOAuthPrompt
	keyStorage                              string
}

type mcpRowMember struct {
	provider      c.ProviderSettingsConfig
	inventory     c.McpInventory
	server        c.McpServer
	accountStatus string
}

type mcpProviderResult struct {
	id        string
	inventory c.McpInventory
	err       error
}

// subscribeMcp follows the state of the servers, from the first page that shows any.
func (d *desktop) subscribeMcp() {
	s := &d.settings.mcp
	if s.subscribed || d.client == nil {
		return
	}
	s.subscribed = true
	s.authStates = map[string]string{}
	s.authPending = map[string]bool{}
	d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
		switch event.Event.Type {
		case "provider.mcp.changed", "provider.changed":
			mygo.RunOnMain(func() {
				if state := event.Event.McpChanged; state != nil {
					if state.ThreadID != "" || state.ProviderInstanceID != "" || state.State == c.HearthmateMcpReady {
						return
					}
					if state.State == "removed" {
						delete(s.authStates, state.ManagedID)
						if s.oauthPrompt.id == state.ManagedID {
							s.oauthPrompt = mcpOAuthPrompt{}
						}
					} else {
						s.authStates[state.ManagedID] = state.State
					}
					d.window.Invalidate()
					return
				}
				s.dirty = true
				if d.settings.open && d.settings.section == "mcp" {
					d.loadSettingsMcp(false)
				}
				d.loadHearthmateMcp()
			})
		}
	})
}

func (d *desktop) loadSettingsMcp(force bool) {
	s := &d.settings.mcp
	if len(s.toggling) != 0 {
		s.dirty = s.dirty || force
		return
	}
	if d.client == nil || s.loading || (s.initialized && !force && !s.dirty) {
		return
	}
	d.subscribeMcp()
	s.loading, s.dirty, s.err = true, false, nil
	revision := s.inventoryRevision
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var entries []c.ProviderSettingsEntry
		err := d.client.Request(ctx, "provider.list", map[string]any{}, &entries)
		providers := []c.ProviderSettingsEntry{}
		if err == nil {
			for _, provider := range entries {
				if provider.Config.Enabled && provider.TerminalLaunchable {
					providers = append(providers, provider)
				}
			}
		}
		keyStorage := ""
		if d.mcpVault != nil {
			keyStorage, _ = d.mcpVault("status", "")
		}
		results := make(chan mcpProviderResult, len(providers))
		for _, provider := range providers {
			go func(id string) {
				var inventory c.McpInventory
				err := d.client.Request(ctx, "provider.mcp.list", map[string]string{"providerInstanceId": id}, &inventory)
				results <- mcpProviderResult{id, inventory, err}
			}(provider.Config.InstanceID)
		}
		inventory, failures := map[string]c.McpInventory{}, map[string]error{}
		for range providers {
			result := <-results
			if result.err != nil {
				failures[result.id] = result.err
			} else {
				inventory[result.id] = result.inventory
			}
		}
		mygo.RunOnMain(func() {
			s.loading, s.initialized, s.err, s.keyStorage = false, true, err, keyStorage
			if err == nil && revision == s.inventoryRevision && len(s.toggling) == 0 {
				for id := range failures {
					if cached, ok := s.inventory[id]; ok {
						cached.AccountConnectors = nil
						inventory[id] = cached
					}
				}
				s.providers, s.inventory, s.failures = providers, inventory, failures
			} else if err == nil {
				s.dirty = true
			}
			if s.dirty && d.settings.open && d.settings.section == "mcp" {
				d.loadSettingsMcp(false)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) settingsMcpPage(ctx *n.Context) {
	s, t, tr := &d.settings.mcp, d.theme, d.tr
	d.loadSettingsMcp(false)
	if s.filter != "all" && !slices.ContainsFunc(s.providers, func(p c.ProviderSettingsEntry) bool { return p.Config.InstanceID == s.filter }) {
		s.filter = "all"
	}
	var order []string
	groups := map[string][]mcpRowMember{}
	for _, provider := range s.providers {
		id := provider.Config.InstanceID
		if s.filter != "all" && s.filter != id {
			continue
		}
		inventory := s.inventory[id]
		for _, server := range inventory.Servers {
			key := id + "\x00" + server.Name
			if server.GroupID != "" {
				key = server.GroupID
			}
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], mcpRowMember{provider: provider.Config, inventory: inventory, server: server})
		}
		for _, connector := range inventory.AccountConnectors {
			key := id + "\x00account\x00" + connector.Name
			order = append(order, key)
			groups[key] = []mcpRowMember{{provider: provider.Config, server: c.McpServer{Name: connector.Name}, accountStatus: connector.Status}}
		}
	}
	count := len(order)
	query := strings.ToLower(strings.TrimSpace(s.query))
	order = slices.DeleteFunc(order, func(key string) bool {
		return !slices.ContainsFunc(groups[key], func(m mcpRowMember) bool {
			terms := []string{m.server.Name, m.server.Endpoint, m.server.Transport, m.provider.DisplayName}
			if m.accountStatus != "" {
				terms = append(terms, tr.SettingsMcpClaudeAccountSource(), "claude.ai")
			}
			return strings.Contains(strings.ToLower(strings.Join(terms, " ")), query)
		})
	})
	busy := s.loading
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Column(ctx).FillWidth().Gap(8).Children(func() {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Baseline).Children(func() {
				title := n.Text(ctx, "MCP").FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2.4).FontWeight(600).LetterSpacing(-.05 * t.UIFontSize).Role(n.RoleHeading).Level(1)
				if d.settings.reveal == "mcp-overview" {
					title.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollStart})
					d.settings.reveal = ""
				}
				if s.initialized {
					n.Text(ctx, tr.SettingsMcpCount(count)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		})
		n.Row(ctx).FillWidth().Gap(12).Wrap().AlignItems(n.Center).Justify(n.End).Children(func() {
			label := tr.SettingsSkillsFilterPlaceholder()
			t.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
				g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(12)
				g.Input(&s.query, u.FieldOptions{Label: label, Placeholder: label})
			}).Grow(1).Width(180).MinWidth(115)
			n.Row(ctx).Gap(8).Shrink(0).AlignItems(n.Center).Children(func() {
				if d.providerRefreshButton(ctx, tr.SettingsMcpRefresh(), "icon", s.loading, busy || len(s.providers) == 0) {
					d.loadSettingsMcp(true)
				}
				t.SelectChoiceWithOptions(ctx, &s.filter, d.mcpProviderOptions(true), u.SelectChoiceOptions{
					Label: tr.SettingsMcpProvider(), Inline: true, AlignEnd: true, PanelWidth: 256,
					RenderValue: func(ctx *n.Context, label string) {
						for _, provider := range s.providers {
							if provider.Config.InstanceID == s.filter {
								d.mcpProviderLabel(ctx, label, provider.Config.Kind)
								return
							}
						}
						d.mcpProviderLabel(ctx, label, "")
					},
				}).MaxWidth(192)
				addLabel := tr.SettingsMcpAdd()
				if t.Button(ctx, u.ButtonOptions{Label: addLabel, Disabled: len(s.providers) == 0, Children: func() {
					n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
					n.Text(ctx, addLabel).SingleLine()
				}}).Clicked() {
					d.openMcpAdd(ctx)
				}
			})
		})
		if s.err != nil {
			d.mcpLoadError(ctx, "", d.mcpErrorLabel(s.err), busy)
		}
		if s.keyStorage == "local" {
			n.Text(ctx.Key("key-storage"), tr.SettingsMcpLocalKeyStorage()).FillWidth().Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
		}
		for _, provider := range s.providers {
			if message := s.inventory[provider.Config.InstanceID].ConfigError; message != "" {
				d.mcpLoadError(ctx.Key("hearth-config"), "", message, busy)
				break
			}
		}
		for _, provider := range s.providers {
			id := provider.Config.InstanceID
			if s.filter != "all" && s.filter != id {
				continue
			}
			if err := s.failures[id]; err != nil {
				d.mcpLoadError(ctx.Key(id), provider.Config.DisplayName, d.mcpErrorLabel(err), busy)
			} else if code := s.inventory[id].NativeError; code != "" {
				d.mcpLoadError(ctx.Key(id), provider.Config.DisplayName, d.mcpCodeLabel(code), busy)
			}
			if s.failures[id] == nil && s.inventory[id].AccountConnectorsUnavailable {
				d.mcpLoadError(ctx.Key(id+"-connectors"), "", tr.SettingsMcpClaudeAccountUnavailable(), busy)
			}
		}
		switch {
		case len(order) > 0:
			panel := n.Column(ctx).FillWidth().PaddingX(20).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("panel"))
			panel.Children(func() {
				for index, key := range order {
					if index > 0 {
						n.Box(ctx.Key(key + "-edge")).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
					}
					d.mcpSettingsRow(ctx.Key(key), groups[key])
				}
			})
		case s.loading:
			n.Column(ctx).Gap(12).FillWidth().Role(n.RoleStatus).Label(tr.SettingsMcpLoading()).Children(func() {
				for range 2 {
					n.Box(ctx).FillWidth().Height(32).Radius(u.RadiusMD).Background(t.Tokens.Color("well"))
				}
			})
		default:
			label := tr.SettingsMcpEmpty()
			if len(s.providers) == 0 {
				label = tr.SettingsMcpNoProviders()
			} else if query != "" {
				label = tr.SettingsMcpNoResults()
			}
			n.Text(ctx, label).Role(n.RoleStatus).FillWidth().PaddingY(24).TextColor(t.Tokens.Color("muted-foreground"))
		}
	})
	d.mcpEditorDialog(ctx)
	d.mcpOAuthDialog(ctx)
}

func (d *desktop) mcpProviderOptions(all bool) []u.SelectOption {
	var options []u.SelectOption
	option := func(id, name, kind string) u.SelectOption {
		return u.SelectOption{Value: id, Label: name, Render: func(ctx *n.Context, _ n.Element) { d.mcpProviderLabel(ctx, name, kind) }}
	}
	if all {
		options = append(options, option("all", d.tr.SettingsSkillsFiltersAllAgents(), ""))
	}
	for _, p := range d.settings.mcp.providers {
		options = append(options, option(p.Config.InstanceID, p.Config.DisplayName, p.Config.Kind))
	}
	return options
}

func (d *desktop) mcpProviderLabel(ctx *n.Context, label, kind string) {
	if kind == "" {
		n.Icon(ctx, icons.Get("BotIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
	} else {
		assets.ProviderLogo(ctx, kind, d.theme.Tokens.Dark).Size(14, 14).Shrink(0).AccessHidden(true)
	}
	n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine()
}

func (d *desktop) mcpSettingsRow(ctx *n.Context, members []mcpRowMember) {
	t, tr := d.theme, d.tr
	first := members[0]
	n.Row(ctx).FillWidth().MinHeight(56).PaddingY(12).Gap(16).AlignItems(n.Center).Children(func() {
		n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Children(func() {
			n.Text(ctx, first.server.Name).FillWidth().SingleLine()
			n.Row(ctx).FillWidth().Gap(12).Wrap().AlignItems(n.Center).Children(func() {
				for _, member := range members {
					row := ctx.Key(member.provider.InstanceID)
					n.Row(row).Gap(8).AlignItems(n.Center).Children(func() {
						if member.accountStatus != "" {
							badge := d.settingsProviderBadge(row, member.provider.Kind, tr.SettingsMcpClaudeAccountSource(), "")
							t.Tooltip(row, badge, tr.SettingsMcpClaudeAccountManage())
							return
						}
						d.settingsProviderBadge(row, member.provider.Kind, member.provider.DisplayName, "")
						if len(members) > 1 {
							d.mcpToggle(row, member)
						}
					})
				}
			})
			if first.server.Name == c.HearthBrowserMCPServer {
				n.Text(ctx, tr.SettingsMcpErrorsMCPNAMERESERVED()).FillWidth().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground"))
			}
			if slices.ContainsFunc(members, func(m mcpRowMember) bool { return m.server.Pending }) {
				n.Text(ctx, tr.SettingsMcpSyncPending()).TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if first.accountStatus != "" {
			d.mcpAccountConnectorStatus(ctx, first.accountStatus)
			return
		}
		n.Row(ctx).Gap(12).Shrink(0).AlignItems(n.Center).Children(func() {
			if first.server.ManagedID != "" {
				d.mcpAuthorization(ctx, first.server.ManagedID, first.server.Name, first.server.AuthState, false)
			}
			edit := t.Button(ctx, u.ButtonOptions{
				Label: tr.SettingsMcpEditLabel(first.server.Name), Variant: u.ButtonGhost,
				Size: "icon", Disabled: d.settings.mcp.toggling[first.provider.InstanceID], MutedForeground: true,
				Children: func() {
					n.Icon(ctx, icons.Get("Settings02Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
				},
			})
			if edit.Clicked() {
				d.openMcpEdit(ctx, first)
			}
			if len(members) == 1 {
				d.mcpToggle(ctx, first)
			}
		})
	})
}

func (d *desktop) mcpAccountConnectorStatus(ctx *n.Context, status string) {
	t, tr := d.theme, d.tr
	label := tr.ChatComposerMcpStatusUnknown()
	color := t.Tokens.Color("muted-foreground")
	switch status {
	case "connected":
		label, color = tr.ChatComposerMcpStatusConnected(), t.Tokens.Color("success")
	case "connecting":
		label = tr.ChatComposerMcpStatusConnecting()
	case "disconnected":
		label = tr.ChatComposerMcpStatusDisconnected()
	case "needs-auth":
		label = tr.SettingsMcpAuthStatesRequired()
	case "disabled":
		label = tr.SettingsMcpDisabled()
	case "error":
		label, color = tr.ChatComposerMcpStatusError(), t.Tokens.Color("destructive")
	}
	n.Text(ctx, label).Shrink(0).FontSize(t.CaptionFontSize()).FontWeight(400).TextColor(color)
}

func (d *desktop) mcpToggle(ctx *n.Context, member mcpRowMember) {
	s := &d.settings.mcp
	id, name := member.provider.InstanceID, member.server.Name
	enabled := member.server.Enabled
	tip := d.tr.SettingsMcpNextSession()
	if member.server.ManagedID != "" {
		tip = d.tr.SettingsMcpNextTurn()
	}
	canToggle := member.inventory.CanToggle || member.server.ManagedID != ""
	if !canToggle {
		tip = d.tr.SettingsMcpClaudeToggleUnavailable()
	}
	control := d.theme.Switch(ctx, &enabled, u.SwitchOptions{Label: d.tr.SettingsMcpEnable(name + " · " + member.provider.DisplayName), Disabled: s.toggling[id] || !canToggle})
	if control.Changed() && !s.toggling[id] {
		if s.toggling == nil {
			s.toggling = make(map[string]bool)
		}
		s.toggling[id] = true
		s.inventoryRevision++
		d.runCloseWork(func() {
			var result c.McpInventory
			err := d.mcpRequest("setEnabled", map[string]any{"providerInstanceId": id, "name": name, "enabled": enabled, "managedId": member.server.ManagedID}, &result)
			mygo.RunOnMain(func() {
				delete(s.toggling, id)
				s.err = err
				if err == nil {
					if s.inventory == nil {
						s.inventory = map[string]c.McpInventory{}
					}
					result.AccountConnectors = s.inventory[id].AccountConnectors
					result.AccountConnectorsUnavailable = s.inventory[id].AccountConnectorsUnavailable
					s.inventory[id] = result
				}
				if s.dirty && d.settings.open && d.settings.section == "mcp" {
					d.loadSettingsMcp(false)
				}
				d.window.Invalidate()
			})
		})
	}
	d.theme.Tooltip(ctx, control, tip)
}

func (d *desktop) mcpButton(ctx *n.Context, label, glyph string, variant u.ButtonVariant, disabled, iconOnly bool) n.Element {
	size := ""
	if iconOnly {
		size = "icon"
	}
	button := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: variant, Size: size, Disabled: disabled, Children: func() {
		n.Icon(ctx, icons.Get(glyph, false)).AccessHidden(true)
		if !iconOnly {
			n.Text(ctx, label).SingleLine()
		}
	}})
	return button
}

func (d *desktop) mcpLoadError(ctx *n.Context, name, problem string, busy bool) {
	if name != "" {
		problem = name + ": " + problem
	}
	n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
		n.Text(ctx, problem).Grow(1).TextColor(d.theme.Tokens.Color("destructive"))
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.SettingsMcpRetry(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
			d.loadSettingsMcp(true)
		}
	})
}

func (d *desktop) mcpRequest(method string, input any, output any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	return d.client.Request(ctx, "provider.mcp."+method, input, output)
}

func (d *desktop) mcpErrorLabel(err error) string {
	var value *c.RuntimeError
	if errors.As(err, &value) {
		if value.Code == "MCP_HEARTH_CONFIG_INVALID" {
			return value.Message
		}
		return d.mcpCodeLabel(value.Code)
	}
	return d.tr.SettingsMcpErrorsMCPOPERATIONFAILED()
}

func (d *desktop) mcpCodeLabel(code string) string {
	return d.tr.SettingsMcpError(code)
}
