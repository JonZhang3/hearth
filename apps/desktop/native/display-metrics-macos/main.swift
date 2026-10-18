import Foundation
import CoreGraphics

// Read display dimensions without loading the simulator backend or requiring Xcode.
if let argument = CommandLine.arguments.dropFirst().first, let id = UInt32(argument) {
  let size = CGDisplayScreenSize(id)
  let bounds = CGDisplayBounds(id)
  if size.width > 0, size.height > 0,
     let data = try? JSONSerialization.data(withJSONObject: ["width": size.width, "pointsWidth": bounds.width]) {
    try? FileHandle.standardOutput.write(contentsOf: data)
  }
}
