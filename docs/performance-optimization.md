# Memory and runtime performance optimization

Implemented and verified on 2026-10-03 against baseline `dcfc747`. Measurements below are local fixtures, not production telemetry or a prediction of total application RSS.

## Changes and resource ownership

| Area                | Implemented behavior                                                                                                                                                                                                                                                                                                                           |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| SQLite              | Additive Thread/sequence and ordinal indexes, including a partial user-message index. Cursor queries use explicit ranges without nullable `OR` predicates.                                                                                                                                                                                     |
| Chat projection     | Preserve unchanged message/activity arrays, reuse metadata-only Timeline projections, and update eligible streaming rows without rebuilding settled rows. Structural changes retain the complete projection path.                                                                                                                              |
| Background Chat     | Freeze presentation, timers, highlighting, and follow observers while Store events continue. Retain mounted geometry and refresh from the latest Store state on return. Existing view limits also cover hidden tabs in the current Workspace.                                                                                                  |
| Snapshot retention  | Reference-count mounted consumers. Reclaim only reloadable, unused snapshots; preserve drafts, disclosure/scroll state, and sequence watermarks. Running, dirty, saving, loading, or mutating Threads remain protected.                                                                                                                        |
| Caches              | Bound retained cache bytes as well as entry counts. Fence stale file reads using request identity instead of retaining a growing version map.                                                                                                                                                                                                  |
| Syntax highlighting | One lazy Worker performs complete Shiki tokenization with the existing languages and both themes. Render source immediately and progressively apply colors, including long single lines; memoize unchanged line/token groups.                                                                                                                  |
| Monaco              | Dynamically load Monaco from file editors, Diff viewers, and language intent handlers. Model disposal remains available without importing Monaco during startup.                                                                                                                                                                               |
| Provider sessions   | Check resident sessions every minute; stop resumable sessions after 30 minutes of inactivity. Recheck inside the send queues and protect running turns, approvals, compaction, queued work, and active children. Native resume and account/model configuration remain persisted.                                                               |
| Streaming IPC       | Send eligible text appends with a base sequence and previous content length. Reject duplicates; reload the authoritative snapshot on gaps or mismatches. Keep full durable SQLite projections and the existing 80 ms flush policy.                                                                                                             |
| Binary previews     | Return metadata instead of Base64. Main binds opaque resources to the calling window; Runtime enforces path, owner, version, range, and concurrency checks. Images use Blob URLs; PDF.js requests ranges. Close resources on failure, unmount, navigation, window exit, and Runtime shutdown. Mounted previews reopen after a Runtime restart. |

The Runtime protocol is now version **2**. The persisted storage format remains version **10**; indexes are created idempotently after existing migrations. Main, Preload, Renderer, and Runtime must be updated together.

## Defaults

These are internal limits, with no new user settings. Byte values estimate retained payloads; they do not cap V8, Chromium, or total process memory. Active consumers can legitimately retain additional data.

| Resource                        | Limit                                                                                                         |
| ------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| Unused Chat snapshots           | 8 snapshots / 64 MiB / 5 minutes; one 60-second sweep                                                         |
| Retained Chat views             | Existing 4 Workspace / 8 background tab / 10-minute policy; visible views protected                           |
| Streaming Markdown blocks       | 200 entries / 8 MiB; entries above 256 KiB are not cached                                                     |
| Code tokens                     | 160 entries / 16 MiB; entries above 1 MiB are not cached                                                      |
| Highlight Worker                | Terminate after 5 idle minutes; cancel queued work without consumers                                          |
| Unused Markdown images          | 100 entries / 64 MiB; images above 8 MiB released after their last consumer; deferred URL revocations counted |
| Runtime streaming message cache | 32 messages / 16 MiB; sequence-fenced and cleared when a turn settles                                         |
| Binary resources                | 128 retained handles; reads at most 1 MiB and 4 concurrent reads per window; existing 50 MiB file limit       |
| Provider processes              | 30-minute idle threshold, 60-second scan of resident sessions only                                            |

## Measurements

Environment: local macOS, Bun 1.3.14, Node 26.5.0, signed development Electron. The baseline was built from a separate clean `dcfc747` worktree using the same installed dependencies.

| Measurement                                                  | Before   | After                      |
| ------------------------------------------------------------ | -------- | -------------------------- |
| Production Renderer entry JS, actual uncompressed file bytes | 7.05 MB  | 3.97 MB, about 44% smaller |
| Thread sequence lookup, median                               | 3.836 ms | 0.005 ms                   |
| User-turn boundary lookup, median                            | 3.332 ms | 0.006 ms                   |
| User-turn boundary lookup, P95                               | 3.666 ms | 0.008 ms                   |

The SQLite fixture used an isolated in-memory database with 100,000 events, the target Thread owning the oldest 100 events, and 5,000 messages with 1 KiB bodies. Each query used 20 warmups and 200 samples. `EXPLAIN QUERY PLAN` confirmed range-index use without a temporary sort. This data distribution intentionally exercises the previous scan path; its speedup should not be generalized to every database operation.

The entry-size comparison excludes lazy chunks. Monaco and highlighting resources now load separately, so this is not a claim that the total distribution shrank by 44%.

In the Electron highlighting fixture, the 5,000-line case displayed the full source immediately and completed highlighting in about 2.54 seconds. Its initial React commit was 65.7 ms; subsequent highlight commits peaked at 6.9 ms. The long single-line case peaked at 1.3 ms per highlight commit. Timing varies with GC and machine load; the fixture asserts complete text/highlighting rather than fixed timing thresholds.

The binary fixture opened a 52,048,948-byte PDF, rendered page 10, and transferred about 19–24 MB across runs. It also decoded a PNG through a Blob URL, rejected reads after close, and confirmed that an invalid PDF released its resource while the error view remained mounted.

## Verification

- `bun run typecheck`: all five packages passed; desktop typechecking also passed after the final PDF cleanup change.
- `bun run test`: 1,343 passed and 2 failed across 215 files. Both failures also reproduce on clean `dcfc747`: `terminal-theme.test.ts` expects a different light background token, and `chat-composer-history.test.ts` expects references without the current empty `skills` field.
- Because the root test command stops at those Bun failures, its remaining stages were run separately: all 93 Node tests and all 16 message-queue tests passed.
- Production Renderer Vite build passed. Existing large-chunk warnings remain for heavyweight modules.
- Electron Chat scroll and Workspace retention fixtures passed. The hidden Chat received a content update, remained visually frozen, and returned with the latest content, the same mounted DOM, and scroll position within 1 px.
- Electron resource-monitor fixture passed with real PTYs, utilityProcess communication, the production Preload bridge, and restart/failure recovery.
- Electron binary-preview and highlighting fixtures passed. The binary fixture uses the production Preload, Runtime client/server, and FileManager with an isolated test Main and Workspace.
- Provider cleanup tests include queue-race and protection cases plus a real isolated child process: cleanup terminates its PID and recovery starts a fresh PID with the same native resume cursor.
- `git diff --check` passed.

The streaming stress fixture kept the bottom gap at zero and measured about 10 ms P95 commits. It still emitted the pre-existing `ResizeObserver loop completed with undelivered notifications` warning; clean `dcfc747` reproduced the same warning. This run is not an error-free streaming validation.

No live Codex, Claude, Pi, or OpenCode account was exercised through a 30-minute idle/recovery cycle. Provider process tests use an isolated adapter. A packaged-app soak test and a controlled before/after RSS comparison remain outstanding; cache limits and bundle/query measurements do not establish those results.

## Re-running the Electron fixtures

Start Renderer Vite on port 5174 from `apps/desktop`:

```sh
bunx vite --config vite.renderer.config.mts --host 127.0.0.1 --port 5174
```

From the repository root, build the binary fixture dependencies:

```sh
bun build apps/desktop/test/file-preview.runtime.ts --target=node --format=cjs --external node-pty --external @parcel/watcher --outfile apps/desktop/.vite/resource-test/file-preview-runtime.cjs
bun build apps/desktop/src/main/runtime-client.ts --target=node --format=cjs --outfile apps/desktop/.vite/resource-test/client.cjs
bun build apps/desktop/src/preload/index.ts --target=node --format=cjs --external electron --outfile apps/desktop/.vite/resource-test/preload.cjs
```

Run each entry with the signed development Electron binary under `apps/desktop/.electron-dev` created by the development launcher:

These visible checks require `HEARTH_RUN_WINDOW_TESTS=1`; otherwise they report
`SKIPPED` before starting. Run them only for explicit performance investigation
or release verification, not after ordinary UI changes.

- `apps/desktop/test/file-preview.electron.cjs`
- `apps/desktop/test/performance.electron.cjs`

For scroll and Workspace retention behavior, use the shared hidden-window launcher
on demand: `bun run test:ui chat-scroll` or
`bun run test:ui chat-workspace-retention`. These are not part of routine checks;
see `apps/desktop/test/README.md`. Keep the performance fixture separate so its
foreground measurement conditions remain unchanged.

The resource-monitor fixture has its additional build commands at the top of `apps/desktop/test/resource-monitor.electron.cjs`. Use isolated fixtures rather than real Provider conversations for repeatable regression checks.
