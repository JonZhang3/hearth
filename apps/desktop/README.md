# Hearth desktop

The main `hearth` executable is built from `cmd/workbench`. It starts
`hearth-runtime`, or finds the one that already runs, and talks to it through
`apps/runtime/runtimeclient`. The Runtime lives with its helper programs in
[`apps/runtime`](../runtime/README.md).

`hearth --background` is the same program without a window. It keeps the tray
icon while the Runtime works on after the user quit. Linux needs
`libayatana-appindicator3` for the icon; the packages depend on it.

Run UI acceptance through the production entry points in the main
`Hearth Dev.app`. Use the same bundle with an isolated data directory when
the scenario needs disposable data:

```sh
go run ./apps/desktop/scripts dev --data-root /absolute/path/to/native-test-data
```

On macOS the launcher builds `.build/desktop/Hearth Dev.app` and opens that
bundle through Launch Services. Its stable location is required for consistent
OS notification identity (`HEARTH_APP_ID` for Hearth, with `.dev` added for Hearth Dev); a temporary-directory bundle was rejected by usernoted
in actual validation. The launcher uses the sole valid local Apple Development
identity when available, or `HEARTH_SIGN_IDENTITY` when explicitly set.
Without either it falls back to ad-hoc signing and reports that limitation in the
terminal. Keychain approval, when requested, must be completed by the developer.
The development build uses Go and the checked-in generated assets. Building the embedded CEF browser requires CMake and the platform C++ toolchain on macOS (arm64/Intel), Windows x64/arm64 and Linux (x64/arm64). Linux also needs bzip2 and binutils.
For a host-only development build or local update rehearsal, set `HEARTH_HOST_ONLY_RELAY=1` to package only the SSH Relay for the current machine. Distribution builds always include every supported Relay.

Append `--build-only` to build and verify the bundle without opening any window.

For a standalone preview of Hearthling's idle animation on the light and dark
canvases, run `go run ./apps/desktop/cmd/hearthling-preview`. Resize the window
to check smaller sizes. The preview respects Reduce Motion and starts no Runtime.

The development bundle stores Hearth-owned data in `~/.hearth-dev`,
including `hearth.sqlite3` with Chat and historical Diff records, `agent-hooks/`,
`project-icons/`, `ssh/known_hosts`, preferences, window state, and Browser
profiles. These files are created when the corresponding feature uses them.
New managed checkouts live in `~/hearth-dev/work`. Release builds use
`~/.hearth` and `~/hearth/work`. Use `--data-root` and
`--work-root` to override these paths for isolated runs.

Each Terminal launch passes its Provider the status hooks in arguments and
environment, and leaves the Provider's own configuration unchanged. Codex and
Claude Code run `hearth-agent-session-codex.sh` and
`hearth-agent-session-claude.sh` from Hearth's `agent-hooks/`, or
`hearth-runtime.exe --agent-hook` on Windows. OpenCode and Pi load the Hearth
plugin and extension from there. The desktop Runtime and SSH Relay share the Desktop v1 database
schema. The Relay keeps its own `hearth.sqlite` and `operations.sqlite` under
`~/.hearth/remote` on the target host. For pre-release test data from an
earlier build, set the old data directory aside or use a fresh data root.
Managed Git worktrees use a separate root and keep
their checkout paths.

For production releases and the signed delta installation rehearsal, see the [Desktop release guide](../../docs/desktop-updates.md).

Prepare the opt-in macOS application-update UI scenario separately:

```sh
HEARTH_RUN_WINDOW_TESTS=1 go run ./apps/desktop/scripts validate-updates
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

On macOS, the CEF smoke tests set `HEARTH_CEF_TEST_PROFILE_ROOT` to their
temporary browser profile and use an in-memory Keychain for cookie encryption.
The test launcher sets this per process. A regular Hearth Dev launch uses the
login Keychain.

While editing, test only the packages you changed, without the race detector:

```sh
go test ./apps/runtime/internal/runtime -run TestChatQueue
go build ./...
```

Before pushing, verify all retained Go code with the race detector, without
opening windows:

```sh
go test -race ./...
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

# Review the branch against the target ref (origin/main in this example).
cd -P . && golangci-lint run --new-from-merge-base=origin/main ./...
```

`golangci-lint fmt` applies the configured Go formatting.
The Go toolchain and target platform determine which platform files are checked.

Desktop owns its release version in `VERSION` and the packaging icons in `assets/`.
Regenerate the typed ICU accessors and the UI icon catalog from their Desktop sources:

```sh
go generate ./apps/desktop/internal/i18n ./apps/desktop/internal/icons
```

The five ICU catalogs, local SVGs and resolved design tokens and palettes under
`internal/design` are source assets. Resource generation works offline with the
Go dependencies installed. The MyGo PDF reader renders authorized file bytes
with Cera; other web surfaces still use their platform browser engines.

Desktop Chat parses Markdown directly in Go using Goldmark. Local Runtime and SSH
Relay discover project commands with the same Go scanner.

Maintain the Desktop editor's language mappings and syntax palettes in
[`internal/editorappearance/catalog.json`](internal/editorappearance/catalog.json).
Go embeds this file directly during the build.

Maintain file type mappings and light and dark colors in
[`internal/fileicons/catalog.json`](internal/fileicons/catalog.json), with SVGs and
upstream licenses under [`internal/fileicons/svg/`](internal/fileicons/svg/).
Go embeds these resources directly.

Maintain bundled plugins in [`internal/plugins/`](../../internal/plugins/) of the repository root.
Go embeds the selected plugin manifests, icons and Skill files directly.

Run `go run ./apps/desktop/scripts relay --all` to build the six SSH Relay
targets separately from the app.
Each target comes with its terminal library, which the app uploads with the
Relay, so a host needs no internet access. Linux hosts need glibc.

`apps/desktop/scripts/ssh-lab/lab.sh up` starts disposable SSH hosts in Docker for checking
SSH by hand; `drop`, `freeze`, `slow` and `rekey` cause the usual failures.

Desktop uses Go Modules. The root `go.mod` pins Hearth's patched MyGo fork and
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
go run ./apps/desktop/scripts dev --build-only
```

Run `go test github.com/egoist/mygo/plugins/terminal -run TestTerminalLinks`
with `MYGO_GHOSTTY_VT` set to the Ghostty library bundled in the development package.

### iOS Simulator development

On macOS, the iOS Simulator tab discovers devices from the active Xcode installation.
Interactive previews require the native helper on macOS 15 or later. Hearth shows
that preview is unavailable when the helper cannot run. For video, HID and recording,
build and stage the native helper before building Hearth:

```sh
brew install xcodegen
node apps/desktop/native/simulator/build.cjs --from-source
go run ./apps/desktop/scripts dev --build-only
```

The source build uses the pinned idb revision and requires Xcode 26 or later
with the iOS and tvOS SDKs. Install an iOS Simulator runtime in Xcode to run
a device. macOS release builds require the helper and its companion files.
