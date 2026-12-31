package main

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

// composerAgent is an agent that @ offers. The model is the one it would work
// with, or one that the user looked for by its own name. A message has to name a
// model that was looked for or remembered from last time, since Runtime would
// choose another.
type composerAgent struct {
	entry  c.ChatConfigurationProvider
	model  *c.ProviderModel
	named  bool   // The user looked for the model.
	recent bool   // The model is the one last used with this agent.
	effort string // The effort last used with the model, if one was chosen.
}

// composerAgentStep is a list that Tab opened from an item of the @
// menu: the models of an agent or, with a model, the efforts of that model.
type composerAgentStep struct {
	agent composerAgent
	model *c.ProviderModel
	// typed and selected are the text and the item it was opened from, which
	// going back restores.
	typed, selected string
}

// prefix is the text that stands for the step in the Composer. What is typed
// after it searches the list.
func (step composerAgentStep) prefix() string {
	prefix := "@" + step.agent.entry.DisplayName + " "
	if step.model != nil {
		prefix += step.model.Name + " "
	}
	return prefix
}

// Models are offered once enough of a name was typed to mean one of them, and only
// a few: an agent can have hundreds.
const (
	composerModelQuery = 3
	composerModelLimit = 5
)

// setAgents fills in the agents for what was typed after @, and where the effort
// of their models comes from. Runtime goes by the same sources in the same order.
func (s *chatComposerMenuState) setAgents(entries []c.ChatConfigurationProvider, recent map[string]app.AgentModelPreference, own c.ModelSelection, settings *c.ProviderApplicationSettings) {
	var preferred *c.ModelSelection
	s.agentSources = []c.ModelSelection{own}
	if settings != nil {
		for _, listed := range settings.AgentModels {
			s.agentSources = append(s.agentSources, listed.Model)
		}
		if preferred = settings.DefaultChatModel; preferred != nil {
			s.agentSources = append(s.agentSources, *preferred)
		}
	}
	s.agents = matchingAgents(entries, recent, own, preferred, s.query)
}

// matchingAgents lists the agents that can work now and whose name starts with
// query, then the models of other agents with a word that does. An agent comes with the model last
// used with it. Without one it is what Runtime chooses for an agent that is asked
// for without a model: that of the Chat, own, then the default of the settings,
// preferred, then the agent's.
func matchingAgents(entries []c.ChatConfigurationProvider, recent map[string]app.AgentModelPreference, own c.ModelSelection, preferred *c.ModelSelection, query string) []composerAgent {
	query = strings.ToLower(query)
	var agents, models []composerAgent
	for _, entry := range entries {
		if !entry.Snapshot.Installed || entry.Snapshot.Status != "ready" {
			continue
		}
		last, wanted := recent[entry.InstanceID], ""
		matches := strings.HasPrefix(strings.ToLower(entry.DisplayName), query)
		if entry.InstanceID == own.InstanceID {
			wanted = own.Model
		} else if preferred != nil && preferred.InstanceID == entry.InstanceID {
			wanted = preferred.Model
		}
		var first, usual, chosen, used *c.ProviderModel
		for i := range entry.Snapshot.Models {
			model := &entry.Snapshot.Models[i]
			if model.Availability == "unavailable" {
				continue
			}
			first = cmp.Or(first, model)
			if model.IsDefault {
				usual = cmp.Or(usual, model)
			}
			if model.ID == wanted {
				chosen = model
			}
			if model.ID == last.ModelID {
				used = model
			}
			if !matches && len([]rune(query)) >= composerModelQuery && len(models) < composerModelLimit && (wordStartsWith(model.Name, query) || wordStartsWith(model.ID, query)) {
				models = append(models, composerAgent{entry: entry, model: model, named: true, effort: lastEffort(last, model)})
			}
		}
		if model := cmp.Or(used, chosen, usual, first); model != nil && matches {
			agents = append(agents, composerAgent{entry: entry, model: model, recent: used != nil, effort: lastEffort(last, model)})
		}
	}
	return append(agents, models...)
}

// matchingProfiles lists the user's roles with a word that starts with query, in the
// order of the settings. Names in Chinese or Japanese have no words, so there any
// part of them matches.
func matchingProfiles(settings *c.ProviderApplicationSettings, query string) []c.AgentModel {
	if settings == nil {
		return nil
	}
	query = strings.ToLower(query)
	ascii := !strings.ContainsFunc(query, func(r rune) bool { return r >= utf8.RuneSelf })
	var roles []c.AgentModel
	for _, role := range settings.AgentModels {
		if role.Name != "" && (wordStartsWith(role.Name, query) || !ascii && strings.Contains(strings.ToLower(role.Name), query)) {
			roles = append(roles, role)
		}
	}
	return roles
}

// composerProfileAction is the row of a role. It says so if the role can't work now.
func (d *desktop) composerProfileAction(view *chatView, role c.AgentModel) chatComposerAction {
	detail := role.UseFor
	if agentModelMissing(d.chatHostCatalog(view), role.Model) {
		detail = d.tr.SettingsProvidersStatusUnavailable()
	}
	return chatComposerAction{id: "profile:" + role.Name, group: "profiles", label: role.Name, detail: detail,
		portrait: role.Avatar, provider: d.providerInstanceKind(role.Model.InstanceID),
		selectItem: func() {
			reference := c.NewProfileReference(uuid.NewString(), role)
			d.replaceComposerSuggestion(view, "@"+role.Name+" ", &reference, "", "")
		}}
}

// lastEffort is the effort last chosen for model, if it was used last and still
// offers that effort.
func lastEffort(last app.AgentModelPreference, model *c.ProviderModel) string {
	if _, levels := core.EffortLevels(model); last.ModelID == model.ID && slices.Contains(levels, last.ReasoningEffort) {
		return last.ReasoningEffort
	}
	return ""
}

// wordStartsWith reports whether any word of text starts with the lower-case query.
func wordStartsWith(text, query string) bool {
	text = strings.ToLower(text)
	for at := 0; ; {
		found := strings.Index(text[at:], query)
		if found < 0 {
			return false
		}
		at += found
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		if at == 0 || !unicode.IsLetter(before) && !unicode.IsDigit(before) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[at:])
		at += size
	}
}

// agentEffort is the effort a model of an agent works with when a message names
// none. It is empty when the model decides by itself or tells no default.
func (s *chatComposerMenuState) agentEffort(instance string, model *c.ProviderModel) string {
	var selection c.ModelSelection
	if i := slices.IndexFunc(s.agentSources, func(source c.ModelSelection) bool {
		return source.InstanceID == instance && source.Model == model.ID
	}); i >= 0 {
		selection = s.agentSources[i]
	}
	if core.GetReasoningAuto(&selection) && model.SupportsAutoReasoning {
		return ""
	}
	return cmp.Or(core.GetModelVariant(&selection), core.ResolveReasoningEffort(*model, core.GetReasoningEffort(&selection)))
}

// followStep keeps the open step while the caret stays behind its text, and
// searches it for what follows. It closes the menu once the text is gone.
func (s *chatComposerMenuState) followStep(text []rune, anchor, caret int) bool {
	prefix := []rune(s.steps[len(s.steps)-1].prefix())
	from := s.start + len(prefix)
	if anchor != caret || caret < from || caret > len(text) || !slices.Equal(text[s.start:from], prefix) || slices.Contains(text[from:caret], '\n') {
		s.close()
		return false
	}
	if query := string(text[from:caret]); query != s.query {
		s.query, s.end = query, caret
		s.resetSelection()
	}
	return true
}

// openComposerStep shows the models of an agent, or the efforts of a model, in
// place of the list, with the item of the given ID selected.
func (d *desktop) openComposerStep(view *chatView, step composerAgentStep, selected string) {
	state := &view.composerMenu
	text := []rune(view.composerRich.editor.doc.Text().String())
	if state.start < 0 || state.end < state.start || state.end > len(text) {
		return
	}
	step.typed, step.selected = string(text[state.start:state.end]), state.selected
	state.steps = append(slices.Clone(state.steps), step)
	d.retypeComposerTrigger(view, step.prefix(), "", selected)
}

// closeComposerStep goes back to the list that the last step was opened from.
func (d *desktop) closeComposerStep(view *chatView) {
	state := &view.composerMenu
	last := len(state.steps) - 1
	step, prefix := state.steps[last], "@"
	state.steps = state.steps[:last]
	if last > 0 {
		prefix = state.steps[last-1].prefix()
	}
	d.retypeComposerTrigger(view, step.typed, strings.TrimPrefix(step.typed, prefix), step.selected)
}

// retypeComposerTrigger replaces the text that the menu goes by, of which query is
// the part that searches the list.
func (d *desktop) retypeComposerTrigger(view *chatView, text, query, selected string) {
	state := &view.composerMenu
	start, end := state.start, state.end
	insert := rt.NewText(text)
	state.query, state.end = query, start+insert.Len()
	state.resetSelection()
	state.selected, state.reveal = selected, true
	view.composerRich.editor.doc.Edit(func(edit *rt.Edit) {
		edit.Replace(start, end, insert)
		edit.Select(state.end, state.end)
	})
	d.captureRichComposerDraft(view)
	view.focusComposer = true
	d.window.Invalidate()
}

// pickComposerAgent puts the reference to an agent into the message. It names a
// model and an effort only if they were chosen, now or the last time.
func (d *desktop) pickComposerAgent(view *chatView, entry c.ChatConfigurationProvider, model *c.ProviderModel, effort string) {
	reference := d.agentReference(entry, model, effort)
	d.replaceComposerSuggestion(view, "@"+reference.Label+" ", &reference, "", "")
}

// agentReference makes the document entry for an agent, with a model and an effort if
// they were chosen.
func (d *desktop) agentReference(entry c.ChatConfigurationProvider, model *c.ProviderModel, effort string) c.ChatFileContext {
	id, label := "", entry.DisplayName
	if model != nil {
		id, label = model.ID, label+" "+model.Name
		if effort != "" {
			label += " · " + d.tr.ReasoningEffortLabel(effort)
		}
	}
	return c.NewAgentReference(uuid.NewString(), entry.InstanceID, id, effort, label)
}

// agentModelLabel names a model of an agent, with the Provider it comes from if the
// agent has several, since they can offer models of the same name.
func agentModelLabel(entry c.ChatConfigurationProvider, model *c.ProviderModel) string {
	if source := providerModelSource(*model); source != "" && providerModelsMixed(entry.Snapshot.Models) {
		return model.Name + " · " + source
	}
	return model.Name
}

// composerAgentAction is the row of an agent, or of a model found by its name.
func (d *desktop) composerAgentAction(view *chatView, agent composerAgent) chatComposerAction {
	entry, model := agent.entry, agent.model
	if agent.named {
		item := d.composerModelAction(view, agent, model)
		item.label = agentModelLabel(entry, model)
		item.id, item.group, item.detail, item.provider = "agent:"+entry.InstanceID+":"+model.ID, "agents", entry.DisplayName, entry.Kind
		return item
	}
	item := chatComposerAction{id: "agent:" + entry.InstanceID, group: "agents", label: entry.DisplayName, detail: agentModelLabel(entry, model), provider: entry.Kind,
		selectItem: func() {
			if !agent.recent {
				d.pickComposerAgent(view, entry, nil, "")
				return
			}
			d.pickComposerAgent(view, entry, model, agent.effort)
		}}
	if _, levels := core.EffortLevels(model); len(entry.Snapshot.Models) > 1 || len(levels) > 1 {
		item.open = func() { d.openComposerStep(view, composerAgentStep{agent: agent}, "model:"+model.ID) }
	}
	return item
}

// composerModelAction is the row of one of an agent's models.
func (d *desktop) composerModelAction(view *chatView, agent composerAgent, model *c.ProviderModel) chatComposerAction {
	chosen := ""
	if model.ID == agent.model.ID {
		chosen = agent.effort
	}
	item := chatComposerAction{id: "model:" + model.ID, label: model.Name,
		selectItem: func() { d.pickComposerAgent(view, agent.entry, model, chosen) }}
	if _, levels := core.EffortLevels(model); len(levels) > 1 {
		effort := cmp.Or(chosen, view.composerMenu.agentEffort(agent.entry.InstanceID, model))
		item.openHint = d.tr.SettingsReasoningEffort()
		if effort != "" {
			item.openHint += " " + d.tr.ReasoningEffortLabel(effort)
		}
		item.open = func() {
			step := agent
			step.model, step.effort = model, chosen
			d.openComposerStep(view, composerAgentStep{agent: step, model: model}, "effort:"+effort)
		}
	}
	return item
}

// composerStepActions lists what the open step offers for what was typed.
func (d *desktop) composerStepActions(view *chatView) []chatComposerAction {
	state := &view.composerMenu
	step := state.steps[len(state.steps)-1]
	entry, query := step.agent.entry, strings.ToLower(strings.TrimSpace(state.query))
	var items []chatComposerAction
	if step.model == nil {
		// The picker of the Chat's own model shows the same models in the same order.
		models := orderedProviderModels(entry.Snapshot.Models, d.preferences.Current.ProviderModels[entry.InstanceID], false)
		for _, group := range groupProviderModels(rankedChatModels(models, query, entry.DisplayName)) {
			for i := range group.models {
				item := d.composerModelAction(view, step.agent, &group.models[i])
				item.group = group.name
				if group.models[i].ID == step.agent.model.ID {
					item.detail = d.tr.ChatComposerDefaultVariant()
				}
				items = append(items, item)
			}
		}
		return items
	}
	usual := cmp.Or(step.agent.effort, state.agentEffort(entry.InstanceID, step.model))
	_, levels := core.EffortLevels(step.model)
	for _, level := range levels {
		label := d.tr.ReasoningEffortLabel(level)
		if !strings.Contains(strings.ToLower(label), query) && !strings.HasPrefix(level, query) {
			continue
		}
		item := chatComposerAction{id: "effort:" + level, label: label, selectItem: func() { d.pickComposerAgent(view, entry, step.model, level) }}
		if level == usual {
			item.detail = d.tr.ChatComposerDefaultVariant()
		}
		items = append(items, item)
	}
	return items
}

// composerStepHeader names what the open step is about. Clicking it goes back.
func (d *desktop) composerStepHeader(ctx *n.Context, view *chatView, step composerAgentStep, open bool) {
	t := d.theme
	back := t.ButtonBase(ctx.Key("step-back"), !open).DimDisabled(false).KeepFocus().Label(d.tr.CommonBack()).Row().FillWidth().Height(32).Shrink(0).
		Radius(u.RadiusLG).Padding(0, 10).Gap(8).AlignItems(n.Center).FontSize(t.UIFontSize)
	if back.Hovered() {
		back.Background(t.Tokens.Color("state-hover"))
	}
	back.Children(func() {
		t.Kbd(ctx, "←", false).AccessHidden(true)
		d.agentMark(ctx, step.agent.entry.Kind, 16)
		n.Text(ctx, step.agent.entry.DisplayName).SingleLine().Shrink(0).FontWeight(500)
		model := ""
		if step.model != nil {
			model = agentModelLabel(step.agent.entry, step.model)
		}
		n.Text(ctx, model).SingleLine().Grow(1).MinWidth(0).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
	})
	if open && back.Clicked() {
		d.closeComposerStep(view)
	}
}

// composerOpenButton is the end of the selected row if more can be chosen for it.
// It reports a click.
func (d *desktop) composerOpenButton(ctx *n.Context, item chatComposerAction) bool {
	t := d.theme
	label, hint := d.tr.ChatComposerSelectModel(), d.tr.ChatComposerSelectModel()
	if item.openHint != "" {
		label, hint = d.tr.SettingsReasoningEffort(), item.openHint
	}
	button := t.ButtonBase(ctx.Key("open"), false).KeepFocus().TabStop(false).Label(label).Row().Height(26).Shrink(0).Margin(0, -6, 0, 0).
		Radius(u.RadiusMD).Padding(0, 3, 0, 6).Gap(6).AlignItems(n.Center).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
	if button.Hovered() {
		button.Background(t.Tokens.Color("state-hover"))
	}
	button.Children(func() {
		n.Text(ctx, hint).SingleLine().FontSize(t.CaptionFontSize())
		t.Kbd(ctx, "Tab", false).AccessHidden(true)
	})
	return button.Clicked()
}

// composerStepPlaceholder tells behind the caret that typing searches the models
// of an agent. Text an input method still composes takes its place.
func (d *desktop) composerStepPlaceholder(ctx *n.Context, view *chatView, line float32) {
	state, doc := &view.composerMenu, view.composerRich.editor.doc
	if !state.opened || len(state.steps) == 0 || state.query != "" || state.steps[len(state.steps)-1].model != nil || state.end != doc.Text().Len() {
		return
	}
	if caret, ok := doc.CaretRect(); ok && !view.composerRich.editor.composing { // Known once laid out.
		n.Row(ctx.Key("composer-step-placeholder")).Absolute().Top(caret.Y).Left(caret.X + 6).Right(0).Height(line).AlignItems(n.Center).PassThrough().Children(func() {
			n.Text(ctx, d.tr.ChatComposerSearchModels()).SingleLine().MinWidth(0).FontSize(d.theme.UIFontSize).TextColor(d.theme.Tokens.Color("faint-foreground"))
		})
	}
}

// rememberAgentModels keeps the models that a sent message asked agents to work
// with, for the next time those agents are picked.
func (d *desktop) rememberAgentModels(body string, document json.RawMessage) {
	used := map[string]app.AgentModelPreference{}
	for _, reference := range core.ReadChatDocument(body, document).Contexts {
		if reference.ValidAgentReference() && reference.ModelID != "" {
			used[reference.ProviderInstanceID] = app.AgentModelPreference{ModelID: reference.ModelID, ReasoningEffort: reference.ReasoningEffort}
		}
	}
	if len(used) == 0 {
		return
	}
	d.preferences.Update(func(p *app.Preferences) {
		models := maps.Clone(p.AgentModels)
		if models == nil {
			models = map[string]app.AgentModelPreference{}
		}
		maps.Copy(models, used)
		p.AgentModels = models
	})
}
