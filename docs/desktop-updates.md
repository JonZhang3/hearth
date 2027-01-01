# Hearth desktop releases

GitHub Actions builds, signs and verifies releases for macOS, Windows and Linux,
each for `amd64` and `arm64`. Release binaries discover published, stable GitHub
Releases tagged `v<version>`. Development bundles use a separate identity and
data root.

## Release a version

1. Update `apps/desktop/VERSION`, commit, and push to `main`.
2. Push the matching tag `v<VERSION>`. The **Release Hearth desktop** workflow
   rejects a tag that differs from `VERSION`. It builds the installers, full
   archives and update manifests, then assembles one draft release. MyGo checks
   the published archives of up to three preceding versions and generates
   signed deltas when smaller. A platform's first release starts its history
   with the full archive.
3. Review the draft installers, `SHA256SUMS`, and `update-<platform>.json`
   files, and add the release notes. Keep the `Source commit:` line: rerunning
   the workflow refreshes a draft only when that line names the same commit.
4. Publish the draft with
   `gh release edit v<VERSION> --draft=false --latest`. Installed apps discover
   the update from this point. The workflow never changes a published release.

To verify the build, signing and notarization without a release, dispatch the
workflow manually on `main`. The files stay in the workflow run as artifacts for
seven days, and no tag or draft is created.

A pull request that touches packaging runs the same build with a throwaway
update key, an ad-hoc macOS signature and an unsigned Windows installer. It
cannot read a signing secret.

### Configure signing

The signing values live in the GitHub environment `release`, limited to the
branch `main` and tags `v*`, so a workflow on another branch cannot read them.
An administrator sets them once in the repository settings, or with
`gh secret set <name> --env release` and `gh variable set <name> --env release`.

| Name | Kind | Value |
| ---- | ---- | ----- |
| `HEARTH_UPDATE_PUBLIC_KEY` | Variable | Public half of the update signing pair |
| `HEARTH_RELAY_URL` | Variable | The [relay](../apps/relay/README.md) for remote control. Without it, computers only connect in the same network. |
| `HEARTH_SITE_URL`, `HEARTH_API_URL`, `HEARTH_PLUGIN_KEY`, `HEARTH_APP_ID` | Variable | What the build belongs to, see [.env.example](../.env.example) |
| `MYGO_UPDATER_PRIVATE_KEY` | Secret | Private half of the update signing pair |
| `MAC_CERTIFICATE_BASE64` | Secret | Developer ID Application certificate with its key, as base64 PKCS#12 |
| `MAC_CERTIFICATE_PASSWORD` | Secret | Password of that PKCS#12 file |
| `MAC_SIGN_IDENTITY` | Secret | `Developer ID Application: <name> (<team>)` |
| `APPLE_ID`, `APPLE_APP_PASSWORD`, `APPLE_TEAM_ID` | Secret | Notarization account |
| `WIN_CSC_LINK`, `WIN_CSC_KEY_PASSWORD` | Secret | Optional Windows certificate, as base64 PFX, and its password |

Every platform embeds the same update public key, and installed apps accept only
updates signed with its private half. Keep that pair stable across releases and
backed up outside the repository. It is the pair in
`~/.config/hearth-native/release/update-keys` on the release Mac. The platform
certificates sign the distribution; MyGo signs downloaded updates separately
with Ed25519.

Without `WIN_CSC_LINK` the Windows installer is unsigned: it installs, but
SmartScreen warns about it. The workflow run shows a warning.

Released apps keep the addresses, the plugin key and the app ID that they were
built with, and sign-ins belong to them, so do not change these either. A pull
request build makes up its own.

For a private source repository, set the repository variable
`HEARTH_RELEASE_REPOSITORY` to the public distribution repository
(`owner/name`), and the repository secret `HEARTH_RELEASE_TOKEN` to a token with
Contents write access there. Local builds accept the same variable. Otherwise
the workflow uses the source repository and its Actions token. The configured
repository holds the installers, update feed and release notes.

### What the workflow checks

The macOS disk image contains the notarized app. The workflow reads the JIT entitlement from the signed CEF Renderer before exercising the browser. Windows ships an installer,
which the workflow installs before testing the browser it leaves behind. Linux ships the MyGo tar archive and native distribution packages. Installers
and archives carry the Runtime, SSH askpass, Relay assets, terminal library and
the platform-specific CEF browser. Each release runner opens a loopback page
in a MyGo window with the packaged browser and checks JavaScript, text search
and guest shutdown before uploading artifacts. Apple silicon runners build both
macOS architectures; a separate job then checks the browser of the Intel build
on an Intel Mac.

The Linux packages use Chromium's user-namespace sandbox. On Ubuntu systems
that restrict user namespaces with AppArmor, the Debian package activates
the bundled profile for the root-owned `/opt/hearth/cef/hearth-cef` binary.
For installations from an archive on a restricted system, use the Debian
package or have the system administrator configure a policy for the installation.
Linux release builds use `dpkg-deb` to add these Debian maintainer scripts.

## Build a release locally

`go run ./apps/desktop/scripts release` builds for the current machine without
uploading; on macOS, add `arm64` or `amd64` to choose the architecture. Outputs
are under `.build/release`. It needs `.env`, a copy of
[.env.example](../.env.example) with every value filled in.
Set the update signing pair in
`HEARTH_UPDATE_PUBLIC_KEY` and `MYGO_UPDATER_PRIVATE_KEY`, plus
`HEARTH_SIGN_IDENTITY` and `HEARTH_NOTARY_PROFILE` on macOS, or
`HEARTH_WINDOWS_CERTIFICATE` (PFX path) and `MYGO_WINDOWS_CERTIFICATE_PASSWORD`
on Windows. `HEARTH_SIGN_IDENTITY=-` checks macOS packaging with an ad-hoc
signature and no notarization; other Macs refuse to open that app.

macOS builds need the Simulator helper, one build per architecture. After
changing `apps/desktop/native/simulator`, rebuild it with
`HEARTH_SIMULATOR_ARCH=arm64` and `HEARTH_SIMULATOR_ARCH=x64` set for
`node apps/desktop/native/simulator/build.cjs --from-source`.

If GitHub Actions is unavailable, `go run ./apps/desktop/scripts publish` on a
Mac uploads a draft with the two macOS builds only. It requires a clean, pushed
commit and an unused version, and reads the update pair, the only valid
Developer ID Application identity and the notarytool profile `hearth-release`
from that Mac.

## Rehearse both installation paths on macOS

```sh
HEARTH_RUN_WINDOW_TESTS=1 python3 apps/desktop/scripts/verify-update-deltas.py
```

The rehearsal builds the current patch and its successor with a disposable
identity and signing pair. A loopback server serves the older signed archive
to MyGo during the build. Two copies of the installed old app invoke Hearth's
update client. The first must install using only the signed delta; the second
receives a byte-altered delta and must download the signed full archive. Each
case executes the replaced binary to read its version, verifies the bundle
signature, and checks the server's download log. Production builds exclude the
headless installation entry point.
