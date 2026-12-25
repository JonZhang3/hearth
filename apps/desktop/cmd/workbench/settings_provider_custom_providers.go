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

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// customProvidersSettings holds an Agent's custom Providers as last read, and
// the open Provider editor. backend reads and writes the Agent's own file.
type customProvidersSettings struct {
	instance string
	backend  customProvidersBackend
	document *customProvidersDocument
	loading  bool
	stale    bool
	err      string
	editor   customProvidersEditor
	// catalog lists the Providers the Agent includes, read once when a
	// built-in entry is first edited. A failed read leaves the ID typed.
	catalog                       []c.CustomProviderChoice
	catalogLoading, catalogFailed bool
	picker                        customProvidersPicker
}

// customProvidersPicker is the searchable list a built-in entry's Provider
// is chosen from.
type customProvidersPicker struct {
	open    bool
	popover u.MorphPopoverState
	command u.CommandState
	query   string
}

// customProvidersDocument is a read of an Agent's custom Providers. Revision
// names the file content it was read from. Locked holds, by Provider ID, why
// an entry cannot be edited in the app.
type customProvidersDocument struct {
	revision  string
	providers []c.CustomProvider
	locked    map[string]string
}

// customProvidersBackend is one Agent's custom Provider configuration: its
// file, the APIs and presets the form offers, and the copy that names it.
type customProvidersBackend struct {
	apis    []string
	presets []customProvidersPreset
	load    func(ctx context.Context) (*customProvidersDocument, error)
	// save replaces the Provider editID of current with edited, removes it
	// when edited is nil, or adds edited when editID is empty.
	save func(ctx context.Context, revision string, current []c.CustomProvider, editID string, edited *c.CustomProvider) (*customProvidersDocument, error)
	test func(ctx context.Context, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error)
	// conflict is the error code of a save over a file changed since the read.
	conflict string
	// errorText words an Agent-specific error; "" leaves the generic text.
	errorText          func(*c.RuntimeError) string
	baseURLPlaceholder func(api string) string
	// baseURLHint describes a base URL the API is likely to misread.
	baseURLHint                                 func(api, baseURL string) string
	removeDescription, testTimeout, testNoModel func() string
	// builtinProviders lists the Providers the Agent includes; nil leaves
	// a built-in entry's ID typed.
	builtinProviders func(ctx context.Context) ([]c.CustomProviderChoice, error)
	// pairedLimits requires a model's context window and max tokens together,
	// as OpenCode does.
	pairedLimits bool
}

// customProvidersEditor edits one Provider. It finds that Provider by editID and
// saves against revision, the file content it opened on, so a change made
// elsewhere in the meantime is reported instead of overwritten.
type customProvidersEditor struct {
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
	models                   []customProvidersRow
	raw                      json.RawMessage
	serial                   int
	err                      string
	testing                  bool
	test                     *c.ProviderConnectionTestResult
	testErr                  string
	run                      int
	others                   []string
	showErrors               bool
	// choose marks a built-in entry's ID as picked from the Agent's list.
	choose bool
	// pairedLimits is the backend's: both token limits or neither.
	pairedLimits bool
}

type customProvidersRow struct {
	key                          int
	id, name, context, maxTokens string
	contextUnit, maxTokensUnit   string
	reasoning, images            bool
	raw                          json.RawMessage
}

type customProvidersPreset struct {
	value, api, baseURL, apiKey string
}

func (d *desktop) loadCustomProviders(card *providerSettingsCard) {
	s := &card.customProviders
	if s.loading || s.backend.load == nil {
		return
	}
	s.loading, s.stale = true, false
	load := s.backend.load
	go func() {
		document, err := load(context.Background())
		mygo.RunOnMain(func() {
			s.loading = false
			if err != nil {
				s.err = d.customProvidersError(s.backend, err)
			} else {
				s.document, s.err = document, ""
				// After a conflict the open form saves onto the file as now read.
				if e := &s.editor; e.open && e.rebase {
					e.rebase, e.revision, e.others = false, document.revision, customProvidersOtherIDs(document, e.editID)
				}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) customProvidersError(backend customProvidersBackend, err error) string {
	var typed *c.RuntimeError
	if errors.As(err, &typed) {
		if backend.errorText != nil {
			if text := backend.errorText(typed); text != "" {
				return text
			}
		}
	}
	return d.tr.UserError(err, "userErrors.settings")
}

func (d *desktop) settingsCustomProviders(ctx *n.Context, entry c.ProviderSettingsEntry, card *providerSettingsCard) {
	t, tr := d.theme, d.tr
	instance := entry.Config.InstanceID
	s := &card.customProviders
	s.instance, s.backend = instance, d.customProvidersBackend(entry)
	if (s.document == nil && s.err == "" || s.stale) && !s.loading {
		d.loadCustomProviders(card)
	}
	d.providerSettingsSection(ctx, tr.SettingsProvidersCustomProvidersTitle(), func() {
		if s.err != "" {
			n.Box(ctx).FillWidth().Padding(12, 16).Children(func() { d.failureNotice(ctx, "", i18n.UserMessage{Text: s.err}) })
			d.providerSettingsDivider(ctx.Key("error-edge"))
		}
		if s.document != nil {
			// An entry without a name shows the name the Agent gives its ID.
			if s.backend.builtinProviders != nil && s.catalog == nil && !s.catalogLoading && !s.catalogFailed && slices.ContainsFunc(s.document.providers, func(p c.CustomProvider) bool { return p.Name == "" }) {
				d.loadCustomProvidersCatalog(s)
			}
			for i, provider := range s.document.providers {
				name := provider.Name
				if name == "" {
					name = customProvidersCatalogName(s.catalog, provider.ID)
				}
				d.customProvidersProviderRow(ctx.Key(provider.ID), card, i, provider, name, s.document.locked[provider.ID])
				d.providerSettingsDivider(ctx.Key(provider.ID + "-edge"))
			}
			if len(s.document.providers) == 0 && s.err == "" {
				n.Text(ctx.Key("empty"), tr.SettingsProvidersCustomProvidersEmpty()).FillWidth().Padding(24, 16).TextAlign(n.Center).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
				d.providerSettingsDivider(ctx.Key("empty-edge"))
			}
		}
		label := tr.SettingsProvidersCustomProvidersAdd()
		if d.customProvidersListRow(ctx.Key("add"), label, 44, s.document == nil || s.editor.saving, func() {
			muted := t.Tokens.Color("muted-foreground")
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
			n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine().TextColor(muted)
		}) {
			d.openCustomProvidersEditor(card, -1)
		}
	})
	d.customProvidersEditorDialog(ctx, card)
}

// customProvidersProviderRow titles an entry with its readable name and puts
// the ID, which the configuration and model names use, first in the details.
// A locked entry shows the reason in place of its details and does not open
// the editor.
func (d *desktop) customProvidersProviderRow(ctx *n.Context, card *providerSettingsCard, index int, provider c.CustomProvider, name, locked string) {
	t, tr := d.theme, d.tr
	title := provider.ID
	if name != "" {
		title = name
	}
	detail := provider.BaseURL
	if detail == "" {
		detail = tr.SettingsProvidersCustomProvidersBuiltin()
	}
	if len(provider.Models) > 0 {
		detail += " · " + tr.SettingsProvidersCustomProvidersModelCount(len(provider.Models))
	}
	if locked != "" {
		detail = locked
	}
	if title != provider.ID {
		detail = provider.ID + " · " + detail
	}
	if d.customProvidersListRow(ctx, tr.SettingsProvidersCustomProvidersEditTitle(title), 60, locked != "", func() {
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, title).MinWidth(0).SingleLine().FontWeight(500)
			n.Text(ctx, detail).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
		})
		if locked == "" {
			n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		}
	}) {
		d.openCustomProvidersEditor(card, index)
	}
}

// customProvidersListRow is a full-width row of the panel, filled on hover from
// edge to edge like the Agent list.
func (d *desktop) customProvidersListRow(ctx *n.Context, label string, height float32, disabled bool, content func()) bool {
	t := d.theme
	row := n.Row(ctx).FillWidth().MinWidth(0).MinHeight(height).Padding(10, 16).Gap(12).AlignItems(n.Center).
		Role(n.RoleButton).Label(label).Focusable().Disabled(disabled).Cursor(t.ActionCursor(disabled))
	if !disabled && row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	row.Children(content)
	return !disabled && (row.Clicked() || row.Focused() && (row.Shortcut(0, n.KeyEnter) || row.Shortcut(0, n.KeySpace)))
}

func (d *desktop) openCustomProvidersEditor(card *providerSettingsCard, index int) {
	e := &card.customProviders.editor
	backend, document := card.customProviders.backend, card.customProviders.document
	*e = customProvidersEditor{open: true, index: index, revision: document.revision, serial: e.serial, run: e.run + 1, preset: backend.presets[0].value, api: backend.apis[0], requireBaseURL: true, choose: backend.builtinProviders != nil, pairedLimits: backend.pairedLimits}
	card.customProviders.picker = customProvidersPicker{}
	if index >= 0 {
		e.editID = document.providers[index].ID
	}
	e.others = customProvidersOtherIDs(document, e.editID)
	if index < 0 {
		return
	}
	provider := document.providers[index]
	e.id, e.name, e.api, e.baseURL, e.apiKey.value, e.raw = provider.ID, provider.Name, provider.API, provider.BaseURL, provider.APIKey, provider.Raw
	e.keepName, e.keepAPI = provider.Name, provider.API
	e.preset = ""
	e.requireBaseURL = provider.BaseURL != ""
	if provider.BaseURL == "" && len(provider.Models) == 0 {
		e.preset = "builtin"
	}
	for _, model := range provider.Models {
		e.serial++
		row := customProvidersRow{key: e.serial, id: model.ID, name: model.Name, reasoning: model.Reasoning, images: model.Images, raw: model.Raw}
		row.context, row.contextUnit = customProvidersTokenParts(model.ContextWindow)
		row.maxTokens, row.maxTokensUnit = customProvidersTokenParts(model.MaxTokens)
		e.models = append(e.models, row)
	}
}

// customProvidersTokenUnits are the magnitudes token limits are written in.
var customProvidersTokenUnits = []struct {
	value      string
	multiplier float64
}{{"K", 1e3}, {"M", 1e6}, {"tokens", 1}}

// customProvidersTokenParts writes a token count in the largest unit that keeps it
// whole, as 200000 becomes 200 K.
func customProvidersTokenParts(value int) (string, string) {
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

// customProvidersTokens reads a token count; an empty field leaves the Agent's default.
func customProvidersTokens(text, unit string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}
	for _, candidate := range customProvidersTokenUnits {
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

// customProvidersNumberText keeps the digits and one decimal point of typed text.
func customProvidersNumberText(text string) string {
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

func (e *customProvidersEditor) applyPreset(presets []customProvidersPreset, value string) {
	for _, preset := range presets {
		if preset.value != value {
			continue
		}
		e.preset = value
		if preset.api != "" {
			e.api = preset.api
		}
		e.baseURL = preset.baseURL
		if e.apiKey.value == "" || slices.ContainsFunc(presets, func(p customProvidersPreset) bool { return p.apiKey != "" && p.apiKey == e.apiKey.value }) {
			e.apiKey.value = preset.apiKey
		}
	}
}

func (d *desktop) customProvidersEditorDialog(ctx *n.Context, card *providerSettingsCard) {
	backend, e, t, tr := card.customProviders.backend, &card.customProviders.editor, d.theme, d.tr
	title := tr.SettingsProvidersCustomProvidersAdd()
	if e.index >= 0 {
		title = tr.SettingsProvidersCustomProvidersEditTitle(e.id)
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
						_, problems = d.customProvidersEditorProvider(e)
					}
					d.customProvidersEditorFields(ctx, &card.customProviders, problems)
					d.customProvidersTestStatus(ctx.Key("test-status"), backend, e)
					if e.err != "" {
						d.failureNotice(ctx, "", i18n.UserMessage{Text: e.err})
					}
				})
			})
			t.DialogFooter(ctx).Children(func() {
				leading := n.Row(ctx.Key("leading")).Gap(8).AlignItems(n.Center)
				leading.Children(func() {
					label := tr.SettingsProvidersCustomProvidersTest()
					if e.testing {
						label = tr.SettingsProvidersCustomProvidersTesting()
					}
					test := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: e.testing || e.saving, Children: func() {
						n.Text(ctx, label).SingleLine()
						if e.testing {
							t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
						}
					}}).Busy(e.testing)
					if test.Clicked() {
						d.testCustomProvidersEditor(card)
					}
					if e.index >= 0 {
						if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProvidersCustomProvidersRemove(), Variant: u.ButtonDestructiveGhost, Disabled: e.saving}).Clicked() {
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
					label = tr.SettingsProvidersCustomProvidersSaving()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: e.saving}).Clicked() {
					d.submitCustomProvidersEditor(card, false)
				}
			})
		})
	})
	options := u.AlertDialogOptions{Title: tr.SettingsProvidersCustomProvidersRemoveTitle(e.id), Description: backend.removeDescription(), AllowDismiss: func(u.DialogDismissReason) bool { return !e.saving }}
	t.AlertDialogContent(ctx.Key("pi-models-remove"), &e.confirmDialog, &e.confirming, options, func(panel n.Element) {
		panel.Children(func() {
			t.AlertDialogHeader(ctx, options, nil, func() {
				t.AlertDialogTitle(ctx, options.Title)
				t.AlertDialogDescription(ctx, options.Description)
			})
			t.AlertDialogFooter(ctx, options).Children(func() {
				t.AlertDialogCancel(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: e.saving})
				if t.AlertDialogAction(ctx, &e.confirming, options, u.ButtonOptions{Label: tr.CommonDelete(), Variant: u.ButtonDestructive, Disabled: e.saving}, true).Clicked() {
					d.submitCustomProvidersEditor(card, true)
				}
			})
		})
	})
}

// customProvidersTestStatus reports the last connection test of the open form.
func (d *desktop) customProvidersTestStatus(ctx *n.Context, backend customProvidersBackend, e *customProvidersEditor) {
	t, tr := d.theme, d.tr
	if e.test == nil && e.testErr == "" {
		return
	}
	if e.test != nil && e.test.OK {
		seconds := strconv.FormatFloat(float64(e.test.DurationMs)/1000, 'f', 1, 64)
		t.Alert(ctx, u.AlertOptions{Icon: func() {
			n.Icon(ctx, icons.Get("CheckmarkCircle02Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("success"))
		}, Content: func() {
			t.AlertTitle(ctx, tr.SettingsProvidersCustomProvidersTestOkTitle())
			t.AlertDescription(ctx, u.AlertDefault, tr.SettingsProvidersCustomProvidersTestOk(e.test.Model, seconds)).FontFeatures("tnum")
		}}).Role(n.RoleStatus)
		return
	}
	title, detail := tr.SettingsProvidersCustomProvidersTestFailedTitle(), e.testErr
	if e.test != nil {
		if e.test.Model != "" {
			title = tr.SettingsProvidersCustomProvidersTestFailed(e.test.Model)
		}
		switch e.test.Reason {
		case "timeout":
			detail = backend.testTimeout()
		case "no_model":
			detail = backend.testNoModel()
		default:
			var status string
			status, detail = customProvidersFailureParts(e.test.Message)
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

var customProvidersHTTPFailure = regexp.MustCompile(`(?s)^(\d{3})\s*:?\s*(.*)$`)

// customProvidersFailureParts splits the Agent's error, such as `404 {"error":{...}}`, into
// the HTTP status and the message the server gave.
func customProvidersFailureParts(message string) (string, string) {
	message = strings.TrimSpace(message)
	match := customProvidersHTTPFailure.FindStringSubmatch(message)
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

// testCustomProvidersEditor tests the form as it stands, without saving it. A result
// for a form that was closed or reopened since is dropped.
func (d *desktop) testCustomProvidersEditor(card *providerSettingsCard) {
	s, e := &card.customProviders, &card.customProviders.editor
	backend := s.backend
	if s.document == nil || e.testing {
		return
	}
	provider, problems := d.customProvidersEditorProvider(e)
	if len(problems) > 0 {
		e.showErrors = true
		return
	}
	e.testing, e.test, e.testErr, e.err = true, nil, "", ""
	run := e.run
	go func() {
		result, err := backend.test(context.Background(), provider)
		mygo.RunOnMain(func() {
			if e.run != run {
				return
			}
			e.testing, e.test = false, result
			if err != nil {
				e.testErr = d.customProvidersError(backend, err)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) customProvidersEditorFields(ctx *n.Context, s *customProvidersSettings, problems map[string]string) {
	t, tr := d.theme, d.tr
	backend, e := s.backend, &s.editor
	if e.index < 0 {
		labels := map[string]string{"openai": tr.SettingsProvidersCustomProvidersPresetOpenAI(), "anthropic": tr.SettingsProvidersCustomProvidersPresetAnthropic(), "ollama": "Ollama", "lmstudio": "LM Studio", "vllm": "vLLM", "builtin": tr.SettingsProvidersCustomProvidersPresetBuiltin()}
		options := make([]u.SelectOption, 0, len(backend.presets))
		for _, preset := range backend.presets {
			options = append(options, u.SelectOption{Value: preset.value, Label: labels[preset.value], SeparatorBefore: preset.value == "builtin"})
		}
		preset := e.preset
		t.Field(ctx.Key("preset"), u.FieldLayoutOptions{}).Children(func() {
			t.FieldLabel(ctx, tr.SettingsProvidersCustomProvidersPreset(), u.LabelOptions{})
			t.SelectChoice(ctx, &preset, tr.SettingsProvidersCustomProvidersPreset(), e.saving, options)
		})
		if preset != e.preset {
			e.applyPreset(backend.presets, preset)
		}
	}
	builtin := e.preset == "builtin"
	placeholder := "my-gateway"
	if builtin {
		placeholder = "deepseek"
	}
	if builtin && e.choose && !s.catalogFailed {
		if s.catalog == nil && !s.catalogLoading {
			d.loadCustomProvidersCatalog(s)
		}
		d.customProvidersBuiltinPicker(ctx.Key("id"), s, problems["id"])
	} else {
		d.customProvidersInput(ctx.Key("id"), tr.SettingsProvidersCustomProvidersProviderId(), placeholder, &e.id, problems["id"], e.saving)
	}
	if !builtin {
		d.customProvidersInput(ctx.Key("name"), tr.SettingsProvidersCustomProvidersName(), "", &e.name, "", e.saving)
		options := []u.SelectOption{}
		// An entry read without an API uses the Agent's default for its ID,
		// which the form keeps unless another API is chosen.
		if e.index >= 0 && e.keepAPI == "" {
			options = append(options, u.SelectOption{Value: "", Label: tr.SettingsProvidersCustomProvidersApiDefault()})
		}
		for _, api := range backend.apis {
			options = append(options, u.SelectOption{Value: api, Label: api})
		}
		if e.api != "" && !slices.Contains(backend.apis, e.api) {
			options = append(options, u.SelectOption{Value: e.api, Label: e.api})
		}
		t.Field(ctx.Key("api"), u.FieldLayoutOptions{}).Children(func() {
			t.FieldLabel(ctx, tr.SettingsProvidersCustomProvidersApi(), u.LabelOptions{})
			t.SelectChoice(ctx, &e.api, tr.SettingsProvidersCustomProvidersApi(), e.saving, options)
		})
		d.customProvidersInput(ctx.Key("base-url"), tr.SettingsProvidersCustomProvidersBaseUrl(), backend.baseURLPlaceholder(e.api), &e.baseURL, problems["baseUrl"], e.saving)
		if backend.baseURLHint != nil {
			if hint := backend.baseURLHint(e.api, strings.TrimSpace(e.baseURL)); hint != "" {
				t.FieldDescription(ctx.Key("base-url-version"), hint)
			}
		}
	}
	t.Field(ctx.Key("api-key"), u.FieldLayoutOptions{}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsProvidersCustomProvidersApiKey(), u.LabelOptions{})
		// The secret input grows inside a row, as in the MCP key-value lists.
		n.Row(ctx).FillWidth().MinWidth(0).Children(func() {
			d.mcpSecretValue(ctx, &e.apiKey, u.FieldOptions{Label: tr.SettingsProvidersCustomProvidersApiKey(), Disabled: e.saving}, e.open)
		})
	})
	if !builtin {
		d.customProvidersEditorModels(ctx.Key("models"), e, problems)
	}
}

// customProvidersCatalogName is the name the Agent gives id, or "" when its
// list does not include it.
func customProvidersCatalogName(catalog []c.CustomProviderChoice, id string) string {
	for _, choice := range catalog {
		if choice.ID == id {
			return choice.Name
		}
	}
	return ""
}

// loadCustomProvidersCatalog reads the Providers the Agent includes. A failed
// read falls back to typing the ID, so the form never waits on it.
func (d *desktop) loadCustomProvidersCatalog(s *customProvidersSettings) {
	list := s.backend.builtinProviders
	s.catalogLoading = true
	go func() {
		catalog, err := list(context.Background())
		mygo.RunOnMain(func() {
			s.catalogLoading = false
			if err != nil {
				s.catalogFailed = true
			} else {
				s.catalog = catalog
			}
			d.window.Invalidate()
		})
	}()
}

// customProvidersBuiltinPicker chooses the Provider a built-in entry
// configures from the ones the Agent includes, searched by name or ID.
// Providers the file already defines are left out; an ID the Agent does not
// list stays shown as it is.
func (d *desktop) customProvidersBuiltinPicker(ctx *n.Context, s *customProvidersSettings, problem string) {
	t, tr := d.theme, d.tr
	e, p := &s.editor, &s.picker
	label := tr.SettingsProvidersCustomProvidersProviderId()
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problem != ""}).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		trigger := t.ButtonBase(ctx, e.saving).Role(n.RolePopUpButton).HasPopup(n.PopupDialog).Expanded(p.open).Label(label)
		t.SelectTrigger(ctx, trigger, u.SelectChoiceOptions{Label: label, Disabled: e.saving}, p.open)
		text := customProvidersCatalogName(s.catalog, e.id)
		if text == "" {
			text = e.id
		}
		if text == "" {
			text = tr.SettingsProvidersCustomProvidersProviderChoose()
		}
		trigger.Children(func() {
			value := n.Text(ctx, text).Grow(1).MinWidth(0).SingleLine()
			if e.id == "" {
				value.TextColor(t.Tokens.Color("muted-foreground"))
			}
			t.SelectChevron(ctx, trigger, p.open, 0)
		})
		if trigger.Clicked() && !e.saving {
			p.open = !p.open
			if p.open {
				trigger.Focus()
				p.query = ""
			}
		}
		t.MorphPopover(ctx, &p.popover, trigger, &p.open, max(trigger.Bounds().W, 280), label, func() {
			items := make([]u.CommandItem, 0, len(s.catalog))
			for _, choice := range s.catalog {
				if choice.ID != e.id && slices.Contains(e.others, choice.ID) {
					continue
				}
				items = append(items, u.CommandItem{ID: choice.ID, Value: choice.Name + " " + choice.ID, Label: choice.Name, Content: func() {
					n.Text(ctx, choice.Name).MinWidth(0).SingleLine()
					if !strings.EqualFold(choice.Name, choice.ID) {
						n.Text(ctx, choice.ID).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("faint-foreground"))
					}
					n.Box(ctx).Grow(1)
					if choice.ID == e.id {
						n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
					}
				}})
			}
			search := tr.SettingsProvidersCustomProvidersProviderSearch()
			choice := t.Command(ctx, &p.command, &p.query, items, u.CommandOptions{
				Label: search, Placeholder: search, Empty: tr.SettingsProvidersCustomProvidersProviderEmpty(),
				Disabled: !p.open, PreserveFocus: !p.open, ListAtEdge: true, HideEmpty: s.catalogLoading, Transparent: true, Virtualize: true, MaxHeight: 320,
				EndContent: func() {
					if s.catalogLoading {
						t.Spinner(ctx, tr.CommonPleaseWait()).Size(14, 14).Shrink(0)
					}
				},
			})
			if p.open && choice != "" {
				e.id, p.open, p.query = choice, false, ""
				trigger.Focus()
			}
		}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, Unpadded: true})
		if problem != "" {
			t.FieldError(ctx, problem)
		}
	})
}

func (d *desktop) customProvidersInput(ctx *n.Context, label, placeholder string, value *string, problem string, disabled bool) {
	t := d.theme
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problem != ""}).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		t.Input(ctx, value, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: disabled, Invalid: problem != ""})
		if problem != "" {
			t.FieldError(ctx, problem)
		}
	})
}

// customProvidersCell is one input of a model row with its error under it.
func (d *desktop) customProvidersCell(ctx *n.Context, problem string, input func(invalid bool)) {
	n.Column(ctx).Grow(1).Width(0).MinWidth(0).Gap(6).Children(func() {
		input(problem != "")
		if problem != "" {
			d.theme.FieldError(ctx, problem)
		}
	})
}

// customProvidersTokenInput takes a token limit as a number and a unit.
func (d *desktop) customProvidersTokenInput(ctx *n.Context, label string, value, unit *string, problem string, disabled bool) {
	t, tr := d.theme, d.tr
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problem != ""}).Grow(1).Width(0).MinWidth(0).Children(func() {
		t.FieldLabel(ctx, label, u.LabelOptions{})
		t.InputGroup(ctx, u.InputGroupOptions{Label: label, Invalid: problem != "", Disabled: disabled}, func(group *u.InputGroupContent) {
			input := group.Input(value, u.FieldOptions{Label: label, Placeholder: "128"}).FontFeatures("tnum")
			if input.Changed() {
				if filtered := customProvidersNumberText(*value); filtered != *value {
					*value = filtered
					d.window.Invalidate()
				}
			}
			group.Addon(u.InlineEnd, func() {
				options := make([]u.SelectOption, 0, len(customProvidersTokenUnits))
				for _, candidate := range customProvidersTokenUnits {
					text := candidate.value
					if text == "tokens" {
						text = tr.SettingsProvidersCustomProvidersUnitTokens()
					}
					options = append(options, u.SelectOption{Value: candidate.value, Label: text})
				}
				t.SelectChoiceWithOptions(ctx, unit, options, u.SelectChoiceOptions{Label: label + " " + tr.SettingsProvidersCustomProvidersUnit(), Disabled: disabled, Small: true, Ghost: true, AlignEnd: true})
			}).PaddingY(0).PaddingEnd(4)
		})
		if problem != "" {
			t.FieldError(ctx, problem)
		}
	})
}

func (d *desktop) customProvidersEditorModels(ctx *n.Context, e *customProvidersEditor, problems map[string]string) {
	t, tr := d.theme, d.tr
	remove := 0
	t.Field(ctx, u.FieldLayoutOptions{Invalid: problems["models"] != ""}).Children(func() {
		t.FieldLabel(ctx, tr.SettingsProvidersCustomProvidersModels(), u.LabelOptions{})
		if problem := problems["models"]; problem != "" {
			t.FieldError(ctx, problem)
		}
		for i := range e.models {
			m := &e.models[i]
			key := "model:" + strconv.Itoa(m.key) + ":"
			row := ctx.Key(strconv.Itoa(m.key))
			n.Column(row).FillWidth().MinWidth(0).Gap(12).Padding(12).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Children(func() {
				n.Row(row.Key("names")).FillWidth().MinWidth(0).Gap(8).AlignItems(n.Start).Children(func() {
					d.customProvidersCell(row.Key("id"), problems[key+"id"], func(invalid bool) {
						t.Input(row, &m.id, u.FieldOptions{Label: tr.SettingsProvidersCustomProvidersModelId(), Placeholder: tr.SettingsProvidersCustomProvidersModelId(), Disabled: e.saving, Invalid: invalid})
					})
					d.customProvidersCell(row.Key("name"), "", func(bool) {
						t.Input(row, &m.name, u.FieldOptions{Label: tr.SettingsProvidersCustomProvidersModelName(), Placeholder: tr.SettingsProvidersCustomProvidersModelName(), Disabled: e.saving})
					})
					if d.mcpButton(row, tr.SettingsProvidersCustomProvidersRemoveModel(), "Delete02Icon", u.ButtonGhost, e.saving, true).Clicked() {
						remove = m.key
					}
				})
				n.Row(row.Key("limits")).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Start).Children(func() {
					d.customProvidersTokenInput(row.Key("context"), tr.SettingsProvidersCustomProvidersContextWindow(), &m.context, &m.contextUnit, problems[key+"context"], e.saving)
					d.customProvidersTokenInput(row.Key("max-tokens"), tr.SettingsProvidersCustomProvidersMaxTokens(), &m.maxTokens, &m.maxTokensUnit, problems[key+"maxTokens"], e.saving)
				})
				n.Row(row.Key("flags")).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Center).Children(func() {
					n.Row(row).AlignItems(n.Center).Gap(8).Children(func() {
						t.Switch(row, &m.reasoning, u.SwitchOptions{Label: tr.SettingsProvidersCustomProvidersReasoning(), Disabled: e.saving})
						n.Text(row, tr.SettingsProvidersCustomProvidersReasoning()).AccessHidden(true)
					})
					n.Row(row).AlignItems(n.Center).Gap(8).Children(func() {
						t.Switch(row, &m.images, u.SwitchOptions{Label: tr.SettingsProvidersCustomProvidersImages(), Disabled: e.saving})
						n.Text(row, tr.SettingsProvidersCustomProvidersImages()).AccessHidden(true)
					})
				})
			})
		}
		if d.mcpButton(ctx, tr.SettingsProvidersCustomProvidersAddModel(), "Add01Icon", u.ButtonSecondary, e.saving, false).AlignSelf(n.Start).Clicked() {
			e.serial++
			e.models = append(e.models, customProvidersRow{key: e.serial, contextUnit: "K", maxTokensUnit: "K"})
		}
	})
	if remove != 0 {
		e.models = slices.DeleteFunc(e.models, func(m customProvidersRow) bool { return m.key == remove })
	}
}

// customProvidersEditorProvider turns the form into a Provider entry. Problems
// are keyed by field: "id", "baseUrl", "models", and "model:<row>:<field>".
func (d *desktop) customProvidersEditorProvider(e *customProvidersEditor) (c.CustomProvider, map[string]string) {
	tr := d.tr
	problems := map[string]string{}
	provider := c.CustomProvider{ID: strings.TrimSpace(e.id), APIKey: strings.TrimSpace(e.apiKey.value), Raw: e.raw, Models: []c.CustomProviderModel{}}
	switch {
	case provider.ID == "" && e.preset == "builtin" && e.choose:
		problems["id"] = tr.SettingsProvidersCustomProvidersProviderChoose()
	case !c.CustomProviderIDValid(provider.ID):
		problems["id"] = tr.SettingsProvidersCustomProvidersInvalidId()
	case slices.Contains(e.others, provider.ID):
		problems["id"] = tr.SettingsProvidersCustomProvidersDuplicateId()
	}
	if e.preset == "builtin" {
		// The form hides these, so an entry keeps what the file gave it.
		provider.Name, provider.API = e.keepName, e.keepAPI
		return provider, problems
	}
	provider.Name, provider.API, provider.BaseURL = strings.TrimSpace(e.name), e.api, strings.TrimSpace(e.baseURL)
	if provider.BaseURL != "" || e.requireBaseURL {
		if !c.CustomProviderBaseURLValid(provider.BaseURL) {
			problems["baseUrl"] = tr.SettingsProvidersCustomProvidersInvalidBaseUrl()
		}
	}
	// An existing entry may only redirect a Provider the Agent includes.
	if len(e.models) == 0 && provider.BaseURL != "" && e.index < 0 {
		problems["models"] = tr.SettingsProvidersCustomProvidersModelRequired()
	}
	seen := map[string]bool{}
	for _, row := range e.models {
		key := "model:" + strconv.Itoa(row.key) + ":"
		id := strings.TrimSpace(row.id)
		switch {
		case id == "":
			problems[key+"id"] = tr.SettingsProvidersCustomProvidersModelIdRequired()
		case seen[id]:
			problems[key+"id"] = tr.SettingsProvidersCustomProvidersModelIdDuplicate()
		}
		seen[id] = true
		model := c.CustomProviderModel{ID: id, Name: strings.TrimSpace(row.name), Reasoning: row.reasoning, Images: row.images, Raw: row.raw}
		var ok bool
		if model.ContextWindow, ok = customProvidersTokens(row.context, row.contextUnit); !ok {
			problems[key+"context"] = tr.SettingsProvidersCustomProvidersInvalidNumber()
		}
		if model.MaxTokens, ok = customProvidersTokens(row.maxTokens, row.maxTokensUnit); !ok {
			problems[key+"maxTokens"] = tr.SettingsProvidersCustomProvidersInvalidNumber()
		}
		if e.pairedLimits && problems[key+"context"] == "" && problems[key+"maxTokens"] == "" {
			switch {
			case model.ContextWindow > 0 && model.MaxTokens == 0:
				problems[key+"maxTokens"] = tr.SettingsProvidersOpenCodeProvidersLimitsPaired()
			case model.MaxTokens > 0 && model.ContextWindow == 0:
				problems[key+"context"] = tr.SettingsProvidersOpenCodeProvidersLimitsPaired()
			}
		}
		provider.Models = append(provider.Models, model)
	}
	return provider, problems
}

func (d *desktop) submitCustomProvidersEditor(card *providerSettingsCard, remove bool) {
	s, e := &card.customProviders, &card.customProviders.editor
	if s.document == nil || e.saving {
		return
	}
	var edited *c.CustomProvider
	if !remove {
		provider, problems := d.customProvidersEditorProvider(e)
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
	backend, instance, current := s.backend, s.instance, s.document.providers
	e.saving, e.err = true, ""
	revision, run := e.revision, e.run
	go func() {
		document, err := backend.save(context.Background(), revision, current, editID, edited)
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
			case errors.As(err, &typed) && typed.Code == backend.conflict:
				// Keep what was typed; the next save applies it to the file as
				// read again.
				e.err, e.rebase = d.customProvidersError(backend, err), true
				d.loadCustomProviders(card)
			default:
				e.err = d.customProvidersError(backend, err)
			}
			d.window.Invalidate()
		})
	}()
}

// customProvidersSaveList is current with the Provider named editID replaced by
// edited, or removed when edited is nil. An empty editID adds edited. The
// Provider is found by ID, since the list may have been read again since the
// editor opened.
func customProvidersSaveList(current []c.CustomProvider, editID string, edited *c.CustomProvider) []c.CustomProvider {
	providers := slices.Clone(current)
	at := -1
	if editID != "" {
		at = slices.IndexFunc(providers, func(p c.CustomProvider) bool { return p.ID == editID })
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

// customProvidersOtherIDs lists the Provider IDs of document other than except.
func customProvidersOtherIDs(document *customProvidersDocument, except string) []string {
	ids := []string{}
	for _, provider := range document.providers {
		if provider.ID != except {
			ids = append(ids, provider.ID)
		}
	}
	return ids
}
