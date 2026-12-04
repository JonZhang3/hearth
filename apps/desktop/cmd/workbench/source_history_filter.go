package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (r *sourceRefs) historyFilterCount() int {
	count := len(r.historyAuthors)
	if r.historyDatePreset != "" && r.historyDatePreset != "all" {
		count++
	}
	return count
}

func sourceHistoryDates(r *sourceRefs, now time.Time) (after, before string) {
	switch r.historyDatePreset {
	case "today", "7d", "30d":
		offset := map[string]int{"today": 0, "7d": -6, "30d": -29}[r.historyDatePreset]
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return day.AddDate(0, 0, offset).UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339)
	case "custom":
		if day, err := time.ParseInLocation(time.DateOnly, r.historyFrom, now.Location()); err == nil {
			after = day.UTC().Format(time.RFC3339)
		}
		if day, err := time.ParseInLocation(time.DateOnly, r.historyTo, now.Location()); err == nil {
			before = day.AddDate(0, 0, 1).UTC().Format(time.RFC3339)
		}
	}
	return after, before
}

func (d *desktop) queueSourceHistorySearch(s *sourceWorktree) {
	r := &s.refs
	if r.historySearchTimer != nil {
		r.historySearchTimer.Stop()
	}
	r.historySearchRevision++
	revision := r.historySearchRevision
	r.historySearchTimer = time.AfterFunc(200*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if r.historySearchRevision == revision {
				r.historySearchTimer = nil
				d.refreshSourceHistory(s, false)
				d.window.Invalidate()
			}
		})
	})
}

func (d *desktop) sourceHistorySearch(ctx *n.Context, s *sourceWorktree) {
	r, t, tr := &s.refs, d.theme, d.tr
	previous := r.historyQuery
	var filter n.Element
	t.InputGroup(ctx, u.InputGroupOptions{Label: tr.SourceControlHistorySearchLabel()}, func(group *u.InputGroupContent) {
		group.Addon(u.InlineStart, func() {
			n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
		})
		group.Input(&r.historyQuery, u.FieldOptions{Label: tr.SourceControlHistorySearchLabel(), Placeholder: tr.SourceControlHistorySearchPlaceholder()})
		group.Addon(u.InlineEnd, func() {
			if r.historyQuery != "" || r.historyFilterCount() > 0 {
				if t.InputGroupButton(ctx, u.ButtonOptions{Label: tr.SourceControlClearHistoryFilters(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
					n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14)
				}}).Clicked() {
					r.historyQuery, r.historyFrom, r.historyTo, r.historyDatePreset = "", "", "", "all"
					r.historyAuthors = nil
					d.queueSourceHistorySearch(s)
				}
			}
			filter = t.InputGroupButton(ctx, u.ButtonOptions{Label: tr.SourceControlHistoryFilters(), Variant: u.ButtonGhost, Size: "icon-xs", Popup: n.PopupDialog, Expanded: r.historyFiltersOpen, Children: func() {
				n.Icon(ctx, icons.Get("FilterHorizontalIcon", false)).Size(16, 16)
				if count := r.historyFilterCount(); count > 0 {
					n.Text(ctx, fmt.Sprint(count)).FontSize(t.UIFontSize - 3).FontFeatures("tnum")
				}
			}})
			if filter.Clicked() {
				r.historyFiltersOpen = !r.historyFiltersOpen
				r.historyAuthorQuery = ""
			}
		})
	}).Margin(6, 3)
	if previous != r.historyQuery {
		d.queueSourceHistorySearch(s)
	}
	t.MorphPopover(ctx, &r.historyFiltersPopup, filter, &r.historyFiltersOpen, 352, tr.SourceControlHistoryFilters(), func() {
		n.Column(ctx).Padding(8).Gap(8).FillWidth().Children(func() {
			n.Text(ctx, tr.SourceControlHistoryAuthors()).FontWeight(500)
			authors := make([]u.CommandItem, 0, len(r.history.Authors))
			for _, author := range r.history.Authors {
				authors = append(authors, u.CommandItem{
					ID: author.Email, Value: author.Name + " " + author.Email, Label: author.Name,
					Content: func() {
						if slices.Contains(r.historyAuthors, author.Email) {
							n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(14, 14)
						} else {
							n.Box(ctx).Size(14, 14).Radius(u.RadiusXS).Border(1, t.Tokens.Color("edge"))
						}
						n.Text(ctx, author.Name).Grow(1).MinWidth(0).SingleLine()
						n.Text(ctx, author.Email).MaxWidth(144).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
					},
				})
			}
			if chosen := t.Command(ctx, &r.historyAuthorCommand, &r.historyAuthorQuery, authors, u.CommandOptions{
				Label: tr.SourceControlHistoryAuthors(), Placeholder: tr.SourceControlHistoryAuthorSearch(),
				Empty: tr.SourceControlHistoryNoAuthors(), MinHeight: 140, MaxHeight: 176, Loop: true, Transparent: true,
			}); chosen != "" && r.historyFiltersOpen {
				if slices.Contains(r.historyAuthors, chosen) {
					r.historyAuthors = slices.DeleteFunc(r.historyAuthors, func(email string) bool { return email == chosen })
				} else {
					r.historyAuthors = append(r.historyAuthors, chosen)
				}
				d.queueSourceHistorySearch(s)
			}
			n.Text(ctx, tr.SourceControlHistoryDate()).FontWeight(500)
			if r.historyDatePreset == "" {
				r.historyDatePreset = "all"
			}
			from, to := r.historyFrom, r.historyTo
			t.SelectChoiceWithOptions(ctx, &r.historyDatePreset, []u.SelectOption{
				{Value: "all", Label: tr.SourceControlHistoryDateAll()},
				{Value: "today", Label: tr.SourceControlHistoryDateToday()},
				{Value: "7d", Label: tr.SourceControlHistoryDate7Days()},
				{Value: "30d", Label: tr.SourceControlHistoryDate30Days()},
				{Value: "custom", Label: tr.SourceControlHistoryDateCustom()},
			}, u.SelectChoiceOptions{Label: tr.SourceControlHistoryDate(), OnValueChange: func([]string) {
				d.queueSourceHistorySearch(s)
			}}).FillWidth()
			invalid := r.historyDatePreset == "custom" && r.historyFrom != "" && r.historyTo != "" && r.historyFrom > r.historyTo
			if r.historyDatePreset == "custom" {
				n.Row(ctx).Gap(8).Children(func() {
					t.Input(ctx, &r.historyFrom, u.FieldOptions{Label: tr.SourceControlHistoryDateFrom(), Placeholder: time.DateOnly, Invalid: invalid}).Grow(1).MinWidth(0)
					t.Input(ctx, &r.historyTo, u.FieldOptions{Label: tr.SourceControlHistoryDateTo(), Placeholder: time.DateOnly, Invalid: invalid}).Grow(1).MinWidth(0)
				})
			}
			if invalid {
				t.FieldError(ctx, tr.SourceControlHistoryDateInvalid())
			} else if from != r.historyFrom || to != r.historyTo {
				d.queueSourceHistorySearch(s)
			}
		})
	})
}

func (d *desktop) sourceHistoryScope(ctx *n.Context, s *sourceWorktree) {
	r, t, tr := &s.refs, d.theme, d.tr
	p := d.sourceHistoryPreferences(s)
	label := tr.SourceControlHistoryRange()
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: p.HistoryFollowComparison,
		Popup: n.PopupDialog, Expanded: r.historyScopeOpen, Children: func() {
			n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14)
		},
	})
	if t.Tooltip(ctx, button, label).Clicked() {
		r.historyScopeOpen = !r.historyScopeOpen
		if r.historyScopeOpen && r.historyContext.Refs == nil && !r.historyLoading {
			d.refreshSourceHistory(s, false)
		}
	}
	t.MorphPopover(ctx, &r.historyScopePopup, button, &r.historyScopeOpen, 320, label, func() {
		n.Column(ctx).Padding(4).Gap(4).Children(func() {
			for _, choice := range []struct{ id, text string }{
				{"auto", tr.SourceControlHistoryRangeAuto()}, {"all", tr.SourceControlHistoryRangeAll()},
			} {
				if t.PopoverOption(ctx, choice.id, choice.text, p.HistoryRefFilter.Mode == choice.id, false, nil).Clicked() {
					d.setSourceHistoryFilter(s, c.SourceControlHistoryRefFilter{Mode: choice.id})
					r.historyScopeOpen = false
				}
			}
			choices := make([]u.SelectOption, 0, len(r.historyContext.Refs))
			for _, ref := range r.historyContext.Refs {
				choices = append(choices, u.SelectOption{Value: ref.FullName, Label: ref.Name})
			}
			refs := slices.Clone(p.HistoryRefFilter.Refs)
			t.SelectChoiceMultiple(ctx, &refs, choices, u.SelectChoiceOptions{
				Label: tr.SourceControlHistoryIndependentRange(), Disabled: len(choices) == 0, Controlled: true,
				OnValueChange: func(refs []string) {
					mode := "custom"
					if len(refs) == 0 {
						mode = "auto"
					}
					d.setSourceHistoryFilter(s, c.SourceControlHistoryRefFilter{Mode: mode, Refs: refs})
				},
			}).FillWidth()
		})
	})
}
