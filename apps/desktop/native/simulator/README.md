# Simulator helper

This development helper supplies iOS H.264 preview and HID input to the Runtime's
simulator driver. Control messages and video access units use separate frame types
on stdout. stderr is never parsed as protocol data.

## Build

Use a local checkout of the MIT-licensed [idb source](https://github.com/facebook/idb)
at commit `ae6f25256f48bfa48a0f302801cbc682914c2c4b`. No proprietary application code or
binary is used. The build script copies the dependency's license beside the helper.

In that checkout, run:

```sh
./build.sh build libraries
./build.sh build library-package
```

Then, from the Hearth repository:

```sh
HEARTH_SIMULATOR_SOURCE=/absolute/path/to/idb node scripts/build-simulator-macos.cjs
bun run --cwd apps/desktop dev
```

The script validates the dependency commit and produces
`.native/simulator/arm64/hearth-simulator` on Apple Silicon. Desktop development
resolves that location automatically. `HEARTH_SIMULATOR_HELPER` selects an explicit
helper for standalone Runtime use. Xcode must provide an installed iOS runtime.

The current dependency package and helper target macOS 15.0. This is an implementation
limitation, not a claim that simulator integration requires macOS 15. Compatibility
with macOS 13.5–14 and Intel still requires dependency adaptation and validation.
Do not lower the linker target alone and claim compatibility. The current Forge
configuration does not distribute this helper; release signing, sandboxing and
packaging remain pending.

## Protocol

Each frame starts with a four-byte little-endian payload length, followed by one
byte for its type, then the payload. The length excludes the type byte.

- Type 1: JSON request or response, at most 1 MiB. Requests contain `requestId`
  and `operation`. Responses contain the same ID and `result` or `error`.
- Type 3: one H.264 Annex B access unit, at most 8 MiB. Its payload begins with a
  four-byte metadata length, then JSON `{ streamId, timestamp }`, then video bytes.
  Timestamps are monotonic microseconds. Parameter sets accompany IDR frames.

Operations currently implemented: `hello`, `describe`, `touch`, `release`, `button`,
`text`, `key`, `startStream`, and `stopStream`. `hello` negotiates protocol version 1.
Text input supports the HID ASCII mapping and reports accepted and dropped counts.
Input is never replayed after a timeout or helper crash.

Runtime serializes device mutations. Main brokers credit-limited MessagePorts;
Renderer decodes with WebCodecs without putting frames in React state. Hidden
previews close their connection. Detach and Runtime shutdown release touch state.

## Delivery status

The development implementation includes typed contracts, Thread ownership and a
four-device limit, durable reconnect intent, local device discovery and boot,
manual touch/keyboard/hardware input, screenshot save, H.264 display, resizing,
fit/zoom, device tabs, and capability-aware controls. Android uses verified emulator
transports, adb input and an incremental Annex B parser for screenrecord output.
Android has not been exercised against a real AVD in this development environment.

The feature specification in `docs/mobile-device-simulator.md` is broader than this
implementation. The following work is **not implemented** and remains required:

- IOSurface presentation and fallback negotiation;
- native helper sandbox, toolchain identity generations and release packaging;
- Agent consent, control arbitration and tools for all four Providers;
- deployment, recording and artifact finalization;
- builds, app logs, accessibility inspection and debugging;
- Android airplane-mode restoration and multi-touch;
- boot cancellation, owned-device idle cleanup and complete restart recovery;
- Intel and older macOS compatibility, Android end-to-end validation, and the full
  UI accessibility/keyboard/visual acceptance matrix.

Do not treat development preview availability as completion of the feature plan.

## Verification record

Development checks on 2026-10-18:

- Monorepo typecheck passed.
- Ten simulator tests passed, covering ownership, coordinates, malformed frames,
  incremental H.264 parsing, stream replacement and shutdown input release.
- All 60 storage tests passed with migration 20.
- The arm64 helper compiled and signed ad hoc. An owned iOS 18.6 test simulator
  returned dimensions, acknowledged HID requests and produced H.264 access units.
  The Electron panel displayed its home screen. End-to-end click effects were not
  conclusively verified because the UI automation surface lost its window binding.
- The full Bun suite reported 2,246 passes, 27 skips and six failures. The same six
  failures reproduced in an isolated HEAD archive before these edits. The later
  simulator tests were also run separately after being added.
- The standalone Node test batch and all 90 Chat branching tests passed. Chat queue
  tests failed and did not terminate; a focused failure was
  `TypeError: adapter.hasSession is not a function`, also reproduced on HEAD. That
  hanging test process was stopped. The full test command is therefore not green.
- The isolated desktop process and the owned test simulator were stopped; the test
  simulator was deleted. Existing user simulators were not removed.

Android, Intel, macOS 13.5–14, production packaging, native surface delivery and
Provider tool behavior have not been validated.
