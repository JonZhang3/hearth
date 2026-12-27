package main

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

type skillSettingsView struct {
	inventory                  *c.SkillInventory
	loading, dirty, subscribed bool
	query, scope, provider     string
	err, detailErr             error
	selected, markdown         string
	detailOpen, detailLoading  bool
	metadataOpen               bool
	unused                     bool            // Show only Skills without a recent use.
	pending                    map[string]bool // Switches being saved, by Skill ID.
	removing                   *c.DiscoveredSkill
	removeOpen, removeBusy     bool
	removeChanged              bool // The dialog shows other items than before.
	removeErr                  error
	remove                     u.DialogState
	checking, outdated         bool            // Looking for updates; show only Skills that have one.
	checkedAt                  time.Time       // When the last look for updates ended.
	updating                   map[string]bool // Being updated, by Skill ID.
	confirming                 *c.DiscoveredSkill
	confirmOpen                bool
	confirmChanged             bool // The dialog shows other changes than before.
	confirm                    u.DialogState
	confirmList                n.ListState
	more                       u.ContextMenuState
	detailVersion              uint64
	detail                     u.DialogState
}

func (d *desktop) loadSettingsSkills(force bool) {
	s := &d.settings.skills
	if d.client == nil {
		return
	}
	if !s.subscribed {
		s.subscribed = true
		d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
			switch event.Event.Type {
			case "provider.skills.changed", "provider.changed":
				mygo.RunOnMain(func() {
					s.dirty = true
					if d.settings.open && (d.settings.section == "skills" || d.settings.query != "") {
						d.loadSettingsSkills(false)
					}
				})
			}
		})
	}
	if s.loading {
		return
	}
	s.loading, s.dirty, s.err = true, false, nil
	go func() {
		var inventory c.SkillInventory
		err := d.client.Request(context.Background(), "provider.skills.list", map[string]bool{"forceReload": force}, &inventory)
		mygo.RunOnMain(func() {
			s.loading, s.err = false, err
			if err == nil {
				s.inventory = &inventory
			}
			if s.dirty && d.settings.open && (d.settings.section == "skills" || d.settings.query != "") {
				d.loadSettingsSkills(false)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) skillSearchRows() []settingRow {
	s := &d.settings.skills
	tr := d.tr
	rows := []settingRow{{id: "settings-skills", section: "skills", label: tr.SettingsSkillsTitle(), description: tr.SettingsSkillsDescription(), keywords: []string{"skills", "agent skills"}, searchOnly: true}}
	if s.inventory != nil {
		for _, skill := range s.inventory.Skills {
			keywords := []string{skill.Scope, d.skillSourceLabel(skill)}
			for _, p := range skill.Providers {
				keywords = append(keywords, p.DisplayName)
			}
			rows = append(rows, settingRow{id: "skill-" + skill.ID, section: "skills", label: skill.Name, description: skill.Description, keywords: keywords, searchOnly: true})
		}
	}
	return rows
}

func (d *desktop) settingsSkillsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	if (s.inventory == nil && s.err == nil || s.dirty) && !s.loading {
		d.loadSettingsSkills(false)
	}
	if s.inventory != nil && !s.checking && ctx.Now().Sub(s.checkedAt) > skillUpdateInterval {
		d.checkSkillUpdates(false)
	}
	if s.scope == "" {
		s.scope = "all"
	}
	if s.provider == "" {
		s.provider = "all"
	}
	scopes := []string{"personal", "plugin", "builtin", "managed"}
	labels := []string{tr.SettingsSkillsFiltersPersonal(), tr.SettingsSkillsFiltersPlugin(), tr.SettingsSkillsFiltersBuiltin(), tr.SettingsSkillsFiltersManaged()}
	groupLabels := []func(int) string{tr.SettingsSkillsGroupsPersonal, tr.SettingsSkillsGroupsPlugin, tr.SettingsSkillsGroupsBuiltin, tr.SettingsSkillsGroupsManaged}
	var skills []c.DiscoveredSkill
	unused := false
	if s.inventory != nil {
		skills = slices.Clone(s.inventory.Skills)
		unused = s.unused && s.inventory.UsageReady
	}
	outdated := 0
	for _, skill := range skills {
		if skillOutdated(skill) {
			outdated++
		}
	}
	if outdated == 0 {
		s.outdated = false
	}
	for i := range skills {
		if enabled, ok := s.pending[skills[i].ID]; ok {
			skills[i].Enabled = enabled
		}
	}
	now := ctx.Now()
	providers := map[string]c.SkillProvider{}
	groups := map[string][]c.DiscoveredSkill{}
	query := normalizeSearch(s.query)
	for _, skill := range skills {
		for _, p := range skill.Providers {
			providers[p.InstanceID] = p
		}
	}
	if _, ok := providers[s.provider]; !ok {
		s.provider = "all"
	}
	for _, skill := range skills {
		if unused && !skillUnused(skill, now) || s.outdated && !skillOutdated(skill) {
			continue
		}
		match := s.provider == "all"
		names := []string{skill.Name, skill.Description, d.skillSourceLabel(skill)}
		for _, p := range skill.Providers {
			match = match || p.InstanceID == s.provider
			names = append(names, p.DisplayName)
		}
		if match && (s.scope == "all" || s.scope == skill.Scope) && (query == "" || slices.ContainsFunc(names, func(value string) bool { return strings.Contains(normalizeSearch(value), query) })) {
			groups[skill.Scope] = append(groups[skill.Scope], skill)
		}
	}
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Column(ctx).FillWidth().Gap(8).Children(func() {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Baseline).Children(func() {
				d.settingsPageTitle(ctx, tr.SettingsSkillsTitle(), "settings-skills")
				n.Text(ctx, tr.SettingsSkillsCount(len(skills))).Shrink(0).FontWeight(400).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			})
			n.Text(ctx, tr.SettingsSkillsDescription()).FillWidth().MaxWidth(672).FixedLineHeight(t.UIFontSize * 1.5).TextColor(t.Tokens.Color("muted-foreground"))
		})
		n.Row(ctx).FillWidth().Gap(12).Wrap().AlignItems(n.Center).Justify(n.End).Children(func() {
			label := tr.SettingsSkillsFilterPlaceholder()
			t.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
				g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(12)
				g.Input(&s.query, u.FieldOptions{Label: label, Placeholder: label})
			}).Grow(1).Width(256).MinWidth(min(width, 160))
			label = tr.SettingsSkillsUpdatesCheck()
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: s.checking || s.inventory == nil, InlineStart: s.checking, Children: func() {
				if s.checking {
					t.Spinner(ctx, tr.SettingsSkillsUpdatesChecking()).Size(14, 14).AccessHidden(true)
				}
				n.Text(ctx, label).SingleLine()
			}}).Busy(s.checking).Clicked() {
				d.checkSkillUpdates(true)
			}
			if d.providerRefreshButton(ctx, tr.SettingsSkillsRefresh(), "icon", s.loading, s.loading) {
				d.loadSettingsSkills(true)
			}
		})
		filters := n.Row(ctx).FillWidth().Gap(12).Wrap().AlignItems(n.Center).Justify(n.SpaceBetween)
		if width < 460 {
			filters.Column().AlignItems(n.Start)
		}
		filters.Children(func() {
			filterItem := func(value, label string) u.ToggleGroupItem {
				return u.ToggleGroupItem{Value: value, Label: label, Render: func(c *n.Context) {
					n.Text(c, label).FontWeight(400).SingleLine()
				}}
			}
			items := []u.ToggleGroupItem{filterItem("all", tr.SettingsSkillsFiltersAll())}
			for i, scope := range scopes {
				items = append(items, filterItem(scope, labels[i]))
			}
			spacing, segmented := float32(1), false
			t.ToggleGroupSingle(ctx, &s.scope, items, u.ToggleGroupOptions{
				Label: tr.SettingsSkillsFiltersGroup(), Controlled: true, Wrap: true, Spacing: &spacing, Segmented: &segmented,
				OnValueChange: func(next []string) {
					if len(next) > 0 {
						s.scope = next[0]
					}
				},
			}).MaxWidth(width)
			providerIcon := func(c *n.Context, kind string) {
				if kind == "" {
					n.Icon(c, icons.Get("BotIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
				} else {
					assets.ProviderLogo(c, kind, t.Tokens.Dark).Size(14, 14).Shrink(0).AccessHidden(true)
				}
			}
			providerOption := func(id, label, kind string) u.SelectOption {
				return u.SelectOption{Value: id, Label: label, Render: func(c *n.Context, _ n.Element) {
					providerIcon(c, kind)
					n.Text(c, label).Grow(1).MinWidth(0).FontWeight(400).SingleLine()
				}}
			}
			options := []u.SelectOption{providerOption("all", tr.SettingsSkillsFiltersAllAgents(), "")}
			var sorted []c.SkillProvider
			for _, p := range providers {
				sorted = append(sorted, p)
			}
			slices.SortFunc(sorted, func(a, b c.SkillProvider) int {
				if v := strings.Compare(normalizeSearch(a.DisplayName), normalizeSearch(b.DisplayName)); v != 0 {
					return v
				}
				return strings.Compare(a.InstanceID, b.InstanceID)
			})
			for _, p := range sorted {
				options = append(options, providerOption(p.InstanceID, p.DisplayName, p.Kind))
			}
			trailing := n.Row(ctx).Gap(8).Wrap().AlignItems(n.Center)
			trailing.Children(func() {
				if outdated > 0 {
					label := tr.SettingsSkillsUpdatesStatusAvailable()
					t.Toggle(ctx.Key("outdated"), &s.outdated, u.ToggleOptions{Label: label, Children: func() {
						n.Text(ctx, label).FontWeight(400).SingleLine()
						n.Text(ctx, strconv.Itoa(outdated)).FontWeight(400).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
					}})
				}
				label := tr.SettingsSkillsFiltersUnused()
				// Until every session is read, a Skill in use could look unused.
				t.Toggle(ctx, &s.unused, u.ToggleOptions{Label: label, Disabled: s.inventory == nil || !s.inventory.UsageReady, Children: func() {
					n.Text(ctx, label).FontWeight(400).FontFeatures("tnum").SingleLine()
				}})
				t.SelectChoiceWithOptions(ctx, &s.provider, options, u.SelectChoiceOptions{
					Label: tr.SettingsSkillsFiltersProvider(), Inline: true, AlignEnd: true, PanelWidth: 256,
					RenderValue: func(c *n.Context, label string) {
						providerIcon(c, providers[s.provider].Kind)
						n.Text(c, label).Grow(1).MinWidth(0).FontWeight(400).SingleLine()
					},
				}).PaddingX(12)
			})
		})
		if s.err != nil {
			d.errorNotice(ctx, s.err, "userErrors.settings")
		}
		if unused && len(s.inventory.UsageFailures) > 0 {
			n.Text(ctx, tr.SettingsSkillsUnusedIncomplete(strings.Join(s.inventory.UsageFailures, ", "))).FillWidth().TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		}
		if s.inventory != nil && len(s.inventory.Failures) > 0 {
			var names []string
			for _, f := range s.inventory.Failures {
				names = append(names, f.DisplayName)
			}
			n.Column(ctx).FillWidth().Gap(4).Padding(12).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Role(n.RoleStatus).Children(func() {
				n.Text(ctx, tr.SettingsSkillsPartialFailureTitle()).FontWeight(500)
				n.Text(ctx, tr.SettingsSkillsPartialFailureDescription(strings.Join(names, ", ")))
			})
		}
	})
	if s.loading && s.inventory == nil {
		n.Column(ctx).FillWidth().Gap(12).Role(n.RoleStatus).Label(tr.SettingsSkillsLoading()).Children(func() {
			for range 3 {
				n.Box(ctx).FillWidth().Height(80).Radius(u.RadiusXL).Background(t.Tokens.Color("well"))
			}
		})
	} else if s.inventory != nil && len(groups) == 0 {
		label := tr.SettingsSkillsNoFilterResults()
		if len(skills) == 0 {
			label = tr.SettingsSkillsEmpty()
		}
		n.Text(ctx, label).FillWidth().Padding(20).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
	}
	for i, scope := range scopes {
		list := groups[scope]
		if len(list) == 0 {
			continue
		}
		n.Column(ctx.Key(scope)).FillWidth().Gap(10).Children(func() {
			titleColor := t.Tokens.Color("muted-foreground")
			if t.Tokens.Dark {
				titleColor = t.Tokens.Color("faint-foreground")
			}
			n.Row(ctx).FillWidth().MinHeight(20).PaddingX(4).Gap(8).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Width(12).Height(1).Shrink(0).Background(t.Tokens.Color("edge-strong")).AccessHidden(true)
				n.Text(ctx, groupLabels[i](len(list))).FontWeight(400).FontFeatures("tnum").TextColor(titleColor).Role(n.RoleHeading).Level(2)
			})
			// Skills installed from one source share a card and a switch.
			sources := map[string]int{}
			for _, skill := range list {
				sources[d.skillSourceGroup(skill)]++
			}
			grouped := map[string][]c.DiscoveredSkill{}
			for _, skill := range list {
				source := d.skillSourceGroup(skill)
				if sources[source] < 2 {
					source = ""
				}
				grouped[source] = append(grouped[source], skill)
			}
			for _, source := range slices.SortedFunc(maps.Keys(grouped), func(a, b string) int {
				// Skills without a group come last.
				if (a == "") != (b == "") {
					return strings.Compare(b, a)
				}
				return cmp.Or(strings.Compare(normalizeSearch(a), normalizeSearch(b)), strings.Compare(a, b))
			}) {
				d.skillCard(ctx.Key(source), grouped[source], source != "", width, now)
			}
		})
	}
	d.skillDialogs(ctx, skills)
	d.skillRemoveDialog(ctx)
	d.skillUpdateDialog(ctx)
}

// skillSourceGroup identifies the source a Skill shares with others of its
// scope. It is empty if the source is unknown.
func (d *desktop) skillSourceGroup(skill c.DiscoveredSkill) string {
	if skill.SourceName == "" && skill.BuiltinProviderKind == "" {
		return ""
	}
	return skill.Scope + "\x00" + d.skillSourceLabel(skill)
}

const skillUnusedDays = 45

// skillUnused reports whether the Skill could be cleaned up: no recorded use
// for 45 days, although it was installed all that time.
func skillUnused(skill c.DiscoveredSkill, now time.Time) bool {
	since := now.AddDate(0, 0, -skillUnusedDays).UTC().Format(time.RFC3339)
	return skill.Manageable && max(skill.LastUsedAt, skill.AddedAt) < since
}

// skillCard lists Skills. A group's switch covers the Skills the card shows,
// so it never changes one that a filter hides.
func (d *desktop) skillCard(ctx *n.Context, list []c.DiscoveredSkill, group bool, width float32, now time.Time) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	padding := settingRowPadding(width)
	var ids []string
	enabled, busy := false, false
	for _, skill := range list {
		if skill.Manageable {
			ids = append(ids, skill.ID)
			enabled = enabled || skill.Enabled
			_, pending := s.pending[skill.ID]
			busy = busy || pending
		}
	}
	n.Column(ctx).FillWidth().Radius(u.RadiusXL).Clip().Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Children(func() {
		if group {
			source := d.skillSourceLabel(list[0])
			n.Row(ctx.Key("group")).FillWidth().MinHeight(44).PaddingX(padding).Gap(8).AlignItems(n.Center).Background(t.Tokens.Color("sunken")).Children(func() {
				n.Text(ctx, source).MinWidth(0).Shrink(1).FontWeight(500).SingleLine().Role(n.RoleHeading).Level(3)
				n.Text(ctx, strconv.Itoa(len(list))).Grow(1).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				if len(ids) > 0 && t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.SettingsSkillsEnableGroup(source), Disabled: busy}).Changed() {
					d.setSkillsEnabled(ids, enabled)
				}
			})
			t.Separator(ctx, false, true)
		}
		for i, skill := range list {
			if i > 0 {
				t.Separator(ctx, false, true)
			}
			d.skillRow(ctx.Key(skill.ID), skill, group, len(ids) > 0, padding, now)
		}
	})
}

func (d *desktop) skillRow(ctx *n.Context, skill c.DiscoveredSkill, group, switches bool, padding float32, now time.Time) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	row := n.Row(ctx).FillWidth().AlignItems(n.Center)
	if switches {
		row.PaddingEnd(padding)
	}
	row.Children(func() {
		open := t.ButtonBase(ctx, false).Column().Grow(1).MinWidth(0).Padding(14, padding).Gap(6).AlignItems(n.Start).Label(skill.Name)
		if row.Hovered() || open.FocusVisible() {
			row.Background(t.Tokens.Color("state-hover"))
		}
		if !skill.Enabled {
			open.Opacity(.6)
		}
		if d.settings.reveal == "skill-"+skill.ID {
			open.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
			d.settings.reveal = ""
		}
		open.Children(func() {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
				n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
					level := 3
					if group {
						level = 4
					}
					n.Text(ctx, skill.Name).MinWidth(0).FontWeight(400).FixedLineHeight(t.UIFontSize * 1.5).SingleLine().Role(n.RoleHeading).Level(level)
					if !skill.Enabled && !skill.Manageable {
						n.Text(ctx, tr.SettingsSkillsDisabled()).Shrink(0).Padding(1, 8).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).FontSize(t.UIFontSize * .75)
					}
				})
				if !group {
					n.Text(ctx, d.skillSourceLabel(skill)).MaxWidthPercent(45).Shrink(0).TextAlign(n.End).
						TextColor(t.Tokens.Color("muted-foreground")).SingleLine()
				}
				if used, err := time.Parse(time.RFC3339, skill.LastUsedAt); err == nil {
					label := n.Text(ctx, skillUsedAgo(tr.Locale, used, now)).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground")).SingleLine()
					t.Tooltip(ctx, label, tr.SettingsSkillsLastUsed()+" "+intl.FormatDate(tr.Locale, used.Local(), intl.DateOptions{Skeleton: "yMd"}))
				}
			})
			if skill.Description != "" {
				n.Text(ctx, skill.Description).FillWidth().MaxLines(2).FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
			}
			d.skillProviderBadges(ctx, skill)
		})
		if open.Clicked() {
			open.Focus()
			d.openSkillDetail(skill)
		}
		if skillOutdated(skill) {
			d.skillUpdateButton(ctx, skill).MarginEnd(12)
		}
		if skill.Manageable {
			enabled := skill.Enabled
			_, busy := s.pending[skill.ID]
			if t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.SettingsSkillsEnabled(), Disabled: busy}).Description(skill.Name).Changed() {
				d.setSkillsEnabled([]string{skill.ID}, enabled)
			}
		} else if switches {
			n.Box(ctx).Width(32).Shrink(0)
		}
	})
}

// skillUsedAgo counts calendar days, so it reads the same all day.
func skillUsedAgo(locale string, used, now time.Time) string {
	day := func(at time.Time) time.Time {
		year, month, date := at.Local().Date()
		return time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
	}
	days := max(0, int(day(now).Sub(day(used)).Hours()/24))
	value, unit := days, intl.RelativeDay
	switch {
	case days >= 365:
		value, unit = days/365, intl.RelativeYear
	case days >= 2*skillUnusedDays:
		value, unit = days/30, intl.RelativeMonth
	}
	return intl.FormatRelativeTime(locale, -float64(value), unit, intl.RelativeTimeOptions{Auto: unit == intl.RelativeDay && days < 2})
}

func (d *desktop) skillProviderBadges(ctx *n.Context, skill c.DiscoveredSkill) {
	n.Row(ctx).FillWidth().Padding(2, 0, 0, 0).Gap(6).Wrap().Children(func() {
		for _, p := range skill.Providers {
			disabledDescription := ""
			if !p.Enabled {
				disabledDescription = d.tr.SettingsSkillsProviderDisabled(p.DisplayName)
			}
			d.settingsProviderBadge(ctx.Key(p.InstanceID), p.Kind, p.DisplayName, disabledDescription)
		}
	})
}

func (d *desktop) openSkillDetail(skill c.DiscoveredSkill) {
	s := &d.settings.skills
	s.selected, s.markdown, s.detailOpen, s.detailErr = skill.ID, "", true, nil
	s.metadataOpen = false
	s.more = u.ContextMenuState{Width: 208, AlignEnd: true}
	s.detailVersion++
	version := s.detailVersion
	s.detailLoading = skill.Revealable || skill.PluginOwner != nil
	if !s.detailLoading {
		return
	}
	go func() {
		var result struct{ Markdown string }
		err := d.client.Request(context.Background(), "provider.skills.read", map[string]string{"skillId": skill.ID}, &result)
		mygo.RunOnMain(func() {
			if s.detailVersion != version {
				return
			}
			s.detailLoading, s.detailErr, s.markdown = false, err, result.Markdown
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) skillDialogs(ctx *n.Context, skills []c.DiscoveredSkill) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	index := slices.IndexFunc(skills, func(skill c.DiscoveredSkill) bool { return skill.ID == s.selected })
	if index < 0 {
		s.detailOpen = false
	}
	if index >= 0 {
		skill := skills[index]
		d.skillWindow(ctx, &s.detail, &s.detailOpen, skill.Name, func() {
			actions := float32(96)
			if skillOutdated(skill) {
				actions += 72
			}
			d.skillWindowHead(ctx, skill.Name, skill.Description, actions, func() {
				if core.UTF16Length(skill.Description) > claudeSkillDescription && slices.ContainsFunc(skill.Providers, func(p c.SkillProvider) bool { return p.Kind == "claude" }) {
					n.Text(ctx, tr.SettingsSkillsDescriptionLimit(intl.FormatNumber(tr.Locale, claudeSkillDescription, intl.NumberOptions{}))).FillWidth().FontFeatures("tnum").TextColor(t.Tokens.Color("warning-foreground"))
				}
				d.skillProviderBadges(ctx, skill)
			})
			d.skillMetadata(ctx, skill)
		}, func() {
			if skillOutdated(skill) {
				d.skillUpdateButton(ctx, skill).MarginEnd(8)
			}
			if skill.Manageable {
				enabled := skill.Enabled
				_, busy := s.pending[skill.ID]
				if t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.SettingsSkillsEnabled(), Disabled: busy}).Changed() {
					d.setSkillsEnabled([]string{skill.ID}, enabled)
				}
			}
			if skill.Revealable || s.markdown != "" {
				trigger := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsSkillsMoreActions(), Variant: u.ButtonGhost, Size: "icon", Children: func() { n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16) }})
				var actions []u.ContextMenuAction
				if skill.Revealable {
					actions = append(actions, u.ContextMenuAction{ID: "open", Label: tr.SettingsSkillsOpen(), Icon: "BookOpen02Icon"}, u.ContextMenuAction{ID: "reveal", Label: tr.SettingsSkillsReveal(), Icon: "FolderOpenIcon"})
				}
				actions = append(actions, u.ContextMenuAction{ID: "copy", Label: tr.SettingsSkillsCopyMarkdown(), Icon: "Copy01Icon", Disabled: s.markdown == ""})
				if skill.Removal != nil {
					actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "delete", Label: tr.FileExplorerMoveToTrash(), Icon: "Delete02Icon", Destructive: true})
				}
				switch t.ContextMenu(ctx, &s.more, trigger, actions) {
				case "open":
					d.openSkillPath(skill.ID, false)
				case "reveal":
					d.openSkillPath(skill.ID, true)
				case "copy":
					ctx.WriteClipboard(s.markdown)
					d.toasts.Show(u.ToastSuccess, tr.SettingsSkillsCopySucceeded(), u.ToastOptions{})
				case "delete":
					s.detailOpen = false
					s.removing, s.removeOpen, s.removeErr, s.removeChanged = &skill, true, nil, false
				}
			}
		}, func() {
			d.skillWindowText(ctx, s.detailLoading, s.detailErr, s.markdown, skill.Description)
		})
	}
}

// skillWindow shows a Skill: head at the top with actions in its corner, and
// text below, which scrolls.
func (d *desktop) skillWindow(ctx *n.Context, state *u.DialogState, open *bool, name string, head, actions, text func()) {
	t := d.theme
	t.DialogContent(ctx, state, open, u.DialogOptions{Title: name, CloseLabel: d.tr.CommonClose(), Width: 768, FlushBody: true}, func(panel n.Element) {
		_, height := ctx.Size()
		panel.Height(max(0, min(768, height-48))).Padding(0).Clip()
		n.Column(ctx).FillWidth().Shrink(0).Padding(24).Gap(20).Children(head)
		n.Row(ctx).Absolute().Top(8).Right(48).Height(32).AlignItems(n.Center).Gap(4).Children(actions)
		t.Separator(ctx, false, true)
		t.DialogScrollBody(ctx.Key("text-"+name), u.DialogScrollBodyOptions{Unpadded: true, Background: t.Tokens.Color("well")}).Grow(1).PaddingX(24).Background(t.Tokens.Color("well")).Children(text)
	})
}

// skillWindowHead names the Skill and describes it, with more below if that is
// not nil. actions is the width the buttons in the corner take.
func (d *desktop) skillWindowHead(ctx *n.Context, name, description string, actions float32, more func()) {
	t := d.theme
	n.Row(ctx).FillWidth().Gap(16).AlignItems(n.Start).Children(func() {
		n.Box(ctx).Size(44, 44).Shrink(0).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("sunken")).Center().Children(func() {
			n.Icon(ctx, icons.Get("BookOpen02Icon", false)).Size(20, 20)
		})
		n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Children(func() {
			n.Row(ctx).FillWidth().PaddingEnd(actions).Gap(8).AlignItems(n.Baseline).Children(func() {
				t.DialogTitle(ctx, name).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Shrink(1).SingleLine()
				n.Text(ctx, "Skill").TextColor(t.Tokens.Color("muted-foreground"))
			})
			t.DialogDescription(ctx, cmp.Or(description, d.tr.SettingsSkillsNoDescription()))
			if more != nil {
				more()
			}
		})
	})
}

// skillWindowText shows a Skill's SKILL.md without its front matter. If there
// is none, it shows the description.
func (d *desktop) skillWindowText(ctx *n.Context, loading bool, err error, markdown, description string) {
	t, tr := d.theme, d.tr
	if loading {
		n.Column(ctx).FillWidth().Gap(12).Role(n.RoleStatus).Label(tr.SettingsSkillsLoadingContent()).Children(func() {
			t.Skeleton(ctx).WidthPercent(75).Height(20)
			t.Skeleton(ctx).FillWidth().Height(20)
			t.Skeleton(ctx).FillWidth().Height(128)
		})
	} else if err != nil {
		t.Alert(ctx, u.AlertOptions{Variant: u.AlertDestructive, Content: func() {
			t.AlertDescription(ctx, u.AlertDestructive, tr.UserError(err, "userErrors.settings"))
		}})
	} else if markdown != "" {
		body := strings.ReplaceAll(markdown, "\r\n", "\n")
		if strings.HasPrefix(body, "---\n") {
			if _, rest, ok := strings.Cut(body[4:], "\n---\n"); ok {
				body = strings.TrimSpace(rest)
			}
		}
		md.View(ctx, body, &md.Options{OnLink: func(url string) {
			if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
				_ = mygo.Shell.OpenExternal(url)
			}
		}}).FillWidth()
	} else {
		n.Text(ctx, cmp.Or(description, tr.SettingsSkillsContentUnavailable())).TextColor(t.Tokens.Color("muted-foreground"))
	}
}

func (d *desktop) skillSourceLabel(skill c.DiscoveredSkill) string {
	if skill.SourceName != "" {
		return skill.SourceName
	}
	var provider string
	switch skill.BuiltinProviderKind {
	case "codex":
		provider = "Codex"
	case "claude":
		provider = "Claude Code"
	case "opencode":
		provider = "OpenCode"
	case "pi":
		provider = "Pi"
	default:
		return d.tr.SettingsSkillsUpdatesUnknownSource()
	}
	return d.tr.SettingsSkillsBuiltinSource(provider)
}

func (d *desktop) skillMetadata(ctx *n.Context, skill c.DiscoveredSkill) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	sourceName, sourceURL := d.skillSourceLabel(skill), ""
	if skill.Source != nil && skill.Source.URL != "" {
		sourceName, sourceURL = skill.Source.Repository, skill.Source.URL
	}
	n.Column(ctx).FillWidth().PaddingStart(60).Gap(12).Children(func() {
		t.Separator(ctx, false, true)
		n.Column(ctx).FillWidth().MinHeight(28).Children(func() {
			// Keep the disclosure control at the same position in both states.
			label, rotation := tr.SettingsSkillsUpdatesExpandDetails(), float32(0)
			if s.metadataOpen {
				label, rotation = tr.SettingsSkillsUpdatesCollapseDetails(), 180
			}
			toggle := t.Button(ctx.Key("skill-metadata-toggle"), u.ButtonOptions{
				Label: label, Variant: u.ButtonGhost, Size: "icon", Expanded: s.metadataOpen,
				Children: func() { n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16).Rotate(rotation) },
			}).Absolute().Top(0).Right(0).ZIndex(1)
			if toggle.Clicked() {
				s.metadataOpen = !s.metadataOpen
			}
			renderSource := func(singleLine bool) {
				if !strings.HasPrefix(sourceURL, "https://") && !strings.HasPrefix(sourceURL, "http://") {
					text := n.Text(ctx, sourceName).FillWidth()
					if singleLine {
						text.SingleLine()
					}
					return
				}
				link := d.theme.ButtonBase(ctx, false).Label(sourceName).Role(n.RoleLink).MinWidth(0).
					Justify(n.Start).TextColor(t.Tokens.Color("primary-text"))
				if singleLine {
					link.Grow(1)
				}
				link.Children(func() {
					text := n.Text(ctx, sourceName).FillWidth().MinWidth(0).Underline().UnderlineOffset(4)
					if singleLine {
						text.SingleLine()
					}
				})
				if link.Clicked() {
					_ = mygo.Shell.OpenExternal(sourceURL)
				}
			}
			if !s.metadataOpen {
				n.Row(ctx.Key("skill-metadata-summary")).FillWidth().Height(28).PaddingEnd(40).AlignItems(n.Center).Children(func() {
					renderSource(true)
				})
				return
			}
			sourceLabel := tr.SettingsSkillsUpdatesLabelsSource()
			dates := []struct{ label, value string }{}
			addDate := func(label, raw string) {
				if stamp, err := time.Parse(time.RFC3339Nano, raw); err == nil {
					value := intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "yMd"}) + " " +
						intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "jms"})
					dates = append(dates, struct{ label, value string }{label, value})
				}
			}
			if source := skill.Source; source != nil {
				addDate(tr.SettingsSkillsUpdatesLabelsInstalledAt(), source.InstalledAt)
				addDate(tr.SettingsSkillsUpdatesLabelsUpdatedAt(), source.UpdatedAt)
			}
			if skill.LastUsedAt != "" {
				addDate(tr.SettingsSkillsLastUsed(), skill.LastUsedAt)
			} else if skill.Manageable && s.inventory != nil && s.inventory.UsageReady {
				dates = append(dates, struct{ label, value string }{tr.SettingsSkillsLastUsed(), tr.SettingsSkillsNeverUsed()})
			}
			status := ""
			if update := skill.Update; update != nil {
				status = d.skillUpdateStatus(*update)
				addDate(tr.SettingsSkillsUpdatesLabelsCheckedAt(), update.CheckedAt)
			}
			measure := func(text string) float32 {
				width, _ := ctx.MeasureText(0, n.Span{Text: text, Font: t.UIFont, Size: t.UIFontSize, Weight: 400})
				return width
			}
			labelWidth := measure(sourceLabel)
			if status != "" {
				labelWidth = max(labelWidth, measure(tr.SettingsSkillsUpdatesLabelsStatus()))
			}
			for _, date := range dates {
				labelWidth = max(labelWidth, measure(date.label))
			}
			n.Column(ctx.Key("skill-metadata-details")).FillWidth().Gap(8).Children(func() {
				row := func(label string, content func()) {
					n.Row(ctx.Key(label)).FillWidth().AlignItems(n.Baseline).Gap(24).Children(func() {
						n.Text(ctx, label).Width(labelWidth).MaxWidthPercent(44).Shrink(0).TextColor(t.Tokens.Color("muted-foreground"))
						n.Column(ctx).Grow(1).MinWidth(0).Children(content)
					})
				}
				row(sourceLabel, func() {
					n.Column(ctx).FillWidth().PaddingEnd(40).Children(func() { renderSource(false) })
				})
				if status != "" {
					row(tr.SettingsSkillsUpdatesLabelsStatus(), func() { n.Text(ctx, status).FillWidth() })
				}
				for _, date := range dates {
					row(date.label, func() { n.Text(ctx, date.value).FillWidth().FontFeatures("tnum") })
				}
			})
		})
	})
}

// skillUpdateInterval is how often an open page looks for updates by itself.
// The Runtime keeps recent results, so this rarely reaches a repository.
const skillUpdateInterval = time.Hour

// claudeSkillDescription is how much of a description Claude gives the model,
// in UTF-16 units. The other Agents pass it on whole or not at all.
const claudeSkillDescription = 1536

func skillOutdated(skill c.DiscoveredSkill) bool {
	return skill.Update != nil && skill.Update.Status == "available"
}

func (d *desktop) skillUpdateStatus(update c.SkillUpdate) string {
	tr := d.tr
	switch update.Status {
	case "available":
		return tr.SettingsSkillsUpdatesStatusAvailable()
	case "current":
		return tr.SettingsSkillsUpdatesStatusCurrent()
	case "error", "unsupported":
		return d.skillUpdateReason(update.Reason)
	}
	return tr.SettingsSkillsUpdatesStatusIdle()
}

func (d *desktop) skillUpdateReason(reason string) string {
	tr := d.tr
	switch reason {
	case "unsupportedSource":
		return tr.SettingsSkillsUpdatesReasonsUnsupportedSource()
	case "missingVersion":
		return tr.SettingsSkillsUpdatesReasonsMissingVersion()
	case "independentCopy":
		return tr.SettingsSkillsUpdatesReasonsIndependentCopy()
	case "repositoryUnavailable":
		return tr.SettingsSkillsUpdatesReasonsRepositoryUnavailable()
	case "remotePathMissing":
		return tr.SettingsSkillsUpdatesReasonsRemotePathMissing()
	case "gitUnavailable":
		return tr.SettingsSkillsUpdatesReasonsGitUnavailable()
	case "installationFailed":
		return tr.SettingsSkillsUpdatesReasonsInstallationFailed()
	}
	return tr.SettingsSkillsUpdatesReasonsNetwork()
}

func (d *desktop) checkSkillUpdates(force bool) {
	s := &d.settings.skills
	if d.client == nil {
		return
	}
	s.checking = true
	go func() {
		var inventory c.SkillInventory
		err := d.client.Request(context.Background(), "provider.skills.checkUpdates", map[string]bool{"forceReload": force}, &inventory)
		mygo.RunOnMain(func() {
			s.checking, s.checkedAt = false, time.Now()
			if err == nil {
				s.inventory = &inventory
			} else if force {
				d.toastError(d.tr.ErrorTitlesCheckSkills(), err, "userErrors.settings")
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) skillUpdateButton(ctx *n.Context, skill c.DiscoveredSkill) n.Element {
	s, t, label := &d.settings.skills, d.theme, d.tr.SettingsSkillsUpdatesUpdate()
	busy := s.updating[skill.ID]
	button := t.Button(ctx.Key("update"), u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: busy, InlineStart: busy, Children: func() {
		if busy {
			t.Spinner(ctx, label).Size(12, 12).AccessHidden(true)
		}
		n.Text(ctx, label).SingleLine()
	}}).Shrink(0).Busy(busy).Description(skill.Name)
	if button.Clicked() {
		if len(skill.Update.Modified) > 0 || skill.Update.Unverified {
			s.confirming, s.confirmOpen, s.confirmChanged = &skill, true, false
		} else {
			d.updateSkill(skill)
		}
	}
	return button
}

// updateSkill installs the new version over the local changes that skill
// lists. If there are others by now, it asks about those instead.
func (d *desktop) updateSkill(skill c.DiscoveredSkill) {
	s := &d.settings.skills
	if s.updating == nil {
		s.updating = map[string]bool{}
	}
	s.updating[skill.ID] = true
	d.runCloseWork(func() {
		ctx := context.Background()
		var inventory c.SkillInventory
		err := d.client.Request(ctx, "provider.skills.update", map[string]any{"skillId": skill.ID, "update": skill.Update}, &inventory)
		loaded := err == nil
		var failure *c.RuntimeError
		_ = errors.As(err, &failure)
		if failure != nil && failure.Code == "SKILL_CHANGED" {
			loaded = d.client.Request(ctx, "provider.skills.list", map[string]bool{"forceReload": false}, &inventory) == nil
		}
		mygo.RunOnMain(func() {
			delete(s.updating, skill.ID)
			if loaded {
				s.inventory = &inventory
			}
			current := slices.IndexFunc(inventory.Skills, func(item c.DiscoveredSkill) bool { return item.ID == skill.ID && skillOutdated(item) })
			switch {
			case err == nil:
				d.toasts.Show(u.ToastSuccess, d.tr.SettingsSkillsUpdatesUpdated(skill.Name), u.ToastOptions{})
			case failure != nil && failure.Code == "SKILL_CHANGED" && current >= 0 && d.settings.open && !s.confirmOpen && !s.removeOpen:
				s.confirming, s.confirmOpen, s.confirmChanged = &inventory.Skills[current], true, true
			case failure != nil && failure.Code == "SKILL_CHANGED":
				// Never replace a question the user may be about to answer.
				d.toasts.Show(u.ToastError, d.tr.SettingsSkillsUpdatesFailed(skill.Name), u.ToastOptions{Description: d.tr.SettingsSkillsUpdatesConfirmChanged()})
			case failure != nil && failure.Code == "SKILL_UPDATE_FAILED":
				d.toasts.Show(u.ToastError, d.tr.SettingsSkillsUpdatesFailed(skill.Name), u.ToastOptions{Description: d.skillUpdateReason(failure.Message)})
			default:
				d.toastError(d.tr.SettingsSkillsUpdatesFailed(skill.Name), err, "userErrors.settings")
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) skillUpdateDialog(ctx *n.Context) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	if s.confirming == nil || s.confirming.Update == nil {
		return
	}
	skill := *s.confirming
	title, description := tr.SettingsSkillsUpdatesConfirmTitle(skill.Name), tr.SettingsSkillsUpdatesConfirmModified()
	if skill.Update.Unverified {
		description = tr.SettingsSkillsUpdatesConfirmUnverified()
	}
	t.AlertDialogContent(ctx, &s.confirm, &s.confirmOpen, u.AlertDialogOptions{Title: title, Description: description}, func(n.Element) {
		t.AlertDialogTitle(ctx, title)
		t.AlertDialogDescription(ctx, description)
		if len(skill.Update.Modified) > 0 {
			modified := skill.Update.Modified
			n.List(ctx.Key(skill.ID), &s.confirmList, len(modified)).FillWidth().MaxHeight(240).ItemKey(func(i int) any { return modified[i] }).Rows(func(row n.ListRow) {
				n.Text(row.Context, modified[row.Index]).FillWidth().PaddingY(2)
			})
		}
		if s.confirmChanged {
			d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.SettingsSkillsUpdatesConfirmChanged()})
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				s.confirmOpen = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsSkillsUpdatesUpdate(), Variant: u.ButtonDestructive}).Clicked() {
				s.confirmOpen = false
				d.updateSkill(skill)
			}
		})
	})
}

// setSkillsEnabled shows the new state at once and returns to the saved one if
// the change fails.
func (d *desktop) setSkillsEnabled(ids []string, enabled bool) {
	s := &d.settings.skills
	if s.pending == nil {
		s.pending = map[string]bool{}
	}
	for _, id := range ids {
		s.pending[id] = enabled
	}
	go func() {
		var inventory c.SkillInventory
		err := d.client.Request(context.Background(), "provider.skills.setEnabled", map[string]any{"skillIds": ids, "enabled": enabled}, &inventory)
		mygo.RunOnMain(func() {
			for _, id := range ids {
				delete(s.pending, id)
			}
			if err == nil {
				s.inventory = &inventory
			} else {
				d.toastError(d.tr.ErrorTitlesToggleSkill(), err, "userErrors.settings")
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) skillRemoveDialog(ctx *n.Context) {
	s, t, tr := &d.settings.skills, d.theme, d.tr
	if s.removing == nil || s.removing.Removal == nil {
		return
	}
	skill := *s.removing
	title := tr.FileExplorerTrashTitle(skill.Name)
	// Deleting one directory can remove other Skills, or leave a copy behind.
	parts := []struct {
		label string
		items []string
	}{
		{tr.SettingsSkillsRemoveDescription(), skill.Removal.Directories},
		{tr.SettingsSkillsRemoveIncludes(), skill.Removal.Includes},
		{tr.SettingsSkillsRemoveLinks(), skill.Removal.Links},
		{tr.SettingsSkillsRemoveKeeps(), skill.Removal.Keeps},
	}
	var spoken []string
	for _, part := range parts {
		if len(part.items) > 0 {
			spoken = append(spoken, part.label+" "+strings.Join(part.items, ", "))
		}
	}
	t.AlertDialogContent(ctx, &s.remove, &s.removeOpen, u.AlertDialogOptions{Title: title, Description: strings.Join(spoken, " "), AllowDismiss: func(u.DialogDismissReason) bool { return !s.removeBusy }}, func(n.Element) {
		t.AlertDialogTitle(ctx, title)
		// Many applications can link to one Skill.
		n.Scroll(ctx).FillWidth().MaxHeight(320).Children(func() {
			n.Column(ctx).FillWidth().Gap(16).Children(func() {
				for _, part := range parts {
					if len(part.items) == 0 {
						continue
					}
					n.Column(ctx.Key(part.label)).FillWidth().Gap(4).Children(func() {
						t.AlertDialogDescription(ctx, part.label)
						for _, item := range part.items {
							n.Text(ctx.Key(item), item).FillWidth()
						}
					})
				}
			})
		})
		if s.removeChanged {
			d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.SettingsSkillsRemoveChanged()})
		} else if s.removeErr != nil {
			d.errorNotice(ctx, s.removeErr, "userErrors.settings")
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.removeBusy}).Clicked() {
				s.removeOpen = false
			}
			label := tr.FileExplorerMoveToTrash()
			if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonDestructive, Disabled: s.removeBusy, Children: func() {
				if s.removeBusy {
					t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
				}
				n.Text(ctx, label).SingleLine()
			}}).Busy(s.removeBusy).Clicked() {
				d.removeSkill(skill)
			}
		})
	})
}

// removeSkill moves the directories the user confirmed to the Trash. The
// Runtime chooses them and clears what referred to them.
func (d *desktop) removeSkill(skill c.DiscoveredSkill) {
	s := &d.settings.skills
	s.removeBusy, s.removeErr, s.removeChanged = true, nil, false
	d.runCloseWork(func() {
		ctx := context.Background()
		var target struct{ Paths []string }
		err := d.client.Request(ctx, "provider.skills.prepareRemoval", map[string]any{"skillId": skill.ID, "removal": skill.Removal}, &target)
		var moved []string
		for _, path := range target.Paths {
			if err = mygo.Shell.TrashItem(path); err != nil {
				break
			}
			moved = append(moved, path)
		}
		var inventory *c.SkillInventory
		if len(moved) > 0 {
			// Clean up after the directories that did move, even if one did not.
			var result c.SkillInventory
			cleanup := d.client.Request(ctx, "provider.skills.finishRemoval", map[string]any{"paths": moved}, &result)
			if cleanup == nil {
				inventory = &result
			}
			err = errors.Join(err, cleanup)
		}
		// Ask again about what the Skill is now, or every retry would fail.
		var failure *c.RuntimeError
		changed := errors.As(err, &failure) && failure.Code == "SKILL_CHANGED"
		if changed {
			var result c.SkillInventory
			if d.client.Request(ctx, "provider.skills.list", map[string]bool{"forceReload": false}, &result) == nil {
				inventory = &result
			}
		}
		mygo.RunOnMain(func() {
			s.removeBusy = false
			if inventory != nil {
				s.inventory = inventory
			}
			current := -1
			if changed && inventory != nil {
				current = slices.IndexFunc(inventory.Skills, func(item c.DiscoveredSkill) bool { return item.ID == skill.ID && item.Removal != nil })
			}
			switch {
			case current >= 0:
				s.removing, s.removeChanged = &inventory.Skills[current], true
			case err != nil && len(moved) == 0 && (!changed || inventory == nil):
				s.removeErr = err
			case err != nil:
				s.removeOpen = false
				d.toastError(d.tr.ErrorTitlesRemoveSkill(), err, "userErrors.settings")
				d.loadSettingsSkills(true)
			default:
				s.removeOpen = false
				d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerMovedToTrash(), u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) openSkillPath(id string, reveal bool) {
	s := &d.settings.skills
	version := s.detailVersion
	openError, revealError := d.tr.SettingsSkillsOpenFailed(), d.tr.SettingsSkillsRevealFailed()
	go func() {
		var target struct{ AbsolutePath string }
		err := d.client.Request(context.Background(), "provider.skills.resolveNativeTarget", map[string]string{"skillId": id}, &target)
		if err == nil {
			path := target.AbsolutePath
			switch runtime.GOOS {
			case "darwin":
				args := []string{path}
				if reveal {
					args = []string{"-R", path}
				}
				err = exec.Command("/usr/bin/open", args...).Run()
			case "windows":
				if reveal {
					err = exec.Command("explorer.exe", "/select,"+path).Run()
				} else {
					err = exec.Command("explorer.exe", path).Run()
				}
			default:
				if reveal {
					err = exec.Command("xdg-open", filepath.Dir(path)).Run()
				} else {
					err = exec.Command("xdg-open", path).Run()
				}
			}
			if err != nil {
				label := openError
				if reveal {
					label = revealError
				}
				err = errors.New(label)
			}
		}
		mygo.RunOnMain(func() {
			if s.detailVersion == version {
				s.detailErr = err
				d.window.Invalidate()
			}
		})
	}()
}
