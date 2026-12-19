# Hearth desktop releases

Releases are built, signed and notarized on a Mac and cover Apple silicon
(`arm64`) and Intel (`amd64`) Macs, each with its own installer and updates.
Release binaries discover published, stable GitHub Releases tagged
`v<version>`. Development bundles use a separate identity and data root.

## Release a version

1. Update `apps/desktop/VERSION`, commit, and push to `main`.
2. Run `go run ./apps/desktop/scripts publish`. It requires a clean, pushed
   commit and an unused version. For each architecture it builds the disk image,
   full archive and signed deltas and verifies the notarized app, then uploads
   one draft release.
3. Add the release notes to the draft, then publish it with the command that
   step 2 prints. GitHub creates the tag, and installed apps discover the
   update from this point.

Either kind of Mac builds both architectures. The
Simulator helper has one build per architecture: after changing
`apps/desktop/native/simulator`, rebuild it with
`HEARTH_SIMULATOR_ARCH=arm64` and `HEARTH_SIMULATOR_ARCH=x64` set for
`node apps/desktop/native/simulator/build.cjs --from-source`.

The command reads the update signing pair from
`~/.config/hearth-native/release/update-keys`, and uses the only valid
Developer ID Application identity and the notarytool profile `hearth-release`.
Override these with the variables listed for a local production build below.
Keep a backup of the private update key: installed apps accept only updates
signed with it.

## Release from GitHub Actions

The **Release Hearth desktop** workflow is disabled, and its signing values are
not configured. Use it when releases need platforms beyond macOS. Its
steps also cover Intel macOS, Windows and Linux; add a platform to the build
matrix once its signing secrets are configured. It uses the MyGo CLI pinned by
the root Go module.

### Configure signing

Generate the update signing pair once with `go tool mygo keygen`. Keep the
private key backed up outside the repository. Set the GitHub Actions variable
`HEARTH_UPDATE_PUBLIC_KEY` to the public key and the secret
`MYGO_UPDATER_PRIVATE_KEY` to the contents of the private key. Keep this pair
stable across releases. The public key is embedded in each installed app.

macOS uses the Developer ID Application certificate in `MAC_CERTIFICATE_BASE64`
(base64 PKCS#12), `MAC_CERTIFICATE_PASSWORD`, and `MAC_SIGN_IDENTITY`.
`APPLE_ID`, `APPLE_APP_PASSWORD`, and `APPLE_TEAM_ID` configure notarization.
Windows uses `WIN_CSC_LINK` (base64 PFX) and `WIN_CSC_KEY_PASSWORD`.
These platform certificates sign the distribution. MyGo signs downloaded
updates separately with Ed25519.

For a private source repository, set the Actions variable
`HEARTH_RELEASE_REPOSITORY` to the public distribution repository
(`owner/name`), and the secret `HEARTH_RELEASE_TOKEN` to a token with
Contents write access there. Local builds accept the same repository variable.
Otherwise the workflow uses the source repository and its Actions token.
The configured repository holds the installers, update feed and release notes.

### Release from a tag

1. Update and commit `apps/desktop/VERSION`.
2. Push that commit, then push the matching tag `v<VERSION>`. The workflow
   rejects a tag that differs from `VERSION`. It builds the installers, full
   archive and update manifest, then assembles a draft release. MyGo checks
   the published archives of up to three preceding versions and generates
   signed deltas when smaller. A first release starts the history with the
   full archive.
3. Review the draft installers, `SHA256SUMS`, and `update-<platform>.json`
   files, and add the release notes. Keep the `Source commit:` line: rerunning
   the workflow refreshes a draft only when that line names the same commit.
4. Publish the draft with
   `gh release edit v<VERSION> --draft=false --latest` in the public release
   repository. Installed apps discover the update from this point. The
   workflow never changes a published release.

To verify the build, signing and notarization without a release, dispatch
**Release Hearth desktop** manually. The files stay in the workflow run as
artifacts, and no tag or draft is created.

The macOS disk image contains the notarized app. The workflow reads the JIT entitlement from the signed CEF Renderer before exercising the browser. Windows ships an installer.
Linux ships the MyGo tar archive and native distribution packages. Installers
and archives carry the Runtime, SSH askpass, Relay assets, terminal library and
the platform-specific CEF browser. Each release runner opens a loopback page
in a MyGo window with the packaged browser and checks JavaScript, text search
and guest shutdown before uploading artifacts.

The Linux packages use Chromium's user-namespace sandbox. On Ubuntu systems
that restrict user namespaces with AppArmor, the Debian package activates
the bundled profile for the root-owned `/opt/hearth/cef/hearth-cef` binary.
For installations from an archive on a restricted system, use the Debian
package or have the system administrator configure a policy for the installation.
Linux release builds use `dpkg-deb` to add these Debian maintainer scripts.

For a local production build, set the same update signing pair, plus
`HEARTH_SIGN_IDENTITY` and `HEARTH_NOTARY_PROFILE` on macOS, or
`HEARTH_WINDOWS_CERTIFICATE` (PFX path) and `MYGO_WINDOWS_CERTIFICATE_PASSWORD`
on Windows. Run `go run ./apps/desktop/scripts release`; on macOS, add
`arm64` or `amd64` to choose the architecture. Outputs are under `.build/release`. This command builds without uploading.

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
