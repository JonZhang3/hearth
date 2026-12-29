package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

// agentModelsPage is the settings page of the list, agentModelsRow the ID the
// settings search finds it by.
const (
	agentModelsPage = "agent-models"
	agentModelsRow  = "agent-models-list"
)

// agentModelsSettings is the list as it is being edited.
type agentModelsSettings struct {
	rows []*agentModelSetting
	// shown is the encoded list the rows stand for, saved or on its way.
	shown string
	// added counts rows made here, which gives each a key of its own.
	added int
}

// agentModelSetting is one row. Until it has a model it exists only here.
type agentModelSetting struct {
	key    string
	model  c.ModelSelection
	useFor string
}

// add appends a row for a model, or an empty one to fill in.
func (s *agentModelsSettings) add(model c.AgentModel) {
	s.added++
	s.rows = append(s.rows, &agentModelSetting{key: strconv.Itoa(s.added), model: model.Model, useFor: model.UseFor})
}

// list returns the rows that can be saved.
func (s *agentModelsSettings) list() []c.AgentModel {
	list := []c.AgentModel{}
	for _, row := range s.rows {
		if row.model.Model != "" {
			list = append(list, c.AgentModel{Model: row.model, UseFor: strings.TrimSpace(row.useFor)})
		}
	}
	return list
}

// show takes over a list that changed elsewhere, such as in the settings file,
// and keeps the rows that have no model yet.
func (s *agentModelsSettings) show(list []c.AgentModel) {
	raw, _ := json.Marshal(list)
	if s.shown == string(raw) {
		return
	}
	unfinished := slices.DeleteFunc(s.rows, func(row *agentModelSetting) bool { return row.model.Model != "" })
	s.rows, s.shown = nil, string(raw)
	for _, model := range list {
		s.add(model)
	}
	s.rows = append(s.rows, unfinished...)
}

// commitAgentModels saves the rows if they differ from what is saved.
func (d *desktop) commitAgentModels() {
	s := &d.settings.providers
	if s.settings == nil || s.agentModels.shown == "" {
		return
	}
	list := s.agentModels.list()
	raw, _ := json.Marshal(list)
	if s.agentModels.shown == string(raw) {
		return
	}
	s.agentModels.shown = string(raw)
	d.saveProviderSetting("agentModels", list)
}

// agentModelsSettingsPage is the page of the models that suit certain work.
func (d *desktop) agentModelsSettingsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	if s.settings != nil {
		list := s.settings.AgentModels
		if payload, ok := s.unsavedProviderSetting("agentModels"); ok {
			list = nil
			_ = json.Unmarshal(payload, &list)
		}
		if list == nil {
			list = []c.AgentModel{}
		}
		s.agentModels.show(list)
	}
	rows := &s.agentModels.rows
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			d.settingsPageTitle(ctx, tr.SettingsProvidersAgentModels(), agentModelsRow).Grow(1).MinWidth(0)
			add := t.Button(ctx.Key("add"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsAdd(), Disabled: s.settings == nil || len(*rows) >= c.AgentModelLimit})
			if add.Clicked() {
				s.agentModels.add(c.AgentModel{})
				ctx.Invalidate()
			}
		})
		n.Text(ctx, tr.SettingsProvidersAgentModelsDescription()).Wrap().MaxWidth(672).TextColor(t.Tokens.Color("muted-foreground"))
	})
	d.providerSettingsProblems(ctx)
	if s.settings == nil {
		return
	}
	card := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Label(tr.SettingsProvidersAgentModels())
	card.Children(func() {
		if len(*rows) == 0 {
			d.settingsEmptyRow(ctx, tr.SettingsProvidersAgentModelsEmpty(), width)
			return
		}
		d.agentModelRows(ctx, width)
	})
}

// agentModelRows draws the list inside its card.
func (d *desktop) agentModelRows(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	const actionSize = 32
	wide := width >= 600
	// Both columns keep their place in the titles and in every row; a narrow
	// page puts them on top of each other.
	line := func(ctx *n.Context, paddingY float32, model, useFor, action func()) {
		padding := settingRowPadding(width)
		// The remove button's own margin makes up for the smaller one here.
		n.Row(ctx).FillWidth().MinWidth(0).Gap(8).Padding(paddingY, padding-8, paddingY, padding).AlignItems(n.Center).Children(func() {
			fields := n.Row(ctx).Grow(1).MinWidth(0).Gap(12).AlignItems(n.Center)
			if !wide {
				fields.Column().Gap(8)
			}
			fields.Children(func() {
				first, second := n.Box(ctx), n.Box(ctx)
				if wide {
					first.Width(settingsControlWidth).Shrink(0)
					second.Grow(1).MinWidth(0)
				} else {
					first.FillWidth()
					second.FillWidth()
				}
				first.Children(model)
				second.Children(useFor)
			})
			// The titles have no action, only its width.
			end := n.Box(ctx).Width(actionSize).Shrink(0)
			if action != nil {
				end.Height(actionSize).Children(action)
			}
		})
	}
	if wide {
		title := func(text string) func() {
			return func() {
				n.Text(ctx, text).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			}
		}
		line(ctx.Key("titles"), 8, title(tr.SettingsProvidersAgentModelsModel()), title(tr.SettingsProvidersAgentModelsUseFor()), nil)
	}
	entries := d.settingModelEntries()
	var removed *agentModelSetting
	for i, row := range s.agentModels.rows {
		ctx := ctx.Key(row.key)
		if wide || i > 0 {
			d.providerSettingsDivider(ctx.Key("edge:" + row.key))
		}
		line(ctx, 10, func() {
			d.agentModelPicker(ctx, row, entries)
		}, func() {
			field := t.Input(ctx, &row.useFor, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsUseFor(), Placeholder: tr.SettingsProvidersAgentModelsUseForPlaceholder()}).MaxLength(c.AgentModelUseForLimit)
			if field.Submitted() || field.FocusLeft() {
				d.commitAgentModels()
			}
		}, func() {
			remove := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsRemove(), Variant: u.ButtonGhost, Size: "icon", Children: func() {
				n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(16, 16).AccessHidden(true)
			}})
			if t.Tooltip(ctx, remove, tr.SettingsProvidersAgentModelsRemove()).Clicked() {
				removed = row
			}
		})
	}
	if removed != nil {
		s.agentModels.rows = slices.DeleteFunc(s.agentModels.rows, func(row *agentModelSetting) bool { return row == removed })
		d.commitAgentModels()
		ctx.Invalidate()
	}
}

// agentModelPicker chooses a row's agent, model and effort.
func (d *desktop) agentModelPicker(ctx *n.Context, row *agentModelSetting, entries []c.ChatConfigurationProvider) {
	choose := func(selection c.ModelSelection) {
		row.model = selection
		d.commitAgentModels()
	}
	owner := n.Box(ctx).FillWidth()
	state := n.Local(owner, "model-picker", func() modelPickerState { return modelPickerState{} })
	owner.Children(func() {
		d.modelPicker(ctx, state, modelPickerOptions{
			Entries:   entries,
			Selection: row.model,
			Loading:   d.sidebarProviders.loading,
			Outline:   true,
			Label:     d.tr.SettingsProvidersAgentModelsModel(),
			Choose: func(entry c.ChatConfigurationProvider, model c.ProviderModel) {
				choose(core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: model.ID}, model))
			},
			Change: choose,
		})
	})
}
