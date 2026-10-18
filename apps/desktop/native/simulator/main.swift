import Foundation
import CoreGraphics
import FBControlCore
import FBSimulatorControl
import FBSimulatorVideo
import FBVideoCore

// stdout is exclusively a framed protocol. Logging must never corrupt the media channel.
final class Output: @unchecked Sendable {
  let lock = NSLock()
  func frame(_ type: UInt8, _ data: Data) {
    guard !data.isEmpty, data.count <= 32 * 1024 * 1024 else { return }
    lock.lock(); defer { lock.unlock() }
    var length = UInt32(data.count).littleEndian
    var packet = withUnsafeBytes(of: &length) { Data($0) }
    packet.append(type); packet.append(data)
    try? FileHandle.standardOutput.write(contentsOf: packet)
  }
  func json(_ value: [String: Any]) {
    if let data = try? JSONSerialization.data(withJSONObject: value) { frame(1, data) }
  }
}

struct Request: Decodable {
  var requestId: String
  var operation: String
  var udid: String?
  var phase: String?
  var x: Double?
  var y: Double?
  var width: Double?
  var height: Double?
  var button: String?
  var press: String?
  var text: String?
  var key: String?
  var streamId: String?
}

actor Devices {
  let output: Output
  var bootstrap: SimulatorControlBootstrap?
  var devices: [String: Simulator] = [:]
  var streams: [String: any VideoStreamOperation] = [:]
  var contacts: [String: CGPoint] = [:]
  var heldButtons: [String: [String: SimulatorHIDButton]] = [:]
  init(output: Output) { self.output = output }

  func resolve(_ udid: String?) throws -> Simulator {
    guard let udid, UUID(uuidString: udid) != nil else { throw Failure("Invalid device identifier") }
    if let device = devices[udid] { return device }
    if bootstrap == nil { bootstrap = try SimulatorControlBootstrap(configuration: SimulatorControlConfiguration(deviceSetPath: nil, logger: nil)) }
    guard let device = bootstrap?.set.simulator(withUDID: udid) else { throw Failure("Device unavailable") }
    devices[udid] = device
    return device
  }

  func close() async {
    for stream in streams.values { try? await stream.stopStreaming() }
    streams.removeAll()
    for (udid, point) in contacts {
      if let device = devices[udid], let hid = try? await device.hid.connect() {
        try? await hid.send(event: .touch(direction: .up, x: point.x, y: point.y), logger: device.logger)
      }
    }
    contacts.removeAll()
    for (udid, buttons) in heldButtons {
      if let device = devices[udid], let hid = try? await device.hid.connect() {
        for button in buttons.values { try? await hid.send(event: .button(direction: .up, button: button), logger: device.logger) }
      }
    }
    heldButtons.removeAll()
  }

  func handle(_ request: Request) async {
    do {
      var result: [String: Any] = [:]
      if request.operation == "hello" {
        result = ["version": 1, "capabilities": ["touch", "text", "home", "lock", "volume", "video"]]
      } else if request.operation == "stopStream" {
        if let id = request.streamId, let stream = streams.removeValue(forKey: id) { try await stream.stopStreaming() }
      } else {
        let device = try resolve(request.udid)
        switch request.operation {
        case "text", "key":
          let hid = try await device.hid.connect()
          if request.operation == "key" {
            let keys: [String: UInt32] = ["Enter": 40, "Backspace": 42, "Tab": 43, "Escape": 41, "ArrowUp": 82, "ArrowDown": 81, "ArrowLeft": 80, "ArrowRight": 79]
            guard let key = keys[request.key ?? ""] else { throw Failure("Unsupported key") }
            try await hid.send(event: .shortKeyPress(key), logger: device.logger)
          } else {
            guard let text = request.text, text.count <= 4096 else { throw Failure("Invalid text") }
            let lower = Array("abcdefghijklmnopqrstuvwxyz1234567890\n\u{1b}\u{8}\t -=[]\\\u{0};'`,./")
            let upper = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()\n\u{1b}\u{8}\t _+{}|\u{0}:\"~<>?")
            var accepted = 0
            for character in text {
              if character == "\u{0}" { continue }
              let base = lower.firstIndex(of: character), shifted = upper.firstIndex(of: character)
              guard let index = base ?? shifted else { continue }
              let code = UInt32(index + 4)
              var events: [SimulatorHIDEvent] = []
              if base == nil { events.append(.keyboard(direction: .down, keyCode: 225)) }
              events.append(.shortKeyPress(code))
              if base == nil { events.append(.keyboard(direction: .up, keyCode: 225)) }
              try await hid.send(event: .composite(events), logger: device.logger)
              accepted += 1
            }
            result = ["accepted": accepted, "dropped": text.count - accepted]
          }
        case "describe":
          let geometry = try await device.displays.configuration().activeGeometry()
          result = ["width": geometry.pointSize.width * geometry.scale, "height": geometry.pointSize.height * geometry.scale, "scale": geometry.scale]
        case "touch", "release", "button":
          let hid = try await device.hid.connect()
          let event: SimulatorHIDEvent
          if request.operation == "button" {
            let buttons: [String: SimulatorHIDButton] = ["home": .homeButton, "lock": .lock, "volumeUp": .volumeUp, "volumeDown": .volumeDown]
            guard let button = buttons[request.button ?? ""] else { throw Failure("Unsupported button") }
            if request.press == "long" {
              let name = request.button!
              heldButtons[device.udid, default: [:]][name] = button
              defer { heldButtons[device.udid]?.removeValue(forKey: name) }
              do {
                try await hid.send(event: .button(direction: .down, button: button), logger: device.logger)
                try await Task.sleep(nanoseconds: 600_000_000)
                try await hid.send(event: .button(direction: .up, button: button), logger: device.logger)
              } catch {
                try? await hid.send(event: .button(direction: .up, button: button), logger: device.logger)
                throw error
              }
              output.json(["requestId": request.requestId, "result": result])
              return
            }
            event = .shortButtonPress(button)
          } else if request.operation == "release" {
            if let buttons = heldButtons.removeValue(forKey: device.udid) {
              for button in buttons.values { try? await hid.send(event: .button(direction: .up, button: button), logger: device.logger) }
            }
            let last = contacts.removeValue(forKey: device.udid) ?? .zero
            event = .touch(direction: .up, x: last.x, y: last.y)
          } else {
            guard let x = request.x, let y = request.y, let width = request.width, let height = request.height,
                  x.isFinite, y.isFinite, width > 0, height > 0, x >= 0, y >= 0, x < width, y < height,
                  ["down", "move", "up"].contains(request.phase ?? "") else { throw Failure("Invalid touch coordinates") }
            let geometry = try await device.displays.configuration().activeGeometry()
            let point = CGPoint(x: x / width * geometry.pointSize.width, y: y / height * geometry.pointSize.height)
            event = .touch(direction: request.phase == "up" ? .up : .down, x: point.x, y: point.y)
            if request.phase == "up" { contacts.removeValue(forKey: device.udid) } else { contacts[device.udid] = point }
          }
          try await hid.send(event: event, logger: device.logger)
        case "startStream":
          guard let id = request.streamId, UUID(uuidString: id) != nil, streams[id] == nil else { throw Failure("Invalid stream identifier") }
          let output = self.output
          let consumer = SynchronousDataConsumer { data in
            // One consumer write is one Annex B access unit in the pinned library.
            guard let metadata = try? JSONSerialization.data(withJSONObject: ["streamId": id, "timestamp": Int(ProcessInfo.processInfo.systemUptime * 1_000_000)]) else { return }
            var length = UInt32(metadata.count).littleEndian
            var payload = withUnsafeBytes(of: &length) { Data($0) }
            payload.append(metadata); payload.append(data)
            output.frame(3, payload)
          }
          let config = VideoStreamConfiguration(format: .compressedVideo(withCodec: .h264, transport: .annexB), framesPerSecond: 30, rateControl: .bitrate(4_000_000), scaleFactor: 0.5, keyFrameRate: 1)
          streams[id] = try await device.videoStream.create(configuration: config, to: consumer)
        default: throw Failure("Unsupported operation")
        }
      }
      output.json(["requestId": request.requestId, "result": result])
    } catch { output.json(["requestId": request.requestId, "error": String(describing: error)]) }
  }
}

struct Failure: Error, CustomStringConvertible { let description: String; init(_ value: String) { description = value } }

@main struct SimulatorHelper {
  static func main() async {
    let output = Output(), input = FileHandle.standardInput
    let devices = Devices(output: output)
    // Read exact lengths on a detached executor; EOF ends the helper and all owned connections.
    await Task.detached {
      func read(_ count: Int) -> Data? {
        var data = Data()
        while data.count < count {
          guard let next = try? input.read(upToCount: count - data.count), !next.isEmpty else { return nil }
          data.append(next)
        }
        return data
      }
      while let header = read(5) {
        let length = header.prefix(4).enumerated().reduce(0) { $0 | Int($1.element) << ($1.offset * 8) }
        guard header[4] == 1, length > 0, length <= 1024 * 1024, let payload = read(length), let request = try? JSONDecoder().decode(Request.self, from: payload) else { break }
        await devices.handle(request)
      }
    }.value
    await devices.close()
  }
}
