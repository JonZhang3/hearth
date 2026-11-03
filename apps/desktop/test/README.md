# Desktop tests

Run commands from the repository root.

Use focused non-window tests and typecheck for routine changes. `bun run test`
does not start Electron or browser UI fixtures. Do not run every UI fixture after
each feature or style change. Use the affected fixture only when its behavior
cannot be verified at a lower layer; visible native automation is for explicit
native verification or release checks.

## On-demand DOM fixtures (hidden window)

Start Vite from `apps/desktop`:

```sh
bunx vite --config vite.renderer.config.mts --host 127.0.0.1 --port 5174 --strictPort
```

Then run one fixture from the repository root:

```sh
bun run test:ui chat-scroll
```

Available names: `windows-menu` (custom Windows menus, hover switching, click toggling, keyboard, editing focus and Monaco model operations; clipboard events are simulated without touching the system clipboard), `source-control-notifications` (final-only remote operation notifications, deduplication and failure), `github-tasks` (scoped filters, stale requests and retained task state), `settings-loading` (idle shell preload, lazy sections, deferred Skills search and navigation), `header-toolbar` (responsive overflow, menu actions, focus and retained panels), `sidebar-tools` (on-demand tools, close controls and retained content), `toast` (notification lifetimes, keyboard focus, live announcements, semantic contrast and document relocation), `sidebar-ordering`, `chat-title-settings`, `provider-arguments` (Terminal argument editing and clearing), `app-updates`, `tab-switcher`, `chat-scroll`, `chat-workspace-retention`, `chat-details` (responsive workspace controls, nested dialogs and tab context), `chat-tool-layout`,
`website-favicon`, `chat-composer-configuration`, `chat-task-list`. They share one launcher and retain their existing behavior
checks. There is intentionally no default selection or run-all mode.

The launcher uses an isolated temporary profile, a hidden window, and disabled
background throttling. It never shows or focuses the window by default. Set
`HEARTH_RUN_WINDOW_TESTS=1` only for visible inspection, or
`HEARTH_TEST_SCREENSHOT=/absolute/path.png` to capture the result without showing
the window. Hidden fixtures do not prove OS focus, dragging, or Spaces behavior.

For xterm mouse, context-menu selection, and clipboard protocol regressions, run
`node scripts/test-terminal-interaction.cjs --hidden`. This isolated Electron fixture
uses synthetic DOM events and a clipboard stub; it does not verify native menus,
real Provider sessions, or the operating system clipboard.

Performance measurements and native interaction suites remain separate because
window visibility and foreground state can affect their results.

## Visible entry points and manual demos

Every test entry that shows a native window or requests native focus must call
`scripts/require-window-tests.cjs` before imports with side effects. Without
`HEARTH_RUN_WINDOW_TESTS=1`, it prints `SKIPPED` and exits before building fixtures
or launching Electron. A skipped entry is not a passing verification.
This also applies to the `scripts/test-terminal-*.cjs` launchers and Diff fixtures.
Hidden DOM fixtures keep their own on-demand commands and do not require this flag.

For a visible entry without a package command, explicitly set the flag when
running it with Electron; preserve the fixture-specific build and Vite prerequisites:

```sh
HEARTH_RUN_WINDOW_TESTS=1 apps/desktop/node_modules/.bin/electron apps/desktop/test/scripts-control.electron.cjs
```

`bun run demo:chat-streaming` opens the **manual** streaming demo (Vite port 5174).
Use Replay/Burst/Stop and inspect the result, then close the window. Its
`chat-streaming.manual.electron.cjs` entry and `chat-streaming.demo.tsx` page code
do not report automated PASS/FAIL and must not be included in regression runs.

## Bundled Node suites (no windows)

`bun run test:chat-queue` and `bun run test:chat-branching` share
`scripts/test-bundled-node.cjs`. Each command bundles only its named suite into a
temporary directory, executes it with Node for SQLite support, and removes the
bundle on success or failure. Both remain part of `bun run test`.

## Routine regression (no windows)

```sh
bun run test:tabs
```

This runs the shared-state, geometry, retained-Chat and native lifecycle unit tests.
The native lifecycle suite uses an isolated Electron fake process; it never launches
Electron. It checks capability tickets, window options, readiness, relocation,
return acknowledgments, failed return recovery and shutdown flush recovery.
These tests also run as part of `bun run test`.

Use this suite for routine logic changes. Add targeted cases for regressions rather
than running interactive automation after every change.

## Explicit native verification (opens windows)

With the fixture Vite server on port 5174, verify Tab switching through native
Electron input, independent windows and a real Browser guest:

```sh
HEARTH_RUN_WINDOW_TESTS=1 apps/desktop/node_modules/.bin/electron apps/desktop/test/tab-switcher.electron.cjs
```

This uses isolated test sessions and does not start real Providers or PTYs.

```sh
bun run test:tabs:native
bun run test:tabs:spaces
```

The second command is macOS-only and requires Xcode CLI tools. It enters full screen
and switches real Spaces to verify Chat and Terminal presentation and return.
Run it when changing macOS presentation or full-screen behavior.

```sh
bun run test:tabs:ui
```

The UI suite requires the desktop Vite server at `http://127.0.0.1:5197`, or a built
fixture supplied with `HEARTH_TAB_FIXTURE_FILE`. It checks real DOM adoption,
editor identity, focus, menus and PTY retention using seven named scenarios:
Chat editor, undo and Workspace switching; Terminal baseline, menus, Workspace
switching and dialog return. The editor/undo order preserves the history check.
Existing relocation and resource-close checks run afterward.
Run it when changing cross-document UI or editor/Terminal lifecycle behavior.
Do not run visible suites concurrently or interact with their windows during a run.

For release or repeated-adoption investigation only:

```sh
bun run test:tabs:stress
```

This runs the same scenarios plus 20 extra detach/restore cycles per tab type
(47 scenario/stress cycles total, excluding the subsequent relocation checks).
The extra cycles verify retained identity and restoration without repeating the
menus, editing, or dialog workflows. Ordinary UI verification does not run them.

These commands set `HEARTH_RUN_WINDOW_TESTS=1` explicitly. Direct Electron entries
use the shared opt-in guard described above.
Unit tests cannot prove native Space placement, OS focus or real DOM rendering;
keep these opt-in suites for those boundaries and release verification.

## Header and resize platform coverage

Header double-clicks use a native macOS observer or Windows caption messages.
Linux currently retains native dragging but has no custom header double-click
observer: Electron exposes no equivalent Linux message hook.

macOS uses native bounds animation. Windows and Linux use a cancellable 200 ms
bounds transition for programmatic width toggles, respecting reduced-motion
settings. The headless tests cover interpolation, cancellation, coordinate
conversion and exclusion regions. They do not prove Windows native input or
Linux compositor behavior; Wayland in particular controls window positioning.

## Tooltip and HoverCard focus regression (hidden window)

```sh
bun run test:tooltip-host
```

This uses a hidden Electron window and a same-origin child document. It moves one
live Portal between documents and checks hover dismissal, pointer release/focus,
and scroll dismissal. Controlled and uncontrolled Tooltip/HoverCard cases also
cover window-blur dismissal, restored child-button focus, pending opens, fresh
keyboard/pointer interaction, and host isolation. Window focus events are synthetic;
this does not prove native application switching. It does not show or focus a native
window and is kept out of the routine unit suite. Run it after changing shared hint
focus behavior, Tooltip host bindings, or the Radix Tooltip patch.

## Terminal TUI streaming (visible, opt-in)

With the fixture Vite server on port 5197 and a locally installed Claude CLI:

```sh
HEARTH_RUN_WINDOW_TESTS=1 apps/desktop/node_modules/.bin/electron apps/desktop/test/detached-tabs-ui.electron.cjs --terminal-tui
```

This runs the production Terminal tab and Preload against an isolated PTY, headless model,
operation queue, and flow controller. Main IPC handlers are fixture adapters, not the full
Runtime supervisor. A local mock API streams 600 lines through the real CLI with an isolated
configuration and disabled hooks; no paid model request is made. Native mouse events verify
scrolling and nonempty application selection during output, after completion, after tab
restoration, and after select-all/clear as a control. Results and a screenshot are saved in
the printed temporary directory. This does not prove physical trackpad or OS IME behavior.
