package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"golang.org/x/text/unicode/norm"
)

type skillSettingsView struct {
	inventory                           *c.SkillInventory
	loading, dirty, subscribed          bool
	query, scope, provider              string
	err, detailErr                      error
	selected, markdown                  string
	detailOpen, detailLoading, changing bool
	metadataOpen                        bool
	more                                u.ContextMenuState
	detailVersion                       uint64
	detail                              u.DialogState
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
	rows := []settingRow{{id: "settings-skills", section: "skills", label: tr.SettingsSkillsTitle(), description: tr.SettingsSkillsDescription(), searchOnly: true}}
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
	if s.inventory != nil {
		skills = s.inventory.Skills
	}
	providers := map[string]c.SkillProvider{}
	groups := map[string][]c.DiscoveredSkill{}
	normalize := func(value string) string { return strings.ToLower(norm.NFKC.String(strings.TrimSpace(value))) }
	query := normalize(s.query)
	for _, skill := range skills {
		for _, p := range skill.Providers {
			providers[p.InstanceID] = p
		}
	}
	if _, ok := providers[s.provider]; !ok {
		s.provider = "all"
	}
	for _, skill := range skills {
		match := s.provider == "all"
		names := []string{skill.Name, skill.Description, d.skillSourceLabel(skill)}
		for _, p := range skill.Providers {
			match = match || p.InstanceID == s.provider
			names = append(names, p.DisplayName)
		}
		if match && (s.scope == "all" || s.scope == skill.Scope) && (query == "" || slices.ContainsFunc(names, func(value string) bool { return strings.Contains(normalize(value), query) })) {
			groups[skill.Scope] = append(groups[skill.Scope], skill)
		}
	}
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Column(ctx).FillWidth().Gap(8).Children(func() {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Baseline).Children(func() {
				title := n.Text(ctx, tr.SettingsSkillsTitle()).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2 * 1.2).FontWeight(600).LetterSpacing(-.025 * t.UIFontSize * 2).Role(n.RoleHeading).Level(1)
				if d.settings.reveal == "settings-skills" {
					title.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollStart})
					d.settings.reveal = ""
				}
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
			if d.providerRefreshButton(ctx, tr.SettingsSkillsRefresh(), s.loading, s.loading) {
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
				if v := strings.Compare(normalize(a.DisplayName), normalize(b.DisplayName)); v != 0 {
					return v
				}
				return strings.Compare(a.InstanceID, b.InstanceID)
			})
			for _, p := range sorted {
				options = append(options, providerOption(p.InstanceID, p.DisplayName, p.Kind))
			}
			t.SelectChoiceWithOptions(ctx, &s.provider, options, u.SelectChoiceOptions{
				Label: tr.SettingsSkillsFiltersProvider(), Inline: true, AlignEnd: true, PanelWidth: 256,
				RenderValue: func(c *n.Context, label string) {
					providerIcon(c, providers[s.provider].Kind)
					n.Text(c, label).Grow(1).MinWidth(0).FontWeight(400).SingleLine()
				},
			}).PaddingX(12)
		})
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.settings"))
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
			card := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Clip().Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card"))
			t.Tokens.Elevate(card, "whisper")
			card.Children(func() {
				for j, skill := range list {
					if j > 0 {
						t.Separator(ctx, false, true)
					}
					row := d.theme.ButtonBase(ctx.Key(skill.ID), false).Column().FillWidth().Padding(14, settingRowPadding(width)).Gap(6).AlignItems(n.Start).Label(skill.Name)
					if row.Hovered() || row.FocusVisible() {
						row.Background(t.Tokens.Color("state-hover"))
					}
					if !skill.Enabled {
						row.Opacity(.6)
					}
					if d.settings.reveal == "skill-"+skill.ID {
						row.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
						d.settings.reveal = ""
					}
					row.Children(func() {
						n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
							n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
								n.Text(ctx, skill.Name).MinWidth(0).FontWeight(400).FixedLineHeight(t.UIFontSize * 1.5).SingleLine().Role(n.RoleHeading).Level(3)
								if !skill.Enabled {
									n.Text(ctx, tr.SettingsSkillsDisabled()).Shrink(0).Padding(1, 8).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).FontSize(t.UIFontSize * .75)
								}
							})
							n.Text(ctx, d.skillSourceLabel(skill)).MaxWidthPercent(45).Shrink(0).TextAlign(n.End).
								TextColor(t.Tokens.Color("muted-foreground")).SingleLine()
						})
						if skill.Description != "" {
							n.Text(ctx, skill.Description).FillWidth().MaxLines(2).FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
						}
						d.skillProviderBadges(ctx, skill)
					})
					if row.Clicked() {
						row.Focus()
						d.openSkillDetail(skill)
					}
				}
			})
		})
	}
	d.skillDialogs(ctx, skills)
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
		t.DialogContent(ctx, &s.detail, &s.detailOpen, u.DialogOptions{Title: skill.Name, CloseLabel: tr.CommonClose(), Width: 768}, func(panel n.Element) {
			_, height := ctx.Size()
			panel.Height(max(0, min(768, height-48))).Padding(0).Gap(0).Clip()
			n.Column(ctx).FillWidth().Shrink(0).Padding(24).Gap(20).Children(func() {
				n.Row(ctx).FillWidth().Gap(16).AlignItems(n.Start).Children(func() {
					n.Box(ctx).Size(44, 44).Shrink(0).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("sunken")).Center().Children(func() {
						n.Icon(ctx, icons.Get("BookOpen02Icon", false)).Size(20, 20)
					})
					n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Children(func() {
						n.Row(ctx).FillWidth().PaddingEnd(96).Gap(8).AlignItems(n.Baseline).Children(func() {
							t.DialogTitle(ctx, skill.Name).FontSize(t.UIFontSize).FixedLineHeight(t.UIFontSize + 6).Shrink(1).SingleLine()
							n.Text(ctx, "Skill").TextColor(t.Tokens.Color("muted-foreground"))
						})
						desc := skill.Description
						if desc == "" {
							desc = tr.SettingsSkillsNoDescription()
						}
						t.DialogDescription(ctx, desc)
						d.skillProviderBadges(ctx, skill)
					})
				})
				d.skillMetadata(ctx, skill)
			})
			n.Row(ctx).Absolute().Top(8).Right(48).Height(32).AlignItems(n.Center).Gap(4).Children(func() {
				if skill.Manageable {
					enabled := skill.Enabled
					if t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.SettingsSkillsEnabled(), Disabled: s.changing}).Changed() {
						d.setSkillEnabled(skill.ID, enabled)
					}
				}
				if skill.Revealable || s.markdown != "" {
					trigger := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsSkillsMoreActions(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16) }})
					var actions []u.ContextMenuAction
					if skill.Revealable {
						actions = append(actions, u.ContextMenuAction{ID: "open", Label: tr.SettingsSkillsOpen(), Icon: "BookOpen02Icon"}, u.ContextMenuAction{ID: "reveal", Label: tr.SettingsSkillsReveal(), Icon: "FolderOpenIcon"})
					}
					actions = append(actions, u.ContextMenuAction{ID: "copy", Label: tr.SettingsSkillsCopyMarkdown(), Icon: "Copy01Icon", Disabled: s.markdown == ""})
					switch t.ContextMenu(ctx, &s.more, trigger, actions) {
					case "open":
						d.openSkillPath(skill.ID, false)
					case "reveal":
						d.openSkillPath(skill.ID, true)
					case "copy":
						ctx.WriteClipboard(s.markdown)
						d.toasts.Show(u.ToastSuccess, tr.SettingsSkillsCopySucceeded(), u.ToastOptions{})
					}
				}
				if skill.PluginOwner != nil && t.Button(ctx, u.ButtonOptions{Label: tr.SettingsPluginsManageOwner(), Variant: u.ButtonGhost, Size: "sm"}).Clicked() {
					s.detailOpen = false
					d.revealSkillOwner(skill.PluginOwner.PluginID)
				}
			})
			t.Separator(ctx, false, true)
			n.Scroll(ctx.Key(skill.ID)).Grow(1).MinHeight(0).FillWidth().Padding(24).Background(t.Tokens.Color("well")).Children(func() {
				if s.detailLoading {
					n.Column(ctx).FillWidth().Gap(12).Role(n.RoleStatus).Label(tr.SettingsSkillsLoadingContent()).Children(func() {
						t.Skeleton(ctx).WidthPercent(75).Height(20)
						t.Skeleton(ctx).FillWidth().Height(20)
						t.Skeleton(ctx).FillWidth().Height(128)
					})
				} else if s.detailErr != nil {
					t.Alert(ctx, u.AlertOptions{Variant: u.AlertDestructive, Content: func() {
						t.AlertDescription(ctx, u.AlertDestructive, tr.UserError(s.detailErr, "userErrors.settings"))
					}})
				} else if s.markdown != "" {
					body := strings.ReplaceAll(s.markdown, "\r\n", "\n")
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
					label := skill.Description
					if label == "" {
						label = tr.SettingsSkillsContentUnavailable()
					}
					n.Text(ctx, label).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		})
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
				Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Expanded: s.metadataOpen,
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
					Justify(n.Start).TextColor(t.Tokens.Color("primary"))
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
			if source := skill.Source; source != nil {
				for _, date := range []struct{ label, raw string }{
					{tr.SettingsSkillsUpdatesLabelsInstalledAt(), source.InstalledAt},
					{tr.SettingsSkillsUpdatesLabelsUpdatedAt(), source.UpdatedAt},
				} {
					if stamp, err := time.Parse(time.RFC3339Nano, date.raw); err == nil {
						value := intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "yMd"}) + " " +
							intl.FormatDate(tr.Locale, stamp.Local(), intl.DateOptions{Skeleton: "jms"})
						dates = append(dates, struct{ label, value string }{date.label, value})
					}
				}
			}
			measure := func(text string) float32 {
				width, _ := ctx.MeasureText(0, n.Span{Text: text, Font: t.UIFont, Size: t.UIFontSize, Weight: 400})
				return width
			}
			labelWidth := measure(sourceLabel)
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
				for _, date := range dates {
					row(date.label, func() { n.Text(ctx, date.value).FillWidth().FontFeatures("tnum") })
				}
			})
		})
	})
}

func (d *desktop) setSkillEnabled(id string, enabled bool) {
	s := &d.settings.skills
	if s.changing {
		return
	}
	s.changing = true
	go func() {
		var inventory c.SkillInventory
		err := d.client.Request(context.Background(), "provider.skills.setEnabled", map[string]any{"skillId": id, "enabled": enabled}, &inventory)
		mygo.RunOnMain(func() {
			s.changing, s.detailErr = false, err
			if err == nil {
				s.inventory = &inventory
			}
			d.window.Invalidate()
		})
	}()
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
