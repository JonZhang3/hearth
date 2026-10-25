# Cold startup and optional maintenance

The desktop opens its window and Runtime in parallel. Runtime readiness covers storage migration,
interrupted-work recovery and navigation, but does not wait for the login shell, Agent Bridge,
Provider discovery, account usage or attachment garbage collection.

The Renderer sends `workspace-ready` after the initial workspace settles and paints, including a
recoverable error surface. Main validates the sender, remembers the signal for Runtime replacement,
and forwards it to the current Runtime. Optional work starts three seconds later. The existing
`paint-ready` MCP gate remains independent. Headless relays release optional work after base startup.

## Ownership and safety

- One login-shell probe supplies PATH, Agent configuration roots and executable locations. Tool
  requests share this promise; workbench snapshot RPCs do not wait for it. Terminal creation waits
  for the Bridge before resolving recovery executables, installing hooks or creating a PTY.
- Initial Provider probes run serially. Background stages are ordered: environment/discovery,
  Bridge, usage, attachment collection, then storage maintenance. A user request can initialize its
  required capability earlier. Shutdown aborts scheduling and joins work before closing storage.
- Attachment references are read in pages of 64 rows, with event-loop yields. Any database mutation
  invalidates the scan for further deletion. Directories touched by attachment operations in this
  Runtime are protected for its lifetime. The final revision/access check and quarantine rename
  execute in one event-loop turn; recursive deletion is asynchronous. Interrupted quarantine cleanup
  is retried on the next run. Active use may intentionally postpone garbage collection to another launch.
- Essential queue, submission, archive and Session recovery stays before readiness, using narrowed
  queries. Session saves prune empty Threads only in affected Workspaces. Background pruning uses
  small batches and checks current references at deletion time.
- Navigation trigger DDL is versioned, while missing-row and ownership repair remains mandatory.
  Full foreign-key validation stays inside actual schema upgrades. Ordinary maintenance checks use
  a separate read-only SQLite Worker and can be cancelled.
- Settings and global search load on first use. Retained workbench/editor ownership is unchanged.
  GPU warmup starts in idle time after workspace readiness; application updates start after the
  workspace rather than the first native frame.

## Diagnostics and measurements

Set `HEARTH_STARTUP_TRACE=1` for phase timings. Main phases use process uptime; Runtime phases report
individual durations. Renderer also marks `hearth.react-scheduled` and `hearth.workspace-ready` in
its Performance timeline. Diagnostic phase payloads contain no environments or conversation content.

Local macOS, signed development Electron, isolated profiles, production builds, fresh processes.
These are **single samples**, not medians, P95 results, filesystem-cache-cold measurements, or release
DMG benchmarks. Baseline sources were taken from the pre-change Git revision in a separate directory.

| Scenario                                                             | Before workspace usable | After workspace usable |
| -------------------------------------------------------------------- | ----------------------: | ---------------------: |
| Empty profile; each login shell artificially sleeps 2 seconds        |                  4.91 s |                 1.20 s |
| 20,001 messages, 201 Threads, 1,000 expired files; restores one Chat |                  1.59 s |                 1.15 s |

The shell-delay case proves removal of the global wait, not a universal 76% speedup. First-window
paint was approximately 0.65–0.89 s in these samples and did not consistently improve. The history
fixture also opened global search and Settings through their real keyboard shortcuts after startup.
Some runs emitted pending-RPC connection-closed messages during intentional shutdown, on both versions;
no Renderer errors were observed before the workspace became usable or during the interaction checks.

In a separate six-second run with the same synthetic history and disabled Providers, all background
stages completed. Attachment maintenance took 362 ms and storage maintenance (including the read-only
Worker check) took 69 ms. Concurrent workbench snapshot RPCs had 1.74 ms P95 and 13.65 ms maximum latency
across 115 samples. This measures one local workload, not real Provider/network load or slow disks.

A matched minified Vite Renderer build at the measurement checkpoint reduced entry JS from 5,206,293 to 5,003,317 bytes (3.9%).
This excludes lazy chunks and is not the total application size or a claim about the Electron build's
minification settings. Existing large-chunk build warnings remain.

## Verification and reproduction

- Full `bun run test`: 2,877 passed, 35 skipped, 0 failed at the full-suite checkpoint. The additional
  Terminal-readiness and first-use Provider-discovery regressions subsequently passed in focused suites.
- `bun run typecheck` and production Electron/Vite builds passed.
- Focused tests cover cancellation, failed initialization/retry, singleflight discovery, Terminal
  readiness, attachment reference changes/live access, paginated scans and off-thread integrity checks.
- Windows/Linux native startup, real Provider sign-in, long-running usage refresh and live Provider/network
  workload latency have not been measured. No real user profile or conversation was used by the fixture.

Run the non-window startup integration suite with `bun run test:runtime-startup`.

After building with `bunx electron-vite build` from `apps/desktop`, run the visible fixture explicitly:

```sh
HEARTH_RUN_WINDOW_TESTS=1 HEARTH_TEST_SHELL_DELAY_SECONDS=2 \
  apps/desktop/node_modules/.bin/electron apps/desktop/test/cold-start.electron.cjs

HEARTH_RUN_WINDOW_TESTS=1 HEARTH_TEST_STARTUP_HISTORY=1 HEARTH_TEST_STARTUP_INTERACTIONS=1 \
  apps/desktop/node_modules/.bin/electron apps/desktop/test/cold-start.electron.cjs
```

Prefer the signed development Electron executable prepared by the development launcher on macOS.
The stock executable may report the missing notification-permission helper. To compare a separate
build, set `HEARTH_STARTUP_BUILD_ROOT` to its `apps/desktop` directory. The seed/build setup is excluded
from fixture timing. Visible performance checks are not included in the default test command.

Set `HEARTH_TEST_STARTUP_MAINTENANCE=1` together with `HEARTH_TEST_STARTUP_HISTORY=1` to disable
Providers in the synthetic database, wait for background maintenance, and sample snapshot RPC latency.
