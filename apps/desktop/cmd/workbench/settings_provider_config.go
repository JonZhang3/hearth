package main

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) saveProviderConfig(id, field string, value any) {
	card := d.providerCard(id)
	raw, err := json.Marshal(value)
	if err != nil {
		card.err = err
		return
	}
	encodedID, _ := json.Marshal(id)
	card.pending = append(card.pending, c.ProviderSettingsPatch{"instanceId": encodedID, field: raw})
	d.applyNextProviderConfig(id, card)
}

func (d *desktop) applyNextProviderConfig(id string, card *providerSettingsCard) {
	if card.saving || len(card.pending) == 0 {
		return
	}
	patch := card.pending[0]
	card.pending = card.pending[1:]
	card.saving, card.err = true, nil
	d.runCloseWork(func() {
		entry, err := d.client.UpdateProviderSettings(context.Background(), patch)
		mygo.RunOnMain(func() {
			card.saving, card.err = false, err
			if entry != nil {
				for i := range d.sidebarProviders.entries {
					if d.sidebarProviders.entries[i].Config.InstanceID == id {
						d.sidebarProviders.entries[i] = *entry
						break
					}
				}
			}
			if len(card.pending) == 0 {
				d.loadSidebarProviderUpdates(context.Background())
			}
			d.applyNextProviderConfig(id, card)
			d.window.Invalidate()
		})
	})
}

type providerConfigField struct {
	key, label, description, value, placeholder string
	required, multiline, nullable, stacked      bool
	validate                                    func(string) bool
	// additions are what Hearth adds to the launch the field sets, for its
	// command preview.
	additions []c.TerminalLaunchAddition
}

func (d *desktop) providerConfigFields(config c.ProviderSettingsConfig) []providerConfigField {
	tr := d.tr
	fields := []providerConfigField{
		{key: "name", label: tr.SettingsProvidersDisplayName(), value: config.DisplayName, required: true},
		{key: "binary", label: tr.SettingsProvidersBinaryPath(), description: tr.SettingsProvidersBinaryPathDescription(), value: config.BinaryPath, placeholder: config.Kind, required: true},
	}
	if config.TerminalLaunchArgs != nil {
		fields = append(fields, providerConfigField{
			key: "terminalLaunchArgs", label: tr.SettingsProvidersTerminalLaunchArgs(),
			value: formatTerminalArguments(*config.TerminalLaunchArgs), stacked: true,
			validate: func(value string) bool { return parseTerminalArguments(value) != nil },
		})
	}
	value := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	switch config.Kind {
	case "codex":
		fields = append(fields,
			providerConfigField{key: "homePath", label: tr.SettingsProvidersHomePath(), value: value(config.HomePath), placeholder: "~/.codex", nullable: true})
	case "claude":
		fields = append(fields,
			providerConfigField{key: "homePath", label: tr.SettingsProvidersHomePath(), value: value(config.HomePath), placeholder: "~", nullable: true},
			providerConfigField{key: "launchArgs", label: tr.SettingsProvidersLaunchArgs(), description: tr.SettingsProvidersLaunchArgsDescription(), value: strings.Join(config.LaunchArgs, "\n"), placeholder: "--chrome", multiline: true})
	case "opencode":
		fields = append(fields, providerConfigField{key: "serverUrl", label: tr.SettingsProvidersServerUrl(), description: tr.SettingsProvidersServerUrlDescription(), value: value(config.ServerURL), placeholder: "http://127.0.0.1:4096", nullable: true, validate: func(value string) bool {
			if value == "" {
				return true
			}
			u, err := url.Parse(value)
			return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
		}})
	case "pi":
		fields = append(fields, providerConfigField{key: "agentDir", label: tr.SettingsProvidersAgentDir(), value: value(config.AgentDir), placeholder: "~/.pi/agent", nullable: true})
	}
	return fields
}

func (d *desktop) providerConfigRow(ctx *n.Context, config c.ProviderSettingsConfig, field providerConfigField, width float32) {
	d.settingRow(ctx, settingRow{id: "provider-" + config.InstanceID + "-" + field.key, label: field.label, description: field.description, stacked: field.stacked, control: func(ctx *n.Context) {
		owner := n.Column(ctx).TabStop(false).MinWidth(0).Gap(4)
		if width < 640 || field.stacked {
			owner.FillWidth()
		} else {
			owner.Width(288)
		}
		draft := n.Local(owner, "draft", func() string { return field.value })
		baseline := n.Local(owner, "baseline", func() string { return field.value })
		if *baseline != field.value {
			if *draft == *baseline || strings.TrimSpace(*draft) == field.value {
				*draft = field.value
			}
			*baseline = field.value
		}
		owner.Children(func() {
			next := strings.TrimSpace(*draft)
			valid := (!field.required || next != "") && (field.validate == nil || field.validate(next))
			options := u.FieldOptions{Label: field.label, Placeholder: field.placeholder, Invalid: !valid}
			var input n.Element
			if field.multiline {
				input = d.theme.Textarea(ctx, draft, options)
			} else {
				input = d.theme.Input(ctx, draft, options)
			}
			if input.Shortcut(0, n.KeyEscape) {
				*draft = field.value
				owner.Focus()
			} else if input.FocusLeft() || !field.multiline && input.Submitted() {
				if valid && next != field.value {
					key := field.key
					var value any = next
					switch field.key {
					case "name":
						key = "displayName"
					case "binary":
						key = "binaryPath"
					case "terminalLaunchArgs":
						value = parseTerminalArguments(next)
					case "launchArgs":
						args := []string{}
						for _, line := range strings.Split(next, "\n") {
							if line = strings.TrimSpace(line); line != "" {
								args = append(args, line)
							}
						}
						value = args
					}
					if field.nullable && next == "" {
						value = nil
					}
					d.saveProviderConfig(config.InstanceID, key, value)
				}
				if !field.multiline && input.Submitted() {
					owner.Focus()
				}
			}
			if !valid {
				d.theme.FieldError(ctx, d.tr.SettingsProvidersInvalidValue())
			}
			if field.key == "terminalLaunchArgs" {
				args := parseTerminalArguments(next)
				if args == nil {
					args = parseTerminalArguments(field.value)
				}
				binary := config.BinaryPath
				if binary == "" {
					binary = config.Kind
				}
				d.terminalCommandPreview(ctx, binary, args, field.additions)
			}
		})
	}}, width)
}

// terminalCommandPreview shows the whole command a Terminal runs: the
// arguments being edited, and what Hearth adds around them in muted text.
func (d *desktop) terminalCommandPreview(ctx *n.Context, binary string, args []string, additions []c.TerminalLaunchAddition) {
	if len(additions) == 0 {
		return
	}
	t := d.theme
	own, added := t.Tokens.Color("foreground"), t.Tokens.Color("muted-foreground")
	var spans []n.Span
	piece := func(text string, color n.Color) {
		if len(spans) > 0 {
			spans = append(spans, n.Span{Text: " "})
		}
		spans = append(spans, n.Span{Text: text, Color: color})
	}
	hearth := func(placement string) {
		for _, addition := range additions {
			if addition.Placement != placement {
				continue
			}
			if addition.Optional {
				piece("["+addition.Text+"]", added)
			} else {
				piece(addition.Text, added)
			}
		}
	}
	hearth("env")
	piece(formatTerminalArguments([]string{binary}), own)
	hearth("prefix")
	if len(args) > 0 {
		piece(formatTerminalArguments(args), own)
	}
	hearth("arg")
	var text strings.Builder
	for _, span := range spans {
		text.WriteString(span.Text)
	}
	// A little apart from the field it previews.
	n.Column(ctx.Key("command")).FillWidth().MinWidth(0).Padding(8, 0, 0, 0).Children(func() {
		d.terminalCommandBlock(ctx, spans, text.String())
	})
}

func (d *desktop) terminalCommandBlock(ctx *n.Context, spans []n.Span, command string) {
	t, tr := d.theme, d.tr
	block := u.CodeBlock(ctx, t.Tokens.Color("sunken"), u.RadiusLG)
	copied := n.Local(block, "copied", func() time.Time { return time.Time{} })
	block.Children(func() {
		u.CodeBlockHeader(ctx).Children(func() {
			n.Text(ctx, tr.SettingsProvidersTerminalCommand()).Grow(1).MinWidth(0).SingleLine().FontWeight(500).Unselectable()
			label, icon := tr.SettingsProvidersTerminalCommandCopy(), "Copy01Icon"
			if ctx.Now().Before(*copied) {
				label, icon = tr.SettingsProvidersTerminalCommandCopied(), "Tick02Icon"
			}
			if t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true) }}), label).Clicked() {
				if err := mygo.Clipboard.Write(transfer.TextData(command)); err != nil {
					d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.copy"), u.ToastOptions{})
				} else {
					*copied = ctx.Now().Add(1600 * time.Millisecond)
					time.AfterFunc(1600*time.Millisecond, func() {
						mygo.RunOnMain(func() {
							if d.window != nil {
								d.window.Invalidate()
							}
						})
					})
				}
			}
		})
		u.CodeBlockBody(n.RichText(ctx, spans...)).MinWidth(0).Font(t.CodeFont).FontSize(t.CodeFontSize).LineHeight(1.5).Selectable()
	})
}

var providerEnvironmentIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// providerEnvironmentEdits keeps every variable as it is, except the one
// named skip, which is left out.
func providerEnvironmentEdits(variables []c.ProviderEnvironmentVariableView, skip string) []c.ProviderEnvironmentVariableEdit {
	edits := []c.ProviderEnvironmentVariableEdit{}
	for _, variable := range variables {
		if variable.Name != skip {
			edits = append(edits, c.ProviderEnvironmentVariableEdit{Name: variable.Name, Sensitive: variable.Sensitive})
		}
	}
	return edits
}

func (d *desktop) providerEnvironmentSettings(ctx *n.Context, config c.ProviderSettingsConfig, card *providerSettingsCard, width float32) {
	t, tr := d.theme, d.tr
	d.settingRow(ctx, settingRow{id: "provider-" + config.InstanceID + "-environment", label: tr.SettingsProvidersEnvironment(), description: tr.SettingsProvidersEnvironmentDescription(), control: func(ctx *n.Context) {
		fields := n.Column(ctx).MinWidth(0).Gap(8)
		if width < 640 {
			fields.FillWidth()
		} else {
			fields.Width(360)
		}
		code := func(text string, color n.Color) {
			n.Text(ctx, text).Grow(1).Width(0).MinWidth(0).SingleLine().Font(t.CodeFont).FontSize(t.CodeFontSize).TextColor(color)
		}
		fields.Children(func() {
			for _, variable := range config.EnvironmentVariables {
				n.Row(ctx.Key(variable.Name)).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
					code(variable.Name, t.Tokens.Color("foreground"))
					if variable.Sensitive {
						code("••••••••", t.Tokens.Color("muted-foreground"))
					} else {
						code(variable.Value, t.Tokens.Color("muted-foreground"))
					}
					label := tr.CommonDelete()
					button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: card.saving, Children: func() {
						n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(16, 16).AccessHidden(true)
					}})
					if t.Tooltip(ctx, button, label).Clicked() {
						d.saveProviderConfig(config.InstanceID, "environmentVariables", providerEnvironmentEdits(config.EnvironmentVariables, variable.Name))
					}
				})
			}
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
				name := strings.TrimSpace(card.envName)
				valid := providerEnvironmentIdentifier.MatchString(name)
				submit := false
				n.Box(ctx).Grow(1).Width(0).MinWidth(0).Children(func() {
					label := tr.SettingsProvidersVariableName()
					submit = t.Input(ctx, &card.envName, u.FieldOptions{Label: label, Placeholder: label}).Submitted()
				})
				n.Box(ctx).Grow(1).Width(0).MinWidth(0).Children(func() {
					label := tr.SettingsProvidersVariableValue()
					input := t.Input(ctx, &card.envValue, u.FieldOptions{Label: label, Placeholder: label})
					if !card.envPlain {
						input.Password()
					}
					submit = input.Submitted() || submit
				})
				sensitive := tr.SettingsProvidersVariableSensitive()
				toggle := d.settingButton(ctx, u.ButtonOptions{Label: sensitive, Variant: u.ButtonToggle, Selected: !card.envPlain, Size: "icon", Children: func() {
					n.Icon(ctx, icons.Get("SquareLock01Icon", false)).Size(16, 16).AccessHidden(true)
				}})
				if t.Tooltip(ctx, toggle, sensitive).Clicked() {
					card.envPlain = !card.envPlain
				}
				label := tr.CommonAdd()
				button := d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "icon", Disabled: !valid || card.saving, Children: func() {
					n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true)
				}})
				if (t.Tooltip(ctx, button, label).Clicked() || submit) && valid && !card.saving {
					value := card.envValue
					edits := append(providerEnvironmentEdits(config.EnvironmentVariables, name), c.ProviderEnvironmentVariableEdit{Name: name, Value: &value, Sensitive: !card.envPlain})
					d.saveProviderConfig(config.InstanceID, "environmentVariables", edits)
					card.envName, card.envValue, card.envPlain = "", "", false
				}
			})
		})
	}}, width)
}

// The Settings field edits argv. It never expands shell expressions.
func formatTerminalArguments(args []string) string {
	formatted := make([]string, 0, len(args))
	escape := strings.NewReplacer("\\", "\\\\", "\"", "\\\"")
	for _, arg := range args {
		if strings.ContainsAny(arg, "'\"\\") || strings.IndexFunc(arg, unicode.IsSpace) >= 0 {
			arg = "\"" + escape.Replace(arg) + "\""
		}
		formatted = append(formatted, arg)
	}
	return strings.Join(formatted, " ")
}

func parseTerminalArguments(text string) []string {
	args := []string{}
	var value strings.Builder
	var quote rune
	started := false
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == 0:
			return nil
		case r == '\\' && quote == '"' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\'):
			i++
			value.WriteRune(runes[i])
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				value.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, started = r, true
		case unicode.IsSpace(r):
			if !started {
				continue
			}
			if value.Len() == 0 {
				return nil
			}
			args = append(args, value.String())
			value.Reset()
			started = false
		default:
			started = true
			value.WriteRune(r)
		}
	}
	if quote != 0 || started && value.Len() == 0 {
		return nil
	}
	if started {
		args = append(args, value.String())
	}
	return args
}

func (d *desktop) providerDeleteControl(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Padding(12, 16).Justify(n.End).Children(func() {
		if t.Button(ctx, u.ButtonOptions{
			Label: tr.CommonDelete(), Variant: u.ButtonDestructive, Disabled: card.saving || card.deleting,
			Children: func() {
				n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.CommonDelete())
			},
		}).Clicked() {
			card.deleteOpen, card.err = true, nil
		}
	})
	options := u.AlertDialogOptions{
		Title: tr.SettingsProvidersDeleteTitle(), Description: tr.SettingsProvidersDeleteDescription(entry.Config.DisplayName),
		AllowDismiss: func(u.DialogDismissReason) bool { return !card.deleting },
	}
	t.AlertDialogContent(ctx, &card.deleteDialog, &card.deleteOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		if card.err != nil {
			t.FieldError(ctx, tr.UserError(card.err, "userErrors.settings"))
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &card.deleteOpen, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: card.deleting})
			if t.AlertDialogAction(ctx, &card.deleteOpen, options, u.ButtonOptions{Label: tr.CommonDelete(), Variant: u.ButtonDestructive, Disabled: card.deleting || card.saving}, true).Clicked() {
				card.deleting = true
				d.runCloseWork(func() {
					result, err := d.client.DeleteProviderSettings(context.Background(), entry.Config.InstanceID)
					mygo.RunOnMain(func() {
						card.deleting, card.err = false, err
						if err == nil {
							card.deleteOpen = false
							d.settings.providers.selected = ""
							d.settings.providers.settings = result.Settings
							d.loadSidebarProviderUpdates(context.Background())
						}
						d.window.Invalidate()
					})
				})
			}
		})
	})
}
