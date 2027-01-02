package main

import (
	"encoding/json"
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// agentModelsPage is the settings page of the roles, agentModelsRow the ID the
// settings search finds it by.
const (
	agentModelsPage = "agent-models"
	agentModelsRow  = "agent-models-list"
)

// agentModelsSettings is the list of roles as it is being edited.
type agentModelsSettings struct {
	rows []*agentModelSetting
	// shown is the encoded list the rows stand for, saved or on its way, and
	// saved the one the settings had when they were last looked at.
	shown, saved string
	// added counts rows made here, which gives each a key of its own.
	added int
	// selected is the key of the row whose page is open, or empty for the list.
	selected string

	avatarOpen    bool
	avatarPopover u.MorphPopoverState
	crop          avatarCrop

	removing     bool
	removeDialog u.DialogState

	skills *hearthmateSkillsView // Of the open page, or nil.
	mcp    *hearthmateMcpView    // Likewise.
	// opening is the ID of a role whose page opens once the list is there.
	opening string
}

// agentModelSetting is one row: what its fields hold, which may not be saved yet.
type agentModelSetting struct {
	key string
	c.AgentModel
	// savedName is the name kept while the field holds one that another row has.
	savedName string
	// blank marks a new row that nothing was entered into. It exists only here.
	blank bool
}

// add appends a row and returns it.
func (s *agentModelsSettings) add(model c.AgentModel) *agentModelSetting {
	s.added++
	row := &agentModelSetting{key: strconv.Itoa(s.added), AgentModel: model, savedName: model.Name}
	s.rows = append(s.rows, row)
	return row
}

// row finds the row whose page is open.
func (s *agentModelsSettings) row() *agentModelSetting {
	i := slices.IndexFunc(s.rows, func(row *agentModelSetting) bool { return row.key == s.selected })
	if i < 0 {
		return nil
	}
	return s.rows[i]
}

// nameTaken reports whether another row has the name in the row's field.
func (s *agentModelsSettings) nameTaken(row *agentModelSetting) bool {
	name := strings.TrimSpace(row.Name)
	return name != "" && slices.ContainsFunc(s.rows, func(other *agentModelSetting) bool {
		return other != row && (strings.EqualFold(other.savedName, name) || strings.EqualFold(strings.TrimSpace(other.Name), name))
	})
}

// freeAvatar is a picture that comes with Hearth and that no row has yet.
func (s *agentModelsSettings) freeAvatar() string {
	for _, id := range assets.AgentAvatars {
		if !slices.ContainsFunc(s.rows, func(row *agentModelSetting) bool { return row.Avatar == id }) {
			return id
		}
	}
	return assets.AgentAvatars[len(s.rows)%len(assets.AgentAvatars)]
}

// list returns the rows that can be saved, roles before entries without a name, as
// the Runtime does. A name that another row has is left at what it was.
func (s *agentModelsSettings) list() []c.AgentModel {
	list, unnamed := []c.AgentModel{}, []c.AgentModel{}
	for _, row := range s.rows {
		if !s.nameTaken(row) {
			row.savedName = strings.TrimSpace(row.Name)
		}
		if row.savedName != "" && row.Avatar == "" {
			row.Avatar = s.freeAvatar()
		}
		entry := row.AgentModel
		entry.Name, entry.UseFor, entry.Instructions = row.savedName, strings.TrimSpace(entry.UseFor), strings.TrimSpace(entry.Instructions)
		if entry.Name != "" || entry.UseFor != "" || entry.Instructions != "" {
			row.blank = false
		}
		if entry.Model.Model == "" || row.blank {
			continue
		}
		if entry.Name != "" && entry.ID == "" {
			// The ID is made here, so the row stays the same role while it is saved.
			row.ID = uuid.NewString()
			entry.ID = row.ID
		}
		if entry.ID == "" {
			unnamed = append(unnamed, entry)
		} else {
			list = append(list, entry)
		}
	}
	return append(list, unnamed...)
}

// show takes over a list that changed elsewhere, such as in the settings file. A
// row keeps its key, so the open page stays, and so do new rows without content.
// After a save that was refused the rows stay as they were edited, and saving is
// what the next commit does; saving tells that a save is still on its way.
func (s *agentModelsSettings) show(list []c.AgentModel, saving bool) {
	raw, _ := json.Marshal(list)
	if s.saved == string(raw) {
		if !saving {
			s.shown = s.saved
		}
		return
	}
	s.saved = string(raw)
	// An edit made while the one before it was saved is newer than this list.
	if saving || s.shown == s.saved {
		return
	}
	saved, blank := []*agentModelSetting{}, []*agentModelSetting{}
	for _, row := range s.rows {
		if row.blank {
			blank = append(blank, row)
		} else {
			saved = append(saved, row)
		}
	}
	s.rows, s.shown = nil, string(raw)
	for i, model := range list {
		row := s.add(model)
		// Entries without an ID are told apart only by their place.
		same := slices.IndexFunc(saved, func(other *agentModelSetting) bool { return model.ID != "" && other.ID == model.ID })
		if same < 0 && i < len(saved) && (model.ID == "" || saved[i].ID == "") {
			same = i
		}
		if same >= 0 && !slices.ContainsFunc(s.rows[:i], func(other *agentModelSetting) bool { return other.key == saved[same].key }) {
			row.key = saved[same].key
		}
	}
	s.rows = append(s.rows, blank...)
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

// openAgentModel shows the page of one row.
func (d *desktop) openAgentModel(row *agentModelSetting) {
	d.settings.providers.agentModels.selected = row.key
	d.window.Invalidate()
}

// closeAgentModel saves what the open page holds and returns to the list. A new
// row that was left without content goes.
func (d *desktop) closeAgentModel() {
	s := &d.settings.providers.agentModels
	d.commitAgentModels()
	if s.mcp != nil {
		d.leaveMcpPage() // It has the form of the MCP page.
	}
	s.selected, s.avatarOpen, s.removing, s.skills, s.mcp, s.opening = "", false, false, nil, nil, ""
	s.rows = slices.DeleteFunc(s.rows, func(row *agentModelSetting) bool { return row.blank })
	for _, row := range s.rows {
		row.Name = row.savedName
	}
}

// agentModelMissing reports whether a role can't work with its model now. An agent
// that is still being checked counts as able to.
func agentModelMissing(entries []c.ChatConfigurationProvider, selection c.ModelSelection) bool {
	for _, entry := range entries {
		if entry.InstanceID == selection.InstanceID && entry.Snapshot != nil && entry.Snapshot.Status == "checking" {
			return false
		}
	}
	entry, model := selectedPickerModel(entries, selection)
	return entry == nil || !entry.Snapshot.Installed || entry.Snapshot.Status != "ready" || model.Availability == "unavailable"
}

// newAgentModel is what a new role works with: the default model for Chats if it
// is available, or the first agent that is ready with its default model.
func (d *desktop) newAgentModel() c.ModelSelection {
	entries := d.settingModelEntries()
	if s := d.settings.providers.settings; s != nil && s.DefaultChatModel != nil && !agentModelMissing(entries, *s.DefaultChatModel) {
		return *s.DefaultChatModel
	}
	for _, entry := range entries {
		if !entry.Snapshot.Installed || entry.Snapshot.Status != "ready" {
			continue
		}
		var chosen *c.ProviderModel
		for i := range entry.Snapshot.Models {
			model := &entry.Snapshot.Models[i]
			if model.Availability != "unavailable" && (chosen == nil || model.IsDefault && !chosen.IsDefault) {
				chosen = model
			}
		}
		if chosen != nil {
			return core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: chosen.ID}, *chosen)
		}
	}
	return c.ModelSelection{}
}

// agentModelsSettingsPage is the page of the user's roles, or of one of them.
func (d *desktop) agentModelsSettingsPage(ctx *n.Context, width float32) {
	s := &d.settings.providers
	if s.settings != nil {
		list := s.settings.AgentModels
		if list == nil {
			list = []c.AgentModel{}
		}
		_, saving := s.unsavedProviderSetting("agentModels")
		s.agentModels.show(list, saving)
		if id := s.agentModels.opening; id != "" {
			s.agentModels.opening = ""
			if i := slices.IndexFunc(s.agentModels.rows, func(row *agentModelSetting) bool { return row.ID == id }); i >= 0 {
				s.agentModels.selected = s.agentModels.rows[i].key
			}
		}
	}
	if row := s.agentModels.row(); row != nil {
		d.agentModelPage(ctx.Key("role:"+row.key), row)
		return
	}
	d.agentModelList(ctx, width)
}

// agentModelList lists the roles. Without any it offers examples to start from.
func (d *desktop) agentModelList(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.providers, d.theme, d.tr
	rows := s.agentModels.rows
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			d.settingsPageTitle(ctx, tr.SettingsProvidersAgentModels(), agentModelsRow).Grow(1).MinWidth(0)
			add := t.Button(ctx.Key("add"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsAdd(), Disabled: s.settings == nil || len(rows) >= c.AgentModelLimit})
			if add.Clicked() {
				row := s.agentModels.add(c.AgentModel{Model: d.newAgentModel(), Avatar: s.agentModels.freeAvatar()})
				row.blank = true
				d.openAgentModel(row)
			}
		})
		n.Text(ctx, tr.SettingsProvidersAgentModelsDescription()).Wrap().MaxWidth(672).TextColor(t.Tokens.Color("muted-foreground"))
	})
	d.providerSettingsProblems(ctx)
	if s.settings == nil {
		return
	}
	title, items := "", []c.AgentModel{}
	for _, row := range rows {
		items = append(items, row.AgentModel)
	}
	if len(rows) == 0 {
		title, items = tr.SettingsProvidersAgentModelsExamples(), d.agentModelExamples()
	}
	d.providerSettingsSection(ctx, title, func() {
		entries := d.settingModelEntries()
		for i, item := range items {
			key := "example:" + item.Avatar
			if len(rows) > 0 {
				key = "role:" + rows[i].key
			}
			if i > 0 {
				d.providerSettingsDivider(ctx.Key("edge:" + key))
			}
			if !d.agentModelRow(ctx.Key(key), item, entries, width).Clicked() {
				continue
			}
			if len(rows) > 0 {
				d.openAgentModel(rows[i])
				continue
			}
			item.Model = d.newAgentModel()
			d.openAgentModel(s.agentModels.add(item))
			d.commitAgentModels()
		}
	})
}

// agentModelExamples are roles to start from. They have no model until picked.
func (d *desktop) agentModelExamples() []c.AgentModel {
	tr := d.tr
	return []c.AgentModel{
		{Avatar: "stone", Name: tr.SettingsProvidersAgentModelsExampleReviewer(), UseFor: tr.SettingsProvidersAgentModelsExampleReviewerUseFor(), Instructions: tr.SettingsProvidersAgentModelsExampleReviewerInstructions()},
		{Avatar: "wind", Name: tr.SettingsProvidersAgentModelsExampleTranslator(), UseFor: tr.SettingsProvidersAgentModelsExampleTranslatorUseFor(), Instructions: tr.SettingsProvidersAgentModelsExampleTranslatorInstructions()},
		{Avatar: "leaf", Name: tr.SettingsProvidersAgentModelsExampleResearcher(), UseFor: tr.SettingsProvidersAgentModelsExampleResearcherUseFor(), Instructions: tr.SettingsProvidersAgentModelsExampleResearcherInstructions()},
		{Avatar: "berry", Name: tr.SettingsProvidersAgentModelsExampleDesigner(), UseFor: tr.SettingsProvidersAgentModelsExampleDesignerUseFor(), Instructions: tr.SettingsProvidersAgentModelsExampleDesignerInstructions()},
	}
}

// agentModelLabels names a selection's model and effort, and the kind of the
// agent that offers it. A model that is gone keeps its ID.
func (d *desktop) agentModelLabels(entries []c.ChatConfigurationProvider, selection c.ModelSelection) (kind, model, effort string) {
	model = selection.Model
	if entry, found := selectedPickerModel(entries, selection); found != nil {
		kind, model = entry.Kind, found.Name
	} else {
		kind = d.providerInstanceKind(selection.InstanceID)
	}
	level := core.GetReasoningEffort(&selection)
	if level == "" {
		level = core.GetModelVariant(&selection)
	}
	if level != "" {
		effort = d.tr.ReasoningEffortLabel(level)
	}
	return kind, model, effort
}

// agentModelRow is one line of the list: who the role is, what it suits, and what
// it works with. An entry without a name goes by its model.
func (d *desktop) agentModelRow(ctx *n.Context, item c.AgentModel, entries []c.ChatConfigurationProvider, width float32) n.Element {
	t := d.theme
	kind, model, effort := d.agentModelLabels(entries, item.Model)
	// An example has no model yet.
	if item.Model.Model != "" && !d.sidebarProviders.loading && agentModelMissing(entries, item.Model) {
		model, effort = d.tr.SettingsProvidersTitleModelUnavailable(model), ""
	}
	name := item.Name
	if name == "" {
		name = model
	}
	muted := t.Tokens.Color("muted-foreground")
	row := t.ButtonBase(ctx, false).Label(joinAgentMeta(name, item.UseFor)).Row().FillWidth().MinWidth(0).Gap(14).Padding(12, settingRowPadding(width)-4, 12, settingRowPadding(width)-4).AlignItems(n.Center).FontWeight(400)
	if row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	return row.Children(func() {
		d.agentPortrait(ctx, item.Avatar, kind, 40)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(1).Children(func() {
			n.Text(ctx, name).SingleLine().FontWeight(500)
			if item.UseFor != "" {
				n.Text(ctx, item.UseFor).SingleLine().TextColor(muted)
			}
		})
		if item.Name != "" && model != "" {
			n.Row(ctx).Shrink(0).MaxWidthPercent(40).Gap(6).AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(muted).Children(func() {
				d.agentMark(ctx, kind, 14)
				n.Text(ctx, strings.TrimSpace(model+" "+effort)).SingleLine().MinWidth(0)
			})
		}
		n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
	})
}

// agentModelPage edits one role. Each field is saved when it is left.
func (d *desktop) agentModelPage(ctx *n.Context, row *agentModelSetting) {
	s, t, tr := &d.settings.providers.agentModels, d.theme, d.tr
	entries := d.settingModelEntries()
	kind, _, _ := d.agentModelLabels(entries, row.Model)
	n.Column(ctx).FillWidth().Gap(24).Children(func() {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
			back := t.Button(ctx.Key("back"), u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonGhost, Children: func() {
				n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, tr.SettingsProvidersAgentModels())
			}}).MarginStart(-12).TextColor(t.Tokens.Color("muted-foreground"))
			if back.Clicked() {
				d.closeAgentModel()
				ctx.Invalidate()
			}
			n.Box(ctx).Grow(1)
			remove := t.Button(ctx.Key("remove"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsRemove(), Variant: u.ButtonGhost, Size: "icon", Children: func() {
				n.Icon(ctx, icons.Get("Delete02Icon", false)).Size(16, 16).AccessHidden(true)
			}}).TextColor(t.Tokens.Color("muted-foreground"))
			if t.Tooltip(ctx, remove, tr.SettingsProvidersAgentModelsRemove()).Clicked() {
				if row.blank {
					d.closeAgentModel()
				} else {
					s.removing = true
				}
				ctx.Invalidate()
			}
		})
		d.providerSettingsProblems(ctx)
		field := func(label string, content func()) {
			n.Column(ctx).FillWidth().MinWidth(0).Gap(8).Children(func() {
				n.Text(ctx, label).FontWeight(500).AccessHidden(true)
				content()
			})
		}
		save := func(e n.Element) {
			if e.Submitted() || e.FocusLeft() {
				d.commitAgentModels()
			}
		}
		n.Row(ctx).FillWidth().Gap(20).AlignItems(n.Center).Children(func() {
			d.agentAvatarPicker(ctx, row, kind)
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				field(tr.SettingsProvidersAgentModelsName(), func() {
					taken := s.nameTaken(row)
					name := t.Input(ctx.Key("name"), &row.Name, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsName(), Placeholder: tr.SettingsProvidersAgentModelsNamePlaceholder(), Invalid: taken}).MaxLength(c.AgentModelNameLimit)
					if first := n.Local(name, "opened", func() bool { return row.blank }); *first {
						*first = false
						name.Focus()
					}
					save(name)
					if taken {
						t.FieldError(ctx, tr.SettingsProvidersAgentModelsNameTaken())
					} else if strings.TrimSpace(row.Name) == "" && (!row.blank || strings.TrimSpace(row.Instructions) != "") {
						t.FieldDescription(ctx, tr.SettingsProvidersAgentModelsNameMissing())
					}
				})
			})
		})
		field(tr.SettingsProvidersAgentModelsUseFor(), func() {
			save(t.Input(ctx.Key("use-for"), &row.UseFor, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsUseFor(), Placeholder: tr.SettingsProvidersAgentModelsUseForPlaceholder()}).MaxLength(c.AgentModelUseForLimit))
		})
		field(tr.SettingsProvidersAgentModelsModel(), func() {
			n.Box(ctx).FillWidth().MaxWidth(320).Children(func() { d.agentModelPicker(ctx, row, entries) })
			if !d.sidebarProviders.loading && agentModelMissing(entries, row.Model) {
				t.FieldError(ctx, tr.SettingsProvidersAgentModelsModelMissing())
			}
		})
		field(tr.SettingsProvidersAgentModelsInstructions(), func() {
			save(t.Textarea(ctx.Key("instructions"), &row.Instructions, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsInstructions(), Placeholder: tr.SettingsProvidersAgentModelsInstructionsPlaceholder()}).MinHeight(170).MaxLength(c.AgentModelInstructionsLimit))
		})
		d.hearthmateSkills(ctx, row)
		d.hearthmateMcp(ctx, row)
	})
	d.agentModelRemoval(ctx, row)
	d.avatarCropDialog(ctx)
}

// removeAgentModel removes a row. The folder of a role goes to the trash, from
// where the user can put it back. If that fails, the Runtime keeps it aside.
func (d *desktop) removeAgentModel(row *agentModelSetting) {
	s := &d.settings.providers.agentModels
	s.rows = slices.DeleteFunc(s.rows, func(other *agentModelSetting) bool { return other == row })
	if row.ID == "" {
		d.closeAgentModel()
		return
	}
	s.selected, s.avatarOpen, s.removing, s.skills = "", false, false, nil
	d.runCloseWork(func() {
		if err := mygo.Shell.TrashItem(filepath.Join(d.dataRoot, "hearthmates", row.ID)); err != nil {
			log.Printf("Move a Hearthmate to the trash: %v", err)
		}
		mygo.RunOnMain(d.commitAgentModels)
	})
}

// agentModelRemoval asks before a role and what was written for it go.
func (d *desktop) agentModelRemoval(ctx *n.Context, row *agentModelSetting) {
	s, t, tr := &d.settings.providers.agentModels, d.theme, d.tr
	name := row.savedName
	if name == "" {
		_, name, _ = d.agentModelLabels(d.settingModelEntries(), row.Model)
	}
	options := u.AlertDialogOptions{Title: tr.SettingsProvidersAgentModelsRemoveTitle(name), Description: tr.SettingsProvidersAgentModelsRemoveDescription()}
	t.AlertDialogContent(ctx.Key("removal"), &s.removeDialog, &s.removing, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.removing, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.removing, options, u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsRemove(), Variant: u.ButtonDestructive}, false).Clicked() {
				d.removeAgentModel(row)
				ctx.Invalidate()
			}
		})
	})
}

// agentModelPicker chooses a row's agent, model and effort.
func (d *desktop) agentModelPicker(ctx *n.Context, row *agentModelSetting, entries []c.ChatConfigurationProvider) {
	choose := func(selection c.ModelSelection) {
		row.Model = selection
		d.commitAgentModels()
	}
	owner := n.Box(ctx).FillWidth()
	state := n.Local(owner, "model-picker", func() modelPickerState { return modelPickerState{} })
	owner.Children(func() {
		d.modelPicker(ctx, state, modelPickerOptions{
			Entries:   entries,
			Selection: row.Model,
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
