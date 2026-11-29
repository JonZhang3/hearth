#pragma once

#include "include/cef_browser.h"
#include "include/cef_parser.h"

class FaviconDownload final : public CefDownloadImageCallback {
 public:
  using Notify = void (*)(uint64_t, const std::string&);
  FaviconDownload(Notify notify, uint64_t id, CefRefPtr<CefBrowser> browser,
                  std::string page)
      : notify_(notify), id_(id), browser_(browser), page_(std::move(page)) {}
  void OnDownloadImageFinished(const CefString& url, int,
                               CefRefPtr<CefImage> image) override {
    if (!image || !browser_->IsValid() ||
        browser_->GetMainFrame()->GetURL().ToString() != page_)
      return;
    int width, height;
    auto data = image->GetAsPNG(1, true, width, height);
    if (!data || data->GetSize() > 32768 || width > 64 || height > 64) return;
    std::string bytes(data->GetSize(), '\0');
    data->GetData(bytes.data(), bytes.size(), 0);
    auto text = url.ToString() + "\n" +
                CefBase64Encode(bytes.data(), bytes.size()).ToString();
    notify_(id_, text);
  }

 private:
  Notify notify_;
  uint64_t id_;
  CefRefPtr<CefBrowser> browser_;
  std::string page_;
  IMPLEMENT_REFCOUNTING(FaviconDownload);
};
