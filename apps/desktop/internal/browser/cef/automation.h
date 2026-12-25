#ifndef HEARTH_CEF_AUTOMATION_H_
#define HEARTH_CEF_AUTOMATION_H_

#include <atomic>
#include <chrono>
#include <functional>
#include <map>
#include <set>

#include "include/cef_browser.h"
#include "include/cef_download_handler.h"
#include "include/cef_parser.h"
#include "include/cef_request_context.h"

namespace hearth {

class AutomationObserver final : public CefDevToolsMessageObserver {
 public:
  using Reply = std::function<void(int, bool, const std::string&)>;
  using Event = std::function<void(const std::string&)>;
  AutomationObserver(Reply reply, Event event)
      : reply_(std::move(reply)), event_(std::move(event)) {}

  void OnDevToolsEvent(CefRefPtr<CefBrowser>, const CefString& name,
                       const void* params, size_t size) override {
    const auto method = name.ToString();
    if (method != "Page.javascriptDialogOpening" && method != "Page.javascriptDialogClosed" &&
        method != "Runtime.consoleAPICalled" && method != "Runtime.exceptionThrown" &&
        method != "Network.requestWillBeSent" && method != "Network.loadingFailed" &&
        method != "Network.loadingFinished" && method != "Network.responseReceived") return;
    const bool oversized = size > (256u << 10);
    // A page controls the dialog text. Dropping an oversized dialog would
    // leave the Agent waiting on a renderer the dialog blocks.
    if (oversized && method != "Page.javascriptDialogOpening") return;
    std::string payload = size ? std::string(static_cast<const char*>(params), size) : "{}";
    if (oversized) payload = CompactDialog(payload);
    event_("{\"method\":\"" + method + "\",\"params\":" + payload + "}");
  }

  void ExpectScreenshot(int id) { screenshots_.insert(id); }
  void ForgetScreenshot(int id) { screenshots_.erase(id); }
  void ExpectInput(int id) { inputs_.insert(id); }
  // Only an input that reached the page can grant it a user activation.
  void ForgetInput(int id, bool delivered) {
    if (inputs_.erase(id) && delivered) last_input_ = Now();
  }
  // Chromium keeps transient user activation for several seconds after a
  // synthetic input completes, so a page may still open a gesture popup.
  bool InputRecent() const {
    return !inputs_.empty() || Now() - last_input_.load() < 6000;
  }
  int64_t LastInput() const { return last_input_.load(); }
  bool InputPending() const { return !inputs_.empty(); }

  void OnDevToolsMethodResult(CefRefPtr<CefBrowser>, int id, bool success,
                              const void* result, size_t size) override {
    if (id % 2) {
      // The first half of a paired input. Report its failure with the second,
      // unless sending the second already failed and ended the input.
      if (!success && inputs_.count((id + 1) / 2)) first_failed_.insert((id + 1) / 2);
      return;
    }
    id /= 2;
    if (first_failed_.erase(id)) success = false;
    ForgetInput(id, success);
    const size_t limit = screenshots_.erase(id) ? (14u << 20) : (1u << 20);
    if (size > limit) {
      reply_(id, false, "{}");
      return;
    }
    reply_(id, success, size ? std::string(static_cast<const char*>(result), size) : "{}");
  }

  // Truncate shortens UTF-8 text to at most limit bytes without splitting a character.
  static std::string Truncate(std::string text, size_t limit) {
    if (text.size() <= limit) return text;
    size_t end = limit;
    while (end > 0 && (static_cast<unsigned char>(text[end]) & 0xC0) == 0x80) --end;
    text.resize(end);
    return text;
  }

  static int64_t Now() {
    return std::chrono::duration_cast<std::chrono::milliseconds>(
        std::chrono::steady_clock::now().time_since_epoch()).count();
  }

 private:
  static std::string CompactDialog(const std::string& raw) {
    auto compact = CefDictionaryValue::Create();
    auto value = CefParseJSON(raw, JSON_PARSER_RFC);
    if (value && value->GetType() == VTYPE_DICTIONARY) {
      auto params = value->GetDictionary();
      compact->SetString("type", params->GetString("type"));
      compact->SetString("message", Truncate(params->GetString("message").ToString(), 8192));
      compact->SetString("defaultPrompt", Truncate(params->GetString("defaultPrompt").ToString(), 8192));
    } else {
      compact->SetString("type", "alert");
    }
    auto out = CefValue::Create();
    out->SetDictionary(compact);
    return CefWriteJSON(out, JSON_WRITER_DEFAULT).ToString();
  }

  Reply reply_;
  Event event_;
  std::set<int> screenshots_;
  std::set<int> inputs_;
  std::set<int> first_failed_;
  std::atomic<int64_t> last_input_{0};
  IMPLEMENT_REFCOUNTING(AutomationObserver);
};

// A profile that belongs to an SSH host's network ends with its proxy's port,
// which changes with each run. Its storage must not.
constexpr char kRemoteProfileMark[] = "-via-";

inline std::string StorageProfile(const std::string& profile) {
  return profile.substr(0, profile.rfind(kRemoteProfileMark));
}

template <typename Profiles>
void ReleasePrivateProfile(Profiles& profiles, const std::string& name) {
  if (name.rfind("private-", 0) != 0) return;
  for (auto it = profiles.begin(); it != profiles.end();) {
    it = StorageProfile(it->first) == StorageProfile(name) ? profiles.erase(it) : std::next(it);
  }
}

class Automation {
 public:
  void SetEpoch(int epoch) { epoch_ = epoch; }

  void PrepareProfile(const std::string& profile) {
    const auto mark = profile.rfind(kRemoteProfileMark);
    if (mark == std::string::npos) return;
    proxy_port_ = profile.substr(mark + sizeof(kRemoteProfileMark) - 1);
    network_ready_ = false;
  }

  bool ConfigureNetwork(CefRefPtr<CefBrowser> browser) {
    if (network_ready_) return true;
    if (proxy_port_.empty() || proxy_port_.find_first_not_of("0123456789") != std::string::npos)
      return false;
    auto context = browser->GetHost()->GetRequestContext();
    auto settings = CefDictionaryValue::Create();
    settings->SetString("mode", "fixed_servers");
    settings->SetString("server", "socks5://127.0.0.1:" + proxy_port_);
    // Chromium otherwise bypasses proxies for loopback, including localhost.
    settings->SetString("bypass_list", "<-loopback>");
    auto value = CefValue::Create();
    value->SetDictionary(settings);
    CefString error;
    if (!context->SetPreference("proxy", value, error)) return false;
    auto rtc = CefValue::Create();
    rtc->SetString("disable_non_proxied_udp");
    if (!context->SetPreference("webrtc.ip_handling_policy", rtc, error)) return false;
    network_ready_ = true;
    return true;
  }

  // RestrictToHost marks a page that an SSH host's Agent can read. It never
  // loads or writes files on this computer.
  void RestrictToHost() { restricted_ = true; }
  bool AllowsResource(const CefString& address) const {
    if (!network_ready_) return false;
    if (!restricted_) return true;
    CefURLParts parts;
    return !CefParseURL(address, parts) || CefString(&parts.scheme).ToString() != "file";
  }

  // Only the user may open a new window, never the Agent's synthetic input. A
  // press or key the user made after the Agent's last input is the user's own.
  // The desktop keeps the new window of an SSH page in that page's network.
  bool CanOpenPopup() const {
    if (!handler_ || !handler_->InputRecent()) return true;
    const int64_t user = user_input_.load();
    return !handler_->InputPending() && user != 0 && user > handler_->LastInput();
  }

  // NoteUserInput records a press or key the user made on the page. Only
  // platforms that can see the user's own input call it.
  void NoteUserInput() { user_input_ = AutomationObserver::Now(); }

  void Send(CefRefPtr<CefBrowser> browser, const std::string& input,
            AutomationObserver::Reply reply, AutomationObserver::Event event) {
    auto value = CefParseJSON(input, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    auto request = value->GetDictionary();
    int id = request->GetInt("id");
    if (request->GetString("method") == "Hearth.download") {
      // A download outlives Agent epochs, and the desktop expects no reply.
      ControlDownload(request->GetDictionary("params"));
      return;
    }
    if (!browser || (request->GetInt("epoch") != 0 &&
        epoch_ != request->GetInt("epoch"))) {
      reply(id, false, R"({"message":"Stale browser operation"})");
      return;
    }
    auto host = browser->GetHost();
    if (!observer_) {
      handler_ = new AutomationObserver(reply, event);
      observer_ = host->AddDevToolsMessageObserver(handler_);
    }
    const auto method = request->GetString("method");
    if (method == "Hearth.press") {
      auto params = request->GetDictionary("params");
      if (!params) { reply(id, false, "{}"); return; }
      params->SetString("type", "keyDown");
      handler_->ExpectInput(id);
      if (!host->ExecuteDevToolsMethod(id * 2 - 1, "Input.dispatchKeyEvent", params)) {
        handler_->ForgetInput(id, false);
        reply(id, false, "{}");
        return;
      }
      auto released = params->Copy(false);
      released->SetString("type", "keyUp");
      released->Remove("text");
      if (!host->ExecuteDevToolsMethod(id * 2, "Input.dispatchKeyEvent", released)) {
        handler_->ForgetInput(id, false);
        reply(id, false, "{}");
      }
      return;
    }
    if (method == "Hearth.click") {
      auto params = request->GetDictionary("params");
      if (!params) { reply(id, false, "{}"); return; }
      params->SetString("button", "left");
      params->SetInt("clickCount", 1);
      params->SetString("type", "mousePressed");
      // Both halves are enqueued under one admission on the CEF UI thread.
      handler_->ExpectInput(id);
      if (!host->ExecuteDevToolsMethod(id * 2 - 1, "Input.dispatchMouseEvent", params)) {
        handler_->ForgetInput(id, false);
        reply(id, false, "{}");
        return;
      }
      auto released = params->Copy(false);
      released->SetString("type", "mouseReleased");
      if (!host->ExecuteDevToolsMethod(id * 2, "Input.dispatchMouseEvent", released)) {
        handler_->ForgetInput(id, false);
        reply(id, false, "{}");
      }
      return;
    }
    if (method == "Hearth.captureViewport") {
      handler_->ExpectScreenshot(id);
      if (!host->ExecuteDevToolsMethod(id * 2, "Page.captureScreenshot", request->GetDictionary("params"))) {
        handler_->ForgetScreenshot(id);
        reply(id, false, "{}");
      }
      return;
    }
    if (method == "Emulation.setDeviceMetricsOverride" || method == "Emulation.clearDeviceMetricsOverride") {
      if (!host->ExecuteDevToolsMethod(id * 2, method, request->GetDictionary("params")))
        reply(id, false, "{}");
      return;
    }
    request->Remove("epoch");
    request->SetInt("id", id * 2);
    const bool synthetic = method.ToString().rfind("Input.", 0) == 0;
    if (synthetic) handler_->ExpectInput(id);
    const auto message = CefWriteJSON(value, JSON_WRITER_DEFAULT).ToString();
    if (!host->SendDevToolsMessage(message.data(), message.size())) {
      if (synthetic) handler_->ForgetInput(id, false);
      reply(id, false, "{}");
    }
  }

  // The desktop chooses each download's destination and shows its progress.
  // It answers every request with a Hearth.download continue command.
  bool BeginDownload(CefRefPtr<CefDownloadItem> item, const CefString& suggested,
                     CefRefPtr<CefBeforeDownloadCallback> callback, AutomationObserver::Event event) {
    const auto id = item->GetId();
    if (id > 0x7fffffff) return false;
    auto payload = CefDictionaryValue::Create();
    if (restricted_) {
      // A page on an SSH host must not write files on this computer.
      // Leaving the download unhandled cancels it.
      EmitDownload("Hearth.downloadBlocked", payload, event);
      return false;
    }
    downloads_[id].start = callback;
    payload->SetInt("download", static_cast<int>(id));
    payload->SetString("name", suggested);
    payload->SetString("url", item->GetURL());
    payload->SetString("total", std::to_string(item->GetTotalBytes()));
    EmitDownload("Hearth.downloadRequest", payload, event);
    return true;
  }

  void UpdateDownload(CefRefPtr<CefDownloadItem> item, CefRefPtr<CefDownloadItemCallback> callback,
                      AutomationObserver::Event event) {
    auto found = downloads_.find(item->GetId());
    if (found == downloads_.end() || found->second.start) return;
    auto& download = found->second;
    const bool done = item->IsComplete() || item->IsCanceled() || item->IsInterrupted();
    if (!done) {
      download.control = callback;
      if (download.cancel) {
        callback->Cancel();
        return;
      }
      // Progress is for display. Report it a few times a second.
      const auto now = AutomationObserver::Now();
      if (now - download.reported < 200) return;
      download.reported = now;
    }
    auto payload = CefDictionaryValue::Create();
    payload->SetInt("download", static_cast<int>(item->GetId()));
    payload->SetString("state", item->IsComplete() ? "complete" : item->IsCanceled() ? "canceled" :
                                item->IsInterrupted() ? "interrupted" : "progress");
    payload->SetString("path", item->GetFullPath());
    payload->SetString("received", std::to_string(item->GetReceivedBytes()));
    payload->SetString("total", std::to_string(item->GetTotalBytes()));
    if (done) downloads_.erase(found);
    EmitDownload("Hearth.downloadUpdate", payload, event);
  }

  // Closing the page ends its downloads; the page no longer reports them.
  void Close() {
    for (auto& [id, download] : downloads_) {
      if (download.control) download.control->Cancel();
    }
    downloads_.clear();
    observer_ = nullptr;
    handler_ = nullptr;
  }

 private:
  CefRefPtr<CefRegistration> observer_;
  CefRefPtr<AutomationObserver> handler_;
  std::string proxy_port_;
  std::atomic<bool> network_ready_{true};
  std::atomic<bool> restricted_{false};
  std::atomic<int64_t> user_input_{0};
  struct Download {
    CefRefPtr<CefBeforeDownloadCallback> start;
    CefRefPtr<CefDownloadItemCallback> control;
    bool cancel = false;
    int64_t reported = 0;
  };
  std::map<uint32_t, Download> downloads_;

  void ControlDownload(CefRefPtr<CefDictionaryValue> params) {
    if (!params) return;
    auto found = downloads_.find(static_cast<uint32_t>(params->GetInt("download")));
    if (found == downloads_.end()) return;
    auto& download = found->second;
    const auto action = params->GetString("action").ToString();
    if (action == "continue" && download.start) {
      auto start = download.start;
      download.start = nullptr;
      start->Continue(params->GetString("path"), false);
    } else if (action == "cancel") {
      // A download still waiting for its destination stops on its first update.
      download.cancel = true;
      if (download.control) download.control->Cancel();
    }
  }

  static void EmitDownload(const std::string& method, CefRefPtr<CefDictionaryValue> payload,
                           AutomationObserver::Event& event) {
    auto value = CefValue::Create();
    value->SetDictionary(payload);
    event("{\"method\":\"" + method + "\",\"params\":" + CefWriteJSON(value, JSON_WRITER_DEFAULT).ToString() + "}");
  }
  int epoch_ = 0;
};

}  // namespace hearth
#endif
