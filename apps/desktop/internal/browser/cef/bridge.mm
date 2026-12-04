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
#include "notification_switches.h"

// A transparent editing surface must let AppKit hit-test the live page below.
@interface HearthBrowserOverlay : NSView
@end
@implementation HearthBrowserOverlay
- (NSView*)hitTest:(NSPoint)point {
  return self.alphaValue == 0 ? nil : [super hitTest:point];
}
@end

@interface HearthBrowserMarker : NSView
@property NSPoint target;
@property NSSize targetSize;
@property NSColor* tint;
@property BOOL typing;
@end

@implementation HearthBrowserMarker
- (BOOL)isFlipped { return YES; }
- (NSView*)hitTest:(NSPoint)point { return nil; }
- (BOOL)acceptsFirstResponder { return NO; }
- (void)drawRect:(NSRect)dirty {
  [NSGraphicsContext saveGraphicsState];
  NSRectClip(self.bounds);
  NSPoint p = self.target;
  if (self.typing) {
    NSSize size = self.targetSize;
    NSRect rect = NSMakeRect(p.x-size.width/2, p.y-size.height/2, size.width, size.height);
    NSBezierPath* outline = [NSBezierPath bezierPathWithRoundedRect:rect xRadius:4 yRadius:4];
    [self.tint setStroke];
    outline.lineWidth = 2;
    [outline stroke];
  } else {
    NSBezierPath* ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(p.x-12, p.y-12, 24, 24)];
    [self.tint setStroke];
    ring.lineWidth = 2;
    [ring stroke];
  }
  NSBezierPath* cursor = [NSBezierPath bezierPath];
  [cursor moveToPoint:p];
  [cursor lineToPoint:NSMakePoint(p.x+3, p.y+17)];
  [cursor lineToPoint:NSMakePoint(p.x+7, p.y+11)];
  [cursor lineToPoint:NSMakePoint(p.x+15, p.y+11)];
  [cursor closePath];
  [self.tint setFill];
  [cursor fill];
  [NSColor.whiteColor setStroke];
  cursor.lineWidth = 1.2;
  [cursor stroke];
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
void NotifyGuestPointerDown(NSEvent* event);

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
    if (RouteGuestShortcut(event)) return;
    reinterpret_cast<void (*)(id, SEL, NSEvent*)>(original)(self, @selector(sendEvent:), event);
  });
  class_replaceMethod(cls, @selector(sendEvent:), wrapped, "v@:@");
}

bool Allowed(const std::string& url) {
  if (url.size() > 16384) return false;
  NSURL* parsed = [NSURL URLWithString:[NSString stringWithUTF8String:url.c_str()]];
  NSString* scheme = parsed.scheme.lowercaseString;
  return url == "about:blank" || (parsed.host.length != 0 &&
      ([scheme isEqualToString:@"https"] || [scheme isEqualToString:@"http"]));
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
    return automation.BeginDownload(item, name, callback);
  }
  void OnDownloadUpdated(CefRefPtr<CefBrowser>, CefRefPtr<CefDownloadItem> item,
                         CefRefPtr<CefDownloadItemCallback> callback) override {
    automation.UpdateDownload(item, callback, [this](const std::string& event) { Notify(kAutomationEvent, event); });
  }

  hearth::Automation automation;
  HearthBrowserMarker* marker = nil;
  void Mark(const char* text) {
    [marker removeFromSuperview];
    marker = nil;
    if (!*text || !visible) return;
    auto value = CefParseJSON(text, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    auto d = value->GetDictionary();
    auto number = [d](const char* key) {
      return d->GetType(key) == VTYPE_INT ? d->GetInt(key) : d->GetDouble(key);
    };
    auto view = [[HearthBrowserMarker alloc] initWithFrame:parent_.bounds];
    view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    view.target = NSMakePoint(number("x"), number("y"));
    view.targetSize = NSMakeSize(number("w"), number("h"));
    view.typing = d->GetBool("typing");
    view.tint = [NSColor colorWithSRGBRed:number("r")/255 green:number("g")/255 blue:number("b")/255 alpha:1];
    [view setAccessibilityElement:NO];
    [parent_ addSubview:view positioned:NSWindowAbove relativeTo:nil];
    marker = view;
    if (!d->GetBool("reduceMotion")) {
      [NSAnimationContext runAnimationGroup:^(NSAnimationContext* context) {
        context.duration = 0.45;
        view.animator.alphaValue = 0;
      } completionHandler:^{ [view removeFromSuperview]; }];
    } else {
      dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 450*NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        [view removeFromSuperview];
      });
    }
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
      if (Allowed(url.ToString()) && url != "about:blank") {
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
    return frame->IsMain() && !Allowed(request->GetURL().ToString());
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
                     const CefString& url, const CefString&, WindowOpenDisposition,
                     bool user_gesture, const CefPopupFeatures&, CefWindowInfo&,
                     CefRefPtr<CefClient>&, CefBrowserSettings&,
                     CefRefPtr<CefDictionaryValue>&, bool*) override {
    if (automation.CanOpenExternalPopup() && user_gesture && Allowed(url.ToString())) Notify(9, url);
    return true;
  }
  void OnTakeFocus(CefRefPtr<CefBrowser>, bool next) override {
    Notify(12, {}, !next);
  }
  bool OnPreKeyEvent(CefRefPtr<CefBrowser>, const CefKeyEvent& event,
                     CefEventHandle, bool*) override {
    if (event.type != KEYEVENT_RAWKEYDOWN && event.type != KEYEVENT_KEYDOWN) return false;
    if ((event.modifiers & (EVENTFLAG_COMMAND_DOWN | EVENTFLAG_CONTROL_DOWN |
                            EVENTFLAG_ALT_DOWN | EVENTFLAG_SHIFT_DOWN)) == EVENTFLAG_ALT_DOWN &&
        (event.windows_key_code == 0x25 || event.windows_key_code == 0x27)) {
      Notify(10, {}, event.windows_key_code);
      return true;
    }
    if (!(event.modifiers & EVENTFLAG_COMMAND_DOWN) ||
        (event.modifiers & (EVENTFLAG_CONTROL_DOWN | EVENTFLAG_ALT_DOWN))) return false;
    bool shift = event.modifiers & EVENTFLAG_SHIFT_DOWN;
    if (shift && event.windows_key_code != 'R' && event.windows_key_code != 0xBB &&
        event.windows_key_code != 'A' && event.windows_key_code != 'T' &&
        event.windows_key_code != 'B') return false;
    switch (event.windows_key_code) {
      case 'L': case 'F': case 'R': case 0xBB: case 0xBD: case '0':
      case 'W':
        Notify(10, {}, event.windows_key_code, shift);
        return true;
      case 'A': case 'T': case 'B':
        if (shift) Notify(10, {}, event.windows_key_code, shift);
        return shift;
    }
    return false;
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
  if (Client* guest = GuestForView([content hitTest:point])) guest->Notify(kGuestPointerDown);
}

// AppKit resolves key equivalents before the Chromium view handles keyDown:.
// Route the host's current bindings while the guest owns the first responder;
// everything else, including plain typing, stays with the page.
bool RouteGuestShortcut(NSEvent* event) {
  if (event.type != NSEventTypeKeyDown || views.empty() || guest_shortcuts.empty()) return false;
  int flags = GuestFlags(event.modifierFlags);
  if (!(flags & (1 | 2 | 8))) return false;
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
        CefString(&options.cache_path) = profile_root + "/" + profile;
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
  if (std::string(profile).rfind("private-", 0) == 0) profiles.erase(profile);
}

void hearth_cef_command(uintptr_t value, int command, const char* text, double number) {
  auto* client = reinterpret_cast<Client*>(value);
  auto browser = client->browser;
  if (command == 6) client->zoom = number;
  if (command == 11) {
    client->visible = number != 0;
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
  if (command == 16) { client->automation.SetNetwork(static_cast<int>(number)); return; }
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
