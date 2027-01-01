package main

import (
	"encoding/json"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"golang.org/x/text/unicode/norm"
)

func (d *desktop) settingsProviderBadge(ctx *n.Context, kind, name, disabledDescription string) n.Element {
	t := d.theme
	badge := t.Badge(ctx, u.BadgeOptions{
		Variant: u.ButtonOutline, InlineStart: true,
		Children: func() {
			assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(12, 12).Shrink(0)
			n.Text(ctx, name).SingleLine()
		},
	})
	if disabledDescription != "" {
		badge.BorderStyle(n.BorderDashed).Description(disabledDescription)
	}
	return badge
}

type settingsView struct {
	// openAtLogin is what the system said when Settings opened.
	openAtLogin bool
	// loginBlocked tells that macOS does not start it until the user allows it.
	loginBlocked bool
	ssh          sshSettingsView
	remote       remoteControlSettings
	skills       skillSettingsView
	mcp          mcpSettingsView
	plugins      pluginSettingsView
	shortcuts    shortcutSettings
	source       sourceSettings
	providers    providerSettingsView
	projects     projectSettingsView
	// projectSaves are the running saves of Project names and icons, by Project ID.
	projectSaves                       map[string]*projectSave
	layoutEvidencePath, layoutEvidence string
	layoutEvidenceFrames               int
	open, returnFocus                  bool
	section, query, reveal             string
	scroll                             map[string]*n.ScrollState
	focus                              n.FocusBookmark
	search                             u.CommandState
	appearanceKey, locale              string
	notificationPermission             platform.NotificationPermission
	notificationChecking               bool
	notificationInitialized            bool
	notificationVolume                 int
	notificationVolumeSaved            int
}

type settingRow struct {
	id, section, group, label, description string
	error                                  string
	keywords                               []string
	searchOnly                             bool
	searchSkip                             bool
	stacked                                bool
	inlineControl                          bool
	edgeToEdgeControl                      bool
	standalone                             func(*n.Context)
	detail                                 func(*n.Context)
	control                                func(*n.Context)
}

func (d *desktop) applyPreferences() {
	if d.preferences == nil {
		return
	}
	p := d.preferences.Current
	if source := mygo.ThemeSource(p.Theme); runtime.GOOS != "darwin" && mygo.Theme.Source() != source {
		// The window buttons and native menus follow Hearth's theme.
		mygo.Theme.SetSource(source)
	}
	dark := p.Theme == "dark" || p.Theme == "system" && mygo.Theme.IsDark()
	key, _ := json.Marshal(struct {
		Dark       bool
		Appearance design.AppearancePreferences
	}{dark, p.Appearance})
	d.applyApplicationIcon(dark)
	if d.settings.appearanceKey != string(key) {
		d.settings.appearanceKey = string(key)
		d.theme = u.NewThemeForAppearance(dark, p.Appearance)
		for _, view := range d.terminals {
			view.applyAppearance(d.theme)
		}
	}
	d.theme.SetTypography(p.Typography)
	d.theme.PointerCursor = &d.preferences.Current.PointerCursor
	locale := app.ResolveLanguage(p.Language, mygo.App.PreferredLanguages())
	if d.settings.locale != locale {
		d.settings.locale = locale
		d.tr = i18n.Translator{Locale: locale}
		mygo.App.SetLocale(locale)
		d.syncBrowserLanguage()
		d.relabelApplicationMenu()
		if d.trayIcon.icon != nil {
			_ = d.syncTrayIcon()
		}
		for _, terminal := range d.terminals {
			if terminal.window != nil && terminal.tab != nil {
				terminal.window.SetTitle(d.terminalDisplayTitle(terminal.tab))
			}
		}
	}
}

// preferenceReloadState runs one background read of the preference files at
// a time; a request during one runs another after it.
type preferenceReloadState struct {
	running, again bool
}

// reloadPreferences applies edits made to config.toml or keybindings.json
// outside Hearth: on focus, when Settings opens and when a write kept a hand
// edit. The files are read off the UI thread.
func (d *desktop) reloadPreferences() {
	if d.preferences == nil {
		return
	}
	state := &d.preferenceReload
	if state.running {
		state.again = true
		return
	}
	state.running = true
	go func() {
		read := d.preferences.LoadFiles()
		mygo.RunOnMain(func() {
			state.running = false
			changed, again := d.preferences.ApplyReload(read)
			if changed {
				d.applyReloadedPreferences()
			}
			if again || state.again {
				state.again = false
				d.reloadPreferences()
			}
		})
	}()
}

func (d *desktop) applyReloadedPreferences() {
	d.sendKeepRunning()
	_ = d.syncTrayIcon() // It logs its error.
	d.syncShortcutPreferences()
	if power := d.preferences.Current.Power; d.power.service != nil && power != d.power.status.Preferences {
		d.updatePower(c.PowerPreferencesPatch{PreventSleep: &power.PreventSleep, KeepAwakeOnLidClose: &power.KeepAwakeOnLidClose})
	}
	d.invalidateWindows()
}

func (d *desktop) showSettings(ctx *n.Context) {
	if d.settings.open {
		return
	}
	d.reloadPreferences()
	d.settings.focus = ctx.SaveFocus()
	d.settings.open = true
	d.shell.CloseSheet()
	d.external.initialized = false
	d.settings.ssh.loaded = false
	d.loadRemoteControl()
	// Provider settings may have been edited in config.toml meanwhile.
	d.loadProviderSettings()
	// The system's own settings can turn it off as well.
	d.refreshLoginStart()
	if d.settings.section == "notifications" {
		d.settings.notificationInitialized = false
	}
	if d.settings.section == "" {
		d.settings.section = "general"
	}
	if d.settings.section == "plugins" {
		d.enterPlugins()
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

func (d *desktop) closeSettings(ctx *n.Context) {
	d.leaveMcpPage()
	if d.settings.section == "archived-chats" {
		d.leaveArchivedSettings()
	}
	if d.settings.section == "git" {
		d.commitSourcePrompt()
	}
	if _, ok := settingsProjectID(d.settings.section); ok {
		d.commitProjectSettings()
	}
	if d.settings.section == agentModelsPage {
		d.closeAgentModel()
	}
	d.settings.source.picker.open = false
	d.settings.skills.detailOpen = false
	d.settings.skills.detailVersion++
	d.settings.open = false
	d.settings.returnFocus = true
	ctx.Invalidate()
}

// Settings remains a separate retained surface. Navigation does not reconstruct
// the workbench's editors, Chat drafts or active Runtime owners.
func (d *desktop) settingsPage(ctx *n.Context) {
	t, tr := d.theme, d.tr
	state := &d.settings
	if d.archived.active && (!state.open || state.section != "archived-chats") {
		d.leaveArchivedSettings()
	}
	if state.open && state.section == "general" && d.window != nil && !d.external.initialized {
		d.loadExternalApplications()
	}
	if state.scroll == nil {
		state.scroll = map[string]*n.ScrollState{}
	}
	width, _ := ctx.Size()
	navigation := settingsNavigationWidth(width)
	rows := d.settingRows()
	rows = append(rows, d.providerSettingsSearchRows()...)
	rows = append(rows, d.skillSearchRows()...)
	// Search entries for settings pages without a dedicated row.
	rows = append(rows,
		settingRow{id: "mcp-overview", section: "mcp", label: "MCP", description: d.tr.SettingsMcpDescription(), keywords: []string{"mcp", "model context protocol", "stdio", "http", "Codex", "Claude", "OpenCode", "Pi"}, searchOnly: true},
		settingRow{id: "plugins-overview", section: "plugins", label: tr.SettingsSectionsPlugins(), description: tr.SettingsPluginsDescription(), keywords: []string{"plugin", "supabase", "cloudflare", "github"}, searchOnly: true},
		settingRow{id: agentModelsRow, section: agentModelsPage, label: tr.SettingsProvidersAgentModels(), description: tr.SettingsProvidersAgentModelsDescription(), keywords: []string{tr.SettingsProvidersAgentModelsUseFor(), tr.ChatAgentsSubagents()}, searchOnly: true},
		settingRow{id: "remote-control", section: "remote", label: tr.SettingsSectionsRemote(), description: tr.RemoteControlAllow(), keywords: []string{"ssh", "remote", "host", "pair", "远程", "主机", tr.RemoteControlPair(), tr.RemoteControlAddComputer()}, searchOnly: true},
	)
	rows = append(rows, settingRow{id: "archived-chats", section: "archived-chats", label: tr.SettingsArchiveTitle(), keywords: []string{"archive", tr.SettingsArchiveRestore()}, searchOnly: true})
	if strings.TrimSpace(state.query) != "" && (state.skills.inventory == nil && state.skills.err == nil || state.skills.dirty) && !state.skills.loading {
		d.loadSettingsSkills(false)
	}
	n.Row(ctx).Key("settings-page").Fill().FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize*1.5).Background(t.Tokens.Color("canvas")).Padding(windowTitleBarHeight(ctx), 0, 0, 0).Children(func() {
		n.Column(ctx).Width(navigation).Shrink(0).FillHeight().Children(func() {
			sidebarHeaderSpace(ctx)
			n.Box(ctx).Height(8).FillWidth()
			n.Box(ctx).FillWidth().PaddingX(8).Children(func() {
				if t.SidebarMenuButton(ctx, tr.CommonBack(), false, false, func() {
					n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16)
					n.Text(ctx, tr.CommonBack()).Grow(1)
					// Escape also leaves Settings; the hint names that key.
					t.Kbd(ctx, "Esc", false).AccessHidden(true)
				}).FontWeight(400).Gap(10).TextColor(t.Tokens.Color("muted-foreground")).Clicked() ||
					// Escape anywhere on the page goes Back. A focused control
					// that handles Escape, such as a field reverting its edit,
					// takes it first, and a dialog keeps it from the page.
					state.open && !t.ModalPresent() && ctx.Shortcut(0, n.KeyEscape) {
					d.closeSettings(ctx)
				}
			})
			n.Box(ctx).Height(8).FillWidth()
			n.Box(ctx).FillWidth().Padding(8).Children(func() {
				items := []u.CommandItem{}
				tokens := strings.Fields(strings.ToLower(norm.NFKC.String(state.query)))
				if len(tokens) > 0 {
					for _, row := range rows {
						if row.searchSkip {
							continue
						}
						text := strings.ToLower(norm.NFKC.String(strings.Join(append([]string{row.label, row.description, d.settingsSectionLabel(row.section)}, row.keywords...), " ")))
						match := true
						for _, token := range tokens {
							if !strings.Contains(text, token) {
								match = false
							}
						}
						if match {
							items = append(items, u.CommandItem{ID: row.id, Value: row.id, Label: row.label, Content: func() {
								n.Icon(ctx, icons.Get(settingsDestinationFor(row.section).icon, false)).Size(16, 16)
								n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
									n.Text(ctx, row.label).MinWidth(0).SingleLine()
									n.Text(ctx, d.settingsSectionLabel(row.section)).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
								})
							}})
						}
					}
				}
				empty := tr.SettingsSearchNoResults()
				if len(tokens) > 0 && state.skills.inventory == nil {
					if state.skills.loading {
						empty = tr.SettingsSkillsLoading()
					} else if state.skills.err != nil {
						empty = tr.UserError(state.skills.err, "userErrors.settings")
					}
				}
				selected := t.Command(ctx, &state.search, &state.query, items, u.CommandOptions{Label: tr.SettingsSearchPlaceholder(), Placeholder: tr.SettingsSearchPlaceholder(), Empty: empty, NoFilter: true, MaxHeight: 320, Inline: true, HideEmpty: len(tokens) == 0, PreserveFocus: true, Input: func(ctx *n.Context, value *string) n.Element {
					var input n.Element
					t.InputGroup(ctx, u.InputGroupOptions{Label: tr.SettingsSearchPlaceholder()}, func(g *u.InputGroupContent) {
						g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16) })
						input = g.Input(value, u.FieldOptions{Label: tr.SettingsSearchPlaceholder(), Placeholder: tr.SettingsSearchPlaceholder()})
					})
					return input
				}})
				for _, row := range rows {
					if row.id == selected {
						d.selectSettingsSection(row.section, row.id)
					}
				}

			})
			if strings.TrimSpace(state.query) == "" {
				n.Scroll(ctx).FillWidth().Grow(1).Children(func() {
					for _, group := range settingsNavigation {
						// Projects precede the archive, which closes the list.
						if group.destinations[0].id == "archived-chats" {
							d.projectSettingsNavigation(ctx)
						}
						n.Column(ctx.Key(group.destinations[0].id)).FillWidth().Padding(6, 8).Children(func() {
							t.SidebarGroupLabel(ctx, group.label(tr)).Height(24).FontWeight(400)
							n.Column(ctx).FillWidth().Gap(4).Children(func() {
								for _, destination := range group.destinations {
									label := destination.label(tr)
									if t.SidebarMenuButton(ctx.Key(destination.id), label, state.section == destination.id, false, func() {
										n.Icon(ctx, icons.Get(destination.icon, false)).Size(16, 16).Shrink(0)
										n.Text(ctx, label).MinWidth(0).SingleLine()
									}).FontWeight(400).Gap(10).Clicked() {
										d.selectSettingsSection(destination.id, "")
									}
								}
							})
						})
					}
				})
			}
		})
		spacing := n.Box(ctx).Grow(1).MinWidth(0).FillHeight()
		if width >= 768 {
			top := float32(8)
			if hasWindowTitleBar {
				top = 0
			}
			spacing.Padding(top, 8, 8, 0)
		}
		if width >= 768 && !hasWindowTitleBar {
			// Include the canvas inset above the settings panel without covering controls.
			n.Box(ctx).Key("settings-top-drag").Absolute().Left(navigation).Right(0).Top(0).Height(8).DragWindow()
		}
		spacing.Children(func() {
			panel := n.Column(ctx).Fill().MinWidth(0).Background(t.Tokens.Color("background")).Clip()
			if width >= 768 {
				panel.Radius(u.WorkbenchPanelRadius)
				t.Tokens.Elevate(panel, "whisper")
			}
			panel.Children(func() {
				if !hasWindowTitleBar {
					n.Box(ctx).Height(52).Shrink(0).FillWidth().DragWindow()
				}
				// Each Provider's, plugin's and role's page keeps its own scroll position.
				scrollKey := state.section
				if state.section == "providers" && state.providers.selected != "" {
					scrollKey += "/" + state.providers.selected
				}
				if state.section == "plugins" && state.plugins.selected != "" {
					scrollKey += "/" + state.plugins.selected
				}
				if state.section == agentModelsPage && state.providers.agentModels.selected != "" {
					scrollKey += "/" + state.providers.agentModels.selected
				}
				scroll := state.scroll[scrollKey]
				if scroll == nil {
					scroll = &n.ScrollState{}
					state.scroll[scrollKey] = scroll
				}
				padding := float32(24)
				if width >= 640 {
					padding = 32
				}
				n.Scroll(ctx.Key(scrollKey)).Grow(1).MinHeight(0).FillWidth().TrackScroll(scroll).Children(func() {
					n.Column(ctx).FillWidth().Padding(padding, padding, 80, padding).AlignItems(n.Center).Children(func() {
						n.Column(ctx).FillWidth().MaxWidth(768).Gap(32).Children(func() {
							if state.section == "skills" || state.section == "plugins" {
								contentWidth := width - navigation - 2*padding
								if width >= 768 {
									contentWidth -= 8
								}
								if state.section == "skills" {
									d.settingsSkillsPage(ctx, min(contentWidth, 768))
								} else {
									d.settingsPluginsPage(ctx, min(contentWidth, 768))
								}
								return
							}
							if state.section == "remote" {
								d.remoteControlPage(ctx, width)
								return
							}
							if state.section == "mcp" {
								d.settingsMcpPage(ctx)
								return
							}
							if state.section == "shortcuts" {
								d.settingsShortcutsPage(ctx, width-navigation-2*padding)
								return
							}
							if state.section == "providers" || state.section == agentModelsPage {
								contentWidth := width - navigation - 2*padding
								if width >= 768 {
									contentWidth -= 8
								}
								if state.section == "providers" {
									d.providerSettingsPage(ctx, min(contentWidth, 768))
								} else {
									d.agentModelsSettingsPage(ctx, min(contentWidth, 768))
								}
								return
							}
							if id, ok := settingsProjectID(state.section); ok {
								contentWidth := width - navigation - 2*padding
								if width >= 768 {
									contentWidth -= 8
								}
								d.projectSettingsPage(ctx, id, min(contentWidth, 768))
								return
							}
							if state.section == "archived-chats" {
								if !state.open {
									return
								}
								d.archivedSettingsPage(ctx, width)
								return
							}
							n.Text(ctx, d.settingsSectionLabel(state.section)).FillWidth().FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2 * 1.2).FontWeight(600).LetterSpacing(-.025 * t.UIFontSize * 2).Role(n.RoleHeading).Level(1)
							d.settingsFileProblems(ctx, state.section)
							groups := []string{}
							for _, row := range rows {
								if !row.searchOnly && row.section == state.section && (len(groups) == 0 || groups[len(groups)-1] != row.group) {
									groups = append(groups, row.group)
								}
							}
							rowWidth := width
							if width < 768 {
								// The navigation leaves no room for a label beside its control.
								rowWidth -= navigation
							}
							for _, group := range groups {
								sectionRoot := n.Column(ctx).FillWidth().Gap(10)
								if state.section == "notifications" && state.reveal == "notifications-system-permission" {
									sectionRoot.TabStop(false).Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
									state.reveal = ""
								}
								sectionRoot.Children(func() {
									if group != "" {
										titleColor := t.Tokens.Color("muted-foreground")
										if t.Tokens.Dark {
											titleColor = t.Tokens.Color("faint-foreground")
										}
										n.Row(ctx).FillWidth().MinHeight(20).PaddingX(4).Gap(8).AlignItems(n.Center).TextColor(titleColor).Children(func() { n.Box(ctx).Width(12).Height(1).Background(t.Tokens.Color("edge-strong")); n.Text(ctx, group) })
									}
									if state.section == "notifications" {
										d.notificationPermissionNotice(ctx)
									}
									card := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card"))
									card.Children(func() {
										first := true
										for _, row := range rows {
											if !row.searchOnly && row.section == state.section && row.group == group {
												if !first && row.standalone == nil {
													t.Separator(ctx, false, true)
												}
												first = false
												d.settingRow(ctx, row, rowWidth)
											}
										}
										mode := design.Light
										if t.Tokens.Dark {
											mode = design.Dark
										}
										if state.section == "appearance" && group == tr.SettingsAppearanceGroupsTheme() && design.ResolveAppearance(d.preferences.Current.Appearance, mode).Custom {
											t.Separator(ctx, false, true)
											n.Row(ctx).FillWidth().Padding(8, 20).Justify(n.End).Children(func() {
												if d.settingButton(ctx, u.ButtonOptions{Label: tr.SettingsColorsResetAll(), Variant: u.ButtonGhost, Children: func() {
													n.Icon(ctx, icons.Get("ReloadIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
													n.Text(ctx, tr.SettingsColorsResetAll()).MaxLines(1)
												}}).Clicked() {
													d.preferences.Update(func(p *app.Preferences) { p.Appearance = design.UpdateAppearanceColor(p.Appearance, mode, "", "") })
												}
											})
										}
									})
								})
							}
						})
					})
				})
			})
		})
	})
}

func (d *desktop) generalAutoSaveRows() []settingRow {
	tr := d.tr
	rows := []settingRow{{id: "general-auto-save", section: "general", label: tr.SettingsAutoSaveTitle(), description: tr.SettingsAutoSaveDescription(), keywords: []string{"auto save", "autosave", "editor", "diff"}, control: func(ctx *n.Context) {
		d.preferenceChoice(ctx, d.preferences.Current.AutoSaveMode, tr.SettingsAutoSaveTitle(), []u.SelectOption{{Value: "off", Label: tr.SettingsAutoSaveOff()}, {Value: "after-delay", Label: tr.SettingsAutoSaveAfterDelay()}, {Value: "on-focus-change", Label: tr.SettingsAutoSaveOnFocusChange()}, {Value: "on-window-change", Label: tr.SettingsAutoSaveOnWindowChange()}}, func(p *app.Preferences, value string) { p.AutoSaveMode = value })
	}}}
	if d.preferences.Current.AutoSaveMode == "after-delay" {
		rows = append(rows, settingRow{id: "general-auto-save-delay", section: "general", label: tr.SettingsAutoSaveDelayTitle(), description: tr.SettingsAutoSaveDelayDescription(), keywords: []string{"delay", "milliseconds", "ms"}, control: func(ctx *n.Context) {
			owner := n.Box(ctx).Width(128)
			draft := n.Local(owner, "delay", func() string { return strconv.Itoa(d.preferences.Current.AutoSaveDelay) })
			previous := n.Local(owner, "value", func() int { return d.preferences.Current.AutoSaveDelay })
			if *previous != d.preferences.Current.AutoSaveDelay {
				*previous = d.preferences.Current.AutoSaveDelay
				*draft = strconv.Itoa(*previous)
			}
			owner.Children(func() {
				d.theme.NumberInput(ctx, draft, u.NumberFieldOptions{FieldOptions: u.FieldOptions{Label: tr.SettingsAutoSaveDelayTitle()}, Min: 100, Max: 60000, Step: 100})
				if *draft != strconv.Itoa(*previous) {
					value := 1000
					if *draft == "" {
						value = 100
					} else if number, err := strconv.ParseFloat(*draft, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
						value = int(math.Min(60000, math.Max(100, math.Floor(number+.5))))
					}
					d.preferences.Update(func(p *app.Preferences) { p.AutoSaveDelay = value })
				}
			})
		}})
	}
	return rows
}

func (d *desktop) settingAccentPresets(ctx *n.Context, value string, custom bool, label string, change func(string)) {
	tr := d.tr
	presets := []string{"#d97757", "#3b82f6", "#22c55e", "#a855f7", "#ec4899", "#eab308"}
	names := []string{tr.SettingsColorsAccentNames0(), tr.SettingsColorsAccentNames1(), tr.SettingsColorsAccentNames2(), tr.SettingsColorsAccentNames3(), tr.SettingsColorsAccentNames4(), tr.SettingsColorsAccentNames5()}
	options := []u.SelectOption{{Value: "default", Label: tr.SettingsColorsDefault()}}
	selected := "default"
	if custom {
		selected = "custom"
	}
	for index, preset := range presets {
		options = append(options, u.SelectOption{Value: preset, Label: names[index], Render: func(ctx *n.Context, item n.Element) {
			n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Size(12, 12).Radius(12 / 2.0).Background(n.Hex(preset))
				n.Text(ctx, names[index])
			})
		}})
		if custom && value == preset {
			selected = preset
		}
	}
	options = append(options, u.SelectOption{Value: "custom", Label: tr.SettingsColorsCustom()})
	// Fit the widest option beside its swatch and the selected check mark, so
	// no label truncates in any language or at any UI font size.
	width := float32(112)
	for _, option := range options {
		text, _ := ctx.MeasureText(0, n.Span{Text: option.Label, Font: d.theme.UIFont, Size: d.theme.UIFontSize})
		if option.Render != nil {
			text += 12 + 8
		}
		// Panel padding and border, option padding, gap, and check mark.
		width = max(width, float32(math.Ceil(float64(text)))+8+2+20+8+14)
	}
	n.Box(ctx).Width(width).Children(func() {
		before := selected
		d.theme.SelectChoiceWithOptions(ctx, &selected, options, u.SelectChoiceOptions{Label: label, MatchTriggerWidth: true})
		if selected != before {
			next := selected
			if next == "default" {
				next = ""
			}
			if next == "custom" {
				next = value
			}
			change(next)
		}
	})
}

type settingsDestination struct {
	id, icon string
	label    func(i18n.Translator) string
}

var settingsNavigation = []struct {
	label        func(i18n.Translator) string
	destinations []settingsDestination
}{
	{i18n.Translator.SettingsGroupsGeneral, []settingsDestination{
		{"general", "Settings02Icon", i18n.Translator.SettingsSectionsGeneral},
		{"notifications", "Notification01Icon", i18n.Translator.SettingsSectionsNotifications},
		{"appearance", "PaintBoardIcon", i18n.Translator.SettingsSectionsAppearance},
		{"shortcuts", "KeyboardIcon", i18n.Translator.SettingsSectionsShortcuts},
	}},
	{i18n.Translator.SettingsGroupsWorkflow, []settingsDestination{
		{"git", "GitCompareArrowsIcon", i18n.Translator.SettingsSectionsGitSourceControl},
		{"remote", "LaptopPhoneSyncIcon", i18n.Translator.SettingsSectionsRemote},
		{"plugins", "PuzzleIcon", i18n.Translator.SettingsSectionsPlugins},
		{agentModelsPage, "HearthlingIcon", i18n.Translator.SettingsProvidersAgentModels},
	}},
	{i18n.Translator.SettingsGroupsAiCapabilities, []settingsDestination{
		{"providers", "BotIcon", i18n.Translator.SettingsSectionsProviders},
		{"skills", "BookOpen02Icon", i18n.Translator.SettingsSectionsSkills},
		{"mcp", "McpServerIcon", i18n.Translator.SettingsSectionsMcp},
	}},
	{i18n.Translator.SettingsArchiveGroup, []settingsDestination{
		{"archived-chats", "Archive02Icon", i18n.Translator.SettingsSectionsArchivedChats},
	}},
}

func settingsDestinationFor(section string) settingsDestination {
	for _, group := range settingsNavigation {
		for _, destination := range group.destinations {
			if destination.id == section {
				return destination
			}
		}
	}
	return settingsNavigation[0].destinations[0]
}

func (d *desktop) settingsSectionLabel(section string) string {
	if id, ok := settingsProjectID(section); ok {
		if p := d.settingsProject(id); p != nil {
			return p.Project.Name
		}
	}
	return settingsDestinationFor(section).label(d.tr)
}

func (d *desktop) selectSettingsSection(section, reveal string) {
	state := &d.settings
	if _, ok := settingsProjectID(state.section); ok {
		d.commitProjectSettings()
	}
	if state.section == "archived-chats" && section != state.section {
		d.leaveArchivedSettings()
	}
	if section == "notifications" && state.section != section {
		state.notificationInitialized = false
	}
	if state.section == "mcp" && section != "mcp" {
		d.leaveMcpPage()
	}
	if state.section == "git" && section != "git" {
		d.commitSourcePrompt()
		state.source.picker.open = false
	}
	if state.section == agentModelsPage || section == agentModelsPage {
		// Choosing the page from the navigation returns to the list.
		d.closeAgentModel()
	}
	if section == "remote" && state.section != section {
		state.ssh.loaded = false
		state.ssh.mode = ""
		state.ssh.message = i18n.UserMessage{}
	}
	if section == "remote" {
		d.loadRemoteControl()
	}
	if section == "providers" && reveal == "" {
		// Choosing Agents from the navigation returns to the list.
		state.providers.selected = ""
	}
	if section == "plugins" {
		state.plugins.selected = ""
		if state.open {
			d.enterPlugins()
		}
	}
	state.section, state.query, state.reveal = section, "", reveal
	if id, ok := settingsProjectID(section); ok {
		d.enterProjectSettings(id)
	}
	if section == "skills" && strings.HasPrefix(reveal, "skill-") {
		state.skills.query, state.skills.scope, state.skills.provider = "", "all", "all"
		state.skills.unused, state.skills.outdated = false, false
	}
}

// normalizeSearch folds a settings query or haystack for case- and
// width-insensitive matching.
func normalizeSearch(value string) string {
	return strings.ToLower(norm.NFKC.String(strings.TrimSpace(value)))
}

// settingsPageTitle is the heading of a custom settings page; it takes the
// focus when settings search reveals revealID.
// settingsFileProblems lists what config.toml or keybindings.json holds that
// Hearth cannot use and the section's settings read, so a hand edit that did
// not apply is not silent. A file that cannot be read concerns each section
// with settings in it.
func (d *desktop) settingsFileProblems(ctx *n.Context, section string) {
	if d.preferences == nil {
		return
	}
	var problems []string
	for _, problem := range d.preferences.Problems() {
		if slices.Contains(preferenceProblemSections(problem), section) {
			problems = append(problems, problem.Text())
		}
	}
	if len(problems) == 0 {
		return
	}
	t := d.theme
	n.Column(ctx.Key("settings-file-problems")).FillWidth().Gap(4).Role(n.RoleStatus).Children(func() {
		n.Text(ctx, d.tr.SettingsConfigProblems()).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive"))
		for i, problem := range problems {
			n.Text(ctx.Key(i), problem).FillWidth().Wrap().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
		}
	})
}

// preferenceProblemSections names the Settings sections that show a setting
// of the problem's table.
func preferenceProblemSections(problem app.PreferenceProblem) []string {
	if problem.File == "keybindings.json" {
		return []string{"shortcuts"}
	}
	table, _, _ := strings.Cut(problem.Key, ".")
	switch table {
	case "":
		return []string{"general", "appearance", "notifications", "git", "providers"}
	case "appearance", "notifications":
		return []string{table}
	case "diff":
		return []string{"git"}
	case "model_picker":
		return []string{"providers"}
	default: // general, editor, open_in, power, browser
		return []string{"general"}
	}
}

func (d *desktop) settingsPageTitle(ctx *n.Context, text, revealID string) n.Element {
	t := d.theme
	title := n.Text(ctx, text).FontSize(t.UIFontSize * 2).FixedLineHeight(t.UIFontSize * 2 * 1.2).FontWeight(600).LetterSpacing(-.025 * t.UIFontSize * 2).Role(n.RoleHeading).Level(1)
	if revealID != "" && d.settings.reveal == revealID {
		title.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollStart})
		d.settings.reveal = ""
	}
	return title
}

// settingsNavigationWidth is the width of the list of settings pages. A window
// narrow enough, as at a large interface zoom, leaves more of it to the page.
func settingsNavigationWidth(window float32) float32 {
	if window < 640 {
		return 176
	}
	return 256
}

func settingRowPadding(width float32) float32 {
	if width >= 640 {
		return 20
	}
	return 16
}

func (d *desktop) settingRow(ctx *n.Context, row settingRow, width float32) {
	if row.standalone != nil {
		row.standalone(ctx)
		return
	}
	t := d.theme
	padding := settingRowPadding(width)
	horizontalPadding := padding
	if row.edgeToEdgeControl {
		horizontalPadding = 0
	}
	root := n.Column(ctx.Key(row.id)).FillWidth().MinWidth(0).Padding(14, horizontalPadding).Gap(12).Role(n.RoleGroup).Label(row.label).TabStop(false)
	inline := !row.stacked && (width >= 640 || row.inlineControl)
	if inline {
		root.Row().AlignItems(n.Center).Justify(n.SpaceBetween)
	}
	if d.settings.reveal == row.id {
		root.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
		d.settings.reveal = ""
	}
	root.Children(func() {
		text := n.Column(ctx).MinWidth(0).Gap(4)
		if row.edgeToEdgeControl {
			text.PaddingX(padding)
		}
		var description n.Element
		if inline {
			text.Grow(1)
		} else {
			text.FillWidth()
		}
		text.Children(func() {
			n.Text(ctx, row.label).FillWidth().FontWeight(400).Role(n.RoleHeading).Level(3)
			if row.description != "" {
				description = n.Text(ctx, row.description).FillWidth().FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground"))
			}
			if row.detail != nil {
				row.detail(ctx)
			}
			if row.error != "" {
				n.Text(ctx, row.error).FillWidth().FontSize(t.CaptionFontSize()).FixedLineHeight(20).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
			}
		})
		controls := n.Row(ctx).MinWidth(0).Shrink(0).AlignItems(n.Center)
		if !inline {
			controls.FillWidth()
		}
		controls.Children(func() { row.control(ctx) })
		if row.id == "general-auto-save" && d.settings.layoutEvidencePath != "" {
			if root.LayoutBounds().W == 0 && d.settings.layoutEvidenceFrames < 2 {
				d.settings.layoutEvidenceFrames++
				ctx.AnimationFrame()
			}
			w, h := ctx.Size()
			natural, _ := ctx.MeasureText(0, n.Span{Text: row.description, Font: t.UIFont, Size: t.UIFontSize - 2, Weight: 400})
			wrappedWidth, wrappedHeight := ctx.MeasureText(description.LayoutBounds().W, n.Span{Text: row.description, Font: t.UIFont, Size: t.UIFontSize - 2, Weight: 400})
			raw, _ := json.Marshal(struct {
				Viewport                                   [2]float32
				Root, Text, Description, Controls          n.Rect
				UIFont                                     string
				Size, Natural, WrappedWidth, WrappedHeight float32
				Samples                                    map[string]float32
			}{[2]float32{w, h}, root.LayoutBounds(), text.LayoutBounds(), description.LayoutBounds(), controls.LayoutBounds(), t.UIFont, t.UIFontSize - 2, natural, wrappedWidth, wrappedHeight, func() map[string]float32 {
				values := map[string]float32{}
				for _, value := range []string{" Git ", "。", strings.TrimSuffix(row.description, "。"), "自动保存普通文件和可编辑差异中的更改"} {
					size, _ := ctx.MeasureText(0, n.Span{Text: value, Font: t.UIFont, Size: t.UIFontSize - 2, Weight: 400})
					values[value] = size
				}
				return values
			}()})
			if string(raw) != d.settings.layoutEvidence {
				d.settings.layoutEvidence = string(raw)
				_ = os.WriteFile(d.settings.layoutEvidencePath, raw, 0600)
			}
		}
	})
}

// Settings CSS fixes descendant control text to the user's UI size, including
// compact buttons. Keep control geometry while overriding their text scale.
func (d *desktop) settingButton(ctx *n.Context, options u.ButtonOptions) n.Element {
	return d.theme.Button(ctx, options).FontWeight(400).FontSize(d.theme.UIFontSize).LetterSpacing(-.006 * d.theme.UIFontSize)
}

// settingsControlWidth keeps single-value setting controls on one right-aligned
// column, so their leading edges line up across rows and pages.
const settingsControlWidth float32 = 224

// settingSelect is the select of a setting row: settingsControlWidth wide,
// filling the row on a narrow window, with a panel as wide as its trigger.
// It reports whether the user chose another value.
// settingControl returns the box a settings row's dropdown fills, so every
// dropdown control shares one width and narrow-window rule.
func settingControl(ctx *n.Context) n.Element {
	owner := n.Box(ctx).Width(settingsControlWidth).MaxWidthPercent(100)
	if viewport, _ := ctx.Size(); viewport < 768 {
		owner.FillWidth()
	}
	return owner
}

func (d *desktop) settingSelect(ctx *n.Context, value *string, options []u.SelectOption, o u.SelectChoiceOptions) bool {
	owner := settingControl(ctx)
	before := *value
	o.MatchTriggerWidth = true
	owner.Children(func() { d.theme.SelectChoiceWithOptions(ctx, value, options, o) })
	return *value != before
}

func (d *desktop) preferenceChoice(ctx *n.Context, value, label string, options []u.SelectOption, change func(*app.Preferences, string)) {
	if d.settingSelect(ctx, &value, options, u.SelectChoiceOptions{Label: label}) {
		d.preferences.Update(func(p *app.Preferences) { change(p, value) })
		ctx.Invalidate()
	}
}

// languageOptions are the languages Hearth speaks, each by its own name.
func (d *desktop) languageOptions() []u.SelectOption {
	return []u.SelectOption{{Value: "system", Label: d.tr.SettingsThemeSystem()}, {Value: "en", Label: "English"}, {Value: "ja", Label: "日本語"}, {Value: "zh-CN", Label: "简体中文"}, {Value: "zh-TW", Label: "繁體中文（台灣）"}, {Value: "zh-HK", Label: "繁體中文（香港）"}}
}

func (d *desktop) settingRows() []settingRow {
	tr := d.tr
	rows := []settingRow{{id: "general-language", section: "general", label: tr.SettingsLanguageTitle(), description: tr.SettingsLanguageDescription(), keywords: []string{"English", "日本語", "简体中文", "繁體中文", "System"}, control: func(ctx *n.Context) {
		d.preferenceChoice(ctx, d.preferences.Current.Language, tr.SettingsLanguageLabel(), d.languageOptions(), func(p *app.Preferences, value string) { p.Language = value })
	}}}
	rows = append(rows, d.generalAutoSaveRows()...)
	rows = append(rows, d.externalApplicationRow())
	rows = append(rows, d.applicationUpdateRow())
	rows = append(rows, d.backgroundRows()...)
	rows = append(rows, d.powerRows()...)
	rows = append(rows, d.notificationRows()...)
	rows = append(rows, settingRow{id: "git-default-diff-layout", section: "git", label: tr.SettingsGitSourceControlDefaultDiffLayoutTitle(), description: tr.SettingsGitSourceControlDefaultDiffLayoutDescription(), control: func(ctx *n.Context) {
		d.preferenceChoice(ctx, d.preferences.Current.DefaultDiffLayout, tr.SettingsGitSourceControlDefaultDiffLayoutTitle(), []u.SelectOption{{Value: "side-by-side", Label: tr.SettingsGitSourceControlSideBySide(), Icon: "LayoutTwoColumnIcon"}, {Value: "inline", Label: tr.SettingsGitSourceControlInline(), Icon: "LayoutTwoRowIcon"}}, func(p *app.Preferences, value string) { p.DefaultDiffLayout = value })
	}})
	rows = append(rows, d.sourceGenerationSettingsRows()...)
	themeRows := []settingRow{{id: "appearance-theme", label: tr.SettingsThemeTitle(), description: tr.SettingsThemeDescription(), control: func(ctx *n.Context) {
		d.preferenceChoice(ctx, d.preferences.Current.Theme, tr.SettingsThemeTitle(), []u.SelectOption{{Value: "system", Label: tr.SettingsThemeSystem()}, {Value: "light", Label: tr.SettingsThemeLight()}, {Value: "dark", Label: tr.SettingsThemeDark()}}, func(p *app.Preferences, value string) { p.Theme = value })
	}},
		{id: "appearance-color-theme", label: tr.SettingsColorsTheme(), description: tr.SettingsColorsThemeDescription(), control: func(ctx *n.Context) {
			d.settingThemeFamily(ctx)
		}}}
	for _, field := range []string{"accent", "background", "foreground"} {
		label, description := tr.SettingsColorsAccent(), tr.SettingsColorsEditing(tr.SettingsThemeLight())
		if d.theme.Tokens.Dark {
			description = tr.SettingsColorsEditing(tr.SettingsThemeDark())
		}
		if field == "background" {
			label, description = tr.SettingsColorsBackground(), tr.SettingsColorsBackgroundDescription()
		}
		if field == "foreground" {
			label, description = tr.SettingsColorsForeground(), tr.SettingsColorsForegroundDescription()
		}
		themeRows = append(themeRows, settingRow{id: "appearance-color-" + field, label: label, description: description, control: func(ctx *n.Context) { d.settingColor(ctx, field, label) }})
	}
	for _, row := range themeRows {
		row.section = "appearance"
		row.group = tr.SettingsAppearanceGroupsTheme()
		rows = append(rows, row)
	}
	for _, code := range []bool{false, true} {
		fontLabel, fontDescription, fontID := tr.SettingsUiFontTitle(), tr.SettingsUiFontDescription(), "ui"
		if code {
			fontLabel, fontDescription, fontID = tr.SettingsCodeFontTitle(), tr.SettingsCodeFontDescription(), "code"
		}
		rows = append(rows, settingRow{id: "appearance-" + fontID + "-font", section: "appearance", group: tr.SettingsAppearanceGroupsFonts(), label: fontLabel, description: fontDescription, control: func(ctx *n.Context) { d.settingFontFamily(ctx, code, fontLabel) }})
		label, description, id := tr.SettingsUiFontSizeTitle(), tr.SettingsUiFontSizeDescription(), "ui"
		if code {
			label, description, id = tr.SettingsCodeFontSizeTitle(), tr.SettingsCodeFontSizeDescription(), "code"
		}
		rows = append(rows, settingRow{id: "appearance-" + id + "-font-size", section: "appearance", group: tr.SettingsAppearanceGroupsFonts(), label: label, description: description, control: func(ctx *n.Context) { d.settingFontSize(ctx, code, label) }})
	}
	rows = append(rows, settingRow{id: "appearance-zoom", section: "appearance", group: tr.SettingsAppearanceGroupsOther(), label: tr.SettingsZoomTitle(), control: func(ctx *n.Context) {
		levels := make([]u.SelectOption, len(design.ZoomLevels))
		for i, percent := range design.ZoomLevels {
			levels[i] = u.SelectOption{Value: strconv.Itoa(percent), Label: strconv.Itoa(percent) + "%"}
		}
		value := strconv.Itoa(d.preferences.Current.Zoom)
		if d.settingSelect(ctx, &value, levels, u.SelectChoiceOptions{Label: tr.SettingsZoomTitle()}) {
			percent, _ := strconv.Atoi(value)
			d.setInterfaceZoom(percent)
		}
	}})
	rows = append(rows, settingRow{id: "appearance-pointer-cursor", section: "appearance", group: tr.SettingsAppearanceGroupsOther(), label: tr.SettingsPointerCursorTitle(), description: tr.SettingsPointerCursorDescription(), control: func(ctx *n.Context) {
		value := d.preferences.Current.PointerCursor
		before := value
		d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsPointerCursorTitle()})
		if value != before {
			d.preferences.Update(func(p *app.Preferences) { p.PointerCursor = value })
		}
	}})
	rows = append(rows, settingRow{id: "appearance-show-hearthling", section: "appearance", group: tr.SettingsAppearanceGroupsOther(), label: tr.SettingsShowHearthlingTitle(), control: func(ctx *n.Context) {
		value := d.preferences.Current.ShowHearthling
		before := value
		d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsShowHearthlingTitle()})
		if value != before {
			d.preferences.Update(func(p *app.Preferences) { p.ShowHearthling = value })
			d.hearthlingArrives = value
		}
	}})
	return rows
}

func (d *desktop) settingFontSize(ctx *n.Context, code bool, label string) {
	p := d.preferences.Current.Typography
	value, minimum, maximum := p.UISize, design.MinUIFontSize, design.MaxUIFontSize
	if code {
		value, minimum, maximum = p.CodeSize, design.MinCodeFontSize, design.MaxCodeFontSize
	}
	owner := n.Row(ctx).Width(128).Gap(12).AlignItems(n.Center).TabStop(false)
	draft := n.Local(owner, "draft", func() string { return strconv.Itoa(value) })
	previous := n.Local(owner, "value", func() int { return value })
	if *previous != value {
		*draft = strconv.Itoa(value)
		*previous = value
	}
	owner.Children(func() {
		n.Box(ctx).Width(96).Shrink(0).Children(func() {
			input := d.theme.NumberInput(ctx, draft, u.NumberFieldOptions{FieldOptions: u.FieldOptions{Label: label}, Min: float64(minimum), Max: float64(maximum), Step: 1}).FontSize(d.theme.UIFontSize)
			apply := func(next int) {
				if next == value {
					return
				}
				d.preferences.Update(func(p *app.Preferences) {
					if code {
						p.Typography.CodeSize = next
					} else {
						p.Typography.UISize = next
					}
				})
			}
			if number, err := strconv.Atoi(*draft); err == nil && number >= minimum && number <= maximum && number != value {
				apply(number)
			}
			commit := func() {
				number, err := strconv.ParseFloat(strings.TrimSpace(*draft), 64)
				if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
					*draft = strconv.Itoa(value)
					return
				}
				next := design.ClampFontSize(number, minimum, maximum)
				*draft = strconv.Itoa(next)
				apply(next)
				d.preferences.Commit()
			}
			if input.FocusLeft() {
				commit()
			}
			if input.Submitted() || input.Shortcut(0, n.KeyEnter) {
				commit()
				owner.Focus()
			}
			if input.Shortcut(0, n.KeyEscape) {
				*draft = strconv.Itoa(value)
			}
		})
		n.Text(ctx, "px").Width(20).Shrink(0).TextColor(d.theme.Tokens.Color("muted-foreground"))
	})
}

func (d *desktop) settingColor(ctx *n.Context, field, label string) {
	mode := design.Light
	if d.theme.Tokens.Dark {
		mode = design.Dark
	}
	appearance := d.preferences.Current.Appearance
	colors := design.ResolveAppearance(appearance, mode).Colors
	value := colors.Accent
	if field == "background" {
		value = colors.Background
	}
	if field == "foreground" {
		value = colors.Foreground
	}
	owner := n.Row(ctx.Key(appearance.Series + ":" + string(mode))).MaxWidthPercent(100).Gap(8).Wrap().AlignItems(n.Center).TabStop(false)
	draft := n.Local(owner, "draft", func() string { return value })
	previous := n.Local(owner, "value", func() string { return value })
	if *previous != value {
		*previous = value
		*draft = value
	}
	apply := func(next string) {
		d.preferences.Update(func(p *app.Preferences) {
			selected := p.Appearance.Series
			p.Appearance.Series = appearance.Series
			p.Appearance = design.UpdateAppearanceColor(p.Appearance, mode, field, next)
			p.Appearance.Series = selected
		})
	}
	owner.Children(func() {
		if field == "accent" {
			d.settingAccentPresets(ctx, value, appearance.Overrides[appearance.Series][mode][field] != "", label, apply)
		}
		n.Row(ctx).MaxWidthPercent(100).Gap(4).AlignItems(n.Center).Children(func() {
			n.Box(ctx).Width(settingsControlWidth).MinWidth(0).Shrink(1).Children(func() {
				d.theme.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
					g.Addon(u.InlineStart, func() {
						color := n.Hex(value)
						anchor := d.theme.ButtonBase(ctx, false).Size(20, 20).Shrink(0).Radius(20/2.0).Background(color).Border(0, n.Transparent).Role(n.RoleColorWell).Label(label).Description(value)
						open := n.Local(anchor, "open", func() bool { return false })
						if anchor.Clicked() {
							*open = !*open
						}
						d.colorPickerPopover(ctx, anchor, open, label, value, apply, d.preferences.Commit)
						// Closing the picker ends an adjustment made from the keyboard too.
						wasOpen := n.Local(anchor, "was-open", func() bool { return false })
						if *wasOpen && !*open {
							d.preferences.Commit()
						}
						*wasOpen = *open
					})
					input := g.Input(draft, u.FieldOptions{Label: label + " HEX"}).FontSize(d.theme.UIFontSize).MaxLength(7)
					commit := func() {
						next := design.NormalizeThemeColor(*draft)
						if next != "" && next != value {
							apply(next)
						}
						d.preferences.Commit()
						if next == "" {
							*draft = value
						} else {
							*draft = next
						}
					}
					if input.FocusLeft() {
						commit()
					}
					if input.Submitted() || input.Shortcut(0, n.KeyEnter) {
						commit()
						owner.Focus()
					}
					if input.Shortcut(0, n.KeyEscape) {
						*draft = value
					}
				})
			})
			if appearance.Overrides[appearance.Series][mode][field] != "" {
				resetLabel := d.tr.SettingsColorsReset()
				reset := d.settingButton(ctx, u.ButtonOptions{Label: resetLabel, Variant: u.ButtonGhost, Size: "icon", Children: func() { n.Icon(ctx, icons.Get("ReloadIcon", false)).Size(16, 16) }}).Shrink(0)
				if d.theme.Tooltip(ctx, reset, resetLabel).Clicked() {
					apply("")
				}
			}
		})
	})
}

func (d *desktop) settingThemeFamily(ctx *n.Context) {
	t, tr := d.theme, d.tr
	draw := func(ctx *n.Context, family design.ThemeSeries) {
		palette := family.Light
		if t.Tokens.Dark {
			palette = family.Dark
		}
		n.Row(ctx).Grow(1).MinWidth(0).Gap(8).AlignItems(n.Center).Children(func() {
			n.Box(ctx).Size(24, 24).Radius(24/2.0).Shrink(0).Background(n.Hex(palette.Background)).TextColor(n.Hex(palette.Accent)).Border(1, n.Hex(palette.Foreground).Alpha(48.0/255)).Center().Children(func() { n.Text(ctx, "Aa").FontWeight(500) })
			n.Text(ctx, family.Name).MinWidth(0).SingleLine()
		})
	}
	options := []u.SelectOption{}
	for _, family := range design.ThemeFamilies() {
		options = append(options, u.SelectOption{Value: family.ID, Label: family.Name, Render: func(ctx *n.Context, item n.Element) { draw(ctx, family) }})
	}
	value := d.preferences.Current.Appearance.Series
	if d.settingSelect(ctx, &value, options, u.SelectChoiceOptions{Label: tr.SettingsColorsTheme(), RenderValue: func(ctx *n.Context, text string) { draw(ctx, design.GetColorTheme(value)) }}) {
		d.preferences.Update(func(p *app.Preferences) { p.Appearance.Series = value })
		ctx.Invalidate()
	}
}
