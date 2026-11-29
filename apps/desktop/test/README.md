# Retained product assumptions and release checks

Run commands from the repository root. A test must prove a product/domain assumption or a build/release compatibility requirement. See [the audit](../../../docs/testing-audit.md) for the retained assumptions by file and the deletion criteria.

## Default checks

- `bun run --cwd apps/desktop test`: retained Bun suites, Node integration suites, then bundled queue, branching, and Runtime startup suites. The command stops at the first failing stage.
- `bun run --filter '*' typecheck`: all six workspace TypeScript projects, using the compiler declared once at the root. This is the compilation gate, including test sources where the workspace configuration includes them.
- `bun run --cwd apps/desktop test:tabs`: detached-tab ownership, stale tickets, dirty-state recovery, and close/return failure handling without native windows.
- `bun run --cwd apps/desktop test:chat-queue`, `bun run --cwd apps/desktop test:chat-branching`, and `bun run --cwd apps/desktop test:runtime-startup`: individually run the Node bundles through `scripts/test-bundled-node.cjs`.

The former empty lint command, UI-token source scanner, formatting gate, general browser fixture runner, layout/focus/animation tests, and native tab stress suites have been removed. `bun run format` remains a manual formatting tool.

Some retained integration cases require POSIX commands, file-symlink permission, native dependencies, or installed provider CLIs. A failed or skipped prerequisite is not proof that the product assumption passed. Record the platform and failures when reporting results; do not delete valuable cases to make a local run green.

## Release and native compatibility

The Electron reference retains the typecheck, update, close-confirmation, release-artifact and desktop-build suites. The release workflow now packages Native. Keep `apps/desktop/scripts/verify-package.cjs`, package staging, signing, notarization, Electron fuse checks, and artifact validation.

Opt-in checks kept outside the default command:

| Check                          | Entry / prerequisite                                                                                                                               | Assumption                                                                                                              |
| ------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| Production cold start          | `cold-start.electron.cjs`; build first, POSIX shell, `HEARTH_RUN_WINDOW_TESTS=1`; see [startup instructions](../../../docs/startup-performance.md) | Main, Preload, Runtime, Renderer and lazy chunks can start from the built application with an isolated profile          |
| Bundled Skills CLI             | `skills-cli.electron.cjs`; built worker and staged CLI, POSIX tool environment                                                                     | Packaged CLI installs and updates owned skills without a system Node/npm; user data and original skill identity survive |
| SSH askpass with release fuses | `bun run --cwd apps/desktop test:ssh-askpass`; Electron and system SSH                                                                                                | Password bytes and host-key authorization survive a real utilityProcess with RunAsNode disabled                         |
| Chromium SSH network boundary  | `ssh-browser-network.electron.cjs`; bundle the proxy below                                                                                         | Remote localhost/DNS stay remote; disconnect never falls back to the local network                                      |
| Real remote workspace          | `bun run --cwd apps/desktop test:ssh`; configured SSH test target                                                                                                     | Deployment, reconnect and ownership work through real SSH                                                               |
| Provider compatibility         | `bun scripts/test-plugin-clis.ts` and opt-in native provider suites                                                                                | Installed CLI discovery, isolated configuration and managed MCP remain compatible                                       |

For the hidden Chromium network check:

```sh
bun build packages/runtime/src/ssh-browser-proxy.ts --target=node --format=cjs --outfile apps/desktop/.vite/ssh-test/proxy.cjs
apps/desktop/node_modules/.bin/electron apps/desktop/test/ssh-browser-network.electron.cjs
```

Visible checks must call `scripts/require-window-tests.cjs` before side effects. No visible/native window automation runs with the default tests. These checks do not replace testing a signed packaged release on each supported OS/architecture.

## Manual tools

The streaming demo is a manual tool with no automated pass/fail assertions. Its dedicated `chat-streaming.fixture.tsx` no longer imports a browser test. Start Vite in `apps/desktop` with `bunx vite --config vite.renderer.config.mts --host 127.0.0.1 --port 5174 --strictPort`, then run `bun run demo:chat-streaming` from the root.

`node scripts/run-terminal-diagnostics.cjs` remains an opt-in isolated development instance for investigating real Terminal behavior.
