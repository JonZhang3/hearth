// Reads or requests the notification permission associated with the containing application bundle.
import Foundation
import UserNotifications

let center = UNUserNotificationCenter.current()
let semaphore = DispatchSemaphore(value: 0)
let operation = CommandLine.arguments.dropFirst().first ?? "status"
let timeoutSeconds = operation == "request" ? 5 * 60 : 5

func settingName(_ setting: UNNotificationSetting) -> String {
  switch setting {
  case .enabled: return "enabled"
  case .disabled: return "disabled"
  case .notSupported: return "not-supported"
  @unknown default: return "unknown"
  }
}

func authorizationName(_ status: UNAuthorizationStatus) -> String {
  switch status {
  case .authorized, .provisional, .ephemeral: return "authorized"
  case .denied: return "denied"
  case .notDetermined: return "not-determined"
  @unknown default: return "unknown"
  }
}

func printSettings() {
  center.getNotificationSettings { settings in
    print("{\"authorization\":\"\(authorizationName(settings.authorizationStatus))\",\"alert\":\"\(settingName(settings.alertSetting))\",\"sound\":\"\(settingName(settings.soundSetting))\"}")
    semaphore.signal()
  }
}

if operation == "request" {
  center.requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in printSettings() }
} else {
  printSettings()
}

if semaphore.wait(timeout: .now() + .seconds(timeoutSeconds)) == .timedOut {
  FileHandle.standardError.write(Data("Notification permission \(operation) timed out.\n".utf8))
  exit(1)
}
