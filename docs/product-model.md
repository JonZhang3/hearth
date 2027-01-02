# Hearth Product Model

## Purpose

This document describes the current product ownership model. Contracts remain the executable source of truth; this document explains why the entities exist and which layer owns them.

## Product hierarchy

```text
Application
├── Standalone Chat (placeholder)
└── Project
    └── Workspace (folder root or Git working tree)
        ├── Tabs
        │   ├── Terminal
        │   ├── File
        │   ├── Git Diff
        │   ├── Chat
        │   └── Browser (placeholder)
        └── Workspace tools sidebar
            ├── File Explorer
            ├── Source Control
            └── Agent Chat History (placeholder)
```

A Project is a local folder root. It may be a regular folder or a Git repository. A regular folder has one root Workspace; a Git Project may have one Workspace for each discovered working tree. The Workspace owns filesystem/Git context, tabs, tool-sidebar state, and recoverable UI state.

Standalone Chat is application-scoped and must not be represented as a synthetic Project or Workspace. Its visible surface and persisted application field are currently placeholders.

## Current capability status

| Surface                           | Status          | Current behavior                                                                                                                             |
| --------------------------------- | --------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| Project and Workspace navigation  | Implemented     | Add folders, initialize Git, create repositories, clone remotes, discover worktrees, and restore navigation.                                 |
| Terminal Tab                      | Implemented     | Local PTY UI with Runtime-owned sessions, bounded history, snapshots, backpressure, and supported Agent CLI recovery.                        |
| File Tab                          | Implemented     | Text editing, save and conditional save, crash-recovery drafts, Monaco, and specialized preview surfaces.                                    |
| Git Diff Tab                      | Implemented     | Status, committed, and commit-file diffs; editable unstaged working copies retain dirty drafts.                                              |
| File Explorer                     | Implemented     | Bounded listing and watching, create, rename, copy, trash, native open/reveal, visibility filters, and inline editing.                       |
| Source Control                    | Implemented     | Status, compare, history, diffs, stage/unstage/discard, commit, tag, branch, recovery, and remote actions.                                   |
| Provider Settings                 | Implemented     | Provider discovery, configuration, model catalogs, application-wide model selection, and maintenance actions.                                |
| Chat Tab                          | Implemented     | Workspace-scoped Thread UI with durable messages, activities, Provider sessions, streaming updates, approvals, questions, plans, and drafts. |
| Browser Tab                       | Placeholder     | It has a recoverable tab identity but no live WebView resource.                                                                              |
| Standalone Chat                   | Placeholder     | Navigation exists, but no application-level Chat resource is created.                                                                        |
| Agent Chat History                | Placeholder     | The Workspace tool exists but does not expose Provider history.                                                                              |
| SSH hosts                         | Implemented     | Projects, files, Source Control, Terminals, commands, Chats, browser pages, file transfers, and saved port forwards of a host, through the service Hearth installs there. Settings restart, stop, or uninstall that service. |
| Remote control                    | Implemented     | Work in the Projects of another computer, end-to-end encrypted, after pairing the two with a code. Phones scan a QR code instead. They connect directly in the same network, and otherwise through a relay if there is one. Used like an SSH host and listed with them in the settings. Off until the user turns it on. |
| WSL Terminal selection UI         | Not implemented | Contracts and Runtime adapters exist, but the UI does not offer WSL targets.                                                                 |
| Terminal split UI                 | Not implemented | The persisted layout schema supports splits; the current UI creates one leaf.                                                                |

## Project

A Project contains:

- a stable Hearth ID;
- a display name;
- a canonical absolute root path;
- `git` or `none` VCS state;
- creation and update timestamps.

Adding an existing folder supports detection, explicit Git initialization, or opening it as a regular folder. Detection may require user confirmation before initializing Git. An unavailable Git executable can be handled by the explicit folder path, while a requested Git initialization or repository creation must not silently degrade after a real Git failure.

Creating a Project interprets Location as a parent directory, validates one portable directory name, runs non-interactive `git init`, and creates an empty `Initial commit` before persistence. Clone also interprets Location as a parent directory and derives the final directory name from a validated remote URL. Create and clone failures do not persist a Project and do not automatically delete filesystem output that Git may already have created.

Adding any linked worktree from an existing repository resolves the main working tree before duplicate detection. A regular-folder Project can later become a Git Project when synchronization observes an external `git init`.

## Workspace

A Workspace contains:

- its owning Project ID;
- a stable Hearth ID;
- a canonical absolute path;
- nullable branch and HEAD metadata;
- a main-working-tree flag;
- `available` or `unavailable` availability.

Git is authoritative for working-tree membership and Git metadata. Synchronization updates known worktrees and marks missing ones unavailable instead of silently deleting persisted UI state. A missing local worktree that has no Chat and no unsaved file is no longer listed while its Project's folder is there; its record stays, so it returns with the same identity if its directory does. A regular-folder Workspace has null branch and HEAD values.

Workspace identity, not a tab, authorizes filesystem and Git operations. Renderer-supplied paths are relative resource selectors; Runtime resolves them against the stored, available Workspace root.

## Workspace tabs

`WorkspaceTab` is a recoverable union:

- `TerminalTab` stores a stable pane model and launch configuration, not a live Runtime session;
- `FileTab` stores file identity, view mode, and only the unsaved content and disk baseline needed for recovery;
- `GitDiffTab` stores a typed diff source and only permits a dirty working copy for an unstaged status diff;
- `ChatTab` stores one immutable Workspace and Thread reference, not Provider or Workspace resources;
- `PlaceholderTab` preserves known unimplemented and unknown future kinds.

Tabs support activation, ordering, closing, and restart recovery. Invalid active references are normalized. Unknown kinds remain recoverable and render as generic placeholders.

The active Git Diff Editor remains mounted and full-width while the right sidebar changes visibility or switches tools, preserving Monaco models, selection, undo history, and view state.

Closing a File or editable Git Diff tab must resolve dirty-draft policy before removing it. Closing a Terminal tab is a Runtime operation: the process ownership boundary is inspected and stopped, session and history cleanup completes, and only then is the tab removed from the Workspace snapshot.

A Chat tab binds to exactly one Thread ID for its complete lifetime. Closing an idle tab removes only the view reference. Closing a running response or pending interaction requires confirmation and interrupts the active turn while retaining the durable Thread.

## Terminal ownership

```text
Workspace
└── Terminal Tab
    └── Layout
        └── Terminal Pane
            └── Runtime Terminal Session
                └── PTY process ownership scope
```

`TerminalPaneId` is stable across application restarts. `TerminalSessionId` belongs to one Runtime instance and is never persisted. A window recreation can attach the same live Runtime session; a Runtime restart creates a new session identity from the pane configuration.

Activated Terminal views are retained across ordinary tab and right-sidebar switches. Hidden views stop receiving ordinary output data while Runtime continues updating the headless model and bounded history. A hidden view may be cold-parked after the retention delay and budget rules allow it; reopening then restores from a Runtime snapshot.

Supported Local Agent CLIs may resume provider-owned sessions in a new PTY when a validated recovery record exists. This does not convert a Terminal into a Hearth Chat Thread and does not revive an old PTY process.

## Workspace tools sidebar

The right sidebar belongs to the Workspace. Its snapshot stores:

- visibility and width;
- the active tool;
- Source Control view mode;
- collapsed sections and change areas;
- section heights;
- comparison target and history scope preferences;
- collapsed branch paths.

File Explorer and Source Control are live Workspace resources. Agent Chat History remains a placeholder. Source Control is unavailable for a Project whose current VCS state is `none`.

## Provider boundary

Provider adapters and settings exist in Runtime. Workspace Chat creates Hearth-owned Threads while Standalone Chat remains a placeholder. Provider-native sessions used by maintenance or bounded text-generation features are not Workspace tabs.

Chat ownership is:

- `Thread`: Hearth-owned Chat identity, title, scope, and lifecycle;
- Provider binding: location of provider-native session and transcript state;
- `ChatTab`: a Workspace reference to a Workspace-scoped Thread;
- Standalone Chat: an application-scoped Thread that does not belong to a Workspace.

Runtime normalizes Provider events into append-only product events and durable Timeline projections. Provider-native cursors remain recovery metadata and do not replace the Hearth-owned Thread projection.

## Domain invariants

1. A Workspace belongs to exactly one Project.
2. A Workspace represents one regular folder root or one Git working tree.
3. Workspace tool state is isolated by Workspace.
4. Terminal, Browser, File Explorer, File, Git Diff, and Source Control resources do not belong to a Chat Thread.
5. Standalone Chat does not require a Project or Workspace.
6. Paths, branch names, and provider-native session IDs are not Hearth entity primary keys.
7. Project, Workspace, file, and Git operations must not silently delete user data.
8. Placeholder resources must not create fabricated runtime state.
9. Terminal pane identity is recoverable; Terminal session identity is not reusable across Runtime instances.
10. Hearth-owned Terminal process scopes must be explicitly reclaimed during application shutdown.
11. Renderer input never grants filesystem, Git, process, or credential authority by itself.
12. A Chat tab cannot change its Thread ID after creation.
13. Provider and model configuration can change only before the first durable Message; the first Message locks both values atomically.

## Layer boundaries

- `internal/contracts` defines transport-neutral types, events and validation.
- `internal/core` contains pure domain rules.
- `apps/runtime/internal/runtime` owns Provider integration, SQLite, Git, PTY, SSH and worktree operations.
- `apps/desktop/cmd/workbench` owns the MyGo desktop and window lifecycle. It communicates with the Runtime, which can outlive it, through `apps/runtime/runtimeclient`.
