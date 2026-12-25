package platform

import (
	"github.com/ebitengine/purego/objc"
	n "github.com/egoist/mygo/ui"
)

// AppKit constants for the events a switcher needs.
const (
	eventKeyDown      = 10 // NSEventTypeKeyDown
	eventFlagsChanged = 12 // NSEventTypeFlagsChanged
	keyCodeEscape     = 53 // kVK_Escape
)

// WatchSwitcherKeys reports the keys that end a switch held open by a modifier,
// before AppKit dispatches them. Control-Escape never reaches a view's keyDown:,
// and a modifier can be released while a web page still has the keyboard.
//
// escape returns whether it used the key, which is then withheld from the app.
// modifiers receives the ones still held after each change. Both run on the main
// thread. Call once, on the main thread, after the app has started.
func WatchSwitcherKeys(escape func() bool, modifiers func(held n.Modifiers)) {
	handler := objc.NewBlock(func(_ objc.Block, event objc.ID) objc.ID {
		switch objc.Send[uint](event, objc.RegisterName("type")) {
		case eventKeyDown:
			if objc.Send[uint16](event, objc.RegisterName("keyCode")) == keyCodeEscape && escape() {
				return 0
			}
		case eventFlagsChanged:
			modifiers(heldModifiers(objc.Send[uint](event, objc.RegisterName("modifierFlags"))))
		}
		return event
	})
	monitor := objc.ID(objc.GetClass("NSEvent")).Send(
		objc.RegisterName("addLocalMonitorForEventsMatchingMask:handler:"),
		uint64(1<<eventKeyDown|1<<eventFlagsChanged), handler)
	// The monitor lives as long as the app.
	monitor.Send(objc.RegisterName("retain"))
}

// heldModifiers converts NSEventModifierFlags.
func heldModifiers(flags uint) n.Modifiers {
	var held n.Modifiers
	for _, m := range []struct {
		flag uint
		mod  n.Modifiers
	}{{1 << 17, n.Shift}, {1 << 18, n.Ctrl}, {1 << 19, n.Alt}, {1 << 20, n.Super}} {
		if flags&m.flag != 0 {
			held |= m.mod
		}
	}
	return held
}
