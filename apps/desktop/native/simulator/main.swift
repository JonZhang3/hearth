import Foundation
import AVFoundation
import CoreSimulator
import FBSimulatorServices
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
  var width: Double?
  var height: Double?
  var button: String?
  var text: String?
  var key: String?
  var streamId: String?
  var fps: Int?
  var streamScale: Double?
  var value: String?
  var gesture: String?
  fileprivate var contacts: [TouchContact]?
}

private struct PreviewGeometry: Equatable {
  let pointSize: CGSize
  let scale: Double
  let quarterTurns: Int
  var transitioning = false
  // The physical device's clockwise turns, which an application may not follow.
  var deviceTurns: Int?

  var payload: [String: Any] {
    var payload: [String: Any] = ["width": pointSize.width * scale, "height": pointSize.height * scale,
                                  "scale": scale, "quarterTurns": quarterTurns, "transitioning": transitioning]
    if let deviceTurns { payload["deviceQuarterTurns"] = deviceTurns }
    return payload
  }
}

private let deviceTurnOrder: [SimulatorDeviceOrientation] = [.portrait, .landscapeRight, .portraitUpsideDown, .landscapeLeft]

private func previewGeometry(_ geometry: SimulatorDisplayGeometry, transitioning: Bool = false) -> PreviewGeometry {
  let turns: [SimulatorDisplayRotation] = [.upright, .clockwise, .upsideDown, .counterclockwise]
  return PreviewGeometry(pointSize: geometry.pointSize, scale: geometry.scale,
                         quarterTurns: turns.firstIndex(of: geometry.rotation) ?? 0,
                         transitioning: transitioning)
}

private func previewGeometry(_ device: Simulator) async throws -> PreviewGeometry {
  let configuration = try await device.displays.configuration()
  do {
    let geometry = try configuration.activeGeometry()
    return previewGeometry(geometry)
  } catch {
    // The active framebuffer falls back to the main screen when display activity is unknown.
    guard case .settled = configuration.phase, case .unknown = configuration.active,
          let screen = device.screenInfo, screen.widthPixels > 0, screen.heightPixels > 0,
          screen.scale > 0 else { throw error }
    let orientation = try? await device.orientation.current()
    let quarterTurns = orientation.flatMap { deviceTurnOrder.firstIndex(of: $0) } ?? 0
    let scale = Double(screen.scale)
    let width = Double(screen.widthPixels) / scale, height = Double(screen.heightPixels) / scale
    let size = quarterTurns % 2 == 0 ? CGSize(width: width, height: height) : CGSize(width: height, height: width)
    return PreviewGeometry(pointSize: size, scale: scale, quarterTurns: quarterTurns)
  }
}

private func previewFramebuffer(_ device: Simulator) async throws -> Framebuffer {
  if isDuo(device), let screen = device.screenInfo {
    let size = CGSize(width: Double(screen.widthPixels), height: Double(screen.heightPixels))
    return try await device.framebuffer.connectActive(fallbackPixelSize: size)
  }
  let configuration = try? await device.displays.configuration(settledWithin: .milliseconds(250))
  if let configuration, (try? configuration.activeGeometry()) != nil {
    return try await device.framebuffer.connect(display: .active)
  }
  return try await device.framebuffer.connect(display: .main)
}

private func isDuo(_ device: Simulator) -> Bool {
  device.device.deviceType?.identifier == "com.apple.CoreSimulator.SimDeviceType.iPhone-Duo"
}

private struct TouchContact: Decodable {
  let id: Int
  let x: Double
  let y: Double
}

private struct TouchFailure: Error {
  let code: String
  let message: String
}

// The HID iterator asks for the next event only after writing the previous one.
// Keep a replaceable move slot for live input.
private actor TouchGesture {
  private var first: [CGPoint]?
  private var move: [CGPoint]?
  private var end: [CGPoint]?
  private var position: [CGPoint]
  private var finished = false
  private var waiter: CheckedContinuation<SimulatorHIDEvent?, Never>?
  private var previousWasSample = false
  private var written = 0
  private var cancelled = false
  // The sender asked past the lift, so every event was written.
  private var drained = false
  // The display had turned or resized by the time of the lift.
  private var changedBeforeLift = false
  private let didWriteDown: (Int) -> Void

  init(_ points: [CGPoint], didWriteDown: @escaping (Int) -> Void) {
    first = points
    position = points
    self.didWriteDown = didWriteDown
  }

  func push(_ phase: String, points: [CGPoint]?) {
    guard !finished, end == nil else { return }
    if let points { position = points }
    if phase == "move" {
      move = position
    } else {
      move = nil
      end = position
      cancelled = phase == "cancel"
    }
    if let waiter {
      self.waiter = nil
      waiter.resume(returning: dequeue())
    }
  }

  private func event(_ points: [CGPoint], direction: SimulatorHIDDirection) -> SimulatorHIDEvent {
    previousWasSample = direction == .down
    if points.count == 2 {
      return .twoFingerTouch(direction: direction, finger1: points[0], finger2: points[1])
    }
    return .touch(direction: direction, x: points[0].x, y: points[0].y)
  }

  private func dequeue() -> SimulatorHIDEvent? {
    if let first {
      self.first = nil
      return event(first, direction: .down)
    }
    if let end {
      self.end = nil
      finished = true
      return event(end, direction: .up)
    }
    if let move {
      self.move = nil
      return event(move, direction: .down)
    }
    return nil
  }

  func next() async throws -> SimulatorHIDEvent? {
    if previousWasSample {
      previousWasSample = false
      written += 1
      if written == 1 { didWriteDown(written) }
    }
    try Task.checkCancellation()
    if let queued = dequeue() { return queued }
    if finished {
      drained = true
      return nil
    }
    return await withCheckedContinuation { waiter = $0 }
  }

  func markChangedBeforeLift() { changedBeforeLift = true }

  func progress() -> (written: Int, cancelled: Bool, drained: Bool, changedBeforeLift: Bool) {
    (written, cancelled, drained, changedBeforeLift)
  }
}

private struct ActiveTouch {
  let gesture: String
  let ids: [Int]
  let size: CGSize
  let quarterTurns: Int
  let queue: TouchGesture
  let delivery: Task<Void, Never>
}

actor Devices {
  let output: Output
  var bootstrap: SimulatorControlBootstrap?
  var devices: [String: Simulator] = [:]
  var streams: [String: any VideoStreamOperation] = [:]
  private var hingeObservers: [String: Task<Void, Never>] = [:]
  private var displayObservers: [String: Task<Void, Never>] = [:]
  // The latest settled geometry the display observer reported, by device.
  private var geometries: [String: PreviewGeometry] = [:]
  // The device orientation, as last read or set here, by device.
  private var orientations: [String: SimulatorDeviceOrientation] = [:]
  // When this helper last turned each device. A read so soon can still
  // return the orientation before the turn.
  private var orientationSetAt: [String: ContinuousClock.Instant] = [:]
  // Bumped by each turn, so a read that began before it is not stored.
  private var orientationGeneration: [String: Int] = [:]
  private var touch: ActiveTouch?
  init(output: Output) { self.output = output }

  func resolve(_ udid: String?) throws -> Simulator {
    guard let udid, UUID(uuidString: udid) != nil else { throw Failure("Invalid device identifier") }
    if let device = devices[udid] { return device }
    if bootstrap == nil { bootstrap = try SimulatorControlBootstrap(configuration: SimulatorControlConfiguration(deviceSetPath: nil, logger: nil)) }
    guard let device = bootstrap?.set.simulator(withUDID: udid) else { throw Failure("Device unavailable") }
    devices[udid] = device
    return device
  }

  private func recentlyTurned(_ udid: String) -> Bool {
    orientationSetAt[udid].map { $0.duration(to: .now) < .milliseconds(1500) } ?? false
  }

  /// Reads the device orientation so a turn made outside this helper, as in
  /// Simulator.app, reaches the preview and the next turn.
  private func refreshOrientation(_ device: Simulator) async {
    let udid = device.udid
    guard !recentlyTurned(udid) else { return }
    let generation = orientationGeneration[udid, default: 0]
    guard let orientation = try? await device.orientation.current(),
          orientationGeneration[udid, default: 0] == generation, !recentlyTurned(udid) else { return }
    orientations[udid] = deviceTurnOrder.contains(orientation) ? orientation : nil
  }

  private func finishTouch() async {
    guard let touch else { return }
    self.touch = nil
    await touch.queue.push("cancel", points: nil)
    await touch.delivery.value
  }

  private func touchResult(_ request: Request, status: String, phase: String? = nil,
                           failure: TouchFailure? = nil, written: Int = 0) -> [String: Any] {
    var result: [String: Any] = ["status": status, "written": written]
    if let id = request.gesture { result["gesture"] = id }
    if let phase { result["phase"] = phase }
    if let failure {
      result["code"] = failure.code
      result["message"] = failure.message
    }
    return result
  }

  private func publishTouch(_ result: [String: Any]) {
    if let data = try? JSONSerialization.data(withJSONObject: result) { output.frame(7, data) }
  }

  private func touchFailure(_ error: Error, code: String) -> TouchFailure {
    (error as? TouchFailure) ?? TouchFailure(code: code, message: String(describing: error))
  }

  private func touchPoints(_ contacts: [TouchContact], request: Request, size: CGSize) throws -> ([Int], [CGPoint]) {
    let sorted = contacts.sorted { $0.id < $1.id }
    guard (1...2).contains(sorted.count), Set(sorted.map(\.id)).count == sorted.count,
          sorted.allSatisfy({ $0.id >= 0 }),
          let width = request.width, let height = request.height,
          width.isFinite, height.isFinite, width > 0, height > 0,
          sorted.allSatisfy({ $0.x >= 0 && $0.x < width && $0.y >= 0 && $0.y < height }) else {
      throw TouchFailure(code: "invalid_contacts", message: "Expected one or two unique contacts inside the simulator screen")
    }
    return (sorted.map(\.id), sorted.map {
      CGPoint(x: $0.x / width * size.width, y: $0.y / height * size.height)
    })
  }

  private func startTouch(_ request: Request, contacts: [TouchContact]) async throws {
    await finishTouch()
    let device: Simulator
    let size: CGSize
    let quarterTurns: Int
    let hid: SimulatorHID
    do {
      device = try resolve(request.udid)
      // Reuse the geometry the preview already reported rather than asking
      // CoreSimulator again on every touch-down. The desktop holds touches
      // while a display transition is pending.
      if let cached = geometries[device.udid], !cached.transitioning {
        size = cached.pointSize
        quarterTurns = cached.quarterTurns
      } else {
        let geometry = try await previewGeometry(device)
        size = geometry.pointSize
        quarterTurns = geometry.quarterTurns
      }
      hid = try await device.hid.connect()
    } catch {
      throw touchFailure(error, code: "input_not_ready")
    }
    let (ids, points) = try touchPoints(contacts, request: request, size: size)
    let gesture = request.gesture ?? ""
    let queue = TouchGesture(points) { [output] written in
      let result: [String: Any] = ["gesture": gesture, "status": "down_written", "phase": "down", "written": written]
      if let data = try? JSONSerialization.data(withJSONObject: result) { output.frame(7, data) }
    }
    let delivery = Task {
      var status = "completed"
      var failure: TouchFailure?
      var deliveryError: Error?
      do {
        let events = AsyncThrowingStream(unfolding: { try await queue.next() })
        try await hid.send(events: events, logger: device.logger)
      } catch {
        status = Task.isCancelled ? "cancelled" : "failed"
        if status == "failed" { failure = touchFailure(error, code: "hid_delivery_failed") }
        deliveryError = error
      }
      let (written, cancelled, drained, changedBeforeLift) = await queue.progress()
      // A tap that opens an application can rotate the display right after the
      // lift. Every event landed on the display it began on, so it completed.
      if status == "failed", drained, !cancelled, !changedBeforeLift,
         case SimulatorDisplayError.changed? = deliveryError as? SimulatorDisplayError {
        (status, failure) = ("completed", nil)
      }
      if status == "completed", cancelled { status = "cancelled" }
      if status == "failed", written > 0 { status = "partial" }
      publishTouch(touchResult(request, status: status, phase: "end", failure: failure, written: written))
      if touch?.queue === queue { touch = nil }
    }
    touch = ActiveTouch(gesture: gesture, ids: ids, size: size, quarterTurns: quarterTurns, queue: queue, delivery: delivery)
  }

  private func sendTouch(_ request: Request) async throws {
    let phase = request.phase
    let gesture = request.gesture ?? ""
    if phase == "cancel" {
      if touch?.gesture == gesture { await finishTouch() }
      return
    }
    let contacts = request.contacts ?? []
    if phase == "down" {
      try await startTouch(request, contacts: contacts)
    } else {
      guard let touch, touch.gesture == gesture, let phase, ["move", "up"].contains(phase) else {
        throw TouchFailure(code: "no_active_touch", message: "The touch gesture has no active down event")
      }
      let (ids, points) = try touchPoints(contacts, request: request, size: touch.size)
      guard ids == touch.ids else {
        throw TouchFailure(code: "contact_ids_changed", message: "Contact IDs must stay fixed until the gesture ends")
      }
      if phase == "up", let latest = geometries[request.udid ?? ""],
         latest.transitioning || latest.pointSize != touch.size || latest.quarterTurns != touch.quarterTurns {
        await touch.queue.markChangedBeforeLift()
      }
      await touch.queue.push(phase, points: points)
    }
  }

  func close() async {
    await finishTouch()
    for observer in hingeObservers.values { observer.cancel() }
    hingeObservers.removeAll()
    for observer in displayObservers.values { observer.cancel() }
    displayObservers.removeAll()
    geometries.removeAll()
    for stream in streams.values { try? await stream.stopStreaming() }
    streams.removeAll()
  }

  func handle(_ request: Request) async {
    if request.operation == "keyFrame" {
      for stream in streams.values {
        (stream as? SimulatorVideoStream)?.requestKeyFrame()
      }
      return
    }
    if request.operation == "touchStream" {
      do { try await sendTouch(request) }
      catch {
        let active = touch.flatMap { $0.gesture == (request.gesture ?? "") ? $0 : nil }
        let progress = await active?.queue.progress()
        let written = progress?.written ?? 0
        publishTouch(touchResult(request, status: written > 0 ? "partial" : "rejected", phase: request.phase,
                                 failure: touchFailure(error, code: "input_not_ready"), written: written))
        if request.phase == "up", active != nil {
          await finishTouch()
        }
      }
      return
    }
    if request.operation == "touchReady" {
      do {
        let device = try resolve(request.udid)
        // Gestures check display geometry when they begin, after the HID connection is ready.
        _ = try await device.hid.connect()
        var result = touchResult(request, status: "ready")
        result["maxContacts"] = 2
        publishTouch(result)
      } catch {
        publishTouch(touchResult(request, status: "unavailable", failure: touchFailure(error, code: "input_not_ready")))
      }
      return
    }
    do {
      var result: [String: Any] = [:]
      if request.operation == "stopStream" {
        if let id = request.streamId {
          hingeObservers.removeValue(forKey: id)?.cancel()
          displayObservers.removeValue(forKey: id)?.cancel()
          geometries.removeAll()
          orientations.removeAll()
          orientationSetAt.removeAll()
          if let stream = streams.removeValue(forKey: id) { try await stream.stopStreaming() }
        }
      } else {
        let device = try resolve(request.udid)
        switch request.operation {
        case "text", "key":
          await finishTouch()
          let hid = try await device.hid.connect()
          if request.operation == "key" {
            let keys: [String: UInt32] = ["Enter": 40, "ForwardDelete": 76, "delete": 42, "Tab": 43, "Escape": 41, "ArrowUp": 82, "ArrowDown": 81, "ArrowLeft": 80, "ArrowRight": 79]
            let edits: [String: UInt32] = ["cut": 27, "copy": 6, "paste": 25, "selectAll": 4, "undo": 29, "redo": 29]
            let name = request.key ?? ""
            if let key = keys[name] {
              try await hid.send(event: .shortKeyPress(key), logger: device.logger)
            } else if let key = edits[name] {
              let modifiers: [UInt32] = name == "redo" ? [227, 225] : [227]
              let events = modifiers.map { SimulatorHIDEvent.keyboard(direction: .down, keyCode: $0) }
                + [.shortKeyPress(key)]
                + modifiers.reversed().map { SimulatorHIDEvent.keyboard(direction: .up, keyCode: $0) }
              try await hid.send(event: .composite(events), logger: device.logger)
            } else { throw Failure("Unsupported key") }
          } else {
            guard let text = request.text, text.utf8.count <= 16384, text.count <= 4096 else { throw Failure("Invalid text") }
            let lower = Array("abcdefghijklmnopqrstuvwxyz1234567890\n\u{1b}\u{8}\t -=[]\\\u{0};'`,./")
            let upper = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()\n\u{1b}\u{8}\t _+{}|\u{0}:\"~<>?")
            // Decide how to deliver the entire committed input before emitting any keys.
            let keyPresses = text.compactMap { character -> (index: Int, shift: Bool)? in
              guard character != "\u{0}" else { return nil }
              let base = lower.firstIndex(of: character)
              guard let index = base ?? upper.firstIndex(of: character) else { return nil }
              return (index, base == nil)
            }
            if keyPresses.count == text.count {
              for (index, shift) in keyPresses {
                let code = UInt32(index + 4)
                var events: [SimulatorHIDEvent] = []
                if shift { events.append(.keyboard(direction: .down, keyCode: 225)) }
                events.append(.shortKeyPress(code))
                if shift { events.append(.keyboard(direction: .up, keyCode: 225)) }
                try await hid.send(event: .composite(events), logger: device.logger)
              }
            } else if let udid = request.udid {
              result["textPasteNeedsMenu"] = try await !SimulatorTextPaste.insert(text, on: device, udid: udid, hid: hid)
            }
          }
        case "hinge":
          guard isDuo(device), let value = request.value, let degrees = Double(value) else {
            throw Failure("Invalid simulator hinge angle")
          }
          await finishTouch()
          try await device.hinge.set(SimulatorHingeAngle(degrees: degrees))
        case "rotate":
          await finishTouch()
          // A read right after a turn can still return the orientation before
          // it, so quick presses go on from the turn made here.
          let orientation: SimulatorDeviceOrientation?
          if recentlyTurned(device.udid), let known = orientations[device.udid] {
            orientation = known
          } else {
            orientation = try await device.orientation.current()
          }
          // A flat or unknown device turns on from what the display shows.
          let turns = orientation.flatMap { deviceTurnOrder.firstIndex(of: $0) } ?? geometries[device.udid]?.quarterTurns ?? 0
          let next = deviceTurnOrder[(turns + 1) % 4]
          orientationGeneration[device.udid, default: 0] += 1
          orientations[device.udid] = nil
          try await device.orientation.set(next)
          orientations[device.udid] = next
          orientationSetAt[device.udid] = .now
        case "softwareKeyboard":
          try await device.preferences.apply(.hardwareKeyboard(request.value != "on"))
        case "slowAnimations":
          try await device.preferences.apply(.slowAnimations(request.value == "on"))
        case "settings":
          var slow: UInt64 = 0
          try device.device.darwinNotificationGetState(&slow, name: "com.apple.UIKit.SimulatorSlowMotionAnimationState")
          result["value"] = slow != 0 ? "on" : "off"
        case "describe":
          result = try await previewGeometry(device).payload
        case "button":
          await finishTouch()
          let buttons: [String: SimulatorHIDButton] = ["home": .homeButton, "lock": .lock, "volumeUp": .volumeUp, "volumeDown": .volumeDown]
          guard let button = buttons[request.button ?? ""] else { throw Failure("Unsupported button") }
          let hid = try await device.hid.connect()
          try await hid.send(event: .shortButtonPress(button), logger: device.logger)
        case "startStream", "startFixedStream":
          guard let id = request.streamId, UUID(uuidString: id) != nil else { throw Failure("Invalid stream identifier") }
          let fixed = request.operation == "startFixedStream"
          // A restart replaces the encoder, for a fixed cadence or a new scale.
          if let previous = streams[id] {
            try await previous.stopStreaming()
            streams.removeValue(forKey: id)
          }
          let output = self.output
          let consumer = SynchronousDataConsumer { data in
            // One consumer write is one Annex B access unit in the pinned library.
            guard let metadata = try? JSONSerialization.data(withJSONObject: ["streamId": id, "timestamp": Int(ProcessInfo.processInfo.systemUptime * 1_000_000)]) else { return }
            var length = UInt32(metadata.count).littleEndian
            var payload = withUnsafeBytes(of: &length) { Data($0) }
            payload.append(metadata); payload.append(data)
            output.frame(3, payload)
          }
          let fps = request.fps == 30 ? 30 : 60
          let config = VideoStreamConfiguration(
            format: .compressedVideo(withCodec: .h264, transport: .annexB),
            framesPerSecond: fixed ? fps : nil,
            rateControl: .bitrate(12_000_000),
            scaleFactor: request.streamScale ?? 1,
            keyFrameRate: 4)
          let framebuffer = try await previewFramebuffer(device)
          streams[id] = try await SimulatorVideoStream.start(
            framebuffer: framebuffer, configuration: config, to: consumer, logger: device.logger,
            maximumChangedFramesPerSecond: UInt(fps))
          if isDuo(device), hingeObservers[id] == nil {
            hingeObservers[id] = Task {
              do {
                for try await angle in try await device.hinge.angles() {
                  if let data = try? JSONEncoder().encode(angle.degrees) { output.frame(8, data) }
                }
              } catch {
                if !Task.isCancelled { device.logger.log("Simulator hinge feedback unavailable: \(error)") }
              }
            }
          }
          if displayObservers[id] == nil {
            displayObservers[id] = Task {
              var previous: PreviewGeometry?
              func publish(_ geometry: PreviewGeometry) {
                var geometry = geometry
                geometry.deviceTurns = orientations[device.udid].flatMap { deviceTurnOrder.firstIndex(of: $0) }
                geometries[device.udid] = geometry
                guard geometry != previous else { return }
                previous = geometry
                if let data = try? JSONSerialization.data(withJSONObject: geometry.payload) {
                  output.frame(4, data)
                }
              }
              if isDuo(device) {
                for await configuration in device.displays.configurations() {
                  switch configuration.phase {
                  case .transitioning(let incoming):
                    if let incoming { publish(previewGeometry(incoming.geometry, transitioning: true)) }
                  case .settled:
                    if let geometry = try? configuration.activeGeometry() { publish(previewGeometry(geometry)) }
                  @unknown default:
                    break
                  }
                }
              } else {
                // The device orientation lets the preview turn with a device whose
                // application stays upright. Read it apart from the display, now
                // and then, and whenever the display turns.
                var polls = 0
                var lastTurns: Int?
                while !Task.isCancelled {
                  if polls > 0 { try? await Task.sleep(for: .milliseconds(250)) }
                  guard !Task.isCancelled else { break }
                  polls += 1
                  guard let geometry = try? await previewGeometry(device) else { continue }
                  publish(geometry)
                  if polls % 8 == 1 || geometry.quarterTurns != lastTurns {
                    await refreshOrientation(device)
                    publish(geometry)
                  }
                  lastTurns = geometry.quarterTurns
                }
              }
            }
          }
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
    if CommandLine.arguments.count == 4, CommandLine.arguments[1] == "--export-mp4" {
      do {
        let asset = AVURLAsset(url: URL(fileURLWithPath: CommandLine.arguments[2]))
        guard let exporter = AVAssetExportSession(asset: asset, presetName: AVAssetExportPresetPassthrough) else {
          throw Failure("Could not create the simulator recording exporter")
        }
        try await exporter.export(to: URL(fileURLWithPath: CommandLine.arguments[3]), as: .mp4)
      } catch {
        FileHandle.standardError.write(Data("\(error)\n".utf8))
        exit(EXIT_FAILURE)
      }
      return
    }
    let resources = URL(fileURLWithPath: CommandLine.arguments[0]).deletingLastPathComponent()
    let bundled = resources.deletingLastPathComponent().appendingPathComponent("Resources/Simulator")
    BundledResources.hostDirectoryPath = FileManager.default.fileExists(atPath: bundled.path) ? bundled.path : resources.path
    let output = Output(), input = FileHandle.standardInput
    let devices = Devices(output: output)
    // Device controls such as text paste and rotation can take seconds. Run them
    // in order on their own task so live touches and key-frame requests keep flowing.
    // Keys and buttons are single HID events: they stay inline with touches so a
    // Home press cannot land after, and cancel, a gesture the user began later.
    let (controls, controlQueue) = AsyncStream<Request>.makeStream()
    let control = Task {
      for await request in controls { await devices.handle(request) }
    }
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
        switch request.operation {
        case "keyFrame", "touchStream", "touchReady", "key", "button":
          await devices.handle(request)
        default:
          controlQueue.yield(request)
        }
      }
    }.value
    controlQueue.finish()
    await control.value
    await devices.close()
  }
}
