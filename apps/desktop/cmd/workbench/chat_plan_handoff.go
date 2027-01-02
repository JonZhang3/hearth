package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// planPage is what the card of a finished plan shows.
type planPage int

const (
	planPageOptions planPage = iota
	planPageAgents           // Who carries the plan out.
	planPageModels           // The models of one agent.
)

// planChoiceState is how far the user is with a decision about a plan.
type planChoiceState struct {
	request string
	// unfinished is what the decision is about, kept while the card leaves.
	unfinished *c.ChatUnfinishedPlan
	page       planPage
	cursor     int
	// left holds the cursor of the pages before this one, for the way back.
	left [planPageModels]int
	// focus gives the keyboard to the page that just opened, and reveal scrolls to
	// the row at the cursor.
	focus, reveal bool
	agent         composerAgent // Whose models are shown.
	settings      *c.ProviderApplicationSettings
}

// planChoice is a row of the card. open leads to another page, also in place of run.
type planChoice struct {
	id, group, label, detail string
	portrait, provider       string
	disabled                 bool
	run, open                func()
}

func (choice planChoice) take() {
	switch {
	case choice.disabled:
	case choice.run != nil:
		choice.run()
	case choice.open != nil:
		choice.open()
	}
}

// planKey handles a key of the card, whose rows are choices, and reports whether it did.
func (s *planChoiceState) planKey(key n.Key, choices []planChoice, back func()) bool {
	if number := int(key - n.Key1); s.page == planPageOptions && number >= 0 && number < len(choices) {
		choices[number].take()
		return true
	}
	current := planChoice{}
	if s.cursor < len(choices) {
		current = choices[s.cursor]
	}
	switch key {
	case n.KeyUp, n.KeyDown:
		step := 1
		if key == n.KeyUp {
			step = len(choices) - 1
		}
		for range choices {
			s.cursor = (s.cursor + step) % len(choices)
			if !choices[s.cursor].disabled {
				break
			}
		}
		s.reveal = true
	case n.KeyEnter:
		current.take()
	case n.KeyRight, n.KeyTab:
		// Tab leaves the options like any others; in the list it opens the models.
		if current.open == nil || current.disabled || key == n.KeyTab && s.page == planPageOptions {
			return false
		}
		current.open()
	case n.KeyLeft, n.KeyEscape:
		if s.page == planPageOptions {
			return false
		}
		back()
	default:
		return false
	}
	return true
}

// showPlanPage opens a page of the card with the row at cursor selected.
func (d *desktop) showPlanPage(view *chatView, page planPage, cursor int) {
	state := &view.planChoice
	if page > state.page {
		state.left[state.page] = state.cursor
	}
	state.page, state.cursor, state.focus, state.reveal = page, cursor, true, true
	d.window.Invalidate()
}

// openPlanAgents shows who can carry the plan out. The roles come with the settings.
func (d *desktop) openPlanAgents(view *chatView) {
	d.showPlanPage(view, planPageAgents, 0)
	request := view.planChoice.request
	go func() {
		settings, err := d.client.GetProviderApplicationSettings(context.Background())
		if err != nil {
			return // The agents are there without them.
		}
		mygo.RunOnMain(func() {
			if state := &view.planChoice; state.request == request {
				before := len(matchingProfiles(state.settings, ""))
				state.settings = settings
				if state.page == planPageAgents && state.cursor > 0 {
					state.cursor += len(matchingProfiles(settings, "")) - before // The same row.
				}
				d.window.Invalidate()
			}
		})
	}()
}

// planAgent is the child that did not finish the plan, if it is still there to go on.
func planAgent(view *chatView, unfinished *c.ChatUnfinishedPlan) *c.ChatAgent {
	for i := range view.snapshot.Agents {
		if agent := &view.snapshot.Agents[i]; agent.ID == unfinished.AgentID && agent.ProviderInstanceID != nil {
			return agent
		}
	}
	return nil
}

// planHandOffAvailable reports whether the Chat's plan can go to another agent, which
// works in a Chat of its own on this computer.
func (d *desktop) planHandOffAvailable(view *chatView) bool {
	thread := view.snapshot.Thread
	return !thread.IsSideChat() && thread.CreatedBy != "agent" && d.chatWorktreeIsLocal(thread.WorktreeID)
}

// planOptions lists what the user can do with a finished plan, or with one that an
// agent began and did not finish.
func (d *desktop) planOptions(view *chatView, request c.ChatPlanRequest) []planChoice {
	tr := d.tr
	submit := func(action string) func() { return func() { d.submitChatPlan(view, request.ID, action, nil) } }
	unfinished := request.Unfinished
	if unfinished == nil || !unfinished.Started {
		choices := []planChoice{{id: "current", label: tr.PlanUiImplementCurrent(), run: submit("current")}, {id: "new", label: tr.PlanUiImplementNew(), run: submit("new")}}
		if d.planHandOffAvailable(view) {
			choices = append(choices, planChoice{id: "agents", label: tr.PlanUiHandOff(), open: func() { d.openPlanAgents(view) }})
		}
		return choices
	}
	var choices []planChoice
	if agent := planAgent(view, unfinished); agent != nil && !unfinished.UsageLimit {
		choices = append(choices, planChoice{id: "continue", label: tr.PlanUiLetContinue(unfinished.Agent), run: func() {
			reference := c.NewAgentReference(uuid.NewString(), *agent.ProviderInstanceID, "", "", unfinished.Agent)
			if agent.Profile != nil {
				reference.ProfileID, reference.Profile, reference.Avatar = agent.Profile.ID, agent.Profile.Name, d.profileAvatar(agent.Profile)
			}
			d.handOffPlan(view, request.ID, tr.PlanUiContinueMessage(unfinished.Agent), reference, true)
		}})
	}
	own := ""
	if instance := view.snapshot.Thread.ProviderInstanceID; instance != nil {
		own = *instance
		for _, entry := range d.chat.catalog {
			if entry.InstanceID == *instance {
				own = entry.DisplayName
			}
		}
	}
	return append(choices, planChoice{id: "agents", label: tr.PlanUiHandOffOther(), open: func() { d.openPlanAgents(view) }},
		planChoice{id: "current", label: tr.PlanUiTakeOver(own), run: submit("current")})
}

// planAgentChoices lists the user's roles, then the agents, those that can't work now last.
func (d *desktop) planAgentChoices(view *chatView, request string) []planChoice {
	state, entries := &view.planChoice, d.chatHostCatalog(view)
	var choices []planChoice
	for _, role := range matchingProfiles(state.settings, "") {
		choice := planChoice{id: "profile:" + role.Name, group: "profiles", label: role.Name, detail: role.UseFor, portrait: role.Avatar, provider: d.providerInstanceKind(role.Model.InstanceID),
			run: func() {
				d.handOffPlan(view, request, d.tr.PlanUiHandOffMessage(role.Name), c.NewProfileReference(uuid.NewString(), role), false)
			}}
		if agentModelMissing(entries, role.Model) {
			choice.disabled, choice.detail = true, d.tr.SettingsProvidersStatusUnavailable()
		}
		choices = append(choices, choice)
	}
	own := chatConfigurationInput(view)
	var preferred *c.ModelSelection
	if state.settings != nil {
		preferred = state.settings.DefaultChatModel
	}
	ready := map[string]bool{}
	for _, agent := range matchingAgents(entries, d.preferences.Current.AgentModels, c.ModelSelection{InstanceID: own.ProviderInstanceID, Model: own.ModelID, Options: own.ModelOptions}, preferred, "") {
		ready[agent.entry.InstanceID] = true
		choice := planChoice{id: "agent:" + agent.entry.InstanceID, group: "agents", label: agent.entry.DisplayName, detail: agentModelLabel(agent.entry, agent.model), provider: agent.entry.Kind,
			// The user saw the model, so the message names it.
			run: func() { d.handOffPlanTo(view, request, agent, agent.model) }}
		if len(agent.entry.Snapshot.Models) > 1 {
			choice.open = func() {
				state.agent = agent
				cursor := 0
				for i, model := range flattenProviderModelGroups(d.planModelGroups(agent)) {
					if model.ID == agent.model.ID {
						cursor = i
					}
				}
				d.showPlanPage(view, planPageModels, cursor)
			}
		}
		choices = append(choices, choice)
	}
	for _, entry := range entries {
		if entry.Snapshot != nil && entry.Snapshot.Installed && !ready[entry.InstanceID] {
			choices = append(choices, planChoice{id: "agent:" + entry.InstanceID, group: "agents", label: entry.DisplayName, detail: d.tr.SettingsProvidersStatusUnavailable(), provider: entry.Kind, disabled: true})
		}
	}
	return choices
}

// planModelGroups are the models of an agent by their Provider, in the order of the
// model picker.
func (d *desktop) planModelGroups(agent composerAgent) []providerModelGroup {
	models := orderedProviderModels(agent.entry.Snapshot.Models, d.preferences.Current.ProviderModels[agent.entry.InstanceID], false)
	return groupProviderModels(models)
}

func (d *desktop) planModelChoices(view *chatView, request string) []planChoice {
	agent := view.planChoice.agent
	var choices []planChoice
	for _, group := range d.planModelGroups(agent) {
		for _, model := range group.models {
			choice := planChoice{id: "model:" + model.ID, group: group.name, label: model.Name, run: func() { d.handOffPlanTo(view, request, agent, &model) }}
			if model.ID == agent.model.ID {
				choice.detail = d.tr.ChatComposerDefaultVariant()
			}
			choices = append(choices, choice)
		}
	}
	return choices
}

// handOffPlanTo gives the plan to an agent with one of its models.
func (d *desktop) handOffPlanTo(view *chatView, request string, agent composerAgent, model *c.ProviderModel) {
	effort := ""
	if model.ID == agent.model.ID {
		effort = agent.effort
	}
	reference := d.agentReference(agent.entry, model, effort)
	d.handOffPlan(view, request, d.tr.PlanUiHandOffMessage(reference.Label), reference, false)
}

// handOffPlan gives the plan to the agent that a message references, or lets that go on.
func (d *desktop) handOffPlan(view *chatView, request, content string, reference c.ChatFileContext, goOn bool) {
	document, _ := json.Marshal(map[string]any{"version": 1, "contexts": []c.ChatFileContext{reference}, "images": []any{}})
	d.submitChatPlan(view, request, "handOff", &c.ChatPlanHandOffInput{ThreadID: view.snapshot.Thread.ID, RequestID: request, MessageID: uuid.NewString(), Content: content, Document: document, Continue: goOn})
	d.rememberAgentModels(content, document)
}

// planChoiceList draws the agents, or the models of one, in place of the card's options.
func (d *desktop) planChoiceList(ctx *n.Context, view *chatView, choices []planChoice, busy, focus bool, back func()) {
	t, state := d.theme, &view.planChoice
	if state.cursor < len(choices) && choices[state.cursor].disabled {
		state.cursor = max(0, slices.IndexFunc(choices, func(choice planChoice) bool { return !choice.disabled }))
	}
	label := d.tr.PlanUiHandOffTo()
	if state.page == planPageModels {
		label = d.tr.ChatComposerSelectModel()
	}
	list := n.Scroll(ctx.Key(fmt.Sprint("choices:", state.page))).Column().FillWidth().MaxHeight(320).Role(n.RoleListBox).Label(label).Focusable()
	if (state.focus || focus) && !busy {
		list.Focus()
	}
	state.focus = false
	list.HandleInput(func(event n.InputEvent) bool {
		return event.Kind == n.InputKeyDown && event.Mods == 0 && !busy && state.planKey(event.Key, choices, back)
	})
	list.Children(func() {
		group := ""
		for i, choice := range choices {
			if choice.group != group {
				group = choice.group
				title := group // The Provider of a model.
				if state.page == planPageAgents {
					title = d.composerGroupTitle(group)
				}
				n.Text(ctx.Key("group:"+group), title).Role(n.RoleHeading).Padding(8, 10, 4).FontSize(t.CaptionFontSize()).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground"))
			}
			row := t.ButtonBase(ctx.Key(choice.id), busy || choice.disabled).KeepFocus().TabStop(false).Role(n.RoleOption).Label(strings.TrimSpace(choice.label+" "+choice.detail)).
				Row().FillWidth().Height(36).Shrink(0).Radius(u.RadiusXL).Padding(0, 10).Gap(8).AlignItems(n.Center).FontSize(t.UIFontSize).FontWeight(400)
			d.planChoiceCursor(ctx, state, row, i, choice)
			selected := state.cursor == i && !choice.disabled
			row.AccessSelected(selected)
			if selected {
				list.ActiveDescendant(row)
				if state.reveal {
					row.ScrollIntoView()
					state.reveal = false
				}
			}
			opened := false
			row.Children(func() {
				if choice.portrait != "" {
					d.agentPortrait(ctx, choice.portrait, choice.provider, 22)
				} else if choice.provider != "" {
					n.Box(ctx).Size(22, 22).Shrink(0).Center().Children(func() { d.agentMark(ctx, choice.provider, 16) })
				}
				n.Text(ctx, choice.label).SingleLine().MaxWidthPercent(45)
				n.Text(ctx, choice.detail).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("muted-foreground"))
				if selected && choice.open != nil {
					opened = d.composerOpenButton(ctx, chatComposerAction{})
				}
			})
			if opened {
				choice.open()
			} else if row.Clicked() {
				choice.take()
			}
		}
	})
}

// planChoiceCursor shows the row at the cursor, which the pointer takes along.
func (d *desktop) planChoiceCursor(ctx *n.Context, state *planChoiceState, row n.Element, index int, choice planChoice) {
	hovered := row.Hovered() && !choice.disabled
	was := n.Local(row, "plan-hover", func() bool { return false })
	if hovered && !*was && state.cursor != index {
		state.cursor = index
		ctx.AnimationFrame()
	}
	*was = hovered
	if state.cursor == index && !choice.disabled {
		row.Background(d.theme.Tokens.Color("state-hover"))
	}
}

// planCardHeader names the page of the card, with the way back and out.
func (d *desktop) planCardHeader(ctx *n.Context, view *chatView, request c.ChatPlanRequest, busy bool, back func()) {
	t, tr, state := d.theme, d.tr, &view.planChoice
	icon := func(name string) func() {
		return func() { n.Icon(ctx, icons.Get(name, false)).Size(16, 16) }
	}
	n.Row(ctx).FillWidth().Height(24).Gap(6).AlignItems(n.Center).Children(func() {
		title := tr.PlanUiImplementQuestion()
		if unfinished := request.Unfinished; unfinished != nil && unfinished.Started {
			title = tr.PlanUiUnfinishedQuestion(unfinished.Agent)
		}
		if state.page != planPageOptions {
			if t.Button(ctx.Key("back"), u.ButtonOptions{Label: tr.CommonBack(), Size: "icon-sm", Variant: u.ButtonGhost, Disabled: busy, Children: icon("ArrowLeft01Icon")}).Clicked() {
				back()
			}
			title = tr.PlanUiHandOffTo()
		}
		if state.page == planPageModels {
			title = state.agent.entry.DisplayName
			d.agentMark(ctx, state.agent.entry.Kind, 16)
		}
		n.Text(ctx, title).Grow(1).MinWidth(0).SingleLine().FontSize(t.UIFontSize).FontWeight(500).Role(n.RoleHeading).Level(3)
		if t.Button(ctx.Key("skip"), u.ButtonOptions{Label: tr.PlanUiSkip(), Size: "icon-sm", Variant: u.ButtonGhost, Disabled: busy, Children: icon("Cancel01Icon")}).Clicked() {
			d.submitChatPlan(view, request.ID, "dismiss", nil)
		}
	})
}
