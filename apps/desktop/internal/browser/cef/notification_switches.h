#pragma once

#include "include/cef_command_line.h"

// Hearth owns desktop notifications. Disable both the web API and Chromium's
// system bridge before profile initialization can start a notification helper.
inline void DisableBrowserNotifications(CefRefPtr<CefCommandLine> command) {
  command->AppendSwitch("disable-notifications");
  auto disabled = command->GetSwitchValue("disable-features").ToString();
  if (!disabled.empty()) disabled += ",";
  command->AppendSwitchWithValue("disable-features", disabled + "SystemNotifications");
}
