package main

import (
	"log"
	"runtime"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// applicationMenu keeps the native menu items whose label, key or enabled
// state follows the language, the keymap and the workbench.
type applicationMenu struct {
	commands map[shortcuts.CommandID]*mygo.MenuItem
	update   *mygo.MenuItem
	labels   []menuLabel
	// roles are the items with a built-in action and key, such as Quit.
	roles []roleMenuItem
	// recording is set while Settings records a shortcut: the items give up
	// their keys, so the recorder receives every combination.
	recording bool
	// popup is set while the menu button's popup is open on Linux, where a
	// popup does not draw accelerators: the items show their keys as text.
	popup bool
}

type roleMenuItem struct {
	item        *mygo.MenuItem
	accelerator string
}

type menuLabel struct {
	item *mygo.MenuItem
	text func() string
}

// menuKeyCommands may take their key through a native accelerator. AppKit
// gives an accelerator its key before the focused control sees it, so a
// command whose key a control also uses, such as Command-[ in the code
// editor, stays with the window and its item only shows the key.
var menuKeyCommands = func() []shortcuts.CommandID {
	ids := []shortcuts.CommandID{shortcuts.NewChat, shortcuts.NewTerminal, shortcuts.NewBrowser, shortcuts.TabClose, shortcuts.FileSaveAll}
	if runtime.GOOS == "darwin" {
		ids = append(ids, shortcuts.SettingsToggle, shortcuts.ProjectOpen, shortcuts.QuickOpen)
	}
	return ids
}()

// menuOwnsKey reports a command whose current key the native menu delivers;
// the window must not dispatch it again. On macOS the menu leaves keys that type text,
// as Option does with a letter, and keys that edit it to the focused control.
// AppKit does not match Shift with punctuation, whose character depends on the
// keyboard layout.
func (d *desktop) menuOwnsKey(id shortcuts.CommandID) bool {
	if !slices.Contains(menuKeyCommands, id) {
		return false
	}
	if runtime.GOOS != "darwin" {
		return true
	}
	b := d.shortcutBinding(id)
	functionKey := b.Key >= n.KeyF1 && b.Key <= n.KeyF12
	if b.Mods&(shortcuts.ModCtrl|shortcuts.ModMeta) == 0 && !functionKey {
		return false
	}
	for _, chord := range shortcuts.Keys(b) {
		if slices.ContainsFunc(editor.DefaultBindings(), func(edit editor.Binding) bool { return edit.Mods == chord.Mods && edit.Key == chord.Key }) {
			return false
		}
	}
	character := shortcuts.Character(b.Key)
	letter := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
	return b.Mods&shortcuts.ModShift == 0 || character == 0 || letter
}

// installApplicationMenu fills the macOS menu bar. Linux and Windows have no
// application menu, so File and Help hold what it would.
func (d *desktop) installApplicationMenu() {
	m := &d.menu
	m.commands = map[shortcuts.CommandID]*mygo.MenuItem{}
	items := []*mygo.MenuItem{d.fileMenu(), {Role: mygo.RoleEditMenu}, d.viewMenu(), d.helpMenu()}
	if runtime.GOOS == "darwin" {
		items = slices.Insert(items, 3, &mygo.MenuItem{Role: mygo.RoleWindowMenu})
		items = slices.Insert(items, 0, d.hearthMenu())
	}
	d.updateMenuShortcuts()
	d.syncApplicationMenu()
	menu := mygo.NewMenu(items)
	// NewMenu has filled in the submenus and keys of the roles.
	m.roles = roleMenuItems(items)
	mygo.App.SetMenu(menu)
}

// roleMenuItems lists the items with a built-in key, submenus included.
func roleMenuItems(items []*mygo.MenuItem) []roleMenuItem {
	var roles []roleMenuItem
	for _, item := range items {
		if item.Role != "" && item.Accelerator != "" {
			roles = append(roles, roleMenuItem{item, item.Accelerator})
		}
		roles = append(roles, roleMenuItems(item.Submenu)...)
	}
	return roles
}

func (d *desktop) fileMenu() *mygo.MenuItem {
	items := []*mygo.MenuItem{
		d.menuCommand(shortcuts.NewChat),
		d.menuCommand(shortcuts.NewTerminal),
		d.menuCommand(shortcuts.NewBrowser),
		mygo.Separator(),
		d.menuCommand(shortcuts.ProjectOpen),
		d.menuCommand(shortcuts.QuickOpen),
		mygo.Separator(),
		d.menuCommand(shortcuts.FileSaveAll),
		mygo.Separator(),
	}
	if runtime.GOOS != "darwin" {
		items = append(items, d.settingsMenuItem(), mygo.Separator())
	}
	items = append(items,
		d.menuCommand(shortcuts.TabClose),
		// Close Window has no accelerator so the keymap's tab.close owns the
		// platform close-tab key.
		d.menuItem(func() string { return d.tr.WindowHeaderCommandsClose() }, func(window *mygo.Window) {
			if window != nil {
				window.Close()
			}
		}),
	)
	if runtime.GOOS != "darwin" {
		// The Quit role would take Control-Q from the shell on Linux.
		items = append(items, mygo.Separator(),
			d.menuItem(func() string { return d.tr.WindowHeaderCommandsQuit() }, func(*mygo.Window) { mygo.App.Quit() }))
	}
	return &mygo.MenuItem{Role: mygo.RoleFileMenu, Submenu: items}
}

func (d *desktop) settingsMenuItem() *mygo.MenuItem {
	item := d.menuCommand(shortcuts.SettingsToggle)
	d.labelMenuItem(item, func() string { return d.tr.AppMenuSettings() })
	return item
}

func (d *desktop) updateMenuItem() *mygo.MenuItem {
	d.menu.update = d.menuItem(d.updateMenuLabel, func(*mygo.Window) { d.updateFromMenu() })
	return d.menu.update
}

func (d *desktop) hearthMenu() *mygo.MenuItem {
	return &mygo.MenuItem{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
		{Role: mygo.RoleAbout},
		mygo.Separator(),
		d.settingsMenuItem(),
		d.updateMenuItem(),
		mygo.Separator(),
		{Role: mygo.RoleServices},
		mygo.Separator(),
		{Role: mygo.RoleHide},
		{Role: mygo.RoleHideOthers},
		{Role: mygo.RoleUnhide},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	}}
}

// applicationMenuButton opens the menu in the main window on Linux and
// Windows, where a window with a hidden title bar shows no menu bar.
func (d *desktop) applicationMenuButton(ctx *n.Context) {
	t, label := d.theme, d.tr.WindowHeaderApplicationMenu()
	// The editing items act on the control that has the focus.
	button := t.Button(ctx.Key("application-menu"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
		n.Icon(ctx, icons.Get("Menu01Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
	}}).KeepFocus()
	if button.Clicked() {
		at := button.Bounds()
		// The popup runs its own event loop, so it opens after this frame.
		go mygo.RunOnMain(func() {
			if menu := mygo.App.Menu(); menu != nil && d.window != nil && d.quitRequest == nil {
				d.menu.popup = runtime.GOOS == "linux"
				d.updateMenuShortcuts()
				menu.PopupAt(d.window, int(at.X), int(at.Y+at.H)+4)
				d.menu.popup = false
				d.updateMenuShortcuts()
			}
		})
	}
	t.Tooltip(ctx, button, label)
}

// viewMenu leaves out Reload and page zoom: they act only on web content, and
// would take Command-R, Command-+ and Command-- from the panels that use them.
func (d *desktop) viewMenu() *mygo.MenuItem {
	items := []*mygo.MenuItem{
		d.menuCommand(shortcuts.ToggleSidebar),
		d.menuCommand(shortcuts.ToggleRightSidebar),
		mygo.Separator(),
		d.menuCommand(shortcuts.ViewFiles),
		d.menuCommand(shortcuts.ViewSourceControl),
	}
	if runtime.GOOS == "darwin" {
		items = append(items, d.menuCommand(shortcuts.ViewSimulator))
	}
	items = append(items,
		mygo.Separator(),
		d.menuCommand(shortcuts.ChatPrevious),
		d.menuCommand(shortcuts.ChatNext),
		d.menuCommand(shortcuts.TabPrevious),
		d.menuCommand(shortcuts.TabNext),
		mygo.Separator(),
	)
	if developmentBuild == "1" {
		// It opens MyGo's inspector of Hearth's own interface.
		items = append(items, &mygo.MenuItem{Role: mygo.RoleToggleDevTools}, mygo.Separator())
	}
	return &mygo.MenuItem{Role: mygo.RoleViewMenu, Submenu: append(items, &mygo.MenuItem{Role: mygo.RoleToggleFullScreen})}
}

func (d *desktop) helpMenu() *mygo.MenuItem {
	keys := d.menuCommand(shortcuts.SettingsShortcuts)
	d.labelMenuItem(keys, func() string { return d.tr.AppMenuKeyboardShortcuts() })
	items := []*mygo.MenuItem{
		keys,
		mygo.Separator(),
		d.menuItem(func() string { return d.tr.AppUpdatesReleaseNotes() }, func(*mygo.Window) { openMenuLink(platform.ApplicationReleasesURL()) }),
		d.menuItem(func() string { return d.tr.AppMenuReportIssue() }, func(*mygo.Window) { openMenuLink(platform.ApplicationIssuesURL()) }),
	}
	if runtime.GOOS == "darwin" {
		return &mygo.MenuItem{Role: mygo.RoleHelp, Submenu: items}
	}
	items = append(items, mygo.Separator(), d.updateMenuItem(),
		d.menuItem(func() string { return d.tr.AppMenuAbout() }, func(*mygo.Window) {
			mygo.App.ShowAboutPanel(mygo.AboutPanelOptions{ApplicationName: mygo.App.Name(), ApplicationVersion: mygo.App.Version()})
		}))
	// MyGo hides the Help role outside macOS.
	help := &mygo.MenuItem{Submenu: items}
	d.labelMenuItem(help, func() string { return d.tr.AppMenuHelp() })
	return help
}

func openMenuLink(address string) {
	if err := mygo.Shell.OpenExternal(address); err != nil {
		log.Printf("Could not open %s: %v", address, err)
	}
}

func (d *desktop) menuItem(text func() string, run func(*mygo.Window)) *mygo.MenuItem {
	item := &mygo.MenuItem{Click: func(_ *mygo.MenuItem, window *mygo.Window) {
		if d.quitRequest == nil {
			run(window)
		}
	}}
	d.labelMenuItem(item, text)
	return item
}

// menuCommand is the item of a keymap command, labeled as Settings lists it.
func (d *desktop) menuCommand(id shortcuts.CommandID) *mygo.MenuItem {
	item := d.menuItem(func() string { return d.tr.ShortcutCommand(string(id)) }, func(window *mygo.Window) { d.runMenuCommand(id, window) })
	item.ID = string(id)
	d.menu.commands[id] = item
	return item
}

func (d *desktop) labelMenuItem(item *mygo.MenuItem, text func() string) {
	item.Label = text()
	labels := &d.menu.labels
	*labels = slices.DeleteFunc(*labels, func(label menuLabel) bool { return label.item == item })
	*labels = append(*labels, menuLabel{item, text})
}

func (d *desktop) relabelApplicationMenu() {
	for _, label := range d.menu.labels {
		label.item.SetLabel(label.text())
	}
}

// runMenuCommand runs a chosen command in the main window, showing it when
// Close Tab hid it. A key pressed in a detached Terminal window or a system
// panel does not act on the main window behind it.
func (d *desktop) runMenuCommand(id shortcuts.CommandID, window *mygo.Window) {
	pressed, repeated := platform.MenuKey()
	if repeated {
		return
	}
	detached := window != nil && window != d.window
	shown := d.window != nil && d.window.IsVisible() && !d.window.IsMinimized()
	switch {
	case id == shortcuts.FileSaveAll:
		d.runFileCommand(id)
		return
	case id == shortcuts.TabClose && detached:
		// A detached Terminal window is a single tab: close it, as the
		// platform close key did before the keymap owned it.
		window.Close()
		return
	case id == shortcuts.TabClose:
		if window != nil {
			d.closeActiveTab()
		}
		return
	case detached && (pressed || runtime.GOOS != "darwin" && d.menuOwnsKey(id)):
		// Only macOS tells a key from a click, so elsewhere a command whose
		// key the menu holds counts as pressed.
		return
	case pressed && window == nil && shown:
		return
	}
	d.revealMainWindow()
	if d.theme.ModalPresent() {
		return
	}
	if id == shortcuts.SettingsToggle && d.settings.open && (!pressed || !shown) {
		// The item opens Settings. Only its key closes them again, and only
		// when they were in view.
		return
	}
	if !d.runFileCommand(id) {
		d.runInNextFrame(func(ctx *n.Context) { d.runWindowShortcut(ctx, id, -1) })
	}
}

// runFileCommand runs the commands that need no frame, and reports whether id
// is one.
func (d *desktop) runFileCommand(id shortcuts.CommandID) bool {
	switch id {
	case shortcuts.FileSaveAll:
		if d.quitRequest == nil {
			d.saveAllFiles()
		}
		return true
	case shortcuts.TabClose:
		if d.quitRequest == nil {
			d.closeActiveTab()
		}
		return true
	case shortcuts.NewChat, shortcuts.NewTerminal, shortcuts.NewBrowser:
	default:
		return false
	}
	if d.quitRequest != nil || d.settings.open || d.theme.ModalPresent() {
		return true
	}
	switch id {
	case shortcuts.NewChat:
		d.createChat()
	case shortcuts.NewTerminal:
		d.createTerminal()
	case shortcuts.NewBrowser:
		d.createBrowser()
	}
	return true
}

// dispatchDetachedShortcuts runs the commands of a detached Terminal window
// whose key the menu does not hold, as while Settings records a shortcut.
func (d *desktop) dispatchDetachedShortcuts(ctx *n.Context, view *desktopTerminal) {
	if d.quitRequest != nil {
		return
	}
	menuHolds := func(id shortcuts.CommandID) bool { return d.menuOwnsKey(id) && !d.menu.recording }
	if pressed, _ := d.windowShortcut(ctx, shortcuts.TabClose); pressed && !menuHolds(shortcuts.TabClose) && !ctx.ShortcutRepeated() {
		// The window cannot close while it builds its view.
		go mygo.RunOnMain(func() {
			if view.window != nil {
				view.window.Close()
			}
		})
	}
	if pressed, _ := d.windowShortcut(ctx, shortcuts.FileSaveAll); pressed && !menuHolds(shortcuts.FileSaveAll) && !ctx.ShortcutRepeated() {
		d.saveAllFiles()
	}
}

func (d *desktop) runInNextFrame(run func(*n.Context)) {
	d.keymap.pendingMenu = append(d.keymap.pendingMenu, run)
	if d.window != nil {
		d.window.Invalidate()
	}
}

func (d *desktop) revealMainWindow() {
	if d.window == nil {
		return
	}
	if d.window.IsMinimized() {
		d.window.Restore()
	}
	if !d.window.IsVisible() {
		d.window.Show()
	}
	if !d.window.IsFocused() {
		d.window.Focus()
	}
}

// updateMenuLabel names the update step the item takes, as Settings does.
func (d *desktop) updateMenuLabel() string {
	state := d.updates.snapshot
	if busy, _ := applicationUpdateBlocked(state); busy || state.Action() != "" {
		return d.applicationUpdateLabel(state)
	}
	return d.tr.AppMenuCheckForUpdates()
}

// updateFromMenu takes the next update step. Looking for an update opens its
// row in Settings, which shows the result.
func (d *desktop) updateFromMenu() {
	if _, disabled := applicationUpdateBlocked(d.updates.snapshot); disabled {
		return
	}
	if d.updates.snapshot.Action() != "" {
		d.runApplicationUpdate()
		return
	}
	d.revealMainWindow()
	d.runInNextFrame(func(ctx *n.Context) {
		if d.preferences == nil || d.palette || d.theme.ModalPresent() {
			return
		}
		d.showSettings(ctx)
		d.selectSettingsSection("general", "general-app-updates")
		d.runApplicationUpdate()
		ctx.Invalidate()
	})
}

// updateMenuShortcuts gives each item its current key: as an accelerator when
// the menu owns the key, and otherwise as text.
func (d *desktop) updateMenuShortcuts() {
	for id, item := range d.menu.commands {
		binding := d.shortcutBinding(id)
		accelerator, hint := "", shortcuts.Format(binding, shortcuts.Current())
		if d.menuOwnsKey(id) {
			if !d.menu.popup {
				hint = ""
			}
			if !d.menu.recording {
				accelerator = shortcuts.Accelerator(binding)
			}
		}
		if item.Accelerator != accelerator {
			item.SetAccelerator(accelerator)
		}
		if item.Badge != hint {
			item.SetBadge(hint)
		}
	}
}

// syncApplicationMenu follows the state the last frame presented, and only
// touches native items whose state changed.
func (d *desktop) syncApplicationMenu() {
	if d.menu.commands == nil {
		return
	}
	if recording := d.settings.shortcuts.open; recording != d.menu.recording {
		d.menu.recording = recording
		d.updateMenuShortcuts()
		if runtime.GOOS == "darwin" {
			// AppKit would run Quit or Hide before the recorder sees the key.
			for _, role := range d.menu.roles {
				if recording {
					role.item.SetAccelerator("")
				} else {
					role.item.SetAccelerator(role.accelerator)
				}
			}
		}
	}
	modal := d.theme.ModalPresent()
	workbench := !d.settings.open && !modal
	session := d.presentedChatView()
	view := workbench && session != nil
	for id, item := range d.menu.commands {
		enabled := true
		switch id {
		case shortcuts.SettingsToggle, shortcuts.SettingsShortcuts, shortcuts.QuickOpen:
			enabled = !modal
		case shortcuts.NewChat, shortcuts.NewTerminal, shortcuts.NewBrowser, shortcuts.ProjectOpen,
			shortcuts.ToggleSidebar, shortcuts.ChatPrevious, shortcuts.ChatNext:
			enabled = workbench
		case shortcuts.ToggleRightSidebar, shortcuts.ViewSimulator:
			enabled = view
		case shortcuts.TabPrevious, shortcuts.TabNext:
			enabled = view && session.ActiveTabID != nil
		case shortcuts.ViewFiles:
			enabled = view && d.worktreeBrowsable(session.WorktreeID)
		case shortcuts.ViewSourceControl:
			enabled = view && d.explorerGitEnabled(session.WorktreeID)
		}
		if item.Disabled == enabled {
			item.SetEnabled(enabled)
		}
	}
	if update := d.menu.update; update != nil {
		if label := d.updateMenuLabel(); update.Label != label {
			update.SetLabel(label)
		}
		if _, disabled := applicationUpdateBlocked(d.updates.snapshot); update.Disabled != disabled {
			update.SetEnabled(!disabled)
		}
	}
}
