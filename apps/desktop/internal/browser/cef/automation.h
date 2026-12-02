#ifndef HEARTH_CEF_AUTOMATION_H_
#define HEARTH_CEF_AUTOMATION_H_

#include <atomic>
#include <functional>
#include <set>

#include "include/cef_browser.h"
#include "include/cef_parser.h"
#include "include/cef_request_context.h"

namespace hearth {

class AutomationObserver final : public CefDevToolsMessageObserver {
 public:
  using Reply = std::function<void(int, bool, const std::string&)>;
  explicit AutomationObserver(Reply reply) : reply_(std::move(reply)) {}

  void ExpectScreenshot(int id) { screenshots_.insert(id); }
  void ForgetScreenshot(int id) { screenshots_.erase(id); }

  void OnDevToolsMethodResult(CefRefPtr<CefBrowser>, int id, bool success,
                              const void* result, size_t size) override {
    if (id % 2) return;
    id /= 2;
    const size_t limit = screenshots_.erase(id) ? (14u << 20) : (1u << 20);
    if (size > limit) {
      reply_(id, false, "{}");
      return;
    }
    reply_(id, success, size ? std::string(static_cast<const char*>(result), size) : "{}");
  }

 private:
  Reply reply_;
  std::set<int> screenshots_;
  IMPLEMENT_REFCOUNTING(AutomationObserver);
};

class Automation {
 public:
  void SetControl(int epoch, bool enabled) {
    epoch_ = epoch;
    enabled_ = enabled;
  }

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

  void UserInput() { enabled_ = false; }
  bool controlled() const { return enabled_; }

  void Send(CefRefPtr<CefBrowser> browser, const std::string& input,
            AutomationObserver::Reply reply) {
    auto value = CefParseJSON(input, JSON_PARSER_RFC);
    if (!value || value->GetType() != VTYPE_DICTIONARY) return;
    auto request = value->GetDictionary();
    int id = request->GetInt("id");
    if (!browser || (request->GetInt("epoch") != 0 &&
        (!enabled_ || epoch_ != request->GetInt("epoch")))) {
      reply(id, false, R"({"message":"Browser control paused or unavailable"})");
      return;
    }
    auto host = browser->GetHost();
    if (!observer_) {
      handler_ = new AutomationObserver(reply);
      observer_ = host->AddDevToolsMessageObserver(handler_);
    }
    if (request->GetString("method") == "Hearth.click") {
      auto params = request->GetDictionary("params");
      if (!params) { reply(id, false, "{}"); return; }
      params->SetString("button", "left");
      params->SetInt("clickCount", 1);
      params->SetString("type", "mousePressed");
      // Both halves are enqueued under one admission on the CEF UI thread.
      if (!host->ExecuteDevToolsMethod(id * 2 - 1, "Input.dispatchMouseEvent", params)) {
        reply(id, false, "{}");
        return;
      }
      auto released = params->Copy(false);
      released->SetString("type", "mouseReleased");
      if (!host->ExecuteDevToolsMethod(id * 2, "Input.dispatchMouseEvent", released)) {
        reply(id, false, "{}");
      }
      return;
    }
    if (request->GetString("method") == "Hearth.captureViewport") {
      handler_->ExpectScreenshot(id);
      if (!host->ExecuteDevToolsMethod(id * 2, "Page.captureScreenshot", request->GetDictionary("params"))) {
        handler_->ForgetScreenshot(id);
        reply(id, false, "{}");
      }
      return;
    }
    request->Remove("epoch");
    request->SetInt("id", id * 2);
    const auto message = CefWriteJSON(value, JSON_WRITER_DEFAULT).ToString();
    if (!host->SendDevToolsMessage(message.data(), message.size())) reply(id, false, "{}");
  }

  void Close() { observer_ = nullptr; handler_ = nullptr; }

 private:
  CefRefPtr<CefRegistration> observer_;
  CefRefPtr<AutomationObserver> handler_;
  std::string proxy_port_;
  std::atomic<bool> network_ready_{true};
  std::atomic<int> remote_port_{-1};
  int epoch_ = 0;
  bool enabled_ = false;
};

}  // namespace hearth
#endif
