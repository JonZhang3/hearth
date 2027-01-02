package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type mcpEditorField struct {
	id         int
	key, value string
	revealed   bool
	// saved is the key whose value the secure storage has. An empty value keeps it.
	saved string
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
	confirmDialog                                                                 u.DialogState

	// mate is the page of the role that the server is for, or nil for the MCP page.
	// previous is the server being changed there.
	mate     *hearthmateMcpView
	previous c.HearthmateMcpServer
}

func (d *desktop) beginMcpEditor(ctx *n.Context) *mcpSettingsEditor {
	e := &d.settings.mcp.editor
	*e = mcpSettingsEditor{open: true, version: e.version + 1, focus: ctx.SaveFocus(), transport: "stdio", mode: "form", management: "native", group: uuid.NewString(), result: map[string]string{}}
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
		err := d.mcpRequest("editRead", map[string]string{"providerInstanceId": candidate.provider.InstanceID, "name": candidate.server.Name, "managedId": candidate.server.ManagedID}, &snapshot)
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
		field := e.newField(key, fields[key])
		if field.value == c.HearthmateMcpSecret {
			field.value, field.saved = "", key
		}
		result = append(result, field)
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
	title := tr.SettingsMcpAdd()
	if e.editing {
		title = tr.SettingsMcpUpdateTitle(e.name)
	}
	presented := false
	t.DialogContent(ctx.Key("mcp-dialog"), &e.dialog, &e.open, u.DialogOptions{
		Title: title, CloseLabel: tr.SettingsMcpCancel(), Width: 576, FlushBody: true,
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
		panel.MaxHeight(height * .85).Children(func() {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, title)
			})
			readOnly := e.edit != nil && e.edit.Config == nil
			if e.loading {
				label := tr.SettingsMcpLoading()
				n.Column(ctx.Key("mcp-loading")).FillWidth().MinHeight(176).PaddingY(32).Center().Gap(12).
					TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus).Label(label).Children(func() {
					t.Spinner(ctx, label).AccessHidden(true)
					n.Text(ctx, label)
				})
			} else {
				t.DialogScrollBody(ctx.Key("mcp-form"), u.DialogScrollBodyOptions{}).Children(func() {
					n.Column(ctx).FillWidth().Gap(16).PaddingX(20).Children(func() {
						if e.mate == nil {
							d.mcpEditorProviders(ctx, e)
						}
						if readOnly {
							n.Text(ctx, tr.SettingsMcpReadOnly()).Role(n.RoleStatus)
							t.FieldDescription(ctx, e.edit.ReadOnlyDetails)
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
						if e.err != "" {
							d.failureNotice(ctx, "", i18n.UserMessage{Text: e.err})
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
				if e.editing {
					label = tr.SettingsMcpSave()
				}
				if e.pending != "" || e.retryConfig != nil {
					label = tr.SettingsMcpRetryFailed()
				}
				if e.saving {
					label = tr.SettingsMcpSaving()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: e.saving || e.mate == nil && e.edit == nil && len(e.selected) == 0}).Clicked() {
					if e.mate != nil {
						d.saveHearthmateMcp()
					} else {
						d.submitMcpEditor(false)
					}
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
					d.submitMcpEditor(true)
				}
			})
		})
	})
}

func (d *desktop) mcpEditorProviders(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	t.FieldLabel(ctx, tr.SettingsMcpProvider(), u.LabelOptions{})
	if e.edit != nil {
		for _, member := range e.edit.Members {
			row := ctx.Key(member.ProviderID)
			t.Field(row, u.FieldLayoutOptions{Horizontal: true}).Wrap().Children(func() {
				d.settingsProviderBadge(row, member.Kind, member.DisplayName, "")
				if member.Error != "" {
					t.FieldError(row, d.mcpCodeLabel(member.Error))
				}
			})
		}
		if e.pending != "" {
			t.FieldDescription(ctx, tr.SettingsMcpSyncPending())
		}
		return
	}
	options := d.mcpProviderOptions(false)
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
		Inline: true, PanelWidth: 256,
		Controlled: true, OnValueChange: func(next []string) {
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
	}).AlignSelf(n.Start)
}

func (d *desktop) mcpEditorFields(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr

	t.Tabs(ctx.Key("add-method"), &e.mode, []u.TabItem{
		{Value: "form", Label: tr.SettingsMcpForm(), Content: func(ctx *n.Context) {
			d.mcpEditorName(ctx, e)
			d.mcpEditorFormFields(ctx.Key("form"), e)
		}},
		{Value: "json", Label: tr.SettingsMcpJson(), Content: func(ctx *n.Context) {
			d.mcpEditorName(ctx, e)
			t.FieldLabel(ctx, tr.SettingsMcpJson(), u.LabelOptions{})
			t.Textarea(ctx.Key("json"), &e.jsonText, u.FieldOptions{Label: tr.SettingsMcpJson(), Disabled: e.saving}).MinHeight(180).FontSize(t.CodeFontSize)
			_, config, _ := e.configuration()
			if config.Type == "http" && strings.TrimSpace(config.URL) != "" {
				d.mcpEditorManagement(ctx.Key("management"), e)
				if e.management == "hearth" && e.mate == nil && len(config.Headers) != 0 {
					t.FieldDescription(ctx, tr.SettingsMcpPlaintextHeaders())
				}
			}
		}},
	}, u.TabsOptions{Label: tr.SettingsMcpAddMethod(), Disabled: e.saving})
}

func (d *desktop) mcpEditorManagement(ctx *n.Context, e *mcpSettingsEditor) {
	if e.mate != nil {
		return // Hearth always manages these.
	}
	t, tr := d.theme, d.tr
	if e.edit == nil {
		t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
			t.FieldLabel(ctx, tr.SettingsMcpManagement(), u.LabelOptions{})
			t.Tabs(ctx.Key("choice"), &e.management, []u.TabItem{
				{Value: "native", Label: tr.SettingsMcpNative()},
				{Value: "hearth", Label: tr.SettingsMcpManaged(), Content: func(ctx *n.Context) {
					if slices.ContainsFunc(d.settings.mcp.providers, func(p c.ProviderSettingsEntry) bool {
						return p.Config.Kind == "opencode" && p.Config.ServerURL != nil && slices.Contains(e.selected, p.Config.InstanceID)
					}) {
						d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.SettingsMcpExternalUnavailable()})
					}
				}},
			}, u.TabsOptions{Label: tr.SettingsMcpManagement(), Disabled: e.saving}).Gap(8)
		})
		return
	}

	mode := tr.SettingsMcpNative()
	if e.edit.ManagedID != "" {
		mode = tr.SettingsMcpManaged()
	}
	t.Field(ctx, u.FieldLayoutOptions{Horizontal: true}).Wrap().Children(func() {
		n.Row(ctx).Gap(8).AlignItems(n.Center).Grow(1).Shrink(0).Children(func() {
			t.FieldLabel(ctx, tr.SettingsMcpManagement(), u.LabelOptions{})
			n.Text(ctx, mode)
		})
		if e.edit.ManagedID != "" {
			d.mcpAuthorization(ctx, e.edit.ManagedID, e.edit.Name, e.edit.AuthState, e.saving)
		} else if slices.ContainsFunc(e.edit.Members, func(m c.McpEditMember) bool { return c.McpLoadsOwnServers(m.Kind) }) {
			// Hearth cannot take over a server that the Agent goes on loading.
		} else if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsMcpAdopt(), Variant: u.ButtonOutline, Disabled: e.saving}).Shrink(0).Clicked() {
			d.adoptMcp(e)
		}
	})
}

func (d *desktop) mcpEditorName(ctx *n.Context, e *mcpSettingsEditor) {
	if e.edit != nil && e.edit.ManagedID == "" {
		return
	}
	t, tr := d.theme, d.tr
	t.Field(ctx.Key("name"), u.FieldLayoutOptions{}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsMcpName(), u.LabelOptions{})
		t.Input(ctx, &e.name, u.FieldOptions{Label: tr.SettingsMcpName(), Placeholder: "my-server", Disabled: e.saving})
	})
}

func (d *desktop) mcpEditorFormFields(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	if e.edit == nil {
		t.Tabs(ctx.Key("transport"), &e.transport, []u.TabItem{
			{Value: "stdio", Label: "stdio", Content: func(ctx *n.Context) { d.mcpEditorStdioFields(ctx, e) }},
			{Value: "http", Label: "HTTP", Content: func(ctx *n.Context) { d.mcpEditorHTTPFields(ctx, e) }},
		}, u.TabsOptions{Label: tr.SettingsMcpTransport(), Disabled: e.saving, OnValueChange: func(string) { e.err = "" }})
		return
	}

	t.Field(ctx, u.FieldLayoutOptions{Horizontal: true}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsMcpTransport(), u.LabelOptions{})
		n.Text(ctx, strings.ToUpper(e.transport))
	})
	if e.transport == "stdio" {
		d.mcpEditorStdioFields(ctx, e)
	} else {
		d.mcpEditorHTTPFields(ctx, e)
	}
}

func (d *desktop) mcpEditorStdioFields(ctx *n.Context, e *mcpSettingsEditor) {
	t, tr := d.theme, d.tr
	t.Field(ctx.Key("command"), u.FieldLayoutOptions{}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsMcpCommand(), u.LabelOptions{})
		t.Input(ctx, &e.command, u.FieldOptions{Label: tr.SettingsMcpCommand(), Placeholder: "npx", Disabled: e.saving})
	})
	d.mcpEditorList(ctx.Key("args"), e, &e.args, tr.SettingsMcpArgs(), tr.SettingsMcpAddArgument(), false)
	d.mcpEditorList(ctx.Key("env"), e, &e.env, tr.SettingsMcpEnv(), tr.SettingsMcpAddEnvironmentVariable(), true)
	if len(e.envVars) != 0 || d.mcpSupportsVariableNames(e, false) {
		d.mcpEditorList(ctx.Key("envVars"), e, &e.envVars, tr.SettingsMcpEnvVars(), tr.SettingsMcpAddVariable(), false)
	}
	d.mcpEditorWorkingDirectory(ctx.Key("cwd"), e)
}

// mcpSupportsVariableNames tells whether the server can name an environment variable
// to read a value from: Hearth reads it itself, or one of the Agents can.
func (d *desktop) mcpSupportsVariableNames(e *mcpSettingsEditor, managed bool) bool {
	if e.edit != nil {
		return e.edit.ManagedID != "" || slices.ContainsFunc(e.edit.Members, func(member c.McpEditMember) bool { return c.McpSupportsVariableNames(member.Kind) })
	}
	return managed || len(e.selected) == 0 || slices.ContainsFunc(d.settings.mcp.providers, func(provider c.ProviderSettingsEntry) bool {
		return slices.Contains(e.selected, provider.Config.InstanceID) && c.McpSupportsVariableNames(provider.Config.Kind)
	})
}

func (d *desktop) mcpEditorWorkingDirectory(ctx *n.Context, e *mcpSettingsEditor) {
	supported := e.mate != nil
	if supported {
		// Hearth's own command sets it for every agent.
	} else if e.edit != nil {
		supported = slices.ContainsFunc(e.edit.Members, func(member c.McpEditMember) bool { return member.SupportsCwd })
	} else {
		supported = slices.ContainsFunc(d.settings.mcp.providers, func(provider c.ProviderSettingsEntry) bool {
			p := provider.Config
			return slices.Contains(e.selected, p.InstanceID) && c.McpSupportsWorkingDirectory(p.Kind, p.ServerURL)
		})
	}
	if !supported {
		return
	}
	tr := d.tr
	root := d.dataRoot
	if root == "" {
		root, _, _ = defaultDesktopPaths()
	}
	placeholder := homeRelativePath(filepath.Join(root, "mcps"))
	if e.edit != nil && e.edit.MixedCwd {
		placeholder = tr.SettingsMcpCwdMixed()
	}
	d.mcpLabeledInput(ctx, tr.SettingsMcpCwd(), placeholder, &e.cwd, e.saving)
}

func (d *desktop) mcpEditorHTTPFields(ctx *n.Context, e *mcpSettingsEditor) {
	tr := d.tr
	d.mcpEditorManagement(ctx.Key("management"), e)
	d.mcpLabeledInput(ctx.Key("url"), tr.SettingsMcpEndpoint(), "", &e.url, e.saving)
	variables := d.mcpSupportsVariableNames(e, e.management == "hearth")
	if e.bearer != "" || variables {
		d.mcpLabeledInput(ctx.Key("bearer"), tr.SettingsMcpBearerTokenEnvVar(), tr.SettingsMcpVariableName(), &e.bearer, e.saving)
	}
	d.mcpEditorList(ctx.Key("headers"), e, &e.headers, tr.SettingsMcpHeaders(), tr.SettingsMcpAddEntry(), true)
	if e.management == "hearth" && e.mate == nil && len(e.headers) != 0 {
		d.theme.FieldDescription(ctx, tr.SettingsMcpPlaintextHeaders())
	}
	if len(e.envHeaders) != 0 || variables {
		d.mcpEditorList(ctx.Key("envHeaders"), e, &e.envHeaders, tr.SettingsMcpEnvHeaders(), tr.SettingsMcpAddEntry(), true)
	}
}

func (d *desktop) mcpLabeledInput(ctx *n.Context, label, placeholder string, value *string, disabled bool) {
	d.theme.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
		d.theme.FieldLabel(ctx, label, u.LabelOptions{})
		d.theme.Input(ctx, value, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: disabled})
	})
}

func (d *desktop) mcpEditorList(ctx *n.Context, e *mcpSettingsEditor, fields *[]mcpEditorField, label, add string, paired bool) {
	t, tr := d.theme, d.tr
	masked := fields == &e.env || fields == &e.headers
	remove := 0
	t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		for i := range *fields {
			f := &(*fields)[i]
			row := ctx.Key(strconv.Itoa(f.id))
			t.Field(row, u.FieldLayoutOptions{Horizontal: true}).Children(func() {
				if paired {
					t.Input(row, &f.key, u.FieldOptions{Label: tr.SettingsMcpKey(), Placeholder: tr.SettingsMcpKey(), Disabled: e.saving}).Grow(1).Width(0)
				}
				value := u.FieldOptions{Label: tr.SettingsMcpValue(), Placeholder: tr.SettingsMcpValue(), Disabled: e.saving}
				if fields == &e.envVars {
					value.Label, value.Placeholder = tr.SettingsMcpVariableName(), tr.SettingsMcpVariableName()
				}
				if masked {
					if f.saved != "" && f.saved == f.key {
						value.Placeholder = tr.SettingsProvidersAgentModelsMcpSaved()
					}
					d.mcpSecretValue(row, f, value, e.open)
				} else {
					t.Input(row, &f.value, value).Grow(1).Width(0)
				}
				if d.mcpButton(row, tr.SettingsProvidersAgentModelsMcpRemove(), "Delete02Icon", u.ButtonGhost, e.saving, true).Clicked() {
					remove = f.id
				}
			})
		}
		if d.mcpButton(ctx, add, "Add01Icon", u.ButtonSecondary, e.saving, false).Clicked() {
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
			if t.InputGroupButton(ctx, u.ButtonOptions{Label: label, Size: "icon", Disabled: options.Disabled, Children: func() {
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
			if result[k] = f.value; f.value == "" && f.saved == k {
				result[k] = c.HearthmateMcpSecret
			}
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

func (d *desktop) submitMcpEditor(remove bool) {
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
			if code == "" && edit.ManagedID == "" && name != edit.Name {
				code = "MCP_FORM_INVALID"
			}
			if code != "" {
				e.saving = false
				e.err = d.mcpCodeLabel(code)
				return
			}
			input["config"] = config
			if edit.ManagedID != "" {
				input["name"] = name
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
	supportsCwd := make(map[string]bool, len(selected))
	for _, provider := range d.settings.mcp.providers {
		p := provider.Config
		supportsCwd[p.InstanceID] = c.McpSupportsWorkingDirectory(p.Kind, p.ServerURL)
	}
	if management == "hearth" && e.retryConfig == nil {
		group = ""
	}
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
			targetConfig := config
			if !supportsCwd[id] {
				targetConfig.Cwd = ""
			}
			input := map[string]any{"providerInstanceId": id, "name": name, "config": targetConfig, "management": management}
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
				if management == "hearth" && group == "" {
					for _, server := range inventory.Servers {
						if server.Name == name {
							group = server.ManagedID
							break
						}
					}
				}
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
					e.retryName, e.retryConfig, e.group = name, &config, group
				}
			}
			d.window.Invalidate()
		})
	})
}

func (e *mcpSettingsEditor) configuration() (string, c.McpConfig, string) {
	if e.mode == "json" {
		cwd := ""
		if e.edit != nil && e.edit.Config != nil {
			cwd = e.edit.Config.Cwd
		}
		return importMcpJSON(e.jsonText, e.name, e.management == "hearth", cwd)
	}
	config, ok := e.formConfig()
	if !ok {
		return "", config, "MCP_FORM_INVALID"
	}
	return strings.TrimSpace(e.name), config, ""
}

// importMcpJSON recognizes portable entries and the native wrapper formats used
// by the Settings dialog. The Runtime validates the normalized payload again.
func importMcpJSON(text, fallback string, managed bool, existingCwd string) (string, c.McpConfig, string) {
	var config c.McpConfig
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil || fields == nil {
		return "", config, "MCP_FORM_INVALID"
	}
	name := strings.TrimSpace(fallback)
	var codexWrapper bool
	for _, key := range []string{"mcpServers", "mcp", "mcp_servers"} {
		if wrapper := fields[key]; wrapper != nil {
			codexWrapper = key == "mcp_servers"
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
	codexEnv := codexWrapper || fields["env_vars"] != nil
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
	if config.Type == "stdio" && fields["cwd"] == nil {
		config.Cwd = existingCwd
	}
	if config.Type == "stdio" && !codexEnv {
		c.PromoteMcpEnvVars(&config, "")
	}
	if config.Type == "http" && !codexHeaders && len(config.Headers) > 0 {
		names := map[string]bool{}
		if config.Bearer != "" {
			names["authorization"] = true
		}
		for _, headers := range []map[string]string{config.Headers, config.EnvHeads} {
			if managed {
				clear(names)
			}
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
			if managed {
				for promoted := range config.EnvHeads {
					if strings.EqualFold(promoted, name) {
						delete(config.EnvHeads, promoted)
					}
				}
			}
			config.EnvHeads[name] = env
		}
		if !managed && bearer != "" && config.Bearer != "" {
			return "", config, "MCP_FORM_INVALID"
		}
		if bearer != "" {
			config.Bearer = bearer
		}
	}

	return name, config, ""
}
