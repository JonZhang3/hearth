# Hearth Terminal Architecture

## Current scope

The visible Terminal surface currently creates Local, single-pane Terminal tabs. The persisted schema and Runtime also implement Windows ConPTY, WSL, and system OpenSSH execution targets, plus SSH target storage and configuration resolution. The Renderer does not yet expose split controls or SSH/WSL target-management and selection UI.

Resource ownership and cleanup are implemented. CPU, RSS, private-memory sampling, system-process discovery, resource-monitoring RPC, monitoring UI, alerts, and metric history are not implemented.

## Dependency direction

```text
Renderer / xterm.js
        ↓
Preload / narrow typed API
        ↓ Electron IPC
Electron Main / validation, native capabilities, Runtime supervision
        ↓ MessagePort
UtilityProcess Runtime / TerminalManager
        ↓
node-pty → Local Shell | Windows ConPTY | WSL | system OpenSSH
```

- Renderer owns browser-only xterm views. It cannot access Node.js, PTY handles, OpenSSH configuration files, arbitrary paths, or raw IPC.
- Preload exposes fixed Terminal and SSH-target operations plus cancellable event subscriptions.
- Main validates Renderer input, supervises Runtime, mediates privileged native operations, and owns application shutdown.
- Runtime owns PTYs, sessions, headless terminal models, output queues, bounded history, Agent recovery, link classification, and process ownership.
- Contracts remain transport-neutral. No process handle crosses into Renderer.

## Identity and persistence

- `TerminalTabId` and `TerminalPaneId` are recoverable product identities.
- `TerminalSessionId` belongs to one `runtimeInstanceId` and is never persisted or reused after Runtime restart.
- `TerminalExecutionTarget` is `local`, `wsl`, or `ssh` with a stored connection profile ID.
- Workspace Session v2 stores the Terminal tab title, optional custom title, pane launch configuration, layout, and active pane.
- The layout contract supports split nodes, but the current UI creates one Local leaf.
- SQLite stores product snapshots, non-secret SSH targets, and validated Local Agent recovery records.
- ANSI history is stored outside SQLite under `terminal-history`, with a 5 MiB pane quota and 200 MiB global quota.

Passwords, passphrases, private-key content, Agent credentials, prompt text, complete environments, live PID state, and live Terminal session state must not enter a Workspace Session.

Persisted Workspace Session v1 input remains accepted. Core normalization converts an early Terminal placeholder to the stable pane model, applies current defaults, and emits Workspace Session v2 without starting a process.

## TerminalManager

`TerminalManager` is the Runtime lifecycle boundary. It owns:

- idempotent, serialized creation by `(workspaceId, tabId, paneId)`;
- create, list, write, resize, signal, clear, close, close-tab, and shutdown operations;
- Local, Windows/ConPTY, WSL, and SSH target adapters;
- headless terminal state, snapshots, and bounded history;
- per-session output sequence, ACK credit, backpressure, and visibility;
- trusted Local link classification and privileged re-resolution;
- `ResourceOwnershipRegistry` registration and cleanup;
- validated Agent CLI recovery for owned Local panes.

The Runtime resolves Workspace cwd from its stored Workspace identity. Renderer cannot grant authority by sending an arbitrary absolute cwd.

## View retention and attachment

Renderer view lifetime and PTY lifetime are separate.

An activated Terminal view is moved into `RetainedTerminalLayer`. Ordinary tab switches, right-sidebar visibility changes, and right-sidebar tool switches hide the same mounted `TerminalTabView`; they do not recreate its xterm instance, model, selection, or viewport.

Hidden views call `terminal.setVisibility(false)`. Runtime continues writing output to the headless model and history but does not publish ordinary data events to that Renderer view. Becoming visible requests a fresh snapshot and resumes sequence-based delivery.

Retention is bounded:

- a newly hidden, park-ready view has a 30-second cold-park delay;
- hidden views expire from the hot set after 5 minutes, except for the most recently hidden candidate protected by the policy;
- up to 6 hot Terminal views are retained per Workspace;
- up to 4 Workspaces retain hot Terminal views;
- parking occurs only after the view reports that recovery state is ready.

Cold parking unmounts only the Renderer view. It does not close the Runtime PTY. Reopening the pane idempotently attaches the existing session when available and restores from a snapshot. A full Renderer reload follows the same subscribe, create-or-attach, snapshot, and sequence reconciliation path.

Closing the macOS window destroys the BrowserWindow but Main and Runtime remain alive. Reactivation attaches the original sessions through stable pane identity. Runtime failure instead invalidates all old session IDs; after Runtime restart, Renderer creates new sessions from pane configuration and presents a recovery boundary.

## Output, backpressure, and snapshot recovery

Each session has a monotonically increasing output sequence.

| Limit                     |                      Value |
| ------------------------- | -------------------------: |
| One `terminal.data` event |                     64 KiB |
| Renderer in-flight credit |                    256 KiB |
| Pause producer            |   1 MiB queued and pending |
| Resume producer           | 256 KiB queued and pending |
| Pending hard cap          |                      2 MiB |
| Serialized snapshot       |                      5 MiB |

PTY output is reserved for flow control before asynchronous model work, then applied in one ordered Runtime queue to the headless model, history, and Renderer flow. xterm ACKs only after parsing completes.

Sequence gaps, queue overflow, initial attachment, and visibility restoration trigger `terminal.snapshotRequired`. Renderer discards discontinuous incremental output, applies the authoritative snapshot, ACKs `throughSequence`, and then accepts only later events. Snapshot ACK removes covered pending and in-flight credit. Snapshots preserve mouse encoding
(SGR or pixel SGR) as well as tracking, so restored application input retains its negotiated format.

`terminal.clear` serializes with PTY output, clears the headless model, output flow, persisted pane history, PTY display, and Renderer through-sequence boundary so a later mount cannot restore pre-clear output.

## Terminal link trust boundary

Terminal text is untrusted. Link handling uses two Runtime steps:

1. `terminal.classifyLinkTarget` refreshes the cwd of an owned Local session, resolves against stored Workspace roots, and returns a short-lived resolution ID without exposing an external absolute path to Renderer.
2. `terminal.resolveLinkTarget` accepts the same text and resolution ID only through privileged Main handling, revalidates the stored resolution, and returns the native target required for open/reveal actions.

SSH and WSL session paths are not treated as local filesystem paths. A stale or mismatched resolution is unavailable.

## Agent Session Bridge

Runtime starts a bounded loopback HTTP bridge and assigns each owned Local Terminal a random token. Managed hooks/plugins report only when Hearth-provided environment variables exist. The bridge validates token, pane ownership, Provider source, request size, and session identity before updating recovery state.

Managed integration merges only Hearth-marked configuration. It does not overwrite a user-owned entry. Invalid, unreadable, or unwritable configuration skips that Agent integration without preventing a normal Terminal from starting.

Runtime performs one bounded login-shell probe and caches supported CLI paths and allow-listed configuration locations. The recovery audit visits only owned Local panes that already have recovery records; it does not scan unrelated system processes.

Recovery uses an argv-preserving runner with a validated executable and fixed Provider-specific resume arguments. The runner remains inside the same process ownership scope. Codex, Claude, Pi, and OpenCode are supported. Pi recovery requires an existing persisted session file.

## Execution targets

### Local macOS and Linux

Runtime uses the user's Shell through `node-pty`. The PTY root owns a process group. An ownership helper holds a supervision pipe; unexpected Runtime loss closes the pipe and causes bounded `SIGTERM` then `SIGKILL` cleanup.

Before user close, Runtime checks the PTY foreground process group. An idle Shell closes without confirmation. A running foreground process requires Renderer confirmation and Runtime revalidation. Confirmed close uses terminal hangup semantics first, followed by bounded TERM/KILL fallback.

### Windows ConPTY

The Windows adapter uses `node-pty` ConPTY. A fixed PowerShell helper creates a Win32 Job Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, assigns the root process, and holds both the Job handle and Runtime supervision pipe. This path has contract coverage but still requires Windows device validation.

### WSL

The WSL adapter starts a fixed wrapper that creates a Linux process group and reports its root PID. A separate heartbeat renews a lease every 5 seconds. Runtime shutdown revokes the lease; lost heartbeat expires after 15 seconds and triggers bounded TERM/KILL cleanup. This path has contract coverage but still requires Windows/WSL device validation.

### SSH

SSH is a normal Terminal backed by the local system OpenSSH client:

- config-backed targets run `ssh -G -- <alias>` and connect by alias so OpenSSH applies the resolved configuration;
- manual targets use `-F none` and validated argv elements rather than a shell command;
- authentication, encrypted-key prompts, host-key confirmation, agents, FIDO2, GSSAPI, jump/proxy commands, and known-hosts behavior remain OpenSSH-owned PTY interaction;
- no local Workspace cwd is sent as a remote cwd;
- resize uses PTY resize and OpenSSH window-change;
- TERM/KILL controls only the local SSH transport;
- missing system `ssh` returns `SSH_CLIENT_UNAVAILABLE`.

Remote status is `live`, `exited`, or `unverifiable`. Exit code 255, connection loss, local forced termination, or missing remote confirmation cannot be reported as a confirmed remote exit. Closing local SSH cannot guarantee termination of `nohup`, `tmux`, or any detached remote process.

## SSH configuration

`~/.ssh/config` is read only for explicit listing and import of named hosts. Parsing supports bounded `Include`, relative paths, `~`, `%d`, and glob expansion. Cycles, unreadable files, wildcard-only hosts, and negated hosts are isolated or excluded.

Each connection resolves configuration with a 5-second `ssh -G` limit. Invalid output, timeout, or unavailable OpenSSH produces a stable error rather than guessed configuration. Imported targets change only through explicit import; manual targets are not overwritten.

## Close and shutdown semantics

Closing a Terminal tab is atomic at Runtime scope:

1. wait for pending creates for the same tab;
2. inspect every live pane;
3. return all processes requiring confirmation when confirmation is absent;
4. after confirmation, reject new writes and close each local ownership boundary;
5. delete Runtime sessions, pane history, and Terminal Agent recovery records;
6. allow Renderer to remove the persisted tab.

Application shutdown remains Main-owned. Renderer dirty-draft confirmation completes before Runtime teardown. Main requests `terminal.shutdownAll`, Runtime captures eligible Agent recovery, closes all PTYs with bounded fallback, removes ordinary history, and flushes retained history. Runtime ignores `SIGINT`; graceful Runtime termination is reserved for Main-controlled `SIGTERM`.

## Resource ownership

Each live session registers Workspace, tab, pane, session, execution target, root process identity, ownership scope, state, and creation time.

Process identity includes PID and creation time. Ownership scope is a Unix process group, Windows Job, WSL lease scope, or local SSH transport. SSH registers only the local transport; remote PID and remote resource metrics are unavailable.

`ResourceSnapshot` types reserve room for future resource reporting, but no sampling or resource-monitoring behavior is currently active.

## Verification boundary

- Contracts, Core normalization, SQLite, SSH parsing/argv, output flow, retention policy, and Terminal lifecycle have automated coverage.
- macOS Local PTY behavior has local integration coverage.
- Packaged macOS arm64 output has previously included Runtime and `node-pty`, but packaging evidence must be refreshed after packaging-related changes.
- Real Provider login-state recovery still requires application-level validation for each CLI.
- Windows ConPTY/Job and WSL ownership require Windows device validation.
- OpenSSH tests cover parsing and safe argv, not real password, FIDO2, Kerberos, or remote-host infrastructure.

## Interactive throughput and rendering

Terminal input uses bounded FIFO batching. Local panes permit four outstanding writes of at most
64 KiB each; SSH/WSL panes retain one outstanding write. The Runtime RPC boundary serializes
Terminal writes per host and session even when asynchronous routing completes out of order.
A failed input batch is never retried automatically, and queued input for that session is rejected.
Provider readiness waits for all outstanding input acknowledgments.

Runtime coalesces adjacent output up to 64 KiB without crossing snapshot, clear, resize, or exit
operations. Headless parsing uses the public asynchronous write callback. Parsing failure marks
the session failed. Output drains yield through `setImmediate` after a 4ms slice; flow reservations
cover all pending bytes, and only parsed output enters delivery.

Renderer submits ordinary writes directly to xterm's ordered parser queue. Runtime owns batching
and backpressure; there is no second cross-pane scheduler or output splitting layer. Credits are
returned only after parsing. Snapshot replacement invalidates old callbacks before waiting for
the parser to settle. Clear and snapshot operations retain their parser barriers and generation checks.
A visible parser stalled for two seconds triggers one snapshot recovery attempt per mounted view;
a repeated failure is reported rather than starting an unbounded recovery loop.

Runtime answers secondary device attributes, cursor/status, mode, keyboard and terminal capability queries
from live PTY output. Replay never sends replies. The Renderer suppresses those queries while
continuing to parse mode changes. Color queries (including CSI ? 996 n) remain view-owned to match the displayed theme.
Primary device attributes (DA1) also remain view-owned: applications use that reply as a query
barrier, so it must not overtake an earlier color reply from the Renderer;
OSC 52 writes retain live-view and clipboard-size checks, and clipboard reads are never answered.
Provider readiness still requires an applied initial grid, independently of query ownership.

Mouse input, pixel-delta accumulation, application scrolling and native selection use xterm's
built-in behavior. There is no Provider-specific wheel budget or synthetic report replay.
Layout uses FitAddon on measurable hosts, forwarding only changed grids to the PTY. Visibility
and window focus restoration fit and refresh immediately and once on the next frame; no grid
stability sampling or quiet-period timer delays ordinary layout changes.

Desktop platforms attempt WebGL after the first measurable fit. Context loss or attachment failure falls
back to DOM for that mounted view. Visible reveal flushes observer-parked resize work before
requesting a repaint. Ordinary writes retain xterm's dirty-row rendering and DEC 2026 synchronized
output handling, including its one-second incomplete-frame safety timeout. Private compatibility
access is isolated and must be revalidated when updating xterm.

Run `HEARTH_RUN_WINDOW_TESTS=1 node scripts/test-terminal-rendering.cjs` for an isolated Electron + utilityProcess + PTY
smoke test. It measures synthetic wheel-to-render-callback latency and Runtime parsing, verifies
balanced scrolling, hidden resize/reveal, and forced WebGL context-loss fallback. A second stream
sends 120 pixel gestures at 4ms intervals with 80 rows per gesture, checks intermediate drawing
and final position, and measures event handling and frame gaps. It writes JSON results and a
screenshot to a printed temporary directory. The smoke test does not send Provider
prompts and does not substitute for long-conversation testing in a Provider TUI.

Run `HEARTH_RUN_WINDOW_TESTS=1 node scripts/test-terminal-provider-scroll.cjs` for a real locally
installed Claude CLI test with synthetic long history, isolated configuration, disabled hooks,
and no model requests. It exercises input/output helpers and headless parsing through an independent
Electron utility process, comparing ordinary and burst gestures. Reported timings cover changing
terminal rows, not just render callbacks. This fixture does not exercise the full React view,
Main RPC path, or the user's actual trackpad/conversation.

Run `node scripts/run-terminal-diagnostics.cjs` to open a separate full development application.
Its Runtime data, managed worktrees, and Chromium profile are isolated from existing instances;
packaged applications ignore the test-root override. The printed directory contains build identity
and diagnostics. `HEARTH_TERMINAL_TRACE=1` enables Runtime timing and
`VITE_HEARTH_TERMINAL_TRACE=1` enables Renderer timing at build time. Both are off by default.
Records contain only allow-listed timing, sequence, byte-count, queue, visibility, and sync-state
metadata; terminal content, commands, environment values, and paths are not recorded. Batches
are bounded to 1024 entries per second with a dropped-entry count. Stream IDs separate process
clocks; correlate input IDs and output sequences without subtracting timestamps across processes.
Use these traces to distinguish provider output stalls from Runtime parsing, IPC, Renderer parsing,
DEC 2026 holds, long tasks, and snapshot recovery before changing the output pipeline further.
