package main

import (
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// composerCategory is a tab above the list of the @ menu. The one for all groups
// has no group.
type composerCategory struct {
	group, label    string
	selected, empty bool // empty means that nothing in the group matches.
}

// composerReferenceGroups lists the groups that @ has anything for, in the order
// of the menu. Files and Chats are always among them, since what there is of them
// is known only by searching.
func composerReferenceGroups(settings *c.ProviderApplicationSettings, entries []c.ChatConfigurationProvider, plugins []c.ChatPlugin) []string {
	var groups []string
	if len(matchingProfiles(settings, "")) > 0 {
		groups = append(groups, "profiles")
	}
	if len(matchingAgents(entries, nil, c.ModelSelection{}, nil, "")) > 0 {
		groups = append(groups, "agents")
	}
	if len(plugins) > 0 {
		groups = append(groups, "plugins")
	}
	return append(groups, "files", "chats")
}

// matches is the number of items in a group that match what was typed.
func (s *chatComposerMenuState) matches(group string) int {
	switch group {
	case "profiles":
		return len(s.profiles)
	case "agents":
		return len(s.agents)
	case "plugins":
		return len(s.plugins)
	case "files":
		return len(s.files)
	case "chats":
		return len(s.chats)
	}
	return 0
}

// shownCategory is the group listed alone. While nothing in the chosen one
// matches, the menu lists all groups, so that Return still picks a match instead
// of sending the message.
func (s *chatComposerMenuState) shownCategory() string {
	if s.matches(s.category) == 0 {
		return ""
	}
	return s.category
}

// switchCategory moves to the next group with a match in the direction of step,
// around the ends. It reports false when there is none to switch between, and the
// key then moves the caret.
func (s *chatComposerMenuState) switchCategory(step int) bool {
	if s.trigger != '@' || len(s.steps) > 0 {
		return false
	}
	choices := []string{""}
	for _, group := range s.groups {
		if s.matches(group) > 0 {
			choices = append(choices, group)
		}
	}
	if len(choices) == 1 {
		return false
	}
	at := slices.Index(choices, s.shownCategory())
	s.chooseCategory(choices[(at+step+len(choices))%len(choices)])
	return true
}

// chooseCategory lists group alone, or all groups if it is empty, from the top.
func (s *chatComposerMenuState) chooseCategory(group string) {
	s.category, s.keptHeight = group, max(s.keptHeight, s.listHeight)
	s.resetSelection()
}

// composerCategories lists the tabs of the @ menu. Files alone need none, nor does
// a list opened from an agent.
func (d *desktop) composerCategories(s *chatComposerMenuState) []composerCategory {
	if s.trigger != '@' || len(s.groups) == 0 || len(s.steps) > 0 {
		return nil
	}
	shown := s.shownCategory()
	categories := []composerCategory{{label: d.tr.QuickSearchCategoriesAll(), selected: shown == ""}}
	for _, group := range s.groups {
		categories = append(categories, composerCategory{group: group, label: d.composerGroupTitle(group), selected: shown == group, empty: s.matches(group) == 0})
	}
	return categories
}

// composerGroupTitle names a group of the Composer's menus.
func (d *desktop) composerGroupTitle(group string) string {
	switch group {
	case "profiles":
		return d.tr.ChatComposerGroupProfiles()
	case "agents":
		return d.tr.ChatComposerGroupAgents()
	case "plugins":
		return d.tr.ChatComposerGroupPlugins()
	case "commands":
		return d.tr.ChatComposerGroupCommands()
	case "files":
		return d.tr.ChatComposerGroupFiles()
	case "chats":
		return d.tr.ChatComposerGroupChats()
	}
	return d.tr.ChatComposerGroupSkills()
}

// composerCategoryTabs draws the tabs above the list. The editor keeps the focus,
// and its left and right arrows switch them too.
func (d *desktop) composerCategoryTabs(ctx *n.Context, state *chatComposerMenuState, categories []composerCategory, open bool) n.Element {
	t := d.theme
	value, spacing, segmented := "", float32(1), false
	items := make([]u.ToggleGroupItem, len(categories))
	for i, category := range categories {
		items[i] = u.ToggleGroupItem{Value: "group:" + category.group, Label: category.label, Disabled: category.empty, Render: func(c *n.Context) {
			text := n.Text(c, category.label).FontWeight(400).SingleLine()
			if category.empty {
				text.TextColor(t.Tokens.Color("faint-foreground"))
			}
		}}
		if category.selected {
			value = items[i].Value
		}
	}
	bar := n.Row(ctx.Key("categories")).FillWidth().Shrink(0).KeepFocus().Padding(8, 8, 7, 8).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge"))
	return bar.Children(func() {
		t.ToggleGroupSingle(ctx, &value, items, u.ToggleGroupOptions{
			Label: d.tr.QuickSearchCategoriesLabel(), Size: "sm", Controlled: true, Disabled: !open, Wrap: true, Spacing: &spacing, Segmented: &segmented, SelectedFill: "state-active",
			OnValueChange: func(next []string) {
				// Pressing the chosen group again leaves it chosen.
				if len(next) > 0 {
					state.chooseCategory(next[0][len("group:"):])
					ctx.Invalidate()
				}
			},
		})
	})
}
