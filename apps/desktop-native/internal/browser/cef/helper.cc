#include "include/cef_app.h"
#include "include/cef_sandbox_mac.h"
#include "include/wrapper/cef_library_loader.h"
#include "renderer_usage.h"

#include <unistd.h>

namespace {

class HelperApp final : public CefApp, public CefRenderProcessHandler {
 public:
  CefRefPtr<CefRenderProcessHandler> GetRenderProcessHandler() override { return this; }

  bool OnProcessMessageReceived(CefRefPtr<CefBrowser>, CefRefPtr<CefFrame> frame,
                                CefProcessId source, CefRefPtr<CefProcessMessage> message) override {
    if (source != PID_BROWSER || message->GetName() != kRendererUsageRequest) return false;
    auto reply = CefProcessMessage::Create(kRendererUsageReply);
    auto args = reply->GetArgumentList();
    args->SetString(0, message->GetArgumentList()->GetString(0));
    args->SetInt(1, getpid());
    frame->SendProcessMessage(PID_BROWSER, reply);
    return true;
  }

 private:
  IMPLEMENT_REFCOUNTING(HelperApp);
};

}  // namespace

int main(int argc, char** argv) {
  CefScopedSandboxContext sandbox;
  if (!sandbox.Initialize(argc, argv)) return 1;
  CefScopedLibraryLoader library;
  if (!library.LoadInHelper()) return 1;
  return CefExecuteProcess(CefMainArgs(argc, argv), new HelperApp, nullptr);
}
