// Package shortcuts defines the native application's scoped shortcut commands.
package shortcuts

import "github.com/egoist/mygo/ui"

type Scope string
type CommandID string

const (
	TerminalLink Scope = "terminal.link"
	Workbench    Scope = "workbench"

	OpenTerminalLinkInApp    CommandID = "terminal.openLinkInApp"
	OpenTerminalLinkInSystem CommandID = "terminal.openLinkInSystem"
	NewChat                  CommandID = "tab.chat"
	NewTerminal              CommandID = "tab.terminal"
	NewBrowser               CommandID = "tab.browser"
)

type PointerBinding struct {
	Button    int
	Modifiers ui.Modifiers
}

// Command describes a shortcut and the panel context required to invoke it.
type Command struct {
	ID      CommandID
	Scope   Scope
	Pointer PointerBinding
	Key     byte // Shift+primary keyboard binding, in ASCII uppercase.
}

func (c Command) Accelerator() string {
	return "CmdOrCtrl+Shift+" + string(c.Key)
}

// Commands returns independent definitions for dispatch, hints and settings.
func Commands() []Command {
	return []Command{
		{ID: OpenTerminalLinkInApp, Scope: TerminalLink, Pointer: PointerBinding{Modifiers: ui.Cmd}},
		{ID: OpenTerminalLinkInSystem, Scope: TerminalLink, Pointer: PointerBinding{Modifiers: ui.Shift | ui.Cmd}},
		{ID: NewChat, Scope: Workbench, Key: 'A'},
		{ID: NewTerminal, Scope: Workbench, Key: 'T'},
		{ID: NewBrowser, Scope: Workbench, Key: 'B'},
	}
}

// MatchPointer resolves exact modifiers in the supplied panel context.
func MatchPointer(scope Scope, button int, modifiers ui.Modifiers) CommandID {
	for _, command := range Commands() {
		if command.Scope == scope && command.Key == 0 && command.Pointer == (PointerBinding{Button: button, Modifiers: modifiers}) {
			return command.ID
		}
	}
	return ""
}

// Hint returns individual keycaps in display order.
func Hint(id CommandID) []string {
	for _, command := range Commands() {
		if command.ID != id {
			continue
		}
		if command.Key != 0 {
			return nil
		}
		var keys []string
		if command.Pointer.Modifiers&ui.Shift != 0 {
			if ui.Cmd == ui.Super {
				keys = append(keys, "⇧")
			} else {
				keys = append(keys, "Shift")
			}
		}
		if command.Pointer.Modifiers&ui.Cmd != 0 {
			if ui.Cmd == ui.Super {
				keys = append(keys, "⌘")
			} else {
				keys = append(keys, "Ctrl")
			}
		}
		return append(keys, "Click")
	}
	return nil
}
