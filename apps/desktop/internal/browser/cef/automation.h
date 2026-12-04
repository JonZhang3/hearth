#ifndef HEARTH_CEF_AUTOMATION_H_
#define HEARTH_CEF_AUTOMATION_H_

#include <atomic>
#include <functional>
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
    if (size > (256u << 10)) return;
    const auto method = name.ToString();
    if (method != "Page.javascriptDialogOpening" && method != "Page.javascriptDialogClosed" &&
        method != "Runtime.consoleAPICalled" && method != "Runtime.exceptionThrown" &&
        method != "Network.requestWillBeSent" && method != "Network.loadingFailed" &&
        method != "Network.loadingFinished" && method != "Network.responseReceived") return;
    event_("{\"method\":\"" + method + "\",\"params\":" +
           (size ? std::string(static_cast<const char*>(params), size) : "{}") + "}");
  }

  void ExpectScreenshot(int id) { screenshots_.insert(id); }
  void ForgetScreenshot(int id) { screenshots_.erase(id); }
  void ExpectInput(int id) { inputs_.insert(id); }
  void ForgetInput(int id) { inputs_.erase(id); }
  bool InputPending() const { return !inputs_.empty(); }

  void OnDevToolsMethodResult(CefRefPtr<CefBrowser>, int id, bool success,
                              const void* result, size_t size) override {
    if (id % 2) return;
    id /= 2;
    ForgetInput(id);
    const size_t limit = screenshots_.erase(id) ? (14u << 20) : (1u << 20);
    if (size > limit) {
      reply_(id, false, "{}");
      return;
    }
    reply_(id, success, size ? std::string(static_cast<const char*>(result), size) : "{}");
  }

 private:
  Reply reply_;
  Event event_;
  std::set<int> screenshots_;
  std::set<int> inputs_;
  IMPLEMENT_REFCOUNTING(AutomationObserver);
};

class Automation {
 public:
  void SetEpoch(int epoch) { epoch_ = epoch; }

  void PrepareProfile(const std::string& profile) {
    constexpr char prefix[] = "private-ssh-";
    if (profile.rfind(prefix, 0) != 0) return;
    proxy_port_ = profile.substr(sizeof(prefix) - 1);
    network_ready_ = false;
    remote_port_ = 0;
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

  void SetNetwork(int port) { remote_port_ = port; }
  bool AllowsResource(const CefString& address) const {
    if (!network_ready_) return false;
    const int port = remote_port_.load();
    if (port < 0) return true;
    CefURLParts parts;
    if (!CefParseURL(address, parts)) return true;
    auto host = CefString(&parts.host).ToString();
    if (!host.empty() && host.back() == '.') host.pop_back();
    bool loopback = host == "localhost" || (host.size() > 10 && host.compare(host.size()-10, 10, ".localhost") == 0) ||
        host.rfind("127.", 0) == 0 || host == "0.0.0.0" ||
        host == "[::1]" || host == "::1" || host.rfind("[::ffff:7f", 0) == 0;
    if (!loopback) return true;
    return port > 0 && host == "127.0.0.1" &&
        CefString(&parts.port).ToString() == std::to_string(port);
  }

  // Only local user gestures may hand a popup to the system browser.
  bool CanOpenExternalPopup() const {
    return remote_port_.load() < 0 && (!handler_ || !handler_->InputPending());
  }

  void Send(CefRefPtr<CefBrowser> browser, const std::string& input,
            AutomationObserver::Reply reply, AutomationObserver::Event event) {
    auto value = CefParseJSON(input, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    auto request = value->GetDictionary();
    int id = request->GetInt("id");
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
    if (method == "Hearth.armDownload" || method == "Hearth.disarmDownload") {
      auto params = request->GetDictionary("params");
      if (method == "Hearth.armDownload" &&
          (remote_port_.load() >= 0 || !params || download_id_ != 0 || !download_dir_.empty())) {
        reply(id, false, "{}");
        return;
      }
      download_dir_ = params ? params->GetString("directory").ToString() : "";
      if (download_dir_.empty() && download_callback_) download_callback_->Cancel();
      reply(id, true, "{}");
      return;
    }
    if (method == "Hearth.press") {
      auto params = request->GetDictionary("params");
      if (!params) { reply(id, false, "{}"); return; }
      params->SetString("type", "keyDown");
      handler_->ExpectInput(id);
      if (!host->ExecuteDevToolsMethod(id * 2 - 1, "Input.dispatchKeyEvent", params)) {
        handler_->ForgetInput(id);
        reply(id, false, "{}");
        return;
      }
      auto released = params->Copy(false);
      released->SetString("type", "keyUp");
      released->Remove("text");
      if (!host->ExecuteDevToolsMethod(id * 2, "Input.dispatchKeyEvent", released)) {
        handler_->ForgetInput(id);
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
        handler_->ForgetInput(id);
        reply(id, false, "{}");
        return;
      }
      auto released = params->Copy(false);
      released->SetString("type", "mouseReleased");
      if (!host->ExecuteDevToolsMethod(id * 2, "Input.dispatchMouseEvent", released)) {
        handler_->ForgetInput(id);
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
    const auto message = CefWriteJSON(value, JSON_WRITER_DEFAULT).ToString();
    if (!host->SendDevToolsMessage(message.data(), message.size())) reply(id, false, "{}");
  }

  bool BeginDownload(CefRefPtr<CefDownloadItem> item, const CefString& suggested,
                     CefRefPtr<CefBeforeDownloadCallback> callback) {
    if (download_dir_.empty() || download_id_ != 0) return false;
    auto name = suggested.ToString();
    const auto separator = name.find_last_of("/\\:");
    if (separator != std::string::npos) name.erase(0, separator + 1);
    if (name.empty() || name == "." || name == "..") name = "download";
    // A fixed prefix also prevents Windows device names or dot aliases.
    auto path = download_dir_ + "/attachment-" + name;
    download_id_ = item->GetId();
    download_dir_.clear();
    callback->Continue(path, false);
    return true;
  }

  void UpdateDownload(CefRefPtr<CefDownloadItem> item, CefRefPtr<CefDownloadItemCallback> callback,
                      AutomationObserver::Event event) {
    if (download_id_ == 0 || download_id_ != item->GetId()) return;
    if (!item->IsComplete() && !item->IsCanceled() && !item->IsInterrupted()) {
      download_callback_ = callback;
      return;
    }
    download_id_ = 0;
    download_callback_ = nullptr;
    auto payload = CefDictionaryValue::Create();
    payload->SetBool("complete", item->IsComplete());
    payload->SetString("path", item->GetFullPath());
    payload->SetString("bytes", std::to_string(item->GetReceivedBytes()));
    auto value = CefValue::Create();
    value->SetDictionary(payload);
    event("{\"method\":\"Hearth.download\",\"params\":" + CefWriteJSON(value, JSON_WRITER_DEFAULT).ToString() + "}");
  }

  void Close() { observer_ = nullptr; handler_ = nullptr; download_callback_ = nullptr; }

 private:
  CefRefPtr<CefRegistration> observer_;
  CefRefPtr<AutomationObserver> handler_;
  std::string proxy_port_;
  std::atomic<bool> network_ready_{true};
  std::atomic<int> remote_port_{-1};
  std::string download_dir_;
  uint32_t download_id_ = 0;
  CefRefPtr<CefDownloadItemCallback> download_callback_;
  int epoch_ = 0;
};

}  // namespace hearth
#endif
