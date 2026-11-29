# Hearth Terminal Protocol

> Historical Electron implementation and measurements. For current development and verification, see the [Native guide](../apps/desktop/README.md).

## Sources of truth

This document summarizes the Terminal contract. The executable schemas remain authoritative:

- `packages/contracts/src/terminal.ts` for Terminal types and events;
- `packages/contracts/src/ssh.ts` for SSH target types;
- `packages/contracts/src/rpc.ts` for Runtime methods and results;
- `apps/desktop/src/preload/index.ts` for the Renderer-facing API.

Runtime Protocol and Workspace Session versions are independent:

- `RUNTIME_PROTOCOL_VERSION` is currently `1`;
- `WorkspaceSessionSchema` is currently `1` and accepts no other persisted input; there is no normalization path from an earlier version.

Each Runtime process generates a new `runtimeInstanceId`. Main rejects an incompatible Runtime Protocol version instead of attempting an untyped downgrade.

## Persisted Terminal model

```ts
type TerminalExecutionTarget =
  | { kind: 'local' }
  | { kind: 'wsl'; distro: string }
  | { kind: 'ssh'; connectionProfileId: SshConnectionProfileId };

interface TerminalPaneConfig {
  id: TerminalPaneId;
  target: TerminalExecutionTarget;
  shellProfileId?: ShellProfileId;
  cwd: { kind: 'workspace' } | { kind: 'fixed'; path: string };
  createdAt: string;
}

type TerminalLayoutNode =
  | { kind: 'leaf'; paneId: TerminalPaneId }
  | {
      kind: 'split';
      direction: 'horizontal' | 'vertical';
      ratio: number;
      first: TerminalLayoutNode;
      second: TerminalLayoutNode;
    };

interface TerminalTab {
  id: TerminalTabId;
  kind: 'terminal';
  title: string;
  customTitle: string | null;
  createdAt: string;
  activePaneId: TerminalPaneId;
  layout: TerminalLayoutNode;
  panes: TerminalPaneConfig[];
}
```

Split ratios are constrained to `0.1..0.9`. Pane IDs must be unique, every pane must occur exactly once in the layout, and `activePaneId` is normalized when it no longer references a pane.

Persisted Terminal state must not include a `TerminalSessionId`, `runtimeInstanceId`, PID, process ownership scope, live state, ANSI history, or SSH secret.

## SSH target model

An `SshTarget` contains:

- stable connection profile ID and label;
- `ssh-config | manual` source;
- config alias for an `ssh-config` target;
- host, port, and username;
- optional identity-file path and identity-agent setting;
- optional `IdentitiesOnly`, GSSAPI, `ProxyCommand`, and `ProxyJump` values;
- creation and update time.

All textual SSH fields reject NUL and line breaks. A config-backed target requires `configHost`. This model stores references and non-secret options, not credentials.

`SshResolvedConfig` is the bounded result of `ssh -G`. It includes hostname, user, port, identity files, identity agent, forwarding flags, proxy options, control settings, known-hosts files, and strict-host-key behavior.

SSH Runtime methods:

| Method                      | Purpose                                                      |
| --------------------------- | ------------------------------------------------------------ |
| `sshTarget.list`            | List persisted targets.                                      |
| `sshTarget.add`             | Add one validated target.                                    |
| `sshTarget.update`          | Apply a validated partial update.                            |
| `sshTarget.remove`          | Remove a target by ID.                                       |
| `sshTarget.listConfigHosts` | Return at most 100 matching named OpenSSH hosts plus counts. |
| `sshTarget.importConfig`    | Explicitly import all or selected aliases.                   |
| `sshTarget.resolve`         | Resolve one target to non-secret OpenSSH configuration.      |

## Runtime session model

```ts
type TerminalSessionState = 'creating' | 'running' | 'closing' | 'exited' | 'failed';
type TerminalRemoteVerdict = 'live' | 'unverifiable' | 'exited';

interface TerminalSession {
  id: TerminalSessionId;
  runtimeInstanceId: RuntimeInstanceId;
  workspaceId: WorkspaceId;
  tabId: TerminalTabId;
  paneId: TerminalPaneId;
  target: TerminalExecutionTarget;
  state: TerminalSessionState;
  cols: number;
  rows: number;
  cwd: string;
  process?: { pid: number; creationTime: number };
  createdAt: string;
  exitedAt?: string;
  exit?: TerminalExit;
  remoteVerdict?: TerminalRemoteVerdict;
}
```

`TerminalExit.reason` is one of:

- `process-exited`;
- `user-closed`;
- `application-shutdown`;
- `runtime-lost`;
- `transport-lost`;
- `spawn-failed`.

An SSH exit may include a remote verdict. Losing or forcibly closing the local transport must not be represented as a confirmed remote exit.

## Terminal Runtime methods

Every method has an independent params schema in `RuntimeRequestSchema` and an independent result schema in `RuntimeResultSchemas`.

| Method                        | Key input                                           | Result or effect                                             |
| ----------------------------- | --------------------------------------------------- | ------------------------------------------------------------ |
| `terminal.create`             | Workspace, tab, pane, target, cwd, dimensions       | Session, Shell name, `created                                | existing`, and Agent recovery status |
| `terminal.write`              | Session ID and at most 64 KiB UTF-8 input           | `{ accepted }`                                               |
| `terminal.resize`             | Session ID, columns, rows                           | `null`                                                       |
| `terminal.signal`             | Session ID and allowed POSIX signal name            | `null`                                                       |
| `terminal.inspectClose`       | Session ID                                          | Foreground-process confirmation state, process name, and cwd |
| `terminal.close`              | Session ID, history policy, optional confirmation   | Exited session result                                        |
| `terminal.closeTab`           | Workspace, tab, optional confirmation               | `confirmation-required` with all processes, or `closed`      |
| `terminal.list`               | Optional Workspace and tab filters                  | Current Runtime sessions                                     |
| `terminal.getSnapshot`        | Session ID and optional scrollback rows             | Authoritative Terminal snapshot                              |
| `terminal.ackData`            | Session ID, cumulative sequence and processed bytes | `null`                                                       |
| `terminal.setVisibility`      | Session ID and visibility                           | Advisory idempotent visibility update                        |
| `terminal.clear`              | Session ID                                          | New through-sequence after all retained output is cleared    |
| `terminal.classifyLinkTarget` | Session ID and visible path text                    | Non-sensitive classification and short-lived resolution ID   |
| `terminal.resolveLinkTarget`  | Session ID, same path text, resolution ID           | Revalidated native target for privileged Main use            |
| `terminal.shutdownAll`        | Empty params                                        | Per-session exited/closing shutdown results                  |

`terminal.create` is idempotent by `(workspaceId, tabId, paneId)`. A pending create is shared, and an existing viable session returns `existing`. Once close starts, new writes fail with `TERMINAL_NOT_WRITABLE`.

`terminal.closeTab` waits for pending creates before inspecting the tab. Without confirmation it returns every pane that requires confirmation. With confirmation it closes all sessions, deletes pane history, and removes Terminal Agent recovery records.

`terminal.setVisibility` is advisory and intentionally succeeds if a confirmed close concurrently removed the session.

## Snapshot contract

A `TerminalSnapshot` contains:

- session ID;
- ANSI payload;
- columns and rows;
- cumulative `throughSequence`;
- `normal | alternate` screen;
- creation time;
- optional cwd;
- optional `restoreAnsi` compatibility field.

The Runtime-generated ANSI snapshot is capped at 5 MiB. It describes display state, not process liveness. The current Runtime snapshot producer returns the authoritative `ansi` payload; `restoreAnsi` remains optional in the transport schema for compatible recovery payloads.

Snapshot capture, PTY output, and clear operations share one ordered Runtime queue. Renderer ACKs a snapshot only after xterm has parsed it.

## Runtime events

Runtime events are wrapped with a Runtime-global sequence and `runtimeInstanceId`. Terminal event payloads are:

```ts
type TerminalRuntimeEvent =
  | { type: 'terminal.data'; sessionId; sequence; data; byteLength; eventId; createdAt }
  | { type: 'terminal.exit'; sessionId; lastSequence; exit; eventId; createdAt }
  | { type: 'terminal.snapshotRequired'; sessionId; reason; latestSequence; eventId; createdAt }
  | { type: 'terminal.sessionChanged'; session; eventId; createdAt }
  | { type: 'terminal.runtimeLost'; runtimeInstanceId; eventId; createdAt };
```

`terminal.data.sequence` is per session and differs from the Runtime-global envelope sequence. Snapshot-required reasons are:

- `renderer-attached`;
- `became-visible`;
- `output-gap`;
- `queue-overflow`.

Main synthesizes `terminal.runtimeLost` when the UtilityProcess exits unexpectedly. Every session ID from that Runtime instance immediately becomes stale.

## Renderer-facing Preload API

`window.hearth.terminal` exposes:

- `create`, `write`, `resize`, and `signal`;
- `inspectClose`, `close`, and `closeTab`;
- `list`, `getSnapshot`, `ackData`, `setVisibility`, and `clear`;
- `resolveLinkTarget` for non-sensitive classification;
- `openLinkTarget` for Main-owned native opening after privileged re-resolution;
- `onEvent(listener)`, which returns an unsubscribe function.

The Renderer-facing names intentionally do not mirror the two internal link RPC names exactly. Renderer never receives an external absolute target merely to decide whether a link is clickable.

`window.hearth.sshTargets` exposes list, add, update, remove, config-host listing, explicit import, and resolve. The current Renderer does not yet provide the corresponding SSH management UI.

`window.hearth.system.onResume` reports operating-system resume so the mounted Terminal can refit, repair WebGL state, and request authoritative output when needed.

`window.hearth.getWindowOpenReason()` returns `initial | reactivation`. Renderer creates a default Local Terminal only for an initial window when the Workspace has no tabs. Reactivation preserves an intentionally empty Workspace.

Preload does not expose raw `ipcRenderer`, arbitrary channels, Node.js, arbitrary filesystem access, or generic command execution.

## Close confirmation

For a Local Terminal, `terminal.inspectClose` checks the PTY foreground process group. An idle Shell does not require confirmation. A running foreground process does.

Renderer presents confirmation and passes `confirmedRunningProcess: true` only after explicit user approval. Runtime checks again during user close so a Renderer race cannot bypass the boundary. WSL and SSH use conservative confirmation because local inspection cannot reliably prove remote foreground activity.

## Terminal Agent recovery

Supported kinds are `codex | claude | pi | opencode`. A provider-native session ID:

- is non-empty and at most 512 characters;
- must not begin with `-`;
- must not contain control characters.

Pi additionally requires an existing absolute session file. Runtime constructs fixed resume argv:

- Codex: `resume`;
- Claude: `--resume`;
- OpenCode: `--session`;
- Pi: `--session <session-file>`.

Persisted recovery state cannot provide arbitrary shell commands, full environments, or credentials.

## Resource ownership contract

`ResourceOwnershipRecord` contains:

- Workspace, tab, pane, and Runtime session identities;
- execution target;
- optional root `PID + creationTime`;
- ownership scope;
- session state and creation time.

Ownership scope is one of:

- Unix process group;
- Windows Job;
- WSL scope with distro, root PID, incarnation, and lease ID;
- local SSH transport.

The SSH scope describes only the local OpenSSH process. The protocol does not claim a remote PID and does not define active resource-sampling RPC or events.

## Stable Terminal errors

Important stable error codes include:

- `SSH_CLIENT_UNAVAILABLE`;
- `SSH_CONFIG_RESOLUTION_FAILED`;
- `SSH_CONFIG_TOO_LARGE`;
- `SSH_TARGET_NOT_FOUND`;
- `TERMINAL_TARGET_UNAVAILABLE`;
- `TERMINAL_CWD_UNAVAILABLE`;
- `TERMINAL_SESSION_NOT_FOUND`;
- `TERMINAL_NOT_WRITABLE`;
- `TERMINAL_SPAWN_FAILED`;
- `TERMINAL_SIGNAL_FAILED`;
- `TERMINAL_SNAPSHOT_TOO_LARGE`;
- `TERMINAL_SHUTDOWN_INCOMPLETE`;
- `TERMINAL_CLOSE_CONFIRMATION_REQUIRED`.

Credential failures and host-key prompts are system OpenSSH PTY interaction, not application RPC errors.

## Batched delivery semantics

One `terminal.data` sequence identifies a delivered batch, not necessarily one original PTY callback.
Batching preserves the concatenated byte stream and cumulative `byteLength` accounting. Snapshots
cover the final committed sequence; output merging cannot cross a queued snapshot or clear operation.

Input batching preserves the `terminal.write` 64 KiB UTF-8 limit. An optional `traceId`
(up to 80 ASCII letters, digits, or hyphens) correlates diagnostic input records; it is never sent
to the PTY and is omitted when diagnostics are disabled. Multiple local requests
may be outstanding, but Runtime applies writes for a host/session in request arrival order. A readiness
barrier waits for outstanding replies. Failed input is not automatically replayed because acceptance
may be uncertain. Remote panes retain a single outstanding request for compatibility with older relays.
