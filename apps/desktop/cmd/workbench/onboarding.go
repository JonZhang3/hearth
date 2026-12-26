package main

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

const (
	// The steps keep their size from page to page. Longer content scrolls.
	onboardingWidth, onboardingHeight = 572, 580
	// onboardingInset is the space beside the content, whose scroll bar stays in it.
	onboardingInset = 36
	// onboardingPictureShare is how much of the window the picture beside the
	// steps takes, as long as the steps have onboardingStepsWidth.
	onboardingPictureShare, onboardingStepsWidth = float32(.445), float32(490)
)

type onboardingStep uint8

const (
	onboardingAppearance onboardingStep = iota
	onboardingAgents
	onboardingProject
	onboardingSteps
)

// onboardingState is the pages of the first launch, which take the place of the
// workbench until the person has gone through them.
type onboardingState struct {
	step       onboardingStep
	hearthling assets.HearthlingState
	foot       n.Point // Where Hearthling stands in the window.
	height     float32 // Hearthling's.
	clock      float32 // Seconds the picture has moved, until painted.
	painted    time.Time
	copied     string // The Agent whose sign-in command was copied last.
}

// onboardingShown reports whether the first launch's pages show.
func (d *desktop) onboardingShown() bool {
	return d.preferences != nil && d.preferences.Current.Onboarding
}

// finishOnboarding leaves the pages for good and opens the workbench.
func (d *desktop) finishOnboarding() {
	d.preferences.Update(func(p *app.Preferences) { p.Onboarding = false })
	d.onboarding = onboardingState{}
	d.hearthlingArrives = true
	d.requestInitialNotificationPermission()
	d.window.Invalidate()
}

// showOnboardingStep opens a page. Agents are checked again on the way in, as
// one may have been installed since the start.
func (d *desktop) showOnboardingStep(step onboardingStep) {
	d.onboarding.step = step
	if step == onboardingAgents {
		d.refreshProviderSettings("")
	}
}

func (d *desktop) onboardingPage(ctx *n.Context) {
	t, s := d.theme, &d.onboarding
	if s.step == onboardingProject && !d.projectAdding && len(d.namedProjects()) > 0 {
		// The first Project is there. The page has nothing left to ask.
		go mygo.RunOnMain(func() {
			if d.onboardingShown() {
				d.finishOnboarding()
			}
		})
	}
	window, height := ctx.Size()
	picture := min(window*onboardingPictureShare, window-onboardingStepsWidth)
	// The frame is the workbench's, which takes the page's place in the end.
	n.Row(ctx).Fill().Padding(windowTitleBarHeight, 0, 0, 0).Background(t.Tokens.Color("canvas")).Children(func() {
		n.Box(ctx).Width(picture).Shrink(0).FillHeight().Children(func() {
			d.onboardingPicture(ctx, n.Rect{Y: windowTitleBarHeight, W: picture, H: height - windowTitleBarHeight})
		})
		inset := u.WorkbenchPanelInset(window)
		top := inset
		if windowTitleBarHeight > 0 {
			top = 0
		}
		n.Box(ctx).Grow(1).MinWidth(0).FillHeight().Padding(top, inset, inset, 0).Children(func() {
			panel := n.Column(ctx).Fill().Center().Radius(u.WorkbenchPanelRadius).Background(t.Tokens.Color("background"))
			t.Tokens.Elevate(panel, "whisper")
			panel.Children(func() {
				n.Column(ctx).FillWidth().MaxWidth(onboardingWidth).Height(onboardingHeight).MaxHeightPercent(94).Children(func() {
					body := n.Scroll(ctx.Key(int(s.step))).FillWidth().Grow(1).MinHeight(0).PaddingX(onboardingInset)
					body.AnimatePoseFrom(n.Pose{X: 12, Fade: 1}, n.Pose{}, t.Tokens.Animation("motion-base", "easing-standard"))
					body.Children(func() {
						switch s.step {
						case onboardingAppearance:
							d.onboardingAppearancePage(ctx)
						case onboardingAgents:
							d.onboardingAgentsPage(ctx)
						default:
							d.onboardingProjectPage(ctx)
						}
					})
					d.onboardingFooter(ctx.Key("footer"))
				})
			})
		})
	})
	// The window has no title bar of its own to drag.
	n.Box(ctx.Key("drag")).Absolute().Top(0).Left(0).Right(0).Height(max(windowTitleBarHeight, 36)).DragWindow()
}

func (d *desktop) onboardingTitle(ctx *n.Context, title, description string) {
	size := d.theme.UIFontSize * 1.85
	n.Text(ctx, title).Wrap().FontSize(size).FixedLineHeight(size * 1.3).FontWeight(600).Role(n.RoleHeading).Level(1)
	n.Text(ctx, description).Wrap().Margin(6, 0, 0, 0).TextColor(d.theme.Tokens.Color("muted-foreground"))
}

func (d *desktop) onboardingFooter(ctx *n.Context) {
	// The buttons have no surface, so their text lines up with the page's edge.
	const buttonInset = 16
	t, tr, s := d.theme, d.tr, &d.onboarding
	n.Row(ctx).FillWidth().Shrink(0).Padding(16, onboardingInset-buttonInset, 0, onboardingInset).Gap(8).AlignItems(n.Center).Children(func() {
		n.Row(ctx).Grow(1).Gap(7).AlignItems(n.Center).Role(n.RoleImage).Label(tr.OnboardingProgress(strconv.Itoa(int(s.step)+1), int(onboardingSteps))).Children(func() {
			for step := range onboardingSteps {
				width, color := float32(6), t.Tokens.Color("edge-strong")
				if step == s.step {
					width, color = 18, t.Tokens.Color("primary")
				}
				dot := n.Box(ctx.Key(int(step))).Height(6).Radius(3).AccessHidden(true)
				motion := t.Tokens.Animation("motion-base", "easing-standard")
				dot.Width(dot.AnimateTo("width", width, motion)).Background(dot.AnimateColor("color", color, motion))
			}
		})
		if s.step == onboardingProject && t.Button(ctx.Key("later"), u.ButtonOptions{Label: tr.OnboardingProjectLater(), Variant: u.ButtonGhost, Size: "lg", MutedForeground: true, Disabled: d.projectAdding}).Clicked() {
			d.finishOnboarding()
		}
		if s.step > 0 && t.Button(ctx.Key("back"), u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonGhost, Size: "lg", MutedForeground: true, Disabled: d.projectAdding, Children: func() {
			n.Icon(ctx, icons.Get("ArrowLeft02Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, tr.CommonBack()).MaxLines(1)
		}}).Clicked() {
			d.showOnboardingStep(s.step - 1)
		}
		if s.step < onboardingProject && t.Button(ctx.Key("continue"), u.ButtonOptions{Label: tr.OnboardingContinue(), Variant: u.ButtonGhost, Size: "lg", Children: func() {
			n.Text(ctx, tr.OnboardingContinue()).MaxLines(1)
			n.Icon(ctx, icons.Get("ArrowRight02Icon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
		}}).TextColor(t.Tokens.Color("primary")).Clicked() {
			d.showOnboardingStep(s.step + 1)
			s.hearthling.React(ctx.Now(), assets.HearthlingCheer)
		}
	})
}

func (d *desktop) onboardingAppearancePage(ctx *n.Context) {
	t, tr, p := d.theme, d.tr, d.preferences.Current
	d.onboardingTitle(ctx, tr.OnboardingAppearanceTitle(), tr.OnboardingAppearanceDescription())
	n.Row(ctx).FillWidth().Margin(26, 0, 0, 0).AlignItems(n.Center).Children(func() {
		n.Text(ctx, tr.SettingsLanguageTitle()).Grow(1)
		d.preferenceChoice(ctx, p.Language, tr.SettingsLanguageLabel(), d.languageOptions(), func(p *app.Preferences, value string) { p.Language = value })
	})

	n.Text(ctx, tr.SettingsThemeTitle()).Margin(24, 0, 12, 0)
	family := design.GetColorTheme(p.Appearance.Series)
	n.Row(ctx).FillWidth().Gap(12).Role(n.RoleRadioGroup).Label(tr.SettingsThemeTitle()).FocusGroup(n.Horizontal).Children(func() {
		for _, mode := range []struct {
			value, label string
			palettes     []design.Palette
		}{
			{"system", tr.SettingsThemeSystem(), []design.Palette{family.Light, family.Dark}},
			{"light", tr.SettingsThemeLight(), []design.Palette{family.Light}},
			{"dark", tr.SettingsThemeDark(), []design.Palette{family.Dark}},
		} {
			choice := t.ButtonBase(ctx.Key(mode.value), false).Column().Grow(1).Width(0).Gap(10).AlignItems(n.Center).Role(n.RoleRadio).Checked(p.Theme == mode.value).Label(mode.label).FocusRing(false)
			choice.Children(func() {
				d.onboardingChoiceFrame(n.Box(ctx).FillWidth().Height(94), choice, p.Theme == mode.value, u.RadiusLG).Children(func() {
					n.Row(ctx).Fill().Radius(u.RadiusLG).Clip().Border(1, t.Tokens.Color("edge")).Children(func() {
						for _, palette := range mode.palettes {
							onboardingModePicture(ctx, palette)
						}
					})
				})
				n.Text(ctx, mode.label)
			})
			if choice.Clicked() {
				d.preferences.Update(func(p *app.Preferences) { p.Theme = mode.value })
				ctx.Invalidate()
			}
		}
	})

	n.Text(ctx, tr.SettingsColorsTheme()).Margin(24, 0, 10, 0)
	n.Row(ctx).FillWidth().Justify(n.SpaceBetween).Role(n.RoleRadioGroup).Label(tr.SettingsColorsTheme()).FocusGroup(n.Horizontal).Children(func() {
		for _, family := range design.ThemeFamilies() {
			palette, selected := family.Light, family.ID == p.Appearance.Series
			if t.Tokens.Dark {
				palette = family.Dark
			}
			swatch := t.ButtonBase(ctx.Key(family.ID), false).Size(34, 34).Role(n.RoleRadio).Checked(selected).Label(family.Name).FocusRing(false)
			d.onboardingChoiceFrame(swatch, swatch, selected, 13).Children(func() {
				background, accent := n.Hex(palette.Background), n.Hex(palette.Accent)
				n.Box(ctx).Fill().Radius(13).Border(1, t.Tokens.Color("edge-strong")).LinearGradient(n.LinearGradient{Angle: 135, Stops: []n.GradientStop{
					{Color: background, At: 0}, {Color: background, At: .5}, {Color: accent, At: .5}, {Color: accent, At: 1},
				}})
			})
			if t.Tooltip(ctx, swatch, family.Name).Clicked() {
				d.preferences.Update(func(p *app.Preferences) { p.Appearance.Series = family.ID })
				ctx.Invalidate()
			}
		}
	})
}

// onboardingChoiceFrame rings a choice's picture, whose corners have the given
// radius: clearly when it is chosen, and faintly under the pointer.
func (d *desktop) onboardingChoiceFrame(frame, control n.Element, selected bool, radius float32) n.Element {
	color := n.Transparent
	switch {
	case control.FocusVisible() && !selected:
		color = d.theme.Tokens.Color("ring")
	case selected:
		color = d.theme.Tokens.Color("primary")
	case control.Hovered():
		color = d.theme.Tokens.Color("edge-strong")
	}
	return frame.Padding(2).Border(2, color).Radius(radius + 4)
}

// onboardingModePicture draws a small window in a theme's colors.
func onboardingModePicture(ctx *n.Context, palette design.Palette) {
	ink := n.Hex(palette.Foreground)
	n.Row(ctx).Grow(1).Width(0).FillHeight().Background(n.Hex(palette.Background)).Children(func() {
		n.Box(ctx).WidthPercent(30).FillHeight().Background(ink.Alpha(.05))
		n.Column(ctx).Grow(1).Padding(14, 10).Gap(7).Children(func() {
			n.Box(ctx).WidthPercent(70).Height(6).Radius(3).Background(ink.Alpha(.16))
			n.Box(ctx).WidthPercent(45).Height(6).Radius(3).Background(ink.Alpha(.16))
			n.Box(ctx).FillWidth().Height(12).Margin(9, 0, 0, 0).Radius(6).Border(1, ink.Alpha(.18))
		})
	})
}

func (d *desktop) onboardingAgentsPage(ctx *n.Context) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	d.onboardingTitle(ctx, tr.OnboardingAgentsTitle(), tr.OnboardingAgentsDescription())
	n.Box(ctx).Height(14).Shrink(0)
	entries := d.sidebarProviders.entries
	if len(entries) == 0 {
		n.Text(ctx, tr.SettingsProvidersLoading()).TextColor(muted).Role(n.RoleStatus)
	}
	first := true
	for _, entry := range entries {
		if !entry.Config.Enabled {
			continue
		}
		if !first {
			d.providerSettingsDivider(ctx.Key(entry.Config.InstanceID + "-edge"))
		}
		first = false
		d.onboardingAgent(ctx.Key(entry.Config.InstanceID), entry)
	}
}

// onboardingAgentReady reports whether an Agent can take work now.
func (d *desktop) onboardingAgentReady(entry c.ProviderSettingsEntry) bool {
	_, glyph, _ := d.providerSettingsStatus(entry)
	accounts, _ := d.providerAccountState(entry.Config.InstanceID)
	signedIn := entry.Snapshot != nil && entry.Snapshot.Installed && entry.Snapshot.Status != "checking" && accounts.ActiveAccountID != nil
	return glyph == "CheckmarkCircle02Icon" || signedIn && glyph != "CancelCircleIcon"
}

// onboardingAgent shows whether an Agent is ready, and the one thing it needs.
func (d *desktop) onboardingAgent(ctx *n.Context, entry c.ProviderSettingsEntry) {
	t, tr := d.theme, d.tr
	id, kind := entry.Config.InstanceID, entry.Config.Kind
	row := d.providerAccountRowFor(id)
	accounts, _ := d.providerAccountState(id)
	status, glyph, _ := d.providerSettingsStatus(entry)
	action := providerMaintenanceAction(entry)
	method := preferredProviderMaintenanceMethod(entry, action)
	installed := entry.Snapshot != nil && entry.Snapshot.Installed && entry.Snapshot.Status != "checking"
	signedIn := installed && (accounts.ActiveAccountID != nil || entry.Snapshot.Auth.Status == "authenticated")
	needsSignIn := installed && !signedIn && (entry.Snapshot.Auth.Status == "unauthenticated" || entry.Snapshot.Status == "unauthenticated")
	if signedIn && glyph != "CancelCircleIcon" {
		status, glyph = tr.OnboardingSignedIn(), "CheckmarkCircle02Icon"
	} else if needsSignIn {
		status = tr.OnboardingSignInNeeded()
	}

	n.Column(ctx).FillWidth().Children(func() {
		n.Row(ctx).FillWidth().MinHeight(54).Gap(12).AlignItems(n.Center).Children(func() {
			assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(20, 20).Shrink(0).AccessHidden(true)
			n.Text(ctx, entry.Config.DisplayName).Grow(1).MinWidth(0).SingleLine().FontWeight(500)
			n.Row(ctx).Shrink(0).Gap(6).AlignItems(n.Center).Children(func() {
				if glyph == "CheckmarkCircle02Icon" {
					n.Icon(ctx, icons.Get(glyph, false)).Size(16, 16).TextColor(t.Tokens.Color("success")).AccessHidden(true)
				}
				n.Text(ctx, status).SingleLine().TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
			})
			switch {
			case action == "install" && method != nil:
				d.onboardingInstall(ctx.Key("install"), entry, *method)
			case needsSignIn && !row.login:
				d.onboardingSignIn(ctx.Key("sign-in"), entry, row)
			}
		})
		if row.err != nil {
			d.providerAccountError(ctx.Key("error"), row.err)
		}
		if row.login {
			n.Box(ctx.Key("login")).FillWidth().Padding(0, 0, 14, 0).Children(func() {
				d.providerAccountLoginControls(ctx, kind, id, c.ExecutionHost{Kind: "local"}, &row.providerSignIn, row.fail)
			})
		}
	})
}

// onboardingInstall installs an Agent, or copies the command where Hearth cannot
// run it.
func (d *desktop) onboardingInstall(ctx *n.Context, entry c.ProviderSettingsEntry, method c.ProviderMaintenanceMethod) {
	t, tr, s := d.theme, d.tr, &d.sidebarProviders
	if !method.Direct {
		if method.CommandPreview != nil {
			d.onboardingCopy(ctx, entry.Config.InstanceID, *method.CommandPreview)
		}
		return
	}
	label, busy := tr.SettingsProvidersInstall(), s.busy[entry.Config.InstanceID]
	if busy {
		label = tr.SettingsProvidersInstalling()
	}
	if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: s.updating, InlineStart: busy, Children: func() {
		if busy {
			t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
		}
		n.Text(ctx, label)
	}}).Shrink(0).Clicked() {
		d.maintainProvider(entry, "install", method.ID)
	}
}

// onboardingSignIn signs in within Hearth where it can, or copies the command
// to run in a terminal.
func (d *desktop) onboardingSignIn(ctx *n.Context, entry c.ProviderSettingsEntry, row *providerAccountRow) {
	id, kind := entry.Config.InstanceID, entry.Config.Kind
	if kind != "claude" && kind != "codex" {
		if command := entry.Snapshot.Auth.LoginCommand; command != "" {
			d.onboardingCopy(ctx, id, command)
		}
		return
	}
	if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.SettingsProviderAccountsSignIn(), Variant: u.ButtonOutline, Size: "sm", Disabled: row.busy}).Shrink(0).Clicked() {
		d.signInFirstProviderAccount(row, id)
	}
}

// onboardingCopy copies a command that has to run in a terminal.
func (d *desktop) onboardingCopy(ctx *n.Context, id, command string) {
	t, tr := d.theme, d.tr
	label, icon := tr.SettingsProvidersTerminalCommandCopy(), "Copy01Icon"
	if d.onboarding.copied == id {
		label, icon = tr.SettingsProvidersTerminalCommandCopied(), "Tick02Icon"
	}
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
		n.Text(ctx, label)
	}}).Shrink(0)
	if t.Tooltip(ctx, button, command).Clicked() {
		if err := mygo.Clipboard.Write(transfer.TextData(command)); err != nil {
			d.toastError(tr.ErrorTitlesCopy(), err, "userErrors.settings")
			return
		}
		d.onboarding.copied = id
	}
}

// signInFirstProviderAccount signs in to an instance that has no working sign-in
// of its own, and uses the account from then on.
func (d *desktop) signInFirstProviderAccount(row *providerAccountRow, instance string) {
	row.providerSignIn = startedProviderSignIn()
	row.busy, row.err = true, nil
	known, _ := d.providerAccountState(instance)
	// Quitting does not wait for a sign-in; see startProviderAccountLogin.
	go func() {
		ctx := context.Background()
		state, err := d.signInProviderAccount(row, c.ProviderAccountMutationInput{ProviderInstanceID: instance}, c.ProviderAccountAddInput{ProviderInstanceID: instance}, "")
		if err == nil && state != nil {
			for _, account := range state.Accounts {
				if slices.ContainsFunc(known.Accounts, func(old c.ProviderManagedAccountSummary) bool { return old.AccountID == account.AccountID }) {
					continue
				}
				var selected *c.ProviderAccountState
				if selected, err = d.client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: instance, AccountID: &account.AccountID}); err == nil {
					state = selected
				}
				break
			}
		}
		mygo.RunOnMain(func() {
			row.busy, row.err = false, err
			d.applyProviderAccount(state)
			d.refreshProviderSettings(instance)
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) onboardingProjectPage(ctx *n.Context) {
	t, tr := d.theme, d.tr
	d.onboardingTitle(ctx, tr.OnboardingProjectTitle(), tr.OnboardingProjectDescription())
	if d.failure.Text != "" && !d.palette && !d.confirmation {
		n.Box(ctx).FillWidth().Margin(12, 0, 0, 0).Children(func() { d.failureNotice(ctx, tr.ErrorTitlesAddFolder(), d.failure) })
	}
	n.Box(ctx).Height(10).Shrink(0)
	for i, source := range []struct{ id, title, description, icon string }{
		{"open", tr.ProjectAddFolderTitle(), tr.ProjectAddRemoteOpenDescription(), "Folder01Icon"},
		{"clone", tr.ProjectAddGitTitle(), tr.ProjectAddGitDescription(), "FolderGitTwoIcon"},
		{"create", tr.ProjectAddSourceCreateTitle(), tr.ProjectAddSourceCreateDescription(), "Add01Icon"},
	} {
		if i > 0 {
			d.providerSettingsDivider(ctx.Key(source.id + "-edge"))
		}
		row := t.ButtonBase(ctx.Key(source.id), d.projectAddBlocked()).Row().AlignSelf(n.Stretch).MinHeight(70).Margin(2, -10).Padding(0, 10).Gap(14).AlignItems(n.Center).
			Radius(u.RadiusLG).Label(source.title).Description(source.description).TextAlign(n.Start)
		if row.Hovered() {
			row.Background(t.Tokens.Color("state-hover"))
		}
		row.Children(func() {
			n.Icon(ctx, icons.Get(source.icon, false)).Size(20, 20).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
			n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
				n.Text(ctx, source.title).FontWeight(500)
				n.Text(ctx, source.description).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
			n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		})
		if !row.Clicked() {
			continue
		}
		if source.id == "open" {
			d.choose()
		} else {
			d.openProject()
			d.projectAdd.step = source.id
		}
	}
}
