package main

import (
	"maps"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type chatMcpScope struct{ threadID, providerID string }

func (d *desktop) applyChatMcpAuthorization(state c.McpAuthorizationResult) bool {
	required := d.chat.mcpAuthRequired
	scope := chatMcpScope{threadID: state.ThreadID, providerID: state.ProviderInstanceID}
	if scope == (chatMcpScope{}) {
		if state.State != "authorized" && state.State != "configured" && state.State != "removed" && state.State != c.HearthmateMcpReady {
			return false
		}
		changed := false
		for key, services := range required {
			if _, found := services[state.ManagedID]; found {
				delete(services, state.ManagedID)
				if len(services) == 0 {
					delete(required, key)
				}
				changed = true
			}
		}
		for threadID, dismissed := range d.chat.mcpAuthDismissed {
			delete(dismissed, state.ManagedID)
			if len(dismissed) == 0 {
				delete(d.chat.mcpAuthDismissed, threadID)
			}
		}
		return changed
	}
	wanted := state.State == "required" || state.State == "permission" || state.HearthmateID != "" && state.State != c.HearthmateMcpReady
	if !wanted || required[scope][state.ManagedID] == state {
		return false
	}
	if required == nil {
		required = make(map[chatMcpScope]map[string]c.McpAuthorizationResult)
		d.chat.mcpAuthRequired = required
	}
	if required[scope] == nil {
		required[scope] = make(map[string]c.McpAuthorizationResult)
	}
	required[scope][state.ManagedID] = state
	return true
}

// chatMcpServices are the servers that a Chat needs the user for, by ID: its own, and
// those of the roles that work for it, whose Chats the user may never open. mates has
// the name of the role for each of those that only a role has.
func (d *desktop) chatMcpServices(snapshot *c.ChatThreadSnapshot) (services map[string]c.McpAuthorizationResult, mates map[string]string) {
	services, mates = map[string]c.McpAuthorizationResult{}, map[string]string{}
	collect := func(threadID string, providerID *string, profile *c.AgentProfile, child bool) {
		scopes := []chatMcpScope{{threadID: threadID}}
		if providerID != nil {
			scopes = append(scopes, chatMcpScope{providerID: *providerID})
		}
		for _, scope := range scopes {
			for id, state := range d.chat.mcpAuthRequired[scope] {
				if _, known := services[id]; known || child && state.HearthmateID == "" {
					continue
				}
				if state.HearthmateID != "" {
					// Chats of one agent may share its servers, but not those of a role.
					if profile == nil || scope.threadID == "" && profile.ID != state.HearthmateID {
						continue
					}
					mates[id] = profile.Name
				}
				services[id] = state
			}
		}
	}
	collect(snapshot.Thread.ID, snapshot.Thread.ProviderInstanceID, snapshot.Thread.Profile, false)
	for _, agent := range snapshot.Agents {
		if agent.ThreadID != nil {
			collect(*agent.ThreadID, agent.ProviderInstanceID, agent.Profile, true)
		}
	}
	return services, mates
}

func (d *desktop) chatMcpAuthNotices(ctx *n.Context, snapshot *c.ChatThreadSnapshot) {
	thread := snapshot.Thread
	services, mates := d.chatMcpServices(snapshot)
	dismissed := d.chat.mcpAuthDismissed[thread.ID]
	visible := slices.DeleteFunc(slices.Sorted(maps.Keys(services)), func(id string) bool { return dismissed[id] })
	if len(visible) == 0 {
		return
	}
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().Gap(6).Margin(0, 0, 6, 0).Children(func() {
		for _, id := range visible {
			name, row := services[id].Name, ctx.Key(id)
			text, action := tr.SettingsMcpAuthNeeded(name), tr.SettingsMcpAuthorize()
			if services[id].State == "permission" {
				text, action = tr.SettingsPluginsPermissionNeeded(name), tr.SettingsPluginsGrant()
			}
			mate := services[id].HearthmateID
			if mate != "" && services[id].State != "required" {
				text, action = tr.SettingsProvidersAgentModelsMcpMissing(mates[id], name), tr.SettingsProvidersAgentModelsMcpCheck()
				if services[id].State == c.HearthmateMcpApproval {
					text = tr.SettingsProvidersAgentModelsMcpNeedsReview(mates[id], name)
				}
			}
			t.Alert(row, u.AlertOptions{
				Variant: u.AlertWarning,
				Glass:   true,
				Icon: func() {
					n.Icon(row, icons.Get("McpServerIcon", false)).Size(16, 16).AccessHidden(true)
				},
				Content: func() { n.Text(row, text).FillWidth().Wrap() },
				Action: func() {
					n.Row(row).Gap(4).AlignItems(n.Center).Children(func() {
						if t.Button(row.Key("connect"), u.ButtonOptions{Label: action, Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
							if plugin := services[id].PluginID; plugin != "" {
								d.reconnectPlugin(row, plugin, id)
							} else if mate != "" {
								d.openHearthmateMcp(row, mate)
								if services[id].State == "required" {
									d.connectHearthmateMcp(id, name)
								}
							} else {
								d.connectChatMcp(row, id, name)
							}
						}
						closeCtx := row.Key("dismiss")
						if t.Button(closeCtx, u.ButtonOptions{
							Label: tr.CommonClose(), Variant: u.ButtonGhost, Size: "icon-sm",
							Children: func() { n.Icon(closeCtx, icons.Get("Cancel01Icon", false)).Size(14, 14).AccessHidden(true) },
						}).Clicked() {
							d.dismissChatMcpAuth(thread.ID, id)
							row.Invalidate()
						}
					})
				},
			})
		}
	})
}

func (d *desktop) dismissChatMcpAuth(threadID, id string) {
	if d.chat.mcpAuthDismissed == nil {
		d.chat.mcpAuthDismissed = make(map[string]map[string]bool)
	}
	if d.chat.mcpAuthDismissed[threadID] == nil {
		d.chat.mcpAuthDismissed[threadID] = make(map[string]bool)
	}
	d.chat.mcpAuthDismissed[threadID][id] = true
}

func (d *desktop) connectChatMcp(ctx *n.Context, id, name string) {
	d.selectSettingsSection("mcp", "")
	d.showSettings(ctx)
	d.loadSettingsMcp(false)
	state := d.mcpAuthState(id, "required")
	if state != "authorizing" && !d.settings.mcp.authPending[id] {
		d.startMcpLogin(id, name, state)
	}
	ctx.Invalidate()
}
