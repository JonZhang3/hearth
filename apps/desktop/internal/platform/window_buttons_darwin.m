//go:build darwin && cgo

#import <Cocoa/Cocoa.h>

void HearthSetWindowButtonsHidden(uintptr_t handle, bool hidden) {
    NSWindow *window = (NSWindow *)handle;
    // The caller is drawing the window. Let AppKit change its views after that.
    dispatch_async(dispatch_get_main_queue(), ^{
        for (NSWindowButton button = NSWindowCloseButton; button <= NSWindowZoomButton; button++) {
            [[window standardWindowButton:button] setHidden:hidden];
        }
    });
}
