// The sandbox bootstrap owns the Windows entry point. On Linux the same
// executable re-enters CefExecuteProcess for Chromium child processes.
#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <map>
#include <sstream>
#include <thread>
#include <utility>
#include <vector>

#include "favicon.h"
#include "local_page.h"
#include "notification_switches.h"
#include "renderer_usage.h"
#include "automation.h"
#include "language.h"
#include "include/base/cef_bind.h"
#include "include/base/cef_callback.h"
#include "include/base/cef_compiler_specific.h"
#include "include/cef_app.h"
#include "include/cef_client.h"
#include "include/cef_parser.h"
#include "include/wrapper/cef_closure_task.h"

#if defined(OS_WIN)
#include <fcntl.h>
#include <io.h>

#include "include/cef_sandbox_win.h"
#include "include/cef_version_info.h"
#endif

namespace {
// These values are shared with browser.go and cef_portable.go.
enum Command {
  kNavigate = 1,
  kBack = 2,
  kForward = 3,
  kReload = 4,
  kStop = 5,
  kZoom = 6,
  kFind = 7,
  kStopFind = 8,
  kFocus = 9,
  kHardReload = 10,
  kVisible = 11,
  kRefreshRendererUsage = 12,
  kAutomation = 13,
  kAutomationEpoch = 14,
  kRestrictToHost = 16,
  kViewport = 17,
  kBackgroundSurface = 18,
  kAnswerDialog = 19,
  kOpen = 20,
  kClose = 21,
  kReleasePrivate = 22,
  kResize = 23,
  kMouseDown = 24,
  kMouseUp = 25,
  kMouseMove = 26,
  kMouseWheel = 27,
  kKeyDown = 28,
  kKeyUp = 29,
  kText = 30,
  kEdit = 31,
  kViewFocus = 32,
  kSetBrowserLanguage = 33,
  kCompose = 34
};
enum Event {
  kLoading = 1,
  kAddress = 2,
  kTitle = 3,
  kFavicon = 4,
  kLoadStart = 5,
  kLoadError = 6,
  kCrash = 7,
  kFindResult = 8,
  kPopup = 9,
  kTabOut = 12,
  kFrameAttached,
  kFrameIdentified,
  kFrameDetached,
  kAutomationReply = 18,
  kAutomationEvent = 19,
  kDialog = 20,
  kPaint = 100,
  kClosed = 101,
  kPopupPosition = 102,
  kPopupPaint = 103,
  kPopupHide = 104,
  kComposition = 105
};
using Dict = CefRefPtr<CefDictionaryValue>;
constexpr char kRendererSwitch[] = "hearth-renderer";
std::string root;
FILE* commands = stdin;
FILE* events = stdout;
bool stopping = false;
std::map<std::string, CefRefPtr<CefRequestContext>> profiles;
hearth::BrowserLanguage browser_language;

// stdout is a private pipe to Hearth. Frames and events are emitted on the
// CEF UI thread in order. No IPC endpoint is exposed to web content.
void emit(int id, int kind, int a = 0, int b = 0, int c = 0,
          const void* bytes = nullptr, size_t size = 0) {
  uint32_t header[] = {uint32_t(id), uint32_t(kind), uint32_t(a),
                       uint32_t(b),  uint32_t(c),    uint32_t(size)};
  if (fwrite(header, sizeof(header), 1, events) != 1 ||
      (size && fwrite(bytes, 1, size, events) != size) || fflush(events))
    std::_Exit(1);
}
bool website(const std::string& url) {
  CefURLParts p;
  if (!CefParseURL(url, p) || CefString(&p.host).empty()) return false;
  auto scheme = CefString(&p.scheme).ToString();
  return scheme == "https" || scheme == "http";
}
// A page is a website or a local HTML file. Chromium keeps websites from
// navigating to files; other local files never load as a page.
bool allowed(const std::string& url) {
  return url == "about:blank" || website(url) || LocalPage(url);
}
// A frame inside a page shows what the page chooses, but of the files on disk
// only what a page may be: an Agent can see all that the page shows.
bool allowed_in_frame(const std::string& url) {
  return !LocalFile(url) || LocalPage(url);
}

class Page;
std::map<int, CefRefPtr<Page>> pages;
void dispatch(Dict d);

class Page final : public CefClient,
                   public CefRenderHandler,
                   public CefFrameHandler,
                   public CefFocusHandler,
                   public CefLoadHandler,
                   public CefDisplayHandler,
                   public CefRequestHandler,
                   public CefResourceRequestHandler,
                   public CefContextMenuHandler,
                   public CefPermissionHandler,
                   public CefLifeSpanHandler,
                   public CefFindHandler,
                   public CefJSDialogHandler,
                   public CefDownloadHandler {
 public:
  explicit Page(int id) : id(id) {}
  int id, width = 1, height = 1;
  // How many device pixels one unit of width and height is drawn with.
  double scale = 1;
  // Whether an input method has uncommitted text in the page.
  bool composing = false;
  bool visible = true, background_surface = false;
  bool closing = false;
  CefRefPtr<CefBrowser> browser;
  // Commands sent before the page can take them, in order.
  bool ready = false;
  std::vector<Dict> waiting;
  void Ready() {
    ready = true;
    if (closing && browser) browser->GetHost()->CloseBrowser(true);
    for (auto& command : std::exchange(waiting, {})) dispatch(command);
  }
  CefRefPtr<CefFrameHandler> GetFrameHandler() override { return this; }
  CefRefPtr<CefFocusHandler> GetFocusHandler() override { return this; }
  void OnTakeFocus(CefRefPtr<CefBrowser>, bool next) override {
    if (!closing) emit(id, kTabOut, !next);
  }
  hearth::Automation automation;

  CefRefPtr<CefRenderHandler> GetRenderHandler() override { return this; }
  CefRefPtr<CefLoadHandler> GetLoadHandler() override { return this; }
  CefRefPtr<CefDisplayHandler> GetDisplayHandler() override { return this; }
  CefRefPtr<CefRequestHandler> GetRequestHandler() override { return this; }
  CefRefPtr<CefPermissionHandler> GetPermissionHandler() override {
    return this;
  }
  CefRefPtr<CefLifeSpanHandler> GetLifeSpanHandler() override { return this; }
  CefRefPtr<CefFindHandler> GetFindHandler() override { return this; }
  CefRefPtr<CefDownloadHandler> GetDownloadHandler() override { return this; }
  CefRefPtr<CefJSDialogHandler> GetJSDialogHandler() override { return this; }
  // An off-screen page has no native window for Chromium's own dialogs, which
  // then cancel themselves. Hearth draws them instead.
  bool OnJSDialog(CefRefPtr<CefBrowser>, const CefString& origin, JSDialogType type,
                  const CefString& message, const CefString& value,
                  CefRefPtr<CefJSDialogCallback> callback, bool&) override {
    ShowDialog(type == JSDIALOGTYPE_ALERT     ? "alert"
               : type == JSDIALOGTYPE_CONFIRM ? "confirm"
                                              : "prompt",
               origin, message, value, callback);
    return true;
  }
  bool OnBeforeUnloadDialog(CefRefPtr<CefBrowser>, const CefString&, bool,
                            CefRefPtr<CefJSDialogCallback> callback) override {
    ShowDialog("beforeunload", "", "", "", callback);
    return true;
  }
  void OnResetDialogState(CefRefPtr<CefBrowser>) override { DialogClosed(); }
  // The page answered or dropped its dialog without Hearth, such as when the
  // Agent handled it or the page navigated.
  void DialogClosed() {
    if (std::exchange(dialog_, nullptr)) emit(id, kDialog);
  }
  // Answers the dialog the user saw, never one that has replaced it.
  void AnswerDialog(const std::string& json) {
    auto value = CefParseJSON(json, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    auto answer = value->GetDictionary();
    if (!dialog_ || answer->GetInt("id") != dialog_id_) return;
    std::exchange(dialog_, nullptr)
        ->Continue(answer->GetBool("accept"), answer->GetString("text"));
  }
  bool OnBeforeDownload(CefRefPtr<CefBrowser>, CefRefPtr<CefDownloadItem> item,
                        const CefString& name, CefRefPtr<CefBeforeDownloadCallback> callback) override {
    return automation.BeginDownload(item, name, callback, [this](const std::string& event) { text(kAutomationEvent, event); });
  }
  void OnDownloadUpdated(CefRefPtr<CefBrowser>, CefRefPtr<CefDownloadItem> item,
                         CefRefPtr<CefDownloadItemCallback> callback) override {
    automation.UpdateDownload(item, callback, [this](const std::string& event) { text(kAutomationEvent, event); });
  }
  void GetViewRect(CefRefPtr<CefBrowser>, CefRect& r) override {
    r = CefRect(0, 0, width, height);
  }
  // Without a scale here Chromium draws every page at one pixel per unit.
  bool GetScreenInfo(CefRefPtr<CefBrowser>, CefScreenInfo& info) override {
    const CefRect view(0, 0, width, height);
    info.Set(static_cast<float>(scale), 24, 8, false, view, view);
    return true;
  }
  // Tells Hearth where the composed text is, so that the input method's
  // window opens beside it. The bounds are in the units of GetViewRect.
  void OnImeCompositionRangeChanged(CefRefPtr<CefBrowser>, const CefRange&,
                                    const RectList& bounds) override {
    if (closing || bounds.empty()) return;
    const auto& first = bounds.front();
    emit(id, kComposition, first.x, first.y, first.height);
  }
  void OnPaint(CefRefPtr<CefBrowser>, PaintElementType type, const RectList&,
               const void* pixels, int w, int h) override {
    // Background CDP captures still use this surface without a MyGo consumer.
    if (!closing && visible && w > 0 && h > 0 && w <= 8192 && h <= 8192 &&
        int64_t(w) * h <= 16777216)
      emit(id, type == PET_VIEW ? kPaint : kPopupPaint, w, h, 0, pixels,
           size_t(w) * h * 4);
  }
  void OnPopupShow(CefRefPtr<CefBrowser>, bool show) override {
    if (!show) emit(id, kPopupHide);
  }
  void OnPopupSize(CefRefPtr<CefBrowser>, const CefRect& rect) override {
    emit(id, kPopupPosition, rect.x, rect.y);
  }
  void OnAfterCreated(CefRefPtr<CefBrowser> b) override {
    browser = b;
    if (!automation.ConfigureNetwork(b)) closing = true;
    // The first address loads once this returns. A navigation sent since then
    // must follow it, and closing the page before that crashes Chromium.
    CefPostTask(TID_UI, base::BindOnce(&Page::Ready, CefRefPtr<Page>(this)));
  }
  void OnBeforeClose(CefRefPtr<CefBrowser>) override {
    for (const auto& [frame, nonce] : frames_) text(kFrameDetached, frame);
    frames_.clear();
    dialog_ = nullptr;
    automation.Close();
    browser = nullptr;
    pages.erase(id);
    emit(id, kClosed);
    if (stopping && pages.empty()) CefQuitMessageLoop();
  }
  void text(int kind, const CefString& s, int a = 0) {
    auto value = s.ToString();
    if (value.size() > 1 << 20) return;
    emit(id, kind, a, 0, 0, value.data(), value.size());
  }
  void OnFrameAttached(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame, bool) override {
    if (closing) return;
    const auto key = frame->GetIdentifier().ToString();
    auto& nonce = frames_[key];
    nonce = std::to_string(++next_nonce_);
    text(kFrameAttached, key);
    QueryRenderer(frame, nonce);
  }
  void OnFrameDetached(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame) override {
    const auto key = frame->GetIdentifier().ToString();
    if (frames_.erase(key)) text(kFrameDetached, key);
  }
  void OnFrameDestroyed(CefRefPtr<CefBrowser> b, CefRefPtr<CefFrame> frame) override {
    OnFrameDetached(b, frame);
  }
  void RefreshRendererUsage() {
    for (const auto& [key, nonce] : frames_) {
      if (nonce.empty()) continue;
      auto frame = browser->GetFrameByIdentifier(key);
      if (frame && frame->IsValid()) QueryRenderer(frame, nonce);
    }
  }
  bool OnProcessMessageReceived(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame,
                                CefProcessId source, CefRefPtr<CefProcessMessage> message) override {
    if (source != PID_RENDERER || message->GetName() != kRendererUsageReply) return false;
    auto args = message->GetArgumentList();
    const auto key = frame->GetIdentifier().ToString();
    auto it = frames_.find(key);
    if (!closing && it != frames_.end() && !it->second.empty() && args->GetSize() == 2 &&
        args->GetString(0).ToString() == it->second && !args->GetString(1).empty()) {
      it->second.clear();
      text(kFrameIdentified, key + "\n" + args->GetString(1).ToString());
    }
    return true;
  }
  void OnLoadingStateChange(CefRefPtr<CefBrowser>, bool loading, bool back,
                            bool forward) override {
    emit(id, kLoading, loading, back, forward);
  }
  void OnAddressChange(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> f,
                       const CefString& url) override {
    if (f->IsMain() && allowed(url)) text(kAddress, url);
  }
  void OnTitleChange(CefRefPtr<CefBrowser>, const CefString& title) override {
    text(kTitle, title);
  }
  void OnFaviconURLChange(CefRefPtr<CefBrowser> browser,
                          const std::vector<CefString>& urls) override {
    for (auto& u : urls)
      if (website(u)) {
        text(kFavicon, u);
        browser->GetHost()->DownloadImage(
            u, true, 32, false,
            new FaviconDownload(
                [](uint64_t page, const std::string& value) {
                  emit(static_cast<int>(page), 11, 0, 0, 0, value.data(),
                       value.size());
                },
                id, browser, browser->GetMainFrame()->GetURL().ToString()));
        break;
      }
  }
  void OnLoadStart(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> f,
                   TransitionType) override {
    if (f->IsMain()) emit(id, kLoadStart);
  }
  void OnLoadError(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> f, ErrorCode code,
                   const CefString&, const CefString& url) override {
    if (f->IsMain() && code != ERR_ABORTED) text(kLoadError, url, code);
  }
  void OnRenderProcessTerminated(CefRefPtr<CefBrowser>, TerminationStatus,
                                 int code, const CefString& reason) override {
    text(kCrash, reason, code);
  }
  void OnFindResult(CefRefPtr<CefBrowser>, int, int count, const CefRect&,
                    int ordinal, bool final) override {
    emit(id, kFindResult, count, ordinal, final);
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

  bool OnBeforeBrowse(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> f,
                      CefRefPtr<CefRequest> r, bool, bool) override {
    const auto url = r->GetURL().ToString();
    return f->IsMain() ? !allowed(url) : !allowed_in_frame(url);
  }
  bool OnRequestMediaAccessPermission(
      CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>, const CefString&, uint32_t,
      CefRefPtr<CefMediaAccessCallback> cb) override {
    cb->Cancel();
    return true;
  }
  bool OnShowPermissionPrompt(
      CefRefPtr<CefBrowser>, uint64_t, const CefString&, uint32_t,
      CefRefPtr<CefPermissionPromptCallback> cb) override {
    cb->Continue(CEF_PERMISSION_RESULT_DENY);
    return true;
  }
  bool OnBeforePopup(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame>, int,
                     const CefString& url, const CefString&,
                     CefLifeSpanHandler::WindowOpenDisposition disposition, bool gesture,
                     const CefPopupFeatures&, CefWindowInfo&,
                     CefRefPtr<CefClient>&, CefBrowserSettings&,
                     CefRefPtr<CefDictionaryValue>&, bool*) override {
    if (automation.CanOpenPopup() && gesture && allowed(url))
      text(kPopup, url, disposition == CEF_WOD_NEW_BACKGROUND_TAB);
    return true;
  }

 private:
  void ShowDialog(const char* type, const CefString& origin,
                  const CefString& message, const CefString& value,
                  CefRefPtr<CefJSDialogCallback> callback) {
    // The page controls this text.
    constexpr size_t limit = 8192;
    auto dialog = CefDictionaryValue::Create();
    dialog->SetInt("id", ++dialog_id_);
    dialog->SetString("type", type);
    dialog->SetString("origin", origin);
    dialog->SetString("message", hearth::AutomationObserver::Truncate(message.ToString(), limit));
    dialog->SetString("value", hearth::AutomationObserver::Truncate(value.ToString(), limit));
    auto out = CefValue::Create();
    out->SetDictionary(dialog);
    dialog_ = callback;
    text(kDialog, CefWriteJSON(out, JSON_WRITER_DEFAULT));
  }
  // The dialog that blocks the page until it is answered.
  CefRefPtr<CefJSDialogCallback> dialog_;
  int dialog_id_ = 0;
  static void QueryRenderer(CefRefPtr<CefFrame> frame, const std::string& nonce) {
    auto request = CefProcessMessage::Create(kRendererUsageRequest);
    request->GetArgumentList()->SetString(0, nonce);
    frame->SendProcessMessage(PID_RENDERER, request);
  }
  uint64_t next_nonce_ = 0;
  std::map<std::string, std::string> frames_;
  IMPLEMENT_REFCOUNTING(Page);
};

void dispatch(Dict d) {
  int id = d->GetInt("id"), op = d->GetInt("op");
  std::string text = d->GetString("text"), profile = d->GetString("profile");
  double n = d->GetType("number") == VTYPE_INT ? d->GetInt("number")
                                               : d->GetDouble("number");
  if (op == kSetBrowserLanguage) {
    browser_language.Update(text, profiles);
    return;
  }
  if (op == kReleasePrivate) {
    hearth::ReleasePrivateProfile(profiles, profile);
    return;
  }
  if (op == kOpen) {
    if (stopping || pages.count(id) || profile.empty() ||
        profile.find_first_not_of("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQR"
                                  "STUVWXYZ0123456789-_") !=
            std::string::npos) {
      emit(id, kClosed);
      return;
    }
    auto& context = profiles[profile];
    if (!context) {
      if (profile == "default")
        context = CefRequestContext::GetGlobalContext();
      else {
        CefRequestContextSettings options;
        if (!profile.starts_with("private-")) {
          CefString(&options.cache_path) = root + "/" + hearth::StorageProfile(profile);
          options.persist_session_cookies = true;
        }
        CefString(&options.accept_language_list) = browser_language.accept;
      context = CefRequestContext::CreateContext(
          options, new hearth::LanguageContextHandler(browser_language));
      }
    }
    CefWindowInfo info;
    info.SetAsWindowless(kNullWindowHandle);
    info.runtime_style = CEF_RUNTIME_STYLE_ALLOY;
    CefBrowserSettings settings;
    settings.windowless_frame_rate = 30;
    // Pages expect a white canvas. Without one, those that set no background
    // draw their text straight onto Hearth's own, which may be dark.
    settings.background_color = CefColorSetARGB(255, 255, 255, 255);
    CefRefPtr<Page> p = new Page(id);
    p->automation.PrepareProfile(profile);
    pages[id] = p;
    // A profile kept on disk takes a while to open. Creating the page at once
    // would fail until then; this waits for it.
    if (!CefBrowserHost::CreateBrowser(
            info, p, allowed(text) ? text : "about:blank", settings, nullptr,
            context)) {
      pages.erase(id);
      emit(id, kClosed);
    }
    return;
  }
  auto it = pages.find(id);
  if (it == pages.end()) return;
  auto p = it->second;
  if (!p->ready && !p->closing) {
    if (op == kClose)
      p->closing = true;
    else
      p->waiting.push_back(d);
    return;
  }
  auto b = p->browser;
  if (!b || p->closing) {
    // Answer the caller instead of leaving it to its timeout, as macOS does.
    if (op == kAutomation || op == kViewport) {
      auto value = CefParseJSON(text, JSON_PARSER_RFC);
      if (value && value->GetType() == VTYPE_DICTIONARY) {
        const std::string stale = R"({"message":"Browser page closed"})";
        emit(id, kAutomationReply, value->GetDictionary()->GetInt("id"), 0, 0, stale.data(), stale.size());
      }
    }
    return;
  }
  auto host = b->GetHost();
  switch (op) {
    case kAutomation:
    case kViewport:
      p->automation.Send(b, text, [id](int call, bool success, const std::string& result) {
        emit(id, kAutomationReply, call, success, 0, result.data(), result.size());
      }, [id](const std::string& event) {
        // The Agent answers dialogs through DevTools, past the callback.
        if (event.starts_with(R"({"method":"Page.javascriptDialogClosed")"))
          if (auto page = pages.find(id); page != pages.end()) page->second->DialogClosed();
        emit(id, kAutomationEvent, 0, 0, 0, event.data(), event.size());
      });
      break;
    case kAutomationEpoch:
      p->automation.SetEpoch(static_cast<int>(n));
      break;
    case kAnswerDialog:
      p->AnswerDialog(text);
      break;
    case kRestrictToHost:
      p->automation.RestrictToHost();
      break;
    case kNavigate:
      if (allowed(text)) b->GetMainFrame()->LoadURL(text);
      break;
    case kBack:
      b->GoBack();
      break;
    case kForward:
      b->GoForward();
      break;
    case kReload:
      b->Reload();
      break;
    case kStop:
      b->StopLoad();
      break;
    case kZoom:
      if (n > 0) host->SetZoomLevel(std::log(n) / std::log(1.2));
      break;
    case kFind:
      host->Find(text, n >= 0, false, n != 0);
      break;
    case kStopFind:
      host->StopFinding(true);
      break;
    case kViewFocus:
      // Text still being composed stays in the page it was typed into.
      if (!d->GetInt("x") && std::exchange(p->composing, false))
        host->ImeFinishComposingText(false);
      host->SetFocus(d->GetInt("x") != 0);
      break;
    case kFocus:
      host->SetFocus(true);
      break;
    case kHardReload:
      b->ReloadIgnoreCache();
      break;
    case kVisible: {
      const bool was_visible = p->visible;
      p->visible = n != 0;
      host->WasHidden(!p->visible && !p->background_surface);
      if (p->visible && !was_visible) host->Invalidate(PET_VIEW);
      break;
    }
    case kBackgroundSurface: {
      int width = 0, height = 0;
      std::istringstream dimensions(text);
      dimensions >> width >> height;
      p->background_surface = width > 0 && height > 0;
      host->WasHidden(!p->visible && !p->background_surface);
      if (p->background_surface && !p->visible) {
        p->width = width;
        p->height = height;
        host->WasResized();
      }
      break;
    }
    case kRefreshRendererUsage:
      p->RefreshRendererUsage();
      break;
    case kClose:
      p->closing = true;
      host->CloseBrowser(true);
      break;
    case kResize: {
      int w = d->GetInt("x"), h = d->GetInt("y");
      if (w > 0 && h > 0 && w <= 8192 && h <= 8192 &&
          int64_t(w) * h <= 16777216) {
        p->width = w;
        p->height = h;
        if (n > 0 && n != p->scale) {
          p->scale = n;
          host->NotifyScreenInfoChanged();
        }
        host->WasResized();
      }
      break;
    }
    case kMouseDown:
    case kMouseUp:
    case kMouseMove:
    case kMouseWheel: {
      CefMouseEvent e;
      e.x = d->GetInt("x");
      e.y = d->GetInt("y");
      e.modifiers = d->GetInt("mods");
      if (op == kMouseMove)
        host->SendMouseMoveEvent(e, false);
      else if (op == kMouseWheel)
        host->SendMouseWheelEvent(e, d->GetInt("dx"), d->GetInt("dy"));
      else {
        int button = d->GetInt("button");
        host->SetFocus(true);
        host->SendMouseClickEvent(e,
                                  button == 1   ? MBT_RIGHT
                                  : button == 2 ? MBT_MIDDLE
                                                : MBT_LEFT,
                                  op == kMouseUp,
                                  std::max(1, d->GetInt("clicks")));
      }
      break;
    }
    case kCompose: {
      // Canceling without a composition would delete the page's selection.
      if (text.empty()) {
        if (std::exchange(p->composing, false)) host->ImeCancelComposition();
        break;
      }
      p->composing = true;
      const CefString value(text);
      const auto length = static_cast<uint32_t>(value.length());
      const auto caret = std::min(static_cast<uint32_t>(std::max(0, d->GetInt("x"))), length);
      CefCompositionUnderline underline;
      underline.range = CefRange(0, length);
      host->ImeSetComposition(value, {underline}, CefRange::InvalidRange(),
                              CefRange(caret, caret));
      break;
    }
    case kKeyDown:
    case kKeyUp:
    case kText: {
      if (op == kText && std::exchange(p->composing, false)) {
        host->ImeCommitText(text, CefRange::InvalidRange(), 0);
        break;
      }
      CefKeyEvent e;
      e.modifiers = d->GetInt("mods");
      if (op == kText) {
        auto s = CefString(text).ToString16();
        for (auto c : s) {
          e.type = KEYEVENT_CHAR;
          e.windows_key_code = c;
          e.character = c;
          host->SendKeyEvent(e);
        }
      } else {
        e.type = op == kKeyDown ? KEYEVENT_RAWKEYDOWN : KEYEVENT_KEYUP;
        e.windows_key_code = d->GetInt("key");
        host->SendKeyEvent(e);
      }
      break;
    }
    case kEdit: {
      auto f = b->GetFocusedFrame();
      if (!f) break;
      if (text == "copy")
        f->Copy();
      else if (text == "paste")
        f->Paste();
      else if (text == "cut")
        f->Cut();
      else if (text == "selectAll")
        f->SelectAll();
      else if (text == "undo")
        f->Undo();
      else if (text == "redo")
        f->Redo();
      break;
    }
  }
}
void quit() {
  stopping = true;
  if (pages.empty())
    CefQuitMessageLoop();
  else
    for (auto& [id, p] : pages)
      if (!p->closing) {
        p->closing = true;
        // One still being created closes once it is ready.
        if (p->ready) p->browser->GetHost()->CloseBrowser(true);
      }
}
class App final : public CefApp, public CefBrowserProcessHandler, public CefRenderProcessHandler {
 public:
  CefRefPtr<CefBrowserProcessHandler> GetBrowserProcessHandler() override {
    return this;
  }
  CefRefPtr<CefRenderProcessHandler> GetRenderProcessHandler() override { return this; }
  // The native renderer and the OS sampler see the same launch identity,
  // including when Linux assigns the sandbox a different PID namespace.
  void OnBeforeChildProcessLaunch(CefRefPtr<CefCommandLine> command) override {
    if (command->GetSwitchValue("type") != "renderer") return;
    const auto instance = std::getenv("HEARTH_CEF_INSTANCE");
    if (instance) command->AppendSwitchWithValue(kRendererSwitch,
        std::string(instance) + "." + std::to_string(++next_renderer_));
  }
  bool OnProcessMessageReceived(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame,
                                CefProcessId source, CefRefPtr<CefProcessMessage> message) override {
    if (source != PID_BROWSER || message->GetName() != kRendererUsageRequest) return false;
    auto reply = CefProcessMessage::Create(kRendererUsageReply);
    reply->GetArgumentList()->SetString(0, message->GetArgumentList()->GetString(0));
    reply->GetArgumentList()->SetString(1, CefCommandLine::GetGlobalCommandLine()->GetSwitchValue(kRendererSwitch));
    frame->SendProcessMessage(PID_BROWSER, reply);
    return true;
  }
  void OnBeforeCommandLineProcessing(
      const CefString& process, CefRefPtr<CefCommandLine> command) override {
    if (process.empty()) DisableBrowserNotifications(command);
#if defined(OS_LINUX)
    if (process.empty() && std::getenv("WAYLAND_DISPLAY") &&
        !std::getenv("DISPLAY"))
      command->AppendSwitchWithValue("ozone-platform", "wayland");
#endif
  }
  void OnContextInitialized() override {
    browser_language.Apply(CefRequestContext::GetGlobalContext());
    std::thread([] {
      std::string line;
      char buffer[4096];
      while (std::fgets(buffer, sizeof(buffer), commands)) {
        line.append(buffer);
        if (line.back() != '\n') continue;
        auto value = CefParseJSON(line, JSON_PARSER_RFC);
        line.clear();
        if (!value || value->GetType() != VTYPE_DICTIONARY) break;
        CefPostTask(TID_UI, base::BindOnce(&dispatch, value->GetDictionary()));
      }
      CefPostTask(TID_UI, base::BindOnce(&quit));
    }).detach();
  }

 private:
  uint64_t next_renderer_ = 0;
  IMPLEMENT_REFCOUNTING(App);
};
// Linux child processes are forked inside CefExecuteProcess and get a new stack
// canary, so the functions below it must not check the one they started with.
NO_STACK_PROTECTOR int run(CefMainArgs args, void* sandbox) {
  CefRefPtr<App> app = new App;
  auto result = CefExecuteProcess(args, app, sandbox);
  if (result >= 0) return result;
#if defined(OS_WIN)
  // A GUI-subsystem bootstrap can have redirected Win32 handles without
  // attached CRT streams. Only the browser process reads and writes them.
  const auto in = GetStdHandle(STD_INPUT_HANDLE),
             out = GetStdHandle(STD_OUTPUT_HANDLE);
  if (GetFileType(in) != FILE_TYPE_PIPE || GetFileType(out) != FILE_TYPE_PIPE)
    return 1;
  const auto read_fd =
      _open_osfhandle(reinterpret_cast<intptr_t>(in), _O_RDONLY | _O_BINARY);
  const auto write_fd =
      _open_osfhandle(reinterpret_cast<intptr_t>(out), _O_WRONLY | _O_BINARY);
  if (read_fd < 0 || write_fd < 0) return 1;
  commands = _fdopen(read_fd, "rb");
  events = _fdopen(write_fd, "wb");
  if (!commands || !events) return 1;
  const wchar_t* cache = _wgetenv(L"HEARTH_CEF_CACHE");
  if (!cache || !*cache) return 1;
  root = CefString(std::wstring(cache)).ToString();

#else
  const char* cache = std::getenv("HEARTH_CEF_CACHE");
  if (!cache || !*cache) return 1;
  root = cache;

#endif
  // Locale and language tags use only ASCII on every supported platform.
  if (const char* locale = std::getenv("HEARTH_CEF_LOCALE"))
    browser_language.locale = locale;
  if (const char* accept = std::getenv("HEARTH_CEF_ACCEPT_LANGUAGES"))
    browser_language.accept = accept;
  CefSettings settings;
  CefString(&settings.locale) = browser_language.locale;
  CefString(&settings.accept_language_list) = browser_language.accept;
  settings.windowless_rendering_enabled = true;
  CefString(&settings.log_file) = root + "/cef.log";
  settings.log_severity = LOGSEVERITY_ERROR;
  settings.persist_session_cookies = true;
  CefString(&settings.root_cache_path) = root;
  CefString(&settings.cache_path) = root + "/default";
  if (!CefInitialize(args, settings, app, sandbox)) return 1;
  CefRunMessageLoop();
  profiles.clear();
  CefShutdown();
  return 0;
}
}  // namespace
#if defined(OS_WIN)
extern "C" __declspec(dllexport) int RunWinMain(HINSTANCE instance, LPWSTR, int,
                                                void* sandbox,
                                                cef_version_info_t*) {
  if (!sandbox) return 1;
  return run(CefMainArgs(instance), sandbox);
}
#else
NO_STACK_PROTECTOR int main(int argc, char** argv) {
  return run(CefMainArgs(argc, argv), nullptr);
}
#endif
