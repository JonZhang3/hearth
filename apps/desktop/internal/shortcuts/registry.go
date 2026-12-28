// Package shortcuts defines the native application's scoped shortcut commands,
// their per-platform defaults and the validated user overrides.
package shortcuts

import (
	"maps"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

type Scope string
type CommandID string
type Platform string

const (
	Darwin  Platform = "darwin"
	Windows Platform = "win32"
	Linux   Platform = "linux"
)

const (
	App          Scope = "app"
	Workbench    Scope = "workbench"
	Editor       Scope = "editor"
	Chat         Scope = "chat"
	Terminal     Scope = "terminal"
	Browser      Scope = "browser"
	TerminalLink Scope = "terminal.link"
)

// Scopes lists the shortcut groups in settings display order.
var Scopes = []Scope{App, Workbench, Editor, Chat, Terminal, Browser}

const (
	ProjectOpen              CommandID = "project.open"
	ChatPrevious             CommandID = "chat.previous"
	ChatNext                 CommandID = "chat.next"
	ChatIndex                CommandID = "chat.index"
	TabNew                   CommandID = "tab.new"
	TabClose                 CommandID = "tab.close"
	TabPin                   CommandID = "tab.pin"
	ToggleSidebars           CommandID = "view.toggleSidebars"
	ChatMode                 CommandID = "chat.mode"
	ChatArchive              CommandID = "chat.archive"
	NewChat                  CommandID = "tab.chat"
	NewTerminal              CommandID = "tab.terminal"
	NewBrowser               CommandID = "tab.browser"
	TabPrevious              CommandID = "tab.previous"
	TabNext                  CommandID = "tab.next"
	TabRecentNext            CommandID = "tab.recentNext"
	TabRecentPrevious        CommandID = "tab.recentPrevious"
	TabIndex                 CommandID = "tab.index"
	ToggleRightSidebar       CommandID = "view.toggleRightSidebar"
	ToggleRightSidebarAlt    CommandID = "view.toggleRightSidebarAlt"
	ViewFiles                CommandID = "view.files"
	ViewSourceControl        CommandID = "view.sourceControl"
	ViewSimulator            CommandID = "view.simulator"
	ToggleSidebar            CommandID = "view.toggleSidebar"
	FileSaveAll              CommandID = "file.saveAll"
	QuickOpen                CommandID = "navigation.quickOpen"
	SettingsToggle           CommandID = "settings.toggle"
	SettingsShortcuts        CommandID = "settings.shortcuts"
	ThemeCycle               CommandID = "theme.cycle"
	InterfaceZoomIn          CommandID = "interface.zoomIn"
	InterfaceZoomOut         CommandID = "interface.zoomOut"
	InterfaceZoomReset       CommandID = "interface.zoomReset"
	FileSave                 CommandID = "file.save"
	EditorFind               CommandID = "editor.find"
	EditorReplace            CommandID = "editor.replace"
	EditorUndo               CommandID = "editor.undo"
	EditorRedo               CommandID = "editor.redo"
	EditorCut                CommandID = "editor.cut"
	EditorCopy               CommandID = "editor.copy"
	EditorPaste              CommandID = "editor.paste"
	ChatFocus                CommandID = "chat.focus"
	ChatSide                 CommandID = "chat.side"
	ChatStop                 CommandID = "chat.stop"
	TerminalFind             CommandID = "terminal.find"
	TerminalCopy             CommandID = "terminal.copy"
	TerminalPaste            CommandID = "terminal.paste"
	TerminalSelectAll        CommandID = "terminal.selectAll"
	OpenTerminalLinkInApp    CommandID = "terminal.openLinkInApp"
	OpenTerminalLinkInSystem CommandID = "terminal.openLinkInSystem"
	BrowserAddress           CommandID = "browser.address"
	BrowserReload            CommandID = "browser.reload"
	BrowserHardReload        CommandID = "browser.hardReload"
	BrowserZoomIn            CommandID = "browser.zoomIn"
	BrowserZoomOut           CommandID = "browser.zoomOut"
	BrowserZoomReset         CommandID = "browser.zoomReset"
	BrowserBack              CommandID = "browser.back"
	BrowserForward           CommandID = "browser.forward"
	BrowserAnnotate          CommandID = "browser.annotate"
	BrowserFind              CommandID = "browser.find"
)

// KeyDigit stands for the whole 1–9 family of an index command.
const KeyDigit ui.Key = 0xFFFF

// Modifier bits in display order. Meta is Command on macOS and Win/Super elsewhere.
const (
	ModCtrl = 1 << iota
	ModAlt
	ModShift
	ModMeta
)

// Binding is one keyboard combination. A zero Key means unassigned.
type Binding struct {
	Key  ui.Key
	Mods int
}

type PointerBinding struct {
	Button int
	Mods   int
}

// Command describes a shortcut, the context that may invoke it, and its defaults.
type Command struct {
	ID       CommandID
	Scope    Scope
	Editable bool
	// only limits the command to one platform; empty means every platform.
	only     Platform
	defaults map[Platform]Binding
	pointer  map[Platform]PointerBinding
}

func key(k ui.Key, mods ...int) Binding {
	b := Binding{Key: k}
	for _, m := range mods {
		b.Mods |= m
	}
	return b
}

func same(b Binding) map[Platform]Binding {
	return map[Platform]Binding{Darwin: b, Windows: b, Linux: b}
}

// primary binds Command on macOS and Control elsewhere.
func primary(k ui.Key, extra ...int) map[Platform]Binding {
	return map[Platform]Binding{
		Darwin:  key(k, append([]int{ModMeta}, extra...)...),
		Windows: key(k, append([]int{ModCtrl}, extra...)...),
		Linux:   key(k, append([]int{ModCtrl}, extra...)...),
	}
}

// terminalPrimary leaves Control+key to the shell outside macOS.
func terminalPrimary(k ui.Key) map[Platform]Binding {
	return map[Platform]Binding{Darwin: key(k, ModMeta), Windows: key(k, ModCtrl, ModShift), Linux: key(k, ModCtrl, ModShift)}
}

// historyKey moves through a page's history as Chrome does: Command with an
// arrow on macOS, where Option with one moves by word, and Alt elsewhere.
func historyKey(k ui.Key) map[Platform]Binding {
	return map[Platform]Binding{Darwin: key(k, ModMeta), Windows: key(k, ModAlt), Linux: key(k, ModAlt)}
}

var commands = []Command{
	{ID: QuickOpen, Scope: App, Editable: true, defaults: primary(ui.KeyP)},
	{ID: SettingsToggle, Scope: App, Editable: true, defaults: primary(ui.KeyComma)},
	{ID: SettingsShortcuts, Scope: App, Editable: true, defaults: same(key(ui.KeySlash, ModShift))},
	// Linux desktops open a terminal with Control+Alt+T.
	{ID: ThemeCycle, Scope: App, Editable: true, defaults: map[Platform]Binding{Darwin: key(ui.KeyT, ModMeta, ModAlt), Windows: key(ui.KeyT, ModCtrl, ModAlt), Linux: key(ui.KeyT, ModCtrl, ModAlt, ModShift)}},
	{ID: InterfaceZoomIn, Scope: App, Editable: true, defaults: primary(ui.KeyEqual)},
	{ID: InterfaceZoomOut, Scope: App, Editable: true, defaults: primary(ui.KeyMinus)},
	{ID: InterfaceZoomReset, Scope: App, Editable: true, defaults: primary(ui.Key0)},
	{ID: ProjectOpen, Scope: Workbench, Editable: true, defaults: primary(ui.KeyO)},
	{ID: ChatPrevious, Scope: Workbench, Editable: true, defaults: primary(ui.KeyBracketLeft)},
	{ID: ChatNext, Scope: Workbench, Editable: true, defaults: primary(ui.KeyBracketRight)},
	{ID: ChatIndex, Scope: Workbench, Editable: true, defaults: primary(KeyDigit)},
	{ID: TabNew, Scope: Workbench, Editable: true, defaults: primary(ui.KeyT)},
	{ID: TabClose, Scope: Workbench, Editable: true, defaults: primary(ui.KeyW)},
	{ID: TabPin, Scope: Workbench, Editable: true, defaults: primary(ui.KeyP, ModShift)},
	{ID: NewChat, Scope: Workbench, Editable: true, defaults: primary(ui.KeyA, ModShift)},
	{ID: NewTerminal, Scope: Workbench, Editable: true, defaults: primary(ui.KeyT, ModShift)},
	{ID: NewBrowser, Scope: Workbench, Editable: true, defaults: primary(ui.KeyB, ModShift)},
	{ID: TabPrevious, Scope: Workbench, Editable: true, defaults: same(key(ui.KeyBracketLeft, ModAlt, ModShift))},
	{ID: TabNext, Scope: Workbench, Editable: true, defaults: same(key(ui.KeyBracketRight, ModAlt, ModShift))},
	{ID: TabRecentNext, Scope: Workbench, Editable: true, defaults: same(key(ui.KeyTab, ModCtrl))},
	{ID: TabRecentPrevious, Scope: Workbench, Editable: true, defaults: same(key(ui.KeyTab, ModCtrl, ModShift))},
	{ID: TabIndex, Scope: Workbench, Editable: true, defaults: map[Platform]Binding{Darwin: key(KeyDigit, ModMeta, ModAlt), Windows: key(KeyDigit, ModAlt), Linux: key(KeyDigit, ModAlt)}},
	{ID: ToggleSidebar, Scope: Workbench, Editable: true, defaults: primary(ui.KeyB)},
	{ID: ToggleSidebars, Scope: Workbench, Editable: true, defaults: primary(ui.KeyPeriod)},
	{ID: ToggleRightSidebar, Scope: Workbench, Editable: true, defaults: primary(ui.KeyE)},
	{ID: ToggleRightSidebarAlt, Scope: Workbench, Editable: true, defaults: same(key(ui.KeyBackquote, ModCtrl))},
	{ID: ViewFiles, Scope: Workbench, Editable: true, defaults: primary(ui.KeyE, ModShift)},
	{ID: ViewSourceControl, Scope: Workbench, Editable: true, defaults: primary(ui.KeyG, ModShift)},
	{ID: ViewSimulator, Scope: Workbench, Editable: true, only: Darwin, defaults: map[Platform]Binding{Darwin: key(ui.KeyI, ModMeta, ModShift)}},
	{ID: FileSaveAll, Scope: Workbench, Editable: true, defaults: same(Binding{})},
	{ID: FileSave, Scope: Editor, Editable: true, defaults: primary(ui.KeyS)},
	{ID: EditorFind, Scope: Editor, Editable: true, defaults: primary(ui.KeyF)},
	{ID: EditorReplace, Scope: Editor, Editable: true, defaults: map[Platform]Binding{Darwin: key(ui.KeyF, ModAlt, ModMeta), Windows: key(ui.KeyH, ModCtrl), Linux: key(ui.KeyH, ModCtrl)}},
	{ID: EditorUndo, Scope: Editor, defaults: primary(ui.KeyZ)},
	{ID: EditorRedo, Scope: Editor, defaults: map[Platform]Binding{Darwin: key(ui.KeyZ, ModMeta, ModShift), Windows: key(ui.KeyY, ModCtrl), Linux: key(ui.KeyZ, ModCtrl, ModShift)}},
	{ID: EditorCut, Scope: Editor, defaults: primary(ui.KeyX)},
	{ID: EditorCopy, Scope: Editor, defaults: primary(ui.KeyC)},
	{ID: EditorPaste, Scope: Editor, defaults: primary(ui.KeyV)},
	{ID: ChatFocus, Scope: Chat, Editable: true, defaults: primary(ui.KeyL)},
	{ID: ChatSide, Scope: Chat, Editable: true, defaults: primary(ui.KeySemicolon)},
	{ID: ChatStop, Scope: Chat, Editable: true, defaults: same(key(ui.KeyEscape))},
	{ID: ChatMode, Scope: Chat, Editable: true, defaults: same(key(ui.KeyTab, ModShift))},
	{ID: ChatArchive, Scope: Chat, Editable: true, defaults: primary(ui.KeyBackspace, ModShift)},
	{ID: TerminalCopy, Scope: Terminal, defaults: terminalPrimary(ui.KeyC)},
	{ID: TerminalPaste, Scope: Terminal, defaults: terminalPrimary(ui.KeyV)},
	{ID: TerminalSelectAll, Scope: Terminal, defaults: terminalPrimary(ui.KeyA)},
	{ID: TerminalFind, Scope: Terminal, Editable: true, defaults: terminalPrimary(ui.KeyF)},
	{ID: OpenTerminalLinkInApp, Scope: TerminalLink, pointer: map[Platform]PointerBinding{Darwin: {Mods: ModMeta}, Windows: {Mods: ModCtrl}, Linux: {Mods: ModCtrl}}},
	{ID: OpenTerminalLinkInSystem, Scope: TerminalLink, pointer: map[Platform]PointerBinding{Darwin: {Mods: ModMeta | ModShift}, Windows: {Mods: ModCtrl | ModShift}, Linux: {Mods: ModCtrl | ModShift}}},
	{ID: BrowserAddress, Scope: Browser, Editable: true, defaults: primary(ui.KeyL)},
	{ID: BrowserReload, Scope: Browser, Editable: true, defaults: primary(ui.KeyR)},
	{ID: BrowserHardReload, Scope: Browser, Editable: true, defaults: primary(ui.KeyR, ModShift)},
	{ID: BrowserZoomIn, Scope: Browser, Editable: true, defaults: primary(ui.KeyEqual)},
	{ID: BrowserZoomOut, Scope: Browser, Editable: true, defaults: primary(ui.KeyMinus)},
	{ID: BrowserZoomReset, Scope: Browser, Editable: true, defaults: primary(ui.Key0)},
	{ID: BrowserBack, Scope: Browser, Editable: true, defaults: historyKey(ui.KeyLeft)},
	{ID: BrowserForward, Scope: Browser, Editable: true, defaults: historyKey(ui.KeyRight)},
	{ID: BrowserAnnotate, Scope: Browser, Editable: true, defaults: primary(ui.KeyPeriod, ModShift)},
	{ID: BrowserFind, Scope: Browser, Editable: true, defaults: primary(ui.KeyF)},
}

// currentCommands leaves out commands of other platforms. Lookup still knows
// them, so a synced keybindings file keeps their overrides valid everywhere.
var currentCommands = slices.DeleteFunc(slices.Clone(commands), func(c Command) bool {
	return c.only != "" && c.only != Current()
})

// Commands returns this platform's commands in settings display order.
func Commands() []Command { return currentCommands }

// commandIndex makes Lookup constant time; dispatch and conflict checks call
// it for every command.
var commandIndex = func() map[CommandID]int {
	index := make(map[CommandID]int, len(commands))
	for i, c := range commands {
		index[c.ID] = i
	}
	return index
}()

// Lookup returns one command definition.
func Lookup(id CommandID) (Command, bool) {
	i, ok := commandIndex[id]
	if !ok {
		return Command{}, false
	}
	return commands[i], true
}

// Current is the platform whose defaults and overrides apply to this process.
func Current() Platform {
	switch runtime.GOOS {
	case "darwin":
		return Darwin
	case "windows":
		return Windows
	}
	return Linux
}

// Overrides maps an editable command to its binding. A zero Binding unassigns it.
type Overrides map[CommandID]Binding

// Default returns the platform default, which may be unassigned.
func Default(id CommandID, p Platform) Binding {
	c, _ := Lookup(id)
	return c.defaults[p]
}

// Effective returns the binding in force. Read-only commands ignore overrides.
func Effective(id CommandID, p Platform, o Overrides) Binding {
	c, ok := Lookup(id)
	if !ok {
		return Binding{}
	}
	if b, ok := o[id]; ok && c.Editable {
		return b
	}
	return c.defaults[p]
}

// IsIndex reports the 1–9 jump families, which customize modifiers only.
func IsIndex(id CommandID) bool { return id == TabIndex || id == ChatIndex }

func isDigit(k ui.Key) bool { return k >= ui.Key1 && k <= ui.Key9 }

// Normalize validates a recorded binding for id and expands digits for index commands.
func Normalize(id CommandID, b Binding) (Binding, bool) {
	if b.Key == ui.KeyUnknown {
		return b, false
	}
	if IsIndex(id) {
		if !isDigit(b.Key) && b.Key != KeyDigit {
			return b, false
		}
		b.Key = KeyDigit
	} else if b.Key == KeyDigit {
		return b, false
	}
	return b, true
}

// Global commands overlap local scopes; local editor, terminal and browser keys do not.
func scopesOverlap(a, b Scope) bool {
	return a == b || a == App || b == App || a == Workbench || b == Workbench
}

// IsInterfaceZoom reports the commands that zoom Hearth's own interface.
func IsInterfaceZoom(id CommandID) bool {
	return id == InterfaceZoomIn || id == InterfaceZoomOut || id == InterfaceZoomReset
}

// YieldsToBrowser reports an interface zoom command whose key a browser command
// also has. The focused browser keeps the key.
func YieldsToBrowser(id CommandID, p Platform, o Overrides) bool {
	b := Effective(id, p, o)
	return IsInterfaceZoom(id) && b.Key != ui.KeyUnknown && slices.ContainsFunc(commands, func(other Command) bool {
		return other.Scope == Browser && Effective(other.ID, p, o) == b
	})
}

// mayShareKey reports the interface zoom paired with a browser command: a page
// zooms with the same keys.
func mayShareKey(a, b Command) bool {
	return IsInterfaceZoom(a.ID) && b.Scope == Browser || IsInterfaceZoom(b.ID) && a.Scope == Browser
}

var clipboardCommands = []CommandID{EditorCut, EditorCopy, EditorPaste, EditorUndo, EditorRedo}

// AvoidsTerminal reports app commands that yield to a focused Terminal outside
// macOS: those on a Control key, which the shell reads, and those on a
// Control+Shift key of the Terminal itself, such as Select All. The shell has
// no other Control+Shift keys, so the rest keep working there. The zoom keys do
// too: terminal apps commonly take them for their own zoom.
func AvoidsTerminal(id CommandID, p Platform, o Overrides) bool {
	c, _ := Lookup(id)
	if p == Darwin || id == ToggleRightSidebarAlt || id == TabRecentNext || id == TabRecentPrevious || IsInterfaceZoom(id) || (c.Scope != App && c.Scope != Workbench) {
		return false
	}
	b := Effective(id, p, o)
	if b.Mods&ModCtrl == 0 || b.Mods&ModShift == 0 {
		return b.Mods&ModCtrl != 0
	}
	return slices.ContainsFunc(commands, func(other Command) bool {
		return other.Scope == Terminal && Effective(other.ID, p, o) == b
	})
}

// systemKeys are the macOS application menu's own keys, such as Quit and Hide.
// The menu always takes them, so no command can have one.
var systemKeys = []Binding{
	{Key: ui.KeyQ, Mods: ModMeta},
	{Key: ui.KeyH, Mods: ModMeta},
	{Key: ui.KeyH, Mods: ModMeta | ModAlt},
	{Key: ui.KeyM, Mods: ModMeta},
	{Key: ui.KeyF, Mods: ModMeta | ModCtrl},
}

// Reserved reports a combination the platform keeps for itself.
func Reserved(b Binding, p Platform) bool { return p == Darwin && slices.Contains(systemKeys, b) }

func keysOverlap(a, b ui.Key) bool {
	if a == KeyDigit || b == KeyDigit {
		return a == b || isDigit(a) || isDigit(b)
	}
	return a == b
}

// Conflicts lists commands whose effective binding would collide with b for id.
func Conflicts(id CommandID, b Binding, p Platform, o Overrides) []CommandID {
	if b.Key == ui.KeyUnknown {
		return nil
	}
	self, _ := Lookup(id)
	with := maps.Clone(o)
	if with == nil {
		with = Overrides{}
	}
	with[id] = b
	var out []CommandID
	for _, other := range commands {
		if other.ID == id || other.Scope == TerminalLink || other.only != "" && other.only != p || !self.Editable && !other.Editable {
			continue
		}
		related := scopesOverlap(self.Scope, other.Scope) || slices.Contains(clipboardCommands, other.ID) || slices.Contains(clipboardCommands, id)
		if !related || mayShareKey(self, other) || other.Scope == Terminal && AvoidsTerminal(id, p, with) || self.Scope == Terminal && AvoidsTerminal(other.ID, p, o) {
			continue
		}
		candidate := Effective(other.ID, p, o)
		if candidate.Key != ui.KeyUnknown && candidate.Mods == b.Mods && keysOverlap(candidate.Key, b.Key) {
			out = append(out, other.ID)
		}
	}
	return out
}

// Sanitize drops unknown, read-only, invalid, reserved and colliding overrides at the
// storage boundary; removing one can expose a default collision with another.
func Sanitize(o Overrides, p Platform) Overrides {
	out := Overrides{}
	for id, b := range o {
		c, ok := Lookup(id)
		if !ok || !c.Editable {
			continue
		}
		if b.Key == ui.KeyUnknown {
			out[id] = Binding{}
			continue
		}
		if b, ok = Normalize(id, b); ok && !Reserved(b, p) {
			out[id] = b
		}
	}
	for {
		var invalid []CommandID
		for id, b := range out {
			if b.Key != ui.KeyUnknown && len(Conflicts(id, b, p, out)) > 0 {
				invalid = append(invalid, id)
			}
		}
		if len(invalid) == 0 {
			return out
		}
		for _, id := range invalid {
			delete(out, id)
		}
	}
}

// Chord is one toolkit key combination that triggers a binding.
type Chord struct {
	Mods ui.Modifiers
	Key  ui.Key
	// Index is 0–8 for a member of a digit family and -1 otherwise.
	Index int
}

// Keys returns the toolkit chords that trigger b: a digit family expands to
// nine keys and zoom-in also accepts Shift+= for the + character.
func Keys(b Binding) []Chord {
	if b.Key == ui.KeyUnknown {
		return nil
	}
	mods := toolkitMods(b.Mods)
	if b.Key == KeyDigit {
		out := make([]Chord, 9)
		for i := range out {
			out[i] = Chord{mods, ui.Key1 + ui.Key(i), i}
		}
		return out
	}
	out := []Chord{{mods, b.Key, -1}}
	if b.Key == ui.KeyEqual && b.Mods&ModShift == 0 {
		out = append(out, Chord{mods | ui.Shift, b.Key, -1})
	}
	return out
}

// modifiers lists each modifier bit (1<<i) with its toolkit flag, stored
// name, menu accelerator name and per-platform labels.
type modifier struct {
	toolkit         ui.Modifiers
	stored, accel   string
	mac, win, linux string
}

var modifiers = [4]modifier{
	{ui.Ctrl, "ctrl", "Ctrl", "⌃", "Ctrl", "Ctrl"},
	{ui.Alt, "alt", "Alt", "⌥", "Alt", "Alt"},
	{ui.Shift, "shift", "Shift", "⇧", "Shift", "Shift"},
	{ui.Super, "meta", "Super", "⌘", "Win", "Super"},
}

func modifierLabel(i int, p Platform) string {
	switch p {
	case Darwin:
		return modifiers[i].mac
	case Windows:
		return modifiers[i].win
	}
	return modifiers[i].linux
}

func toolkitMods(m int) ui.Modifiers {
	var out ui.Modifiers
	for i, mod := range modifiers {
		if m&(1<<i) != 0 {
			out |= mod.toolkit
		}
	}
	return out
}

// FromToolkit converts a pressed key into a binding, or false for a lone modifier.
func FromToolkit(mods ui.Modifiers, k ui.Key) (Binding, bool) {
	if k == ui.KeyUnknown {
		return Binding{}, false
	}
	return Binding{Key: k, Mods: FromToolkitMods(mods)}, true
}

// FromToolkitMods converts held modifiers into the bits of Binding.Mods.
func FromToolkitMods(mods ui.Modifiers) int {
	var out int
	for i, mod := range modifiers {
		if mods&mod.toolkit != 0 {
			out |= 1 << i
		}
	}
	return out
}

// Format renders b with platform-native modifier names and order.
func Format(b Binding, p Platform) string {
	if b.Key == ui.KeyUnknown {
		return ""
	}
	separator := "+"
	if p == Darwin {
		separator = ""
	}
	return strings.Join(Keycaps(b, p), separator)
}

// Keycaps returns the label of each key of b in display order. Without a key,
// it returns the modifiers alone, as while a combination is being pressed.
func Keycaps(b Binding, p Platform) []string {
	caps := modifierParts(b.Mods, p)
	if b.Key != ui.KeyUnknown {
		caps = append(caps, keyLabel(b.Key))
	}
	return caps
}

// FormatCommand renders the effective binding, including pointer commands.
func FormatCommand(id CommandID, p Platform, o Overrides) string {
	c, _ := Lookup(id)
	if c.pointer != nil {
		parts := modifierParts(c.pointer[p].Mods, p)
		if p == Darwin {
			return strings.Join(parts, "") + "Click"
		}
		return strings.Join(append(parts, "Click"), "+")
	}
	return Format(Effective(id, p, o), p)
}

func modifierParts(mods int, p Platform) []string {
	var parts []string
	for i := range modifiers {
		if mods&(1<<i) != 0 {
			parts = append(parts, modifierLabel(i, p))
		}
	}
	return parts
}

// MatchPointer resolves exact modifiers in the supplied panel context.
func MatchPointer(scope Scope, button int, modifiers ui.Modifiers) CommandID {
	p := Current()
	b, _ := FromToolkit(modifiers, ui.KeyA)
	for _, command := range commands {
		if command.Scope == scope && command.pointer != nil && command.pointer[p] == (PointerBinding{Button: button, Mods: b.Mods}) {
			return command.ID
		}
	}
	return ""
}

// Hint returns a pointer command's individual keycaps in display order.
func Hint(id CommandID) []string {
	c, ok := Lookup(id)
	if !ok || c.pointer == nil {
		return nil
	}
	p := Current()
	pb := c.pointer[p]
	var keys []string
	// Hints list Shift before the primary modifier, matching terminal link copy.
	for _, i := range []int{2, 0, 1, 3} {
		if pb.Mods&(1<<i) != 0 {
			keys = append(keys, modifierLabel(i, p))
		}
	}
	return append(keys, "Click")
}

// Accelerator renders a native menu accelerator, or "" when unassigned.
func Accelerator(b Binding) string {
	if b.Key == ui.KeyUnknown || b.Key == KeyDigit {
		return ""
	}
	var parts []string
	for i, mod := range modifiers {
		if b.Mods&(1<<i) != 0 {
			parts = append(parts, mod.accel)
		}
	}
	return strings.Join(append(parts, keyName(b.Key)), "+")
}
