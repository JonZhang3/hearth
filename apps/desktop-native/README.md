# Native desktop migration

The simplified native desktop prototype was removed on 2026-11-07 at the user's
request. Full-fidelity migration is now active: shared semantic tokens and native
components are being implemented alongside the retained language and supervised
transport foundations. The production entry is `cmd/hearth`, with a supervised Go
Runtime. It remains incomplete; `docs/native-todo.md` is the progress checklist,
and `docs/native-parity.md` contains criterion-linked evidence.

Native executables live under `cmd`. The desktop supervises `hearth-runtime`,
which uses `hearth-ssh-askpass` locally and deploys `hearth-relay` to SSH hosts.
Runtime and Relay share their Go implementation under `internal/runtime`.

The earlier Electron application in `apps/desktop` and its components in
`packages/ui` serve as references for parity checks. See `docs/native-migration.md` for the cleanup
boundary and full-alignment requirements.

See `docs/native-parity.md` for the source-by-source inventory, current native
counterparts and unresolved verification. During implementation, repeatedly run
the original Electron scene to check behavior and appearance, then compare the
native scene with equivalent data and display settings.

Run UI acceptance through the production entry points in the main
`Hearth Native.app`. Use the same bundle with an isolated data directory when
the scenario needs disposable data:

```sh
go run ./apps/desktop-native/scripts dev --data-root /absolute/path/to/native-test-data
```

On macOS the launcher builds `.native/desktop/Hearth Native.app` and opens that
bundle through Launch Services. Its stable location is required for consistent
OS notification identity; a temporary-directory bundle was rejected by usernoted
in actual validation. The launcher uses the sole valid local Apple Development
identity when available, or `HEARTH_NATIVE_SIGN_IDENTITY` when explicitly set.
Without either it falls back to ad-hoc signing and reports that limitation in the
terminal. Keychain approval, when requested, must be completed by the developer.
The development build uses Go and the checked-in generated assets. Building the embedded CEF browser requires CMake and the platform C++ toolchain on macOS (arm64/Intel), Windows x64/arm64 and Linux (x64/arm64). Linux also needs bzip2 and binutils.
Append `--build-only` to build and verify the bundle without opening any window.

The development bundle stores Hearth-owned data in `~/.hearth-native-dev`,
including `hearth.sqlite3` with Chat and historical Diff records, `agent-hooks/`,
`project-icons/`, `ssh/known_hosts`, preferences, window state, and Browser
profiles. These files are created when the corresponding feature uses them.
New managed checkouts live in `~/hearth-native-dev/work`. Release builds use
`~/.hearth-native` and `~/hearth-native/work`. Use `--data-root` and
`--work-root` to override these paths for isolated runs.

Codex and Claude Code keep the hook registration in their own settings and
run `hearth-agent-session-codex.sh` and `hearth-agent-session-claude.sh` from
Hearth's `agent-hooks/`, matching the Electron filenames. OpenCode and Pi load the Hearth
plugin and extension through their respective Provider directories, as in
Electron. The desktop Runtime and SSH Relay share the Native v1 database
schema. The Relay keeps its own `hearth.sqlite` and `operations.sqlite` under
`~/.hearth/remote/native` on the target host. For pre-release test data from an
earlier build, set the old data directory aside or use a fresh data root.
Managed Git worktrees use a separate root and keep
their checkout paths.

For production releases and the signed delta installation rehearsal, see the [Native release guide](../../docs/desktop-updates.md).

Prepare the opt-in macOS application-update UI scenario separately:

```sh
HEARTH_RUN_WINDOW_TESTS=1 go run ./apps/desktop-native/scripts validate-updates
```

It builds two complete bundles with a separate validation identifier and prints
the current bundle and isolated data directory. Open that printed bundle to
exercise General's real check, download, retry, preparation, restart and recovery
actions. Its loopback feed deliberately fails the first check and first transfer;
the archive is signed with an ephemeral key retained only by this server process.
The scenario suppresses notification permission requests for its separate
identity. Quit its app before stopping the server. This is a manual production-host
scenario, not a default test or a published release channel. The server runs only during this manual scenario. Existing notification-validation instances
are not rebuilt or restarted by this scenario.

From the repository root, verify retained Go code without opening windows:

```sh
go test -race ./...
go build ./...
```

Install the [golangci-lint v2.15.0 release](https://github.com/golangci/golangci-lint/releases/tag/v2.15.0)
for your platform and run lint from the repository root:

```sh
golangci-lint config verify
golangci-lint run ./...
```

Enable the pre-commit hook from the repository root for the current worktree:

```sh
git config --worktree core.hooksPath .githooks
```

The hook runs `golangci-lint run ./...` against the staged snapshot and blocks
the commit if lint fails or the executable is missing from `PATH`.

Run incremental lint from the physical repository root. If you entered the
repository through a symlink, golangci-lint can miss diagnostics when matching
file paths against the Git diff. Use one of these commands:

```sh
# Review working-tree changes.
cd -P . && golangci-lint run --new-from-rev=HEAD ./...

# Review the branch against the target ref (origin/master in this example).
cd -P . && golangci-lint run --new-from-merge-base=origin/master ./...
```

`golangci-lint fmt` applies the configured Go formatting.
The Go toolchain and target platform determine which platform files are checked.

Native owns its release version in `VERSION` and the packaging icons in `assets/`.
Regenerate the typed ICU accessors and the UI icon catalog from their Native sources:

```sh
go generate ./apps/desktop-native/internal/i18n ./apps/desktop-native/internal/icons
```

The five ICU catalogs, local SVGs and resolved design tokens and palettes under
`internal/design` are source assets. Resource generation works offline with the
Go dependencies installed. The MyGo PDF reader renders authorized file bytes
with Cera; other web surfaces still use their platform browser engines.

Native Chat parses Markdown directly in Go using Goldmark. Local Runtime and SSH
Relay discover project commands with the same Go scanner.

Maintain the Native editor's language mappings and syntax palettes in
[`internal/editorappearance/catalog.json`](internal/editorappearance/catalog.json).
Go embeds this file directly during the build.

Maintain file type mappings and light and dark colors in
[`internal/fileicons/catalog.json`](internal/fileicons/catalog.json), with SVGs and
upstream licenses under [`internal/fileicons/svg/`](internal/fileicons/svg/).
Go embeds these resources directly.

Maintain bundled plugins in [`internal/plugins/`](internal/plugins/).
Go embeds the selected plugin manifests, icons and Skill files directly.

Run `go run ./apps/desktop-native/scripts relay --all` to build the six SSH Relay
targets separately from the app.

Run the existing Electron application for the product reference:

```sh
bun run --cwd apps/desktop dev
```

Native uses Go Modules. The root `go.mod` pins Hearth's patched MyGo fork and
`go.sum` records module checksums. Go downloads missing dependencies as needed.
Maintain MyGo changes on the [Hearth fork branch](https://github.com/JonZhang3/mygo/tree/patches/hearth).

To update the pin, publish the fork commit and resolve it with
`go mod download -json github.com/JonZhang3/mygo@<commit>`. Use the reported version
in the root `go.mod` replacement, then run the checks from the repository root.

```sh
go mod tidy
go mod verify
go test github.com/egoist/mygo/internal/text -run TestHearthLiteralFontSelection
go test github.com/egoist/mygo
go test ./...
go build ./...
go run ./apps/desktop-native/scripts dev --build-only
```

Run `go test github.com/egoist/mygo/plugins/terminal -run TestTerminalLinks`
with `MYGO_GHOSTTY_VT` set to the Ghostty library bundled in the development package.
