package main

import (
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mcpAuthState(id, initial string) string {
	if state := d.settings.mcp.authStates[id]; state != "" {
		return state
	}
	return initial
}

func (d *desktop) mcpAuthorization(ctx *n.Context, id, initial string, compact bool, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	s := &d.settings.mcp
	state := d.mcpAuthState(id, initial)
	label, fill, fg := tr.SettingsMcpAuthStatesUnauthorized(), t.Tokens.Color("well"), t.Tokens.Color("muted-foreground")
	authenticated := state == "authorized" || state == "configured"
	switch state {
	case "authorized":
		label = tr.SettingsMcpAuthStatesAuthorized()
	case "configured":
		label = tr.SettingsMcpAuthStatesConfigured()
	case "authorizing":
		label = tr.SettingsMcpAuthStatesAuthorizing()
	case "client_required":
		label = tr.SettingsMcpAuthStatesClientRequired()
	case "required":
		label = tr.SettingsMcpAuthStatesRequired()
	case "failed":
		label = tr.SettingsMcpAuthStatesFailed()
	}
	if authenticated {
		fg = t.Tokens.Color("success")
		fill = fg.Alpha(.1)
	}
	if state == "failed" {
		fg = t.Tokens.Color("destructive")
		fill = fg.Alpha(.1)
	}
	if state == "required" || state == "client_required" {
		fg = t.Tokens.Color("warning-foreground")
		fill = t.Tokens.Color("warning").Alpha(.1)
	}
	pending := s.authPending[id]
	n.Row(ctx.Key(id)).Gap(8).AlignItems(n.Center).Wrap().Children(func() {
		n.Row(ctx).Radius(u.RadiusFull).Padding(4, 8).Gap(6).Background(fill).TextColor(fg).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
			if state == "authorizing" {
				n.Icon(ctx, icons.Get("Refresh01Icon", false)).Size(12, 12).AccessHidden(true)
			} else {
				n.Box(ctx).Size(6, 6).Radius(u.RadiusFull).Background(fg)
			}
			n.Text(ctx, label).SingleLine().FontSize(t.CaptionFontSize()).FontWeight(500)
		})
		if !authenticated && state != "client_required" {
			action, label := "start", tr.SettingsMcpAuthorize()
			if state == "authorizing" {
				action, label = "cancel", tr.SettingsMcpCancelAuth()
			}
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: pending}).Clicked() {
				d.applyMcpAuthorization(id, action)
			}
		}
		if !compact && e != nil {
			actions := []u.ContextMenuAction{}
			if authenticated {
				actions = append(actions, u.ContextMenuAction{ID: "start", Label: tr.SettingsMcpReauthorize(), Icon: "Login03Icon"},
					u.ContextMenuAction{ID: "revoke", Label: tr.SettingsMcpRevoke(), Icon: "Logout03Icon", Destructive: true})
			}
			actions = append(actions, u.ContextMenuAction{ID: "export", Label: tr.SettingsMcpExportNative(), Icon: "FileExportIcon"})
			trigger := d.mcpButton(ctx, tr.SettingsMcpAuthActions(), "MoreHorizontalIcon", u.ButtonGhost, "icon-sm", pending || e.saving, true)
			switch action := t.ContextMenu(ctx, &e.authMenu, trigger, actions); action {
			case "start", "revoke":
				d.applyMcpAuthorization(id, action)
			case "export":
				d.exportMcp(e)
			}
		}
	})
}

func (d *desktop) applyMcpAuthorization(id, action string) {
	s := &d.settings.mcp
	if s.authPending[id] {
		return
	}
	s.authPending[id] = true
	before := s.authStates[id]
	d.runCloseWork(func() {
		var result c.McpAuthorizationResult
		err := d.mcpRequest("authorize", map[string]string{"managedId": id, "action": action}, &result)
		mygo.RunOnMain(func() {
			s.authPending[id] = false
			if err != nil {
				s.err = err
			} else if s.authStates[id] == before {
				s.authStates[id] = result.State
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) adoptMcp(e *mcpSettingsEditor) {
	if e.saving || e.edit == nil || len(e.edit.Members) == 0 {
		return
	}
	version, target := e.version, e.edit.Members[0]
	e.saving, e.err = true, ""
	d.runCloseWork(func() {
		var snapshot c.McpEditSnapshot
		err := d.mcpRequest("adopt", map[string]string{"providerInstanceId": target.ProviderID, "name": target.Name}, &snapshot)
		mygo.RunOnMain(func() {
			if !e.open || e.version != version {
				if snapshot.EditID != "" {
					go d.releaseMcpSnapshot(snapshot.EditID)
				}
				return
			}
			e.saving = false
			if err != nil {
				e.err = d.mcpErrorLabel(err)
			} else {
				e.loadSnapshot(snapshot)
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) exportMcp(e *mcpSettingsEditor) {
	if e.saving || e.edit == nil || e.edit.Config == nil {
		return
	}
	members := slices.Clone(e.edit.Members)
	config, version := *e.edit.Config, e.version
	if e.exportRecorded == nil {
		e.exportRecorded = map[string]bool{}
	}
	results := map[string]bool{}
	for id, recorded := range e.exportRecorded {
		results[id] = recorded
	}
	e.saving, e.err = true, ""
	d.runCloseWork(func() {
		errText := ""
		for _, member := range members {
			if results[member.ProviderID] {
				continue
			}
			input := map[string]any{"providerInstanceId": member.ProviderID, "name": member.Name, "config": config, "management": "native", "allowExisting": true}
			var result c.McpInventory
			if err := d.mcpRequest("add", input, &result); err != nil {
				errText = d.mcpErrorLabel(err)
			} else {
				results[member.ProviderID] = true
			}
		}
		mygo.RunOnMain(func() {
			if e.version != version {
				return
			}
			e.saving, e.err, e.exportRecorded = false, errText, results
			if errText == "" {
				e.notice = d.tr.SettingsMcpExported()
			}
			d.window.Invalidate()
		})
	})
}

func (e *mcpSettingsEditor) loadSnapshot(snapshot c.McpEditSnapshot) {
	e.edit, e.name, e.management, e.pending = &snapshot, snapshot.Name, "native", snapshot.OperationID
	if snapshot.ManagedID != "" {
		e.management = "hearth"
	}
	if snapshot.Config != nil {
		e.setConfig(*snapshot.Config)
	}
	if snapshot.OAuthClient != nil {
		e.clientID, e.clientSecret, e.scope = snapshot.OAuthClient.ClientID, snapshot.OAuthClient.ClientSecret, snapshot.OAuthClient.Scope
	}
}

func (d *desktop) mcpManualClient(ctx *n.Context, e *mcpSettingsEditor) {
	snapshot := e.edit
	if snapshot == nil || snapshot.ManagedID == "" || d.mcpAuthState(snapshot.ManagedID, snapshot.AuthState) != "client_required" && snapshot.OAuthClient == nil {
		return
	}
	t, tr := d.theme, d.tr
	n.Column(ctx).Gap(8).FillWidth().Children(func() {
		n.Text(ctx, tr.SettingsMcpOauthAdvanced()).FontWeight(500)
		n.Text(ctx, tr.SettingsMcpOauthClientHint()).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
		d.mcpLabeledInput(ctx.Key("client-id"), "Client ID", "", &e.clientID, e.saving)
		n.Column(ctx.Key("client-secret")).Gap(6).FillWidth().Children(func() {
			n.Text(ctx, "Client secret").FontWeight(500)
			t.Input(ctx, &e.clientSecret, u.FieldOptions{Label: "Client secret", Disabled: e.saving}).Password()
		})
		d.mcpLabeledInput(ctx.Key("scope"), "Scope", "", &e.scope, e.saving)
	})
}
