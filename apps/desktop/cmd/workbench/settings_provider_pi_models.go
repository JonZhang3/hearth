package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// piModelsSettings holds a Pi instance's models.json as last read, and the
// open Provider editor.
type piModelsSettings struct {
	document *c.PiModelsDocument
	loading  bool
	stale    bool
	err      string
	editor   piModelsEditor
}

// piModelsEditor edits one Provider. It finds that Provider by editID and
// saves against revision, the file content it opened on, so a change made
// elsewhere in the meantime is reported instead of overwritten.
type piModelsEditor struct {
	dialog, confirmDialog    u.DialogState
	open, confirming, saving bool
	index                    int
	editID, revision         string
	rebase                   bool
	preset                   string
	id, name, api, baseURL   string
	keepName, keepAPI        string
	apiKey                   mcpEditorField
	requireBaseURL           bool
	models                   []piModelsRow
	raw                      json.RawMessage
	serial                   int
	err                      string
	testing                  bool
	test                     *c.PiModelsTestResult
	testErr                  string
	run                      int
	others                   []string
	showErrors               bool
}

type piModelsRow struct {
	key                          int
	id, name, context, maxTokens string
	contextUnit, maxTokensUnit   string
	reasoning, images            bool
	raw                          json.RawMessage
}

type piModelsPreset struct {
	value, api, baseURL, apiKey string
}

// Local servers ignore the key, but Pi lists a model only when its Provider
// has one.
var piModelsPresets = []piModelsPreset{
	{value: "openai", api: "openai-completions"},
	{value: "anthropic", api: "anthropic-messages"},
	{value: "ollama", api: "openai-completions", baseURL: "http://localhost:11434/v1", apiKey: "ollama"},
	{value: "lmstudio", api: "openai-completions", baseURL: "http://localhost:1234/v1", apiKey: "lm-studio"},
	{value: "vllm", api: "openai-completions", baseURL: "http://localhost:8000/v1", apiKey: "vllm"},
	{value: "builtin"},
}

var piModelsAPIs = []string{"openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai"}

func (d *desktop) loadPiModels(instance string, card *providerSettingsCard) {
	s := &card.piModels
	if s.loading {
		return
	}
	s.loading, s.stale = true, false
	go func() {
		document, err := d.client.GetPiModels(context.Background(), instance)
		mygo.RunOnMain(func() {
			s.loading = false
			if err != nil {
				s.err = d.piModelsError(err)
			} else {
				s.document, s.err = document, ""
				// After a conflict the open form saves onto the file as now read.
				if e := &s.editor; e.open && e.rebase {
					e.rebase, e.revision, e.others = false, document.Revision, piModelsOtherIDs(document, e.editID)
				}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) piModelsError(err error) string {
	var typed *c.RuntimeError
	if errors.As(err, &typed) {
		switch typed.Code {
		case "PI_MODELS_CONFLICT":
			return d.tr.SettingsProvidersPiModelsConflict()
		case "PI_MODELS_RELATIVE_AGENT_DIR":
			return d.tr.SettingsProvidersPiModelsRelativeAgentDir()
		case "PI_MODELS_UNREADABLE":
			path, _ := typed.Details["path"].(string)
			return d.tr.SettingsProvidersPiModelsUnreadable(path)
		}
	}
	return d.tr.UserError(err, "userErrors.settings")
}

func (d *desktop) settingsPiModels(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard) {
	t, tr := d.theme, d.tr
	instance := entry.Config.InstanceID
	s := &card.piModels
	if (s.document == nil && s.err == "" || s.stale) && !s.loading {
		d.loadPiModels(instance, card)
	}
	d.providerSettingsSection(ctx, tr.SettingsProvidersPiModelsTitle(), func() {
		if s.err != "" {
			n.Box(ctx).FillWidth().Padding(12, 16).Children(func() { t.FieldError(ctx, s.err) })
			d.providerSettingsDivider(ctx.Key("error-edge"))
		}
		if s.document != nil {
			for i, provider := range s.document.Providers {
				d.piModelsProviderRow(ctx.Key(provider.ID), card, i, provider)
				d.providerSettingsDivider(ctx.Key(provider.ID + "-edge"))
			}
		}
		label := tr.SettingsProvidersPiModelsAdd()
		if d.piModelsListRow(ctx.Key("add"), label, 44, s.document == nil || s.editor.saving, func() {
			muted := t.Tokens.Color("muted-foreground")
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).Shrink(0).TextColor(muted).AccessHidden(true)
			n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine().TextColor(muted)
		}) {
			d.openPiModelsEditor(card, -1)
		}
	})
	d.piModelsEditorDialog(ctx, instance, card)
}

func (d *desktop) piModelsProviderRow(ctx *n.Context, card *providerSettingsCard, index int, provider c.PiModelsProvider) {
	t, tr := d.theme, d.tr
	title := provider.ID
	if provider.Name != "" {
		title = provider.Name
	}
	detail := provider.BaseURL
	if detail == "" {
		detail = tr.SettingsProvidersPiModelsBuiltin()
	}
	if len(provider.Models) > 0 {
		detail += " · " + tr.SettingsProvidersPiModelsModelCount(len(provider.Models))
	}
	if d.piModelsListRow(ctx, tr.SettingsProvidersPiModelsEditTitle(title), 60, false, func() {
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, title).MinWidth(0).SingleLine().FontWeight(500)
			n.Text(ctx, detail).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
		})
		n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
	}) {
		d.openPiModelsEditor(card, index)
	}
}

// piModelsListRow is a full-width row of the panel, filled on hover from
// edge to edge like the Agent list.
func (d *desktop) piModelsListRow(ctx *n.Context, label string, height float32, disabled bool, content func()) bool {
	t := d.theme
	row := n.Row(ctx).FillWidth().MinWidth(0).MinHeight(height).Padding(10, 16).Gap(12).AlignItems(n.Center).
		Role(n.RoleButton).Label(label).Focusable().Disabled(disabled).Cursor(t.ActionCursor(disabled))
	if !disabled && row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	row.Children(content)
	return !disabled && (row.Clicked() || row.Focused() && (row.Shortcut(0, n.KeyEnter) || row.Shortcut(0, n.KeySpace)))
}

func (d *desktop) openPiModelsEditor(card *providerSettingsCard, index int) {
	e := &card.piModels.editor
	document := card.piModels.document
	*e = piModelsEditor{open: true, index: index, revision: document.Revision, serial: e.serial, run: e.run + 1, preset: "openai", api: piModelsAPIs[0], requireBaseURL: true}
	if index >= 0 {
		e.editID = document.Providers[index].ID
	}
	e.others = piModelsOtherIDs(document, e.editID)
	if index < 0 {
		return
	}
	provider := document.Providers[index]
	e.id, e.name, e.api, e.baseURL, e.apiKey.value, e.raw = provider.ID, provider.Name, provider.API, provider.BaseURL, provider.APIKey, provider.Raw
	e.keepName, e.keepAPI = provider.Name, provider.API
	e.preset = ""
	e.requireBaseURL = provider.BaseURL != ""
	if provider.BaseURL == "" && len(provider.Models) == 0 {
		e.preset = "builtin"
	}
	for _, model := range provider.Models {
		e.serial++
		row := piModelsRow{key: e.serial, id: model.ID, name: model.Name, reasoning: model.Reasoning, images: model.Images, raw: model.Raw}
		row.context, row.contextUnit = piModelsTokenParts(model.ContextWindow)
		row.maxTokens, row.maxTokensUnit = piModelsTokenParts(model.MaxTokens)
		e.models = append(e.models, row)
	}
}

// piModelsTokenUnits are the magnitudes token limits are written in.
var piModelsTokenUnits = []struct {
	value      string
	multiplier float64
}{{"K", 1e3}, {"M", 1e6}, {"tokens", 1}}

// piModelsTokenParts writes a token count in the largest unit that keeps it
// whole, as 200000 becomes 200 K.
func piModelsTokenParts(value int) (string, string) {
	if value <= 0 {
		return "", "K"
	}
	for _, unit := range []struct {
		value      string
		multiplier int
	}{{"M", 1e6}, {"K", 1e3}} {
		if value%unit.multiplier == 0 {
			return strconv.Itoa(value / unit.multiplier), unit.value
		}
	}
	return strconv.Itoa(value), "tokens"
}

// piModelsTokens reads a token count; an empty field leaves Pi's default.
func piModelsTokens(text, unit string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}
	for _, candidate := range piModelsTokenUnits {
		if candidate.value == unit {
			number *= candidate.multiplier
		}
	}
	// 4.1 M is 4099999.9999999995 in floating point.
	whole := math.Round(number)
	if whole < 1 || whole > math.MaxInt32 || math.Abs(number-whole) > 1e-6 {
		return 0, false
	}
	return int(whole), true
}

// piModelsNumberText keeps the digits and one decimal point of typed text.
func piModelsNumberText(text string) string {
	var out strings.Builder
	point := false
	for _, r := range text {
		switch {
		case r >= '0' && r <= '9':
			out.WriteRune(r)
		case r == '.' && !point:
			point = true
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (e *piModelsEditor) applyPreset(value string) {
	for _, preset := range piModelsPresets {
		if preset.value != value {
			continue
		}
		e.preset = value
		if preset.api != "" {
			e.api = preset.api
		}
		e.baseURL = preset.baseURL
		if e.apiKey.value == "" || slices.ContainsFunc(piModelsPresets, func(p piModelsPreset) bool { return p.apiKey != "" && p.apiKey == e.apiKey.value }) {
			e.apiKey.value = preset.apiKey
		}
	}
}

func (d *desktop) piModelsEditorDialog(ctx *n.Context, instance string, card *providerSettingsCard) {
	e, t, tr := &card.piModels.editor, d.theme, d.tr
	title := tr.SettingsProvidersPiModelsAdd()
	if e.index >= 0 {
		title = tr.SettingsProvidersPiModelsEditTitle(e.id)
	}
	t.DialogContent(ctx.Key("pi-models-dialog"), &e.dialog, &e.open, u.DialogOptions{
		Title: title, CloseLabel: tr.CommonCancel(), Width: 576, FlushBody: true,
		HideCloseButton: e.saving, AllowDismiss: func(u.DialogDismissReason) bool { return !e.saving },
	}, func(panel n.Element) {
		width, height := ctx.Size()
		panel.MaxHeight(height * .85).Children(func() {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, title)
			})
			t.DialogScrollBody(ctx.Key("pi-models-form"), u.DialogScrollBodyOptions{}).Children(func() {
				n.Column(ctx).FillWidth().Gap(16).PaddingX(20).Children(func() {
					var problems map[string]string
					if e.showErrors {
						_, problems = d.piModelsEditorProvider(e)
					}
					d.piModelsEditorFields(ctx, e, problems)
					d.piModelsTestStatus(ctx.Key("test-status"), e)
					if e.err != "" {
						t.FieldError(ctx, e.err)
					}
				})
			})
			t.DialogFooter(ctx).Children(func() {
				leading := n.Row(ctx.Key("leading")).Gap(8).AlignItems(n.Center)
				leading.Children(func() {
					label := tr.SettingsProvidersPiModelsTest()
					if e.testing {
						label = tr.SettingsProvidersPiModelsTesting()
					}
					test := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: e.testing || e.saving, Children: func() {
						n.Text(ctx, label).SingleLine()
						if e.testing {
							t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
						}
					}}).Busy(e.testing)
					if test.Clicked() {
						d.testPiModelsEditor(instance, card)
					}
					if e.index >= 0 {
						if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProvidersPiModelsRemove(), Variant: u.ButtonDestructiveGhost, Disabled: e.saving}).Clicked() {
							e.confirming = true
						}
					}
				})
				if width >= 640 {
					n.Box(ctx).Grow(1).AccessHidden(true)
				} else {
					leading.AlignSelf(n.Start)
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonGhost, Disabled: e.saving}).Clicked() {
					e.open = false
				}
				label := tr.CommonSave()
				if e.saving {
					label = tr.SettingsProvidersPiModelsSaving()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: e.saving}).Clicked() {
					d.submitPiModelsEditor(instance, card, false)
				}
			})
		})
	})
	options := u.AlertDialogOptions{Title: tr.SettingsProvidersPiModelsRemoveTitle(e.id), Description: tr.SettingsProvidersPiModelsRemoveDescription(), AllowDismiss: func(u.DialogDismissReason) bool { return !e.saving }}
	t.AlertDialogContent(ctx.Key("pi-models-remove"), &e.confirmDialog, &e.confirming, options, func(panel n.Element) {
		panel.Children(func() {
			t.AlertDialogHeader(ctx, options, nil, func() {
				t.AlertDialogTitle(ctx, options.Title)
				t.AlertDialogDescription(ctx, options.Description)
			})
			t.AlertDialogFooter(ctx, options).Children(func() {
				t.AlertDialogCancel(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: e.saving})
				if t.AlertDialogAction(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.CommonDelete(), Variant: u.ButtonDestructive, Disabled: e.saving}, true).Clicked() {
					d.submitPiModelsEditor(instance, card, true)
				}
			})
		})
	})
}

// piModelsTestStatus reports the last connection test of the open form.
func (d *desktop) piModelsTestStatus(ctx *n.Context, e *piModelsEditor) {
	t, tr := d.theme, d.tr
	if e.test == nil && e.testErr == "" {
		return
	}
	if e.test != nil && e.test.OK {
		seconds := strconv.FormatFloat(float64(e.test.DurationMs)/1000, 'f', 1, 64)
		t.Alert(ctx, u.AlertOptions{Icon: func() {
			n.Icon(ctx, icons.Get("CheckmarkCircle02Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("success"))
		}, Content: func() {
			t.AlertTitle(ctx, tr.SettingsProvidersPiModelsTestOkTitle())
			t.AlertDescription(ctx, u.AlertDefault, tr.SettingsProvidersPiModelsTestOk(e.test.Model, seconds)).FontFeatures("tnum")
		}}).Role(n.RoleStatus)
		return
	}
	title, detail := tr.SettingsProvidersPiModelsTestFailedTitle(), e.testErr
	if e.test != nil {
		if e.test.Model != "" {
			title = tr.SettingsProvidersPiModelsTestFailed(e.test.Model)
		}
		switch e.test.Reason {
		case "timeout":
			detail = tr.SettingsProvidersPiModelsTestTimeout()
		case "no_model":
			detail = tr.SettingsProvidersPiModelsTestNoModel()
		default:
			var status string
			status, detail = piModelsFailureParts(e.test.Message)
			if status != "" {
				title += " · " + status
			}
		}
	}
	t.Alert(ctx, u.AlertOptions{Variant: u.AlertDestructive, Icon: func() {
		n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(16, 16)
	}, Content: func() {
		t.AlertTitle(ctx, title).FontFeatures("tnum")
		if detail != "" {
			t.AlertDescription(ctx, u.AlertDestructive, detail).Wrap().Selectable()
		}
	}})
}

var piModelsHTTPFailure = regexp.MustCompile(`(?s)^(\d{3})\s*:?\s*(.*)$`)

// piModelsFailureParts splits Pi's error, such as `404 {"error":{...}}`, into
// the HTTP status and the message the server gave.
func piModelsFailureParts(message string) (string, string) {
	message = strings.TrimSpace(message)
	match := piModelsHTTPFailure.FindStringSubmatch(message)
	if match == nil {
		return "", message
	}
	status, body := match[1], strings.TrimSpace(match[2])
	var payload struct {
		Message string
		Error   json.RawMessage
	}
	if json.Unmarshal([]byte(body), &payload) == nil {
		var nested struct{ Message string }
		var text string
		switch {
		case json.Unmarshal(payload.Error, &nested) == nil && nested.Message != "":
			return status, nested.Message
		case json.Unmarshal(payload.Error, &text) == nil && text != "":
			return status, text
		case payload.Message != "":
			return status, payload.Message
		}
	}
	return status, body
}

// testPiModelsEditor tests the form as it stands, without saving it. A result
// for a form that was closed or reopened since is dropped.
func (d *desktop) testPiModelsEditor(instance string, card *providerSettingsCard) {
	s, e := &card.piModels, &card.piModels.editor
	if s.document == nil || e.testing {
		return
	}
	provider, problems := d.piModelsEditorProvider(e)
	if len(problems) > 0 {
		e.showErrors = true
		return
	}
	e.testing, e.test, e.testErr, e.err = true, nil, "", ""
	run := e.run
	go func() {
		result, err := d.client.TestPiModels(context.Background(), instance, provider)
		mygo.RunOnMain(func() {
			if e.run != run {
				return
			}
			e.testing, e.test = false, result
			if err != nil {
				e.testErr = d.piModelsError(err)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) piModelsEditorFields(ctx *n.Context, e *piModelsEditor, problems map[string]string) {
	t, tr := d.theme, d.tr
	if e.index < 0 {
		labels := map[string]string{"openai": tr.SettingsProvidersPiModelsPresetOpenAI(), "anthropic": tr.SettingsProvidersPiModelsPresetAnthropic(), "ollama": "Ollama", "lmstudio": "LM Studio", "vllm": "vLLM", "builtin": tr.SettingsProvidersPiModelsPresetBuiltin()}
		options := make([]u.SelectOption, 0, len(piModelsPresets))
		for _, preset := range piModelsPresets {
			options = append(options, u.SelectOption{Value: preset.value, Label: labels[preset.value], SeparatorBefore: preset.value == "builtin"})
		}
		preset := e.preset
		t.Field(ctx.Key("preset"), u.FieldLayoutOptions{}).Children(func() {
			t.FieldLabel(ctx, tr.SettingsProvidersPiModelsPreset(), u.LabelOptions{})
			t.SelectChoice(ctx, &preset, tr.SettingsProvidersPiModelsPreset(), e.saving, options)
		})
		if preset != e.preset {
			e.applyPreset(preset)
		}
	}
	builtin := e.preset == "builtin"
	placeholder := "my-gateway"
	if builtin {
		placeholder = "deepseek"
	}
	d.piModelsInput(ctx.Key("id"), tr.SettingsProvidersPiModelsProviderId(), placeholder, &e.id, problems["id"], e.saving)
	if !builtin {
		d.piModelsInput(ctx.Key("name"), tr.SettingsProvidersPiModelsName(), "", &e.name, "", e.saving)
		options := []u.SelectOption{}
		for _, api := range piModelsAPIs {
			options = append(options, u.SelectOption{Value: api, Label: api})
		}
		if e.api != "" && !slices.Contains(piModelsAPIs, e.api) {
			options = append(options, u.SelectOption{Value: e.api, Label: e.api})
		}
		t.Field(ctx.Key("api"), u.FieldLayoutOptions{}).Children(func() {
			t.FieldLabel(ctx, tr.SettingsProvidersPiModelsApi(), u.LabelOptions{})
			t.SelectChoice(ctx, &e.api, tr.SettingsProvidersPiModelsApi(), e.saving, options)
		})
		d.piModelsInput(ctx.Key("base-url"), tr.SettingsProvidersPiModelsBaseUrl(), piModelsBaseURLPlaceholder(e.api), &e.baseURL, problems["baseUrl"], e.saving)
		if e.api == "anthropic-messages" && strings.HasSuffix(strings.TrimRight(strings.TrimSpace(e.baseURL), "/"), "/v1") {
			t.FieldDescription(ctx.Key("base-url-version"), tr.SettingsProvidersPiModelsAnthropicVersionPath())
		}
	}
	t.Field(ctx.Key("api-key"), u.FieldLayoutOptions{}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsProvidersPiModelsApiKey(), u.LabelOptions{})
		// The secret input grows inside a row, as in the MCP key-value lists.
		n.Row(ctx).FillWidth().MinWidth(0).Children(func() {
			d.mcpSecretValue(ctx, &e.apiKey, u.FieldOptions{Label: tr.SettingsProvidersPiModelsApiKey(), Disabled: e.saving}, e.open)
		})
	})
	if !builtin {
		d.piModelsEditorModels(ctx.Key("models"), e, problems)
	}
}

// piModelsBaseURLPlaceholder shows where each API expects its version path:
// Pi appends /v1 for Anthropic and nothing for the others.
func piModelsBaseURLPlaceholder(api string) string {
	switch api {
	case "anthropic-messages":
		return "https://api.example.com"
	case "google-generative-ai":
		return "https://api.example.com/v1beta"
	}
	return "https://api.example.com/v1"
}

func (d *desktop) piModelsInput(ctx *n.Context, label, placeholder string, value *string, problem string, disabled bool) {
	t := d.theme
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problem != ""}).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		t.Input(ctx, value, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: disabled, Invalid: problem != ""})
		if problem != "" {
			t.FieldError(ctx, problem)
		}
	})
}

// piModelsCell is one input of a model row with its error under it.
func (d *desktop) piModelsCell(ctx *n.Context, problem string, input func(invalid bool)) {
	n.Column(ctx).Grow(1).Width(0).MinWidth(0).Gap(6).Children(func() {
		input(problem != "")
		if problem != "" {
			d.theme.FieldError(ctx, problem)
		}
	})
}

// piModelsTokenInput takes a token limit as a number and a unit.
func (d *desktop) piModelsTokenInput(ctx *n.Context, label string, value, unit *string, problem string, disabled bool) {
	t, tr := d.theme, d.tr
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problem != ""}).Grow(1).Width(0).MinWidth(0).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		t.InputGroup(ctx, u.InputGroupOptions{Label: label, Invalid: problem != "", Disabled: disabled}, func(group *u.InputGroupContent) {
			input := group.Input(value, u.FieldOptions{Label: label, Placeholder: "128"}).FontFeatures("tnum")
			if input.Changed() {
				if filtered := piModelsNumberText(*value); filtered != *value {
					*value = filtered
					d.window.Invalidate()
				}
			}
			group.Addon(u.InlineEnd, func() {
				options := make([]u.SelectOption, 0, len(piModelsTokenUnits))
				for _, candidate := range piModelsTokenUnits {
					text := candidate.value
					if text == "tokens" {
						text = tr.SettingsProvidersPiModelsUnitTokens()
					}
					options = append(options, u.SelectOption{Value: candidate.value, Label: text})
				}
				t.SelectChoiceWithOptions(ctx, unit, options, u.SelectChoiceOptions{Label: label + " " + tr.SettingsProvidersPiModelsUnit(), Disabled: disabled, Small: true, Ghost: true, AlignEnd: true})
			}).PaddingY(0).PaddingEnd(4)
		})
		if problem != "" {
			t.FieldError(ctx, problem)
		}
	})
}

func (d *desktop) piModelsEditorModels(ctx *n.Context, e *piModelsEditor, problems map[string]string) {
	t, tr := d.theme, d.tr
	remove := 0
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problems["models"] != ""}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsProvidersPiModelsModels(), u.LabelOptions{})
		if problem := problems["models"]; problem != "" {
			t.FieldError(ctx, problem)
		}
		for i := range e.models {
			m := &e.models[i]
			key := "model:" + strconv.Itoa(m.key) + ":"
			row := ctx.Key(strconv.Itoa(m.key))
			n.Column(row).FillWidth().MinWidth(0).Gap(12).Padding(12).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Children(func() {
				n.Row(row.Key("names")).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Start).Children(func() {
					d.piModelsCell(row.Key("id"), problems[key+"id"], func(invalid bool) {
						t.Input(row, &m.id, u.FieldOptions{Label: tr.SettingsProvidersPiModelsModelId(), Placeholder: tr.SettingsProvidersPiModelsModelId(), Disabled: e.saving, Invalid: invalid})
					})
					d.piModelsCell(row.Key("name"), "", func(bool) {
						t.Input(row, &m.name, u.FieldOptions{Label: tr.SettingsProvidersPiModelsModelName(), Placeholder: tr.SettingsProvidersPiModelsModelName(), Disabled: e.saving})
					})
					if d.mcpButton(row, tr.SettingsProvidersPiModelsRemoveModel(), "Delete02Icon", u.ButtonGhost, e.saving, true).Clicked() {
						remove = m.key
					}
				})
				n.Row(row.Key("limits")).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Start).Children(func() {
					d.piModelsTokenInput(row.Key("context"), tr.SettingsProvidersPiModelsContextWindow(), &m.context, &m.contextUnit, problems[key+"context"], e.saving)
					d.piModelsTokenInput(row.Key("max-tokens"), tr.SettingsProvidersPiModelsMaxTokens(), &m.maxTokens, &m.maxTokensUnit, problems[key+"maxTokens"], e.saving)
				})
				n.Row(row.Key("flags")).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Center).Children(func() {
					n.Row(row).AlignItems(n.Center).Gap(8).Children(func() {
						t.Switch(row, &m.reasoning, u.SwitchOptions{Label: tr.SettingsProvidersPiModelsReasoning(), Disabled: e.saving})
						n.Text(row, tr.SettingsProvidersPiModelsReasoning()).AccessHidden(true)
					})
					n.Row(row).AlignItems(n.Center).Gap(8).Children(func() {
						t.Switch(row, &m.images, u.SwitchOptions{Label: tr.SettingsProvidersPiModelsImages(), Disabled: e.saving})
						n.Text(row, tr.SettingsProvidersPiModelsImages()).AccessHidden(true)
					})
				})
			})
		}
		if d.mcpButton(ctx, tr.SettingsProvidersPiModelsAddModel(), "Add01Icon", u.ButtonSecondary, e.saving, false).AlignSelf(n.Start).Clicked() {
			e.serial++
			e.models = append(e.models, piModelsRow{key: e.serial, contextUnit: "K", maxTokensUnit: "K"})
		}
	})
	if remove != 0 {
		e.models = slices.DeleteFunc(e.models, func(m piModelsRow) bool { return m.key == remove })
	}
}

// piModelsEditorProvider turns the form into a models.json entry. Problems
// are keyed by field: "id", "baseUrl", "models", and "model:<row>:<field>".
func (d *desktop) piModelsEditorProvider(e *piModelsEditor) (c.PiModelsProvider, map[string]string) {
	tr := d.tr
	problems := map[string]string{}
	provider := c.PiModelsProvider{ID: strings.TrimSpace(e.id), APIKey: strings.TrimSpace(e.apiKey.value), Raw: e.raw, Models: []c.PiModelsModel{}}
	switch {
	case !c.PiModelsProviderIDValid(provider.ID):
		problems["id"] = tr.SettingsProvidersPiModelsInvalidId()
	case slices.Contains(e.others, provider.ID):
		problems["id"] = tr.SettingsProvidersPiModelsDuplicateId()
	}
	if e.preset == "builtin" {
		// The form hides these, so an entry keeps what the file gave it.
		provider.Name, provider.API = e.keepName, e.keepAPI
		return provider, problems
	}
	provider.Name, provider.API, provider.BaseURL = strings.TrimSpace(e.name), e.api, strings.TrimSpace(e.baseURL)
	if provider.BaseURL != "" || e.requireBaseURL {
		if !c.PiModelsBaseURLValid(provider.BaseURL) {
			problems["baseUrl"] = tr.SettingsProvidersPiModelsInvalidBaseUrl()
		}
	}
	// An existing entry may only redirect a Provider Pi includes.
	if len(e.models) == 0 && provider.BaseURL != "" && e.index < 0 {
		problems["models"] = tr.SettingsProvidersPiModelsModelRequired()
	}
	seen := map[string]bool{}
	for _, row := range e.models {
		key := "model:" + strconv.Itoa(row.key) + ":"
		id := strings.TrimSpace(row.id)
		switch {
		case id == "":
			problems[key+"id"] = tr.SettingsProvidersPiModelsModelIdRequired()
		case seen[id]:
			problems[key+"id"] = tr.SettingsProvidersPiModelsModelIdDuplicate()
		}
		seen[id] = true
		model := c.PiModelsModel{ID: id, Name: strings.TrimSpace(row.name), Reasoning: row.reasoning, Images: row.images, Raw: row.raw}
		var ok bool
		if model.ContextWindow, ok = piModelsTokens(row.context, row.contextUnit); !ok {
			problems[key+"context"] = tr.SettingsProvidersPiModelsInvalidNumber()
		}
		if model.MaxTokens, ok = piModelsTokens(row.maxTokens, row.maxTokensUnit); !ok {
			problems[key+"maxTokens"] = tr.SettingsProvidersPiModelsInvalidNumber()
		}
		provider.Models = append(provider.Models, model)
	}
	return provider, problems
}

func (d *desktop) submitPiModelsEditor(instance string, card *providerSettingsCard, remove bool) {
	s, e := &card.piModels, &card.piModels.editor
	if s.document == nil || e.saving {
		return
	}
	var edited *c.PiModelsProvider
	if !remove {
		provider, problems := d.piModelsEditorProvider(e)
		if len(problems) > 0 {
			e.showErrors = true
			return
		}
		edited = &provider
	}
	editID := ""
	if e.index >= 0 {
		editID = e.editID
	}
	providers := piModelsSaveList(s.document.Providers, editID, edited)
	e.saving, e.err = true, ""
	revision, run := e.revision, e.run
	go func() {
		document, err := d.client.SavePiModels(context.Background(), instance, revision, providers)
		mygo.RunOnMain(func() {
			if e.run != run {
				return
			}
			e.saving, e.confirming = false, false
			var typed *c.RuntimeError
			switch {
			case err == nil:
				s.document, s.err = document, ""
				e.open = false
				d.refreshProviderSettings(instance)
			case errors.As(err, &typed) && typed.Code == "PI_MODELS_CONFLICT":
				// Keep what was typed; the next save applies it to the file as
				// read again.
				e.err, e.rebase = d.piModelsError(err), true
				d.loadPiModels(instance, card)
			default:
				e.err = d.piModelsError(err)
			}
			d.window.Invalidate()
		})
	}()
}

// piModelsSaveList is current with the Provider named editID replaced by
// edited, or removed when edited is nil. An empty editID adds edited. The
// Provider is found by ID, since the list may have been read again since the
// editor opened.
func piModelsSaveList(current []c.PiModelsProvider, editID string, edited *c.PiModelsProvider) []c.PiModelsProvider {
	providers := slices.Clone(current)
	at := -1
	if editID != "" {
		at = slices.IndexFunc(providers, func(p c.PiModelsProvider) bool { return p.ID == editID })
	}
	switch {
	case edited == nil && at >= 0:
		return slices.Delete(providers, at, at+1)
	case edited == nil:
		return providers
	case at >= 0:
		providers[at] = *edited
		return providers
	}
	return append(providers, *edited)
}

// piModelsOtherIDs lists the Provider IDs of document other than except.
func piModelsOtherIDs(document *c.PiModelsDocument, except string) []string {
	ids := []string{}
	for _, provider := range document.Providers {
		if provider.ID != except {
			ids = append(ids, provider.ID)
		}
	}
	return ids
}
