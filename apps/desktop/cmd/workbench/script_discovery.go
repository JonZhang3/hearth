package main

import (
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

func checked(value bool) n.CheckState {
	if value {
		return n.CheckOn
	}
	return n.CheckOff
}
func (d *desktop) scriptDiscoveryPanel(ctx *n.Context, s *scriptEditorState) {
	t, tr, scan := d.theme, d.tr, &s.discovery
	projectID := s.project.Project.ID
	n.Column(ctx).FillWidth().Padding(16, 0, 0, 0).Gap(12).Children(func() {
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			before := s.search
			t.Input(ctx, &s.search, u.FieldOptions{Label: tr.ScriptsSearchCommands(), Placeholder: tr.ScriptsSearchCommands(), Disabled: scan.WorktreeID == ""}).Grow(1).Width(0)
			if before != s.search {
				s.searchChanged = ctx.Now()
			}
			if wait := 200*time.Millisecond - ctx.Now().Sub(s.searchChanged); strings.TrimSpace(s.search) == "" || wait <= 0 {
				scan.Query = s.search
			} else {
				ctx.After(wait)
			}
			options := []u.SelectOption{}
			for _, w := range s.project.Worktrees {
				if w.Availability == "available" {
					options = append(options, u.SelectOption{Value: w.ID, Label: scriptWorktreeName(w)})
				}
			}
			if len(options) > 0 {
				n.Box(ctx).WidthPercent(30).Children(func() {
					old := scan.WorktreeID
					t.SelectChoice(ctx, &scan.WorktreeID, tr.ScriptsScanWorktree(), s.busy, options)
					if old != scan.WorktreeID {
						d.scanCommands(s, scan.WorktreeID)
					}
				})
			} else {
				label := s.project.Project.Name
				if len(options) == 1 {
					label = options[0].Label
				}
				n.Text(ctx, label).MaxWidthPercent(30).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}
			variant := u.ButtonGhost
			if scan.Ecosystem != "all" && scan.Ecosystem != "" || scan.Status != "all" && scan.Status != "" {
				variant = u.ButtonSecondary
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsFilters(), Variant: variant, Size: "icon", Disabled: scan.WorktreeID == "", Expanded: s.filters, Children: func() { n.Icon(ctx, icons.Get("FilterHorizontalIcon", false)).Size(16, 16) }}).Clicked() {
				s.filters = !s.filters
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsRefresh(), Variant: u.ButtonGhost, Size: "icon", Disabled: s.busy || scan.Loading || scan.WorktreeID == "", Children: func() {
				t.RefreshIcon(ctx, scan.Loading)
			}}).Busy(scan.Loading).Clicked() {
				d.scanCommands(s, scan.WorktreeID)
			}
		})
		d.scriptFilters(ctx, s)
	})
	if scan.WorktreeID == "" {
		t.DialogScrollBody(ctx, u.DialogScrollBodyOptions{}).Children(func() { d.scriptEmpty(ctx, tr.ScriptsNoWorktree()) })
	} else {
		visible := scan.Visible()
		selectable := []string{}
		all := true
		for _, original := range visible {
			draft := scan.Drafts[original.ID]
			if scan.Valid(projectID, draft) && !scan.Added(draft.Candidate) {
				selectable = append(selectable, original.ID)
				all = all && scan.Selected[original.ID]
			}
		}
		n.Row(ctx).FillWidth().Padding(12, 0, 0, 0).Gap(8).AlignItems(n.Center).Children(func() {
			state := checked(len(selectable) > 0 && all)
			before := state
			control := t.Checkbox(ctx, &state, u.CheckboxOptions{Label: tr.ScriptsSelectFiltered(), Disabled: len(selectable) == 0 || scan.Loading || s.busy})
			label := t.FieldLabel(ctx, tr.ScriptsSelectFiltered(), u.LabelOptions{Disabled: len(selectable) == 0 || scan.Loading || s.busy})
			control.LabelledBy(label)
			n.Box(ctx).Grow(1)
			n.Text(ctx, fmt.Sprint(len(visible))).TextColor(t.Tokens.Color("muted-foreground"))
			if before != state {
				for _, id := range selectable {
					scan.Select(id, state == n.CheckOn)
				}
			}
		})
		_, height := ctx.Size()
		// A refresh keeps the last results in place, dimmed, so the dialog
		// keeps its height; placeholders appear only before the first results.
		refreshing := scan.Loading && scan.Result != nil
		list := t.DialogScrollBody(ctx, u.DialogScrollBodyOptions{}).MaxHeight(height * .45)
		if refreshing {
			list.Opacity(.5).IgnoreInput(true)
		}
		list.Children(func() {
			n.Column(ctx).FillWidth().MinHeight(128).PaddingX(16).Children(func() {
				if scan.Loading && !refreshing {
					n.Column(ctx).FillWidth().Gap(12).Padding(8).Children(func() {
						for i := 0; i < 3; i++ {
							t.Skeleton(ctx).Height(56).FillWidth()
						}
					})
				} else if len(visible) == 0 {
					label := tr.ScriptsNoDiscoveredCommands()
					if scan.Query != "" || scan.Ecosystem != "all" || scan.Status != "all" {
						label = tr.ScriptsNoMatchingCommands()
					}
					d.scriptEmpty(ctx, label)
				} else {
					directories := []string{}
					groups := map[string][]c.ScriptDiscoveryCandidate{}
					for _, candidate := range visible {
						dir := candidate.WorkingDirectory
						if _, exists := groups[dir]; !exists {
							directories = append(directories, dir)
						}
						groups[dir] = append(groups[dir], candidate)
					}
					for _, dir := range directories {
						n.Column(ctx).Key(dir).FillWidth().Children(func() {
							title := dir
							if dir == "." {
								title = tr.ScriptsRootDirectory()
							}
							n.Text(ctx, title).FillWidth().Padding(8, 12).FontSize(t.CaptionFontSize()).LineHeight((t.UIFontSize + 2) / (t.UIFontSize - 2)).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground")).Background(t.Tokens.Color("popover")).Sticky().Top(0).ZIndex(1).SingleLine()
							for index, original := range groups[dir] {
								d.scriptCandidate(ctx, s, original, index > 0)
							}
						})
					}
				}
			})
		})
	}
	if scan.Error != "" {
		t.FieldError(ctx, scan.Error)
	}
	if s.failure != "" {
		t.FieldError(ctx, s.failure)
	}
	chosen := scan.Chosen(projectID)
	t.DialogFooter(ctx).Children(func() {
		n.Text(ctx, tr.ScriptsSelectedCount(len(chosen))).Grow(1).AlignSelf(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
		if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsCancel(), Variant: u.ButtonOutline, Disabled: s.busy}).Clicked() {
			s.open = false
		}
		if t.Button(ctx, u.ButtonOptions{Label: scriptSaveLabel(d, s, len(chosen)), Disabled: s.busy || scan.Loading || len(chosen) == 0}).Clicked() {
			d.saveCommands(s, chosen, true)
		}
	})
}
func (d *desktop) scriptEmpty(ctx *n.Context, label string) {
	n.Column(ctx).FillWidth().Padding(32, 24).Center().Children(func() {
		n.Text(ctx, label).TextColor(d.theme.Tokens.Color("muted-foreground")).FontSize(d.theme.UIFontSize).TextAlign(n.Center)
	})
}
func (d *desktop) scriptFilters(ctx *n.Context, s *scriptEditorState) {
	t, tr, scan := d.theme, d.tr, &s.discovery
	statuses := []u.SelectOption{{Value: "all", Label: tr.ScriptsAdditionStatusAll()}, {Value: "notAdded", Label: tr.ScriptsAdditionStatusNotAdded()}, {Value: "added", Label: tr.ScriptsAdditionStatusAdded()}, {Value: "selected", Label: tr.ScriptsAdditionStatusSelected()}}
	t.Disclosure(ctx, &s.filterMotion, s.filters, func() {
		n.Row(ctx).FillWidth().Gap(12).Padding(12).Radius(u.RadiusXL).Background(t.Tokens.Color("well")).Children(func() {
			n.Column(ctx).Grow(1).Width(0).Gap(8).Children(func() {
				t.FieldLabel(ctx, tr.ScriptsFilterEcosystem(), u.LabelOptions{})
				values := []string{}
				if scan.Result != nil {
					for _, item := range scan.Result.Candidates {
						if !slices.Contains(values, item.Ecosystem) {
							values = append(values, item.Ecosystem)
						}
					}
				}
				slices.Sort(values)
				options := []u.SelectOption{{Value: "all", Label: tr.ScriptsAllEcosystems()}}
				for _, value := range values {
					options = append(options, u.SelectOption{Value: value, Label: value})
				}
				t.SelectChoice(ctx, &scan.Ecosystem, tr.ScriptsFilterEcosystem(), false, options)
			})
			n.Column(ctx).Grow(1).Width(0).Gap(8).Children(func() {
				t.FieldLabel(ctx, tr.ScriptsFilterAdditionStatus(), u.LabelOptions{})
				t.SelectChoice(ctx, &scan.Status, tr.ScriptsFilterAdditionStatus(), false, statuses)
			})
		})
	})
	if scan.Ecosystem != "all" && scan.Ecosystem != "" || scan.Status != "all" && scan.Status != "" {
		n.Row(ctx).FillWidth().Gap(8).Children(func() {
			chip := func(value, label string, clear func()) {
				if value == "all" || value == "" {
					return
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsRemoveFilter(label), Variant: u.ButtonSecondary, Size: "sm", Children: func() { n.Text(ctx, label); n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(16, 16) }}).Clicked() {
					clear()
				}
			}
			chip(scan.Ecosystem, scan.Ecosystem, func() { scan.Ecosystem = "all" })
			for _, option := range statuses {
				if option.Value == scan.Status {
					chip(scan.Status, option.Label, func() { scan.Status = "all" })
					break
				}
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsClearFilters(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
				scan.Ecosystem = "all"
				scan.Status = "all"
			}
		})
	}
}
func (d *desktop) scriptCandidate(ctx *n.Context, s *scriptEditorState, original c.ScriptDiscoveryCandidate, separator bool) {
	t, tr, scan := d.theme, d.tr, &s.discovery
	draft := scan.Drafts[original.ID]
	if draft == nil {
		return
	}
	candidate := &draft.Candidate
	added, valid := scan.Added(*candidate), scan.Valid(s.project.Project.ID, draft)
	n.Column(ctx).Key(original.ID).FillWidth().Children(func() {
		if separator {
			t.Separator(ctx, false, true).Margin(0, 12, 0, 40)
		}
		n.Row(ctx).FillWidth().Padding(8, 12).Gap(12).Radius(u.RadiusLG).AlignItems(n.Start).Children(func() {
			state := checked(scan.Selected[candidate.ID] && valid && !added)
			before := state
			control := t.Checkbox(ctx, &state, u.CheckboxOptions{Label: candidate.Name, Disabled: s.busy || added || !valid}).AlignSelf(n.Center)
			if before != state {
				scan.Select(candidate.ID, state == n.CheckOn)
			}
			n.Column(ctx).Grow(1).Width(0).Gap(4).Children(func() {
				label := t.FieldLabel(ctx, candidate.Name, u.LabelOptions{}).MaxLines(1)
				control.LabelledBy(label)
				// Shown as chat Markdown shows inline code.
				n.Text(ctx, "").FillWidth().MinWidth(0).SingleLine().Children(func() {
					n.RichText(ctx, t.InlineCodeSpan(candidate.Command))
				})
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					n.Text(ctx, candidate.Ecosystem).FontSize(t.CaptionFontSize()).LineHeight((t.UIFontSize + 2) / (t.UIFontSize - 2)).TextColor(t.Tokens.Color("muted-foreground"))
					n.Box(ctx).Size(1, 12).Background(t.Tokens.Color("edge"))
					n.Text(ctx, strings.Join(candidate.Sources, ", ")).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize()).LineHeight((t.UIFontSize + 2) / (t.UIFontSize - 2)).TextColor(t.Tokens.Color("faint-foreground"))
				})
			})
			label := tr.ScriptsSuggestedCommand()
			if added {
				label = tr.ScriptsAlreadyAdded()
			} else if !valid {
				label = tr.ScriptsNeedsInput()
			} else if candidate.Kind == "defined" {
				label = tr.ScriptsDefinedCommand()
			}
			t.Badge(ctx, u.BadgeOptions{Label: label, Variant: u.ButtonSecondary})
			if t.Button(ctx, u.ButtonOptions{Label: tr.ScriptsDetails() + ": " + candidate.Name, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: s.busy, Expanded: scan.Expanded == candidate.ID, Children: func() {
				icon := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16)
				angle := float32(0)
				if scan.Expanded == candidate.ID {
					angle = 180
				}
				if !ctx.Preferences().ReduceMotion {
					angle = icon.AnimateTo("expand", angle, t.Tokens.Animation("motion-slow", "easing-standard"))
				}
				icon.Rotate(angle)
			}}).AlignSelf(n.Center).Clicked() {
				if scan.Expanded == candidate.ID {
					scan.Expanded = ""
				} else {
					scan.Expanded = candidate.ID
				}
			}
		})
		if scan.Expanded == candidate.ID {
			d.scriptCandidateDetails(ctx, s, draft)
		}
	})
}
func (d *desktop) scriptCandidateDetails(ctx *n.Context, s *scriptEditorState, draft *app.ScriptDiscoveryDraft) {
	t := d.theme
	background := t.Tokens.Color("sunken")
	if t.Tokens.Dark {
		background = t.Tokens.Color("panel")
	}
	// The inset is the parent's padding: margins on a full-width child would
	// push it past the list's edge.
	n.Column(ctx).FillWidth().MinWidth(0).Padding(0, 12, 8, 40).Children(func() {
		d.scriptCandidateDetailsBody(ctx, s, draft, background)
	})
}

func (d *desktop) scriptCandidateDetailsBody(ctx *n.Context, s *scriptEditorState, draft *app.ScriptDiscoveryDraft, background n.Color) {
	t, tr := d.theme, d.tr
	candidate := &draft.Candidate
	details := n.Column(ctx).FillWidth().MinWidth(0).Padding(8, 12).Radius(u.RadiusLG).BorderWidth(1, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).Background(background)
	t.EnterDetails(ctx, details)
	details.Children(func() {
		for _, note := range candidate.Notes {
			label := ""
			switch note {
			case "dynamic":
				label = tr.ScriptsDiscoveryNotesDynamic()
			case "environment":
				label = tr.ScriptsDiscoveryNotesEnvironment()
			case "inferred":
				label = tr.ScriptsDiscoveryNotesInferred()
			case "parameters":
				label = tr.ScriptsDiscoveryNotesParameters()
			case "platform":
				label = tr.ScriptsDiscoveryNotesPlatform()
			}
			n.Text(ctx, label).Padding(8, 12).TextColor(t.Tokens.Color("muted-foreground"))
		}
		firstField := len(candidate.Notes) == 0
		field := func(label string, body func(n.Element)) {
			row := n.Row(ctx).FillWidth().Padding(12).Gap(16)
			if !firstField {
				row.BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge"))
			}
			firstField = false
			row.Children(func() {
				lab := t.FieldLabel(ctx, label, u.LabelOptions{}).Width(144).Padding(6, 0, 0, 0)
				n.Column(ctx).Grow(1).Width(0).Children(func() { body(lab) })
			})
		}
		if len(candidate.Alternatives) > 0 {
			field(tr.ScriptsPackageManager(), func(label n.Element) {
				options := []u.SelectOption{{Value: "", Label: tr.ScriptsChooseManager(), Disabled: true}}
				for _, alt := range candidate.Alternatives {
					options = append(options, u.SelectOption{Value: alt.Command, Label: alt.Label})
				}
				command := ""
				if draft.Reviewed {
					command = candidate.Command
				}
				before := command
				t.SelectChoice(ctx, &command, tr.ScriptsPackageManager(), s.busy, options).LabelledBy(label)
				if command != before && command != "" {
					candidate.Command = command
					draft.Reviewed = true
				}
			})
		}
		field(tr.ScriptsName(), func(label n.Element) {
			t.Input(ctx, &candidate.Name, u.FieldOptions{Label: tr.ScriptsName(), Disabled: s.busy}).LabelledBy(label).MaxLength(80)
		})
		field(tr.ScriptsCommand(), func(label n.Element) {
			before := candidate.Command
			t.Textarea(ctx, &candidate.Command, u.FieldOptions{Label: tr.ScriptsCommand(), Disabled: s.busy}).LabelledBy(label).MaxLength(4000).Lines(1, 8).Font(t.CodeFont).FontSize(t.CodeFontSize)
			if before != candidate.Command {
				draft.Reviewed = !app.ScriptHasPlaceholder(candidate.Command)
			}
		})
		n.Row(ctx).FillWidth().Padding(12).Gap(16).BorderWidth(1, 0, 0, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
			var label, description n.Element
			n.Column(ctx).Width(144).Padding(6, 0, 0, 0).Gap(4).Children(func() {
				label = t.FieldLabel(ctx, tr.ScriptsWorkingDirectory(), u.LabelOptions{})
				description = t.FieldDescription(ctx, tr.ScriptsWorkingDirectoryDescription()).FontSize(t.UIFontSize * 12 / 14)
			})
			input := c.ScriptCreateInput{ProjectID: s.project.Project.ID, Name: candidate.Name, Command: candidate.Command, WorkingDirectory: candidate.WorkingDirectory}
			t.Input(ctx, &candidate.WorkingDirectory, u.FieldOptions{Label: tr.ScriptsWorkingDirectory(), Placeholder: ".", Disabled: s.busy, Invalid: !app.ScriptInputValid(input)}).Grow(1).Width(0).LabelledBy(label).DescribedBy(description).MaxLength(1024)
		})
		if candidate.NeedsInput && len(candidate.Alternatives) == 0 && !app.ScriptHasPlaceholder(candidate.Command) {
			n.Row(ctx).FillWidth().Padding(12).Gap(8).Children(func() {
				value := checked(draft.Reviewed)
				control := t.Checkbox(ctx, &value, u.CheckboxOptions{Label: tr.ScriptsReviewedCommand(), Disabled: s.busy})
				control.LabelledBy(t.FieldLabel(ctx, tr.ScriptsReviewedCommand(), u.LabelOptions{}))
				draft.Reviewed = value == n.CheckOn
			})
		}
	})
}

func scriptWorktreeName(w c.Worktree) string {
	if w.DisplayName != nil && *w.DisplayName != nil {
		return **w.DisplayName
	}
	if w.Branch != nil {
		return *w.Branch
	}
	return w.Path
}
func scriptSaveLabel(d *desktop, s *scriptEditorState, count int) string {
	if s.busy {
		return d.tr.ScriptsAddingCommands()
	}
	return d.tr.ScriptsAddSelected(count)
}
