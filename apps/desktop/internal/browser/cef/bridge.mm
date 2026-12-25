#import <AppKit/AppKit.h>
#import <objc/runtime.h>

#include <algorithm>
#include <cmath>
#include <libproc.h>
#include <cstdlib>
#include <map>
#include <sstream>
#include <string>
#include <unistd.h>
#include <vector>

#include "include/cef_app.h"
#include "include/cef_application_mac.h"
#include "include/cef_client.h"
#include "include/cef_request_context.h"
#include "include/cef_parser.h"
#include "include/wrapper/cef_library_loader.h"
#include "renderer_usage.h"
#include "automation.h"
#include "language.h"
#include "favicon.h"
#include "local_page.h"
#include "notification_switches.h"

// A transparent editing surface must let AppKit hit-test the live page below.
@interface HearthBrowserOverlay : NSView
@end
@implementation HearthBrowserOverlay
- (NSView*)hitTest:(NSPoint)point {
  return self.alphaValue == 0 ? nil : [super hitTest:point];
}
@end

// HearthRoundedPolygon closes corners into a path that curves through each
// vertex, cutting at most radius from every edge.
static NSBezierPath* HearthRoundedPolygon(const NSPoint* corners, int count, CGFloat radius) {
  auto toward = [radius](NSPoint from, NSPoint to) {
    CGFloat dx = to.x - from.x, dy = to.y - from.y, length = std::hypot(dx, dy);
    if (length == 0) return from;
    CGFloat t = std::min(radius, length / 2) / length;
    return NSMakePoint(from.x + dx * t, from.y + dy * t);
  };
  NSBezierPath* path = [NSBezierPath bezierPath];
  for (int i = 0; i < count; i++) {
    NSPoint vertex = corners[i];
    NSPoint before = toward(vertex, corners[(i + count - 1) % count]);
    NSPoint after = toward(vertex, corners[(i + 1) % count]);
    if (i == 0) {
      [path moveToPoint:before];
    } else {
      [path lineToPoint:before];
    }
    // Express the quadratic corner through vertex as a cubic curve.
    [path curveToPoint:after
         controlPoint1:NSMakePoint(before.x + 2 * (vertex.x - before.x) / 3, before.y + 2 * (vertex.y - before.y) / 3)
         controlPoint2:NSMakePoint(after.x + 2 * (vertex.x - after.x) / 3, after.y + 2 * (vertex.y - after.y) / 3)];
  }
  [path closePath];
  return path;
}

@interface HearthBrowserMarker : NSView
- (void)apply:(CefRefPtr<CefDictionaryValue>)value;
- (void)clear;
- (BOOL)hasPosition;
@end

@implementation HearthBrowserMarker {
  NSPoint from_;
  NSPoint target_;
  NSString* label_;
  NSColor* tint_;
  NSColor* ink_;
  NSFont* font_;
  NSTimer* timer_;
  NSTimeInterval started_;
  NSTimeInterval travel_;
  NSTimeInterval hold_;
  NSTimeInterval labelHold_;
  NSTimeInterval lastTick_;
  NSTimeInterval fade_;
  NSTimeInterval ripple_;
  BOOL reduced_;
  uint64_t sequence_;
  BOOL dismissed_;
}

- (BOOL)isFlipped { return YES; }
- (NSView*)hitTest:(NSPoint)point { return nil; }
- (BOOL)acceptsFirstResponder { return NO; }

- (NSPoint)positionAt:(NSTimeInterval)elapsed {
  double remaining = travel_ > 0 ? std::clamp(1.0 - elapsed / travel_, 0.0, 1.0) : 0;
  double weight = remaining * remaining * remaining;
  return NSMakePoint(target_.x + (from_.x - target_.x) * weight,
                     target_.y + (from_.y - target_.y) * weight);
}

- (void)clear {
  [timer_ invalidate];
  timer_ = nil;
  [self removeFromSuperview];
}

- (BOOL)hasPosition { return sequence_ != 0 && !self.hidden; }

- (double)opacityAt:(double)elapsed until:(double)deadline {
  if (elapsed < deadline) return 1;
  return fade_ > 0 ? std::max(0.0, 1 - (elapsed - deadline) / fade_) : 0;
}

- (BOOL)mouseNear:(NSPoint)tip {
  if (!self.window) return NO;
  NSPoint screen = NSEvent.mouseLocation;
  NSPoint mouse = [self convertPoint:[self.window convertPointFromScreen:screen] fromView:nil];
  return NSPointInRect(mouse, self.bounds) &&
      std::hypot(mouse.x - tip.x, mouse.y - tip.y) <= 36 &&
      [NSWindow windowNumberAtPoint:screen belowWindowWithWindowNumber:0] == self.window.windowNumber;
}

- (void)tick {
  [timer_ invalidate];
  timer_ = nil;
  double elapsed = NSProcessInfo.processInfo.systemUptime - started_;
  bool nearby = [self mouseNear:[self positionAt:elapsed]];
  if (nearby || elapsed >= hold_ + fade_) {
    dismissed_ = nearby;
    self.hidden = YES;
    return;
  }
  double labelEnd = travel_ + labelHold_;
  bool animated = elapsed < travel_ || (!reduced_ && elapsed < ripple_) ||
      (elapsed >= labelEnd && elapsed < labelEnd + fade_) || elapsed >= hold_;
  if (animated || lastTick_ < travel_ || lastTick_ < ripple_ || lastTick_ < 0 ||
      (lastTick_ < labelEnd + fade_ && elapsed >= labelEnd + fade_)) {
    [self setNeedsDisplay:YES];
  }
  lastTick_ = elapsed;
  double delay = animated ? 1.0 / 60 : 0.10;
  for (double deadline : {ripple_, labelEnd, hold_}) {
    if (elapsed < deadline) delay = std::min(delay, deadline - elapsed);
  }
  __weak HearthBrowserMarker* weakMarker = self;
  timer_ = [NSTimer timerWithTimeInterval:delay repeats:NO block:^(NSTimer*) { [weakMarker tick]; }];
  [NSRunLoop.mainRunLoop addTimer:timer_ forMode:NSRunLoopCommonModes];
}

- (void)apply:(CefRefPtr<CefDictionaryValue>)value {
  auto read = [](CefRefPtr<CefDictionaryValue> d, const char* key) {
    return d->GetType(key) == VTYPE_INT ? d->GetInt(key) : d->GetDouble(key);
  };
  auto color = [value](const char* key) {
    auto channels = value->GetList(key);
    if (!channels || channels->GetSize() != 3) return NSColor.controlAccentColor;
    return [NSColor colorWithSRGBRed:channels->GetInt(0)/255.0 green:channels->GetInt(1)/255.0
                               blue:channels->GetInt(2)/255.0 alpha:1];
  };
  uint64_t sequence = read(value, "sequence");
  if (sequence == sequence_ && dismissed_) return;
  double now = NSProcessInfo.processInfo.systemUptime;
  bool continuing = [self hasPosition];
  auto point = value->GetDictionary("point");
  NSPoint previous = continuing ? [self positionAt:now - started_] : NSMakePoint(NSMidX(self.bounds), NSMidY(self.bounds));
  target_ = point ? NSMakePoint(read(point, "x"), read(point, "y")) : previous;
  from_ = continuing ? previous : target_;
  sequence_ = sequence;
  dismissed_ = NO;
  started_ = now;
  lastTick_ = -1;
  travel_ = continuing ? read(value, "moveMS") / 1000 : 0;
  hold_ = read(value, "holdMS") / 1000;
  labelHold_ = read(value, "labelMS") / 1000;
  fade_ = read(value, "fadeMS") / 1000;
  ripple_ = read(value, "rippleMS") / 1000;
  reduced_ = value->GetBool("reduceMotion");
  tint_ = color("fill");
  ink_ = color("ink");
  label_ = [NSString stringWithUTF8String:value->GetString("label").ToString().c_str()] ?: @"";
  NSString* family = [NSString stringWithUTF8String:value->GetString("font").ToString().c_str()];
  CGFloat size = read(value, "fontSize");
  NSFont* font = family.length ? [NSFont fontWithName:family size:size] : nil;
  font_ = font ?: [NSFont systemFontOfSize:size weight:NSFontWeightRegular];
  self.hidden = NO;
  [self tick];
}

- (void)drawRect:(NSRect)dirty {
  double elapsed = NSProcessInfo.processInfo.systemUptime - started_;
  double opacity = [self opacityAt:elapsed until:hold_];
  [NSGraphicsContext saveGraphicsState];
  NSRectClip(self.bounds);
  NSPoint p = [self positionAt:elapsed];
  CGFloat width = NSWidth(self.bounds), height = NSHeight(self.bounds);
  p.x = std::clamp(p.x, 0.0, std::max(0.0, width - 1));
  p.y = std::clamp(p.y, 0.0, std::max(0.0, height - 1));
  CGFloat dx = p.x > width - 16 ? -1 : 1, dy = p.y > height - 17 ? -1 : 1;
  if (elapsed < ripple_) {
    double progress = elapsed / ripple_;
    CGFloat radius = reduced_ ? 10 : 4 + 16 * (1 - (1-progress)*(1-progress));
    CGFloat alpha = reduced_ ? 1 : 1-progress;
    NSBezierPath* ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(p.x-radius, p.y-radius, 2*radius, 2*radius)];
    [[tint_ colorWithAlphaComponent:alpha * opacity * .18] setFill];
    [ring fill];
    [[tint_ colorWithAlphaComponent:alpha * opacity] setStroke];
    ring.lineWidth = 2;
    [ring stroke];
  }
  NSPoint corners[] = {p, NSMakePoint(p.x+14*dx, p.y+8.5*dy), NSMakePoint(p.x+7*dx, p.y+10*dy), NSMakePoint(p.x+4*dx, p.y+15.5*dy)};
  NSBezierPath* cursor = HearthRoundedPolygon(corners, 4, 1.8);
  cursor.lineJoinStyle = NSLineJoinStyleRound;
  [[tint_ colorWithAlphaComponent:opacity] setFill];
  [cursor fill];
  [[NSColor.whiteColor colorWithAlphaComponent:opacity] setStroke];
  cursor.lineWidth = 1.4;
  [cursor stroke];
  double labelOpacity = [self opacityAt:elapsed until:travel_ + labelHold_];
  if (labelOpacity <= 0) {
    [NSGraphicsContext restoreGraphicsState];
    return;
  }
  NSDictionary* attrs = @{NSFontAttributeName: font_, NSForegroundColorAttributeName: [ink_ colorWithAlphaComponent:labelOpacity]};
  NSSize text = [label_ sizeWithAttributes:attrs];
  CGFloat labelWidth = std::min(text.width + 12, std::max(0.0, width - 8));
  CGFloat labelHeight = text.height + 6;
  CGFloat x = p.x + 16;
  if (x + labelWidth > width - 4) x = p.x - labelWidth - 10;
  x = std::clamp(x, 4.0, std::max(4.0, width - labelWidth - 4));
  CGFloat y = p.y + 11;
  if (y + labelHeight > height - 4) y = p.y - labelHeight - 8;
  y = std::clamp(y, 4.0, std::max(4.0, height - labelHeight - 4));
  NSRect labelRect = NSMakeRect(x, y, labelWidth, labelHeight);
  [[tint_ colorWithAlphaComponent:labelOpacity] setFill];
  [[NSBezierPath bezierPathWithRoundedRect:labelRect xRadius:6 yRadius:6] fill];
  NSRectClip(NSInsetRect(labelRect, 4, 0));
  [label_ drawAtPoint:NSMakePoint(x+6, y+3) withAttributes:attrs];
  [NSGraphicsContext restoreGraphicsState];
}
@end

namespace {

using Event = void (*)(uint64_t, int, const char*, int, int, int);
// These values extend the Go browser.EventKind ABI.
// Event kinds after the renderer-usage ones; they match browser.EventKind.
enum RendererUsageEvent { kFrameAttached = 13, kFrameIdentified, kFrameDetached, kGuestPointerDown, kGuestClosed, kAutomationReply, kAutomationEvent };
Event emit;
std::map<std::string, CefRefPtr<CefRequestContext>> profiles;
hearth::BrowserLanguage browser_language;
std::string profile_root;
CefScopedLibraryLoader library;
bool initialized = false;
bool using_test_keychain = false;
bool initialization_failed = false;
bool handling_event = false;
bool pumping = false;
bool pump_again = false;
NSUInteger open_browsers = 0;
NSTimer* pump_timer;
bool awaiting_drain = false;

void NotifyDrained() {
  if (awaiting_drain && open_browsers == 0 && !pumping) {
    awaiting_drain = false;
    emit(0, 0, "", 0, 0, 0);
  }
}

void SchedulePump(int64_t delay);
bool RouteGuestShortcut(NSEvent* event);
int GuestEditingShortcut(int key_code, int flags);
void NotifyGuestPointerDown(NSEvent* event);
void NoteGuestKeyDown(NSEvent* event);

void Pump() {
  if (!initialized) return;
  if (pumping) {
    pump_again = true;
    return;
  }
  pumping = true;
  CefDoMessageLoopWork();
  pumping = false;
  if (pump_again || !pump_timer) {
    SchedulePump(pump_again ? 0 : 33);
    pump_again = false;
  }
  NotifyDrained();
}

void SchedulePump(int64_t delay) {
  [pump_timer invalidate];
  pump_timer = nil;
  if (!initialized) return;
  pump_timer = [NSTimer timerWithTimeInterval:std::clamp<int64_t>(delay, 0, 33) / 1000.0
      repeats:NO block:^(NSTimer*) {
    pump_timer = nil;
    Pump();
  }];
  [[NSRunLoop mainRunLoop] addTimer:pump_timer forMode:NSRunLoopCommonModes];
}

class App final : public CefApp, public CefBrowserProcessHandler {
 public:
  explicit App(bool test_keychain) : test_keychain_(test_keychain) {}
  CefRefPtr<CefBrowserProcessHandler> GetBrowserProcessHandler() override { return this; }
  void OnBeforeCommandLineProcessing(const CefString& process, CefRefPtr<CefCommandLine> command) override {
    if (process.empty()) {
      DisableBrowserNotifications(command);
      // Hearth's updater replaces the app bundle only after this process exits.
      auto disabled_features = command->GetSwitchValue("disable-features").ToString();
      command->AppendSwitchWithValue("disable-features", disabled_features + ",MacAppCodeSignClone");
      if (test_keychain_) command->AppendSwitch("use-mock-keychain");
    }
  }
  void OnContextInitialized() override {
    browser_language.Apply(CefRequestContext::GetGlobalContext());
  }
  void OnScheduleMessagePumpWork(int64_t delay) override {
    CFRunLoopRef loop = CFRunLoopGetMain();
    CFRunLoopPerformBlock(loop, kCFRunLoopCommonModes, ^{ SchedulePump(delay); });
    CFRunLoopWakeUp(loop);
  }
 private:
  const bool test_keychain_;
  IMPLEMENT_REFCOUNTING(App);
};

// MyGo owns NSApplication. Provide the event handling selectors CEF expects
// while preserving AppKit's original event dispatch.
void InstallApplicationProtocol() {
  Class cls = object_getClass(NSApp);
  class_addMethod(cls, @selector(isHandlingSendEvent),
                  imp_implementationWithBlock(^BOOL(id) { return handling_event; }), "B@:");
  class_addMethod(cls, @selector(setHandlingSendEvent:),
                  imp_implementationWithBlock(^(id, BOOL value) { handling_event = value; }), "v@:B");
  class_addProtocol(cls, @protocol(CefAppProtocol));
  IMP original = class_getMethodImplementation(cls, @selector(sendEvent:));
  IMP wrapped = imp_implementationWithBlock(^(id self, NSEvent* event) {
    CefScopedSendingEvent scope;
    NotifyGuestPointerDown(event);
    NoteGuestKeyDown(event);
    if (RouteGuestShortcut(event)) return;
    reinterpret_cast<void (*)(id, SEL, NSEvent*)>(original)(self, @selector(sendEvent:), event);
  });
  class_replaceMethod(cls, @selector(sendEvent:), wrapped, "v@:@");
}

bool Website(const std::string& url) {
  if (url.size() > 16384) return false;
  NSURL* parsed = [NSURL URLWithString:[NSString stringWithUTF8String:url.c_str()]];
  NSString* scheme = parsed.scheme.lowercaseString;
  return parsed.host.length != 0 &&
      ([scheme isEqualToString:@"https"] || [scheme isEqualToString:@"http"]);
}

// A page is a website or a local HTML file. Chromium keeps websites from
// navigating to files; other local files never load as a page.
bool Allowed(const std::string& url) {
  return url == "about:blank" || Website(url) || LocalPage(url);
}

// A frame inside a page shows what the page chooses, but of the files on disk
// only what a page may be: an Agent can see all that the page shows.
bool AllowedInFrame(const std::string& url) {
  return !LocalFile(url) || LocalPage(url);
}

class Client;
std::map<NSView*, Client*> views;

class Client final : public CefClient,
                     public CefDisplayHandler,
                     public CefFrameHandler,
                     public CefLifeSpanHandler,
                     public CefLoadHandler,
                     public CefFindHandler,
                     public CefRequestHandler,
                     public CefResourceRequestHandler,
                     public CefContextMenuHandler,
                     public CefPermissionHandler,
                     public CefFocusHandler,
                     public CefKeyboardHandler,
                     public CefDownloadHandler {
 public:
  Client(uint64_t id, NSView* parent) : id_(id), parent_(parent) {}
  CefRefPtr<CefBrowser> browser;
  HearthBrowserOverlay* overlay = nil;
  bool closing = false;
  bool visible = true;
  int background_width = 0, background_height = 0;
  double zoom = 1;
  std::string pending_url;

  CefRefPtr<CefDisplayHandler> GetDisplayHandler() override { return this; }
  CefRefPtr<CefFrameHandler> GetFrameHandler() override { return this; }
  CefRefPtr<CefLifeSpanHandler> GetLifeSpanHandler() override { return this; }
  CefRefPtr<CefLoadHandler> GetLoadHandler() override { return this; }
  CefRefPtr<CefFindHandler> GetFindHandler() override { return this; }
  CefRefPtr<CefRequestHandler> GetRequestHandler() override { return this; }
  CefRefPtr<CefPermissionHandler> GetPermissionHandler() override { return this; }
  CefRefPtr<CefFocusHandler> GetFocusHandler() override { return this; }
  CefRefPtr<CefKeyboardHandler> GetKeyboardHandler() override { return this; }

  CefRefPtr<CefDownloadHandler> GetDownloadHandler() override { return this; }
  bool OnBeforeDownload(CefRefPtr<CefBrowser>, CefRefPtr<CefDownloadItem> item,
                        const CefString& name, CefRefPtr<CefBeforeDownloadCallback> callback) override {
    return automation.BeginDownload(item, name, callback, [this](const std::string& event) { Notify(kAutomationEvent, event); });
  }
  void OnDownloadUpdated(CefRefPtr<CefBrowser>, CefRefPtr<CefDownloadItem> item,
                         CefRefPtr<CefDownloadItemCallback> callback) override {
    automation.UpdateDownload(item, callback, [this](const std::string& event) { Notify(kAutomationEvent, event); });
  }

  hearth::Automation automation;
  HearthBrowserMarker* marker = nil;
  void Mark(const char* text) {
    if (!*text || !visible) {
      [marker clear];
      marker = nil;
      return;
    }
    auto value = CefParseJSON(text, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    if (!marker) {
      marker = [[HearthBrowserMarker alloc] initWithFrame:parent_.bounds];
      marker.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
      [marker setAccessibilityElement:NO];
      [parent_ addSubview:marker positioned:NSWindowAbove relativeTo:nil];
    }
    [marker apply:value->GetDictionary()];
  }


  void Notify(int kind, const CefString& text = {}, int a = 0, int b = 0, int c = 0) {
    if (emit) emit(id_, kind, text.ToString().c_str(), a, b, c);
  }

  void OnAfterCreated(CefRefPtr<CefBrowser> value) override {
    browser = value;
    if (closing || !automation.ConfigureNetwork(value)) {
      browser->GetHost()->CloseBrowser(true);
      return;
    }
    NSView* view = (__bridge NSView*)browser->GetHost()->GetWindowHandle();
    view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    UpdateSurface();
    views[parent_] = this;
    browser->GetHost()->SetAccessibilityState(STATE_ENABLED);
    browser->GetHost()->SetZoomLevel(std::log(zoom) / std::log(1.2));
    if (!pending_url.empty()) browser->GetMainFrame()->LoadURL(pending_url);
  }
  void UpdateSurface() {
    if (!browser) return;
    NSView* view = (__bridge NSView*)browser->GetHost()->GetWindowHandle();
    if (overlay) {
      view.frame = parent_.bounds;
      return;
    }
    const bool background = !visible && background_width > 0 && background_height > 0;
    view.frame = background ? NSMakeRect(0, 0, background_width, background_height) : parent_.bounds;
    view.alphaValue = background ? 0 : 1;
    view.hidden = !visible && !background;
  }

  bool DoClose(CefRefPtr<CefBrowser> value) override {
    // The default Alloy implementation asks the enclosing NSWindow to close.
    // Tear down just the child view after this callback returns. Its
    // destruction lets CEF finish closing the guest and invoke OnBeforeClose.
    NSView* view = (__bridge NSView*)value->GetHost()->GetWindowHandle();
    CFRunLoopRef loop = CFRunLoopGetMain();
    CFRunLoopPerformBlock(loop, kCFRunLoopCommonModes, ^{
      [view removeFromSuperview];
    });
    CFRunLoopWakeUp(loop);
    return true;
  }
  void OnBeforeClose(CefRefPtr<CefBrowser>) override {
    [overlay removeFromSuperview];
    for (const auto& entry : attached_frames_) Notify(kFrameDetached, entry.first);
    attached_frames_.clear();
    views.erase(parent_);
    Mark("");
    automation.Close();
    browser = nullptr;
    --open_browsers;
    if (!closing) Notify(7);
    NotifyDrained();
  }
  void OnLoadingStateChange(CefRefPtr<CefBrowser>, bool loading, bool back, bool forward) override {
    Notify(1, {}, loading, back, forward);
  }
  void OnAddressChange(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame, const CefString& url) override {
    if (frame->IsMain() && Allowed(url.ToString())) Notify(2, url);
  }
  void OnTitleChange(CefRefPtr<CefBrowser>, const CefString& title) override { Notify(3, title); }
  void OnFaviconURLChange(CefRefPtr<CefBrowser> browser, const std::vector<CefString>& urls) override {
    for (const auto& url : urls) {
      if (Website(url.ToString())) {
        Notify(4, url);
        browser->GetHost()->DownloadImage(url, true, 32, false,
            new FaviconDownload([](uint64_t id, const std::string& text) {
              if (emit) emit(id, 11, text.c_str(), 0, 0, 0);
            }, id_, browser, browser->GetMainFrame()->GetURL().ToString()));
        return;
      }
    }
  }
  void OnLoadStart(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame, TransitionType) override {
    if (frame->IsMain()) Notify(5);
  }
  void OnLoadError(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame, ErrorCode code,
                   const CefString& text, const CefString& url) override {
    if (frame->IsMain() && code != ERR_ABORTED) Notify(6, url, code);
  }
  void OnRenderProcessTerminated(CefRefPtr<CefBrowser>, TerminationStatus, int code,
                                 const CefString& text) override { Notify(7, text, code); }
  void OnFrameAttached(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame, bool) override {
    if (closing) return;
    const auto id = frame->GetIdentifier().ToString();
    const auto nonce = std::to_string(++renderer_usage_nonce_);
    attached_frames_[id] = {nonce, true};
    Notify(kFrameAttached, id);
    QueryRendererUsage(frame, id, nonce, 3, 250);
  }
  void RefreshRendererUsage() {
    if (closing || !browser) return;
    for (auto& [id, pending] : attached_frames_) {
      if (pending.nonce.empty() || pending.querying) continue;
      auto frame = browser->GetFrameByIdentifier(id);
      if (!frame || !frame->IsValid()) continue;
      pending.querying = true;
      QueryRendererUsage(frame, id, pending.nonce, 3, 250);
    }
  }
  void QueryRendererUsage(CefRefPtr<CefFrame> frame, const std::string& id, const std::string& nonce,
                          int retries, int delay_ms) {
    if (closing) return;
    const auto entry = attached_frames_.find(id);
    if (entry == attached_frames_.end() || entry->second.nonce != nonce) return;
    if (!frame->IsValid()) {
      entry->second.querying = false;
      return;
    }
    entry->second.querying = retries > 0;
    auto request = CefProcessMessage::Create(kRendererUsageRequest);
    request->GetArgumentList()->SetString(0, nonce);
    frame->SendProcessMessage(PID_RENDERER, request);
    // Keep one bounded burst in flight. A later resource poll can resume an
    // unanswered attachment without invalidating a reply still on its way.
    if (retries > 0) {
      CefRefPtr<Client> self(this);
      std::string frame_id = id;
      std::string pending_nonce = nonce;
      NSTimer* timer = [NSTimer timerWithTimeInterval:delay_ms / 1000.0
          repeats:NO block:^(NSTimer*) {
        self->QueryRendererUsage(frame, frame_id, pending_nonce, retries - 1, delay_ms * 2);
      }];
      [[NSRunLoop mainRunLoop] addTimer:timer forMode:NSRunLoopCommonModes];
    }
  }
  void OnFrameDetached(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame) override {
    ForgetRendererFrame(frame);
  }
  void OnFrameDestroyed(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame) override {
    ForgetRendererFrame(frame);
  }
  void ForgetRendererFrame(CefRefPtr<CefFrame> frame) {
    const auto id = frame->GetIdentifier().ToString();
    if (attached_frames_.erase(id)) Notify(kFrameDetached, id);
  }
  bool OnProcessMessageReceived(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame,
                                CefProcessId source, CefRefPtr<CefProcessMessage> message) override {
    if (source != PID_RENDERER || message->GetName() != kRendererUsageReply) return false;
    if (closing) return true;
    const auto id = frame->GetIdentifier().ToString();
    auto entry = attached_frames_.find(id);
    auto args = message->GetArgumentList();
    if (entry == attached_frames_.end() || args->GetSize() != 2 ||
        entry->second.nonce.empty() || args->GetString(0).ToString() != entry->second.nonce) return true;
    const int pid = args->GetInt(1);
    proc_bsdinfo info{};
    if (pid <= 0 || proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info)) != sizeof(info) ||
        info.pbi_ppid != getpid()) return true;
    const auto started = info.pbi_start_tvsec * 1000000 + info.pbi_start_tvusec;
    entry->second = {};
    Notify(kFrameIdentified, id + "\n" + std::to_string(started), pid);
    return true;
  }
  void OnFindResult(CefRefPtr<CefBrowser>, int, int count, const CefRect&,
                    int ordinal, bool final_update) override {
    Notify(8, {}, count, ordinal, final_update);
  }
  CefRefPtr<CefContextMenuHandler> GetContextMenuHandler() override { return this; }
  void OnBeforeContextMenu(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>,
                           CefRefPtr<CefContextMenuParams>,
                           CefRefPtr<CefMenuModel> model) override {
    browser_language.LocalizeMenu(model);
  }

  CefRefPtr<CefResourceRequestHandler> GetResourceRequestHandler(
      CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>, CefRefPtr<CefRequest>, bool,
      bool, const CefString&, bool&) override { return this; }

  CefResourceRequestHandler::ReturnValue OnBeforeResourceLoad(
      CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>, CefRefPtr<CefRequest> request,
      CefRefPtr<CefCallback>) override {
    return automation.AllowsResource(request->GetURL()) ? RV_CONTINUE : RV_CANCEL;
  }

  bool OnBeforeBrowse(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame,
                      CefRefPtr<CefRequest> request, bool, bool) override {
    const auto url = request->GetURL().ToString();
    return frame->IsMain() ? !Allowed(url) : !AllowedInFrame(url);
  }
  bool OnRequestMediaAccessPermission(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>,
      const CefString&, uint32_t, CefRefPtr<CefMediaAccessCallback> callback) override {
    callback->Cancel();
    return true;
  }
  bool OnShowPermissionPrompt(CefRefPtr<CefBrowser>, uint64_t, const CefString&,
      uint32_t, CefRefPtr<CefPermissionPromptCallback> callback) override {
    callback->Continue(CEF_PERMISSION_RESULT_DENY);
    return true;
  }
  bool OnBeforePopup(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>, int,
                     const CefString& url, const CefString&, WindowOpenDisposition disposition,
                     bool user_gesture, const CefPopupFeatures&, CefWindowInfo&,
                     CefRefPtr<CefClient>&, CefBrowserSettings&,
                     CefRefPtr<CefDictionaryValue>&, bool*) override {
    if (automation.CanOpenPopup() && user_gesture && Allowed(url.ToString()))
      Notify(9, url, disposition == CEF_WOD_NEW_BACKGROUND_TAB);
    return true;
  }
  void OnTakeFocus(CefRefPtr<CefBrowser>, bool next) override {
    Notify(12, {}, !next);
  }
  // Routes a host shortcut that is also a text editing key, once the page has
  // left it unhandled. RouteGuestShortcut routes the other shortcuts earlier.
  bool OnKeyEvent(CefRefPtr<CefBrowser>, const CefKeyEvent& event, CefEventHandle source) override {
    // An event without a source is the Agent's, not the user's.
    if (!source || event.focus_on_editable_field ||
        (event.type != KEYEVENT_RAWKEYDOWN && event.type != KEYEVENT_KEYDOWN)) return false;
    const int flags = ((event.modifiers & EVENTFLAG_COMMAND_DOWN) ? 1 : 0) | ((event.modifiers & EVENTFLAG_ALT_DOWN) ? 2 : 0) |
                      ((event.modifiers & EVENTFLAG_SHIFT_DOWN) ? 4 : 0) | ((event.modifiers & EVENTFLAG_CONTROL_DOWN) ? 8 : 0);
    const int command = GuestEditingShortcut(event.native_key_code, flags);
    if (command < 0) return false;
    Notify(10, {}, command, (event.modifiers & EVENTFLAG_IS_REPEAT) ? 1 : 0);
    return true;
  }

 private:
  struct RendererQuery {
    std::string nonce;
    bool querying = false;
  };
  uint64_t renderer_usage_nonce_ = 0;
  std::map<std::string, RendererQuery> attached_frames_;
  uint64_t id_;
  NSView* parent_;
  IMPLEMENT_REFCOUNTING(Client);
};

// GuestShortcut is one host command binding: a logical character of the
// keyboard layout, or a virtual key code for non-character keys, with the
// exact Command/Option/Shift/Control state, routed to Go as `command`.
struct GuestShortcut {
  unichar character = 0;
  int key_code = -1;
  int flags = 0;  // 1 Command, 2 Option, 4 Shift, 8 Control
  int command = 0;
};
std::vector<GuestShortcut> guest_shortcuts;

int GuestFlags(NSEventModifierFlags flags) {
  return ((flags & NSEventModifierFlagCommand) ? 1 : 0) | ((flags & NSEventModifierFlagOption) ? 2 : 0) |
         ((flags & NSEventModifierFlagShift) ? 4 : 0) | ((flags & NSEventModifierFlagControl) ? 8 : 0);
}

// GuestEditingKey reports a key that moves the caret or deletes in a text
// field, such as Command-Left. The page gets it before the host does.
bool GuestEditingKey(int key_code) {
  switch (key_code) {
    case 0x7B: case 0x7C: case 0x7D: case 0x7E:  // arrows
    case 0x33: case 0x75:                        // Backspace, Delete
    case 0x73: case 0x77:                        // Home, End
      return true;
  }
  return false;
}

// GuestEditingShortcut returns the host command bound to an editing key, or -1.
int GuestEditingShortcut(int key_code, int flags) {
  if (!GuestEditingKey(key_code)) return -1;
  for (const auto& entry : guest_shortcuts) {
    if (entry.key_code == key_code && entry.flags == flags) return entry.command;
  }
  return -1;
}

// GuestForView returns the guest whose parent view contains view, or null.
Client* GuestForView(NSView* view) {
  for (; view; view = view.superview) {
    auto entry = views.find(view);
    if (entry != views.end()) return entry->second;
  }
  return nullptr;
}

// The page's Chromium view takes its own presses, so the host never sees a
// press outside its open menus. Report presses on a guest so it can close them.
void NotifyGuestPointerDown(NSEvent* event) {
  if (views.empty()) return;
  if (event.type != NSEventTypeLeftMouseDown && event.type != NSEventTypeRightMouseDown &&
      event.type != NSEventTypeOtherMouseDown) return;
  NSView* content = event.window.contentView;
  if (!content) return;
  NSPoint point = [content.superview ?: content convertPoint:event.locationInWindow fromView:nil];
  if (Client* guest = GuestForView([content hitTest:point])) {
    guest->automation.NoteUserInput();
    guest->Notify(kGuestPointerDown);
  }
}

// A key the user types into a page is the user's gesture, not the Agent's.
void NoteGuestKeyDown(NSEvent* event) {
  if (event.type != NSEventTypeKeyDown || views.empty()) return;
  NSResponder* responder = (event.window ?: NSApp.keyWindow).firstResponder;
  if (![responder isKindOfClass:NSView.class]) return;
  if (Client* guest = GuestForView((NSView*)responder)) guest->automation.NoteUserInput();
}

// AppKit resolves key equivalents before the Chromium view handles keyDown:.
// Route the host's current bindings while the guest owns the first responder;
// everything else, including plain typing, stays with the page. Text editing
// keys go to the page first (see Client::OnKeyEvent).
bool RouteGuestShortcut(NSEvent* event) {
  if (event.type != NSEventTypeKeyDown || views.empty() || guest_shortcuts.empty()) return false;
  int flags = GuestFlags(event.modifierFlags);
  if (!(flags & (1 | 2 | 8)) || GuestEditingKey(event.keyCode)) return false;
  // Use the layout's character without modifiers to match shortcuts.
  NSString* plain = [event charactersByApplyingModifiers:0].lowercaseString;
  unichar character = plain.length == 1 ? [plain characterAtIndex:0] : 0;
  const GuestShortcut* match = nullptr;
  for (const auto& entry : guest_shortcuts) {
    if (entry.flags != flags) continue;
    if ((entry.key_code >= 0 && entry.key_code == event.keyCode) ||
        (entry.key_code < 0 && entry.character != 0 && entry.character == character)) {
      match = &entry;
      break;
    }
  }
  if (!match) return false;
  NSResponder* responder = (event.window ?: NSApp.keyWindow).firstResponder;
  if (![responder isKindOfClass:NSView.class]) return false;
  Client* guest = GuestForView((NSView*)responder);
  if (!guest) return false;
  guest->Notify(10, {}, match->command, event.isARepeat ? 1 : 0);
  return true;
}

}  // namespace

extern "C" {

static int InitializeWithKeychain(const char* root, const char* locale, const char* accept_languages, bool test_keychain, Event callback) {
  if (initialized) {
    // CEF owns one encryption backend for the lifetime of the process.
    if (using_test_keychain != test_keychain || (test_keychain && profile_root != root)) return -1;
    return 1;
  }
  if (initialization_failed) return -1;
  if (!library.LoadInMain()) return 0;
  InstallApplicationProtocol();
  profile_root = root;
  browser_language.locale = locale;
  browser_language.accept = accept_languages;
  CefSettings settings;
  CefString(&settings.locale) = browser_language.locale;
  CefString(&settings.accept_language_list) = browser_language.accept;
  settings.external_message_pump = true;
  NSString* helper = [NSBundle.mainBundle.privateFrameworksPath
      stringByAppendingPathComponent:@"hearth Helper.app/Contents/MacOS/hearth Helper"];
  CefString(&settings.browser_subprocess_path) = helper.UTF8String;
  CefString(&settings.root_cache_path) = profile_root;
  CefString(&settings.cache_path) = profile_root + "/default";
  CefString(&settings.log_file) = profile_root + "/cef.log";
  // Keep encrypted cookie keys separate from Chromium and other CEF apps.
  NSString* identifier = NSBundle.mainBundle.bundleIdentifier;
  // Give test profiles a separate service even on a framework that ignores the mock switch.
  CefString(&settings.keychain_service_name) = test_keychain
      ? "dev.ifhearth.browser-tests.safe-storage"
      : [identifier stringByAppendingString:@".browser.safe-storage"].UTF8String;
  CefString(&settings.keychain_account_name) = "Hearth";
  settings.persist_session_cookies = true;
  settings.log_severity = LOGSEVERITY_ERROR;
  const char* argv[] = {"hearth"};
  if (!CefInitialize(CefMainArgs(1, const_cast<char**>(argv)), settings, new App(test_keychain), nullptr)) {
    // CEF forbids further framework calls after initialization fails.
    initialization_failed = true;
    return -1;
  }
  emit = callback;
  using_test_keychain = test_keychain;
  initialized = true;
  SchedulePump(0);
  return 1;
}

int hearth_cef_init_test_profile(const char* root, const char* locale, const char* accept_languages, Event callback) {
  return InitializeWithKeychain(root, locale, accept_languages, true, callback);
}

int hearth_cef_init_localized(const char* root, const char* locale, const char* accept_languages, Event callback) {
  return InitializeWithKeychain(root, locale, accept_languages, false, callback);
}

// Keep the unlocalized entry point available during bundle replacement.
int hearth_cef_init(const char* root, Event callback) {
  return hearth_cef_init_localized(root, "en-US", "en-US,en", callback);
}

void hearth_cef_set_language(const char* language) {
  if (initialized) browser_language.Update(language, profiles);
}

uintptr_t hearth_cef_create(uint64_t id, uintptr_t parent, const char* profile, const char* url) {
  CefWindowInfo info;
  info.runtime_style = CEF_RUNTIME_STYLE_ALLOY;
  NSView* container = (__bridge NSView*)reinterpret_cast<void*>(parent);
  info.SetAsChild(reinterpret_cast<void*>(parent), CefRect(0, 0, 1, 1));
  CefBrowserSettings settings;
  CefString(&settings.standard_font_family) = "Arial";
  auto& context = profiles[profile];
  if (!context) {
    if (std::string(profile) == "default") {
      context = CefRequestContext::GetGlobalContext();
    } else {
      CefRequestContextSettings options;
      // A request context with no cache path keeps Chromium storage in memory.
      if (std::string(profile).rfind("private-", 0) != 0) {
        CefString(&options.cache_path) = profile_root + "/" + hearth::StorageProfile(profile);
        options.persist_session_cookies = true;
      }
      CefString(&options.accept_language_list) = browser_language.accept;
      context = CefRequestContext::CreateContext(
          options, new hearth::LanguageContextHandler(browser_language));
    }
  }
  CefRefPtr<Client> client = new Client(id, container);
  client->automation.PrepareProfile(profile);
  if (!CefBrowserHost::CreateBrowser(info, client, Allowed(url) ? url : "about:blank",
                                     settings, nullptr, context)) return 0;
  ++open_browsers;
  client->AddRef();
  return reinterpret_cast<uintptr_t>(client.get());
}

// Both guests remain inside one embedded view. AppKit switches a child
// layer without changing the host's Chromium cutout or its input region.
uintptr_t hearth_cef_create_overlay(uint64_t id, uintptr_t parent, const char* profile, const char* url) {
  NSView* host = (__bridge NSView*)reinterpret_cast<void*>(parent);
  auto overlay = [[HearthBrowserOverlay alloc] initWithFrame:host.bounds];
  overlay.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
  overlay.wantsLayer = YES;
  overlay.alphaValue = 0;
  [host addSubview:overlay positioned:NSWindowAbove relativeTo:nil];
  auto handle = hearth_cef_create(id, reinterpret_cast<uintptr_t>((__bridge void*)overlay), profile, url);
  if (!handle) {
    [overlay removeFromSuperview];
    return 0;
  }
  auto* client = reinterpret_cast<Client*>(handle);
  client->overlay = overlay;
  client->visible = false;
  return handle;
}

void hearth_cef_release_private_profile(const char* profile) {
  hearth::ReleasePrivateProfile(profiles, profile);
}

int hearth_cef_has_pointer(uintptr_t value) {
  auto* client = reinterpret_cast<Client*>(value);
  return client->visible && [client->marker hasPosition];
}

void hearth_cef_command(uintptr_t value, int command, const char* text, double number) {
  auto* client = reinterpret_cast<Client*>(value);
  auto browser = client->browser;
  if (command == 6) client->zoom = number;
  if (command == 11) {
    client->visible = number != 0;
    if (!client->visible) client->Mark("");
    if (client->overlay) {
      client->overlay.alphaValue = client->visible ? 1 : 0;
      return;
    }
  }
  if (command == 13 || command == 17) {
    client->automation.Send(browser, text, [client](int id, bool success, const std::string& result) {
      client->Notify(kAutomationReply, result, id, success);
    }, [client](const std::string& event) { client->Notify(kAutomationEvent, event); });
    // Viewport updates may follow an AppKit surface resize. Wake CEF to
    // process the renderer acknowledgement even when the window is idle.
    if (command == 17) SchedulePump(0);
    return;
  }
  if (command == 14) {
    client->automation.SetEpoch(static_cast<int>(number));
    return;
  }
  if (command == 15) { client->Mark(text); return; }
  if (command == 16) { client->automation.RestrictToHost(); return; }
  if (command == 18) {
    std::istringstream dimensions(text);
    dimensions >> client->background_width >> client->background_height;
    client->UpdateSurface();
    SchedulePump(0);
    return;
  }
  if (!browser) {
    if (command == 1 && Allowed(text)) client->pending_url = text;
    return;
  }
  auto host = browser->GetHost();
  switch (command) {
    case 1: if (Allowed(text)) browser->GetMainFrame()->LoadURL(text); break;
    case 2: browser->GoBack(); break;
    case 3: browser->GoForward(); break;
    case 4: browser->Reload(); break;
    case 5: browser->StopLoad(); break;
    case 6:
      host->SetZoomLevel(std::log(number) / std::log(1.2));
      SchedulePump(0);
      break;
    case 7: host->Find(text, number >= 0, false, number != 0); break;
    case 8: host->StopFinding(true); break;
    case 9: host->SetFocus(true); break;
    case 10: browser->ReloadIgnoreCache(); break;
    case 11: {
      NSView* view = (__bridge NSView*)host->GetWindowHandle();
      client->UpdateSurface();
      if (client->visible) {
        [view setNeedsDisplay:YES];
        host->NotifyScreenInfoChanged();
      }
      break;
    }
    case 12: client->RefreshRendererUsage(); break;
  }
}

// hearth_cef_set_shortcuts replaces the guest routing table. Each line is
// "c<codepoint>|k<keycode> <flags> <command>"; an empty spec routes nothing.
void hearth_cef_set_shortcuts(const char* spec) {
  guest_shortcuts.clear();
  std::istringstream lines(spec ? spec : "");
  std::string line;
  while (std::getline(lines, line)) {
    std::istringstream fields(line);
    std::string key;
    GuestShortcut entry;
    if (!(fields >> key >> entry.flags >> entry.command) || key.size() < 2) continue;
    long value = std::strtol(key.c_str() + 1, nullptr, 10);
    if (key[0] == 'k') entry.key_code = static_cast<int>(value);
    else if (key[0] == 'c') entry.character = static_cast<unichar>(value);
    else continue;
    guest_shortcuts.push_back(entry);
  }
}

void hearth_cef_close(uintptr_t value) {
  auto* client = reinterpret_cast<Client*>(value);
  client->closing = true;
  [client->overlay removeFromSuperview];
  if (client->browser) client->browser->GetHost()->CloseBrowser(true);
  client->Release();
}

int hearth_cef_await_drain() {
  awaiting_drain = open_browsers != 0 || pumping;
  return !awaiting_drain;
}

void hearth_cef_shutdown() {
  if (!initialized || open_browsers != 0 || pumping) return;
  initialized = false;
  [pump_timer invalidate];
  pump_timer = nil;
  emit = nullptr;
  profiles.clear();
  CefShutdown();
}

}  // extern "C"
