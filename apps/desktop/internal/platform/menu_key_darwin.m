//go:build darwin && cgo

#import <Cocoa/Cocoa.h>

bool HearthMenuKey(bool *repeated) {
    NSEvent *event = [NSApp currentEvent];
    bool pressed = false;
    if (event.type == NSEventTypeKeyDown) {
        // Return or Space chooses an item of an open menu, as a click does. An
        // accelerator holds a modifier or is a function key.
        NSString *characters = event.charactersIgnoringModifiers;
        unichar key = characters.length > 0 ? [characters characterAtIndex:0] : 0;
        pressed = (event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption)) != 0 ||
            (key >= NSF1FunctionKey && key <= NSF12FunctionKey);
    }
    *repeated = pressed && event.isARepeat;
    return pressed;
}
