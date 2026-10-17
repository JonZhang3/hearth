# Bundled plugins

Hearth owns plugin enablement independently of Provider Skill preferences. The first bundled plugin is `hearth.code-simplifier`, a Hearth-authored workflow for simplifying changed code while preserving behavior. Invocation policy lives in Provider configuration; the Skill instructions describe the work to perform.

## Code Simplifier workflow

The Skill covers the user's specified target or, by default, all staged, unstaged, untracked, and newly added code in the current workspace. It checks reuse, simplicity and readability, efficiency, and abstractions and responsibilities. Local, straightforward changes are reviewed by the coordinating agent; broader or more complex changes use four independent reviewers when subagent tools are available. The choice depends on scope and complexity, without file-count or line thresholds.

Each reviewer receives the common scope and project constraints, inspects one angle without editing or further delegation, and reports concrete findings. The coordinating agent waits for the reviews, verifies and deduplicates suggestions, resolves conflicts, and applies useful behavior-preserving changes after rechecking the files. If tools or capacity are unavailable, or a reviewer fails, it completes the remaining angles itself and reports the actual approach and any coverage gaps. No applicable changes or no useful findings means no edits.

These are model-facing workflow instructions, not Runtime-enforced scheduling or read-only permissions. The final report identifies the review approach, improvements, important skipped suggestions, and verification actually completed. Resource and transport tests verify packaging and dispatch; real model runs are needed to assess adherence to the review workflow.

## Resources and builds

Each plugin is an independent workspace package under `packages/plugins/<name>/`, with its own `package.json`, version, generated resource archive exported directly as its entrypoint. The first is `@hearth/plugin-code-simplifier`. The parent directory is only a grouping directory, not a package.

Canonical resources live in `packages/plugins/<name>/`: `plugin.json` and `skills/<invocation>/SKILL.md`. A plugin may also supply a manifest `license`, `LICENSE`, or `UPSTREAM.md` when applicable; these fields and files are optional, and supplied notices are bundled and shown in plugin details. Keep the plugin manifest version equal to its package version; generation rejects mismatches. Versions are independent across plugins. Run `bun scripts/bundle-plugins.ts` after editing resources and commit each generated archive alongside its sources. Tests verify byte-for-byte agreement. Desktop development and relay builds regenerate the archives; packaging builds the relay first. Both runtime bundles embed the same content, which also contributes to the relay build ID.

Plugin registration, enablement, and execution remain in `@hearth/runtime`. To ship another plugin, add its package as an explicit Runtime dependency and include its archive in `packages/runtime/src/bundled-plugins.ts`. Adding a directory alone does not enable execution.

The plugin catalog groups entries by the optional manifest `category`: `development`, `productivity`, `design`, or `other` (the default). Empty groups are hidden. Search matches display names, identifiers, descriptions, and localized categories; the enabled filter follows the plugin switch.

An optional `icon: "./icon.png"` supplies a plugin-owned illustration. The generator stores PNG bytes as base64 while keeping text resources as UTF-8. Runtime exposes a PNG data URL to the Renderer and decodes the original bytes when materializing native resources, including on SSH hosts. Code Simplifier's 256px icon was generated with the built-in image tool using the concept of ceramic code brackets, neatly aligned mint code bars, and an amber offcut on a forest-green tile.

Only bundled Skill components are executable in v1. External installation, marketplaces, plugin MCP, hooks, and executable UI components are not supported. Add component kinds explicitly to the contracts and Runtime before introducing those features; do not run arbitrary manifest fields.

Plugin and component IDs remain stable across upgrades. The manifest's optional `displayName` supplies a human-readable label for plugin settings and Skill source attribution; it falls back to `name`. The `name` remains the directory and native plugin identifier. Skill names are application-independent. Runtime recognizes only registered plugin invocations; Provider adapters own any required namespace (for example, Claude Code uses `hearth-code-simplifier`). Preferences use `disabledPluginIds` in the application settings document, separately from `disabledSkillIds`.

## Chat

The composer exposes `/code-simplifier` and a Simplify code quick action in a dedicated Plugins group, between Provider commands and ordinary Skills. Plugin entries use their bundled artwork, with a puzzle icon fallback, and keyboard traversal follows the rendered group order. Selection inserts a chip; it does not send a message. Runtime resolves the selection to stable plugin/component IDs and prefers the Provider's native invocation. The stored user message remains unchanged. Native `/simplify` remains separate. Builtin components appear in Skills, with their switch owned by Plugins.

New chat sessions register explicit-only resources on the execution host. Codex receives a structured `skill` input referencing the discovered plugin cache file; Claude receives its namespaced command; OpenCode receives `session.command`; Pi receives `/skill:code-simplifier` through its local CLI RPC. Native requests do not also include Hearth-expanded Skill instructions. Provider-native expansion can still add the full instructions to model context; no token reduction or universal deduplication is guaranteed.

Unsupported registration/discovery, missing resources in an existing session, external OpenCode servers, and message combinations that cannot be represented as one native invocation fall back to the existing full-text expansion before dispatch. OpenCode also falls back when its shared Agent MCP server requires a per-turn tool mask that `session.command` cannot carry. Transport errors, permission failures, modified resources, and disabled plugins are not compatibility signals. A submitted request is never retried automatically through the fallback path. Diagnostics record only Provider, selected mode, and reason, without prompt content or native paths.

Existing sessions are not restarted just to acquire plugins. Registrations are scoped to the native session; OpenCode service reuse includes the plugin configuration snapshot. Enabled state is rechecked after asynchronous discovery and before dispatch. Interrupting a turn invalidates pending sends, so a discovery response cannot start a model request after cancellation. Hearth does not maintain an "already loaded" flag across compaction, recovery, or forks.

Admission and actual dispatch check current enablement, including recognized native spellings such as `/skill:code-simplifier`, `/hearth-code-simplifier:code-simplifier`, and `$code-simplifier:code-simplifier`. Disabling does not interrupt an active turn or remove instructions from conversation history. Queued and retried invocations cannot bypass the dispatch check. A native spelling of the same plugin is normalized to its managed invocation; a separate native command cannot be combined with a Hearth Skill in the same message.

## Managed Agent terminals

Hearth materializes content-addressed snapshots under the execution host's `~/.hearth/plugin-snapshots`. Existing processes retain their files; changing a plugin requires restarting existing Agent terminals. Resources are never passed as local desktop paths to SSH hosts.

| Provider    | Integration                                                | Native invocation                                        |
| ----------- | ---------------------------------------------------------- | -------------------------------------------------------- |
| Claude Code | `--plugin-dir` and generated compatibility manifest        | `/hearth-code-simplifier:code-simplifier`                |
| Codex       | Local marketplace and process-scoped `--config` enablement | `$code-simplifier:code-simplifier` (native Skill picker) |
| Pi          | Repeated `--skill` paths                                   | `/skill:code-simplifier`                                 |
| OpenCode    | Process-scoped explicit command only                       | `/code-simplifier`                                       |

CLI startup discovers local commands; it does not mean their full instructions are sent to the model. Claude Code and Pi use `disable-model-invocation: true`. Codex uses `skills/code-simplifier/agents/openai.yaml` with `policy.allow_implicit_invocation: false`. These policies keep the Skill available for explicit invocation without advertising it for automatic selection. OpenCode receives only a custom command template, expanded when invoked; Hearth does not add a bundled Skill discovery path or inspect and rewrite native Skill paths. Existing user Skill configuration remains untouched.

Codex requires installed resources in its native plugin cache as well as the config override. Hearth populates only `plugins/cache/hearth-bundled-<content hash>/` inside the selected account's Codex home, using atomic directory publication. It does not write `config.toml`, change credentials, or install a global enablement preference. Other native Skills, commands, MCP settings, and recovery arguments remain intact. An unsupported CLI reports an actionable launch error. Attaching to an independently running OpenCode server cannot inject plugins.

This integration applies to the existing Hearth-managed Agent launcher on local and SSH execution hosts. Manually typed CLI commands, external terminals, and raw WSL shell panes do not receive plugin injection. A WSL-managed Agent launcher would need a host-side Runtime bridge before it can share this contract.

## Remote policy

Routed requests carry a desktop-owned policy snapshot with an owner ID and monotonic revision. A relay retains independent policy per owner in memory; it never persists a client's preferences to the remote user's global settings. Async request context and accepted invocation ownership preserve policy during queued dispatch. When draining a queued message assigns a new command ID, the original submitting desktop owns the new invocation as well. Unknown or restored invocations never inherit the desktop that happens to trigger the drain. Toggle operations synchronize connected compatible relays. Each later routed request supplies the current policy again, including reconnect and recovery requests. Old revisions cannot overwrite newer policy. After a relay restart, invocations without a desktop policy fail closed.

## Verification

`bun test packages/runtime/src/plugin-registry.test.ts packages/runtime/src/chat-plugins.test.ts` covers resources, IDs, enablement, expansion, relay isolation, and launch configuration preservation. `bun scripts/test-plugin-clis.ts` runs native discovery checks with installed CLIs. The CLI checks exercise chat resource preparation and initialize each CLI in a temporary home without sending a model prompt. Validate Codex `skills/list`, Claude `supportedCommands`, Pi `get_commands`, and OpenCode `debug config` plus `debug skill`. For OpenCode, require the custom command to exist, the bundled Skill to be absent, and native Skills to remain discoverable. Codex discovery must find the enabled Skill and its cached policy file; `skills/list` does not expose the invocation policy, so this is not proof of model-context omission. No paid model requests or token measurements are performed by these checks. Real SSH/WSL and interactive Electron behavior require their respective environments.

The catalog browser fixture is `apps/desktop/test/settings-plugins.html`. With the desktop Vite server running, open `/test/settings-plugins.html` using `playwright-cli`, then run `run-code --filename apps/desktop/test/settings-plugins.playwright.js`. It checks grouping, filtering, toggle persistence, keyboard details, PNG decoding, responsive columns, font sizing, empty/error states, and captures light/dark screenshots under `output/playwright/`. Extra catalog entries exist only in this fixture.

## Icon artwork

The generated icon is stored at `packages/plugins/code-simplifier/icon.png`, optimized to 256 × 256 pixels for catalog and detail views. It was created using the built-in `imagegen` tool with this prompt:

> Use case: stylized-concept. Asset type: square illustrated plugin icon for Code Simplifier, a coding utility in a desktop developer app. Create a polished miniature sculptural illustration: two rounded ivory code brackets enclosing three short neatly aligned mint-green code bars, with a small warm amber offcut slipping away to suggest removing complexity. Tactile matte ceramic, softly beveled edges, restrained dimensional depth, crisp silhouette readable at 40px. Centered single compact composition filling 75% of square, dark desaturated forest-green rounded-square tile background, generous clear margins. Gentle studio lighting, subtle material texture, elegant professional software utility identity. No letters, words, typography, watermark, sparkles, mascot, photographic scenery, or extra panels. Single icon, square format.
