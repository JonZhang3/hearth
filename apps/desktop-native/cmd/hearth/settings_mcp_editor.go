package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type mcpEditorField struct {
	id         int
	key, value string
	revealed   bool
}

type mcpSettingsEditor struct {
	dialog                                                                        u.DialogState
	focus, returnFocus                                                            n.FocusBookmark
	restoreFocus                                                                  bool
	open, loading, saving, confirming                                             bool
	editing                                                                       bool
	version                                                                       uint64
	edit                                                                          *c.McpEditSnapshot
	pending                                                                       string
	name, transport, mode, management, command, cwd, url, bearer, jsonText, group string
	selected                                                                      []string
	args, env, envVars, headers, envHeaders                                       []mcpEditorField
	result                                                                        map[string]string
	serial                                                                        int
	err                                                                           string
	retryConfig                                                                   *c.McpConfig
	retryName                                                                     string
	authMenu                                                                      u.ContextMenuState
	clientID, clientSecret, scope, notice                                         string
	exportRecorded                                                                map[string]bool
	confirmDialog                                                                 u.DialogState
}

func (d *desktop) beginMcpEditor(ctx *n.Context) *mcpSettingsEditor {
	e := &d.settings.mcp.editor
	*e = mcpSettingsEditor{open: true, version: e.version + 1, focus: ctx.SaveFocus(), transport: "stdio", mode: "form", management: "hearth", cwd: "~/hearth/mcp", group: uuid.NewString(), result: map[string]string{}}
	return e
}

func (d *desktop) openMcpAdd(ctx *n.Context) {
	e := d.beginMcpEditor(ctx)
	if id := d.settings.mcp.filter; id != "all" {
		e.selected = []string{id}
	} else {
		for _, provider := range d.settings.mcp.providers {
			e.selected = append(e.selected, provider.Config.InstanceID)
		}
	}
}

func (d *desktop) openMcpEdit(ctx *n.Context, candidate mcpRowMember) {
	e := d.beginMcpEditor(ctx)
	e.loading, e.editing, e.name = true, true, candidate.server.Name
	version := e.version
	go func() {
		var snapshot c.McpEditSnapshot
		err := d.mcpRequest("editRead", map[string]string{"providerInstanceId": candidate.provider.InstanceID, "name": candidate.server.Name}, &snapshot)
		mygo.RunOnMain(func() {
			if !e.open || e.version != version {
				if snapshot.EditID != "" {
					go d.releaseMcpSnapshot(snapshot.EditID)
				}
				return
			}
			e.loading = false
			if err != nil {
				e.err = d.mcpErrorLabel(err)
			} else {
				e.loadSnapshot(snapshot)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) releaseMcpSnapshot(id string) {
	_ = d.mcpRequest("editRelease", map[string]string{"editId": id}, nil)
}

func (d *desktop) closeMcpEditor() {
	e := &d.settings.mcp.editor
	e.open = false
	if e.edit != nil && e.edit.EditID != "" {
		go d.releaseMcpSnapshot(e.edit.EditID)
		e.edit.EditID = ""
	}
}

func (d *desktop) leaveMcpPage() {
	d.closeMcpEditor()
	e := &d.settings.mcp.editor
	*e = mcpSettingsEditor{version: e.version + 1}
}

func (d *desktop) dismissMcpEditor(ctx *n.Context) {
	e := &d.settings.mcp.editor
	d.closeMcpEditor()
	e.focus.Restore(ctx)
}

func (e *mcpSettingsEditor) newField(key, value string) mcpEditorField {
	e.serial++
	return mcpEditorField{id: e.serial, key: key, value: value}
}

func (e *mcpSettingsEditor) restoreFields(fields map[string]string) []mcpEditorField {
	var keys []string
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var result []mcpEditorField
	for _, key := range keys {
		result = append(result, e.newField(key, fields[key]))
	}
	return result
}

func (e *mcpSettingsEditor) setConfig(config c.McpConfig) {
	e.transport, e.command, e.cwd, e.url, e.bearer = config.Type, config.Command, config.Cwd, config.URL, config.Bearer
	e.args, e.envVars = nil, nil
	for _, value := range config.Args {
		e.args = append(e.args, e.newField("", value))
	}
	if config.EnvVars != nil {
		for _, value := range *config.EnvVars {
			e.envVars = append(e.envVars, e.newField("", value))
		}
	}
	e.env, e.headers, e.envHeaders = e.restoreFields(config.Env), e.restoreFields(config.Headers), e.restoreFields(config.EnvHeads)
	raw, _ := json.MarshalIndent(config, "", "  ")
	e.jsonText = string(raw)
}

func (d *desktop) mcpEditorDialog(ctx *n.Context) {
	e, t, tr := &d.settings.mcp.editor, d.theme, d.tr
	if e.restoreFocus {
		e.returnFocus.Restore(ctx)
		e.restoreFocus = false
	}
	title, desc := tr.SettingsMcpAdd(), tr.SettingsMcpMultiDescription()
	if e.editing {
		title, desc = tr.SettingsMcpUpdateTitle(e.name), tr.SettingsMcpTypeHint()
	} else if e.transport == "http" && e.management == "hearth" {
		desc = tr.SettingsMcpManagedDescription()
	}
	presented := false
	t.DialogContent(ctx.Key("mcp-dialog"), &e.dialog, &e.open, u.DialogOptions{
		Title: title, Description: desc, CloseLabel: tr.SettingsMcpCancel(), Width: 576,
		HideCloseButton: e.saving, AllowDismiss: func(u.DialogDismissReason) bool {
			if e.saving {
				return false
			}
			d.dismissMcpEditor(ctx)
			return true
		},
	}, func(panel n.Element) {
		presented = true
		width, height := ctx.Size()
		panel.MaxHeight(height * .85).Gap(16).Children(func() {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, title)
				t.DialogDescription(ctx, desc)
			})
			readOnly := e.edit != nil && e.edit.Config == nil
			if e.loading {
				label := tr.SettingsMcpLoading()
				n.Column(ctx.Key("mcp-loading")).FillWidth().MinHeight(176).PaddingY(32).Center().Gap(12).
					TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus).Label(label).Children(func() {
					t.Spinner(ctx, label).Size(24, 24).AccessHidden(true)
					n.Text(ctx, label)
				})
			} else {
				// Extend the viewport past Dialog's padding while preserving the form inset.
				n.Scroll(ctx.Key("mcp-form")).MinHeight(0).AlignSelf(n.Stretch).MarginX(-16).Shrink(1).Children(func() {
					n.Column(ctx).FillWidth().Gap(16).Padding(2, 20).Children(func() {
						d.mcpEditorProviders(ctx, e)
						if readOnly {
							n.Text(ctx, tr.SettingsMcpReadOnly()).Role(n.RoleStatus)
							n.Text(ctx, e.edit.ReadOnlyDetails).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
						} else if e.pending == "" && (e.retryConfig == nil || e.edit != nil) {
							d.mcpEditorFields(ctx, e)
						}
						for _, provider := range d.settings.mcp.providers {
							if label := e.result[provider.Config.InstanceID]; label != "" {
								switch label {
								case "saved":
									label = tr.SettingsMcpAdded()
								case "association":
									label = tr.SettingsMcpSyncPending()
								}
								n.Text(ctx.Key(provider.Config.InstanceID), provider.Config.DisplayName+" · "+label).Role(n.RoleStatus)
							}
						}
						if e.notice != "" {
							n.Text(ctx, e.notice).Role(n.RoleStatus)
						}
						if e.err != "" {
							t.FieldError(ctx, e.err)
						}
					})
				})
			}
			t.DialogFooter(ctx).Children(func() {
				if e.edit != nil && e.pending == "" {
					remove := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpRemove(), Variant: u.ButtonDestructiveGhost, Disabled: e.saving})
					if remove.Clicked() {
						e.confirming = true
					}
					if width >= 640 {
						n.Box(ctx).Grow(1).AccessHidden(true)
					} else {
						remove.AlignSelf(n.Start)
					}
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpCancel(), Variant: u.ButtonGhost, Disabled: e.saving}).Clicked() {
					d.dismissMcpEditor(ctx)
				}
				if e.loading || readOnly && e.pending == "" {
					return
				}
				label := tr.SettingsMcpAdd()
				if e.edit != nil {
					label = tr.SettingsMcpSave()
				}
				if e.pending != "" || e.retryConfig != nil {
					label = tr.SettingsMcpRetryFailed()
				}
				if e.saving {
					label = tr.SettingsMcpSaving()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: e.saving || e.edit == nil && len(e.selected) == 0}).Clicked() {
					d.submitMcpEditor(ctx, false)
				}
			})
		})
	})

	d.mcpRemoveDialog(ctx, e)
	if !e.open && !presented && e.result != nil {
		*e = mcpSettingsEditor{version: e.version}
	}

}

func (d *desktop) mcpRemoveDialog(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	title, desc := tr.SettingsMcpConfirmRemove(), tr.SettingsMcpRemoveHint()
	options := u.AlertDialogOptions{Title: title, Description: desc, AllowDismiss: func(u.DialogDismissReason) bool { return !e.saving }}
	t.AlertDialogContent(ctx.Key("mcp-remove"), &e.confirmDialog, &e.confirming, options, func(panel n.Element) {
		panel.Children(func() {
			t.AlertDialogHeader(ctx, options, nil, func() {
				t.AlertDialogTitle(ctx, title)
				t.AlertDialogDescription(ctx, desc)
			})
			t.AlertDialogFooter(ctx, options).Children(func() {
				t.AlertDialogCancel(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.SettingsMcpCancel(), Disabled: e.saving})
				if t.AlertDialogAction(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.SettingsMcpRemove(), Variant: u.ButtonDestructive, Disabled: e.saving}, true).Clicked() {
					d.submitMcpEditor(ctx, true)
				}
			})
		})
	})
}

func (d *desktop) mcpEditorProviders(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	n.Text(ctx, tr.SettingsMcpProvider()).FontWeight(500)
	if e.edit != nil {
		for _, member := range e.edit.Members {
			row := ctx.Key(member.ProviderID)
			n.Row(row).FillWidth().Gap(12).Wrap().AlignItems(n.Center).Children(func() {
				n.Row(row).Gap(6).AlignItems(n.Center).Children(func() { d.mcpProviderLabel(row, member.DisplayName, member.Kind) })
				n.Text(row, member.Target).Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
				if member.Error != "" {
					t.FieldError(row, d.mcpCodeLabel(member.Error))
				}
			})
		}
		if e.pending != "" {
			n.Text(ctx, tr.SettingsMcpSyncPending()).TextColor(t.Tokens.Color("muted-foreground"))
		}
		return
	}
	options := d.mcpProviderOptions(ctx, false)
	const all = "__all__"
	values := slices.Clone(e.selected)
	selectedCount := len(values)
	allSelected := len(options) > 0 && selectedCount == len(options)
	if allSelected {
		values = append(values, all)
	}
	options = append([]u.SelectOption{{Value: all, Label: tr.SettingsMcpSelectAll(), Disabled: len(options) == 0}}, options...)
	t.SelectChoiceMultiple(ctx, &values, options, u.SelectChoiceOptions{
		Label: tr.SettingsMcpProvider(), Placeholder: tr.SettingsMcpProvider(), Disabled: e.saving || e.retryConfig != nil,
		Controlled: true, MatchTriggerWidth: true, OnValueChange: func(next []string) {
			hasAll := slices.Contains(next, all)
			if hasAll != allSelected {
				e.selected = nil
				if hasAll {
					for _, option := range options[1:] {
						e.selected = append(e.selected, option.Value)
					}
				}
			} else {
				e.selected = slices.DeleteFunc(next, func(value string) bool { return value == all })
			}
			clear(e.result)
			e.err = ""
		},
		RenderValue: func(ctx *n.Context, _ string) {
			if selectedCount == 1 {
				for _, provider := range d.settings.mcp.providers {
					if provider.Config.InstanceID == e.selected[0] {
						d.mcpProviderLabel(ctx, provider.Config.DisplayName, provider.Config.Kind)
						return
					}
				}
			}
			if selectedCount > 0 {
				d.mcpProviderLabel(ctx, tr.SettingsMcpSelectedAgents(selectedCount), "")
			} else {
				n.Text(ctx, tr.SettingsMcpProvider()).Grow(1)
			}
		},
	})
}

func (d *desktop) mcpEditorFields(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr

	effective := e.transport
	if e.mode == "json" {
		if _, parsed, code := importMcpJSON(e.jsonText, e.name); code == "" {
			effective = parsed.Type
		}
	}
	if effective == "http" {
		n.Column(ctx).FillWidth().Padding(16).Radius(u.RadiusMD).Gap(8).Background(t.Tokens.Color("sunken")).Children(func() {
			n.Text(ctx, tr.SettingsMcpManagement()).FontWeight(500)
			if e.edit == nil {
				t.ToggleGroupSingle(ctx, &e.management, []u.ToggleGroupItem{{Value: "hearth", Label: tr.SettingsMcpManaged()}, {Value: "native", Label: tr.SettingsMcpNative()}}, u.ToggleGroupOptions{Label: tr.SettingsMcpManagement()})
			} else {
				n.Row(ctx).FillWidth().Gap(10).Wrap().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
					if e.edit.ManagedID != "" {
						n.Text(ctx, tr.SettingsMcpManaged())
						d.mcpAuthorization(ctx, e.edit.ManagedID, e.edit.AuthState, false, e)
					} else {
						n.Text(ctx, tr.SettingsMcpNative())
						if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpAdopt(), Variant: u.ButtonOutline, Size: "sm", Disabled: e.saving}).Clicked() {
							d.adoptMcp(e)
						}
					}
				})
			}
			hint := tr.SettingsMcpNativeHint()
			if e.management == "hearth" {
				hint = tr.SettingsMcpManagedHint()
			}
			n.Text(ctx, hint).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
			if e.edit == nil && e.management == "hearth" && slices.ContainsFunc(d.settings.mcp.providers, func(p c.ProviderSettingsEntry) bool {
				return p.Config.Kind == "opencode" && p.Config.ServerURL != nil && slices.Contains(e.selected, p.Config.InstanceID)
			}) {
				t.FieldError(ctx, tr.SettingsMcpExternalUnavailable())
			}
		})
		d.mcpManualClient(ctx, e)
	}
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		t.ToggleGroupSingle(ctx, &e.mode, []u.ToggleGroupItem{{Value: "form", Label: tr.SettingsMcpForm()}, {Value: "json", Label: tr.SettingsMcpJson()}},
			u.ToggleGroupOptions{Label: tr.SettingsMcpAddMethod(), Controlled: true, OnValueChange: func(next []string) {
				if e.saving || len(next) == 0 || e.mode == next[0] {
					return
				}

				e.mode = next[0]
			}})
	})
	if e.edit == nil {
		n.Column(ctx.Key("name")).FillWidth().Gap(8).Children(func() {
			n.Text(ctx, tr.SettingsMcpName()).FontWeight(500)
			t.Input(ctx, &e.name, u.FieldOptions{Label: tr.SettingsMcpName(), Placeholder: "my-server", Disabled: e.saving})
			n.Text(ctx, tr.SettingsMcpNameHint()).FillWidth().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		})
	}
	if e.mode == "json" {
		n.Text(ctx, tr.SettingsMcpJson()).FontWeight(500)
		t.Textarea(ctx.Key("json"), &e.jsonText, u.FieldOptions{Label: tr.SettingsMcpJson(), Disabled: e.saving}).MinHeight(180).FontSize(t.CodeFontSize)
		n.Text(ctx, tr.SettingsMcpJsonHint()).FillWidth().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
	} else {
		if e.edit != nil {
			n.Row(ctx).FillWidth().Justify(n.SpaceBetween).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.SettingsMcpTransport()).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, strings.ToUpper(e.transport)).FontWeight(500)
			})
		} else {
			t.ToggleGroupSingle(ctx, &e.transport, []u.ToggleGroupItem{{Value: "stdio", Label: "stdio"}, {Value: "http", Label: "HTTP"}},
				u.ToggleGroupOptions{Label: tr.SettingsMcpTransport(), Controlled: true, OnValueChange: func(values []string) {
					if !e.saving && len(values) > 0 {
						e.transport = values[0]
						e.err = ""
					}
				}})
		}
		if e.transport == "stdio" {
			n.Column(ctx.Key("command")).FillWidth().Gap(8).Children(func() {
				n.Text(ctx, tr.SettingsMcpCommand()).FontWeight(500)
				t.Input(ctx, &e.command, u.FieldOptions{Label: tr.SettingsMcpCommand(), Placeholder: "npx", Disabled: e.saving})
			})
			d.mcpEditorList(ctx.Key("args"), e, &e.args, tr.SettingsMcpArgs(), tr.SettingsMcpAddArgument(), false)
			d.mcpEditorList(ctx.Key("env"), e, &e.env, tr.SettingsMcpEnv(), tr.SettingsMcpAddEntry(), true)
			d.mcpEditorList(ctx.Key("envVars"), e, &e.envVars, tr.SettingsMcpEnvVars(), tr.SettingsMcpAddVariable(), false)
			n.Text(ctx, tr.SettingsMcpEnvVarsHint()).FillWidth().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			d.mcpLabeledInput(ctx.Key("cwd"), tr.SettingsMcpCwd(), tr.SettingsMcpCwdHint(), &e.cwd, e.saving)
		} else {
			d.mcpLabeledInput(ctx.Key("url"), tr.SettingsMcpEndpoint(), "", &e.url, e.saving)
			d.mcpEditorList(ctx.Key("headers"), e, &e.headers, tr.SettingsMcpHeaders(), tr.SettingsMcpAddEntry(), true)
			d.mcpLabeledInput(ctx.Key("bearer"), tr.SettingsMcpBearerTokenEnvVar(), tr.SettingsMcpBearerHint(), &e.bearer, e.saving)
			d.mcpEditorList(ctx.Key("envHeaders"), e, &e.envHeaders, tr.SettingsMcpEnvHeaders(), tr.SettingsMcpAddEntry(), true)
		}
	}

}

func (d *desktop) mcpLabeledInput(ctx *n.Context, label, hint string, value *string, disabled bool) {
	n.Column(ctx).FillWidth().Gap(6).Children(func() {
		n.Text(ctx, label).FontWeight(500)
		d.theme.Input(ctx, value, u.FieldOptions{Label: label, Disabled: disabled})
		if hint != "" {
			n.Text(ctx, hint).FillWidth().TextColor(d.theme.Tokens.Color("muted-foreground"))
		}
	})
}

func (d *desktop) mcpEditorList(ctx *n.Context, e *mcpSettingsEditor, fields *[]mcpEditorField, label, add string, paired bool) {
	t, tr := d.theme, d.tr
	masked := fields == &e.env || fields == &e.headers
	remove := 0
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		n.Text(ctx, label).FontWeight(500)
		for i := range *fields {
			f := &(*fields)[i]
			row := ctx.Key(strconv.Itoa(f.id))
			n.Row(row).Gap(8).FillWidth().AlignItems(n.Center).Children(func() {
				if paired {
					t.Input(row, &f.key, u.FieldOptions{Label: tr.SettingsMcpKey(), Placeholder: tr.SettingsMcpKey(), Disabled: e.saving}).Grow(1).Width(0)
				}
				value := u.FieldOptions{Label: tr.SettingsMcpValue(), Placeholder: tr.SettingsMcpValue(), Disabled: e.saving}
				if masked {
					d.mcpSecretValue(row, f, value, e.open)
				} else {
					t.Input(row, &f.value, value).Grow(1).Width(0)
				}
				if d.mcpButton(row, tr.SettingsMcpRemove(), "Delete02Icon", u.ButtonGhost, "icon-sm", e.saving, true).Clicked() {
					remove = f.id
				}
			})
		}
		if d.mcpButton(ctx, add, "Add01Icon", u.ButtonSecondary, "", e.saving, false).Clicked() {
			*fields = append(*fields, e.newField("", ""))
		}
	})
	if remove != 0 {
		*fields = slices.DeleteFunc(*fields, func(f mcpEditorField) bool { return f.id == remove })
	}
}

func (d *desktop) mcpSecretValue(ctx *n.Context, field *mcpEditorField, options u.FieldOptions, open bool) {
	t, tr := d.theme, d.tr
	t.InputGroup(ctx, u.InputGroupOptions{Label: options.Label, Disabled: options.Disabled}, func(group *u.InputGroupContent) {
		input := group.Input(&field.value, options)
		revealed := open && field.revealed
		label, icon := tr.SettingsMcpShowValue(), "ViewIcon"
		if revealed {
			label, icon = tr.SettingsMcpHideValue(), "ViewOffIcon"
		} else {
			input.Password()
		}
		group.Addon(u.InlineEnd, func() {
			if t.InputGroupButton(ctx, u.ButtonOptions{Label: label, Size: "icon-xs", Disabled: options.Disabled, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
			}}).Clicked() {
				field.revealed = !revealed
				ctx.AnimationFrame()
			}
		}).PaddingY(0).PaddingEnd(4)
	}).Grow(1).Width(0)
}

func (e *mcpSettingsEditor) formConfig() (c.McpConfig, bool) {
	config := c.McpConfig{Type: e.transport}
	pairs := func(fields []mcpEditorField) (map[string]string, bool) {
		result := map[string]string{}
		for _, f := range fields {
			k := strings.TrimSpace(f.key)
			if _, found := result[k]; k == "" || found {
				return nil, false
			}
			result[k] = f.value
		}
		return result, true
	}
	if e.transport == "stdio" {
		config.Command, config.Cwd = strings.TrimSpace(e.command), strings.TrimSpace(e.cwd)
		for _, f := range e.args {
			config.Args = append(config.Args, f.value)
		}
		for _, f := range e.envVars {
			if config.EnvVars == nil {
				config.EnvVars = &[]string{}
			}
			*config.EnvVars = append(*config.EnvVars, strings.TrimSpace(f.value))
		}
		env, ok := pairs(e.env)
		config.Env = env
		return config, ok
	}
	config.URL, config.Bearer = strings.TrimSpace(e.url), strings.TrimSpace(e.bearer)
	headers, ok := pairs(e.headers)
	envHeaders, okEnv := pairs(e.envHeaders)
	config.Headers, config.EnvHeads = headers, envHeaders
	return config, ok && okEnv
}

func (d *desktop) submitMcpEditor(ctx *n.Context, remove bool) {
	e := &d.settings.mcp.editor
	if e.saving {
		return
	}
	version := e.version
	focus := e.focus
	edit := e.edit
	e.saving, e.err = true, ""
	if edit != nil && (remove || e.pending != "" || edit.Config != nil) {
		method, input := "editUpdate", map[string]any{"editId": edit.EditID}
		switch {
		case e.pending != "":
			method, input = "editRetry", map[string]any{"operationId": e.pending}
		case remove:
			method = "remove"
		default:
			name, config, code := e.configuration()
			if code == "" && name != edit.Name {
				code = "MCP_FORM_INVALID"
			}
			if code != "" {
				e.saving = false
				e.err = d.mcpCodeLabel(code)
				return
			}
			input["config"] = config
			if edit.ManagedID != "" && strings.TrimSpace(e.clientID) != "" {
				input["oauthClient"] = c.McpOAuthClient{ClientID: e.clientID, ClientSecret: e.clientSecret, Scope: e.scope}
			}
		}
		d.runCloseWork(func() {
			var result c.McpEditResult
			err := d.mcpRequest(method, input, &result)
			mygo.RunOnMain(func() {
				if version != e.version {
					return
				}
				e.saving, e.confirming = false, false
				if err != nil {
					e.err = d.mcpErrorLabel(err)
				} else if result.Complete {
					d.closeMcpEditor()
					e.returnFocus, e.restoreFocus = focus, true
				} else {
					e.edit.Members = result.Members
					if !result.Pending && slices.ContainsFunc(result.Members, func(member c.McpEditMember) bool { return member.Error == "MCP_EDIT_CONFLICT" }) {
						if d.toasts != nil {
							d.toasts.Show(u.ToastError, d.mcpCodeLabel("MCP_EDIT_CONFLICT"), u.ToastOptions{})
						}
						d.closeMcpEditor()
						e.returnFocus, e.restoreFocus = focus, true
					}
					if result.Pending {
						e.pending = result.OperationID
					}
				}
				d.window.Invalidate()
			})
		})
		return
	}
	name, config, code := e.configuration()
	if e.retryConfig != nil {
		name, config, code = e.retryName, *e.retryConfig, ""
	}
	if e.mode == "form" && config.Type == "stdio" && config.Cwd == "~/hearth/mcp" && slices.ContainsFunc(d.settings.mcp.providers, func(p c.ProviderSettingsEntry) bool {
		return slices.Contains(e.selected, p.Config.InstanceID) && p.Config.Kind != "codex" && p.Config.Kind != "pi"
	}) {
		config.Cwd = ""
	}
	if code == "" && slices.ContainsFunc(d.settings.mcp.providers, func(p c.ProviderSettingsEntry) bool {
		return slices.Contains(e.selected, p.Config.InstanceID) && config.Type == "stdio" && (p.Config.Kind != "codex" && config.EnvVars != nil || p.Config.Kind != "codex" && p.Config.Kind != "pi" && config.Cwd != "")
	}) {
		code = "MCP_FIELDS_UNSUPPORTED"
	}
	if code != "" {
		e.saving = false
		e.err = d.mcpCodeLabel(code)
		return
	}
	management := e.management
	if config.Type == "stdio" {
		management = "native"
	}
	group, selected := e.group, slices.Clone(e.selected)
	previous := map[string]string{}
	for id, value := range e.result {
		previous[id] = value
	}
	d.runCloseWork(func() {
		results := map[string]string{}
		complete := true
		for _, id := range selected {
			if previous[id] == "saved" {
				results[id] = "saved"
				continue
			}
			var inventory c.McpInventory
			input := map[string]any{"providerInstanceId": id, "name": name, "config": config, "management": management}
			input["groupId"] = group
			if previous[id] == "association" {
				input["associationOnly"] = true
			}
			err := d.mcpRequest("add", input, &inventory)
			switch {
			case err != nil:
				complete = false
				results[id] = d.mcpErrorLabel(err)
			case slices.ContainsFunc(inventory.Servers, func(item c.McpServer) bool { return item.Name == name && item.Pending }):
				complete = false
				results[id] = "association"
			default:
				results[id] = "saved"
			}
		}
		mygo.RunOnMain(func() {
			if version != e.version {
				return
			}
			e.saving = false
			if complete {
				d.closeMcpEditor()
				e.returnFocus, e.restoreFocus = focus, true
			} else {
				e.result = results
				if slices.ContainsFunc(selected, func(id string) bool { return results[id] == "saved" || results[id] == "association" }) {
					e.retryName, e.retryConfig = name, &config
				}
			}
			d.window.Invalidate()
		})
	})
}

func (e *mcpSettingsEditor) configuration() (string, c.McpConfig, string) {
	if e.mode == "json" {
		return importMcpJSON(e.jsonText, e.name)
	}
	config, ok := e.formConfig()
	if !ok {
		return "", config, "MCP_FORM_INVALID"
	}
	return strings.TrimSpace(e.name), config, ""
}

// importMcpJSON recognizes portable entries and the native wrapper formats used
// by the Settings dialog. The Runtime validates the normalized payload again.
func importMcpJSON(text, fallback string) (string, c.McpConfig, string) {
	var config c.McpConfig
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil || fields == nil {
		return "", config, "MCP_FORM_INVALID"
	}
	name := strings.TrimSpace(fallback)
	for _, key := range []string{"mcpServers", "mcp", "mcp_servers"} {
		if wrapper := fields[key]; wrapper != nil {
			var servers map[string]json.RawMessage
			if len(fields) != 1 {
				return "", config, "MCP_IMPORT_FIELDS"
			}
			if json.Unmarshal(wrapper, &servers) != nil || len(servers) != 1 {
				return "", config, "MCP_IMPORT_SINGLE"
			}
			for k, entry := range servers {
				name = k
				fields = nil
				if json.Unmarshal(entry, &fields) != nil || fields == nil {
					return "", config, "MCP_IMPORT_FIELDS"
				}
			}
			break
		}
	}
	codexHeaders := fields["http_headers"] != nil
	for from, to := range map[string]string{"env_vars": "envVars", "http_headers": "headers", "env_http_headers": "envHeaders", "bearer_token_env_var": "bearerTokenEnvVar"} {
		if raw := fields[from]; raw != nil {
			if fields[to] != nil {
				return "", config, "MCP_IMPORT_FIELDS"
			}
			fields[to] = raw
			delete(fields, from)
		}
	}
	var transport string
	_ = json.Unmarshal(fields["type"], &transport)
	switch transport {
	case "local":
		if fields["args"] != nil || fields["env"] != nil {
			return "", config, "MCP_IMPORT_FIELDS"
		}
		var command []string
		if json.Unmarshal(fields["command"], &command) != nil || len(command) == 0 {
			return "", config, "MCP_IMPORT_FIELDS"
		}
		fields["command"], _ = json.Marshal(command[0])
		fields["args"], _ = json.Marshal(command[1:])
		if fields["environment"] != nil {
			fields["env"] = fields["environment"]
			delete(fields, "environment")
		}
		transport = "stdio"
	case "remote", "streamable-http":
		transport = "http"
	case "":
		if fields["type"] != nil {
			return "", config, "MCP_IMPORT_FIELDS"
		}
		transport = "stdio"
		if fields["url"] != nil {
			transport = "http"
		}
	}
	fields["type"], _ = json.Marshal(transport)
	raw, _ := json.Marshal(fields)
	var shape map[string]json.RawMessage
	switch transport {
	case "stdio":
		shape = map[string]json.RawMessage{"type": nil, "command": nil, "args": nil, "env": nil, "envVars": nil, "cwd": nil}
	case "http":
		shape = map[string]json.RawMessage{"type": nil, "url": nil, "headers": nil, "envHeaders": nil, "bearerTokenEnvVar": nil}
	default:
		return "", config, "MCP_IMPORT_FIELDS"
	}
	for key, value := range fields {
		if _, ok := shape[key]; !ok || string(value) == "null" {
			return "", config, "MCP_IMPORT_FIELDS"
		}
	}
	if json.Unmarshal(raw, &config) != nil {
		return "", config, "MCP_IMPORT_FIELDS"
	}
	if config.Type == "http" && !codexHeaders && len(config.Headers) > 0 {
		names := map[string]bool{}
		if config.Bearer != "" {
			names["authorization"] = true
		}
		for _, headers := range []map[string]string{config.Headers, config.EnvHeads} {
			for name := range headers {
				key := strings.ToLower(name)
				if names[key] {
					return "", config, "MCP_FORM_INVALID"
				}
				names[key] = true
			}
		}
		literal, refs, bearer := config.Headers, config.EnvHeads, config.Bearer
		config.Headers, config.EnvHeads, config.Bearer = nil, nil, ""
		c.PromoteMcpHeaders(&config, literal, "")
		if refs != nil && config.EnvHeads == nil {
			config.EnvHeads = map[string]string{}
		}
		for name, env := range refs {
			config.EnvHeads[name] = env
		}
		if bearer != "" && config.Bearer != "" {
			return "", config, "MCP_FORM_INVALID"
		}
		if bearer != "" {
			config.Bearer = bearer
		}
	}

	return name, config, ""
}
