package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// hearthmateSkillsView is the group with the Skills of the role whose page is open.
// Each role gets a new one, so an answer that comes late changes nothing.
type hearthmateSkillsView struct {
	id   string
	list *c.HearthmateSkills
	err  error

	updating map[string]bool // By folder.
	menu     u.ContextMenuState
	menus    map[string]*u.ContextMenuState // By folder.

	add  hearthmateSkillSearch
	edit hearthmateSkillEdit

	// chosen is the Skill that one of the questions is about.
	chosen                              c.HearthmateSkill
	removing, deleting, confirming      bool
	removeState, deleteState, confirmed u.DialogState
}

// hearthmateSkillSearch is the dialog that offers the Skills of a source.
type hearthmateSkillSearch struct {
	open   bool
	dialog u.DialogState
	title  string
	// link tells that the user enters the source, which is then the text in input.
	// Otherwise input filters what was found in source.
	link          bool
	input, source string
	// started counts searches, so that an older one that ends late is ignored.
	started int
	busy    bool
	found   []c.HearthmateSkillCandidate
	picked  map[string]bool // By path.
	failure i18n.UserMessage
}

// hearthmateSkillEdit is the dialog for a new Skill, or for the SKILL.md in folder.
type hearthmateSkillEdit struct {
	open         bool
	dialog       u.DialogState
	folder, name string
	text         c.HearthmateSkillText
	busy, taken  bool
	// changed tells that the file is no longer the one that was opened. Saving again
	// then replaces it.
	changed bool
	failure i18n.UserMessage
}

// hearthmateSkillsRequest asks the Runtime about the Skills of the open page's role,
// and then calls done if that page is still open. The list shows the answer.
func (d *desktop) hearthmateSkillsRequest(method string, request c.HearthmateSkillsRequest, done func(err error)) {
	v := d.settings.providers.agentModels.skills
	request.ID = v.id
	work := func() {
		var list c.HearthmateSkills
		err := d.client.Request(context.Background(), method, request, &list)
		mygo.RunOnMain(func() {
			if err == nil {
				v.list, v.err = &list, nil
			}
			if done != nil && d.settings.providers.agentModels.skills == v {
				done(err)
			}
			d.window.Invalidate()
		})
	}
	if method == c.HearthmateSkillsListMethod || method == c.HearthmateSkillsCheckMethod {
		go work() // Quitting need not wait for what only reads.
	} else {
		d.runCloseWork(work)
	}
}

// loadHearthmateSkills reads the list, and then looks for updates.
func (d *desktop) loadHearthmateSkills() {
	v := d.settings.providers.agentModels.skills
	if v == nil || d.client == nil {
		return
	}
	d.hearthmateSkillsRequest(c.HearthmateSkillsListMethod, c.HearthmateSkillsRequest{}, func(err error) {
		if v.err = err; err == nil && slices.ContainsFunc(v.list.Skills, func(skill c.HearthmateSkill) bool { return skill.Source != nil }) {
			d.hearthmateSkillsRequest(c.HearthmateSkillsCheckMethod, c.HearthmateSkillsRequest{}, nil)
		}
	})
}

// hearthmateSkills shows the Skills that only this role has. A role has a folder for
// them once it is saved.
func (d *desktop) hearthmateSkills(ctx *n.Context, row *agentModelSetting) {
	s, t, tr := &d.settings.providers.agentModels, d.theme, d.tr
	settings := d.settings.providers.settings
	if row.ID == "" || settings == nil || !slices.ContainsFunc(settings.AgentModels, func(model c.AgentModel) bool { return model.ID == row.ID }) {
		return
	}
	if s.skills == nil || s.skills.id != row.ID {
		s.skills = &hearthmateSkillsView{
			id: row.ID, updating: map[string]bool{}, menus: map[string]*u.ContextMenuState{},
			menu: u.ContextMenuState{FitContent: true, AlignEnd: true},
		}
		d.loadHearthmateSkills()
	}
	v := s.skills
	n.Column(ctx.Key("skills")).FillWidth().Gap(8).Children(func() {
		n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.SettingsSectionsSkills()).Grow(1).FontWeight(500).Role(n.RoleHeading).Level(2)
			add := t.Button(ctx.Key("add"), u.ButtonOptions{Label: tr.SettingsProvidersAgentModelsSkillsAdd(), Variant: u.ButtonGhost, Disabled: v.list == nil, Children: func() {
				n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true)
				n.Text(ctx, tr.CommonAdd())
			}}).TextColor(t.Tokens.Color("muted-foreground"))
			switch t.ContextMenu(ctx, &v.menu, add, []u.ContextMenuAction{
				{ID: "copy", Label: tr.SettingsProvidersAgentModelsSkillsCopy(), Icon: "BookOpen02Icon"},
				{ID: "folder", Label: tr.SettingsProvidersAgentModelsSkillsFolder(), Icon: "Folder01Icon"},
				{ID: "link", Label: tr.SettingsProvidersAgentModelsSkillsLink(), Icon: "Link01Icon"},
				{ID: "new", Label: tr.SettingsProvidersAgentModelsSkillsNew(), Icon: "PencilEdit02Icon"},
			}) {
			case "copy":
				d.openHearthmateSkillSearch(tr.SettingsProvidersAgentModelsSkillsCopy(), c.HearthmateSkillsInstalled)
			case "folder":
				d.chooseHearthmateSkillFolder()
			case "link":
				d.openHearthmateSkillSearch(tr.SettingsProvidersAgentModelsSkillsLink(), "")
			case "new":
				v.edit = hearthmateSkillEdit{open: true}
			}
		})
		if v.err != nil {
			d.errorNotice(ctx, v.err, "userErrors.settings")
		}
		n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Clip().Children(func() {
			if v.list == nil || len(v.list.Skills) == 0 {
				n.Text(ctx, tr.SettingsProvidersAgentModelsSkillsEmpty()).Wrap().Padding(12, 16).TextColor(t.Tokens.Color("muted-foreground"))
				return
			}
			for i, skill := range v.list.Skills {
				if i > 0 {
					d.providerSettingsDivider(ctx.Key("edge:" + skill.Folder))
				}
				d.hearthmateSkillRow(ctx.Key("skill:"+skill.Folder), skill)
			}
		})
	})
	d.hearthmateSkillSearchDialog(ctx)
	d.hearthmateSkillEditDialog(ctx)
	d.hearthmateSkillQuestions(ctx)
}

// hearthmateSkillRow is one Skill. Activating it opens its text.
func (d *desktop) hearthmateSkillRow(ctx *n.Context, skill c.HearthmateSkill) {
	v, t, tr := d.settings.providers.agentModels.skills, d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	row := n.Row(ctx).FillWidth().PaddingEnd(8).Gap(8).AlignItems(n.Center)
	row.Children(func() {
		open := t.ButtonBase(ctx.Key("open"), skill.Unreadable).Label(skill.Name).Row().Grow(1).MinWidth(0).Padding(10, 0, 10, 16).Gap(12).AlignItems(n.Center).FontWeight(400)
		if !skill.Unreadable && (row.Hovered() || open.FocusVisible()) {
			row.Background(t.Tokens.Color("state-hover"))
		}
		open.Children(func() {
			n.Icon(ctx, icons.Get("BookOpen02Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, skill.Name).SingleLine().FontWeight(500).MaxWidthPercent(50).Shrink(0)
			if skill.Unreadable {
				n.Text(ctx, tr.SettingsProvidersAgentModelsSkillsUnreadable()).SingleLine().Grow(1).MinWidth(0).TextColor(t.Tokens.Color("destructive"))
			} else {
				n.Text(ctx, skill.Description).SingleLine().Grow(1).MinWidth(0).TextColor(muted)
			}
		})
		if open.Clicked() {
			d.openHearthmateSkill(skill)
		}
		if skill.Update != nil && skill.Update.Status == "available" {
			label, busy := tr.SettingsSkillsUpdatesUpdate(), v.updating[skill.Folder]
			if t.Button(ctx.Key("update"), u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: busy, InlineStart: busy, Children: func() {
				if busy {
					t.Spinner(ctx, label).Size(12, 12).AccessHidden(true)
				}
				n.Text(ctx, label).SingleLine()
			}}).Shrink(0).Busy(busy).Description(skill.Name).Clicked() {
				if len(skill.Update.Modified) > 0 || skill.Update.Unverified {
					v.chosen, v.confirming = skill, true
				} else {
					d.updateHearthmateSkill(skill)
				}
			}
		}
		menu := v.menus[skill.Folder]
		if menu == nil {
			menu = &u.ContextMenuState{FitContent: true, AlignEnd: true}
			v.menus[skill.Folder] = menu
		}
		more := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.SettingsSkillsMoreActions(), Variant: u.ButtonGhost, Size: "icon", Children: func() {
			n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
		}}).Description(skill.Name).TextColor(muted)
		switch t.ContextMenu(ctx, menu, more, []u.ContextMenuAction{
			{ID: "edit", Label: tr.SettingsProvidersAgentModelsSkillsEdit(), Icon: "PencilEdit02Icon", Disabled: skill.Unreadable},
			{ID: "reveal", Label: tr.SettingsSkillsReveal(), Icon: "FolderOpenIcon"},
			{},
			{ID: "remove", Label: tr.FileExplorerMoveToTrash(), Icon: "Delete02Icon", Destructive: true},
		}) {
		case "edit":
			d.openHearthmateSkill(skill)
		case "reveal":
			d.revealHearthmateSkill(skill)
		case "remove":
			v.chosen, v.removing = skill, true
		}
	})
}

// revealHearthmateSkill shows a Skill's folder in the system's file manager.
func (d *desktop) revealHearthmateSkill(skill c.HearthmateSkill) {
	path := filepath.Join(d.settings.providers.agentModels.skills.list.Directory, skill.Folder)
	go func() {
		if openNativePath(path, true) != nil {
			mygo.RunOnMain(func() {
				d.toasts.Show(u.ToastError, d.tr.SettingsSkillsRevealFailed(), u.ToastOptions{})
				d.window.Invalidate()
			})
		}
	}()
}

// updateHearthmateSkill installs the new version over the changes that skill lists.
func (d *desktop) updateHearthmateSkill(skill c.HearthmateSkill) {
	v := d.settings.providers.agentModels.skills
	v.updating[skill.Folder] = true
	d.hearthmateSkillsRequest(c.HearthmateSkillsUpdateMethod, c.HearthmateSkillsRequest{Folder: skill.Folder, Update: *skill.Update}, func(err error) {
		delete(v.updating, skill.Folder)
		if err == nil {
			d.toasts.Show(u.ToastSuccess, d.tr.SettingsSkillsUpdatesUpdated(skill.Name), u.ToastOptions{})
			return
		}
		message := d.hearthmateSkillFailure(err)
		d.toasts.Show(u.ToastError, d.tr.SettingsSkillsUpdatesFailed(skill.Name), u.ToastOptions{Description: message.Text})
		d.hearthmateSkillsRequest(c.HearthmateSkillsListMethod, c.HearthmateSkillsRequest{}, nil)
	})
}

// hearthmateSkillFailure says why a Skill could not be added or updated.
func (d *desktop) hearthmateSkillFailure(err error) i18n.UserMessage {
	tr := d.tr
	var failure *c.RuntimeError
	if !errors.As(err, &failure) {
		return tr.ExplainError(err, "userErrors.settings")
	}
	switch failure.Code {
	case "SKILL_UPDATE_FAILED":
		return i18n.UserMessage{Text: d.skillUpdateReason(failure.Message)}
	case "SKILL_ADD_FAILED":
		text := d.skillUpdateReason(failure.Message)
		switch failure.Message {
		case "badLink":
			text = tr.SettingsProvidersAgentModelsSkillsBadLink()
		case "noSkills", "remotePathMissing":
			text = tr.SettingsProvidersAgentModelsSkillsNone()
		case "installationFailed":
			text = tr.SettingsProvidersAgentModelsSkillsTooLarge()
		}
		return i18n.UserMessage{Text: text}
	}
	return tr.ExplainError(err, "userErrors.settings")
}

// chooseHearthmateSkillFolder asks for a folder that holds a Skill, or several.
func (d *desktop) chooseHearthmateSkillFolder() {
	v, title := d.settings.providers.agentModels.skills, d.tr.SettingsProvidersAgentModelsSkillsFolder()
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Directory: true})
		mygo.RunOnMain(func() {
			if err != nil {
				d.toastError(title, err, "userErrors.settings")
			} else if len(paths) > 0 && d.settings.providers.agentModels.skills == v {
				d.openHearthmateSkillSearch(title, paths[0])
			}
			d.window.Invalidate()
		})
	})
}

// openHearthmateSkillSearch opens the dialog. Without a source the user enters a link.
func (d *desktop) openHearthmateSkillSearch(title, source string) {
	s := &d.settings.providers.agentModels.skills.add
	*s = hearthmateSkillSearch{open: true, title: title, link: source == "", source: source, started: s.started}
	if source != "" {
		d.findHearthmateSkills()
	}
}

// findHearthmateSkills looks for Skills in the source of the dialog.
func (d *desktop) findHearthmateSkills() {
	v := d.settings.providers.agentModels.skills
	s := &v.add
	if s.link {
		s.source = strings.TrimSpace(s.input)
	}
	s.started++
	started := s.started
	s.busy, s.found, s.picked, s.failure = true, nil, map[string]bool{}, i18n.UserMessage{}
	request := c.HearthmateSkillsRequest{ID: v.id, Source: s.source}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var result c.HearthmateSkillCandidates
		err := d.client.Request(ctx, c.HearthmateSkillsFindMethod, request, &result)
		mygo.RunOnMain(func() {
			if s.started != started {
				return
			}
			s.busy = false
			if err != nil {
				s.failure = d.hearthmateSkillFailure(err)
			} else if s.found = result.Skills; len(s.found) == 1 && !s.found[0].Exists {
				s.picked[s.found[0].Path] = true
			}
			d.window.Invalidate()
		})
	}()
}

// addHearthmateSkills copies the picked Skills to the role.
func (d *desktop) addHearthmateSkills() {
	s := &d.settings.providers.agentModels.skills.add
	picked := slices.DeleteFunc(slices.Clone(s.found), func(item c.HearthmateSkillCandidate) bool { return !s.picked[item.Path] })
	s.busy, s.failure = true, i18n.UserMessage{}
	d.hearthmateSkillsRequest(c.HearthmateSkillsAddMethod, c.HearthmateSkillsRequest{Source: s.source, Skills: picked}, func(err error) {
		s.busy = false
		if err != nil {
			s.failure = d.hearthmateSkillFailure(err)
			return
		}
		s.open = false
	})
}

func (d *desktop) hearthmateSkillSearchDialog(ctx *n.Context) {
	s, t, tr := &d.settings.providers.agentModels.skills.add, d.theme, d.tr
	wasOpen := s.open
	options := u.DialogOptions{Title: s.title, CloseLabel: tr.CommonClose(), Width: 520, AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy || s.found == nil }}
	t.DialogContent(ctx.Key("skill-search"), &s.dialog, &s.open, options, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, s.title) })
		adding := s.busy && s.found != nil
		submitted := false
		if s.link || len(s.found) > 8 {
			label, placeholder := tr.SettingsSkillsFilterPlaceholder(), ""
			if s.link {
				label, placeholder = tr.SettingsProvidersAgentModelsSkillsLink(), tr.SettingsProvidersAgentModelsSkillsLinkPlaceholder()
			}
			input := t.Input(ctx.Key("input"), &s.input, u.FieldOptions{Label: label, Placeholder: cmp.Or(placeholder, label), Disabled: adding}).AutoFocus()
			submitted = s.link && input.Submitted()
			if s.link && strings.TrimSpace(s.input) != s.source && s.source != "" {
				// What was found belongs to another link.
				s.started++
				s.busy, s.source, s.found, s.failure = false, "", nil, i18n.UserMessage{}
			}
		}
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		if s.busy && s.found == nil {
			n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
				t.Spinner(ctx, tr.SettingsPluginsSkillsReading()).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.SettingsPluginsSkillsReading())
			})
		}
		if len(s.found) > 0 {
			d.hearthmateSkillCandidates(ctx, adding)
		}
		picked := 0
		for _, item := range s.found {
			if s.picked[item.Path] {
				picked++
			}
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx.Key("cancel"), u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: adding}).Clicked() {
				s.open = false
			}
			if s.link && s.found == nil {
				label := tr.SettingsProvidersAgentModelsSkillsFind()
				ready := strings.TrimSpace(s.input) != "" && !s.busy
				if (t.Button(ctx.Key("find"), u.ButtonOptions{Label: label, Disabled: !ready}).Clicked() || submitted) && ready {
					d.findHearthmateSkills()
				}
				return
			}
			label := tr.CommonAdd()
			if picked > 0 {
				label = tr.SettingsProvidersAgentModelsSkillsAddCount(picked)
			}
			if t.Button(ctx.Key("add"), u.ButtonOptions{Label: label, Disabled: picked == 0 || s.busy, InlineStart: adding, Children: func() {
				if adding {
					t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
				}
				n.Text(ctx, label).SingleLine()
			}}).Busy(adding).Clicked() {
				d.addHearthmateSkills()
			}
		})
	})
	if wasOpen && !s.open {
		s.started++ // A search that is still running ends unseen.
	}
}

// hearthmateSkillCandidates lists what was found, each with a box to pick it.
func (d *desktop) hearthmateSkillCandidates(ctx *n.Context, disabled bool) {
	s, t, tr := &d.settings.providers.agentModels.skills.add, d.theme, d.tr
	query := ""
	if !s.link {
		query = normalizeSearch(s.input)
	}
	n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Clip().Children(func() {
		n.Scroll(ctx).FillWidth().MaxHeight(360).Children(func() {
			n.Column(ctx).FillWidth().Children(func() {
				shown := 0
				for _, item := range s.found {
					if query != "" && !strings.Contains(normalizeSearch(item.Name+"\n"+item.Description), query) {
						continue
					}
					if shown++; shown > 1 {
						d.providerSettingsDivider(ctx.Key("edge:" + item.Path))
					}
					var notes []string
					if item.Exists {
						notes = append(notes, tr.SettingsProvidersAgentModelsSkillsReplaces())
					}
					// The user's agents have the others already.
					if item.Scripts && s.source != c.HearthmateSkillsInstalled {
						notes = append(notes, tr.SettingsProvidersAgentModelsSkillsScripts())
					}
					if item.Incomplete {
						notes = append(notes, tr.SettingsProvidersAgentModelsSkillsIncomplete())
					}
					n.Row(ctx.Key("item:"+item.Path)).FillWidth().Padding(10, 12).Gap(12).AlignItems(n.Start).Children(func() {
						state := checked(s.picked[item.Path])
						box := t.Checkbox(ctx, &state, u.CheckboxOptions{Label: item.Name, Disabled: disabled}).Margin(2, 0)
						s.picked[item.Path] = state == n.CheckOn
						label := n.Column(ctx).Grow(1).MinWidth(0).Gap(1).Cursor(t.ActionCursor(disabled))
						label.Children(func() {
							n.Text(ctx, item.Name).SingleLine().FontWeight(500).Unselectable()
							if item.Description != "" {
								n.Text(ctx, item.Description).MaxLines(2).TextColor(t.Tokens.Color("muted-foreground")).Unselectable()
							}
							for _, note := range notes {
								n.Text(ctx.Key(note), note).Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("warning-foreground")).Unselectable()
							}
						})
						box.LabelledBy(label)
					})
				}
				if shown == 0 {
					n.Text(ctx, tr.SettingsSkillsNoFilterResults()).Padding(12).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		})
	})
}

// openHearthmateSkill reads a SKILL.md and opens it for editing.
func (d *desktop) openHearthmateSkill(skill c.HearthmateSkill) {
	v := d.settings.providers.agentModels.skills
	go func() {
		var text c.HearthmateSkillText
		err := d.client.Request(context.Background(), c.HearthmateSkillsReadMethod, c.HearthmateSkillsRequest{ID: v.id, Folder: skill.Folder}, &text)
		mygo.RunOnMain(func() {
			if d.settings.providers.agentModels.skills != v || v.edit.open {
				return
			}
			if err != nil {
				d.toastError(d.tr.SettingsSkillsOpenFailed(), err, "userErrors.settings")
			} else {
				text.Previous = text.Markdown
				v.edit = hearthmateSkillEdit{open: true, folder: skill.Folder, name: skill.Name, text: text}
			}
			d.window.Invalidate()
		})
	}()
}

// saveHearthmateSkill writes what the dialog holds, and closes it.
func (d *desktop) saveHearthmateSkill() {
	s := &d.settings.providers.agentModels.skills.edit
	s.busy, s.taken, s.changed, s.failure = true, false, false, i18n.UserMessage{}
	text := s.text
	d.hearthmateSkillsRequest(c.HearthmateSkillsWriteMethod, c.HearthmateSkillsRequest{Folder: s.folder, Text: &text}, func(err error) {
		s.busy = false
		var failure *c.RuntimeError
		switch {
		case err == nil:
			s.open = false
		case errors.As(err, &failure) && failure.Code == "SKILL_EXISTS":
			s.taken = true
		case errors.As(err, &failure) && failure.Code == "SKILL_CHANGED":
			d.reviewHearthmateSkill()
		default:
			s.failure = d.hearthmateSkillFailure(err)
		}
	})
}

// reviewHearthmateSkill keeps what the user wrote after the file changed elsewhere. The
// user can copy it and cancel, or save it over the file as that is now.
func (d *desktop) reviewHearthmateSkill() {
	v := d.settings.providers.agentModels.skills
	s := &v.edit
	s.busy = true
	request := c.HearthmateSkillsRequest{ID: v.id, Folder: s.folder}
	go func() {
		var now c.HearthmateSkillText
		err := d.client.Request(context.Background(), c.HearthmateSkillsReadMethod, request, &now)
		mygo.RunOnMain(func() {
			if s.busy = false; err != nil {
				s.failure = d.hearthmateSkillFailure(err)
			} else {
				s.text.Previous, s.changed = now.Markdown, true
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) hearthmateSkillEditDialog(ctx *n.Context) {
	s, t, tr := &d.settings.providers.agentModels.skills.edit, d.theme, d.tr
	title, ready := s.name, s.text.Markdown != s.text.Previous && strings.TrimSpace(s.text.Markdown) != ""
	if s.folder == "" {
		title = tr.SettingsProvidersAgentModelsSkillsNewTitle()
		ready = strings.TrimSpace(s.text.Name) != "" && strings.TrimSpace(s.text.Description) != "" && strings.TrimSpace(s.text.Instructions) != ""
	}
	options := u.DialogOptions{Title: title, CloseLabel: tr.CommonClose(), Width: 640, Scrollable: true, AllowDismiss: func(reason u.DialogDismissReason) bool {
		// Only the buttons may lose what was written.
		changed := s.text.Markdown != s.text.Previous || s.text.Name+s.text.Description+s.text.Instructions != ""
		return !s.busy && (reason == u.DialogCloseButton || !changed)
	}}
	t.DialogContent(ctx.Key("skill-edit"), &s.dialog, &s.open, options, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title) })
		if s.folder != "" {
			t.Textarea(ctx.Key("markdown"), &s.text.Markdown, u.FieldOptions{Label: title, Disabled: s.busy}).MinHeight(320).Font(t.CodeFont).FontSize(t.CodeFontSize).AutoFocus()
		} else {
			t.FieldGroup(ctx).Children(func() {
				field := func(name string, control func() n.Element) {
					t.Field(ctx.Key(name), u.FieldLayoutOptions{}).Children(func() {
						label := t.FieldLabel(ctx, name, u.LabelOptions{})
						control().LabelledBy(label)
					})
				}
				field(tr.SettingsProvidersAgentModelsName(), func() n.Element {
					input := t.Input(ctx, &s.text.Name, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsName(), Placeholder: tr.SettingsProvidersAgentModelsSkillsNamePlaceholder(), Disabled: s.busy, Invalid: s.taken}).MaxLength(64).AutoFocus()
					if s.taken {
						input.DescribedBy(t.FieldError(ctx, tr.SettingsProvidersAgentModelsSkillsNameTaken()))
					} else if name := strings.TrimSpace(s.text.Name); name != "" && c.SkillFolderName(name) != name {
						// Some agents take no spaces or capital letters.
						input.DescribedBy(t.FieldDescription(ctx, tr.SettingsProvidersAgentModelsSkillsNameSaved(c.SkillFolderName(name))))
					}
					return input
				})
				field(tr.SettingsProvidersAgentModelsSkillsWhen(), func() n.Element {
					return t.Input(ctx, &s.text.Description, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsSkillsWhen(), Placeholder: tr.SettingsProvidersAgentModelsSkillsWhenPlaceholder(), Disabled: s.busy}).MaxLength(1024)
				})
				field(tr.SettingsProvidersAgentModelsSkillsHow(), func() n.Element {
					return t.Textarea(ctx, &s.text.Instructions, u.FieldOptions{Label: tr.SettingsProvidersAgentModelsSkillsHow(), Placeholder: tr.SettingsProvidersAgentModelsSkillsHowPlaceholder(), Disabled: s.busy}).MinHeight(200)
				})
			})
		}
		if s.changed {
			n.Text(ctx.Key("changed"), tr.SettingsProvidersAgentModelsSkillsChanged()).Wrap().TextColor(t.Tokens.Color("warning-foreground")).Role(n.RoleAlert)
		}
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx.Key("cancel"), u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
				s.open = false
			}
			if t.Button(ctx.Key("save"), u.ButtonOptions{Label: tr.CommonSave(), Disabled: !ready || s.busy}).Busy(s.busy).Clicked() {
				d.saveHearthmateSkill()
			}
		})
	})
}

// hearthmateSkillQuestions asks before a Skill goes to the trash, before it is deleted
// because the trash can't take it, and before an update replaces what the user changed.
func (d *desktop) hearthmateSkillQuestions(ctx *n.Context) {
	v, t, tr := d.settings.providers.agentModels.skills, d.theme, d.tr
	ask := func(key string, state *u.DialogState, open *bool, title, description, action string, details []string, confirm func()) {
		options := u.AlertDialogOptions{Title: title, Description: description}
		t.AlertDialogContent(ctx.Key(key), state, open, options, func(n.Element) {
			t.AlertDialogHeader(ctx, options, nil, func() {
				t.AlertDialogTitle(ctx, title)
				t.AlertDialogDescription(ctx, description)
			})
			if len(details) > 0 {
				n.Scroll(ctx).FillWidth().MaxHeight(240).Children(func() {
					n.Column(ctx).FillWidth().Gap(4).Children(func() {
						for _, item := range details {
							n.Text(ctx.Key(item), item).FillWidth()
						}
					})
				})
			}
			t.AlertDialogFooter(ctx, options).Children(func() {
				t.AlertDialogCancel(ctx, open, options, u.ButtonOptions{Label: tr.CommonCancel()})
				if t.AlertDialogAction(ctx, open, options, u.ButtonOptions{Label: action, Variant: u.ButtonDestructive}, false).Clicked() {
					confirm()
				}
			})
		})
	}
	skill := v.chosen
	ask("skill-removal", &v.removeState, &v.removing, tr.FileExplorerTrashTitle(skill.Name), tr.SettingsProvidersAgentModelsSkillsRemoveDescription(), tr.FileExplorerMoveToTrash(), nil, func() { d.removeHearthmateSkill(skill, false) })
	ask("skill-deletion", &v.deleteState, &v.deleting, tr.SettingsProvidersAgentModelsSkillsDeleteTitle(skill.Name), tr.SettingsProvidersAgentModelsSkillsDeleteDescription(), tr.ChatSideDeletePermanently(), nil, func() { d.removeHearthmateSkill(skill, true) })
	if skill.Update != nil {
		description := tr.SettingsSkillsUpdatesConfirmModified()
		if skill.Update.Unverified {
			description = tr.SettingsSkillsUpdatesConfirmUnverified()
		}
		ask("skill-update", &v.confirmed, &v.confirming, tr.SettingsSkillsUpdatesConfirmTitle(skill.Name), description, tr.SettingsSkillsUpdatesUpdate(), skill.Update.Modified, func() { d.updateHearthmateSkill(skill) })
	}
}

// removeHearthmateSkill moves a Skill's folder to the trash, from where the user can put
// it back, or deletes it for good. Not every folder can go there: Windows refuses long paths, and
// some drives have no trash. The user then decides whether to delete it.
func (d *desktop) removeHearthmateSkill(skill c.HearthmateSkill, permanent bool) {
	path := filepath.Join(d.settings.providers.agentModels.skills.list.Directory, skill.Folder)
	v := d.settings.providers.agentModels.skills
	d.runCloseWork(func() {
		remove := mygo.Shell.TrashItem
		if permanent {
			remove = os.RemoveAll
		}
		err := remove(path)
		_, gone := os.Lstat(path)
		mygo.RunOnMain(func() {
			current := d.settings.providers.agentModels.skills == v
			if err != nil && gone == nil && !permanent && current {
				v.chosen, v.deleting = skill, true
			} else if err != nil {
				d.toastError(d.tr.ErrorTitlesRemoveSkill(), err, "userErrors.settings")
			} else if current {
				d.hearthmateSkillsRequest(c.HearthmateSkillsForgetMethod, c.HearthmateSkillsRequest{Folder: skill.Folder}, func(err error) {
					if err != nil {
						d.toastError(d.tr.ErrorTitlesRemoveSkill(), err, "userErrors.settings")
					}
				})
			}
			d.window.Invalidate()
		})
	})
}
