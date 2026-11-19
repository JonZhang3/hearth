package main

import (
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// Permission queries never grant access. Only the notice's explicit request action does.
func (d *desktop) refreshNotificationPermission(request bool) {
	if d.settings.notificationChecking {
		return
	}
	d.settings.notificationInitialized = true
	d.settings.notificationChecking = true
	platform.ReadNotificationPermission(request, func(status platform.NotificationPermission) {
		go mygo.RunOnMain(func() {
			d.settings.notificationPermission = status
			d.settings.notificationChecking = false
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

func (d *desktop) notificationRows() []settingRow {
	tr := d.tr
	prefs := d.preferences.Current.Notifications
	disabled := prefs.Timing == "never"
	choice := func(ctx *n.Context, value, label string, width float32, disabled bool, options []u.SelectOption, change func(string)) {
		n.Box(ctx).Width(width).MaxWidthPercent(100).Children(func() {
			before := value
			d.theme.SelectChoiceWithOptions(ctx, &value, options, u.SelectChoiceOptions{Label: label, Disabled: disabled, PanelWidth: width, MatchTriggerWidth: true})
			if before != value {
				change(value)
				ctx.Invalidate()
			}
		})
	}
	soundKeywords := []string{"notification", "sound", "audio", "volume", tr.SettingsNotificationsSoundVolume()}
	for _, sound := range app.NotificationSounds {
		soundKeywords = append(soundKeywords, sound.Title)
	}
	rows := []settingRow{
		{id: "notifications-system-permission", section: "notifications", label: tr.NotificationsSystemPermission(), description: tr.NotificationsSystemPermissionDescription(), keywords: []string{"notification", "system", "permission"}, searchOnly: true},
		{id: "notifications-timing", keywords: []string{"notification", "focus", tr.SettingsNotificationsWhenUnfocused()}, section: "notifications", label: tr.SettingsNotificationsTiming(), description: tr.SettingsNotificationsTimingDescription(), control: func(ctx *n.Context) {
			choice(ctx, prefs.Timing, tr.SettingsNotificationsTiming(), 192, false, []u.SelectOption{{Value: "never", Label: tr.SettingsNotificationsNever()}, {Value: "when-unfocused", Label: tr.SettingsNotificationsWhenUnfocused()}, {Value: "always", Label: tr.SettingsNotificationsAlways()}}, func(value string) { d.preferences.Update(func(p *app.Preferences) { p.Notifications.Timing = value }) })
		}},
		{id: "notifications-sound", keywords: soundKeywords, section: "notifications", label: tr.SettingsNotificationsSound(), description: tr.SettingsNotificationsSoundDescription(), control: func(ctx *n.Context) {
			options := []u.SelectOption{{Value: "system", Label: tr.SettingsNotificationsSystemSound()}}
			for _, sound := range app.NotificationSounds {
				options = append(options, u.SelectOption{Value: sound.ID, Label: sound.Title})
			}
			choice(ctx, prefs.Sound, tr.SettingsNotificationsSound(), 288, disabled, options, func(value string) {
				d.preferences.Update(func(p *app.Preferences) { p.Notifications.Sound = value })
				for _, sound := range app.NotificationSounds {
					if sound.ID == value {
						data, err := assets.NotificationSounds.ReadFile("notification-sounds/" + sound.File)
						if err == nil {
							err = d.playNotificationAudio(data, d.settings.notificationVolume)
						}
						if err != nil {
							d.toasts.Show(u.ToastError, tr.SettingsNotificationsSoundPlaybackFailed(), u.ToastOptions{})
						}
						break
					}
				}
			})
		}},
	}
	if prefs.Sound != "system" {
		rows = append(rows, settingRow{id: "notifications-sound-volume", searchSkip: true, section: "notifications", label: tr.SettingsNotificationsSoundVolume(), description: tr.SettingsNotificationsSoundVolumeDescription(), control: func(ctx *n.Context) {
			if d.settings.notificationVolumeSaved != prefs.SoundVolume {
				d.settings.notificationVolume = prefs.SoundVolume
				d.settings.notificationVolumeSaved = prefs.SoundVolume
			}
			n.Row(ctx).Width(384).MaxWidthPercent(100).Gap(12).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Grow(1).MinWidth(0).Children(func() {
					values := []float64{float64(d.settings.notificationVolume)}
					d.theme.Slider(ctx, &values, u.SliderOptions{Label: tr.SettingsNotificationsSoundVolume(), Disabled: disabled, Controlled: true, OnValueChange: func(values []float64) {
						if len(values) > 0 {
							d.settings.notificationVolume = int(values[0])
						}
					}, OnValueCommit: func(values []float64) {
						if len(values) > 0 {
							d.preferences.Update(func(p *app.Preferences) { p.Notifications.SoundVolume = int(values[0]) })
						}
					}})
				})
				n.Text(ctx, strconv.Itoa(d.settings.notificationVolume)+"%").Width(40).TextAlign(n.End).Font(d.theme.UIMonospaceFont).FontFeatures("tnum").TextColor(d.theme.Tokens.Color("muted-foreground"))
			})
		}})
	}
	for _, question := range []bool{false, true} {
		keywords := []string{"agent", "permission"}
		id, label, description := "notifications-permission", tr.SettingsNotificationsPermission(), tr.SettingsNotificationsPermissionDescription()
		if question {
			keywords = []string{"agent", "question", "input"}
			id, label, description = "notifications-question", tr.SettingsNotificationsQuestion(), tr.SettingsNotificationsQuestionDescription()
		}
		rows = append(rows, settingRow{id: id, keywords: keywords, section: "notifications", label: label, description: description, control: func(ctx *n.Context) {
			value := prefs.PermissionEnabled
			if question {
				value = prefs.QuestionEnabled
			}
			before := value
			d.theme.Switch(ctx, &value, u.SwitchOptions{Label: label, Disabled: disabled})
			if before != value {
				d.preferences.Update(func(p *app.Preferences) {
					if question {
						p.Notifications.QuestionEnabled = value
					} else {
						p.Notifications.PermissionEnabled = value
					}
				})
			}
		}})
	}
	return rows
}

func (d *desktop) notificationPermissionNotice(ctx *n.Context) {
	if !d.settings.notificationInitialized {
		d.settings.notificationVolume = d.preferences.Current.Notifications.SoundVolume
		d.settings.notificationVolumeSaved = d.settings.notificationVolume
		d.refreshNotificationPermission(false)
	}
	state := d.settings.notificationPermission.Presentation(d.preferences.Current.Notifications.Timing)
	tr, t := d.tr, d.theme
	title, description, label := tr.NotificationsPermissionAlertUnknownTitle(), tr.NotificationsPermissionAlertUnknownDescription(), tr.NotificationsCheckAgain()
	action := func() { d.refreshNotificationPermission(false) }
	variant, icon := u.AlertDefault, "InformationCircleIcon"
	switch state {
	case "request":
		title, description, label = tr.NotificationsPermissionAlertRequestTitle(), tr.NotificationsPermissionAlertRequestDescription(), tr.NotificationsRequestPermission()
		action = func() { d.refreshNotificationPermission(true) }
	case "blocked":
		title, description, label = tr.NotificationsPermissionAlertBlockedTitle(), tr.NotificationsPermissionAlertBlockedDescription(), tr.NotificationsOpenSystemSettings()
		variant, icon = u.AlertWarning, "AlertCircleIcon"
		action = func() {
			if err := platform.OpenNotificationSettings(); err != nil {
				d.toasts.Show(u.ToastError, tr.NotificationsPermissionAlertUnknownDescription(), u.ToastOptions{})
			}
		}
	case "unknown":
	default:
		return
	}
	// The source notice reserves space for its action at the page breakpoint;
	// below it the action joins the normal flow so copy can wrap without overlap.
	width, _ := ctx.Size()
	fill, edge, foreground := t.Tokens.Color("card"), t.Tokens.Color("edge"), t.Tokens.Color("card-foreground")
	if variant == u.AlertWarning {
		fill = t.Tokens.Color("warning").Alpha(.1)
		edge = t.Tokens.Color("warning").Alpha(.4)
		foreground = t.Tokens.Color("warning-foreground")
	}
	root := n.Column(ctx).FillWidth().Padding(14, 16).Gap(8).Radius(16).Border(1, edge).Background(fill).TextColor(foreground).Role(n.RoleAlert)
	if width >= 640 {
		root.MinHeight(80)
	}
	root.Children(func() {
		n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).Translate(0, 2)
			body := n.Column(ctx).Grow(1).MinWidth(0).Gap(2)
			if width >= 640 {
				body.PaddingEnd(192)
			}
			body.Children(func() { t.AlertTitle(ctx, title); t.AlertDescription(ctx, variant, description) })
		})
		actionBox := n.Row(ctx).AlignItems(n.Center)
		if width >= 640 {
			actionBox.Absolute().Right(16).TopPercent(50).Translate(0, -14)
		}
		actionBox.Children(func() {
			buttonVariant := u.ButtonOutline
			if state == "blocked" {
				buttonVariant = u.ButtonDefault
			}
			options := u.ButtonOptions{Label: label, Variant: buttonVariant, Size: "sm", Disabled: d.settings.notificationChecking}
			if state == "blocked" {
				options.Children = func() { n.Icon(ctx, icons.Get("Settings02Icon", false)).Size(16, 16); n.Text(ctx, label) }
			}
			if d.settingButton(ctx, options).Clicked() {
				action()
			}
		})
	})
}

// playNotificationAudio keeps the platform failure at the UI's reporting
// boundary. Visible validation can fail one preview without altering an asset
// or the user's OS audio configuration.
func (d *desktop) playNotificationAudio(data []byte, volume int) error {
	if d.notificationAudio != nil {
		return d.notificationAudio(data, volume)
	}
	return platform.PlayNotificationSound(data, volume)
}
