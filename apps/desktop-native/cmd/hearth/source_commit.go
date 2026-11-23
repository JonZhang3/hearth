package main

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) saveSourceDraft(s *sourceWorkspace) {
	if d.preferences == nil {
		return
	}
	d.preferences.Update(func(p *app.Preferences) {
		if p.SourceCommitDrafts == nil {
			p.SourceCommitDrafts = map[string]string{}
		}
		if s.message == "" {
			delete(p.SourceCommitDrafts, s.id)
		} else {
			p.SourceCommitDrafts[s.id] = s.message
		}
	})
}

// sourceCommitMessageInput shares the editor and generation control across both draft owners.
func (d *desktop) sourceCommitMessageInput(ctx *n.Context, s *sourceWorkspace, message *string, label, placeholder, scope string, disabled, canGenerate bool) n.Element {
	t, tr := d.theme, d.tr
	var input n.Element
	n.Box(ctx).FillWidth().Children(func() {
		before := *message
		lineHeight := t.UIFontSize + 6
		if width, _ := ctx.Size(); width < 768 {
			lineHeight = t.UIFontSize + 10
		}
		input = t.Textarea(ctx, message, u.FieldOptions{Label: label, Placeholder: placeholder, Disabled: disabled}).
			FillWidth().MinHeight(2*lineHeight+18).MaxHeight(6*lineHeight+18).Lines(2, 6).Padding(8, 36, 8, 12)
		if before != *message {
			s.generationRevision++
			if message == &s.message {
				d.saveSourceDraft(s)
			}
		}

		label := tr.SourceControlGenerateCommitMessage()
		tooltip := label
		if s.generating {
			label = tr.SourceControlCancelCommitMessageGeneration()
			tooltip = label
		} else if !canGenerate {
			tooltip = tr.SourceControlGenerateCommitMessageUnavailable()
		}
		control := n.Box(ctx.Key("commit-generation")).Absolute().Right(6).Top(6)
		control.Children(func() {
			button := t.Button(ctx, u.ButtonOptions{
				Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: !s.generating && !canGenerate,
				Children: func() {
					switch {
					case !s.generating:
						n.Icon(ctx, icons.Get("ArtificialIntelligence08Icon", false)).Size(16, 16).AccessHidden(true)
					case control.Hovered():
						n.Icon(ctx, icons.Get("StopCircleIcon", false)).Size(16, 16).TextColor(t.Tokens.Color("destructive")).AccessHidden(true)
					default:
						t.Spinner(ctx, "").AccessHidden(true)
					}
				},
			})
			anchor := button
			if !s.generating && !canGenerate {
				// Disabled buttons do not receive hover in MyGo.
				button.Description(tooltip)
				anchor = control
			}
			t.TooltipWithOptions(ctx, anchor, tooltip, u.TooltipOptions{Side: n.AnchorLeft})
			if button.Clicked() {
				d.generateSourceCommitFor(s, scope, func(generated string) {
					*message = generated
					if message == &s.message {
						d.saveSourceDraft(s)
					}
				})
			}
		})
	})
	return input
}

func (d *desktop) generateSourceCommitFor(s *sourceWorkspace, scope string, apply func(string)) {
	if s.generating {
		s.generationRevision++
		sourceRead(d, s, "provider.cancelCommitMessageGeneration", c.SourceControlRequest{}, func(_ struct{ Cancelled bool }, err error) {
			if err != nil {
				s.failure = d.tr.SourceControlCancelCommitMessageGenerationFailed()
			}
		})
		return
	}
	s.generating, s.failure = true, ""
	revision := s.generationRevision
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
		defer cancel()
		var result struct{ Status, Message string }
		err := d.client.Request(ctx, "provider.generateCommitMessage", map[string]string{"workspaceId": s.id, "scope": scope}, &result)
		mygo.RunOnMain(func() {
			s.generating = false
			if s.generationRevision != revision {
				d.window.Invalidate()
				return
			}
			if err != nil {
				s.failure = d.tr.UserError(err, "sourceControl.generateCommitMessageFailed")
			} else if result.Status == "completed" {
				s.generationRevision++
				apply(result.Message)
			}
			d.window.Invalidate()
		})
	}()
}

type sourceSettings struct {
	loaded, busy                 bool
	model                        *c.ModelSelection
	prompt, savedPrompt, failure string
	promptPending, modelOpen     bool
	picker                       u.MorphPopoverState
}

func (d *desktop) loadSourceSettings() {
	s := &d.settings.source
	if s.loaded {
		return
	}
	s.loaded = true
	d.loadChatCatalog()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var result c.ProviderApplicationSettings
		err := d.client.Request(ctx, "provider.applicationSettings.get", struct{}{}, &result)
		mygo.RunOnMain(func() {
			if err != nil {
				s.failure = d.tr.UserError(err, "sourceControl.notifications.refreshFailed")
			} else {
				s.model, s.prompt, s.savedPrompt = result.CommitMessageModel, result.CommitMessagePrompt, result.CommitMessagePrompt
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) saveSourceSettings(key string, value any) {
	s := &d.settings.source
	if s.busy {
		return
	}
	s.busy, s.failure = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var result c.ProviderApplicationSettings
		err := d.client.Request(ctx, "provider.applicationSettings.update", map[string]any{"patch": map[string]any{key: value}}, &result)
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				s.failure = d.tr.UserError(err, "sourceControl.notifications.refreshFailed")
			} else {
				s.model = result.CommitMessageModel
				s.savedPrompt = result.CommitMessagePrompt
			}
			if s.promptPending {
				s.promptPending = false
				d.commitSourcePrompt()
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) commitSourcePrompt() {
	s := &d.settings.source
	if !s.loaded || s.prompt == s.savedPrompt {
		return
	}
	if s.busy {
		s.promptPending = true
		return
	}
	d.saveSourceSettings("commitMessagePrompt", s.prompt)
}

func (d *desktop) sourceGenerationSettingsRows() []settingRow {
	t, tr := d.theme, d.tr
	s := &d.settings.source
	return []settingRow{
		{id: "git-commit-model", section: "git", label: tr.SettingsGitSourceControlCommitMessageModel(), description: tr.SettingsGitSourceControlCommitMessageModelDescription(), control: func(ctx *n.Context) {
			d.loadSourceSettings()
			if s.failure != "" {
				t.FieldError(ctx, s.failure)
			}
			choices := []u.SelectOption{{Value: "", Label: tr.ChatComposerAutoReasoning()}}
			models := map[string]c.ModelSelection{}
			var chosen *c.ProviderModel
			for _, provider := range d.chat.catalog {
				if !provider.Enabled || provider.Snapshot == nil {
					continue
				}
				for i := range provider.Snapshot.Models {
					model := &provider.Snapshot.Models[i]
					if model.Availability == "unavailable" {
						continue
					}
					id := provider.InstanceID + "\x00" + model.ID
					choices = append(choices, u.SelectOption{Value: id, Label: provider.DisplayName + " · " + model.Name})
					models[id] = core.NormalizeModelSelection(c.ModelSelection{InstanceID: provider.InstanceID, Model: model.ID}, *model)
					if s.model != nil && s.model.InstanceID == provider.InstanceID && s.model.Model == model.ID {
						chosen = model
					}
				}
			}
			value := ""
			if s.model != nil {
				value = s.model.InstanceID + "\x00" + s.model.Model
			}
			label := tr.SettingsGitSourceControlCommitMessageModel()
			display := tr.ChatComposerAutoReasoning()
			if chosen != nil {
				display = chosen.Name
				if effort := core.GetReasoningEffort(s.model); effort != "" {
					display += " " + tr.ReasoningEffortLabel(effort)
				}
			}
			trigger := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: len(models) == 0, Children: func() {
				n.Text(ctx, display).SingleLine().Grow(1).MinWidth(0)
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14)
			}}).Width(240).MinWidth(0).Radius(u.RadiusFull)
			if trigger.Clicked() {
				s.modelOpen = !s.modelOpen
			}
			t.MorphPopover(ctx, &s.picker, trigger, &s.modelOpen, 280, label, func() {
				n.Column(ctx).FillWidth().Gap(6).Padding(5).Children(func() {
					next := value
					t.SelectChoiceWithOptions(ctx, &next, choices, u.SelectChoiceOptions{Label: tr.SettingsGitSourceControlCommitMessageModel(), PanelWidth: 220, Disabled: s.busy})
					if next != value {
						if model, ok := models[next]; ok {
							d.saveSourceSettings("commitMessageModel", model)
						} else if next == "" {
							d.saveSourceSettings("commitMessageModel", nil)
						}
					}
					if chosen == nil {
						return
					}
					setOption := func(key string, value any) {
						model := *s.model
						model.Options = maps.Clone(s.model.Options)
						if model.Options == nil {
							model.Options = make(map[string]any)
						}
						model.Options[key] = value
						d.saveSourceSettings("commitMessageModel", core.NormalizeModelSelection(model, *chosen))
					}
					if len(chosen.ReasoningEfforts) > 0 || chosen.SupportsAutoReasoning {
						choices := make([]u.SelectOption, 0, len(chosen.ReasoningEfforts))
						if chosen.SupportsAutoReasoning {
							choices = append(choices, u.SelectOption{Value: "auto", Label: tr.ChatComposerAutoReasoning()})
						}
						for _, effort := range chosen.ReasoningEfforts {
							choices = append(choices, u.SelectOption{Value: effort, Label: tr.ReasoningEffortLabel(effort)})
						}
						before := core.GetReasoningEffort(s.model)
						if core.GetReasoningAuto(s.model) {
							before = "auto"
						}
						effort := before
						t.SelectChoiceWithOptions(ctx, &effort, choices, u.SelectChoiceOptions{Label: tr.SettingsReasoningEffort(), PanelWidth: 220, Disabled: s.busy})
						if effort != before {
							model := *s.model
							model.Options = maps.Clone(s.model.Options)
							if model.Options == nil {
								model.Options = make(map[string]any)
							}
							model.Options[core.ReasoningAutoOptionID] = effort == "auto"
							if effort != "auto" {
								model.Options[core.ReasoningEffortOptionID] = effort
							}
							d.saveSourceSettings("commitMessageModel", core.NormalizeModelSelection(model, *chosen))
						}
					}
					if len(chosen.VariantOptions) > 0 {
						options := []u.SelectOption{{Value: "", Label: tr.ChatComposerDefaultVariant()}}
						for _, variant := range chosen.VariantOptions {
							options = append(options, u.SelectOption{Value: variant, Label: variant})
						}
						before := core.GetModelVariant(s.model)
						variant := before
						t.SelectChoiceWithOptions(ctx, &variant, options, u.SelectChoiceOptions{Label: tr.ChatComposerVariant(), PanelWidth: 220, Disabled: s.busy})
						if variant != before {
							setOption(core.ModelVariantOptionID, variant)
						}
					}
					if len(chosen.ServiceTiers) > 0 {
						fast := core.GetFastMode(s.model) != ""
						if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerFastMode(), Variant: u.ButtonToggle, Selected: fast, Disabled: s.busy}).Clicked() {
							d.saveSourceSettings("commitMessageModel", core.ToggleFastModeSelection(*s.model, *chosen))
						}
					}
				})
			})
		}},
		{id: "git-commit-prompt", section: "git", stacked: true, label: tr.SettingsGitSourceControlCommitMessagePrompt(), description: tr.SettingsGitSourceControlCommitMessagePromptDescription(), control: func(ctx *n.Context) {
			d.loadSourceSettings()
			owner := n.Box(ctx).FillWidth().TabStop(false)
			owner.Children(func() {
				input := t.Textarea(ctx, &s.prompt, u.FieldOptions{Label: tr.SettingsGitSourceControlCommitMessagePrompt()}).FillWidth().Lines(4, 6).MaxLength(4000)
				if input.Shortcut(0, n.KeyEscape) {
					s.prompt = s.savedPrompt
					owner.Focus()
				}
				if input.FocusLeft() {
					d.commitSourcePrompt()
				}
			})
		}},
	}
}

// Both status surfaces choose the same action from the last validated Git state.
func (s *sourceWorkspace) statusPrimary(count int) (push, disabled bool) {
	status := s.status
	push = count == 0 && status.Upstream != nil
	blocked := s.busy || s.generating || s.statusFailure != "" || status.Operation != "none"
	if push {
		return true, blocked || status.Ahead <= 0 || status.Behind != 0
	}
	return false, blocked || count == 0
}

func (s *sourceWorkspace) openCommitDialog() {
	s.commitDialogMessage = ""
	s.commitIncludeUnstaged = n.CheckOn
	s.failure = ""
	s.commitOpen = true
}

func (d *desktop) sourceStatusBar(ctx *n.Context, available float32) {
	if d.data == nil || d.data.Session == nil || !d.explorerGitEnabled(d.data.Session.WorkspaceID) {
		return
	}
	s := d.sourceWorkspaceFor(d.data.Session.WorkspaceID)
	if s.status == nil {
		return
	}
	t, tr := d.theme, d.tr
	paths := map[string]bool{}
	for _, entry := range s.status.Entries {
		paths[entry.Path] = true
	}
	push, disabled := s.statusPrimary(len(paths))
	label, icon := tr.SourceControlCommitOrPush(), "GitCommitHorizontalIcon"
	if push {
		icon = "CloudUploadIcon"
	}
	measure := func(label string) float32 {
		width, _ := ctx.MeasureText(0, n.Span{Text: label, Font: t.UIFont, Size: t.UIFontSize - 2, Weight: 500})
		return width
	}
	fullWidth := 16 + 22 + 14 + 4 + measure(label)
	changes := tr.SourceControlUncommittedChanges(len(paths))
	if len(paths) > 0 {
		fullWidth += 4 + 22 + measure(changes)
	}
	compact := available < fullWidth
	size := "xs"
	if compact {
		size = "icon-xs"
	}
	n.Row(ctx).Shrink(0).PaddingX(8).Gap(4).AlignItems(n.Center).Children(func() {
		if len(paths) > 0 {
			options := u.ButtonOptions{Label: changes, Size: size, Variant: u.ButtonGhost}
			if compact {
				options.Children = func() { n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14).AccessHidden(true) }
			}
			changed := t.Button(ctx.Key("changes"), options)
			if compact {
				t.Tooltip(ctx, changed, changes)
			}
			if changed.Clicked() {
				d.openWorkspaceTool(s.id, "source-control")
			}
		}
		tooltip := label
		if s.status.Operation != "none" {
			tooltip = tr.SourceControlOperationActive(s.status.Operation)
		}
		var labelText n.Element
		button := t.Button(ctx.Key("primary"), u.ButtonOptions{Label: label, Size: size, Variant: u.ButtonOutline, Disabled: disabled, Children: func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
			if !compact {
				labelText = n.Text(ctx, label).MaxLines(1)
			}
		}})
		t.ShowsLabel(button, labelText, label)
		if t.Tooltip(ctx, button, tooltip).Clicked() {
			if push {
				d.sourceAction(s, "git.remote", c.SourceControlRequest{Action: "push"})
			} else {
				s.openCommitDialog()
			}
		}
	})
	t.DialogContent(ctx, &s.commitDialog, &s.commitOpen, u.DialogOptions{
		Title: tr.SourceControlCommitDialogTitle(), Description: tr.SourceControlCommitDialogDescription(),
		CloseLabel: tr.CommonClose(), Width: 448,
		AllowDismiss: func(u.DialogDismissReason) bool { return !s.busy && !s.generating },
	}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.SourceControlCommitDialogTitle())
			t.DialogDescription(ctx, tr.SourceControlCommitDialogDescription())
		})
		label := tr.SourceControlDetachedHead()
		if s.status.Branch != nil {
			label = *s.status.Branch
		}
		n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
			n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, label).SingleLine().MinWidth(0).FontWeight(500)
		})
		hasUnstaged := sourceHasArea(s, "unstaged") || sourceHasArea(s, "untracked") || sourceHasArea(s, "conflict")
		includeWorkingTree := hasUnstaged && s.commitIncludeUnstaged == n.CheckOn
		scope := "staged"
		stats := s.status.Entries
		if includeWorkingTree {
			scope = "working-tree"
		} else {
			stats = slices.DeleteFunc(slices.Clone(stats), func(e c.SourceControlChange) bool { return e.Area != "staged" })
		}
		count, added, deleted := sourceChangeTotals(&c.SourceControlStatus{Entries: stats})
		d.loadSourceSettings()
		modelAvailable := d.canGenerateSourceCommit()
		empty := strings.TrimSpace(s.commitDialogMessage) == ""
		busy := s.busy || s.generating || d.resourceRestartActive()
		n.Column(ctx).FillWidth().Gap(14).Children(func() {
			n.Column(ctx).FillWidth().Gap(8).Children(func() {
				label := tr.SourceControlCommitMessageOptional()
				fieldLabel := t.FieldLabel(ctx, label, u.LabelOptions{})
				d.sourceCommitMessageInput(ctx, s, &s.commitDialogMessage, label, tr.SourceControlCommitMessageAutoPlaceholder(), scope, busy,
					!s.busy && count > 0 && empty && modelAvailable).LabelledBy(fieldLabel)
				if !modelAvailable && empty {
					t.FieldDescription(ctx, tr.SourceControlManualCommitMessageRequired())
				}
			})
			if hasUnstaged {
				n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
					label := tr.SourceControlIncludeUnstagedChanges()
					checkbox := t.Checkbox(ctx, &s.commitIncludeUnstaged, u.CheckboxOptions{Label: label, Disabled: busy})
					checkbox.LabelledBy(t.FieldLabel(ctx, label, u.LabelOptions{Disabled: busy}))
				})
			}
		})
		t.Separator(ctx, false, true)
		n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.SourceControlSelectedChanges(count)).Grow(1).MinWidth(0)
			n.Text(ctx, "+"+d.formatCount(added)).Font(t.CodeFont).FontSize(t.UIFontSize).FontFeatures("tnum").TextColor(t.Tokens.Color("git-added"))
			n.Text(ctx, "−"+d.formatCount(deleted)).Font(t.CodeFont).FontSize(t.UIFontSize).FontFeatures("tnum").TextColor(t.Tokens.Color("git-deleted"))
		})
		if s.failure != "" {
			t.FieldError(ctx, s.failure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
				s.commitOpen = false
			}
			disabled := busy || s.statusFailure != "" || s.status.Operation != "none" || count == 0 || (empty && !modelAvailable)
			button := func(label, icon, followup string, blocked bool) {
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: disabled || blocked, Children: func() {
					if s.generating {
						t.Spinner(ctx, "").AccessHidden(true)
					} else {
						n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
					}
					n.Text(ctx, label).SingleLine()
				}}).Clicked() {
					d.submitSourceDialogCommit(s, scope, followup)
				}
			}
			button(tr.SourceControlCommit(), "GitCommitHorizontalIcon", "", false)
			if s.status.Upstream != nil {
				button(tr.SourceControlCommitPush(), "CloudUploadIcon", "push", s.status.Behind > 0)
			}
		})
	})
}

func (d *desktop) submitSourceCommit(s *sourceWorkspace, all bool, followup string) {
	if s.busy {
		return
	}
	message := strings.TrimSpace(s.message)
	if message == "" {
		return
	}
	in := c.SourceControlRequest{All: all, Action: followup, Amend: s.amend, Signoff: s.signoff, Message: message}
	d.runSourceAction(s, "git.commit", in, false, func(err error) {
		if err == nil && strings.TrimSpace(s.message) == message {
			s.message = ""
			s.generationRevision++
			d.saveSourceDraft(s)
			s.amend = false
		}
	})
}

func (d *desktop) submitSourceDialogCommit(s *sourceWorkspace, scope, followup string) {
	if d.resourceRestartActive() {
		return
	}
	commit := func(message string) {
		message = strings.TrimSpace(message)
		if !s.commitOpen || message == "" {
			return
		}
		in := c.SourceControlRequest{All: scope == "working-tree", Action: followup, Message: message}
		d.runSourceAction(s, "git.commit", in, false, func(err error) {
			if err == nil {
				s.commitOpen = false
			}
		})
	}
	if message := strings.TrimSpace(s.commitDialogMessage); message != "" {
		commit(message)
	} else {
		d.generateSourceCommitFor(s, scope, func(generated string) {
			s.commitDialogMessage = generated
			commit(generated)
		})
	}
}

func (d *desktop) canGenerateSourceCommit() bool {
	selected := d.settings.source.model
	if selected == nil {
		return false
	}
	for _, provider := range d.chat.catalog {
		if !provider.Enabled || provider.Snapshot == nil || provider.Snapshot.Status != "ready" {
			continue
		}
		if selected.InstanceID != provider.InstanceID {
			continue
		}
		for _, model := range provider.Snapshot.Models {
			if model.Availability != "unavailable" && selected.Model == model.ID {
				return true
			}
		}
	}
	return false
}
