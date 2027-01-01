package main

import (
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type desktopPower struct {
	service         *app.PowerService
	status          c.PowerStatus
	busy            bool
	error           string
	refresh         func()
	stop            func()
	hostStop        func()
	observeActivity func(n.InputEvent)
}

// powerPlatform is this system's name in the power settings.
func powerPlatform() string {
	switch runtime.GOOS {
	case "darwin", "linux":
		return runtime.GOOS
	case "windows":
		return "win32"
	}
	return "other"
}

func (d *desktop) mountPower() {
	var service *app.PowerService
	changed := func() {
		status := service.Status()
		go mygo.RunOnMain(func() {
			if status.Revision >= d.power.status.Revision {
				d.power.status = status
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}
	lid := platform.NewLidInhibitor(func() { service.LidChanged() })
	// The service saves from its own goroutine. Preferences belong to the UI
	// thread; the file is written here, off it. A rejected change is undone so
	// a later write cannot save it.
	persist := func(p c.PowerPreferences) error {
		var previous c.PowerPreferences
		mygo.RunOnMain(func() {
			previous = d.preferences.Current.Power
			d.preferences.Update(func(prefs *app.Preferences) { prefs.Power = p })
		})
		err := d.preferences.Flush()
		if err != nil {
			mygo.RunOnMain(func() {
				if d.preferences.Current.Power == p {
					d.preferences.Update(func(prefs *app.Preferences) { prefs.Power = previous })
				}
			})
		}
		return err
	}
	service = app.NewPowerService(d.preferences.Current.Power, powerPlatform(), platform.NewSleepAssertion(), lid, persist, changed)
	d.power.service = service
	d.power.status = service.Status()
	refresh, stop := d.client.ObserveLiveChats(func(chats []c.ChatSummary, failed bool) {
		service.SetWorkingCount(runtimeclient.WorkingChats(chats), failed)
		go mygo.RunOnMain(func() {
			d.trayIcon.chats = chats
			if d.trayIcon.icon != nil {
				_ = d.syncTrayIcon()
			}
		})
	})
	d.power.refresh = refresh
	offResume := mygo.Power.OnResume(func() { refresh(); go service.Reconcile() })
	d.power.stop = func() {
		if d.power.hostStop != nil {
			d.power.hostStop()
		}
		offResume()
		stop()
		service.Close()
	}
}
func (d *desktop) updatePower(patch c.PowerPreferencesPatch) {
	if d.power.busy || d.power.service == nil {
		return
	}
	d.power.busy = true
	go func() {
		status, err := d.power.service.Update(patch)
		mygo.RunOnMain(func() {
			d.power.busy = false
			d.power.error = ""
			if err != nil {
				d.power.error = "save"
			}
			if status.Revision >= d.power.status.Revision {
				d.power.status = status
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) powerRows() []settingRow {
	tr := d.tr
	rows := []settingRow{{id: "general-prevent-sleep", section: "general", label: tr.SettingsPowerTitle(), description: tr.SettingsPowerDescription(), keywords: []string{"power", "sleep", "agent", "awake"}, error: d.powerError(d.power.status.Sleep.Error), control: func(ctx *n.Context) {
		value := d.power.status.Preferences.PreventSleep
		before := value
		d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsPowerTitle(), Disabled: d.power.busy || d.power.service == nil})
		if value != before {
			d.updatePower(c.PowerPreferencesPatch{PreventSleep: &value})
		}
	}}}
	if d.power.status.Platform == "linux" {
		rows = append(rows, settingRow{id: "general-lid-awake", section: "general", label: tr.SettingsPowerLidTitle(), description: tr.SettingsPowerPlatformLinux(), keywords: []string{"power", "lid", "linux"}, error: d.powerError(d.power.status.Lid.Error), control: func(ctx *n.Context) {
			value := d.power.status.Preferences.KeepAwakeOnLidClose
			before := value
			d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsPowerLidTitle(), Disabled: d.power.busy || !d.power.status.Preferences.PreventSleep})
			if value != before {
				d.updatePower(c.PowerPreferencesPatch{KeepAwakeOnLidClose: &value})
			}
		}})
	}
	if d.power.error != "" {
		rows = append(rows, settingRow{id: "general-power-error", section: "general", searchSkip: true, standalone: func(ctx *n.Context) {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Justify(n.SpaceBetween).Role(n.RoleAlert).TextColor(d.theme.Tokens.Color("destructive")).Children(func() { n.Text(ctx, d.powerError(&d.power.error)) })
		}})
	}
	for i := range rows {
		rows[i].group = tr.SettingsPowerGroup()
	}
	return rows
}
func (d *desktop) powerError(reason *string) string {
	if reason == nil {
		return ""
	}
	tr := d.tr
	switch *reason {
	case "load":
		return tr.SettingsPowerErrorsLoad()
	case "save":
		return tr.SettingsPowerErrorsSave()
	case "permission":
		return tr.SettingsPowerErrorsPermission()
	case "release":
		return tr.SettingsPowerErrorsRelease()
	case "unavailable":
		return tr.SettingsPowerErrorsUnavailable()
	case "sync":
		return tr.SettingsPowerErrorsSync()
	default:
		return tr.SettingsPowerErrorsService()
	}
}
