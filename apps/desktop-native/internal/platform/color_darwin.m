//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <stdint.h>
#include <math.h>
#include <dlfcn.h>
extern void hearthColorSampled(uintptr_t token, int accepted, int red, int green, int blue);

@class HearthColorSamplingSession;
static HearthColorSamplingSession *activeColorSession;

@interface HearthColorSamplingWindow : NSPanel
@end
@implementation HearthColorSamplingWindow
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface HearthColorSamplingView : NSView
@property(assign) HearthColorSamplingSession *session;
@property(retain) NSBitmapImageRep *bitmap;
@property(assign) NSPoint point;
- (NSColor *)sample;
@end

@interface HearthColorSamplingSession : NSObject
@property(assign) uintptr_t token;
@property(copy) NSString *title;
@property(copy) NSString *help;
@property(retain) NSMutableArray *windows;
@property(retain) NSWindow *previousWindow;
- (void)finish:(NSColor *)color status:(int)status;
- (void)start;
@end

@implementation HearthColorSamplingView
- (void)dealloc { [_bitmap release]; [super dealloc]; }
- (BOOL)acceptsFirstResponder { return YES; }
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:NSCursor.crosshairCursor]; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    NSArray *previousAreas = [self.trackingAreas copy];
    for (NSTrackingArea *area in previousAreas) [self removeTrackingArea:area];
    [previousAreas release];
    NSTrackingArea *area = [[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseMoved | NSTrackingActiveAlways | NSTrackingInVisibleRect
        owner:self userInfo:nil];
    [self addTrackingArea:area]; [area release];
}
- (NSPoint)pixelPoint {
    CGFloat sx = self.bitmap.pixelsWide / self.bounds.size.width;
    CGFloat sy = self.bitmap.pixelsHigh / self.bounds.size.height;
    return NSMakePoint(fmin(self.bitmap.pixelsWide - 1, fmax(0, floor(self.point.x * sx))),
        fmin(self.bitmap.pixelsHigh - 1, fmax(0, floor((self.bounds.size.height - self.point.y) * sy))));
}
- (NSColor *)sample {
    if (!self.bitmap) return nil;
    NSPoint pixel = self.pixelPoint;
    return [[self.bitmap colorAtX:pixel.x y:pixel.y] colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
}
- (void)updateAccessibleColor {
    NSColor *color = self.sample;
    if (color) [self setAccessibilityValue:[NSString stringWithFormat:@"#%02x%02x%02x",
        (int)lround(color.redComponent * 255), (int)lround(color.greenComponent * 255), (int)lround(color.blueComponent * 255)]];
}
- (void)mouseMoved:(NSEvent *)event {
    self.point = [self convertPoint:event.locationInWindow fromView:nil];
    [self updateAccessibleColor];
    [self setNeedsDisplay:YES];
}
- (void)mouseDragged:(NSEvent *)event { [self mouseMoved:event]; }
- (void)mouseDown:(NSEvent *)event {
    [self mouseMoved:event];
    NSColor *color = self.sample;
    if (color) [self.session finish:color status:1];
}
- (void)rightMouseDown:(NSEvent *)event { [self.session finish:nil status:0]; }
- (void)keyDown:(NSEvent *)event {
    if (event.keyCode == 53) { [self.session finish:nil status:0]; return; }
    if (event.keyCode == 36 && self.bitmap) { [self.session finish:self.sample status:1]; return; }
    CGFloat step = 1 / self.window.backingScaleFactor;
    switch (event.keyCode) {
        case 123: self.point = NSMakePoint(self.point.x - step, self.point.y); break;
        case 124: self.point = NSMakePoint(self.point.x + step, self.point.y); break;
        case 125: self.point = NSMakePoint(self.point.x, self.point.y - step); break;
        case 126: self.point = NSMakePoint(self.point.x, self.point.y + step); break;
        default: return;
    }
    self.point = NSMakePoint(fmin(self.bounds.size.width, fmax(0, self.point.x)),
                           fmin(self.bounds.size.height, fmax(0, self.point.y)));
    [self updateAccessibleColor];
    [self setNeedsDisplay:YES];
}
- (void)drawRect:(NSRect)dirtyRect {
    if (!self.bitmap) return;
    NSImage *image = [[NSImage alloc] initWithSize:self.bounds.size];
    [image addRepresentation:self.bitmap];
    [image drawInRect:self.bounds]; [image release];
    CGFloat size = 108, cell = 12;
    CGFloat x = fmin(self.bounds.size.width - size - 8, fmax(8, self.point.x + 20));
    CGFloat y = fmin(self.bounds.size.height - size - 8, fmax(8, self.point.y - size - 20));
    NSRect loupe = NSMakeRect(x, y, size, size);
    NSBezierPath *circle = [NSBezierPath bezierPathWithOvalInRect:loupe];
    [NSGraphicsContext saveGraphicsState];
    [circle addClip];
    NSPoint pixel = self.pixelPoint;
    for (NSInteger row = -4; row <= 4; row++) {
        for (NSInteger col = -4; col <= 4; col++) {
            NSInteger px = fmin(self.bitmap.pixelsWide - 1, fmax(0, pixel.x + col));
            NSInteger py = fmin(self.bitmap.pixelsHigh - 1, fmax(0, pixel.y + row));
            [[self.bitmap colorAtX:px y:py] setFill];
            NSRectFill(NSMakeRect(x + (col + 4) * cell, y + (4 - row) * cell, cell, cell));
        }
    }
    [NSColor.whiteColor setStroke];
    NSBezierPath *center = [NSBezierPath bezierPathWithRect:NSMakeRect(x + 48, y + 48, cell, cell)];
    center.lineWidth = 2; [center stroke];
    [NSGraphicsContext restoreGraphicsState];
    [NSColor.whiteColor setStroke]; circle.lineWidth = 2; [circle stroke];
}
@end

@implementation HearthColorSamplingSession
- (void)dealloc { [_windows release]; [_previousWindow release]; [_title release]; [_help release]; [super dealloc]; }
- (void)finish:(NSColor *)color status:(int)status {
    if (activeColorSession != self) return;
    [self retain];
    activeColorSession = nil;
    for (NSWindow *window in self.windows) { [window orderOut:nil]; [window close]; }
    if (self.previousWindow.isVisible) [self.previousWindow makeKeyAndOrderFront:nil];
    NSColor *rgb = [color colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
    if (status == 1 && !rgb) status = 3;
    hearthColorSampled(self.token, status, rgb ? (int)lround(rgb.redComponent * 255) : 0,
        rgb ? (int)lround(rgb.greenComponent * 255) : 0,
        rgb ? (int)lround(rgb.blueComponent * 255) : 0);
    [self release];
    // The mouse/key event invoking finish must unwind before its view is freed.
    [self autorelease];
}
- (void)start {
    self.windows = [NSMutableArray array]; self.previousWindow = NSApp.keyWindow;
    NSArray *screens = NSScreen.screens;
    CGFloat primaryHeight = ((NSScreen *)screens.firstObject).frame.size.height;
    for (NSScreen *screen in screens) {
        NSRect frame = screen.frame;
        HearthColorSamplingWindow *window = [[HearthColorSamplingWindow alloc]
            initWithContentRect:frame styleMask:NSWindowStyleMaskBorderless
            backing:NSBackingStoreBuffered defer:NO];
        window.title = self.title; window.releasedWhenClosed = NO; window.opaque = NO;
        window.backgroundColor = NSColor.clearColor; window.hasShadow = NO;
        window.level = NSScreenSaverWindowLevel - 1; window.acceptsMouseMovedEvents = YES;
        window.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
            NSWindowCollectionBehaviorFullScreenAuxiliary;
        HearthColorSamplingView *view = [[HearthColorSamplingView alloc] initWithFrame:NSMakeRect(0,0,frame.size.width,frame.size.height)];
        view.session = self; window.contentView = view;
        [view setAccessibilityElement:YES]; [view setAccessibilityRole:NSAccessibilityGroupRole];
        [view setAccessibilityLabel:self.title]; [view setAccessibilityHelp:self.help];
        NSPoint mouse = NSEvent.mouseLocation;
        view.point = NSMakePoint(mouse.x - frame.origin.x, mouse.y - frame.origin.y);
        [self.windows addObject:window];
        [window makeKeyAndOrderFront:nil]; [window makeFirstResponder:view];
        CGRect rect = CGRectMake(frame.origin.x, primaryHeight - NSMaxY(frame), frame.size.width, frame.size.height);
        SCScreenshotConfiguration *config = [[NSClassFromString(@"SCScreenshotConfiguration") alloc] init];
        config.showsCursor = NO; config.dynamicRange = SCScreenshotDynamicRangeSDR;
        config.width = lround(frame.size.width * screen.backingScaleFactor);
        config.height = lround(frame.size.height * screen.backingScaleFactor);
        [NSClassFromString(@"SCScreenshotManager") captureScreenshotWithRect:rect configuration:config completionHandler:^(SCScreenshotOutput *output, NSError *error) {
            CGImageRef captured = output.sdrImage ? CGImageRetain(output.sdrImage) : NULL;
            dispatch_async(dispatch_get_main_queue(), ^{
                if (activeColorSession == self) {
                    if (error || !captured) { [self finish:nil status:3]; }
                    else {
                        view.bitmap = [[[NSBitmapImageRep alloc] initWithCGImage:captured] autorelease];
                        [view updateAccessibleColor];
                        [view setNeedsDisplay:YES];
                    }
                }
                if (captured) CGImageRelease(captured);
            });
        }];
        [config release]; [view release]; [window release];
    }
    // The display containing the pointer owns the keyboard, independently of
    // NSScreen's enumeration order or different display backing scales.
    for (NSWindow *window in self.windows) {
        if (NSPointInRect(NSEvent.mouseLocation, window.frame)) { [window makeKeyWindow]; break; }
    }
}
@end

int hearthRequestColorSamplingAccess(void) { return CGRequestScreenCaptureAccess() ? 1 : 0; }
void hearthOpenColorSamplingSettings(void) {
    [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"]];
}

void hearthSampleColor(uintptr_t token, const char *label, const char *help) {
    NSString *title = [NSString stringWithUTF8String:label];
    NSString *instructions = [NSString stringWithUTF8String:help];
    dispatch_async(dispatch_get_main_queue(), ^{
        // macOS 27's system sampler was reproduced capturing input without
        // selection/cancellation callbacks. Own the overlay lifecycle instead.
        if (NSProcessInfo.processInfo.operatingSystemVersion.majorVersion >= 27) {
            if (!CGPreflightScreenCaptureAccess()) { hearthColorSampled(token, 2, 0, 0, 0); return; }
            if (activeColorSession) { hearthColorSampled(token, 4, 0, 0, 0); return; }
            // Keep the original application's macOS 12 deployment boundary:
            // loading ScreenCaptureKit must not prevent older macOS from starting.
            static void *captureFramework;
            if (!captureFramework) captureFramework = dlopen("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit", RTLD_LAZY | RTLD_LOCAL);
            if (!captureFramework || !NSClassFromString(@"SCScreenshotManager")) { hearthColorSampled(token, 3, 0, 0, 0); return; }
            activeColorSession = [[HearthColorSamplingSession alloc] init];
            activeColorSession.token = token; activeColorSession.title = title; activeColorSession.help = instructions; [activeColorSession start];
            return;
        }
        NSColorSampler *sampler = [[NSColorSampler alloc] init];
        [sampler showSamplerWithSelectionHandler:^(NSColor *color) {
            NSColor *rgb = [color colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
            hearthColorSampled(token, rgb ? 1 : 0, rgb ? (int)lround(rgb.redComponent * 255) : 0,
                rgb ? (int)lround(rgb.greenComponent * 255) : 0,
                rgb ? (int)lround(rgb.blueComponent * 255) : 0);
        }];
        [sampler release];
    });
}
