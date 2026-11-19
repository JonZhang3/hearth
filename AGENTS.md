# Hearth

TypeScript/Electron desktop coding-agent application.

## Task Execution

- For native migration, read [native-todo.md](docs/native-todo.md) sections 2–3 and the active item's evidence in [native-parity.md](docs/native-parity.md). Follow their execution and acceptance protocol; do not start goal mode.
- Keep the user's entire requested module as the delivery scope. Internal steps, checkpoints and commits do not reduce that scope or end the task. Continue eligible work without asking the user to say "continue" again.
- Complete one user flow end to end, including required UI, runtime and persistence dependencies; then verify it and continue within the requested scope. Return from dependency work to the owning acceptance criterion; do not expand into unrelated work or substitute simplified flows.
- Freeze the active item's source-derived acceptance criteria before implementation. Verify the required behavior in Native against the original implementation. Checkboxes require evidence for the full criterion. Never weaken functional criteria to obtain completion.
- Before a final response, inspect every remaining criterion in scope. If any non-deferred work can proceed, keep working. Partial progress, a successful build, elapsed effort or a commit is not a stop condition.
- Stop only when the requested scope passes acceptance, the user pauses/redirects it, or all remaining work requires unavailable external input, permission or environment after reasonable alternatives are exhausted. Record the precise affected criteria, evidence, recovery action and next step; do not label implementation difficulty as an external blocker.
- A user-authorized deferral applies only to the named criteria. Keep them unchecked and finish independent work; never infer permission from silence or skip dependent work that requires missing approval.
- Keep one execution cursor in native-todo.md section 3 and criterion-linked evidence in native-parity.md. Resume from it after compaction without restarting completed checks; inspect evidence again when changes or regressions invalidate it. These instructions guide execution; they are not a mechanical guarantee of completion.

## Commands

| Task      | Command                |
| --------- | ---------------------- |
| Install   | `bun install`          |
| Develop   | `bun run desktop:dev`  |
| Test      | `bun run test`         |
| Typecheck | `bun run typecheck`    |
| Package   | `bun run desktop:make` |

## Structure

| Path                 | Purpose                                                        |
| -------------------- | -------------------------------------------------------------- |
| `apps/desktop`       | Electron Main, Preload, Renderer, Runtime entry, and packaging |
| `packages/contracts` | Transport-neutral messages, DTOs, and schemas                  |
| `packages/core`      | Pure domain rules                                              |
| `packages/runtime`   | Provider, persistence, Git, PTY, and workspace runtime         |
| `packages/ui`        | Shared shadcn components, theme tokens, and browser-only UI    |

## Architecture

- Keep Electron Main limited to lifecycle, native capabilities, security, and runtime supervision.
- Expose narrow typed APIs through Preload; never expose raw `ipcRenderer` or Node.js APIs.
- Keep Renderer web-only. Run Provider, Git, PTY, SQLite, and workspace operations in a supervised `utilityProcess` runtime.
- Keep contracts transport-neutral so a future HTTP/WebSocket gateway does not change core behavior.
- Keep `packages/ui` browser-only, use Hugeicons, and keep product features inside each app until they are genuinely shared.

## Lifecycle Invariants

- Keep read-only Pierre Diff views mounted and full-width across right Sidebar and Source Control tab switches, preserving file expansion, selection, and scroll state. Recover legacy Diff drafts in ordinary file tabs before removing their write ownership.
- Keep application shutdown Main-owned: complete Renderer dirty-draft confirmation before Runtime teardown, ignore Runtime `SIGINT`, and reserve Runtime `SIGTERM` for graceful Main-controlled shutdown.

## Testing

- Keep a test only when it proves a product or domain assumption: breaking that assumption must lose or corrupt user data, execute the wrong action, violate ownership or authorization, misrepresent completion, or break a required lifecycle boundary. State that assumption in the scenario; implementation correctness alone is not sufficient.
- Keep build, packaging, native dependency, signing, update, and release verification even when it checks a technical compatibility contract. Keep workspace typecheck as the compilation gate.
- Extend the existing domain suite before creating a new test file. Keep distinct runtime environments and independently useful scenarios separate.
- Delete tests of copied constants, static configuration, exact copy, Tailwind classes, source-code spelling, component structure, layout, animation, focus choreography, and helper implementation details. Do not preserve these by renaming them as behavior tests. A mock call count alone does not prove a product assumption.
- Prefer the smallest test layer that proves the behavior; avoid repeating the same scenario across layers unless the integration adds a distinct failure mode. Run relevant existing checks and disclose unverified behavior.
- Prefer deletion when a scenario has no clear product assumption or repeats an assumption already proved at a smaller layer. Do not add tests merely to restore coverage numbers.
- Routine changes use relevant retained non-window tests and typecheck. Native packaging and network-boundary checks remain opt-in; never include visible windows in the default test command. See `apps/desktop/test/README.md` and `docs/testing-audit.md`.
- Visible test entries must use `scripts/require-window-tests.cjs` before side effects. Keep manual demos separate from pass/fail suites.

## Visual Tokens

- Build surfaces, edges, state layers, elevation, and focus rings from the Tailwind tokens in `packages/ui/src/styles/globals.css`: `bg-canvas`/`panel`/`well`/`sunken`/`raised`, `border-edge`, `bg-state-hover`/`selected`/`active`, `shadow-whisper`/`raised`/`panel`/`overlay`, and the `focus-ring` utility (`focus-ring-inset` inside clipping rows; width from `--focus-ring-width`).
- Do not reintroduce theme surfaces with ad hoc opacity, Tailwind default shadows, arbitrary box-shadows, or thick focus rings.
- Mark selection with a raised fill rather than a border. Use `rounded-lg` for navigation and list-row state surfaces (hover, selection, expanded, context-active, and keyboard focus), including menu and picker items. Preserve the intrinsic shapes of standalone controls, and keep multi-line fields on `rounded-card`.
- Use three text tiers: `text-foreground`, `text-muted-foreground`, and `text-faint-foreground`. Add `tabular-nums` to counts, diff stats, token usage, durations, and times.
- Leave Hugeicons at their default 1.5 stroke, or use `strokeWidth={2}` for small or emphasized glyphs.
- Time motion with `duration-100`/`150`/`200` (`--motion-fast`/`base`/`slow`, plus `--motion-emphasis`) and `ease-standard`/`emphasized`/`exit`/`spring`; tappable controls use `transition-press`. Scripts that cannot read CSS variables use `EASE_STANDARD_CSS` and `MOTION_MS` from `@hearth/ui/lib/ease`.

## Typography

- Use `--ui-font-size` for product UI text and `--code-font-size` for source code, code content, Notebook code cells, and Terminal output.
- Keep the UI font-size preference between `11px` and `16px`, and the code font-size preference between `8px` and `24px`; both default to `14px`.
- Markdown body text uses `--ui-font-size`. Preserve the current `prose-sm` heading ratios: H1 `30/14`, H2 `20/14`, H3 `18/14`, and H4 `1` times the UI font size.
- Markdown lead text, tables, captions, keyboard labels, H4-H6, and the KaTeX root use exactly `--ui-font-size`; preserve KaTeX's internal mathematical scale.
- Markdown inline code uses `--ui-font-size` without generated backtick markers. Fenced code blocks use `--code-font-size`.
- CSV previews use `--ui-font-size`; CSV source editing uses Monaco and `--code-font-size`.
- Update mounted Monaco and Terminal instances without recreating editor models, undo history, view state, PTY sessions, or recovery state.
- Do not introduce fixed font sizes on UI or code surfaces when the semantic typography tokens apply.

## Entry Points

| Task                           | File                                       |
| ------------------------------ | ------------------------------------------ |
| Electron lifecycle and windows | `apps/desktop/src/main/index.ts`           |
| Privileged Renderer bridge     | `apps/desktop/src/preload/index.ts`        |
| Renderer bootstrap             | `apps/desktop/src/renderer/index.tsx`      |
| UtilityProcess bootstrap       | `apps/desktop/src/runtime.ts`              |
| Packaging and Electron Fuses   | `apps/desktop/electron-builder.config.cjs` |
