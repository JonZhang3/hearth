# Hearth Persistence Model

> Historical Electron implementation and measurements. For current development and verification, see the [Native guide](../apps/desktop/README.md).

## Principles

Hearth persists product identities, user preferences, and bounded recovery state. It does not copy an external system's data into a second authoritative business history.

The main ownership rules are:

| Data                                   | Authority                                            | Persisted Hearth representation                                                                               |
| -------------------------------------- | ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| Project and Workspace identity         | Hearth plus filesystem/Git facts                     | Stable IDs, relationships, paths, VCS state, and nullable Git metadata in SQLite                              |
| Workspace tabs and tools               | Hearth                                               | Versioned Workspace Session snapshot in SQLite                                                                |
| Unsaved File/Git Diff edits            | Hearth recovery state                                | Dirty draft and disk baseline inside the Workspace Session snapshot                                           |
| Application navigation                 | Hearth                                               | Singleton Application Session snapshot in SQLite                                                              |
| Provider configuration and model cache | Hearth and the configured Provider                   | Provider records, application settings, and validated model catalogs in SQLite                                |
| Chat Threads and Timeline              | Hearth                                               | Append-only events plus validated Thread, Message, Activity, Provider session, and Turn projections in SQLite |
| Git worktrees and repository content   | Git and filesystem                                   | Synchronized Workspace metadata only; no repository-content copy                                              |
| SSH targets                            | Hearth and explicitly imported OpenSSH configuration | Non-secret target configuration in SQLite                                                                     |
| Terminal output                        | Runtime terminal model                               | Bounded ANSI history files outside SQLite                                                                     |
| Electron profile data                  | Electron/Chromium                                    | Operating-system application directories                                                                      |
| Window state                           | Electron Main                                        | `window-size.json` under Electron `userData`                                                                  |

Workspace Chat tabs reference durable product Threads. Standalone Chat remains a placeholder and does not create an application-scoped Thread.

## Storage locations

Runtime business data uses the Hearth data root:

- development: `~/.hearth-dev`;
- packaged application: `~/.hearth`.

This root contains the Runtime SQLite database, Terminal history, and managed Agent hook/runner files.

Electron profile, Cookies, Cache, Renderer `localStorage`, logs, and crash data use Electron's operating-system defaults. Development uses the internal application name `Hearth Dev`, keeping its Electron profile separate from packaged `Hearth`. Legacy Electron profile files under the Runtime data root are not migrated or deleted automatically.

## SQLite schema and migrations

SQLite enables:

```sql
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
```

Current tables:

- `schema_migrations`;
- `provider_instances`;
- `provider_application_settings`;
- `provider_model_catalogs`;
- `projects`;
- `workspaces`;
- `workspace_sessions`;
- `application_session`;
- `ssh_targets`;
- `terminal_agent_recovery`;
- `chat_threads`;
- `chat_messages`;
- `chat_activities`;
- `chat_revision`;
- `provider_sessions`;
- `provider_turns`.

The current schema is created in one step, as `schema_migrations` version 1. Runtime rejects any other recorded version instead of attempting an untyped upgrade.

## Project and Workspace records

`projects` stores a stable ID, display name, unique root path, `git | none` VCS state, and timestamps.

`workspaces` stores a stable ID, owning Project, unique path, nullable branch and HEAD, main-working-tree flag, and availability. A regular folder has one main Workspace with null branch and HEAD. A Git Project stores worktree facts synchronized from Git.

Project creation and clone interpret Location as a parent directory. Persistence occurs only after Git completes and the resulting repository passes Project validation. A failed operation does not write a Project record and does not automatically delete filesystem output that may already exist.

Clone `operationId`, phase, and percentage are transient `project.clone.progress` Runtime events. They are not part of Project, Workspace, Workspace Session, or Application Session state.

## Workspace Session v1

Each Workspace owns one versioned JSON snapshot. The executable schema is `WorkspaceSessionSchema` in `packages/contracts/src/workspace.ts`.

A v1 snapshot contains:

- `workspaceId`;
- recoverable `tabs`;
- nullable `activeTabId`;
- sidebar visibility, width, and active tool;
- Source Control view mode, collapsed state, section heights, comparison target, history scope, and branch-tree state;
- `updatedAt`.

The tab union contains:

- `TerminalTab`: stable pane IDs, layout, target, Shell profile, cwd policy, title, and optional custom title;
- `FileTab`: Workspace-relative file identity, view mode, optional dirty draft, and optional disk baseline;
- `GitDiffTab`: typed status/commit diff source and, only for an editable unstaged diff, optional dirty draft and disk baseline;
- `ChatTab`: one immutable Workspace and Thread reference;
- `PlaceholderTab`: recoverable data for unimplemented or unknown future kinds.

Workspace Session must not contain:

- live `TerminalSessionId` or `runtimeInstanceId` values;
- PID, process-group, Job Object, WSL lease, or local SSH transport state;
- passwords, passphrases, private-key content, temporary tokens, or complete process environments;
- Terminal ANSI history;
- full copies of clean files or Git repository history.

Dirty File and Git Diff text is a deliberate exception to the no-file-copy rule: it is Hearth-owned crash-recovery state, not a replacement for the disk file. A disk baseline is retained so save can detect external changes.

Runtime accepts only the current Workspace Session v1 shape; there is no migration path from an earlier version. Core still repairs duplicate identities and invalid active Terminal pane references without starting a Shell or performing filesystem/Git mutations.

## Application Session v1

The singleton Application Session stores:

- current Project ID;
- current Workspace ID;
- current view (`workspace | standalone-chat`);
- the current placeholder status for Standalone Chat;
- update time.

Standalone Chat does not create a fabricated Workspace, Thread, or Provider session.

## Provider persistence

`provider_instances` stores validated Provider configuration used by Runtime. Renderer receives a safe settings projection rather than resolved environment values.

`provider_application_settings` stores application-wide Provider preferences, currently update checking and the optional model used for bounded text generation such as commit-message generation.

`provider_model_catalogs` stores a validated model list, Provider kind, configuration fingerprint, and discovery time. The configuration fingerprint prevents a catalog from being reused after its relevant Provider configuration changes. Deleting a Provider instance cascades to its catalog.

Workspace Chat persists normalized messages and activities as Hearth product state. `provider_sessions` and `provider_turns` retain validated resume cursors, status, and native references needed to reconnect the matching adapter. Provider-native data remains Provider-owned and is not exposed directly to Renderer.

The first user Message, `messageCount`, and `configurationLocked` update in one immediate transaction. Drafts do not lock configuration. Once locked, Runtime rejects Provider or model changes even if Renderer state is stale or bypassed.

## SSH targets

`ssh_targets` stores a target ID, source, JSON configuration, and update time. Allowed data includes endpoint, username, identity-file path, identity-agent configuration, `IdentitiesOnly`, GSSAPI, `ProxyCommand`, and `ProxyJump`. A paired computer is a target as well, with its public key, its address at the relay, and the relay if there is one, instead of an endpoint.

`remote-control.json` in the data folder, which only the user can read, holds this computer's own key, its secret for the relay, its name, whether it may be controlled, the devices that may control it, and where the computers that it controls were last reached in the network. It never leaves the computer.

It must not store passwords, passphrases, private-key content, agent identity material, Kerberos tickets, or temporary host-key confirmation. An `ssh-config` target changes only through explicit import; a `manual` target is never overwritten by import. Removing a target does not silently restore it from OpenSSH configuration.

## Terminal Agent recovery

`terminal_agent_recovery` is keyed by Workspace, tab, and pane. It stores:

- supported Agent kind;
- provider-native session ID;
- an existing Pi session file when required;
- cwd;
- allow-listed configuration locations;
- capture/update time and recovery state.

It does not store a Runtime session ID, PID, password, authentication token, complete environment, prompt text, or arbitrary shell command.

Only owned Local Terminals participate. Runtime checks existing recovery records during the session and before controlled shutdown without scanning unrelated system processes. Closing a Terminal tab deletes its recovery record. A Pi plan path that was never created is not a valid recovery point.

## Terminal history

ANSI history is stored under `terminal-history`, isolated by Workspace and pane identity. Defaults are:

- 5 MiB per pane;
- 200 MiB globally;
- least-recently-accessed exited and unopened history is evicted when the global quota is exceeded;
- metadata is committed through temporary-file replacement so it cannot point at partially written body data.

A controlled application shutdown retains bounded history only when a valid Agent recovery record needs it. Ordinary Terminal history is removed after its process scope closes. Explicit Terminal tab close always removes the corresponding history. Runtime failure may leave bounded recovery history, which a new Runtime can present with a visible recovery boundary.

## Resource ownership state

Live process ownership is Runtime memory, not Workspace Session data. `ResourceOwnershipRegistry` records Workspace, tab, pane, Runtime session, target, root process identity, and platform ownership scope.

SSH ownership covers only the local system OpenSSH transport. Hearth does not persist or claim ownership of remote detached processes. CPU, RSS, private memory, sampling errors, and metric history are not currently persisted.

## Write policy

`SessionSnapshotStore` exposes updated in-memory state immediately and coalesces SQLite writes:

- 1-second trailing debounce;
- 5-second maximum delay;
- all dirty Workspace snapshots are written together;
- controlled Runtime shutdown forces a flush;
- Project and Workspace relationship changes use their own immediate storage transactions.

Renderer submits complete schema-validated snapshots. It does not control SQLite timers or issue SQL.

## Restart recovery

1. Runtime opens SQLite, validates migrations 1 through 4, and enables WAL.
2. Runtime initializes Provider configuration and refreshes known Projects without allowing one unavailable path to block startup.
3. Renderer reads Project, Workspace, and Application Session state.
4. Selecting a Workspace loads and normalizes its Workspace Session.
5. File, Git Diff, Terminal, Chat, and placeholder tabs are restored with sidebar state.
6. Dirty drafts remain recoverable and are checked before application shutdown.
7. Missing Workspace paths remain `unavailable` instead of blocking startup.
8. A regular-folder Project is upgraded when synchronization observes a Git repository.

Terminal recovery then follows the separate lifecycle described in [`terminal-architecture.md`](./terminal-architecture.md): stable pane configuration is restored, live Runtime sessions are attached when possible, and new PTYs receive new Runtime session IDs.

Chat recovery loads the latest Thread snapshot and ordered Timeline projections, then resumes supported Provider sessions from validated cursors. A previously running Turn becomes interrupted before recovery; failure remains explicit and does not create a replacement Thread or change its locked Provider and model.
