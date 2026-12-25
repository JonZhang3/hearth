package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) saveSourceDraft(s *sourceWorktree) {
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
func (d *desktop) sourceCommitMessageInput(ctx *n.Context, s *sourceWorktree, message *string, label, placeholder, scope string, disabled, canGenerate bool) n.Element {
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

func (d *desktop) generateSourceCommitFor(s *sourceWorktree, scope string, apply func(string)) {
	if s.generating {
		s.generationRevision++
		sourceRead(d, s, "provider.cancelCommitMessageGeneration", c.SourceControlRequest{}, func(_ struct{ Cancelled bool }, err error) {
			if err != nil {
				d.toastError(d.tr.SourceControlCancelCommitMessageGenerationFailed(), err, "errors.generic")
			}
		})
		return
	}
	s.generating, s.commitFailure = true, i18n.UserMessage{}
	revision := s.generationRevision
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
		defer cancel()
		var result struct{ Status, Message string }
		err := d.client.Request(ctx, "provider.generateCommitMessage", map[string]string{"worktreeId": s.id, "scope": scope}, &result)
		mygo.RunOnMain(func() {
			s.generating = false
			if s.generationRevision != revision {
				d.window.Invalidate()
				return
			}
			if err != nil {
				if s.commitOpen {
					s.commitFailure = d.tr.ExplainError(err, "sourceControl.generateCommitMessageFailed")
				} else {
					d.toastError(d.tr.SourceControlGenerateCommitMessageFailed(), err, "sourceControl.generateCommitMessageFailed")
				}
			} else if result.Status == "completed" {
				s.generationRevision++
				apply(result.Message)
			}
			d.window.Invalidate()
		})
	}()
}

type sourceSettings struct {
	loaded, busy        bool
	model               *c.ModelSelection
	prompt, savedPrompt string
	failure             i18n.UserMessage
	// pending holds changes made while a save is in flight; the latest value
	// per key is sent once that save finishes.
	pending map[string]any
	picker  modelPickerState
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
				s.failure = d.tr.ExplainError(err, "userErrors.settings")
			} else {
				s.model, s.prompt, s.savedPrompt = result.CommitMessageModel, result.CommitMessagePrompt, result.CommitMessagePrompt
			}
			d.window.Invalidate()
		})
	}()
}

// saveSourceSettings queues a setting change and sends it, merging changes
// made during an in-flight save into the next request so none are lost.
func (d *desktop) saveSourceSettings(key string, value any) {
	s := &d.settings.source
	if s.pending == nil {
		s.pending = map[string]any{}
	}
	s.pending[key] = value
	d.flushSourceSettings()
}

func (d *desktop) flushSourceSettings() {
	s := &d.settings.source
	if s.busy || len(s.pending) == 0 {
		return
	}
	patch := s.pending
	s.pending = nil
	s.busy, s.failure = true, i18n.UserMessage{}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var result c.ProviderApplicationSettings
		err := d.client.Request(ctx, "provider.applicationSettings.update", map[string]any{"patch": patch}, &result)
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				s.failure = d.tr.ExplainError(err, "userErrors.settings")
			} else {
				s.model = result.CommitMessageModel
				s.savedPrompt = result.CommitMessagePrompt
			}
			d.flushSourceSettings()
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) commitSourcePrompt() {
	s := &d.settings.source
	if !s.loaded || s.prompt == s.savedPrompt {
		return
	}
	d.saveSourceSettings("commitMessagePrompt", s.prompt)
}

// sourceCommitModel is the commit-message model the settings row presents:
// a queued choice wins over the last saved one.
func (s *sourceSettings) sourceCommitModel() c.ModelSelection {
	if value, ok := s.pending["commitMessageModel"]; ok {
		selection, _ := value.(c.ModelSelection)
		return selection
	}
	if s.model == nil {
		return c.ModelSelection{}
	}
	return *s.model
}

func (d *desktop) sourceGenerationSettingsRows() []settingRow {
	t, tr := d.theme, d.tr
	s := &d.settings.source
	return []settingRow{
		{id: "git-commit-model", section: "git", label: tr.SettingsGitSourceControlCommitMessageModel(), description: tr.SettingsGitSourceControlCommitMessageModelDescription(), control: func(ctx *n.Context) {
			d.loadSourceSettings()
			if s.failure.Text != "" {
				d.failureNotice(ctx, "", s.failure)
			}
			// Commit messages are generated by the local Runtime, so the
			// picker offers this machine's enabled Providers.
			entries := []c.ChatConfigurationProvider{}
			for _, entry := range d.chat.catalog {
				if entry.Enabled && entry.Snapshot != nil {
					entries = append(entries, entry)
				}
			}
			settingControl(ctx).Children(func() {
				d.modelPicker(ctx, &s.picker, modelPickerOptions{
					Entries:   entries,
					Selection: s.sourceCommitModel(),
					Loading:   d.chat.catalogLoading,
					Error:     d.chat.catalogFailure,
					Outline:   true,
					Label:     tr.SettingsGitSourceControlCommitMessageModel(),
					Load:      d.loadChatCatalog,
					// Without a choice commit messages use the first available model.
					Default: &modelPickerDefault{
						Label: tr.SettingsModelsAutomatic(), OtherLabel: tr.SettingsProvidersChooseOtherTitleModel(),
						Unavailable: tr.SettingsProvidersTitleModelUnavailable, Select: func() { d.saveSourceSettings("commitMessageModel", nil) },
					},
					Choose: func(entry c.ChatConfigurationProvider, model c.ProviderModel) {
						d.saveSourceSettings("commitMessageModel", core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: model.ID}, model))
					},
					Change: func(next c.ModelSelection) { d.saveSourceSettings("commitMessageModel", next) },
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

// statusPrimary picks Commit or Push for Chat details from the last validated Git state.
func (s *sourceWorktree) statusPrimary(count int) (push, disabled bool) {
	status := s.status
	push = count == 0 && status.Upstream != nil
	blocked := s.busy || s.generating || s.statusFailure.Text != "" || status.Operation != "none"
	if push {
		return true, blocked || status.Ahead <= 0 || status.Behind != 0
	}
	return false, blocked || count == 0
}

func (s *sourceWorktree) openCommitDialog() {
	s.commitDialogMessage = ""
	s.commitIncludeUnstaged = n.CheckOn
	s.commitFailure = i18n.UserMessage{}
	s.commitOpen = true
}

// sourceCommitDialog mounts the active Worktree's commit dialog, which Chat
// details opens through openCommitDialog.
func (d *desktop) sourceCommitDialog(ctx *n.Context) {
	if d.data == nil || d.data.Session == nil || !d.explorerGitEnabled(d.data.Session.WorktreeID) {
		return
	}
	s := d.sourceWorktreeFor(d.data.Session.WorktreeID)
	if s.status == nil {
		return
	}
	t, tr := d.theme, d.tr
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
		if s.commitFailure.Text != "" {
			d.failureNotice(ctx, "", s.commitFailure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
				s.commitOpen = false
			}
			disabled := busy || s.statusFailure.Text != "" || s.status.Operation != "none" || count == 0 || (empty && !modelAvailable)
			button := func(label, icon, followup string, blocked bool) {
				if t.Button(ctx, u.ButtonOptions{Label: label, Disabled: disabled || blocked, Children: func() {
					if s.generating || s.sending != "" {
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

func (d *desktop) submitSourceCommit(s *sourceWorktree, all bool, followup string) {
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

func (d *desktop) submitSourceDialogCommit(s *sourceWorktree, scope, followup string) {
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
