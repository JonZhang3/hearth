package main

import (
	"net"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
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

func (d *desktop) mcpAuthorization(ctx *n.Context, id, name, initial string, disabled bool) {
	t, tr := d.theme, d.tr
	s := &d.settings.mcp
	state := d.mcpAuthState(id, initial)
	label, color := tr.SettingsMcpAuthStatesUnauthorized(), "muted-foreground"
	authenticated := state == "authorized" || state == "configured"
	switch state {
	case "authorized":
		label, color = tr.SettingsMcpAuthStatesAuthorized(), "success"
	case "configured":
		label, color = tr.SettingsMcpAuthStatesConfigured(), "success"
	case "authorizing":
		label = tr.SettingsMcpAuthStatesAuthorizing()
	case "client_required":
		label, color = tr.SettingsMcpAuthStatesClientRequired(), "warning-foreground"
	case "required":
		label, color = tr.SettingsMcpAuthStatesRequired(), "warning-foreground"
	case "failed", "client_failed", "client_port_unavailable":
		label, color = tr.SettingsMcpAuthStatesFailed(), "destructive"
	}
	n.Row(ctx.Key(id)).NaturalWidth().Gap(8).AlignItems(n.Center).Children(func() {
		t.ActionSwapTextContent(ctx.Key("auth-status"), u.ActionSwapOptions{
			Value: label, Animation: u.SwapFade, FontSize: t.CaptionFontSize(), FontWeight: 400,
			Content: u.SwapContent{Text: label, Render: func(ctx *n.Context) {
				n.Text(ctx, label).SingleLine().MinWidth(0).TextColor(t.Tokens.Color(color))
			}},
		}).Shrink(0).Role(n.RoleStatus)
		if !authenticated {
			action, label := "start", tr.SettingsMcpAuthorize()
			if state == "authorizing" {
				action, label = "cancel", tr.SettingsMcpCancelAuth()
			}
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: disabled || s.authPending[id]}).Shrink(0).Clicked() {
				if action == "cancel" {
					s.oauthPrompt = mcpOAuthPrompt{}
					d.applyMcpAuthorization(id, action, nil)
				} else {
					d.startMcpLogin(id, name, state)
				}
			}
		}
	})
}

func (d *desktop) startMcpLogin(id, name, state string) {
	d.settings.mcp.oauthPrompt = mcpOAuthPrompt{id: id, name: name, initial: state}
	if !mcpClientNeeded(state) {
		d.applyMcpAuthorization(id, "start", nil)
	}
}

func (d *desktop) applyMcpAuthorization(id, action string, client *c.McpOAuthClient) {
	s := &d.settings.mcp
	if s.authPending[id] {
		return
	}
	s.authPending[id] = true
	before := s.authStates[id]
	d.runCloseWork(func() {
		var result c.McpAuthorizationResult
		input := map[string]any{"managedId": id, "action": action}
		if client != nil {
			input["oauthClient"] = client
		}
		err := d.mcpRequest("authorize", input, &result)
		mygo.RunOnMain(func() {
			s.authPending[id] = false
			if err != nil {
				if client != nil && s.oauthPrompt.id == id {
					s.oauthPrompt.err = d.mcpErrorLabel(err)
				} else {
					s.err = err
				}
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

func (e *mcpSettingsEditor) loadSnapshot(snapshot c.McpEditSnapshot) {
	e.edit, e.name, e.management, e.pending = &snapshot, snapshot.Name, "native", snapshot.OperationID
	if snapshot.ManagedID != "" {
		e.management = "hearth"
	}
	if snapshot.Config != nil {
		e.setConfig(*snapshot.Config)
	}
}

type mcpOAuthPrompt struct {
	dialog                                                              u.DialogState
	id, name, initial, clientID, clientSecret, scope, callbackPort, err string
	callbackHost                                                        string
}

func mcpClientNeeded(state string) bool {
	return state == "client_required" || state == "client_failed" || state == "client_port_unavailable"
}

func (d *desktop) mcpOAuthDialog(ctx *n.Context) {
	s, t, tr := &d.settings.mcp, d.theme, d.tr
	p := &s.oauthPrompt
	if p.id == "" {
		return
	}
	state := d.mcpAuthState(p.id, p.initial)
	pending := s.authPending[p.id]
	if !pending && (state == "authorized" || state == "configured") {
		*p = mcpOAuthPrompt{}
		return
	}
	open := mcpClientNeeded(state)
	title := tr.SettingsMcpOauthAdvanced()
	secretLabel, scopeLabel := tr.SettingsMcpOauthClientSecret(), tr.SettingsMcpOauthScope()
	hostLabel, portLabel := tr.SettingsMcpOauthCallbackHost(), tr.SettingsMcpOauthCallbackPort()
	if p.callbackHost == "" {
		p.callbackHost = "127.0.0.1"
	}
	portText := strings.TrimSpace(p.callbackPort)
	port, portErr := strconv.ParseUint(portText, 10, 16)
	portValid := portText == "" || portErr == nil && port != 0
	_, height := ctx.Size()
	t.DialogContent(ctx.Key("mcp-oauth"), &p.dialog, &open, u.DialogOptions{
		Title: title, CloseLabel: tr.SettingsMcpCancel(), Width: 480, FlushBody: true, HideCloseButton: pending,
		AllowDismiss: func(u.DialogDismissReason) bool {
			if pending {
				return false
			}
			*p = mcpOAuthPrompt{}
			return true
		},
	}, func(panel n.Element) {
		panel.MaxHeight(height * .85).Children(func() {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, title)
				t.DialogDescription(ctx, p.name)
			})
			t.DialogScrollBody(ctx.Key("mcp-oauth-form"), u.DialogScrollBodyOptions{Unpadded: true}).Children(func() {
				t.FieldGroup(ctx).Children(func() {
					d.mcpLabeledInput(ctx.Key("client-id"), "Client ID", "", &p.clientID, pending)
					t.Field(ctx.Key("client-secret"), u.FieldLayoutOptions{}).Children(func() {
						t.FieldLabel(ctx, secretLabel, u.LabelOptions{})
						t.Input(ctx, &p.clientSecret, u.FieldOptions{Label: secretLabel, Disabled: pending}).Password()
					})
					d.mcpLabeledInput(ctx.Key("scope"), scopeLabel, "", &p.scope, pending)
					t.Field(ctx.Key("callback-host"), u.FieldLayoutOptions{}).Children(func() {
						t.FieldLabel(ctx, hostLabel, u.LabelOptions{})
						t.Tabs(ctx, &p.callbackHost, []u.TabItem{
							{Value: "127.0.0.1", Label: "127.0.0.1"},
							{Value: "localhost", Label: "localhost"},
						}, u.TabsOptions{Label: hostLabel, Disabled: pending})
					})
					t.Field(ctx.Key("callback-port"), u.FieldLayoutOptions{}).Children(func() {
						t.FieldLabel(ctx, portLabel, u.LabelOptions{})
						input := t.Input(ctx, &p.callbackPort, u.FieldOptions{
							Label: portLabel, Placeholder: tr.SettingsMcpOauthCallbackAutomatic(), Disabled: pending, Invalid: !portValid,
						})
						switch {
						case !portValid:
							input.DescribedBy(t.FieldError(ctx, tr.SettingsMcpOauthCallbackInvalidPort()))
						case port == 0:
							input.DescribedBy(t.FieldDescription(ctx, tr.SettingsMcpOauthCallbackDynamic("http://"+p.callbackHost+"/callback")).Selectable())
						default:
							address := "http://" + net.JoinHostPort(p.callbackHost, strconv.FormatUint(port, 10)) + "/callback"
							input.DescribedBy(t.FieldDescription(ctx, tr.SettingsMcpOauthCallbackFixed(address)).Selectable())
						}
					})
					if p.err != "" {
						d.failureNotice(ctx, "", i18n.UserMessage{Text: p.err})
					} else if state == "client_port_unavailable" {
						d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.SettingsMcpOauthCallbackPortUnavailable()})
					} else if state == "client_failed" {
						d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.SettingsMcpAuthStatesFailed()})
					}
				})
			})
			t.DialogFooter(ctx).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpCancel(), Variant: u.ButtonGhost, Disabled: pending}).Clicked() {
					*p = mcpOAuthPrompt{}
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpAuthorize(), Disabled: pending || !portValid || strings.TrimSpace(p.clientID) == ""}).Clicked() {
					d.applyMcpAuthorization(p.id, "start", &c.McpOAuthClient{
						ClientID: p.clientID, ClientSecret: p.clientSecret, Scope: p.scope, CallbackHost: p.callbackHost, CallbackPort: int(port),
					})
					p.clientSecret, p.err = "", ""
				}
			})
		})
	})
}
