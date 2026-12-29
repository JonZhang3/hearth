package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// shortcutState owns the effective keymap and the per-frame focus facts that
// decide which scoped commands may run.
type shortcutState struct {
	overrides shortcuts.Overrides
	// raw is the stored keymap the derived tables below were built from.
	raw    map[string][]shortcuts.StoredBinding
	synced bool
	// chords holds every command's toolkit keys, and window the app and
	// workbench commands dispatched each frame; both change with the keymap.
	chords map[shortcuts.CommandID][]shortcuts.Chord
	window []windowCommand
	// terminalFocusSeen is observed while building the previous frame; window
	// dispatch runs before the workbench builds the current one.
	terminalFocusSeen bool
	// editorFocusSeen does the same for a code editor whose text can change.
	editorFocusSeen bool
	// browserFocusSeen does the same for a browser Tab, its toolbar included.
	browserFocusSeen bool
	switcher         chatSwitcherState
	// guest is the command table last sent to the browser engine, and
	// pendingGuest the window commands it routed, run in the next frame.
	guest        []guestShortcut
	editor       []editor.Binding
	guestSpec    string
	pendingGuest []guestShortcut
	// pendingMenu holds the application menu's commands that need a frame.
	pendingMenu []func(*n.Context)
}

type windowCommand struct {
	id             shortcuts.CommandID
	avoidsTerminal bool
	// editsText marks a key that changes the text in a code editor, such as
	// Command-] for Indent. The focused editor keeps it.
	editsText bool
	// yieldsToBrowser marks a key a browser command also uses, as zooming the
	// interface and a page do. The focused browser keeps it.
	yieldsToBrowser bool
}

type guestShortcut struct {
	id    shortcuts.CommandID
	index int
}

type shortcutSettings struct {
	query    string
	editing  shortcuts.CommandID
	recorded *shortcuts.Binding
	// recordedMods are the modifiers of recorded that are still held.
	recordedMods n.Modifiers
	open         bool
	dialog       u.DialogState
}

// syncShortcutPreferences reloads overrides only when the stored document
// changed, and keeps native menu accelerators in step with them.
func (d *desktop) syncShortcutPreferences() {
	if d.preferences == nil {
		return
	}
	p := shortcuts.Current()
	raw := d.preferences.Current.Shortcuts[p]
	if d.keymap.synced && maps.EqualFunc(raw, d.keymap.raw, storedChordEqual) {
		return
	}
	d.keymap.synced, d.keymap.raw = true, maps.Clone(raw)
	d.keymap.overrides = shortcuts.Sanitize(shortcuts.Load(raw), p)
	d.keymap.chords = make(map[shortcuts.CommandID][]shortcuts.Chord, len(shortcuts.Commands()))
	d.keymap.window = d.keymap.window[:0]
	for _, command := range shortcuts.Commands() {
		d.keymap.chords[command.ID] = shortcuts.Keys(shortcuts.Effective(command.ID, p, d.keymap.overrides))
		if (command.Scope == shortcuts.App || command.Scope == shortcuts.Workbench) && command.Editable && !d.menuOwnsKey(command.ID) {
			d.keymap.window = append(d.keymap.window, windowCommand{command.ID, shortcuts.AvoidsTerminal(command.ID, p, d.keymap.overrides), editsEditorText(d.keymap.chords[command.ID]), shortcuts.YieldsToBrowser(command.ID, p, d.keymap.overrides)})
		}
	}
	d.updateMenuShortcuts()
	d.syncGuestShortcuts()
	d.keymap.editor = d.editorShortcutBindings()
}

// editsEditorText reports whether a chord is one of the code editor's editing
// keys. Its find and selection keys do not count: those yield to the window.
func editsEditorText(chords []shortcuts.Chord) bool {
	return slices.ContainsFunc(editor.DefaultBindings(), func(binding editor.Binding) bool {
		// The editor declares its editing commands from Undo to TrimTrailingWhitespace.
		return binding.ThenKey == 0 && binding.Command >= editor.Undo && binding.Command <= editor.TrimTrailingWhitespace &&
			slices.ContainsFunc(chords, func(chord shortcuts.Chord) bool { return chord.Mods == binding.Mods && chord.Key == binding.Key })
	})
}

// editorShortcutBindings rebinds the code editor's own find commands. A
// customized command loses every default key of its editor command, so the
// old key no longer opens the find bar, and gains its new key.
func (d *desktop) editorShortcutBindings() []editor.Binding {
	var out []editor.Binding
	for _, pair := range []struct {
		id      shortcuts.CommandID
		command editor.Command
	}{{shortcuts.EditorFind, editor.Find}, {shortcuts.EditorReplace, editor.FindReplace}} {
		current := d.shortcutBinding(pair.id)
		if current == shortcuts.Default(pair.id, shortcuts.Current()) {
			continue
		}
		for _, binding := range editor.DefaultBindings() {
			if binding.Command == pair.command && binding.ThenKey == 0 {
				out = append(out, editor.Binding{Mods: binding.Mods, Key: binding.Key, Command: editor.NoCommand})
			}
		}
		for _, chord := range shortcuts.Keys(current) {
			out = append(out, editor.Binding{Mods: chord.Mods, Key: chord.Key, Command: pair.command})
		}
	}
	return out
}

// macKeyCodes are macOS virtual key codes of keys without a layout character.
var macKeyCodes = map[n.Key]int{
	n.KeyTab: 0x30, n.KeyEnter: 0x24, n.KeyEscape: 0x35, n.KeyBackspace: 0x33, n.KeyDelete: 0x75,
	n.KeyHome: 0x73, n.KeyEnd: 0x77, n.KeyPageUp: 0x74, n.KeyPageDown: 0x79,
	n.KeyLeft: 0x7B, n.KeyRight: 0x7C, n.KeyDown: 0x7D, n.KeyUp: 0x7E,
	n.KeyF1: 0x7A, n.KeyF2: 0x78, n.KeyF3: 0x63, n.KeyF4: 0x76, n.KeyF5: 0x60, n.KeyF6: 0x61,
	n.KeyF7: 0x62, n.KeyF8: 0x64, n.KeyF9: 0x65, n.KeyF10: 0x6D, n.KeyF11: 0x67, n.KeyF12: 0x6F,
}

// syncGuestShortcuts sends the browser engine every app, workbench and
// browser binding that holds Command, Option or Control, so they keep
// working while a page has the keyboard; bare keys stay with the page.
func (d *desktop) syncGuestShortcuts() {
	var table []guestShortcut
	var lines []string
	for _, command := range shortcuts.Commands() {
		if !command.Editable || command.Scope != shortcuts.App && command.Scope != shortcuts.Workbench && command.Scope != shortcuts.Browser {
			continue
		}
		if shortcuts.YieldsToBrowser(command.ID, shortcuts.Current(), d.keymap.overrides) {
			continue
		}
		for _, chord := range d.keymap.chords[command.ID] {
			flags := 0
			for _, m := range []struct {
				mod  n.Modifiers
				flag int
			}{{n.Super, 1}, {n.Alt, 2}, {n.Shift, 4}, {n.Ctrl, 8}} {
				if chord.Mods&m.mod != 0 {
					flags |= m.flag
				}
			}
			if flags&(1|2|8) == 0 {
				continue
			}
			key := ""
			switch character := shortcuts.Character(chord.Key); {
			case character != 0:
				key = "c" + strconv.Itoa(int(character))
			case macKeyCodes[chord.Key] != 0:
				key = "k" + strconv.Itoa(macKeyCodes[chord.Key])
			default:
				continue
			}
			lines = append(lines, key+" "+strconv.Itoa(flags)+" "+strconv.Itoa(len(table)))
			table = append(table, guestShortcut{command.ID, chord.Index})
		}
	}
	d.keymap.guest = table
	spec := strings.Join(lines, "\n")
	if router, ok := d.browser.engine.(b.ShortcutRouter); ok && spec != d.keymap.guestSpec {
		router.SetShortcuts(spec)
		d.keymap.guestSpec = spec
	}
}

func (d *desktop) shortcutBinding(id shortcuts.CommandID) shortcuts.Binding {
	return shortcuts.Effective(id, shortcuts.Current(), d.keymap.overrides)
}

// shortcutMayRegister keeps bare and Shift-only keys for the text field that
// has the focus, so typing "?" or Escape never runs a window command.
func shortcutMayRegister(ctx *n.Context, b shortcuts.Binding) bool {
	return b.Mods&(shortcuts.ModCtrl|shortcuts.ModAlt|shortcuts.ModMeta) != 0 || !ctx.FocusTakesText()
}

// contextShortcut reports a window-level press of id and the 1–9 index it
// carries, without the text-field guard; editors call it for commands that
// must work while typing.
func (d *desktop) contextShortcut(ctx *n.Context, id shortcuts.CommandID) (bool, int) {
	for _, chord := range d.keymap.chords[id] {
		if ctx.Shortcut(chord.Mods, chord.Key) {
			return true, chord.Index
		}
	}
	return false, -1
}

// windowShortcut is contextShortcut behind the text-field guard.
func (d *desktop) windowShortcut(ctx *n.Context, id shortcuts.CommandID) (bool, int) {
	if !shortcutMayRegister(ctx, d.shortcutBinding(id)) {
		return false, -1
	}
	return d.contextShortcut(ctx, id)
}

// elementShortcut reports a press of id while el or a descendant has the focus.
func (d *desktop) elementShortcut(el n.Element, id shortcuts.CommandID) bool {
	for _, chord := range d.keymap.chords[id] {
		if el.Shortcut(chord.Mods, chord.Key) {
			return true
		}
	}
	return false
}

// matchesShortcut tests a key delivered through HandleInput.
func (d *desktop) matchesShortcut(id shortcuts.CommandID, mods n.Modifiers, key n.Key) bool {
	return slices.ContainsFunc(d.keymap.chords[id], func(chord shortcuts.Chord) bool { return chord.Mods == mods && chord.Key == key })
}

// dispatchWindowShortcuts runs app and workbench commands. It must run before
// the workbench builds so a sidebar toggle lands in the same frame.
func (d *desktop) dispatchWindowShortcuts(ctx *n.Context) {
	terminalFocused := d.keymap.terminalFocusSeen
	editorFocused := d.keymap.editorFocusSeen
	browserFocused := d.keymap.browserFocusSeen
	d.keymap.terminalFocusSeen, d.keymap.editorFocusSeen, d.keymap.browserFocusSeen = false, false, false
	pending := d.keymap.pendingGuest
	d.keymap.pendingGuest = nil
	chosen := d.keymap.pendingMenu
	d.keymap.pendingMenu = nil
	if d.quitRequest != nil || d.settings.shortcuts.open || d.onboardingShown() {
		return
	}
	for _, run := range chosen {
		run(ctx)
	}
	for _, entry := range pending {
		d.runWindowShortcut(ctx, entry.id, entry.index)
		// The page had the keyboard, so ctx.Modifiers can be out of date.
		d.settleChatSwitch(d.keymap.switcher.held)
	}
	for _, command := range d.keymap.window {
		if terminalFocused && command.avoidsTerminal || editorFocused && command.editsText || browserFocused && command.yieldsToBrowser {
			continue
		}
		if command.id == shortcuts.SettingsShortcuts && (ctx.FocusTakesText() || terminalFocused) {
			continue
		}
		pressed, index := d.windowShortcut(ctx, command.id)
		if !pressed {
			continue
		}
		if ctx.ShortcutRepeated() && command.id != shortcuts.TabRecentNext && command.id != shortcuts.TabRecentPrevious {
			continue
		}
		d.runWindowShortcut(ctx, command.id, index)
		// A quick tap can press and release its keys within one frame.
		d.settleChatSwitch(ctx.Modifiers())
	}
}

func (d *desktop) runWindowShortcut(ctx *n.Context, id shortcuts.CommandID, index int) {
	if d.runFileCommand(id) {
		return
	}
	switch id {
	case shortcuts.QuickOpen:
		if !d.quickOpen.open && !d.projectAddOpen {
			d.openQuickOpen()
		}
		return
	case shortcuts.SettingsToggle:
		if d.preferences != nil && !d.projectAddOpen {
			if d.settings.open {
				d.closeSettings(ctx)
			} else {
				d.showSettings(ctx)
			}
		}
		return
	case shortcuts.SettingsShortcuts:
		if d.preferences != nil && !d.projectAddOpen {
			d.showSettings(ctx)
			d.selectSettingsSection("shortcuts", "")
			ctx.Invalidate()
		}
		return
	case shortcuts.InterfaceZoomIn, shortcuts.InterfaceZoomOut, shortcuts.InterfaceZoomReset:
		d.runInterfaceZoom(id)
		return
	case shortcuts.ThemeCycle:
		if d.preferences != nil {
			themes := []string{"system", "light", "dark"}
			next := themes[(slices.Index(themes, d.preferences.Current.Theme)+1)%len(themes)]
			d.preferences.Update(func(p *app.Preferences) { p.Theme = next })
			ctx.Invalidate()
		}
		return
	}
	// Workbench commands act on the visible workbench only.
	if d.settings.open || d.projectAddOpen || d.quickOpen.open || d.theme.ModalPresent() {
		return
	}
	session := d.presentedChatView()
	switch id {
	case shortcuts.ToggleSidebar:
		d.quickOpen.toggleSidebar = true
	case shortcuts.ToggleSidebars:
		d.quickOpen.toggleSidebar = true
		if session != nil {
			d.setViewSidebarVisibility(session.WorktreeID, !session.Sidebar.Visible)
		}
	case shortcuts.TabNew:
		// Opens the presented Project's menu for starting a conversation.
		if session == nil {
			break
		}
		if d.isStandaloneWorktree(session.WorktreeID) {
			d.createChat()
		} else if project := d.projectForWorktree(session.WorktreeID); project != nil {
			for _, region := range []string{"pins", "tree"} {
				if menu := d.projectMenu.createMenus[region+":"+project.Project.ID]; menu != nil {
					menu.OpenFromKeyboard()
					break
				}
			}
		}
	case shortcuts.TabPin:
		if session != nil && session.ActiveTabID != nil && !d.worktreeBusy(session.WorktreeID) {
			id := *session.ActiveTabID
			d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
				if !viewHasTab(current, id) {
					return current, nil
				}
				return core.PinViewTab(current, id)
			})
		}
	case shortcuts.ProjectOpen:
		d.openProject()
	case shortcuts.ChatPrevious, shortcuts.ChatNext, shortcuts.ChatIndex:
		d.cycleSidebarChat(id, index)
	case shortcuts.TabPrevious, shortcuts.TabNext, shortcuts.TabIndex:
		d.cycleTab(session, id, index)
	case shortcuts.TabRecentNext, shortcuts.TabRecentPrevious:
		direction := 1
		if id == shortcuts.TabRecentPrevious {
			direction = -1
		}
		d.beginChatSwitch(ctx, direction)
	case shortcuts.ToggleRightSidebar, shortcuts.ToggleRightSidebarAlt:
		if session != nil {
			d.setViewSidebarVisibility(session.WorktreeID, !session.Sidebar.Visible)
		}
	case shortcuts.ViewFiles, shortcuts.ViewSourceControl:
		if session != nil {
			tool := "file-explorer"
			if id == shortcuts.ViewSourceControl {
				tool = "source-control"
				if !d.sourceControlEnabled(session.WorktreeID) {
					return
				}
			} else if !d.worktreeBrowsable(session.WorktreeID) {
				return
			}
			d.openViewTool(session.WorktreeID, tool)
			d.setViewSidebarVisibility(session.WorktreeID, true)
		}
	case shortcuts.ViewSimulator:
		if session != nil && !d.worktreeBusy(session.WorktreeID) {
			d.openSimulatorTab()
			d.setViewSidebarVisibility(session.WorktreeID, true)
		}
	}
}

// cycleSidebarChat moves through the Sidebar's rows in their displayed
// order: pinned Projects first, then the Project list, each newest first.
func (d *desktop) cycleSidebarChat(id shortcuts.CommandID, index int) {
	rows := d.sidebarNavigationRows(false)
	if len(rows) == 0 {
		return
	}
	selection := sidebarSelection(d.presentedChatView())
	current := slices.IndexFunc(rows, selection.matches)
	target := index
	if id != shortcuts.ChatIndex {
		step := 1
		if id == shortcuts.ChatPrevious {
			step = -1
		}
		target = cycleIndex(current, step, len(rows))
	}
	if target >= 0 && target < len(rows) && target != current {
		d.openSidebarChat(rows[target])
	}
}

func (d *desktop) cycleTab(session *c.ChatView, id shortcuts.CommandID, index int) {
	if session == nil || session.ActiveTabID == nil {
		return
	}
	active := *session.ActiveTabID
	ids := session.Sidebar.TabIDs
	if !slices.Contains(ids, active) {
		ids = nil
		for _, group := range session.TabGroups {
			if slices.Contains(group.TabIDs, active) {
				ids = group.TabIDs
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	target := index
	if id != shortcuts.TabIndex {
		step := 1
		if id == shortcuts.TabPrevious {
			step = -1
		}
		target = cycleIndex(slices.Index(ids, active), step, len(ids))
	}
	if target >= 0 && target < len(ids) && ids[target] != active {
		d.activateChatTab(ids[target])
	}
}

// writeShortcutOverrides persists one platform's keymap. It refuses a keymap
// the storage boundary would alter. The keymap applies at once and is written
// off the UI thread; a failed write restores the previous keymap, unless the
// keymap changed again meanwhile, so the page never keeps an unsaved state.
func (d *desktop) writeShortcutOverrides(next shortcuts.Overrides) bool {
	p := shortcuts.Current()
	if len(shortcuts.Sanitize(next, p)) != len(next) {
		d.toasts.Show(u.ToastError, d.tr.ShortcutsFailed(), u.ToastOptions{})
		return false
	}
	previous := d.preferences.Current.Shortcuts[p]
	stored := shortcuts.Store(next)
	d.preferences.Update(func(prefs *app.Preferences) {
		if prefs.Shortcuts == nil {
			prefs.Shortcuts = map[shortcuts.Platform]map[string][]shortcuts.StoredBinding{}
		}
		prefs.Shortcuts[p] = stored
	})
	d.syncShortcutPreferences()
	go func() {
		err := d.preferences.Flush()
		if err == nil {
			return
		}
		mygo.RunOnMain(func() {
			if maps.EqualFunc(d.preferences.Current.Shortcuts[p], stored, storedChordEqual) {
				d.preferences.Update(func(prefs *app.Preferences) { prefs.Shortcuts[p] = previous })
				d.syncShortcutPreferences()
			}
			d.toastError(d.tr.ShortcutsFailed(), err, "userErrors.files")
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
	return true
}

func (d *desktop) shortcutConflictText(ids []shortcuts.CommandID) string {
	labels := make([]string, len(ids))
	for i, id := range ids {
		labels[i] = d.tr.ShortcutCommand(string(id))
	}
	return d.tr.ShortcutsConflict() + " " + strings.Join(labels, ", ")
}

// settingsShortcutsPage supports scoped lists, search,
// recording with conflict checks, per-command reset/unassign and reset all.
func (d *desktop) settingsShortcutsPage(ctx *n.Context, width float32) {
	s, t, tr := &d.settings.shortcuts, d.theme, d.tr
	p := shortcuts.Current()
	overrides := d.keymap.overrides
	query := normalizeSearch(s.query)
	n.Column(ctx).FillWidth().Gap(32).Children(func() {
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			d.settingsPageTitle(ctx, tr.SettingsSectionsShortcuts(), "settings-shortcuts").Grow(1).MinWidth(0)
			if d.settingButton(ctx, u.ButtonOptions{Label: tr.ShortcutsResetAll(), Variant: u.ButtonSecondary, Disabled: len(overrides) == 0}).Clicked() {
				d.writeShortcutOverrides(shortcuts.Overrides{})
			}
		})
		d.settingsFileProblems(ctx, "shortcuts")
		label := tr.ShortcutsSearch()
		t.InputGroup(ctx, u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
			g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(12)
			g.Input(&s.query, u.FieldOptions{Label: label, Placeholder: label})
		}).FillWidth()
		n.Text(ctx, tr.ShortcutsDescription()).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
		groups := map[shortcuts.Scope][]shortcuts.Command{}
		for _, command := range shortcuts.Commands() {
			if query == "" || strings.Contains(normalizeSearch(tr.ShortcutCommand(string(command.ID))+" "+shortcuts.FormatCommand(command.ID, p, overrides)), query) {
				scope := shortcutDisplayScope(command)
				groups[scope] = append(groups[scope], command)
			}
		}
		for _, scope := range shortcuts.Scopes {
			if len(groups[scope]) > 0 {
				d.shortcutScopeCard(ctx, scope, groups[scope], width)
			}
		}
		if len(groups) == 0 {
			n.Text(ctx, tr.ShortcutsEmpty()).TextColor(t.Tokens.Color("muted-foreground"))
		}
	})
	d.shortcutRecordDialog(ctx)
}

func (d *desktop) shortcutScopeCard(ctx *n.Context, scope shortcuts.Scope, rows []shortcuts.Command, width float32) {
	t, tr := d.theme, d.tr
	p := shortcuts.Current()
	d.settingsGroupCard(ctx, tr.ShortcutScope(string(scope)), nil, func() {
		for i, command := range rows {
			if i > 0 {
				t.Separator(ctx, false, true)
			}
			description := tr.ShortcutScope(string(shortcutDisplayScope(command)))
			if !command.Editable {
				description += " · " + tr.ShortcutsReadOnly()
			}
			d.settingRow(ctx, settingRow{
				id: "shortcut-" + strings.ReplaceAll(string(command.ID), ".", "-"), section: "shortcuts",
				label: tr.ShortcutCommand(string(command.ID)), description: description,
				control: func(ctx *n.Context) { d.shortcutRowControls(ctx, command, p) },
			}, width)
		}
	})
}

func (d *desktop) shortcutRowControls(ctx *n.Context, command shortcuts.Command, p shortcuts.Platform) {
	t, tr, s := d.theme, d.tr, &d.settings.shortcuts
	overrides := d.keymap.overrides
	n.Row(ctx.Key(command.ID)).Gap(8).AlignItems(n.Center).Wrap().Justify(n.End).Children(func() {
		keys := shortcuts.FormatCommand(command.ID, p, overrides)
		if keys == "" {
			keys = tr.ShortcutsUnassigned()
		}
		t.Kbd(ctx, keys, false).FontFeatures("tnum")
		if !command.Editable {
			return
		}
		iconButton := func(label, icon string, disabled bool) bool {
			button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
			}})
			t.Tooltip(ctx, button, label)
			return button.Clicked()
		}
		if iconButton(tr.ShortcutsEdit(), "Edit02Icon", false) {
			s.editing, s.recorded, s.open = command.ID, nil, true
		}
		_, overridden := overrides[command.ID]
		if iconButton(tr.ShortcutsReset(), "ReloadIcon", !overridden) {
			next := maps.Clone(overrides)
			delete(next, command.ID)
			if conflicts := shortcuts.Conflicts(command.ID, shortcuts.Default(command.ID, p), p, next); len(conflicts) > 0 {
				d.toasts.Show(u.ToastError, d.shortcutConflictText(conflicts), u.ToastOptions{})
			} else {
				d.writeShortcutOverrides(next)
			}
		}
		if iconButton(tr.ShortcutsUnassign(), "Unlink02Icon", d.shortcutBinding(command.ID).Key == n.KeyUnknown) {
			d.writeShortcutOverrides(withOverride(overrides, command.ID, shortcuts.Binding{}))
		}
	})
}

const (
	// shortcutRecorderHeight fits one row of keycaps, so that the dialog keeps
	// its height as they replace the instruction.
	shortcutRecorderHeight = 80
	shortcutKeycapSize     = 32
)

// shortcutRecordDialog captures one combination while it is open; window
// dispatch is paused so the recorded keys never run their current command.
func (d *desktop) shortcutRecordDialog(ctx *n.Context) {
	s, t, tr := &d.settings.shortcuts, d.theme, d.tr
	if !s.open {
		s.editing, s.recorded = "", nil
	}
	p := shortcuts.Current()
	title := tr.ShortcutsRecord()
	if s.editing != "" {
		title += " · " + tr.ShortcutCommand(string(s.editing))
	}
	var normalized shortcuts.Binding
	valid, invalid := false, false
	var conflicts []shortcuts.CommandID
	if s.recorded != nil {
		normalized, valid = shortcuts.Normalize(s.editing, *s.recorded)
		valid = valid && !shortcuts.Reserved(normalized, p)
		invalid = !valid
		if valid {
			conflicts = shortcuts.Conflicts(s.editing, normalized, p, d.keymap.overrides)
		}
	}
	// The note under the field tells what is wrong with the recorded keys. An
	// index command shows its rule there from the start.
	note, failed := "", invalid || len(conflicts) > 0
	switch {
	case shortcuts.IsIndex(s.editing) && len(conflicts) == 0:
		note = tr.ShortcutsIndexInvalid()
	case invalid:
		note = tr.ShortcutsInvalid()
	case failed:
		note = d.shortcutConflictText(conflicts)
	}
	opts := u.DialogOptions{Title: title, Description: tr.ShortcutsInstruction(), CloseLabel: tr.ShortcutsCancel()}
	t.DialogContent(ctx, &s.dialog, &s.open, opts, func(_ n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title) })
		n.Column(ctx).FillWidth().Gap(8).Children(func() {
			shown := normalized
			if s.recorded != nil && !valid {
				shown = *s.recorded
			}
			d.shortcutRecorder(ctx, shown, failed)
			if note != "" {
				text := n.Text(ctx, note).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
				if failed {
					text.TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
				}
			}
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ShortcutsCancel(), Variant: u.ButtonOutline}).Clicked() {
				s.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ShortcutsSave(), Disabled: !valid || len(conflicts) > 0}).Clicked() {
				if d.writeShortcutOverrides(withOverride(d.keymap.overrides, s.editing, normalized)) {
					s.open = false
				}
			}
		})
	})
}

// shortcutRecorder is the field that takes the keys of the record dialog. It
// shows modifiers as they go down, then the recorded combination in shown.
func (d *desktop) shortcutRecorder(ctx *n.Context, shown shortcuts.Binding, failed bool) {
	s, t, tr := &d.settings.shortcuts, d.theme, d.tr
	field := n.Row(ctx.Key("recorder")).FillWidth().MinHeight(shortcutRecorderHeight).Padding(12).Gap(6).Center().
		Radius(u.RadiusLG).Background(t.Tokens.Color("sunken")).
		TabStop(true).AutoFocus().Label(tr.ShortcutsRecord())
	field.HandleInput(func(ev n.InputEvent) bool {
		if ev.Kind != n.InputKeyDown || ev.Repeat {
			return false
		}
		if ev.Key == n.KeyEscape && ev.Mods == 0 {
			return false // the dialog's own Escape closes it
		}
		b, ok := shortcuts.FromToolkit(ev.Mods, ev.Key)
		if !ok || ev.Key == n.KeyTab && ev.Mods&^n.Shift == 0 {
			return false // keep Tab for focus movement inside the dialog
		}
		if !shortcuts.Recordable(b.Key) {
			b.Key = n.KeyUnknown
		}
		s.recorded, s.recordedMods = &b, ev.Mods
		return true
	})
	// Letting go of the recorded keys keeps them shown. A modifier pressed
	// after that starts the next combination.
	held := ctx.Modifiers()
	s.recordedMods &= held
	pressing := field.Focused() && held&^s.recordedMods != 0
	if pressing {
		shown = shortcuts.Binding{Mods: shortcuts.FromToolkitMods(held)}
	}
	failed = failed && !pressing
	// Read focus at paint time: autofocus sets it later in the same frame.
	field.FocusRing(false).DrawOver(func(p *n.Painter, box n.Rect) {
		edge, width := t.Tokens.Color("edge"), float32(1)
		switch {
		case failed:
			edge, width = t.Tokens.Color("destructive"), 1.5
		case field.FocusVisible():
			edge, width = t.Tokens.Color("ring"), 1.5
		case field.Focused():
			edge = t.Tokens.Color("edge-strong")
		}
		p.Stroke(box, edge, u.RadiusLG, width)
	})
	caps := shortcuts.Keycaps(shown, shortcuts.Current())
	field.Children(func() {
		if len(caps) == 0 {
			n.Text(ctx, tr.ShortcutsInstruction()).TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
			return
		}
		for _, label := range caps {
			t.Kbd(ctx, label, false).Height(shortcutKeycapSize).MinWidth(shortcutKeycapSize).PaddingX(8).
				FontSize(t.TitleFontSize()).TextColor(t.Tokens.Color("foreground"))
		}
	})
}

// closeActiveTab is tab.close for the visible workbench.
func (d *desktop) closeActiveTab() {
	if d.settings.open || d.theme.ModalPresent() {
		return
	}
	session := d.presentedChatView()
	if session == nil || !hasClosableTarget(session, d.rightSidebar.focusedTool) {
		// Elsewhere nothing could show the window again.
		if closeButtonHidesWindow {
			d.hideMainWindow()
		}
		return
	}
	if tool := activeSidebarTool(session, d.rightSidebar.focusedTool); tool != "" {
		if !d.worktreeBusy(session.WorktreeID) {
			// The tool shown in its place takes over, so repeated Close Tab
			// keeps closing the Sidebar as it does for Sidebar Tabs.
			d.rightSidebar.focusedTool = focusedSidebarTool{}
			if next, err := core.CloseViewSidebarTool(session, tool); err == nil && next.Sidebar.ActiveTabID == nil && next.Sidebar.ActiveTool != nil {
				d.rightSidebar.focusedTool = focusedSidebarTool{view: session.ViewID, tool: *next.Sidebar.ActiveTool, activeTab: optionalID(session.ActiveTabID)}
			}
			d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
				return core.CloseViewSidebarTool(current, tool)
			})
		}
		return
	}
	if session.ActiveTabID != nil {
		d.closeChatTab(*session.ActiveTabID)
	}
}

// hasClosableTarget reports whether tab.close has a Tab or tool to close. A
// Chat, or an agent Terminal in its own view, is what its view presents and
// never closes there.
func hasClosableTarget(session *c.ChatView, focused focusedSidebarTool) bool {
	if activeSidebarTool(session, focused) != "" {
		return true
	}
	if session.ActiveTabID == nil {
		return false
	}
	if owner := viewOwningChatTab(session); owner != "" && *session.ActiveTabID == owner {
		return false
	}
	for _, tab := range session.Tabs {
		if tab.TabIdentity().ID == *session.ActiveTabID {
			_, chat := tab.(*c.ChatTab)
			return !chat
		}
	}
	return false
}

// hideMainWindow closes the main window the way the platform close key does
// in a document-less macOS app: the app keeps running, and its Dock icon
// shows the window again. Closing the window instead would quit the app.
// A full-screen window leaves its Space first, or hiding it would leave an
// empty full-screen Space behind.
func (d *desktop) hideMainWindow() {
	window := d.window
	if window == nil || d.hideAfterFullScreen {
		return
	}
	if !window.IsFullScreen() {
		window.Hide()
		return
	}
	d.hideAfterFullScreen = true
	var off func()
	off = window.OnLeaveFullScreen(func() {
		off()
		d.hideAfterFullScreen = false
		if d.quitRequest == nil {
			window.Hide()
		}
	})
	window.SetFullScreen(false)
}

// shortcutDisplayScope files the pointer link commands under Terminal, as
// the original settings page lists them.
func shortcutDisplayScope(command shortcuts.Command) shortcuts.Scope {
	if command.Scope == shortcuts.TerminalLink {
		return shortcuts.Terminal
	}
	return command.Scope
}

// withOverride returns a copy of o with id bound to b.
func withOverride(o shortcuts.Overrides, id shortcuts.CommandID, b shortcuts.Binding) shortcuts.Overrides {
	next := maps.Clone(o)
	if next == nil {
		next = shortcuts.Overrides{}
	}
	next[id] = b
	return next
}

func storedChordEqual(a, b []shortcuts.StoredBinding) bool {
	return (a == nil) == (b == nil) && slices.EqualFunc(a, b, func(x, y shortcuts.StoredBinding) bool {
		return x.Type == y.Type && x.Key == y.Key && slices.Equal(x.Modifiers, y.Modifiers)
	})
}
