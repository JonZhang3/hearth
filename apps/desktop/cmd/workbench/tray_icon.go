package main

import (
	"log"
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// trayIconState is the icon that the program with the window shows, if the user
// wants one. Without the window, runBackground always shows its own.
type trayIconState struct {
	icon *mygo.Tray
	// chats are those the menu lists.
	chats []c.ChatSummary
}

// newTrayIcon adds Hearth's icon to the menu bar or the system tray. In the
// background it has the colors of the logo on Windows, where nothing else tells
// that Hearth runs.
func newTrayIcon(menu *mygo.Menu, background bool) (*mygo.Tray, error) {
	options := mygo.TrayOptions{ID: "background", Icon: assets.TrayIcon, IconIsTemplate: true, ToolTip: mygo.App.Name(), Menu: menu}
	if background && runtime.GOOS == "windows" {
		options.Icon, options.IconIsTemplate = assets.TrayIconColor, false
	}
	return mygo.NewTray(options)
}

// syncTrayIcon shows, updates or removes the icon as the setting says.
func (d *desktop) syncTrayIcon() error {
	state := &d.trayIcon
	if !d.preferences.Current.AlwaysShowIcon || d.updates.finalizing {
		d.removeTrayIcon()
		return nil
	}
	menu := backgroundMenu(d.tr, state.chats, d.openTrayChat, d.showFromTray, d.stopFromTray)
	if state.icon != nil {
		state.icon.SetMenu(menu)
		return nil
	}
	icon, err := newTrayIcon(menu, false)
	if err != nil {
		log.Printf("Show the tray icon: %v", err)
		return err
	}
	state.icon = icon
	return nil
}

func (d *desktop) removeTrayIcon() {
	if d.trayIcon.icon != nil {
		d.trayIcon.icon.Destroy()
		d.trayIcon.icon = nil
	}
}

// showFromTray brings back the window, which may be hidden or behind others.
func (d *desktop) showFromTray() {
	if d.quitRequest == nil && d.window != nil {
		d.window.Show()
		d.window.Focus()
	}
}

// openTrayChat shows the window with the Chat that was clicked in the menu.
func (d *desktop) openTrayChat(chat c.ChatSummary) {
	d.showFromTray()
	if chat.Kind == "terminal" {
		if chat.TabID != nil {
			d.openNotificationTerminal(chat.WorktreeID, *chat.TabID)
		}
		return
	}
	d.openNotificationChat(chatNotificationTarget{worktreeID: chat.WorktreeID, threadID: chat.ThreadID})
}

// stopFromTray quits and ends the Runtime, whatever the settings say. Unsaved
// files still hold up the quit. A Runtime that runs as a service goes on.
func (d *desktop) stopFromTray() {
	if d.quitRequest != nil && !d.quitChoice.open {
		return // It is quitting already.
	}
	d.beginQuit()
	if !d.client.Independent() {
		d.quitChoice.open = false
		d.quitRequest.decided, d.quitRequest.background = true, false
	}
	mygo.App.Quit()
}

// trayIconRow is the setting that keeps the icon while the window's program runs.
func (d *desktop) trayIconRow() settingRow {
	tr := d.tr
	title := tr.SettingsBackgroundIconTitleTray()
	if runtime.GOOS == "darwin" {
		title = tr.SettingsBackgroundIconTitle()
	}
	return settingRow{id: "general-tray-icon", section: "general", group: tr.SettingsBackgroundGroup(), label: title, description: tr.SettingsBackgroundIconDescription(), keywords: []string{"background", "tray", "menu bar", "icon"}, control: func(ctx *n.Context) {
		value := d.preferences.Current.AlwaysShowIcon
		before := value
		d.theme.Switch(ctx, &value, u.SwitchOptions{Label: title})
		if value == before {
			return
		}
		set := func(show bool) {
			d.preferences.Update(func(p *app.Preferences) { p.AlwaysShowIcon = show })
		}
		set(value)
		if err := d.syncTrayIcon(); err != nil {
			set(before)
			d.toastError(tr.ErrorTitlesTrayIcon(), err, "userErrors.settings")
		}
	}}
}
