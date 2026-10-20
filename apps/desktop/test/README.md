# Detached Tab tests

Run commands from the repository root.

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
editor identity, focus, menus and PTY retention across 40 native window cycles.
Run it when changing cross-document UI or editor/Terminal lifecycle behavior.
Do not run visible suites concurrently or interact with their windows during a run.

Both Electron scripts exit without launching their tests unless
`HEARTH_RUN_WINDOW_TESTS=1` is set. The explicit commands above set this flag.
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

## Tooltip cross-document regression (hidden window)

```sh
bun run test:tooltip-host
```

This uses a hidden Electron window and a same-origin child document. It moves one
live Portal between documents and checks hover dismissal, pointer release/focus,
and scroll dismissal. It does not show or focus a native window and is kept out of
the routine unit suite. Run it after changing Tooltip host bindings or the Radix
Tooltip patch.
