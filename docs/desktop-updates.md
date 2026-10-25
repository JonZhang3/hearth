# Desktop updates and releases

Hearth builds with electron-vite and packages with electron-builder. Electron Main
owns electron-updater; Renderer receives a typed snapshot and can request only
check, download, or install. The update repository is `JonZhang3/hearth`.

## User behavior

- Packaged applications check after the first window is ready on every launch, then every 24 hours.
  Failed checks retry after 1, 2, 4, and at most 6 hours. Settings can check manually.
- An available version displays a circular button to the right of Settings in the
  Sidebar. Clicking it downloads immediately. The same slot shows circular progress;
  its tooltip shows the download status and percentage. Failed downloads can be retried.
- After verification and native preparation, the button offers restart. Restart
  follows the existing dirty-draft confirmation and detached-window preparation,
  then flushes and shuts down Runtime before invoking the installer. On Windows and
  Linux, Main waits for installer launch before exiting; asynchronous launch failures
  are reported, and an explicit update restart relaunches the current application. Cancelling
  confirmation preserves the downloaded update. An unresponsive Renderer blocks
  an update-triggered restart.
- A ready update can also install during an ordinary application quit. This does
  not request an automatic relaunch. A macOS window close alone is not application quit.
- Development builds disable update traffic. Linux AppImage supports in-app
  updates; deb/rpm installations direct the user to the version's release page.
- A native preparation failure requires restarting Hearth before retrying, because
  the native updater may still hold staging state.

## Artifacts

| Platform | Architecture | Artifacts                                                |
| -------- | ------------ | -------------------------------------------------------- |
| macOS    | arm64, x64   | DMG for manual install, ZIP and ZIP blockmap for updates |
| Windows  | x64          | NSIS installer and blockmap                              |
| Linux    | arm64, x64   | AppImage, deb, rpm                                       |

AppImage embeds its blockmap. macOS metadata is merged across architectures into
`latest-mac.yml`. Windows uses `latest.yml`; Linux uses `latest-linux.yml` and
`latest-linux-arm64.yml`. The publish script checks completeness, version, sizes,
and SHA-512 for every manifest entry before uploading. Published releases cannot
be overwritten by this script. Never modify installer bytes after publishing.

The application identity remains `ai.hearthwork`, and existing user-data paths are
preserved. The development bundle retains `ai.hearthwork.dev`. Runtime, workers,
and sandboxed Preload paths remain under `.vite/build`. Only electron-updater and
its transitive dependencies remain external to the application bundle; native
modules and CLI resources are copied separately. `.packaged-app` is generated.

## Local builds

Use Node 24 and Bun 1.3.14. From the repository root:

```sh
bun install --frozen-lockfile
bun run desktop:make --platform=darwin --arch=arm64
node apps/desktop/scripts/verify-package.cjs apps/desktop/out/make/mac-arm64/Hearth.app
```

Use `--platform=win32 --arch=x64` or `--platform=linux --arch=x64` on the appropriate
host. Cross-architecture native dependencies must be installed with
`bun install --frozen-lockfile --ignore-scripts --os=darwin --cpu='*'` before a macOS
x64 build. The build prepares the target architecture's native resources.

`desktop:make` never publishes. `package` builds an unpacked application only;
macOS/Windows update configuration is emitted by the distributable targets, so
run `make` before release verification. Unsigned local macOS builds use ad-hoc
signing and cannot establish that a production update will be accepted.

The electron-vite 5.0.0 patch preserves Vite 5 compatibility: it guards TTY-only
progress methods and uses Vite 5's equivalent build-options type. Recheck these
two fixes before upgrading the pinned build dependencies.

## Signing and CI

`.github/workflows/release.yml` is manually dispatched and builds all five
platform/architecture combinations. It defaults to a draft release. Configure:

- macOS secrets: `MAC_CERTIFICATE_BASE64`, `MAC_CERTIFICATE_PASSWORD`,
  `MAC_SIGN_IDENTITY`, `APPLE_ID`, `APPLE_APP_PASSWORD`, `APPLE_TEAM_ID`.
- Windows secrets: `WIN_CSC_LINK`, `WIN_CSC_KEY_PASSWORD`, `WIN_PUBLISHER_NAME`.
  The publisher name must match the signing certificate and remain stable.

Local signed macOS builds use `HEARTH_MAC_SIGN_IDENTITY` and
`HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE`, plus optional `HEARTH_MAC_KEYCHAIN`.
`HEARTH_RELEASE=1` requires production signing for macOS/Windows. Native helpers
are signed before the application; the application is notarized before ZIP
creation. DMGs are separately notarized and stapled. DMGs are excluded from update
metadata so stapling cannot invalidate an update hash.

## Release procedure

1. Choose a new stable version in `apps/desktop/package.json` and synchronize any
   other release-version declarations. Build from the exact committed revision.
2. Dispatch the workflow with `publish=false`; inspect all draft assets and CI
   results. For locally assembled CI artifacts, place architecture directories
   under `apps/desktop/out/release` and run
   `node apps/desktop/scripts/publish-release.cjs` to prepare the draft.
3. Verify production signatures, Gatekeeper/notarization, mounted DMG drag-install,
   and actual previous-version upgrades on macOS, Windows, and Linux AppImage.
   Exercise cancellation with dirty files, failed/retried downloads, normal quit,
   explicit restart, and preservation of projects, chats, settings, and terminals'
   persisted history. Test architecture selection and differential-download
   fallback. Unit tests and ad-hoc builds do not replace these checks.
4. Make the repository public before enabling public updates. With the verified
   artifacts retained locally, run
   `node apps/desktop/scripts/publish-release.cjs --publish` to upload/verify the
   draft and mark it public. CI's `publish=true` is only for an already validated
   release process. This flag does not perform the manual upgrade checks.

Do not embed a GitHub token in the application. Draft/private releases cannot be
consumed by public clients. The existing 0.2.0 installation has no update client;
users must manually install the first release containing this feature. Subsequent
releases can use in-app updates. Do not republish the existing 0.2.0 tag.

## Focused verification

```sh
bun run typecheck
bun run check:ui-tokens
bun test apps/desktop/test/app-update-service.test.ts apps/desktop/test/app-update-client.test.ts apps/desktop/test/release-artifacts.test.ts apps/desktop/test/window-close-decision.test.ts
```

The hidden `app-updates` DOM fixture verifies button hit targets, state transitions,
download progress, retry, keyboard focusability, and stable geometry. See
`apps/desktop/test/README.md` for its Vite setup and `bun run test:ui app-updates`.
