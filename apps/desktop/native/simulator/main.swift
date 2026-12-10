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
  var displayID: String?
  var displayGeneration: UInt64?
  var displayObservedAt: UInt64?
  // The physical device's clockwise turns, which an application may not follow.
  var deviceTurns: Int?

  var payload: [String: Any] {
    var payload: [String: Any] = ["width": pointSize.width * scale, "height": pointSize.height * scale,
                                  "scale": scale, "quarterTurns": quarterTurns, "transitioning": transitioning]
    if let deviceTurns { payload["deviceQuarterTurns"] = deviceTurns }
    if let displayID { payload["displayId"] = displayID }
    if let displayGeneration { payload["displayGeneration"] = displayGeneration }
    if let displayObservedAt { payload["displayObservedAt"] = displayObservedAt }
    return payload
  }
}

private func previewUptime() -> UInt64 {
  UInt64(ProcessInfo.processInfo.systemUptime * 1_000_000)
}

// The stream calls mounted only after completing the previous encoder's
// output. Encoded packets therefore keep the provenance of their own surface
// even when configuration reports and video reach the desktop out of order.
private final class PreviewSurface: @unchecked Sendable {
  private let lock = NSLock()
  private var metadata: [String: Any] = [:]

  func mounted(_ size: CGSize, displayID: String?) {
    lock.lock(); defer { lock.unlock() }
    metadata = ["mount": previewUptime(),
                "surfaceWidth": Int(size.width), "surfaceHeight": Int(size.height)]
    if let displayID { metadata["displayId"] = displayID }
  }

  func packet(stream: String, feed: String? = nil) -> Data? {
    lock.lock(); defer { lock.unlock() }
    var packet = metadata
    packet["streamId"] = stream
    packet["timestamp"] = previewUptime()
    if let feed { packet["feed"] = feed }
    return try? JSONSerialization.data(withJSONObject: packet)
  }

  func consumer(output: Output, stream: String, feed: String? = nil) -> SynchronousDataConsumer {
    SynchronousDataConsumer { data in
      // Each write from the pinned encoder is one Annex B access unit.
      guard let metadata = self.packet(stream: stream, feed: feed) else { return }
      var length = UInt32(metadata.count).littleEndian
      var payload = withUnsafeBytes(of: &length) { Data($0) }
      payload.append(metadata); payload.append(data)
      output.frame(3, payload)
    }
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
  private var duoStreams: [String: [SimulatorVideoStream]] = [:]
  private var duoStarts: [String: [Task<Void, Never>]] = [:]
  private var hingeObservers: [String: Task<Void, Never>] = [:]
  private var displayObservers: [String: Task<Void, Never>] = [:]
  // The latest settled geometry the display observer reported, by device.
  private var geometries: [String: PreviewGeometry] = [:]
  // The latest geometry the desktop was sent, by device.
  private var publishedGeometries: [String: PreviewGeometry] = [:]
  // The device orientation, as last read or set here, by device.
  private var orientations: [String: SimulatorDeviceOrientation] = [:]
  // When this helper last began turning each device, in system uptime. A
  // read so soon can still return the orientation before the turn.
  private var orientationSetAt: [String: TimeInterval] = [:]
  // How many subscriptions follow each device's orientation as the simulator
  // pushes it.
  private var orientationStreams: [String: Int] = [:]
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

  private func pushesOrientation(_ udid: String) -> Bool { orientationStreams[udid] != nil }

  private func recentlyTurned(_ udid: String) -> Bool {
    orientationSetAt[udid].map { ProcessInfo.processInfo.systemUptime - $0 < 1.5 } ?? false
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

  /// Reports a device turn the active display does not follow, as on the
  /// Home Screen, which changes no display configuration.
  private func publishDeviceTurns(_ udid: String) {
    guard var geometry = publishedGeometries[udid] else { return }
    let turns = orientations[udid].flatMap { deviceTurnOrder.firstIndex(of: $0) }
    guard turns != nil, geometry.deviceTurns != turns else { return }
    geometry.deviceTurns = turns
    publishedGeometries[udid] = geometry
    if let data = try? JSONSerialization.data(withJSONObject: geometry.payload) { output.frame(4, data) }
  }

  /// Follows a device turned elsewhere, as in Simulator.app or Device Hub:
  /// as the simulator pushes each turn, or where it pushes none, by reading
  /// the orientation now and then, which runs a process on the device.
  private func followDeviceTurns(_ device: Simulator) async {
    let udid = device.udid
    while !Task.isCancelled {
      if let samples = try? await device.orientation.changes() {
        orientationStreams[udid, default: 0] += 1
        // The first sample can predate the subscription, so a read made
        // after subscribing stands in for it.
        var newest = ProcessInfo.processInfo.systemUptime
        await refreshOrientation(device)
        publishDeviceTurns(udid)
        do {
          for try await sample in samples where sample.timestamp > newest {
            newest = sample.timestamp
            // A turn made here before a later one would undo the later one.
            if let setAt = orientationSetAt[udid], sample.timestamp < setAt { continue }
            orientationGeneration[udid, default: 0] += 1
            orientations[udid] = deviceTurnOrder.contains(sample.orientation) ? sample.orientation : nil
            publishDeviceTurns(udid)
          }
        } catch {
          if !Task.isCancelled { device.logger.log("Simulator orientation feedback ended: \(error)") }
        }
        orientationStreams[udid] = orientationStreams[udid].flatMap { $0 > 1 ? $0 - 1 : nil }
      } else {
        await refreshOrientation(device)
        publishDeviceTurns(udid)
      }
      try? await Task.sleep(for: .seconds(2))
    }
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

  private func stopDuoStreams(_ id: String) async {
    let starts = duoStarts.removeValue(forKey: id) ?? []
    starts.forEach { $0.cancel() }
    for stream in duoStreams.removeValue(forKey: id) ?? [] {
      try? await stream.stopStreaming()
    }
  }

  private func startDuoStreams(_ device: Simulator, id: String, config: VideoStreamConfiguration) async throws -> Bool {
    let configuration = try await device.displays.configuration()
    let displays = configuration.displays.filter(\.isIntegrated)
    guard displays.count == 2 else { return false }
    var capture: [(SimulatorDisplay, Framebuffer)] = []
    for display in displays {
      capture.append((display, try await device.framebuffer.connect(display: .display(uniqueID: display.uniqueID))))
    }
    // An unlit display can attach with no IOSurface. Let each encoder await its
    // own first surface so the other display and the control channel can start.
    let output = self.output
    let logger = device.logger
    for (display, framebuffer) in capture {
      let size = display.geometry.surfacePixelSize
      let source = PreviewSurface()
      source.mounted(size, displayID: display.uniqueID)
      let feed = display.uniqueID
      let stream = SimulatorVideoStream(framebuffer: framebuffer, configuration: config, logger: logger)
      let consumer = source.consumer(output: output, stream: id, feed: feed)
      duoStreams[id, default: []].append(stream)
      duoStarts[id, default: []].append(Task {
        guard !Task.isCancelled else { return }
        do { try await stream.startStreaming(consumer) }
        catch {
          if !Task.isCancelled { logger.log("Simulator preview feed \(feed) failed: \(error)") }
        }
        if Task.isCancelled { try? await stream.stopStreaming() }
      })
    }
    return true
  }

  func close() async {
    await finishTouch()
    for observer in hingeObservers.values { observer.cancel() }
    hingeObservers.removeAll()
    for observer in displayObservers.values { observer.cancel() }
    displayObservers.removeAll()
    geometries.removeAll()
    publishedGeometries.removeAll()
    for id in Array(duoStreams.keys) { await stopDuoStreams(id) }
    for stream in streams.values { try? await stream.stopStreaming() }
    streams.removeAll()
  }

  func handle(_ request: Request) async {
    if request.operation == "keyFrame" {
      for stream in streams.values {
        (stream as? SimulatorVideoStream)?.requestKeyFrame()
      }
      for stream in duoStreams.values.flatMap({ $0 }) { stream.requestKeyFrame() }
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
          publishedGeometries.removeAll()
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
          // it, so quick presses go on from the turn made here. A pushed
          // orientation is current.
          let orientation: SimulatorDeviceOrientation?
          if recentlyTurned(device.udid) || pushesOrientation(device.udid), let known = orientations[device.udid] {
            orientation = known
          } else {
            orientation = try await device.orientation.current()
          }
          // A flat or unknown device turns on from what the display shows.
          let turns = orientation.flatMap { deviceTurnOrder.firstIndex(of: $0) } ?? geometries[device.udid]?.quarterTurns ?? 0
          let next = deviceTurnOrder[(turns + 1) % 4]
          orientationGeneration[device.udid, default: 0] += 1
          orientations[device.udid] = nil
          orientationSetAt[device.udid] = ProcessInfo.processInfo.systemUptime
          try await device.orientation.set(next)
          orientations[device.udid] = next
          publishDeviceTurns(device.udid)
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
          await stopDuoStreams(id)
          // A restart replaces the encoder, for a fixed cadence or a new scale.
          if let previous = streams[id] {
            try await previous.stopStreaming()
            streams.removeValue(forKey: id)
          }
          let output = self.output
          let surface = PreviewSurface()
          let consumer = surface.consumer(output: output, stream: id)
          let fps = request.fps == 30 ? 30 : 60
          let config = VideoStreamConfiguration(
            format: .compressedVideo(withCodec: .h264, transport: .annexB),
            framesPerSecond: fixed ? fps : nil,
            rateControl: .bitrate(12_000_000),
            scaleFactor: request.streamScale ?? 1,
            keyFrameRate: 4)
          let dual: Bool
          if isDuo(device) {
            dual = (try? await startDuoStreams(device, id: id, config: config)) == true
          } else {
            dual = false
          }
          if !dual {
            let framebuffer = try await previewFramebuffer(device)
            let onMount: (@Sendable (CGSize, String?) -> Void)?
            if isDuo(device) {
              onMount = { size, displayID in surface.mounted(size, displayID: displayID) }
            } else {
              onMount = nil
            }
            streams[id] = try await SimulatorVideoStream.start(
              framebuffer: framebuffer, configuration: config, to: consumer, logger: device.logger,
              onSurfaceMounted: onMount)
          }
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
                var published = geometry
                published.displayObservedAt = previewUptime()
                if previous?.displayID != geometry.displayID || previous?.transitioning == true && !geometry.transitioning {
                  for stream in duoStreams[id] ?? [] { stream.requestKeyFrame() }
                }
                previous = geometry
                publishedGeometries[device.udid] = published
                if let data = try? JSONSerialization.data(withJSONObject: published.payload) {
                  output.frame(4, data)
                }
              }
              let following = Task { await followDeviceTurns(device) }
              defer { following.cancel() }
              await withTaskCancellationHandler {
                if isDuo(device) {
                  // Only display changes are observed, so start from the
                  // device's current orientation.
                  await refreshOrientation(device)
                  for await configuration in device.displays.configurations() {
                    switch configuration.phase {
                    case .transitioning(let incoming):
                      if let incoming {
                        var geometry = previewGeometry(incoming.geometry, transitioning: true)
                        geometry.displayID = incoming.uniqueID
                        geometry.displayGeneration = configuration.generation
                        publish(geometry)
                      } else if var geometry = previous {
                        geometry.transitioning = true
                        geometry.displayGeneration = configuration.generation
                        publish(geometry)
                      }
                    case .settled:
                      if let active = try? configuration.activeGeometry() {
                        var geometry = previewGeometry(active)
                        geometry.displayID = (try? configuration.activeDisplay())?.uniqueID
                        // A display turns after the device. Unless the turn was
                        // pushed, read the device first and publish both at once.
                        if let previous, previous.displayID == geometry.displayID, previous.quarterTurns != geometry.quarterTurns,
                           !pushesOrientation(device.udid) {
                          await refreshOrientation(device)
                        }
                        geometry.displayGeneration = configuration.generation
                        publish(geometry)
                      }
                    @unknown default:
                      break
                    }
                  }
                } else {
                  // The device orientation lets the preview turn with a device
                  // whose application stays upright. It is followed apart from
                  // the display, which is read now and then.
                  var lastTurns: Int?
                  var first = true
                  while !Task.isCancelled {
                    if !first { try? await Task.sleep(for: .milliseconds(250)) }
                    first = false
                    guard !Task.isCancelled else { break }
                    guard let geometry = try? await previewGeometry(device) else { continue }
                    // A display turns after the device. Unless the turn was
                    // pushed, read the device first and publish both at once.
                    if let lastTurns, geometry.quarterTurns != lastTurns, !pushesOrientation(device.udid) {
                      await refreshOrientation(device)
                    }
                    publish(geometry)
                    lastTurns = geometry.quarterTurns
                  }
                }
              } onCancel: { following.cancel() }
            }
          }
        default: throw Failure("Unsupported operation")
        }
      }
      output.json(["requestId": request.requestId, "result": result])
    } catch { output.json(["requestId": request.requestId, "error": String(describing: error)]) }
  }
}

/// joinRecordings plays the movies of a foldable's screens one after
/// another, as each faced the user in turn: each piece plays seconds of its
/// movie from start, or the rest of it for none. Each shows upright, fitted
/// within the largest of them on black: the screens differ in size and
/// shape.
func joinRecordings(_ movies: [(url: URL, start: Double, seconds: Double)], to output: URL, as type: AVFileType) async throws {
  let composition = AVMutableComposition()
  guard let track = composition.addMutableTrack(withMediaType: .video, preferredTrackID: kCMPersistentTrackID_Invalid) else {
    throw Failure("Could not create the simulator recording composition")
  }
  var parts: [(range: CMTimeRange, upright: CGAffineTransform, size: CGSize)] = []
  var at = CMTime.zero
  // The composition reads its sources as it is read: keep them open.
  var assets: [URL: AVURLAsset] = [:]
  for movie in movies {
    let asset = assets[movie.url] ?? AVURLAsset(url: movie.url)
    assets[movie.url] = asset
    guard let source = try await asset.loadTracks(withMediaType: .video).first else { continue }
    let (range, natural, transform) = try await source.load(.timeRange, .naturalSize, .preferredTransform)
    let start = CMTime(seconds: movie.start, preferredTimescale: 600)
    // A piece of unknown length plays the rest of its movie.
    let end = movie.seconds > 0 ? start + CMTime(seconds: movie.seconds, preferredTimescale: 600) : range.end
    guard end > start else { continue }
    // simctl writes a picture only as the screen changes: the piece opens
    // on the picture showing at its start, however long before it came.
    // Samples are timed in the movie's media; a movie that starts with an
    // empty edit shows them later in its track.
    let shift = try await source.load(.segments).first(where: { !$0.isEmpty }).map {
      $0.timeMapping.target.start - $0.timeMapping.source.start
    } ?? .zero
    if let cursor = source.makeSampleCursor(presentationTimeStamp: start - shift) {
      if cursor.presentationTimeStamp + shift > start {
        cursor.stepInPresentationOrder(byCount: -1)
      }
      // From the first picture after the piece starts, each at its time.
      var next = cursor.presentationTimeStamp + shift
      let frame = min(cursor.currentSampleDuration, CMTime(value: 1, timescale: 60))
      if next <= start {
        if frame > .zero {
          try track.insertTimeRange(CMTimeRange(start: next, duration: frame), of: source, at: at)
        }
        next = cursor.stepInPresentationOrder(byCount: 1) == 1 ? cursor.presentationTimeStamp + shift : end
      } else if frame > .zero, next - start >= frame {
        // Nothing showed yet: the first picture opens the piece rather
        // than the black of an empty one.
        try track.insertTimeRange(CMTimeRange(start: next, duration: frame), of: source, at: at)
      }
      if next < min(end, range.end) {
        let place = at + (next - start)
        if track.timeRange.end < place {
          track.insertEmptyTimeRange(CMTimeRange(start: track.timeRange.end, end: place))
        }
        try track.insertTimeRange(CMTimeRange(start: next, end: min(end, range.end)), of: source, at: place)
      }
    }
    let pieceEnd = at + (end - start)
    if track.timeRange.end < pieceEnd {
      track.insertEmptyTimeRange(CMTimeRange(start: track.timeRange.end, end: pieceEnd))
    }
    // simctl turns a picture without moving it back into view.
    let bounds = CGRect(origin: .zero, size: natural).applying(transform)
    parts.append((CMTimeRange(start: at, end: pieceEnd), transform.concatenating(CGAffineTransform(translationX: -bounds.minX, y: -bounds.minY)), bounds.size))
    at = pieceEnd
  }
  // The first of the largest screens sets the video's size.
  guard let largest = parts.reduce(nil, { (best: (range: CMTimeRange, upright: CGAffineTransform, size: CGSize)?, part) in
    guard let best, best.size.width * best.size.height >= part.size.width * part.size.height else { return part }
    return best
  }) else {
    throw Failure("The simulator recording has no video")
  }
  let canvas = CGSize(width: (largest.size.width / 2).rounded() * 2, height: (largest.size.height / 2).rounded() * 2)
  let video = AVMutableVideoComposition()
  video.renderSize = canvas
  video.frameDuration = CMTime(value: 1, timescale: 60)
  video.instructions = parts.map { part in
    let scale = min(canvas.width / part.size.width, canvas.height / part.size.height)
    let fitted = part.upright
      .concatenating(CGAffineTransform(scaleX: scale, y: scale))
      .concatenating(CGAffineTransform(translationX: (canvas.width - part.size.width * scale) / 2, y: (canvas.height - part.size.height * scale) / 2))
    let layer = AVMutableVideoCompositionLayerInstruction(assetTrack: track)
    layer.setTransform(fitted, at: part.range.start)
    let instruction = AVMutableVideoCompositionInstruction()
    instruction.timeRange = part.range
    instruction.backgroundColor = CGColor(gray: 0, alpha: 1)
    instruction.layerInstructions = [layer]
    return instruction
  }
  let reader = try AVAssetReader(asset: composition)
  let pictures = AVAssetReaderVideoCompositionOutput(videoTracks: [track], videoSettings: [kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA])
  pictures.videoComposition = video
  reader.add(pictures)
  let writer = try AVAssetWriter(outputURL: output, fileType: type)
  let input = AVAssetWriterInput(mediaType: .video, outputSettings: [
    AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: Int(canvas.width), AVVideoHeightKey: Int(canvas.height),
  ])
  writer.add(input)
  guard reader.startReading(), writer.startWriting() else {
    throw reader.error ?? writer.error ?? Failure("Could not join the simulator recording")
  }
  writer.startSession(atSourceTime: .zero)
  while let picture = pictures.copyNextSampleBuffer() {
    while !input.isReadyForMoreMediaData { try await Task.sleep(nanoseconds: 2_000_000) }
    guard input.append(picture) else { break }
  }
  if reader.status == .failed || writer.status == .failed {
    reader.cancelReading()
    writer.cancelWriting()
    throw reader.error ?? writer.error ?? Failure("Could not join the simulator recording")
  }
  input.markAsFinished()
  // The last picture shows until the recording ended.
  writer.endSession(atSourceTime: at)
  await writer.finishWriting()
  if writer.status != .completed {
    throw writer.error ?? Failure("Could not join the simulator recording")
  }
  withExtendedLifetime(assets) {}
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
    if CommandLine.arguments.count >= 4, CommandLine.arguments[1] == "--join" {
      do {
        let output = URL(fileURLWithPath: CommandLine.arguments[2])
        // Each piece is a movie, the second into it the piece starts at, and its length.
        let values = Array(CommandLine.arguments[3...])
        guard values.count % 3 == 0 else { throw Failure("Give each piece as a movie, its start and its length") }
        let movies = stride(from: 0, to: values.count, by: 3).map {
          (url: URL(fileURLWithPath: values[$0]), start: Double(values[$0 + 1]) ?? 0, seconds: Double(values[$0 + 2]) ?? 0)
        }
        try await joinRecordings(movies, to: output, as: output.pathExtension.lowercased() == "mp4" ? .mp4 : .mov)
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
