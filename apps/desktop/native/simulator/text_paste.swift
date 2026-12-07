import AppKit
import FBSimulatorAX
import FBSimulatorControl
import Foundation

enum SimulatorTextPaste {
  private struct Change: Decodable, Equatable {
    let changeCount: Int
    let nonce: String
  }

  private struct Response: Decodable {
    struct Result: Decodable { let sourceInfo: Change }
    let result: Result
  }

  static func insert(_ text: String, on device: Simulator, udid: String, hid: SimulatorHID) async throws -> Bool {
    // Some simulator versions acknowledge the paste shortcut without inserting it.
    // Only attempt it when there is a readable focused field and a restorable clipboard.
    guard let editor = try? device.uiAutomation(backend: .coreSimulatorAccessibility),
          let initial = try? await focusedField(editor) else { return false }
    let backup = await MainActor.run { NSPasteboard.withUniqueName().name.rawValue }
    do {
      let inserted = try await insert(text, on: udid, backup: backup) {
        try await hid.send(event: .composite([
          .keyboard(direction: .down, keyCode: 227), .shortKeyPress(25),
          .keyboard(direction: .up, keyCode: 227),
        ]), logger: device.logger)
        for _ in 0..<3 {
          try await Task.sleep(for: .milliseconds(150))
          guard let field = try? await focusedField(editor),
                field.frame == initial.frame, field.pid == initial.pid else { return false }
          if let value = textValue(field), value != textValue(initial) {
            guard value.contains(text) else {
              throw Failure("The simulator text field changed during insertion. Check it before retrying.")
            }
            return true
          }
        }
        return false
      }
      await release(backup)
      return inserted
    } catch {
      await release(backup)
      throw error
    }
  }

  private static func focusedField(_ editor: any UIAutomation) async throws -> AccessibilityDocumentElement? {
    let options = AccessibilityRequestOptions(
      keys: [.type, .traits, .frameDict, .pid, .value, .subrole],
      timing: .init(elementTimeout: 0.5, queryTimeout: 1))
    let elements = try await editor.describe(.frontmost, options: options).elements.elements
    return elements.first {
      let fields = $0.legacyFoundationObject
      let value = textValue($0)
      return (fields["traits"] as? [String])?.contains("IsEditing") == true
        && fields["subrole"] as? String != "SecureTextField"
        && value != nil
        && !(value?.isEmpty == false && value?.allSatisfy({ $0 == "•" }) == true)
    }
  }

  private static func textValue(_ element: AccessibilityDocumentElement) -> String? {
    element.legacyFoundationObject["AXValue"] as? String
  }

  private static func release(_ name: String) async {
    await MainActor.run { NSPasteboard(name: .init(name)).releaseGlobally() }
  }

  private static func insert(_ text: String, on device: String, backup: String, paste: () async throws -> Bool) async throws -> Bool {
    let transfer = ["--host-pasteboard", backup, "--data-policy", "all-resolved"]
    guard let saved = try? await change(["transfer", "from"] + transfer, on: device),
          try await change(["info"], on: device) == saved else { return false }
    _ = try await command(["copy"], on: device, input: Data(text.utf8))
    let staged = try await change(["info"], on: device)
    guard staged.nonce == saved.nonce, staged.changeCount == saved.changeCount + 1 else {
      return false
    }
    let inserted: Bool
    do {
      let bytes = try await command(["paste"], on: device, json: false)
      inserted = if bytes == Data(text.utf8), try await change(["info"], on: device) == staged {
        try await paste()
      } else {
        false
      }
    } catch {
      try await restore(staged, on: device, transfer: transfer)
      throw error
    }
    try await restore(staged, on: device, transfer: transfer)
    return inserted
  }

  private static func restore(_ staged: Change, on device: String, transfer: [String]) async throws {
    if try await change(["info"], on: device) == staged {
      _ = try await command(["transfer", "to"] + transfer, on: device)
    }
  }

  private static func change(_ operation: [String], on device: String) async throws -> Change {
    let data = try await command(operation, on: device)
    return try JSONDecoder().decode(Response.self, from: data).result.sourceInfo
  }

  private static func command(_ operation: [String], on device: String, input: Data? = nil, json: Bool = true) async throws -> Data {
    try await Task.detached {
      let process = Process(), output = Pipe()
      process.executableURL = URL(fileURLWithPath: "/usr/bin/xcrun")
      process.arguments = ["devicectl", "device", "pasteboard"] + operation
        + ["--device", device, "--quiet", "--timeout", "5"] + (json ? ["--json-output", "-"] : [])
      process.standardOutput = output
      process.standardError = FileHandle.nullDevice
      let stdin = input.map { _ in Pipe() }
      process.standardInput = stdin ?? FileHandle.nullDevice
      try process.run()
      if let input, let writer = stdin?.fileHandleForWriting {
        defer { try? writer.close() }
        try writer.write(contentsOf: input)
      }
      let data = output.fileHandleForReading.readDataToEndOfFile()
      process.waitUntilExit()
      guard process.terminationStatus == 0 else {
        throw Failure("The selected Xcode could not transfer text through the simulator clipboard")
      }
      return data
    }.value
  }
}
