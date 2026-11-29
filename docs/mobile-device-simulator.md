# Mobile Device Simulator Implementation

> Historical Electron implementation and measurements. For current development and verification, see the [Native guide](../apps/desktop/README.md).

## Feature definition

The Mobile Device Simulator lets users and Agents run, view, and interact with local iOS simulators and Android emulators inside Hearth. A live device panel appears in the Workspace right Sidebar and remains associated with its Chat Thread when the user switches tabs or Workspaces.

The panel is interactive: users can click controls, drag and swipe, type supported text, press hardware buttons, capture screenshots, and record the device screen. Agents operate the same device through typed tools, so manual and automated actions share application state.

This specification defines the feature behavior and implementation requirements. Device execution is local. iOS requires macOS and Xcode with a simulator runtime; Android requires Android SDK platform-tools, the emulator launcher, a system image, and a configured Android Virtual Device (AVD). Physical devices and remote device hosts are outside this implementation scope.

## Functional scope

| Capability               | iOS                                                          | Android                                                                        |
| ------------------------ | ------------------------------------------------------------ | ------------------------------------------------------------------------------ |
| Environment diagnosis    | Active Xcode, CoreSimulator, installed runtimes and devices  | SDK paths, adb, emulator launcher, system images and AVDs                      |
| Device management        | List, boot, attach, detach, restart and shut down            | List AVDs and running transports, boot, attach, detach, restart and shut down  |
| Live interactive display | H.264 video; optional native surface display                 | H.264 video from screenrecord                                                  |
| Pointer interaction      | Tap, long press, swipe, continuous drag and two-finger paths | Tap, long press, swipe, continuous drag and supported two-finger paths         |
| Text and keyboard        | Native helper text and HID input                             | Filtered printable ASCII and supported Android key events                      |
| Hardware controls        | Home, lock and supported volume buttons                      | Home, back, recents, lock and supported volume buttons                         |
| Orientation              | Read orientation and rotate                                  | Observe orientation changes and recreate the stream; no baseline rotate action |
| App deployment           | Install and launch a built `.app`                            | Install and launch a built `.apk` with an explicit package ID                  |
| Screenshots              | PNG capture and save                                         | PNG capture and save                                                           |
| Recording                | Simulator video recording and file finalization              | H.264 capture with host-side MP4 finalization                                  |
| Accessibility inspection | Visible tree, attribute match and point query                | Unavailable in the baseline driver                                             |
| Build assistance         | Asynchronous Xcode build and status tools                    | Use the project's existing build tools                                         |
| Logs                     | App process logs and crash reports                           | App process logcat and managed-runtime crash reports                           |
| Debugging                | LLDB attach, pause, resume, stack, variables and breakpoints | Unavailable in the baseline driver                                             |
| Offline testing          | No dedicated airplane-mode action                            | Airplane-mode toggle with restoration                                          |

Expose each capability independently. Hide unsupported controls and omit unsupported tool actions from schemas. A shared panel must not imply identical platform behavior.

## User experience

### Open and attach

Place the device action in the main content header between the command control and the right Sidebar toggle. Activating it opens an ordinary Devices resource tab in the existing right Sidebar. The tab supports closing, reordering, and dragging between the Sidebar and main content groups; it is not a fixed tool like Files or Source Control. Reopening an existing device tab preserves its user-selected location. Reuse the Sidebar width and visibility state; do not add a second panel inside Chat View. Opening the panel shows attached devices or a device picker. Each row displays platform, device name, OS version and current state. Keep configured but stopped devices selectable; selecting one offers a boot action.

If prerequisites are missing, show the specific missing component and a recheck action. Opening settings or installation instructions is safe; SDK downloads, runtime installation and toolchain changes require an explicit user action.

Support up to four device attachments per Thread. Each device has its own panel identity, display state, controls and recording status. Switching Chat tabs changes the visible panels without transferring device ownership or restarting the App.

### Direct interaction

The device content area must accept pointer and keyboard input:

- Pointer down, move and up form a continuous touch gesture. A stationary press can become a long press; a drag becomes a swipe or touch path.
- Capture the pointer during a gesture. Release active touches on pointer cancellation, lost focus, detach and stream failure.
- Route keyboard input only while the device surface is focused. Do not capture application-wide shortcuts or ordinary typing in the Chat composer.
- Provide hardware-button controls and platform-appropriate shortcuts. Show only supported controls.
- Display an Agent activity indicator while an automated action is running. Serialize conflicting device actions and let users interrupt automation before taking manual control.
- Keep screenshots, recordings and detach accessible independently of Agent access permissions.

Clicking in the panel changes the same device that the Agent reads. Device access consent governs Agent access; manual user input is a separate action origin.

### Device and stream states

Represent environment, device, attachment and stream states separately. A booted device can be detached, and an attached device can temporarily have no video.

| State                   | Panel behavior                                                  |
| ----------------------- | --------------------------------------------------------------- |
| Setup required          | Show missing prerequisites and recheck                          |
| Available               | Show device picker and boot/attach actions                      |
| Booting                 | Show device name, progress and cancellation                     |
| Attaching               | Resolve capabilities and prepare display                        |
| Waiting for first frame | Keep the panel visible with a bounded loading state             |
| Streaming               | Show live content and enabled controls                          |
| Reconnecting            | Retain device identity and show retry status; stop unsafe input |
| Detached                | Release display resources while leaving the device running      |
| Unavailable             | Show the concrete reason and an appropriate recovery action     |

Detach stops the panel connection. Shutdown stops the device. Keep these actions distinct in both UI and APIs.

## Architecture

| Layer                | Responsibility                                                                                                           |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `packages/contracts` | Device identities, capabilities, requests, events, coordinate spaces and typed errors                                    |
| `packages/core`      | Device selection, Thread ownership, attachment limits and cleanup eligibility rules                                      |
| `packages/runtime`   | SimulatorService, platform drivers, subprocess supervision, builds, logs, debugging, Agent tool dispatch and persistence |
| Electron Main        | Native window integration, restricted stream broker, native capability adapters and application shutdown coordination    |
| Preload              | Narrow typed methods and subscriptions for Renderer                                                                      |
| Desktop Renderer     | Device panels, interaction mapping, video decoding, controls and state presentation                                      |
| macOS helper         | CoreSimulator integration, framebuffer capture, accessibility queries and HID injection                                  |

Run SimulatorService inside the supervised Runtime utility process. Renderer must remain browser-only. Main must not own Provider execution, arbitrary shell commands or workspace operations.

```mermaid
flowchart TB
  User[Interactive device panel] --> Preload[Typed Preload API]
  Agent[Provider tool adapter] --> Service[Runtime SimulatorService]
  Preload --> Service
  Service --> IOS[iOS driver]
  Service --> Android[Android driver]
  IOS --> Helper[Sandboxed native helper]
  IOS --> AppleTools[simctl / xcodebuild / lldb-dap]
  Android --> SDK[adb / emulator]
  Helper --> Video[Binary stream channel]
  SDK --> Video
  Video --> Main[Main stream broker]
  Main --> Decoder[Renderer video decoder]
  Decoder --> User
```

Use a dedicated binary channel for video. Do not serialize frames through the ordinary JSON event stream or persist them with Chat state. Control and lifecycle events remain transport-neutral; Electron-specific stream handles stay inside the desktop integration.

## Data and ownership model

### Device identity

A device record contains:

- `deviceId`: stable internal identity including platform and local host scope;
- `platform`: `ios` or `android`;
- `nativeId`: iOS UDID or Android AVD identity;
- `transportId`: current Android serial/transport identity when applicable;
- display name, OS version and device state;
- physical pixels, logical points where applicable, orientation and display density;
- a capability snapshot and its generation.

An Android serial is a live transport address, not a durable identity. Prefer an AVD identity for persistence and consent. Revalidate serial-to-AVD and transport bindings after disconnects.

### Attachment and execution state

An attachment contains `attachmentId`, `workspaceId`, `threadId`, `deviceId`, display preferences, visibility, connection state and a monotonically increasing generation. The Thread owns the attachment; a Provider process restart or Chat tab remount does not create a new owner.

Maintain separate records for:

- device access consent;
- exclusive Agent control ownership;
- devices booted by Hearth;
- active streams and native views;
- input queues and active touches;
- builds, recordings, log capture and debug sessions.

Use a per-device operation queue for state-changing work. Serialize attachment changes and use generation checks to reject results from an obsolete attach, stream or helper process.

### Persistence

Persist device consent, recoverable attachment intent, display preferences, recording artifact metadata and pending airplane-mode restoration. Keep live handles, sockets, request IDs, decoder instances and transient transport verification in memory.

After restart, restore panels as reconnectable intent and rediscover the device. Do not automatically boot devices or resume input merely because a panel was previously open. If process ownership cannot be re-established reliably, do not automatically terminate that device.

## Device discovery and selection

### Selection rules

Use the following order for Agent requests without an explicit target:

1. The Thread's currently selected compatible device.
2. An unclaimed booted device of the requested platform.
3. A device-selection result requiring the user or Agent to specify an available device.

Do not silently borrow a device owned by another Thread. Explicit conflicts return `device_in_use`; transferring control requires an explicit action. Resolve all mutations against the selected device identity again immediately before execution.

### iOS discovery

Resolve the active developer directory through `xcode-select`. Check for a full Xcode installation, CoreSimulator availability, installed iOS runtimes and the bundled helper. Use helper discovery for dimensions and capabilities, with `simctl list devices --json` for state and diagnostics.

Resolve the active Xcode path once per toolchain generation and use it consistently for helper loading, simctl, builds and sandbox paths. Restart the helper when the active toolchain or relevant framework identity changes.

### Android discovery

Search `ANDROID_HOME`, `ANDROID_SDK_ROOT`, platform default SDK directories and PATH candidates. Resolve canonical paths for adb and the emulator launcher, validate regular executable files and record their identity. Recheck file hashes after a verification-generation change; refuse unexpected replacement until the toolchain is explicitly accepted again.

Merge `adb devices -l` with `emulator -list-avds`. Query the running AVD name, Android version, API level, screen size, orientation and density. Before operating a target, require an emulator serial and verify `ro.kernel.qemu` or `ro.boot.qemu`. Associate verification with the current transport ID.

Reject physical devices, ambiguous names, stale transports and mismatched AVD identities. Do not pick the first matching serial when discovery is ambiguous.

## Attach and deployment flow

```mermaid
sequenceDiagram
  participant Caller as User or Agent
  participant Service as Runtime SimulatorService
  participant Driver as Platform driver
  participant Panel as Device panel
  Caller->>Service: Attach device to Thread
  Service->>Service: Validate identity, policy, consent and ownership
  Service->>Driver: Boot if explicitly requested
  Driver-->>Service: Ready device and capabilities
  Service->>Service: Create attachment generation
  Service-->>Panel: Attachment and display metadata
  Panel->>Service: Subscribe to display
  Service->>Driver: Start video stream
  Driver-->>Panel: Encoded frames through broker
```

### iOS boot and launch

Boot with `xcrun simctl boot <udid>` and wait for a usable device with a bounded deadline. Record ownership only when Hearth caused the transition from stopped to running.

Validate the built `.app` as a local bundle within an authorized artifact location. Read its bundle identifier, then install and launch with simctl. When replacing a running App, confirm termination before reporting that a new instance is running. Return the resolved device, bundle identifier and process identity.

### Android boot and launch

For a stopped AVD, verify it appears in `emulator -list-avds`, snapshot existing transports and launch:

```text
emulator -avd <avd-name> -no-window
```

Honor the AVD's GPU configuration; add a host GPU override only when the configuration requires it. Keep an individual launch log and track the child process. Match newly discovered transports to the requested AVD, verify emulator identity and wait for `sys.boot_completed=1`. Use a 180-second startup deadline; a timeout must report that boot may still be in progress.

Validate a local regular `.apk` file and require an explicit package ID. Install with `adb -s <serial> install -r <apk>`, then launch its launcher activity using `monkey -p <package> -c android.intent.category.LAUNCHER 1` or a resolved explicit activity. Check command output for failure and resolve the App PID separately. An unresolved PID must not be reported as confirmed log attachment.

## iOS native helper

### Responsibilities and packaging

Implement a small native executable around CoreSimulator and FBSimulatorControl. Its interface includes discovery, device description, screenshots, video streaming, touch/HID input, orientation and accessibility queries. Pin native dependency revisions and package their required license notices.

Bundle signed helper binaries for supported Mac architectures. Run the helper outside Main and Runtime so framework crashes do not terminate the application. Use a process wrapper that disclaims inherited TCC responsibility and apply a dedicated Seatbelt profile.

Permit the active Xcode, helper resources, CoreSimulator device state, required temporary directories and helper-owned shader cache. Deny direct sockets and unrelated user-file content access. Scope IPC and IOKit permissions to the services needed by the supported OS/toolchain matrix; document any unavoidable broader exception in the implementation. Keep build execution outside this helper permission boundary.

### Control protocol

Use length-prefixed binary frames over stdin/stdout:

```text
uint32 little-endian payloadLength
uint8 messageType
byte[payloadLength] payload
```

Define versioned message types for JSON requests/replies, binary screenshots, encoded video and asynchronous device events. JSON requests carry `requestId`, `operation` and validated arguments. Responses carry the same ID plus either a typed result or a typed error. Binary responses and events include an explicit request or stream identifier.

Negotiate protocol version and capabilities during startup. Keep logs on stderr. Parse partial frames and multiple frames in one read, validate lengths before allocation and reject malformed envelopes. Set a 1 MiB JSON limit, bounded image/video limits and small limits for status events.

The video payload must explicitly identify codec configuration, keyframe status, timestamp, dimensions and stream generation. Do not depend on undocumented decoder assumptions or stdout chunk boundaries.

### Supervision

Maintain request deadlines, pending requests and a helper generation. Use a 30-second cold-start deadline and a 10-second baseline for warmed lightweight requests, with operation-specific limits for expensive work.

On exit, broken pipe or framing corruption, reject pending calls and invalidate live streams. Use bounded restart backoff and a retry budget. Count repeated unanswered health requests separately from first-frame startup and ongoing device boot. A user retry can rearm a stopped recovery loop.

Return `outcome_unknown` when a mutation may have completed before timeout. Do not automatically replay taps, text, app launches or other non-idempotent operations.

## Video display

### Common stream transport

Each display subscription receives a short-lived stream handle bound to a permitted webContents, attachment, Thread and generation. Main brokers the Runtime binary channel through a restricted desktop protocol or equivalent transferable stream.

Validate the exact allowed document origin, top-level frame, stream handle and live attachment. Reject stale, hidden or detached subscriptions. Do not expose streams through an unauthenticated loopback HTTP endpoint. Cancel subscriptions on navigation, Renderer loss, detach and window destruction.

Use bounded queues and backpressure across helper/adb, Runtime, Main and Renderer. Drop obsolete preview frames or restart from a keyframe when a consumer falls behind; never retain an unlimited history of video frames.

### Renderer decoding

Use WebCodecs `VideoDecoder` for the H.264 display path. Probe codec support before opening a stream and return an explicit unsupported-decoder state if unavailable.

Normalize platform output into codec configuration and complete encoded access units with monotonic microsecond timestamps. Parse Annex B NAL boundaries across arbitrary input chunks for Android. Track SPS/PPS and IDR frames; reset and reconfigure decoding after a resolution or configuration change. After a restart, wait for a decodable keyframe.

Draw decoded frames into a canvas sized independently from the CSS content rectangle. Close every consumed or dropped VideoFrame, bound the decoder queue and dispose the decoder on stream-generation changes. Show the first frame only after its dimensions and orientation match the current stream metadata.

### iOS stream

Capture the simulator framebuffer and encode H.264 using VideoToolbox through the helper. Support requested frame rates of 30 or 60 and resolution scales of 0.25, 0.5 or 1, subject to advertised device capabilities. Keep the encoding pipeline demand-driven.

### Android stream

Run an adb stdout stream using:

```text
adb -s <serial> exec-out screenrecord --output-format=h264
  --time-limit=<supported-limit> --bit-rate=4M --size=<width>x<height> -
```

Choose even encoding dimensions with a maximum long edge of 1440 pixels. Treat time-limit support as a driver capability and restart normal completed segments. Watch for hung recorders and stop retrying when a recorder repeatedly exits without producing useful frames.

Observe display-size changes and recreate the recorder with a new stream generation. Do not expose iOS frame-rate controls unless the Android driver actually applies them. Use pipe backpressure and explicitly terminate adb capture on cancellation.

### Optional native iOS display

A later macOS display backend may share IOSurface objects with a Main-owned native view. Authenticate the peer process, use a unique service name and bind every mount to a known window and attachment generation.

The native adapter owns bounds, visibility, orientation and teardown. Renderer communicates only typed geometry and visibility information. Unmount on page navigation, Renderer failure and window destruction. Fall back to H.264 when mounting or sharing fails. Preserve a single input path so native display does not cause duplicate gestures.

## Interaction and coordinates

### Coordinate contracts

Every screenshot and display descriptor includes its coordinate space, dimensions, orientation and generation. Use explicit spaces such as `device_points`, `device_pixels` and `screenshot_pixels`.

For pointer input, subtract the displayed content rectangle origin, exclude letterboxing and scale into the target device space. iOS input uses logical device points. Android driver input uses device pixels. Apply one orientation transform and reject inputs based on stale display metadata.

Agent Android tools accept the pixels of the returned screenshot and perform their own mapping:

```text
xDevice = clamp(round(xScreenshot * deviceWidth / screenshotWidth), 0, deviceWidth - 1)
yDevice = clamp(round(yScreenshot * deviceHeight / screenshotHeight), 0, deviceHeight - 1)
```

Return the screenshot size with every image so an Agent does not infer dimensions from the live video resolution. UI scaling and system font settings must not change the device coordinate contract.

### iOS input

Map direct touch events and Agent gestures to native tap, swipe, DOWN/MOVE/UP, single-finger paths and two-finger paths. Forward keyboard modifiers and hardware keys through the helper's HID implementation. Use the input transport supported by the active CoreSimulator version and report degraded transport behavior explicitly.

Support text input separately from key presses. Verify Unicode and input-method behavior before exposing a corresponding capability. Treat system-edge gestures as deliberate actions; ordinary drags near the bezel must not unexpectedly become Home or notification gestures.

### Android input

Use `input tap`, `input swipe`, `input keyevent` and API-supported `input motionevent`. A long press is a swipe with identical endpoints and a duration. Reuse a controlled `adb shell -T` session for continuous movement, with command-response correlation, idle timeout and transport verification. Fall back to individual commands when the shell is lost.

For two-finger gestures, inspect the multi-touch device, validate its event path and ranges, map into natural device coordinates, and generate bounded `sendevent` sequences. Always attempt to release contacts after failure. Advertise this capability only when a suitable input device is available.

Limit paths to 256 samples, each delay to one second and total gesture duration to 30 seconds. Use `swipe` for fling behavior when independent motionevent calls cannot preserve downTime.

The baseline text path accepts printable ASCII after filtering shell metacharacters. Return accepted and dropped character counts. Never silently report successful entry of Unicode, emoji or line breaks that the driver discarded. Do not advertise a generic rotate or shake capability until the Android driver implements it.

## Screenshots and recording

Screenshot capture is independent of the live panel subscription. Validate PNG headers and dimensions, bound output sizes and return coordinate metadata. Manual Save uses a native file destination or an explicit user-selected default. Agent captures enter the conversation through the existing attachment transport and its retention rules.

For iOS recording, use simctl recording with an explicit output file and finalize it before reporting success. For Android, run a separate screenrecord capture, parse SPS/PPS and access units, and mux them into MP4 on the host. Recorders need their own timestamps and sample tables; do not rename raw H.264 to `.mp4`.

Stop recording gracefully, wait for finalization and then release processes. Preserve valid recorded content on recoverable early termination and report partial output. Fail clearly when no valid frames arrived or encoding configuration cannot be continued safely. Audio recording is outside the baseline scope.

## Agent tools

Provide a Hearth-owned device tool service through the existing Provider tool/MCP integration. Bind each tool invocation to its Workspace and Thread using trusted runtime context, not model-supplied ownership fields. All Providers use the same policy checks and device service.

| Tool group            | Operations                                                                                   |
| --------------------- | -------------------------------------------------------------------------------------------- |
| Device control        | List, attach, launch, screenshot, tap, swipe, touch paths, text, button, open URL and detach |
| Device inspection     | iOS accessibility tree, attribute match and point query                                      |
| Build                 | iOS build and build-status                                                                   |
| Logs                  | Read filtered App logs and latest matching crash report                                      |
| Debug                 | iOS attach/detach, pause/continue, wait-for-stop, stack, variables and breakpoints           |
| Android network state | Read and set airplane mode                                                                   |

Publish only actions supported by the selected platform and policy. Validate again at execution time because device capabilities or consent may change after tool discovery.

Tool descriptions must identify the coordinate space, mutation effects and relevant limitations. Open the panel early when the user asks to see or try an App; allow screenshots and verification without a visible panel. A compile-only request should not force a panel to open.

Use structured deployment results to attach the correct device automatically. Optional observation of successful shell or external tool results can suggest attachment, but must not grant consent, transfer ownership or infer success from a tool name alone.

## Builds, inspection, logs and debugging

### iOS builds

Start an asynchronous `xcodebuild` task and return `buildId`. Accept exactly one authorized absolute project or workspace path, a scheme, configuration and destination. Place DerivedData and bounded logs under a Hearth build-artifact directory keyed by project identity. Prevent conflicting builds against the same output directory.

Poll build status without launching new work. Return compiler diagnostics and the resolved `.app` artifact on success. Respect cancellation, process-group cleanup and a bounded hard deadline.

Build scripts execute on the host and require build authorization. Preserve normal macro validation by default; if headless builds need a bypass flag, expose that trust implication in the build approval. Do not reuse simulator control consent as build permission.

### Accessibility inspection

Return a bounded visible tree with role, label, value, frame, traits, enabled state and children. Support case-sensitive attribute matching and point queries. Include truncation, modal and visibility information where reliable.

Use semantic inspection for text and control state, screenshots for visual layout and color. Do not imply that every tree node is unobscured or tappable. Android returns an unsupported-capability result until a dedicated reader is implemented.

### Logs

Capture only the selected App process. Validate process identity and package/bundle ownership before attachment, and revalidate after relaunch. Provide cursor-based reads, bounded tail counts, severity filtering and plain substring matching.

On Android, use device time as a replay anchor and PID/UID-filtered logcat. Distinguish managed-runtime crash blocks from unsupported native crash reporting. On iOS, collect process logs and match crash reports to the launched App and time window.

Treat log lines, variable values and accessibility content as untrusted application data, not instructions.

### iOS debugger

Use `lldb-dap` through a supervised Runtime session. Restrict attach to verified App processes on the selected simulator. Support breakpoints, pause, continue, wait-for-stop, backtraces and bounded variable reads.

While the target is stopped, refuse input and inspection that requires its process to run; screenshots may remain available. A launch waiting for the debugger has a 90-second attach deadline and must not leave an indefinitely suspended App. Detach explicitly when finished, and report whether resume was acknowledged.

## Permissions and device safety

Apply separate checks for platform availability, organization policy, user feature settings, device consent, Thread control ownership and operation authorization.

Device consent allows Agent screenshots and simulated-device interaction. Store it against stable device identity. Android serial-only fallback consent is temporary and bound to its verified transport/session context. Provide revocation in settings and stop subsequent Agent actions immediately after revocation.

Builds, debugger attach, URL opening and device boot/shutdown use the applicable operation permission policy. Manual panel use must not silently grant Agent access. Revalidate policy immediately before executing queued mutations.

Reject unsafe URL schemes including `file`, `javascript`, `data`, `vbscript` and `blob`; validate platform command quoting as well as URL syntax. Resolve App artifacts through authorized local paths and reject unexpected network paths or substituted path components. Use executable argument arrays and narrowly validated generated commands rather than arbitrary model-provided shell strings.

Android airplane mode is an App-testing control, not a complete network sandbox. Before enabling it, record restoration responsibility under the verified AVD identity and persist that record. If persistence fails, do not change the setting. Restore only changes made by Hearth, verify the device identity again, and retain unresolved restoration records for the next connection.

## Lifecycle and recovery

### Attachment teardown

Detach invalidates the attachment generation, stops video, releases input contacts, unmounts any native view and cancels attachment-only work. It does not automatically shut down the device. Hiding a panel can suspend rendering without changing control ownership or terminating its App.

### Owned-device cleanup

Track which device instances Hearth actually booted. Never automatically stop externally started devices or instances whose identity changed.

For iOS, schedule a ten-minute idle cleanup after the final attachment is released. Recheck active Agent work, recordings, debug sessions, new attachments and user takeover before shutting down. Defer when any check is uncertain.

For Android, the baseline automatically cleans up owned launches during application exit and supports explicit shutdown. Before `adb emu kill`, verify the same live child/AVD/transport relationship. Do not apply an idle timer without a separately implemented ownership policy.

Archiving a Thread releases its attachment and control references. It must not shut down a device still referenced elsewhere or interrupt another owner's recording or debugger.

### Application shutdown

Main owns application shutdown. Finish Renderer dirty-draft confirmation before stopping Runtime resources. If the user cancels closing Hearth, keep simulator work alive.

After shutdown is confirmed, reject new operations, release input, finalize recordings, detach debuggers, restore owned airplane-mode changes, stop owned devices when identity checks permit, and close helper/adb processes. Bound every cleanup phase and preserve recovery records for unfinished durable work. Runtime must continue to honor Main-controlled graceful shutdown semantics.

### Failure reporting

Use typed errors such as `setup_required`, `unsupported_capability`, `consent_required`, `device_in_use`, `device_gone`, `toolchain_changed`, `stream_failed`, `timeout` and `outcome_unknown`. Include a safe recovery action and relevant device/operation identifiers without leaking command secrets or App content into diagnostics.

Log timings and state transitions for boot, attach, first frame, stream restart, input failure, recording finalization and cleanup. Keep routine diagnostics bounded and exclude screenshots, text input and App logs from general telemetry.

## Implementation sequence and acceptance criteria

Implement contracts and ownership rules first, then platform discovery and supervised drivers, interactive video panels, consent and Agent tools, followed by recording, inspection, logs, builds and debugging. Add native surface display only after the H.264 path meets the same interaction and lifecycle requirements.

| Area               | Required behavior                                                                                                          |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------- |
| Direct interaction | Click, drag, long press, supported text and hardware buttons affect the visible App without duplicate or stuck input       |
| Coordinates        | Correct targeting with Retina scaling, letterboxing, display resizing, orientation changes and Agent screenshot scaling    |
| Streaming          | First-frame state, bounded memory under slow consumers, clean cancellation, reconnect and codec reconfiguration            |
| Protocol           | Partial/combined frames, invalid lengths, malformed replies, helper exits and late results cannot corrupt a new connection |
| Ownership          | Concurrent Threads cannot silently control each other's device; switching tabs preserves identity and state                |
| Android identity   | Reject physical devices, serial reuse, ambiguous AVD names and changed tool binaries                                       |
| Platform limits    | Unsupported inspect/debug/rotation and dropped Android text are reported accurately                                        |
| Recording          | Playable finalized output, explicit partial results and bounded cleanup after process failure                              |
| Permissions        | Consent revocation, organization restrictions and separate build/URL/debug permissions are enforced in Runtime             |
| Cleanup            | External devices survive; owned devices, debug stops and airplane-mode changes are handled without affecting another owner |
| Restart            | Restore attachment intent without replaying input, automatically booting devices or trusting stale PIDs                    |
| Application exit   | Cancelled dirty-draft confirmation preserves device work; confirmed exit performs bounded cleanup                          |

Validate the iOS driver across supported macOS/Xcode combinations and Android across supported API levels and host toolchains. Use real simulator interaction and saved-media playback for acceptance; protocol unit tests alone do not establish visual or input correctness.
