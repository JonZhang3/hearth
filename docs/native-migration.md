# Native migration

> Current migration checklist: [native-todo.md](native-todo.md). Update its checkboxes only after end-to-end parity acceptance. This document retains design/history or verification evidence; historical progress is not completion.

## Delivery contract

Baseline: `f1dc12d`. Implement the native application in `apps/desktop-native`
while retaining the runnable Electron application for behavior and visual comparison.
The final delivery includes the entire application, Go Runtime and Relay, all five
release targets, old-data migration, and upgrade validation.

Use MyGo native UI for application surfaces and a sandboxed CEF helper for web
content. Preserve the existing Composer, Browser annotations, SVG animations,
themes, five languages, explicit language preferences, and shared multi-window
state. Hearth does not bundle Node.js. The Pi extension runs in the user's Pi CLI.

## Active implementation, 2026-11-07

### Workbench-first correction and live reference

- Resumed implementation with the user's priority: complete workbench/UI flows before further independent Provider infrastructure. Launched the original Electron app using `HEARTH_TERMINAL_TEST_ROOT=/tmp/hearth-native-reference-20261107`; default window is 1100×780 DIPs. Screen capture recovered after the user confirmed the desktop was unlocked and the CUA connection was reset.
- Observed the original empty workbench, collapsed navigation, Add Project command palette, native directory picker, non-Git decision dialog, and activation of `/tmp/hearth-native-ui-fixtures/plain-project` as a folder project. The original then shows project/workspace rows, resource creation, commands, simulator/files/source-control controls, and four workspace empty-state actions. These are required behaviors, not optional enhancements.
- Added reusable native `ui/workbench.go`, `ui/workspace_sidebar.go`, `ui/sidebar.go`, and `ui/workspace_empty.go`: original canvas/inset/status layout, shared sidebar rows, empty actions, semantic colors, icons, typography and controlled feature slots. Added renderer-owned `app/shell_layout.go`/`shell_preferences.go` for explicit visibility/width persistence and independent temporary window constraints. These are **in progress**, not a completed application entry.
- Added original SVG artwork and native sampled path/gradient/additive-transform rendering in `assets/logo.go`, retaining the two independent periods, spline keyframes and reduced-motion static branch. Live inspection found and fixed accidental monochrome Icon rendering by switching the artwork to native Image. Continuous animation timing, interruption, CPU cost and reduced-motion live comparison remain unaccepted.
- Extended the existing opt-in component inspector with `HEARTH_INSPECT_WORKBENCH=1` and required isolated `HEARTH_INSPECTION_DATA_ROOT`. It uses production shell components, but its Search/Add Project/Settings callbacks are explicitly inspection callbacks and its status area is empty. It is **not** a migrated app, does not simulate successful business actions, and must not be used as evidence of project/Chat/Settings completion.
- Native live checks observed collapsed state restored after process restart, expansion, and keyboard resize persisted from 256 to 264 DIPs. Pointer dragging, animation interruption, responsive/fullscreen behavior, retained complete business surfaces, status widgets, project activation and application lifecycle still need native live verification. Occluded window captures can show the initial animation frame; they do not prove animation completion.
- Added retained tests only for user-owned persistence and editor draft/undo survival across shell navigation/window changes. `go test -race ./...`, `go build ./...`, and `bun run typecheck` passed after this batch. The full suite also confirmed the previously unconfirmed native Codex probe batch; that does not imply real Provider acceptance.
- Next vertical unit: original Add Project UI → project-add contract/service → persisted Project/Workspace → original Store activation → actual workspace rows/tab layout. Do not expand unrelated provider machinery while this unit is pending.

### Adapter short-command probe boundary

- Added POSIX `RunProbeCommandResult`/`RunProbeCommand` corresponding to provider shared.ts: complete environment and spawn lookup, separate stdout/stderr, structured nonzero exits for authentication fallback, unsuccessful-exit rejection for version probes, caller-owned cancellation, and original error code/provider/recoverability classification.
- These commands intentionally do not reuse maintenance output caps or interactive login's detached process group. Nonzero results remain available to distinguish required login from startup incompatibility. Windows cross-spawn/shim support is explicitly pending.
- Real isolated subprocess scenario covers structured nonzero output, version failure classification, incomplete UTF-8 diagnostics, cancellation and missing executable. No actual Provider binary/account invoked. Go currently waits for output-copy EOF on ordinary exit, whereas original resolves on the process exit event; descendant-held pipe/exit-order equivalence is not yet verified and remains an integration edge.
- Full Codex version/startup/auth fallback/snapshot composition and UI remain incomplete; this is the command boundary required for that implementation, not full adapter acceptance.
- Targeted subprocess race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### Codex concurrent probe metadata budgets

- Added native `Client.ProbeMetadata` using the original concurrent model/account reads and six/four-second budgets. A model-budget expiry yields an empty discovery result for Registry's existing cache fallback; account read failure/expiry yields nil auth for the subsequent login-status fallback. Actual model RPC failure and caller cancellation remain errors.
- The implementation cancels only local pending waits when their budget ends; it does not send new protocol cancellation commands or mutate Provider credentials. Existing client close/lifecycle still owns the app-server process.
- Real JSONL fixture-process coverage requires both requests before answering either, proving concurrent admission; separate stalled-model/stalled-account cases retain the other result. Model failure and caller cancellation cannot become successful empty catalogs. Tests use short injected budgets for expiry and production defaults for the successful paired case.
- Complete Codex probe version/client startup, login-status fallback, final snapshot/capability mapping and Host binding remain pending. This is metadata transport composition, not completed adapter or UI acceptance.
- Targeted JSONL subprocess race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### Codex account protocol correction before Registry binding

- Inspection of the real native Codex client found account/read accepted null optional string/boolean fields that the original Zod protocol rejects; account objects could therefore be reported authenticated despite malformed protocol data. Added schema-equivalent decoding at the actual RPC response boundary, retaining loose unknown-field compatibility and nullable/absent account semantics.
- ChatGPT email trimming now follows original ECMAScript whitespace rather than Go's different Unicode whitespace set. Unknown credential-bearing fields remain outside the safe ProviderAuth DTO.
- Real JSONL fixture-process scenario verifies nine malformed shapes fail without poisoning subsequent valid reads, required-login status is preserved, valid identity recovers and unknown credential data is not exposed. Executed the original TypeScript Zod schema under Bun for the same response-shape classes: nine rejected, three accepted, matching native cases.
- Targeted subprocess race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed. This corrects an existing native client used by future probe composition; full Codex adapter factory/Registry/Host integration, actual Provider execution and UI remain incomplete.


### Prepared installation, cache hydration and live probe sequence

- Added `ProviderRegistryInstaller` composing mandatory factory ownership, prepared-generation admission, cache hydration, real event subscription and live probe in source order. It is usable as the configuration lifecycle's Install effect; actual Provider factories/event sources are still required dependencies.
- Cache hydration runs under probe admission locking after installing authority. A cache failure retains installed ownership for later teardown/recovery, matching source partial failure; background probe completion cannot be overwritten by stale hydration. Cached snapshots remain checking and never restore generation verification.
- Retained SQLite/Registry scenario proves cached models/current display name are available before subscription, are not executable, and become selectable only after the subscribed adapter's fresh probe. Injected cache-read failure skips subscription/probe, preserves installed ownership and allows later live-probe recovery. Probe/factory/event callbacks are controlled; no real Provider session or UI acceptance claimed.
- Targeted installer race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed. Fresh CUA inventory still reports locked Mac and failed automatic unlock, so visible reference comparison remains unavailable.


### Prepared adapter installation authority

- Added `PreparedAdapterGeneration` and `InstallPreparedAdapter` for configuration changes whose disposal lifecycle already advanced generation. Installation validates the captured generation and inactive authority, hydrates presentation-only state, and does not advance generation a second time. A stale/zero/reused token cannot replace current authority.
- Configuration lifecycle now passes that captured generation to the mandatory installer, which must use the prepared installation API before subscribing/probing. Ordinary startup/replacement retains `ReplaceAdapter` behavior.
- Extended the real Registry/SQLite delete-recreate race scenario to reject obsolete factory completion and reused install tokens, then admit the fresh adapter only after its probe; the late old probe still cannot replace its durable catalog. This validates installation admission, not a complete production adapter factory or UI.
- Targeted Registry/configuration race scenarios, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### Configuration lifecycle binding to Registry and accounts

- Reused the existing ordered `ProviderConfigurationService` rather than adding another deletion flow. Added mandatory `ForgetConfiguration` after successful persistent deletion, before fallback selection, so native cached configuration cannot outlive the SQLite row.
- Added `ProviderConfigurationRegistryLifecycle` binding native Registry probe/state/generation, account cleanup, settings projection and operational fallback to required external adapter/MCP lifecycle effects. Disposal-state clearing and generation advancement are separately exposed to preserve the source deletion order. Disabled configuration synchronization preserves the already advanced generation.
- A retained real SQLite/Registry/account-directory scenario proves MCP detach failure retains configuration and credentials; successful deletion removes the Registry selection entry and owned accounts/files, clears default/commit selections with no operational fallback, and preserves title-model preference. Adapter/MCP effects are controlled callbacks; actual adapter factories/session disposal and production Host composition remain required.
- Existing live adapter install/hydration/events/probe composition is still external to this bridge and unverified here; installers must respect the generation already advanced by configuration changes. No UI or live Provider acceptance claimed. Initial compile caught a settings-entry field access mismatch and was corrected before targeted race checks passed.
- Targeted deletion race scenarios, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### Provider-instance account cleanup boundary

- Added `ProviderAccountRuntime.RemoveAll` following account-service instance cleanup: enter the same per-instance mutation queue, resolve supported configuration before deletion, delete each durable account/reset receipt then clean its owned credential directory, and finally clear selection. Missing/unsupported Providers remain no-ops. Registry must call this after adapter teardown and before deleting the Provider config, as in the original.
- Extended the real SQLite/account lifecycle scenario with multiple accounts and another Provider: owned credential directories and the selected instance's records/selection are removed; sibling Provider records/selection and an unsafe foreign credential path survive, with the original warning behavior. Missing-instance cleanup succeeds harmlessly.
- This is the account cleanup boundary, not a completed `ProviderRegistry.deleteSettings` implementation. Full adapter/MCP disposal, instance removal notification, configuration deletion, default/commit model fallback and UI remain pending; no visual acceptance claimed.
- Targeted account-lifecycle race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### SSH account login/control forwarding

- Extended migrated Relay contracts and `RemoteProviderRouter` with add, reauthenticate, loginProgress, loginInput and cancelAdd. All retain strict original parameter schemas; result validation distinguishes completed/cancelled/timed_out, progress, cancellation and null input acknowledgement. Login/reauthentication use the original 620-second Relay timeout; other methods retain 120 seconds.
- Added typed host-scoped Client/Connection operations using the existing Main-style host envelope/deadline. Remote failures never permit local mutation fallback. Forwarding preserves request ID/plugin policy and removes the desktop host selector before Relay dispatch.
- Extended framed `net.Pipe` routing coverage for every login/control method and real-child host-client coverage across two distinct remote IDs. These prove protocol and host ownership with controlled peers/results, not a live SSH connection or real remote Provider login. Existing local durable process-to-storage acceptance remains separate.
- Production shared Relay/RuntimeHost composition, actual remote authentication, Windows and UI remain pending. No visual acceptance claimed.
- Targeted routing/client race scenarios, full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed. The long login deadline was ported from source; no 620-second wall-clock timeout trial was performed.


### Typed local login RPC and completion effects

- Added original strict login mutation/input contracts and validated progress/cancel/login results. Local Runtime dispatch now accepts add, reauthenticate, cancelAdd, loginProgress and loginInput, retaining remote-host rejection before any mutation. Typed Client/Connection methods use the original 620-second login deadline, 30-second controls and no automatic mutation retry.
- `completeLogin` preserves cancelled/timed_out as normal result statuses, propagates ordinary errors, suppresses discovery failure after success and dispatches detached **all-account** usage refresh. A separate required effect distinguishes this from removal's instance refresh and selection's targeted refresh.
- Extended the real-child durable RPC scenario through native login and reauthentication, executable isolated CLI, SQLite snapshots, completed progress/input cleanup and subsequent selection/removal/restart. A retained completion-boundary scenario proves failed/cancelled logins do not trigger success effects and refresh failures cannot invalidate completed authentication.
- SSH login forwarding, full production RuntimeHost/quota composition, real Provider authentication, Windows and UI remain pending. Controlled lifecycle callbacks and isolated shell CLI fixtures only; no real credentials or Keychain used. No UI acceptance claimed.
- Targeted durable RPC and completion-boundary race scenarios, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.


### Native login command composition and durable process evidence

- Bound account authentication inside `ProviderAccountRuntime` to the real POSIX command runner. Codex uses login/device-auth according to the Runtime relay environment and observes its managed auth file; Claude scopes both config/secure storage, observes file plus scoped Keychain changes, then executes the separate status command. API-token overrides are removed for the relevant Provider.
- Added Claude login identity precedence matching status account email, status email, OAuth state and credential fallback. Login output/input share the active login owner, append the original newline on input, and clear on command completion. Missing versus unreadable credential observations remain distinct so an unreadable initial state cannot falsely complete login.
- `TestAccountLoginCommandScopesCredentialsAndPersistsIdentity` first checks command sequencing/environment/progress with a controlled runner, then runs executable temporary shell CLI fixtures through native command execution, authentication, snapshots and real SQLite for both Codex and Claude. Successful process identities persist; no actual Provider CLI, user credentials or Keychain used.
- Targeted race scenario, full `go test -race ./...`, `go build ./...` and workspace typecheck passed; the subsequently added real-process extension also passed its targeted race run. Login RPC/error mapping, RuntimeHost refresh/quota completion, real Provider authentication, Windows and UI remain pending. No UI acceptance claimed.


### POSIX account command lifecycle

- Added `providers.RunAccountCommand` with complete caller-owned environment, POSIX spawn lookup, detached process group, interactive queued stdin, merged bounded output, cancellation/timeout status and input teardown. Completion probes are nonoverlapping, transient probe errors are ignored, and observed credentials stop the login deadline and start the original exit grace period; a later nonzero exit or lingering CLI can still complete successfully.
- Cancellation/timeout terminate the process group with SIGTERM and fall back to killing the child on signal failure, matching the original policy rather than adding a forced-kill deadline. A retained child-process scenario exercises real stdin, credential-file observation, grace completion, cancellation, timeout, input cleanup and nonzero diagnostics. No actual Provider CLI or account data used.
- Windows visible-console/remote-relay spawn remains explicitly unimplemented. The runner is not yet bound into account login/status sequencing, progress/input RPC or production RuntimeHost. UTF-16 output truncation uses Go replacement for an isolated surrogate at the cut boundary; this edge is not accepted as exact JS string parity. No UI acceptance claimed.
- Targeted subprocess race scenario, full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed.


### Account add and reauthentication lifecycle

- Added private `accountAuthentication` with the original supported-Provider lookup, duplicate detection, account creation and credential replacement sequence. Add provisions a UUID-owned directory/marker, reuses execution-home preparation, persists authenticated identity without selecting it, and cleans owned credentials after login/duplicate/save/snapshot failure. Preparation failure remains outside that cleanup catch as in the source.
- Reauthentication validates ownership/removal, snapshots existing file/Keychain material, runs login, excludes its own ID from duplicate detection, preserves creation time and selection, persists new identity, then snapshots. A failure restores previous authentication material; failure after identity persistence does not undo the durable identity, matching the original ordering.
- Both operations use the shared login coordinator and mutation queue. Actual command execution is a required callback at this layer; production CLI login/status, progress/input, RPC dispatch and RuntimeHost refresh/quota integration remain pending. No complete login or UI acceptance claimed.
- Retained real SQLite/filesystem scenario covers Codex workspace duplicates, cancellation rollback, successful reauthentication, snapshot-failure partial persistence, failed-add cleanup, successful add preserving selection and cancelled add preserving account count. CLI is controlled and Keychain is not exercised here. Initial test fixture lacked required config fields; corrected through the original config parser before the successful targeted race run.
- Full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed. A fresh CUA inventory confirmed the Mac remains locked and automatic unlock failed; no Electron/native visual comparison could be performed.


### Login task ownership and queue admission

- Ported the original account-service `runLogin` task sharing and active-controller cancellation into private `accountLoginTasks`. Duplicate operation keys share one credential operation; distinct operations serialize by Provider instance, while unrelated instances remain independent. Completed/failed tasks release their key for retry.
- Extended the existing queue with private synchronous admission before async execution, preserving ordering with selection/removal. `ProviderAccountRuntime` constructs the login coordinator with its existing shared queue. Cancellation targets only an active controller, not queued future login work. Result DTOs are copied for concurrent Go consumers.
- Retained scenario proves duplicate-login suppression, active-only cancellation, independent-instance execution, queued reauthentication continuation and retry after cancellation. Actual CLI commands, progress/input, add/reauthentication persistence and dispatch remain required; this coordinator is not a completed login flow or UI acceptance.
- Targeted race scenario, full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed.


### Reauthentication credential rollback foundation

- Ported the original `readManagedAuthSnapshot` and `restoreManagedAuthSnapshot` file sets, nullable absence, ordered restoration and Claude scoped Keychain restoration. Snapshot material remains private to Runtime; caller ownership validation remains mandatory. Reused the native Node-compatible UTF-8 decoder instead of introducing an unvendored dependency.
- Retained filesystem scenario proves previous Codex/Claude credentials survive rollback, newly created Claude authentication files are removed, unrelated history survives, previous Keychain credentials are restored (or new ones deleted), and a file restoration failure stops before Keychain mutation. Keychain execution uses a controlled runner; no actual credentials were accessed.
- These helpers are not yet connected to a complete login/reauthentication owner. Login commands, cancellation, duplicate identity checks and production dispatch remain required. No UI or live Provider acceptance claimed.
- Targeted rollback race test, full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed. The initial import of an unvendored UTF-8 package failed compilation and was replaced by reuse of the existing decoder before these successful checks.


### Shared account Runtime owner and durable RPC evidence

- Added `ProviderAccountRuntime` composing snapshots, selection, removal and execution resolution around one execution owner and per-instance queue. Construction preserves the original private-root permissions and requires explicit lifecycle dependencies; no production no-op teardown defaults are supplied.
- Local dispatch handles account list/select/remove and rejects unrouted SSH hosts before mutation. The complete RuntimeHost must still compose this owner with remote routing, real terminal/adapter teardown, discovery and quota owners. Login and reauthentication remain pending.
- A retained real-child-process scenario now invokes the typed client against this owner and real SQLite/filesystem data: selection survives process restart, failed teardown preserves the owned directory, unrouted remote removal fails, successful deletion removes account/selection and remains deleted after reopening storage.
- Process lifecycle effects in this scenario are controlled callbacks, not real Provider/Terminal processes. No actual credentials, Keychain, CLI login or SSH host were used. Targeted race test, full `go test -race ./...`, `go build ./...` and workspace `bun run typecheck` passed. This is runtime integration evidence, not UI or complete application acceptance.


### Local and host-scoped account removal RPC

- Ported strict `ProviderAccountTargetInput` (required UUID, never null), local removal dispatch, typed Client/Connection removal and explicit-host removal methods. Extended Relay codec and Provider router to validate/forward removal and parse the resulting account state; existing outer/Relay timeouts, operation identity and no-retry behavior are preserved.
- Extended the real SQLite/filesystem lifecycle scenario to call the removal RPC handler and reject null/missing account IDs and unknown fields before any Terminal teardown. Framed Relay and subprocess protocol fixtures now cover removal target/host/receipt preservation and cleared-selection response decoding.
- Targeted race scenarios passed. Full `go test -race ./...`, `go build ./...` and workspace typecheck passed. These fixtures do not replace production RuntimeHost/shared SSH lifecycle binding; local typed client-to-durable-service subprocess coverage remains pending. Real Terminal/Adapter/Keychain effects and UI actions are not accepted as complete.


### Managed account removal lifecycle

- Added `ProviderAccountRemoval` with injected shared queue/execution owner and required Terminal/Adapter teardown. New executions are excluded before teardown; failures release exclusion without deleting account/selection. On success, clear the matching selection, delete account/reset receipts, release exclusion, then validate and clean the managed path before returning a fresh snapshot. Quiet discovery and detached whole-instance usage refresh match RuntimeHost.
- Cleanup validates original owned path/marker, uses scoped Claude Keychain deletion, and removes the account tree without following child links. Untrusted paths are refused with warnings; cleanup errors are warnings as in the original, not invented successful credential deletion claims.
- Extended real SQLite/filesystem execution scenario covers teardown failure recovery, rejection of new executions during teardown, account existence until Adapter disposal, successful record/directory removal, shared symlink-target preservation and refusal to delete a corrupt stored foreign path. Full Go race/build and workspace typecheck passed; targeted race scenario rerun passed after the additional foreign-path check.
- Terminal/Adapter/usage effects remain controlled callbacks in tests; the production lifecycle must supply actual owners and the same queue used by selection/login. Removal RPC, UI and real Claude Keychain deletion are not yet integrated/accepted. No visible UI evidence added.


### Host-scoped account selection transport

- Extended native Relay request/result validation to `provider.accounts.select`. Renamed the former read-only `RemoteProviderReadRouter` to `RemoteProviderRouter` and added selection routing with strict nullable account input, original compatibility gate, 120-second Relay timeout, preserved receipt/plugin policy, and no local fallback on remote errors.
- Added Client/Connection `SelectHostProviderAccount`; shared host transport now accepts validated operation parameters and retains Main's 740-second outer timeout. Explicit null selects the remote system default. Mutations are not retried after transport uncertainty.
- Extended real framed Relay scenario to verify selected-account forwarding/result and failed-remote ownership; extended subprocess host fixture to verify typed remote managed and system-default selection. Targeted race scenarios passed. These are protocol fixtures, not an actual SSH host or the durable account-service subprocess; SQLite selection effects have their separate retained domain scenario.
- Full `go test -race ./...`, `go build ./...` and workspace typecheck passed. Production RuntimeHost/shared Relay lifecycle wiring and UI actions remain pending. Current CUA inspection still reports locked Mac; no new visual/interaction/animation acceptance.


### Provider account selection operation

- Ported strict nullable `ProviderAccountSelectionInput`, queued local account selection and RuntimeHost's post-selection behavior. Selection validates Provider kind and managed-account ownership/removal before persisting, then returns the live snapshot. Snapshot failure does not roll back the accepted durable choice. Discovery refresh failure is suppressed, and quota refresh is detached and cannot fail the switch.
- Queue is injected for sharing with the upcoming login/removal lifecycle; execution selection/removal ownership is reused. Added typed Client/Connection `SelectProviderAccount` with request/result validation and no automatic retry after uncertain transport outcome.
- Extended real SQLite/account execution scenario proves system/managed switches, missing-account rejection without mutation, strict request rejection, correct quota target, successful switch despite discovery failure, and durable selection preservation after snapshot failure. Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed.
- Not yet wired to the production RuntimeHost/Provider refresh and quota owners; host-scoped select forwarding and end-to-end RPC fixture coverage remain pending. The retained test uses controlled discovery/quota callbacks and real storage/snapshots. No UI or live-provider acceptance claimed.


### Native system-default account discovery

- Implemented `ProviderAccountExecutions.ReadSystemAccount` and production snapshot composition via `NewNativeProviderAccountSnapshots`. Instance environment/home selection now supplies real system-file discovery instead of requiring a placeholder callback.
- Codex identity reads auth-file and ID/access-token metadata using the original email/organization/workspace precedence; auth-file existence still yields authenticated with empty identity when parsing fails. Claude checks the correct ordinary/relocated state path, then credential-file existence or status-only legacy/scoped Keychain service lookup; unauthenticated OAuth metadata is not exposed as a signed-in account.
- Retained isolated-filesystem tests cover Codex direct-email/JWT-label precedence, missing/malformed auth, native snapshot binding, and Claude ordinary/relocated Keychain identity with no credential-content read. Controlled Keychain runner only; no daily account homes or real Keychain accessed. Targeted race tests, full `go test -race ./...`, `go build ./...` and workspace typecheck passed.
- Identity parsing is not token verification and is used only for local account display, as in the original. Exotic malformed base64/JSON edge equivalence is not yet fully verified. Complete account login/removal, Provider/session dispatch and UI composition remain required; no live CLI/UI acceptance claimed.


### Managed account snapshot projection

- Added `ProviderAccountSnapshots` composing SQLite account summaries, owned-path validation, live Codex file/Claude credential existence, and the shared execution selection owner. Checks run concurrently while retaining stored order; status distinguishes authenticated, reauthentication_required and unavailable without rewriting durable identity. Public results pass the original account-state contract and contain no auth path/credential content.
- Added local `provider.accounts.list` handling and original filtering: all Codex/Claude instances, including disabled ones; unsupported kinds excluded. A real system-account discovery function is mandatory; no default fake system identity is supplied. Production system discovery and host dispatch composition remain pending.
- Retained SQLite/filesystem scenario proves live status changes, corrupt ownership classification, selection/removal reconciliation, disabled-instance inclusion, credential/path redaction and nonmutation of stored auth state. Original TypeScript account list under Bun yielded matching three status categories, disabled inclusion and path stripping on isolated data (`/tmp/hearth-account-snapshot-reference.ts`); temporary directories removed.
- Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed. Claude Keychain behavior has its separate controlled-runner tests, not a real Keychain acceptance. No UI/real Provider acceptance claimed.


### Claude account Keychain boundary

- Ported Claude service naming (SHA-256 of exact NFC-normalized config path), raw/canonical service lookup without legacy-system fallback, username fallback, status-only existence checks, scoped reads/deletes and interactive-stdin writes. Managed credential status checks prefer the credential file, otherwise query all scoped services concurrently.
- Native runner targets `/usr/bin/security`, discards stderr, and applies the original five-second kill deadline. Restore rejects CR/LF before command submission and quotes backslash/quote characters; credentials never enter argv or returned failure diagnostics. Non-macOS Keychain operations remain no-ops as in the original.
- Controlled-runner scenario verifies separate account service identities, NFC equivalence, canonical-path fallback, stdin-only restore, injection rejection, failed restore and file-first status. Initial fixture incorrectly expected the noncanonical macOS temporary root; fixed it to use the real `/private/var` path. Targeted race test and workspace typecheck passed; full `go test -race ./...` and `go build ./...` passed after correcting the fixture.
- No actual Keychain was read, written or deleted, and the native security executable/deadline have not been exercised against real credentials. Account-list/service/lifecycle composition is still required. This is not complete Provider or UI acceptance.


### Claude execution selection integration evidence

- Added retained account-ownership integration scenarios for both original shared-config directory selection paths: ordinary HOME/.claude plus HOME/.claude.json, and explicit instance-bound CLAUDE_CONFIG_DIR with its colocated state file.
- Real SQLite selection flows through `ProviderAccountExecutions.Resolve`, managed-path checks, shared-state synchronization and `BuildProviderEnvironment`. Scenarios prove configured HOME remains unchanged, both Claude configuration/secure-storage paths target the selected account, all four original API-key/token overrides are deleted, managed identity/credentials remain intact and the correct shared MCP source is used.
- Executed original TypeScript `resolveExecution` for both paths with isolated fixtures under Bun; home preservation, scoped paths, key deletion, identity and MCP outcomes match native. Harness `/tmp/hearth-claude-execution-reference.ts`; isolated directories removed. Both new scenarios passed under Go race detection; `go build ./...` and workspace typecheck also passed.
- This closes the previously noted untested Claude Resolve branch for these scenarios only. It does not prove Keychain lookup, real CLI login/execution, full account lifecycle, Windows or UI behavior; those remain required.


### Managed account execution selection and environment boundary

- Added `ProviderAccountExecutions` following original `activeAccountId`, `hasAccount`/`requireAccount` and `resolveExecution`: distinguish unspecified selection, explicit system default and explicit managed ID; reject foreign/removing identities; clear stale durable selections only when not in removal. The removal lifecycle can bracket exclusion through `SetRemoving`.
- Composed real account storage, owned-path validation, existing Provider environment construction and Codex/Claude home preparation. Codex managed execution rewrites home and removes shadow home; Claude retains config and sets scoped configuration/secure-storage overrides. Both delete the original provider-specific API-key/token overrides. Shared directory and state-file fallback preserve the original truthy versus nullish distinction.
- Retained SQLite/filesystem/environment scenario covers Codex managed/default selection, credential-override deletion, foreign/removing account rejection, removal-time durable choice retention and stale-selection cleanup. Original TypeScript `resolveExecution` under Bun produced matching managed home, explicit default, key deletion and removal outcomes in an isolated fixture (`/tmp/hearth-account-execution-reference.ts`), then removed its directories.
- Targeted race test, workspace typecheck, full `go test -race ./...` and `go build ./...` passed. The Claude Resolve branch is implemented but not yet exercised as a full account-execution integration; its underlying config merger has separate retained checks.
- Still pending: full ProviderAccountService login/removal owner, real credential/Keychain status, Provider/session factory binding and UI. Running sessions are not rebound by this new selector. Windows and previously documented Claude serialization edge cases remain incomplete; no live provider or UI acceptance claimed.


### Claude managed-account shared configuration

- Added `ClaudeAccountConfig.Prepare` following original `prepareClaudeConfig` and `syncClaudeSharedState`: remove dangling links, link shared entries except identity/credential files and owner marker, merge only global MCP plus the original project MCP/trust keys, retain managed identity and account-specific project content, and atomically replace changed state with a private temporary file. Repeated preparation caches file size/mtime signatures.
- Retained filesystem scenario covers managed identity/credential protection, project trust updates, omitted project-key retention, global MCP removal, unique projects and independent login changes between preparations. The original TypeScript service under Bun produced matching identity/project/credential outcomes using isolated fixtures (`/tmp/hearth-claude-config-reference.ts`); temporary directories removed.
- Targeted race tests, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- Limits: no real credentials or Keychain used; account-service lifecycle/environment integration and Windows junction/copy behavior remain pending. Go JSON output preserves the tested semantic fields, but key ordering/byte-for-byte stringify and exotic JSON property cases are not accepted as exact parity. Signature precision uses Go nanoseconds rather than JS floating-point milliseconds. Current CUA check still reports locked Mac; no new UI acceptance.


### Codex managed-home preparation

- Ported original `prepareCodexHome` and POSIX `linkSharedEntry` behavior. Shared config links remain live; account-owned sessions/archive/SQLite/shell/worktree/cache/log directories stay independent. Shared-entry reconciliation retains directories with unique immediate entry names, removes stale links, and mirrors original replacement rules for files and fully shadowed directories. Conflicting non-directory history entries fail without deleting their contents.
- Isolated native filesystem scenario verifies live shared-config edits, conversion of shared-history links into private directories without copying shared sessions, retention of unique config and existing account history across repeated preparation, stale-link removal and conflict preservation.
- Ran the original TypeScript service's `prepareCodexHome` under Bun against equivalent isolated fixtures: private history, live config, unique config and repeated-preparation preservation all matched. Harness `/tmp/hearth-codex-home-reference.ts`; its temporary directories were removed. No daily account homes or credentials touched.
- Targeted race test, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- Integration pending: resolving shared home through the actual account service, account creation/login/execution, Claude configuration synchronization, and Windows junction/copy fallback. Windows currently returns an explicit unimplemented error instead of pretending POSIX links match junction behavior. This is incomplete migration, not a framework impossibility or a recommendation to drop Windows. No UI acceptance claimed.


### Managed account path ownership validation

- Ported `ProviderAccountService.assertOwnedPath` and expected-path resolution: lexical absolute path comparison, original Windows case-insensitive branch, marker presence and Provider/account ownership checks, ECMAScript trim and CRLF parsing. Original guard does not resolve symlink targets; shared-configuration realpath checks remain a separate, unported operation. No stronger symlink-containment claim is made.
- Shared the same ECMAScript trim with account auth-path persistence validation. Isolated filesystem scenario rejects missing/foreign markers and matching markers outside the expected account directory while accepting the original normalized path and BOM/CRLF marker format.
- Executed the original TypeScript service under Bun against four isolated marker scenarios; missing/wrong-provider/wrong-account failures and normalized-marker acceptance match native results. Temporary harness `/tmp/hearth-account-path-reference.ts`; its isolated account directory was removed. This is source-runtime comparison, not Electron UI or live account evidence.
- Targeted race tests, full Go race suite/build and workspace typecheck passed. Windows path semantics have not been exercised on Windows. Credential checks, account-home preparation, service composition and UI remain pending.


### Provider managed-account persistence

- Ported SQLite managed account list/get/upsert/delete and active-selection read/write from original `storage.ts`. Accounts retain validated summary JSON separately from the Runtime-owned auth path. List ordering is `updated_at DESC, account_id`; malformed list rows are skipped, while explicit corrupt-account reads fail. Upsert preserves SQL creation time. Deletion clears matching Codex reset-attempt receipts before removing the account, matching original non-transactional effects.
- Extracted shared `ParseProviderManagedAccountSummary` from the existing account-state schema, keeping transport and durable summary validation identical. Selection reads normalize absent/invalid UUID data to null; service-level selection/ownership checks remain separate.
- Retained real SQLite scenario covers restart recovery, instance isolation, auth-path ownership, creation-time preservation, corrupt list versus explicit reads, invalid persisted selection and deletion/reset-receipt cleanup. Initial test fixture omitted normalized Provider config defaults; corrected it to use the existing contract parser. Targeted race test and workspace typecheck passed; full `go test -race ./...` and `go build ./...` passed after fixture correction.
- Account service still needs owned-path checks, live Codex/Claude credential checks, system account discovery, account selection reconciliation and login/removal workflows before the RPC can expose the complete original behavior. No live credential, real Provider or UI acceptance claimed.


### Remote Provider discovery event forwarding

- Added `RemoteProviderEvents`, matching the `provider.changed` branch in original `RemoteWorkspaces`: use the connected host identity instead of remote-supplied host metadata and republish through the desktop EventBus, retaining the Provider event ID/payload while allocating a desktop sequence.
- Bindings reject callbacks from replaced subscriptions. The same connection retains its last published remote sequence across rebinding, including rebinding during event delivery. Publication reserves its desktop sequence under the binding lock and drains outside it; failed publication propagates through `OnEventChecked` before Relay ACK.
- Real framed Relay test verifies spoofed-host replacement, independent desktop ordering, Provider event identity, stale binding/disposal rejection and reentrant subscription replacement without duplicate publication. Full Go race suite/build and workspace typecheck passed; targeted race test and build rerun after sequence guard, then reentrant test rerun passed.
- Production shared Relay lifecycle must call Bind before event resume and release/replace subscriptions during ownership changes; this bridge is not yet wired into a complete RuntimeHost. No real SSH host or visible UI acceptance claimed.


### Remote Provider read routing through the Relay channel

- Added `RemoteProviderReadRouter` for original `RemoteWorkspaces.route` branches `provider.list` and `provider.accounts.list`. Explicit local/unscoped reads stay local; SSH reads resolve the shared host Relay, require build compatibility, preserve operation ID and desktop plugin policy, and use the original 120-second remote request timeout. Forwarded requests omit the desktop host selector to prevent recursive remote routing.
- Remote connection/build/request errors propagate without local fallback. Incompatible builds report `REMOTE_RELAY_UPGRADE_PENDING` when relay-lifecycle is available, otherwise `REMOTE_RELAY_UPGRADE_REQUIRED`, matching the original compatibility gate.
- A real framed pipe with `RemoteRPCClient` and native method codec validates host selection, receipt/policy preservation, host-selector removal, account response decoding, incompatible build rejection and explicit local bypass. Targeted race test, full `go test -race ./...`, `go build ./...`, and workspace typecheck passed.
- The route still needs the production shared host Relay lifecycle and Runtime dispatch composition; this test does not connect to a real SSH host or implement account storage. Current CUA inspection again reports a locked Mac and failed automatic unlock. No visual/interaction/animation acceptance added.


### Host-scoped Provider RPC client and Workspace loader integration

- Added typed `ListHostProviders`/`ListHostProviderAccounts` to Client and Connection, satisfying `WorkspaceProviderAPI`. Requests validate and retain the explicit ExecutionHost envelope; ordinary requests remain unscoped. Host reads use original Main's 740-second timeout (`REMOTE_PROVIDER_LOGIN_TIMEOUT_MS + 120_000`), subject to caller cancellation, with no retry or local fallback.
- Extended native Relay request/result validation to the two migrated read methods and added full account-list validation. Invalid account selection fails the whole read; unknown credential fields are stripped from the DTO.
- Real subprocess fixture verifies remote A/B and explicit local routing, missing SSH owner rejection, invalid account UUID rejection, empty Provider lists and credential-field stripping. The real Workspace loader now runs against Connection and that subprocess, preserving remote account ownership through its state commit.
- Full Go race suite, Go build and workspace typecheck passed. Extended loader-to-subprocess scenario also passed under race after the final test addition.
- Scope: this connects the desktop transport client, not the production Runtime's host dispatcher or real SSH Provider account runtime. Those owners and UI composition remain pending; the subprocess is an isolated protocol fixture. No new real SSH/provider or visible UI acceptance evidence.


### SSH Workspace Provider loading and account summaries

- Ported renderer-safe managed/system account summary contracts and `ProviderAccountState` from `packages/contracts/src/provider.ts`, preserving UUID/auth/email validation, nullable defaults, ECMAScript label trimming, timestamp checks and unknown-field stripping. No credentials are represented in these UI DTOs.
- Added `WorkspaceProviderState`, following `app-store.ts:loadWorkspaceProviders`: coalesce by SSH connection profile, read entries and accounts concurrently, retry the pair when discovery advances the host revision, and commit both to all current matching workspaces. The existing event reducer now triggers the required reload through this owner. Completion and removal of the shared operation are atomic; a later discovery cannot join a response that already committed. Individual waiter cancellation does not cancel shared owner work.
- Retained domain scenario exercises actual `ApplyChanged` during blocked reads, stale response rejection, sibling workspace commits, canceled waiter coalescing and account-failure preservation of settled state. Six temporary differential cases against the original Zod schema matched acceptance and normalized output, including unknown credential-field removal. Temporary differential test removed; fixture outputs are in `/tmp/hearth-account-contract-reference.json`.
- Validation: full `go test -race ./...`, `go build ./...`, workspace typecheck passed; after final synchronous load admission adjustment, app race tests and full build rerun passed.
- Still pending: concrete host RPC implementation of `WorkspaceProviderAPI`, real account Runtime/storage, global Store composition and native UI dispatch/rendering. Controlled API tests do not prove real SSH or account-provider behavior. No visible-window verification in this increment; not marked aligned.


### Provider event Store projection and host isolation

- Ported `app-store.ts:applyProviderChanged` into native `app.ApplyProviderChanged`: local events update existing matching entries and application settings; SSH events increment the host revision, update only already-loaded entries for matching project host bindings, and return the first matching workspace for the required account/config reload. Unknown instances do not create entries. Discovery before initial loading still increments the revision.
- Reducer results own their data; original input state and incoming events are not mutated. This is a Store projection, not a complete Provider controller: host load coalescing/revision retries, account contracts, event dispatch into the application Store and UI binding remain required. The reload return value must not be discarded by the eventual controller.
- Retained scenario verifies same-ID providers across hosts, local default-model protection, local application-settings updates, absent workspace caches and early discovery invalidation. Relevant app/runtimeclient race tests, whole Go build and workspace typecheck passed.
- Current CUA check again reports a locked Mac and failed automatic unlock. No new original-app visual, interaction or animation evidence; no UI alignment claim.


### Provider event subscription ownership

- Added typed `Client.OnProviderChanged` and persistent `Connection.OnProviderChanged`, attached and detached with the current Runtime binding. Replaced/disconnected Runtime events are rejected; listeners receive detached payloads and may dispose subscriptions or disconnect without holding the connection lock.
- Source reference: `renderer/index.tsx` forwards events to `applyProviderChanged` in `renderer/store/app-store.ts`. Local events replace matching snapshot/readiness/maintenance and application settings; SSH events update matching host workspaces, increment host revisions and reload host account/config state without changing local Providers. That complete Store integration remains pending; this change only provides its transport subscription.
- Added a retained Provider settings scenario proving stale Runtime events cannot replace model availability, consumer mutation cannot contaminate other consumers, and disconnect during delivery prevents subsequent callbacks. Targeted test, `go test -race ./...`, `go build ./...`, and `bun run typecheck` passed.
- No new visible-window comparison or animation acceptance. This is not an aligned Provider UI or a production application entry.


### Current host power replay on Runtime readiness

- Connection now retains the latest validated host power state even while disconnected. Ready writes that state to the new Runtime before waking connection waiters or notifying restart listeners, and waits for its response off the readiness path. Superseded disconnected reports are not replayed.
- Split the existing client request implementation internally into frame admission and a single-use response waiter. The normal Request API still sends/awaits exactly once with the existing cancellation, pending-request ownership and partial-write failure behavior. Internal power replay always consumes its waiter so responses/timeouts release ownership.
- Extended the real child-process background test: a cached lock reaches first readiness, then disconnected lock/unlock changes are collapsed to the current unlocked state for a replacement Runtime. Existing transport ownership/restart tests and background routing tests passed. The fixture checks eventual applied policy; it is not native OS power-event evidence.
- Original reference: Main `updateProviderHostPower` in the Runtime-ready handler. Actual native suspend/lock/thermal/speed-limit observers and initial host-state sampling remain unfinished, as do application/UI assembly. This supersedes earlier notes describing reconnect replay as entirely absent; host observation itself is still pending.


### Native aggregate-window Provider activity controller

- Added `apps/desktop-native/internal/app/provider_activity.go`, porting Renderer renewal/interaction timing plus Main's aggregate window visibility/focus override. The controller reads host-owned window state on the UI dispatcher, ignores destroyed windows, excludes minimized windows from visibility, retains independent aggregate focus, and sends validated activity asynchronously through the native API.
- Mount sends the initial report and owns the 25-second renewal timer. Pointerdown/keydown/detached-host interaction renew the 45-second recent-interaction window; focus/visibility use Report. Unmount stops the timer and invalidates already-dispatched renewal callbacks. No incidental pointer movement is treated as interaction.
- A retained controller-to-Runtime-policy scenario proves detached focus preserves demand behind a minimized main window, destroyed/hidden windows lose authority, expired interaction cannot keep an unfocused UI active, real interaction renews demand, and unmounted controllers send no new reports. It tests execution-demand boundaries, not visual focus choreography.
- A fresh native surface inventory again reported the Mac locked with automatic unlock unsuccessful. No actual MyGo window events, 25-second wall-clock renewal, UI rendering, or animations were verified. Native window-manager/event wiring and complete application assembly remain pending.


### Background activity/power Runtime transport

- Added validated background RPC dispatch, `ProviderBackgroundService`, and typed native Client/Connection methods. Activity first updates readiness policy, then forwards the same validated lease only to an already-started account-usage owner. Host power updates only readiness policy. Both responses retain the original null result.
- Native host power sends use only the currently connected Runtime and never wait across reconnect; the host must resend its current state on Runtime readiness. Activity reporting requires aggregate host window state, preserving Main's detached-window override boundary rather than trusting one view's visibility/focus.
- Retained service scenarios prove absent account usage is not initialized, usage errors preserve the already-applied policy, invalid leases never reach usage, and power is not forwarded to usage. A real child-process RPC scenario verifies activity eligibility, lock/unlock constraints, hidden-UI lease revocation and non-waiting disconnected power notification.
- Original references: RuntimeHost background request cases and Main provider background/power forwarding. Aggregate native window activity, actual power/lock observers, current-state replay on Runtime restart, and the concrete account-usage owner remain unfinished. Tests run controlled state reports, not actual host power changes or visible UI interactions.


### Provider startup and periodic scheduler

- Added `ProviderBackgroundScheduler` with one shared startup completion, serial initial probes, authority rechecks between adapters, five-minute periodic timer ownership, periodic OpenCode exclusion, and independent opted-in maintenance discovery. Startup context cancellation applies until the initial pass settles; explicit Stop owns subsequent host shutdown.
- Added synchronous `ProviderProbeTasks.Begin` returning a waiter, retaining the existing Probe wrapper. Scheduler admission and Stop share a lock: probes are admitted before asynchronous waiting, eliminating the race where Stop invalidates old work before a queued goroutine starts a new task. Shared waiter cancellation semantics remain unchanged.
- Retained scenarios use controlled adapters and actual probe admission to prove serial startup, no further admission/commit after Stop, periodic OpenCode exclusion, demand-gated readiness, and independent version checks. Periodic decisions are invoked directly in tests; no five-minute wall-clock timer run or real external CLI discovery was performed.
- Source references: original `ProviderRegistry.startBackground`, `stopBackground`, `refreshPeriodic`, and background policy. Native UI activity/Main power events, concrete adapter/account authority resolution and full RuntimeHost assembly remain unfinished. This is scheduler implementation evidence, not full application or UI parity.


### Provider background demand and shutdown admission

- Ported `ProviderBackgroundActivity` and `ProviderHostPowerState` contracts and `ProviderBackgroundPolicy`. Bounded leases use Runtime receipt wall-clock milliseconds, preserve original strict expiry, and require visible focused/recently-interacted Provider-status UI. Suspended/locked/low-power/serious-or-critical thermal states prevent periodic readiness probes. Client observedAt does not extend authority.
- Added Registry `StopBackground` / `BackgroundStopped`: revoke in-flight tasks for authoritative adapters atomically while preserving existing snapshots, catalog and operational proof. Like the original, this state operation does not redefine manual refresh authorization or version-check behavior.
- Retained domain scenarios verify lease expiry/host constraints and a real-SQLite delayed probe during shutdown: no late cache/default-selection mutation or event publication; previously verified selection remains intact. Invalid lease input cannot change eligibility.
- Original sources: `provider-background-policy.ts`, `ProviderRegistry.startBackground/stopBackground`, and Provider contracts. Periodic timer ownership, startup serialization, native UI activity reporting and host power-event integration still need assembly. No live window/power-state or UI parity validation was performed.


### Registry removal and same-ID recreation ownership

- Added state operations for newly persisted configuration registration, adapter-state revocation after disposal, configuration removal after persistent deletion, and detached first-operational fallback selection. Revocation keeps configuration available for remaining cleanup; forgetting refuses a still-authoritative adapter. Duplicate registration cannot replace a live instance.
- Removed IDs retain probe-generation tombstones. Re-registering the same ID starts with no snapshot or settled/verified proof, so old asynchronous work cannot regain authority through ID reuse.
- Added a real-SQLite concurrent deletion/recreation scenario: a blocked old probe is revoked, persistent configuration is removed, the same ID is recreated and freshly probed, then the old probe returns. The new catalog and selected model remain authoritative; removed/recreated-but-unverified instances cannot become fallback selections.
- These operations map the state portion of original `ProviderRegistry.deleteSettings` and adapter initialization. The configuration lifecycle must still bind actual disposal/MCP/account cleanup and invoke them in the original order; complete production composition and UI verification remain outstanding. No active user Provider or application state was modified by tests.


### Unified Registry settings-list read path

- Added `provider_registry_settings.go`: `ProviderRegistryState.ListSettings` and the original `provider.list` RPC handler now read the authoritative configuration, ordered selection view and checking snapshots together, detach the capture, then project maintenance and validate results outside the probe lock.
- Preserves all configured instances, disabled-instance snapshot hiding, generation-gated Terminal readiness, safe environment source-name bindings, and current custom/default ordering. Missing enabled adapter authority is an explicit error; serving a settings read does not create an adapter or launch a probe. Missing maintenance ownership is not replaced with placeholder metadata.
- Extended the existing Registry suite with real SQLite plus controlled adapter/maintenance owners. It proves settings reads launch no Provider or event, disabled/checking instances gain no execution readiness, secret values and hidden environment maps do not cross the response boundary, returned models/bindings do not alias state, and maintenance projection can reenter state capture without deadlock.
- Full RuntimeHost dispatch and concrete Registry lifecycle remain to be assembled; this handler is not yet the native application's entry point. No original UI interaction, rendering or animation verification occurred, and no full parity is claimed.


### Registry ordering follows renamed Provider configuration

- Corrected `ProviderRegistryState` construction and mutations to rebuild the ordered selection view with the original rules: SQLite-compatible instance-ID order as the stable base, built-in instances first, Provider kind, then Runtime-locale name collation. Renaming or replacing a configuration now updates order while preserving per-instance snapshot/generation proof.
- Constructors now require the Runtime collation locale explicitly instead of relying on a previously sorted input slice. They use the existing native ICU ordering implementation; non-macOS collation is still explicitly unsupported and has not been accepted as cross-platform parity.
- Added a real-SQLite regression proving a custom Provider renamed ahead of another unsettled Provider becomes the correct initial default Chat/commit selection, without replacing its adapter generation. This fixes stale construction-time ordering that could indefinitely defer or misdirect initial selection.
- Original references: `ProviderRegistry.orderedConfigs`, `firstSettledOperationalSelection`, and SQLite `listProviders` ordering. Live Runtime locale acquisition, full Registry/application assembly, and visual sorting/interaction verification remain unfinished. No UI parity claim is made.


### Registry presentation updates preserve active proof

- Added `ProviderRegistryState.UpdatePresentation` for the original `runtimeUnchanged` branch. After caller-owned persistence and updating the adapter's own presentation fields, it verifies unchanged enabled state/model-catalog fingerprint, updates internal configuration and snapshot display name, and queues the current settings/maintenance/Terminal-readiness event without invalidating probes or advancing adapter generation.
- Execution-affecting changes are rejected before internal mutation. Added detached `Config` reads so lifecycle consumers cannot alter stored Terminal arguments or environment bindings through returned objects. Publication still occurs outside the probe admission lock.
- Extended the existing SQLite/EventBus scenario to verify rename/new-Terminal edits retain operational proof and generation, publish the new name with Terminal readiness, do not attempt snapshot-cache writes, and reject a changed executable without modifying stored configuration or issuing an event.
- Original reference: `packages/runtime/src/provider-registry.ts` updateSettings runtimeUnchanged branch. Concrete adapter presentation mutation and full configuration-service/Registry assembly remain caller-owned and unfinished; this does not prove UI, animation, or live-session parity.


### Committed Provider probes publish ordered Runtime events

- Added `NewPublishingProviderRegistryState` to connect durable probe commits, current maintenance projection and validated `provider.changed` events. Successful admission queues one event after all persistence/settings steps; failed persistence and rejected old-generation probes queue none.
- Split Runtime event admission from listener delivery internally. Event order is reserved while holding the probe admission lock; listener dispatch occurs after releasing it. The existing public `Publish` API retains synchronous delivery and recursive event ordering. Probe waiters complete after the elected dispatch operation; merged waiters do not each publish an event.
- Extended the existing real-SQLite generation scenario with actual RuntimeEventBus listeners: old delayed probes do not publish, listeners can reenter state capture without deadlock, persistent cache exists before notification, a forced snapshot-write failure publishes nothing, and published snapshots remain detached from later mutations. Existing recursive/concurrent EventBus tests also passed.
- The default state constructor still permits non-publishing isolated use; production Registry assembly must choose the publishing constructor with the actual maintenance owner. Actual adapter/account lifecycle binding, settings UI and animation comparison remain unfinished. No new original-window verification occurred; this is native integration evidence, not complete migration acceptance.


### Unified Provider Registry probe/selection state

- Added `ProviderRegistryState` in `internal/runtime/provider_registry_state.go`. Configuration, ordered selection view, cached snapshots, and adapter generation proof share the existing `ProviderProbeTasks` admission lock. Adapter replacement invalidates old tasks and updates generation/selection state atomically; commit uses the existing full SQLite catalog/snapshot/settings reconciliation.
- Cached snapshots are detached and restored as checking state with no settled/verified proof. Probe inputs, committed return values, previous snapshots and captured selection views are detached to prevent callers mutating Runtime-owned nested models or generation pointers.
- A retained real-SQLite concurrency scenario in the existing probe-result suite proves delayed old-adapter results cannot replace the new durable catalog, hydration cannot authorize execution/Terminal launch, returned objects cannot mutate authoritative readiness, and adapter removal revokes proof. The configurations supplied to this owner must already be persisted and ordered by the Registry, and replacement must go through its atomic method.
- This establishes shared state for subsequent Registry integration, not the complete Registry. Configuration insertion/reordering/presentation updates, concrete adapter disposal/account ownership, event publication, application assembly, and visible settings UI remain unfinished. No original-window or animation verification was performed; do not mark this as full parity.


### Provider manual-refresh RPC sequence

- Added `ProviderRefreshService`, the `provider.refresh` request contract, and native Client/Connection `RefreshProviders`. Optional instance IDs preserve omitted versus invalid/null input; the client validates the full settings response and uses the original 30-second default request timeout without retry.
- Follows original `ProviderRegistry.refreshSettings`: await readiness refresh; read the current update-check preference after probes; force maintenance discovery only when enabled; return the complete settings list even for a targeted refresh. Any error stops the remaining sequence without rolling back already committed probe state.
- Retained domain scenario verifies a preference changed during readiness refresh governs subsequent version lookup, targeted refresh retains the whole list, readiness/release failures cannot masquerade as refreshed settings, and malformed targets cannot start work. Actual Provider probe publication remains owned by the required Registry callback, not simulated in production.
- A fresh computer-use inventory confirmed the Mac remains locked and automatic unlock failed. No original-window/UI/animation comparison occurred. Production Registry binding and live Provider refresh verification remain pending; this item is not marked aligned.


### Provider configuration RPC and native client

- Added validated `provider.update` (`patch`) and `provider.delete` (`instanceId`) contracts, plus the original delete response (`removed`, complete application settings). The configuration service now handles those envelopes. The native Client/Connection expose typed update/delete methods with the original default 30-second timeout and no mutation retries.
- Moved the delete response out of Runtime into transport-neutral contracts. Client response validation rejects malformed settings rather than treating a partial response as successful reconciliation.
- Existing configuration domain scenarios now pass through Runtime request validation. Added a real child-process/SQLite regression in the existing runtime-client suite: a disabled custom instance's edits survive process restart; built-in deletion returns `PROVIDER_DEFAULT_DELETE`; custom deletion returns validated settings; repeated deletion reports `removed: false`. The fixture explicitly has no live adapters/accounts/MCP sessions and refuses adapter enablement, so it does not establish real Provider teardown or readiness.
- Source references: `packages/contracts/src/rpc.ts`, `packages/runtime/src/host.ts`, `apps/desktop/src/main/index.ts`, and the previously migrated Registry mutation methods. This advances the actual native transport boundary; production Registry composition and UI wiring remain pending. No visible UI or animation verification occurred.


### Provider configuration mutation lifecycle

- Added `internal/runtime/provider_configuration_service.go`, porting `ProviderRegistry.updateSettings` and `deleteSettings` orchestration against the existing validated patch merge, model-catalog fingerprint, SQLite configuration/settings storage, and explicit Registry lifecycle interface.
- Display/new-Terminal-only changes retain the existing adapter and route through presentation/snapshot publication. Runtime changes persist first, invalidate probes and maintenance, dispose the base/account adapters, remove their state and advance generation before installing/hydrating/tracking/probing the replacement. Disabling uses the original commit-selection replacement branch. Failures preserve the original partial-effect ordering rather than inventing rollback.
- Deletion rejects built-in instances before side effects, cleans up sessions/account adapters/MCP/accounts before persistent removal, and replaces only affected default Chat and commit-message selections with the first operational selection. Title-model selection is preserved, matching the source.
- Retained tests use actual SQLite with a controlled lifecycle owner to prove presentation edits preserve sessions, runtime edits revoke probe authority, disposal failure retains the newly persisted edit, failed deletion retains configuration, successful cleanup removes configuration, and only the intended selections change. The lifecycle fixture does not prove real Provider disposal, MCP detachment, or account removal; concrete Registry binding remains required.
- Still awaiting full Registry/application assembly and settings UI/interaction/animation verification. This is source-based orchestration and native storage evidence, not an original runtime or UI differential. No real Provider session or user configuration was changed.


### Shared native maintenance composition

- Added `internal/runtime/provider_maintenance_native.go`: one `NativeProviderMaintenance` owns the shared discovery cache, confirmation service, native process/script runners, and Registry lifecycle bindings. Both preparation and execution use the same actual installation-source resolver; execution invalidates the cache read by settings. The optional HTTP client changes transport only, not command allowlisting or approval.
- Ported `ProviderRegistry.refreshMaintenance`: enabled-instance filtering, optional instance scope, concurrent per-instance discovery, snapshot capture before refresh, publication after refresh, and suppression after background shutdown. A failed refresh task does not cancel other admitted instances. Registry callbacks must be concurrency-safe and return detached snapshots.
- Retained integration scenario in the existing maintenance suite runs a controlled executable through real prepare/execute RPC handling and real native launch, with isolated HTTP release responses. It proves preview does not execute, replay cannot execute twice, success invalidates/requeries release metadata, failed CLI execution preserves stderr and still reconciles, disabled providers are excluded, and stopped background work cannot publish.
- Original-source reference: `packages/runtime/src/provider-registry.ts` `executeMaintenance` and `refreshMaintenance`, and `provider-maintenance.ts`. This turn's evidence is a native integration test and source comparison, not a new original-UI or original-runtime differential. No real installer, Provider request, or user settings modification ran.
- Remaining: the full Provider Registry and RuntimeHost application entry must instantiate this composition with their production state owners; settings UI, interactions, animations, and Windows runtime validation are not accepted as aligned. This composition does not create a replacement prototype or an application entry point.


### Native maintenance release-channel readers

- Added `internal/runtime/provider_maintenance_version.go` and `NativeProviderMaintenanceDiscoveryEffects`, binding the installation-source resolver to actual HTTP release readers and bounded system-package probes. OpenCode standalone now obtains a validated fixed installer target through this binding. Shared Claude channel reading retains the selected Provider home's settings.
- Preserved Pi's raw version, Homebrew cask/formula sources, npm release tags, OpenCode strict package-version validation, apt/dnf candidate extraction, and APK's unavailable version. HTTP status/network/body failures propagate; the existing discovery owner retains matching cached results on failure. JSON null remains a failure rather than erasing an existing release. Each fetch has a four-second deadline and follows at most twenty redirects; it does not inherit Go's ambient proxy settings.
- Original Electron runtime differential: 12 controlled-response cases matched request URL, returned version, and business error. Temporary `/tmp/hearth-version-source-reference.ts`, `.mjs`, `.json`; temporary Go comparison removed. Retained tests cover wrong-channel prevention, invalid installer versions, HTTP failure, fixed target reuse, and stalled response body cancellation. No live external version fetch or installer execution occurred.
- Still pending: full Registry/application composition, settings UI approval and animation, Windows live probes, broader HTTP encoding/error-text edge parity. This is implementation/runtime evidence, not full alignment. A fresh native UI inventory reported the Mac locked and automatic unlock unsuccessful; no visible app comparison was possible.


### Native maintenance installation-source resolution

- Ported `ProviderMaintenanceManager.resolveUpdateCommand` to `internal/runtime/provider_maintenance_source.go`. Discovery now uses the owned Provider environment, actual executable/symlink resolution, and bounded read-only package-manager probes. It does not execute updates.
- Preserved Codex standalone/Vite+/Bun/pnpm/npm/Homebrew precedence, explicit npm global prefixes, rejection of project-local and non-Node mise installations, and no updater for unknown Codex ownership. Homebrew must report the same installation prefix. Claude preserves the owned home's release channel and manual-only apt/dnf/apk updates. OpenCode and Pi retain their original update routes.
- Compared 15 isolated cases with the original TypeScript manager running under the original Electron binary in Node mode; all command projections matched. This is runtime logic evidence, not visible UI evidence. Retained regression scenarios protect installation ownership, manager precedence, Homebrew mismatch rejection, manual-only system packages, and Claude release-channel ownership.
- Remaining: concrete registry release reader (required by OpenCode standalone discovery), other latest-version readers, full Registry/application assembly, settings approval UI, and Windows live verification. No real package update or network installer ran.


### Actual installer stdin, output tails and exit lifecycle

Added `RunInstallerCommand` and `RunNativeProviderInstaller`, joining full bounded download, owned environment, stdin delivery and actual process execution. Installer streams retain the final UTF-16 units with incremental UTF-8 decoding instead of killing noisy installers. A poll/wake-pipe collector drains available output at parent exit, publishes that result, then continues draining inherited descendant pipes without waiting for EOF or prematurely closing them. Failed installation retains stderr and the original exit-code/-1 diagnostics. Ordinary command execution keeps its separate byte-limit behavior.

Five cases matched the original private installer method under the actual Electron binary: plain input, long BMP/supplementary tails, failed diagnostics and a gated background descendant. Retained race-tested real-process cases prove stdin delivery, Unicode tail budgets, timeout failure, parent-exit completion and continued descendant pipe usability. A real local HTTP-to-process test proves complete bytes reach cat unchanged and a failed download cannot start an interpreter. The test child timeout was adjusted to accommodate the Go race binary's exit delay; no product timeout changed. No real installer was executed.

Windows adapter, broader content encoding, the previously recorded lone-surrogate wire-preservation edge, production Registry assembly and native confirmation UI remain pending. Desktop recheck still reports the Mac locked; no UI acceptance is claimed.


### Installer download boundary

Added full-before-execution installer download with the original 30-second budget, twenty-redirect ceiling, HTTP status/null-body checks, declared-size and decoded-byte 2 MiB limits, gzip negotiation/decoding, cancellation and body closure. A failed or partial download never returns executable bytes. Ordinary empty HTTP 200 remains distinct from Fetch's null-body 204/205 behavior. Error text for network, truncation and abort paths follows the observed Electron fetch behavior.

Ten response scenarios matched the original private installer method running under the actual Electron Node mode against a local server; `/bin/cat` only echoed safe fixture bytes, never interpreted scripts. Two additional Electron fetch abort observations verified before/after-header error messages. Retained local-server tests cover declared/streamed/decompressed limits, truncation, timeout, redirect loops, complete gzip payloads and empty/null responses. Temporary differential tests were removed. Installer stdin/tail-output execution, broader content-encoding behavior, production assembly and UI confirmation remain pending; no real installer was downloaded or run.


### Actual maintenance command launch integration

Added native `providers.RunCommand` with spawn-specific PATH semantics, distinct from install discovery: quoted entries remain literal, empty entries use cwd, missing PATH uses the platform default, access failures may continue search, and relative traversal preserves symlink/parent semantics. Original command names remain in exit diagnostics. On this Mac, executable text without a shebang rejects with ENOEXEC rather than acquiring a shell fallback. `RunNativeProviderMaintenanceCommand` now joins the owned Runtime environment/home preparation to this actual executor, preserving override precedence and failure stdout/stderr.

Ten launch cases matched the actual original `execProviderCommand` bundled unchanged and run via the existing Electron binary in Node mode; no application window was opened. Cases include default/empty/quoted PATH, directories, permissions, relative executable text, symlink-parent traversal, missing binaries and nonzero exit. Retained tests verify owned lookup, no implicit shell interpretation and actual environment-bound command execution. Windows launching and non-macOS runtime proof remain pending, as do installer download/validation, complete production assembly and native confirmation UI. No installer was run; headless Electron process evidence does not establish UI parity.


### Selected native Provider process execution

Added POSIX `providers.RunSelectedCommand` for an already resolved absolute executable: literal argv, complete owned environment (empty never inherits), selected cwd, ignored stdin, independent stdout/stderr byte limits, offending-chunk discard, SIGTERM on output overflow/timeout, captured partial output and exit/signal diagnostics. Invalid UTF-8 decoding follows Buffer-style replacement, including incomplete sequences. This is the concrete selected-process layer, not a substitute for spawn/PATH/shebang/Windows shim resolution.

Retained real Go-child tests prove environment/argument/cwd ownership, nonzero-exit diagnostics, independent stream budgets, overflow failure, timeout signal and incomplete UTF-8 preservation. Six actual original `execProviderCommand` cases run under Bun against the same isolated Go fixture matched complete outputs and errors. The temporary differential test was removed. Windows execution remains explicitly unsupported; production maintenance runners, installer scripts and command-launch resolution still need integration. No installation/provider authentication was performed, and this does not establish UI or Electron-runtime acceptance.


### Selected Provider executable resolution

Corrected the existing native resolver against `resolveProviderExecutable`: strip one outer quote at each PATH-directory edge, preserve explicit empty PATHEXT versus absence, retain extensionless Windows fallback and extension spelling, use actual X_OK/F_OK access semantics, and continue after realpath failure. Windows discovery uses the original case-insensitive first-entry lookup. A selected searchable directory remains selected (the original behavior) instead of silently falling through to a different Provider installation.

Eleven actual original-source cases on this Mac matched resolved and real paths, including quoted/relative PATH, explicit paths, empty PATH segments, symlink fallback, denied execution and directory selection. Temporary differential test removed; retained ownership coverage prevents quoted PATH or selected-entry type from changing installations. The providers package also cross-compiled successfully for Windows amd64. Native Windows shim execution, actual command runners and real Windows runtime validation remain pending.


### Provider process environment and account-home preparation

Migrated the original public-environment allowlist, explicit source-name bindings (including absent-source deletion), override deletion/precedence, Runtime-relative home expansion, Claude HOME, Codex shared/shadow-home preparation and Pi's Terminal-only agent directory. Codex preparation keeps account auth local, shares only the original resource directories, accepts existing correct links, and rejects conflicting entries without overwriting them. Windows shadow-home junction creation remains explicitly unimplemented; other Windows environment semantics are source-derived and not live-verified.

Eight cases calling the original shared.ts under Bun now match both ordinary and Terminal environments using the actual captured source; direct providerBaseEnvironment fixture comparisons also match. The initial harness passed its pre-assignment source despite reference-runtime environment key normalization; correcting the harness to capture the actual source resolved that mismatch without changing production filtering. The temporary differential test was removed. This is source-runtime evidence, not Electron UI or Windows runtime proof. Retained race-tested domain cases prove ambient-secret exclusion, binding/deletion ownership, independent source maps, Terminal/Chat distinction, shared session visibility and preservation of local auth/conflicting files. Real maintenance execution/installer runners and production assembly are still pending; all filesystem verification used isolated temporary homes.


### Maintenance Registry lifecycle and RPC boundary

Added `ProviderMaintenanceService` matching Registry execution wrapping: counted maintaining leases, invalidation of prior probes on start, lease release and reconciliation on success/failure, install failure only on confirmed unavailable/uninstalled status, and success-only optional maintenance refresh. Added original prepare/execute RPC envelopes and native Client/Connection methods; prepare remains separate from confirmation, execute retains Main's 610-second deadline and is never automatically retried.

Extended the real Go-child/SQLite suite with controlled execution and probe readers: preview cannot execute, replay cannot repeat execution, failed installation still reconciles, a timeout-like probe result does not misreport installation failure, and confirmed absence does. A retained race-tested lifecycle scenario verifies an in-flight pre-maintenance probe cannot commit old readiness and final reconciliation owns the next committed result. Production Registry assembly, real runners/discovery, native confirmation UI and visual acceptance remain pending; these tests do not run actual installers.


### Maintenance confirmation execution control

Added `ProviderMaintenanceOperations.Execute`: atomic one-time record consumption, expiry and config fingerprint checks, original onStart ordering, update-source command fingerprint revalidation, per-package-manager execution serialization, script-versus-command dispatch, original command timeout/output-limit options, failure code/provider/retryability and success-only cache invalidation. Command environment now retains ordered raw JSON so ownership comparison does not lose original property order. Execution callbacks remain required; no real installer is called by this work.

The retained race-checked test exercises concurrent replay rejection, successful invalidation, configuration replacement, changed installation ownership, expiry, failure stderr precedence and failure replay rejection. Actual process/script runners, production composition, maintenance RPC/UI and real-world installer verification are still pending. Output truncation uses UTF-16 units; exact wire preservation of a lone surrogate split at the limit remains unverified (Go strings currently decode that boundary as replacement). This is execution-control implementation, not complete maintenance-flow parity.


### Maintenance preview preparation

Added strict prepare-input and preview/result contracts plus `ProviderMaintenanceOperations.Prepare`. It resolves only the original npm/Bun install methods or `update-official`, rejects missing/disabled instances and non-direct methods, captures a detached command/config fingerprint behind a UUID, and expires the record after 60 seconds. Public command preview quoting is shared with maintenance info. Eight original-manager install previews across all four Provider kinds matched after excluding generated UUID/timestamp fields; the temporary differential test was removed. Retained domain coverage rejects caller-command injection and unauthorized methods, preserves manual/disabled boundaries, and ensures discovery mutation cannot change the recorded preview.

Execute is not implemented yet: token consumption, execution-time config/install-source revalidation, package-manager serialization, process/script execution and result handling remain required. No installation was run; preview records are not yet wired to production RPC/UI or treated as complete approval-flow parity.


### Provider maintenance refresh ownership

Added `ProviderMaintenanceDiscovery` with per-instance ordered refreshes, a one-hour discovery TTL, forced refresh, matching config/version lookup, checking state, and invalidation. Source-discovery failures retain the old record; release-query failures retain only the matching old latest version while accepting the newly resolved source. Expired records remain visible during refresh. The Runtime-only command type retains install-source, ownership, environment and script metadata for subsequent preparation work; public methods use the original preview quoting and never expose these execution details. Committed command data is detached from discovery callbacks.

A retained race-checked domain scenario covers expired visible data during an in-flight refresh, source/release failures, checking cleanup, replacement-binary isolation, invalidation and producer mutation. Concrete package-manager discovery/network readers, prepare/execute tokens, production Registry composition and UI verification remain pending. No installer or update command was executed.


### Provider maintenance information ownership

Migrated maintenance-version extraction/comparison, the separate install-discovery config fingerprint, and `ProviderMaintenanceInfoProjection` from `ProviderMaintenanceManager.info/currentDiscovery`. Matching discovery supplies update methods/version; changed execution configuration or normalized installed version invalidates that display; missing installation offers the original npm/Bun install choices. Checking remains owned by the discovery task, and cache expiry remains a refresh concern rather than hiding status. These choices describe available tools; no Node.js runtime was bundled or installer executed.

A temporary differential harness called the actual original manager for 42 current/latest-version pairs and compared complete info plus fingerprints (including ordered numeric environment keys); all matched and the temporary test was removed. The retained domain test prevents replacement executables/versions from inheriting maintenance actions and protects discovery data from consumer mutation. Actual install-source discovery, release fetches, refresh task ownership, one-time prepare/execute approval and UI integration remain pending. This is not a completed maintenance workflow.


### Provider list contracts and native client

Added the original `provider.list` empty-object request parser, all-or-error settings-array response parser, and typed Client/Connection `ListProviders` methods with the existing 30-second RPC deadline. Extended the existing real Runtime-child suite to read persisted SQLite configs through `ProviderSettingsList`, preserving default/custom ordering, disabled snapshot/Terminal state and source-name environment bindings across the process boundary; null request rejection is exercised. The fixture uses disabled instances and controlled maintenance metadata, not live adapter or maintenance discovery. Production Registry/host composition and settings UI remain pending; no full Provider-list or visual acceptance is claimed.


### Provider list order and captured-state projection

Added `OrderedProviderConfigs` and `ProviderSettingsList`, following original `orderedConfigs`/`listSettings`: default instances precede custom instances, then Provider kind and stable locale-aware display-name ordering; the captured state feeds the previously migrated settings-entry projection. A differential run calling the actual original registry method compared 22 names/instances including case, accents, canonical equivalents, CJK and emoji. Go x/text collation failed this comparison and was removed; macOS system ICU passed the same fixture. The retained domain test proves default account priority for initial model selection and stable ownership for equivalent names. ICU handles are per call, with the shared dynamic library loaded once, without Node.js.

This is still implementation in progress: runtime locale capture, complete registry/list RPC composition, other-platform ICU integration, exhaustive Unicode/version equivalence and UI acceptance remain pending. Non-macOS ordering explicitly reports unsupported rather than silently changing ordering. Vendor regeneration reapplies the existing MyGo font-family patch.


### Provider settings entry projection

`ProviderSettingsEntryProjection` follows `ProviderRegistry.listSettings` for each instance: disabled entries hide snapshots and cannot launch Terminal, but maintenance still receives the stored version; missing enabled snapshots use the owning adapter's checking callback without granting readiness. Safe config projection and validated detached outputs preserve the Runtime/UI boundary. A retained domain test covers disabled maintenance, authentication Terminal readiness, synthetic checking, foreign instance ownership and consumer mutation. Registry ordering, maintenance discovery, list RPC composition and Settings UI remain pending; this is not complete settings-list delivery. The Mac was checked again and remains locked, so no new visual or interaction acceptance is claimed.


Provider settings entries, maintenance metadata and provider.changed now have complete native contracts. The migrated Runtime event union accepts this fully validated payload, and committed probe publication includes snapshot, Terminal readiness, application settings and supplied maintenance data. Twelve original contract cases matched; event-bus tests preserve watermark and producer-data isolation. Maintenance computation and complete registry publication scheduling remain pending.

Provider application settings get/update now have validated request envelopes, Runtime service dispatch and typed Client/Connection APIs with validated responses. A real child-process/SQLite round trip preserves edits across restart, propagates model/hook errors, rejects plugin-policy bypass and supports explicit model clearing. Provider/Agent side effects in this test are controlled; production host composition and Settings UI remain pending.

Provider settings now have an explicit UI config DTO and strict decoder, plus a detached projection using original Terminal defaults and ordered environment binding names. Twelve actual original projection/fingerprint cases matched; resolved environment values never enter the projection. Native app access was rechecked and the Mac remained locked, so visual reference acceptance is still unavailable. Settings RPC/UI and registry update orchestration remain pending.

Provider settings patch parsing/merge now preserves omitted versus cleared paths, provider-specific field restrictions, duplicate environment-target rejection, Claude flag validation and separate Terminal argument defaults/explicit-empty choices. Forty original updateSettings cases matched the config captured at its persistence boundary or its runtime error. Safe UI config projection and adapter replacement lifecycle remain pending.

Provider config SQLite operations now preserve original upsert/default-insert/list/delete behavior with native schema validation at writes. Defaults never overwrite user config; edits retain caches for fingerprint-gated recovery; authoritative config corruption raises a read error rather than being skipped. Reopen and config-to-fingerprint-to-cache tests pass. Registry deletion lifecycle/account cleanup and visible Provider settings remain pending.

Provider instance config validation and model-catalog fingerprints now preserve original defaults, optional fields, terminal argument restrictions, environment binding order and JSON.stringify hash input. Twelve original config/fingerprint cases matched, including Unicode/numeric keys and Zod record handling. Fingerprints read binding names only, never resolved environment secrets. Full config storage/patch/registry wiring remains pending.

Admitted probe commits now compose model reconciliation, durable catalog writes, in-memory settlement/verification, full snapshot caching and missing initial preferences in the original order. Real probe-task/SQLite integration verifies configured-order initial selection and preservation of explicit user choices. Publication data is returned only after all writes succeed; a full-cache write failure preserves the original earlier memory/catalog mutations without continuing preference initialization. Full ProviderRegistry configuration/account/event composition remains pending.

Provider probe task ownership now coalesces identical adapter probes, bounds execution with the original 10-second default, detaches canceled waiters, suppresses probes during maintenance and admits commits only for the current authoritative adapter and both generations. Replacement invalidates old tasks, including non-cooperative late completions. Required snapshot/commit callbacks preserve the integration boundary; complete registry persistence/event composition remains pending.

Probe snapshot reconciliation now preserves original discovered-model normalization, stale-cache fallback and OpenCode ready-empty exception. Failure snapshots preserve previously verified installation/version facts. Twenty-four actual original runProbe scenarios matched the reconciled snapshot and discovered catalog output. These functions still require authoritative adapter/account/generation admission and ordered persistence/publication from the forthcoming probe coordinator.

Provider model catalogs and full snapshot caches now use the original SQLite tables and validated cache contracts. Matching full snapshots hydrate before model-only catalogs; current display names replace cached labels and hydrated status is checking, never ready. Corrupt cache content is ignored without rewriting it, configuration fingerprints gate reuse, and Provider deletion cascades cache ownership. Live probe admission and registry composition remain pending.

ProviderSnapshot now preserves the full original snapshot/auth/capability contract, with distinct feature vocabularies for Codex, Claude, OpenCode and Pi. Selection readiness uses this full snapshot type rather than a reduced duplicate. Thirty actual original Zod cases matched. Probe lifecycle and durable snapshot cache integration remain pending.

Provider model schema normalization now preserves optional metadata presence, schema defaults and first-valid-ID discovery ordering. Existing Codex model construction was adapted to lossless optional fields. Nineteen original Zod model cases matched, and catalog-to-selection regression coverage rejects invalid/duplicate discovery poisoning. Full probe result admission and snapshot schema/cache wiring remain pending.

Provider selection predicates now distinguish known cached models from current-generation operational proof, preserve effort checks and normalization, and delay initial preference selection until earlier enabled Providers settle. Terminal authentication readiness remains separate from Chat readiness. Twenty-four actual original ProviderRegistry state combinations matched. The settings service integration test now uses the migrated catalog predicate; production registry snapshot/generation ownership and config ordering remain pending.

Core model-option normalization and fast-mode toggling now preserve original effort fallback, legacy fast-to-priority migration, unsupported-tier removal, adaptive-reasoning/variant capability checks and unrelated options without changing Provider/model identity. Ninety actual original combinations matched for both normalization and toggling. Runtime catalog ownership/verified adapter generations and Composer picker integration remain pending.

Provider application settings patches now distinguish omitted values from explicit null model clears, reject plugin-policy bypass fields, and retain the original prompt trimming. The settings service validates requested model availability, saves before managed-hook changes, suspends Terminal tracking only after successful hook disable, and preserves the original post-save failure boundary. Concrete Provider/agent owners and RPC dispatch remain pending.

Provider application settings now have the original full document schema/defaults and SQLite singleton read/write behavior, including model options, optional disabled-plugin IDs, disabled skills, custom commit instructions and retired-default migration. Fourteen original Zod cases matched. Plugin preference composition, application-settings patch/RPC handling and Settings UI remain pending.

Local plugin settings now own a desktop UUID/revision and serialize enable/disable mutations through required preference IO and change callbacks. Successful saves precede revision publication; failures do not publish completion. Incoming remote policies remain separate. Full Provider application settings persistence, Runtime event dispatch and remote sync composition are still pending. The native-app tool rechecked the Mac lock this turn and automatic unlock failed, so visible reference acceptance remains unavailable.

Chat resource contracts now preserve skill/command/agent discrimination and optional resource metadata. Bundled plugin resource discovery preserves canonical invocation/component identity and filters by the current desktop policy. Nineteen original Zod cases and the actual original bundled resource list match native output. Composer/Provider discovery composition and visible command menu acceptance remain pending.

The default native plugin catalog now embeds an ordered archive generated directly from the original Runtime bundle selection. A build-time Bun generator supports stale-archive checking; native catalog/resource access needs no JavaScript runtime. Packaging coverage exercises the embedded catalog through advertised skill lookup, expansion and materialization. Production Provider/settings composition remains pending.

Plugin resources now materialize into content-addressed host-local snapshots with exclusive file creation and existing-content verification. The actual bundled plugin produces the same directory digest and file bytes as the original PluginRegistry. Upgrades retain old session paths; externally modified resources are rejected without rewriting them. Packaged resource generation and Provider wiring remain pending.

Explicit plugin invocation recognition and prompt expansion now follow the original Chat resource/PluginRegistry paths. 176 original TypeScript differential cases matched after correcting Unicode line-terminator handling. Expansion uses only the original user prompt, validates stable component ownership and rechecks current desktop policy. Provider/Chat queue integration and plugin UI remain pending.

Bundled plugin catalog construction now validates manifests/resources and preserves stable plugin/component identities, source order and current per-owner enablement. Actual original bundled files produce matching list/detail output. Resource embedding, immutable materialization and Settings integration remain pending.

Plugin policy application now preserves per-desktop revisions, invocation ownership, asynchronous context isolation and fail-closed restored work. Request scoping and plugins.sync are implemented without writing shared remote preferences. Full bundled-plugin registry/resources/materialization and Provider/Chat queue wiring remain pending.

A production Relay codec now validates the migrated Workspace update, plugin sync and three Relay lifecycle method contracts, including optional execution host and desktop-owned plugin policy. Remote rename integration now uses this codec instead of its fixture. Twenty original Zod policy cases match; invalid policy/unported methods are rejected before sending. Remaining method/event contracts and production host composition are incomplete.

Remote Workspace rename now routes through the composed Relay client with original request identity, 120-second host timeout, explicit-host ownership checks and build-compatibility gating. Host-confirmed results update the local display-name mirror and recover prior Workspace errors. Framed Relay/SQLite integration passes; production Relay lookup/codecs, real SSH and rename UI remain incomplete.

Workspace rename now has a trimmed/bounded contract, typed native client, display-name storage update and Runtime service with required remote routing and shared Project serialization. Ownership tests verify name-only mutation, invalid input rejection, remote failure propagation and queue isolation. Production router wiring and rename UI acceptance remain pending.

Remote Project/Workspace projection now composes binding metadata, first-host repository facts, hidden-directory filtering and Workspace synchronization in one nested-savepoint transaction. Three SQLite ownership scenarios verify user metadata preservation and full rollback. Navigation/script refreshes and the live Relay router remain outside this storage implementation and are still pending.

Workspace reconciliation now applies the original binding-scoped transaction: path-based updates retain existing IDs/display names/history; missing entries become unavailable only on that host; insertion failures roll back the whole sync. Path lookup is host-scoped with a local-only default. Remote synchronization orchestration and visual acceptance remain unfinished.

Project host binding storage and Workspace execution ownership are now ported: immutable host/Project identity, metadata updates, guarded unbind, exact owner lookup and local-execution rejection for SSH Workspaces even when unavailable. Real SQLite ownership scenarios are verified; individual filesystem/Git/process services still need these guards wired into their full migrated call chains.

Remote event cursors and user-hidden remote directory records now persist through real SQLite reopen, retain profile/binding ownership and cascade on owner deletion. Error-returning Relay observers prevent ACK after failed persistence. A framed-channel/SQLite/reconnect scenario verifies durable resume. Full remote Workspace restoration remains pending; the Mac was rechecked and is still locked.

The Relay client now composes liveness, request ownership and cursor replay. Controlled framed-channel scenarios verify duplicate suppression/ACK, journal gaps, incarnation changes, foreign-event rejection and response delivery. A real-time heartbeat expiration exercise also passed. Complete event/method coverage, installer/Workspace composition and visible parity remain pending.

Relay request ownership now preserves per-operation receipts on cancellation, timeout and channel loss, rejects duplicate IDs and the 129th pending request, validates responses and retains remote error details. Controlled framed-channel tests pass. Complete method codecs, event replay and production Workspace integration remain pending; no automatic request retry was added.

Relay channel liveness now implements handshake/unavailable handling, health-probe nonce ownership, heartbeats, bounded asynchronous writes and terminal failure cleanup. Controlled duplex tests verify health timeout preservation, unmatched pong rejection, handshake/truncation failure and backpressure. Remote request ownership, event replay and Workspace restoration are not yet integrated.

Remote Relay framing and handshake/control/status contracts are now ported. Eighteen original TypeScript frame/binary cases match; retained tests cover fragmented/coalesced reads, binary integrity, poisoned channels and truncation. Relay RPC, health/replay and remote Workspace restoration are still pending; framing alone does not establish a restored connection.

SSH connection RPCs now have validated contracts, a Runtime service and typed native clients. Connect preserves the original 15-minute deadline and waits for remote Workspace attachment; process-boundary tests cover connection reuse, disconnect/reconnect generations and attachment-error propagation. The production remote Workspace owner and transport-selection factory remain unfinished.

The SSH connection manager now owns shared attempts, generations, prompt scopes, lazy OpenSSH probes, disconnect/removal guards and shutdown. Controlled race scenarios cover abandoned RPC waits, late connector results, failed probes and operation-prompt cleanup. The transport-selection factory and production Runtime composition remain pending. The Mac was rechecked and remains locked, preventing visible reference verification.

OpenSSH transport now launches owned children with the native askpass bridge, duplex pipes, half-close, exit-aware EOF, credential invalidation, diagnostic errors and terminal close. Actual local OpenSSH success/failure process scenarios pass without remote connections. Connection-manager composition, real authentication/forwarding and visible parity remain pending.

OpenSSH channel launch policy and per-transport credential caching are ported from `ssh-transport.ts`. Real local `ssh -G` verifies trust policy for exec and forwarding without a network connection. These foundations are not yet composed into the process/channel lifecycle.

A Go askpass executable and per-child loopback authentication server now implement the original protocol without Node or shell helpers. Six actual native/original helper executions and controlled socket/ownership tests pass. OpenSSH launch/channel integration, packaging and visible authentication remain pending.


The original wire-key trust store is now ported, with bounded reads, hashed private confirmations and strict changed/revoked-key failures. Fifty-six original evaluations and hashed-file compatibility pass. Connection-manager/transport composition and visible trust confirmation remain pending.


All seven SSH target RPCs now have contracts, typed native clients and guarded host dispatch. SQLite tests verify removal rollback, Browser-owner cleanup ordering and mutation/import rejection. Real lifecycle managers, process-boundary target scenarios and visible Settings composition are still pending; no permissive guard fallback was introduced.


Native character classes and Unicode/case semantics now pass 247 additional actual Node patterns plus 58 rerun group patterns. `NewSSHConfigDiscovery` binds the native matcher, and the filesystem-to-SQLite Include/import/reimport flow is verified. Remaining glob/platform edge cases, SSH runtime orchestration and actual Settings UI acceptance remain open.


Native negative glob groups now match 249 actual Node filesystem patterns, including suffix-aware exclusion and nested negation behavior. The default discovery dependency remains unbound pending remaining class/Unicode/path/platform cases; full SSH and UI acceptance are still open.


Positive native glob groups now cover nested/empty/repeated alternatives and explicit hidden names, matching 26 actual Node patterns. A differential UTF-16 wildcard mismatch was corrected. Negative groups and remaining matcher/platform cases still prevent default config-discovery acceptance.


Native Include glob traversal and brace expansion now match 33 actual Node filesystem cases. Differential testing corrected wildcard symlink traversal. Extended groups and additional matcher/platform cases remain pending, so this is not yet the default config-discovery binding.


Bounded SSH Include reading and manager discovery/import entry points are implemented, with four actual original graph comparisons and no-partial-import tests. Native Node-compatible glob expansion remains a mandatory unbound dependency; basic fixture matching is not substituted for production support. SSH transport and visible workflows remain unfinished.


Named-host discovery over expanded configuration, search/count contracts and explicit import mutation rules are ported. Twenty-four original discovery/search comparisons pass, and retained tests preserve existing profile identity and omitted settings during reimport. Filesystem Include/glob expansion and complete manager/UI wiring remain pending.


Effective OpenSSH configuration, argument construction and Runtime-only managed identity resolution are now implemented. Nineteen original parser/argv/resolver comparisons pass, including real macOS `ssh -G` on an isolated manual target without connecting. Config discovery/import, actual transport and visible SSH workflows remain pending.


Complete SSH profile field/create/update contracts and durable SQLite profile operations are ported, with binding-aware manager mutations and non-destructive validation. All 175 original schema comparisons pass. Config discovery/import/resolution, managed identities, outer lifecycle guards and actual Settings integration remain pending.


Runtime SSH prompt ownership now implements the original scope/generation lifecycle, limit, timeout, answer and cancellation rules, with formal prompt RPC handlers. Original manager scenarios and real Go process-boundary authentication tests pass. Actual SSH transport/connection orchestration and visible authentication UI remain pending; the latest live reference check still reports a locked Mac.


The persistent SSH authentication controller now preserves pending-query/live-event merging, explicit-operation priority, requesting-window host resolution and per-prompt secret/error/busy ownership. Typed prompt RPCs and replacement-safe event subscriptions are connected to the native Runtime client. The actual Dialog and SSH Runtime transport remain pending; no visual alignment is claimed.


SSH workspace state, all five SSH event contracts and uncertain-outcome retry classification now have native counterparts. Twenty-five actual original schema comparisons and ownership tests pass. Authentication UI, transport, operation execution and workspace integration remain pending; this is state/contract migration, not complete SSH acceptance.


The workspace restore closure is now an async native controller with the original Provider → session read → optional Browser upgrade persistence → guarded state acceptance → Chat hydration order. Controlled race/failure tests pass at each await boundary. Initial loading, SSH paint deferral, concrete Provider/Chat effects and visible UI remain pending; the latest CUA check still reports a locked Mac.


Session get/update and dirty-draft RPCs now connect the native client to SessionSnapshotStore with complete validation and retired-Terminal reconciliation. Browser window-open placeholder preparation is ported. Real SQLite replacement tests use formal application-session RPCs; Terminal lifecycle orchestration, Browser launch and full async restoration remain pending.


Project-list mutations now atomically reconcile selection, prune removed Workspace sessions and invalidate stale restoration generations while preserving live drafts/offline workspaces. Guarded restoration acceptance and detached navigation snapshots are implemented. The async initialization/selection controller and Provider/SSH/hydration effects are still pending; no native workbench acceptance is implied.


The `project.list` RPC and typed native client now use the complete project contract. Project refresh/mutation version merging and offline-safe navigation reconciliation have Go counterparts; eight original merge executions and race/ownership tests pass. Full async Store initialization, refreshAll orchestration, workspace-session pruning/restore generations and actual UI binding remain pending.


Project/Workspace list contracts and original SQLite list queries are now ported, including local/SSH binding metadata, icons, ordering and nullable labels. Thirteen original RuntimeStorage comparisons and ownership tests passed. Original Sidebar sibling/order/scope derivation now uses these structures. Project mutations, application store/RPC wiring and the actual Sidebar UI remain pending.


macOS now has real-process verification for session flush → SIGTERM → reaped exit → replacement readiness → persisted navigation read, using a fixture with actual SQLite and exclusive data-root ownership. A separate three-process test verified cleanup after a descendant was reparented. `CaptureRestartChild` supplies the concrete macOS/Linux signal/exit binding. Production entry, full subsystem teardown and Windows graceful termination are still pending; this is not full application restart acceptance.


OS process sampling now lives in `internal/runtime/processes`, with original Unix/Windows/Linux formats and bounded host reads. Twenty original parser comparisons passed, and the macOS system identity/force path successfully terminated an isolated Go test child. Linux/Windows sampler code cross-compiles but is not target-OS verified. Real descendant cleanup and production restart integration remain open.


The captured/fresh process-tree ownership algorithm now exists in `runtimeclient/process_tree.go`, including PID reuse, duplicate samples, arbitrary-precision creation counters, reparented descendants and signal-error handling. Controlled ownership tests and the original three non-process tests passed. OS samplers and actual platform termination remain unbound and unverified.


The manual restart algorithm and resource-management coalescing now follow `main/runtime-restart.ts` in `runtimeclient/restart.go` and `management.go`. Ownership/failure/cancellation tests and the original four Bun restart scenarios pass. These are lifecycle logic implementations, not production restart completion: process-tree identity checks, OS termination, automatic recovery and actual application wiring remain pending.


`runtimeclient/connection.go` now binds the Sidebar controller API across explicitly ready child replacements, with original availability/RPC deadlines, restart notification and stale-child guards. Real process tests cover replacement and subscription ownership. Production launch/readiness, automatic/manual restart, process-tree teardown and actual UI startup remain pending. The latest CUA check still reports macOS locked; no new visual acceptance evidence was obtained.


Runtime event ordering and the Sidebar host service now have Go implementations in `internal/runtime/event_bus.go` and `sidebar_service.go`, including nested publication ordering, independent queues and committed-state invalidation. Original TypeScript event traces and real SQLite commit-visibility tests passed. At that step only the Sidebar event contract was migrated; SSH event contracts were added in the subsequent unit above. Server/client event framing and typed Sidebar methods are now implemented and tested with a real SQLite child process; production supervisor/controller binding and remaining event payloads are still pending.


The approved full-fidelity migration is active. See [the source-by-source parity inventory](native-parity.md) for current native counterparts, exported surfaces and acceptance boundaries. The inventory supersedes historical prototype progress below.

Development must repeatedly run the original Electron scene while implementing each component/page, not merely inspect source or compare at the end. Match window size, display scale, theme, font, locale and equivalent data. Verify static visuals, interaction, and animation separately; unresolved differences remain open.

The new `internal/design` token layer and `internal/ui` components under `apps/desktop-native` are being implemented against original sources. The only new visible executable is an explicitly named, opt-in component inspection tool. There is still no production native application entry and no simplified business workflow has been reinstated.

Workspace placement rules now have Go counterparts in repository-root `internal/core/workspace*.go`, with typed resource payloads and complete session parsing in `internal/contracts/workspace*.go`. Original live split/preview behavior and 44 TypeScript/Go snapshot comparisons provide bounded evidence. Guarded asynchronous close, store/persistence and native workbench integration remain pending; these foundations must not be exposed as a completed application workflow.

File/Diff/Terminal schema parsing and resource normalization exist in `internal/contracts/resource_schema.go` and `internal/core/workspace_resources.go`. The full-session parser and normalization now follow the original ordering: schema parsing first strips read-only Diff recovery fields; only surviving writable Diff drafts migrate to File tabs. A further 2,092 source-schema/normalization comparisons cover complete sessions, legacy preferences/history and URL inputs. Persistence and real startup recovery remain unfinished dependencies; source comparison does not establish end-to-end recovery acceptance.

The original Runtime SessionSnapshotStore now has a Go counterpart in `internal/runtime/session_store.go`, including application navigation, Chat binding/index ownership, write coalescing, adoption/removal, recovery inventory and Git ref remapping. A 57-operation source comparison and retained ownership/failure/concurrency tests provide bounded evidence.

`internal/runtime/sqlite_storage.go` now provides real snapshot persistence and atomic empty-Chat pruning on the original schema. Fresh-schema generation, 33 original-runtime database operations and bidirectional original/native file interoperability were verified. Historical version 1–24 data transforms, older navigation/additive schema repair, other business transactions, the turn-diff database, UI store and shutdown integration remain unfinished. Existing databases requiring those migrations must not be marked upgraded until their actual transformations are implemented and verified.

Sidebar preference persistence now follows the original SidebarStorage through `internal/runtime/sqlite_sidebar.go`; 31 source-operation comparisons and real database ownership/reopen tests passed. Renderer request generations, native drag/menu/layout/animation and event wiring remain pending. The attempted live reference in this unit was blocked by a locked Mac, so it contributes no UI acceptance evidence; the created reference process was stopped afterward.

The SidebarPreferences async state core is now implemented in `apps/desktop-native/internal/app/sidebar_preferences.go`, with 24 original refresh/mutate interleaving comparisons and retained stale-response/commit-ownership tests. This advances request-generation parity; event/RPC subscriptions, native UI and project/language lifecycle binding are still pending. Component state proof does not replace live layout, interaction or animation verification.

The SidebarPreferences controller now executes the original asynchronous API flow through a narrow injected interface, with UI-dispatched completion, event disposal, remount generations and post-commit refresh. The existing ownership suite covers writes across unmount and restart refresh. This is controller integration only: production supervisor/controller binding and the actual Sidebar view remain pending; no visual acceptance is implied.

## Current cleanup status (2026-11-07)

The user rejected the prototype UI and simplified business workflows. Those
implementations have been deleted, not moved behind feature flags or retained as
an alternative application. The historical implementation notes below describe
removed experiments and are not current delivery or acceptance evidence.

### Removed

- All native Chat, settings, workbench, file, Git and Terminal UI.
- The temporary native AppStore, its application workflows and dependent tests.
- The native application entry, standalone Runtime application entry, development
  bundle script and asset-packaging command. There is currently no launchable
  native desktop application in this checkout.
- The independent `native_*` SQLite schema and repositories, Chat execution
  Manager, recovery/history projections, attachment upload and product RPC routing.
- Simplified Project/Workspace, file editing, Git and PTY business workflows,
  their temporary DTOs, dependent tests and the PTY dependency.
- The prototype-specific localization overlay and restricted Composer resolver.
- The automatic draft-flush quit policy: the original explicit close-confirmation
  behavior must be ported instead of treating automatic flush as parity.

### Retained as reusable foundations, not completed business features

| Code | Retained purpose | Acceptance boundary |
| --- | --- | --- |
| `internal/runtime/server.go` | Bounded JSONL framing, request correlation and cancellation | Caller supplies handlers; no product RPCs are registered |
| `apps/desktop-native/internal/runtimeclient` | Child supervision and correlated requests | No application launch or business orchestration |
| `internal/runtime/ownership` | Exclusive data-root ownership | Does not select or migrate production storage |
| `internal/runtime/directory.go` | Absolute host-directory resolution | No project creation, directory browser or workspace management |
| `internal/runtime/providers/codex` | App-server transport, protocol events, root-turn ownership and request responses | Not a complete Hearth Provider adapter; must be integrated against original behavior |
| `internal/runtime/providers` helpers | CLI resolution, Pi installation inspection and configuration fingerprints | No default-only Provider Registry or native history binding |
| `apps/runtime/cmd/*-probe` | Explicit protocol/discovery diagnostics | Not application entry points; not run automatically |
| `internal/core/unicode.go` | UTF-8/UTF-16 boundaries for legacy reference offsets | Does not validate or submit Composer documents |
| `internal/contracts` | Only DTOs used by retained transport and Provider protocol code | Not the full migrated product contract |
| `apps/desktop-native/internal/i18n` | Typed generation from original five language catalogs | No prototype-only text or claim of complete localized UI |
| `apps/desktop-native/internal/app/language.go` | Explicit/system language selection | No settings UI or preference persistence |

`apps/desktop` and `packages/ui` remain the authoritative implementation. Existing
Electron files and user databases are unchanged. Previously built applications in
`/tmp` are obsolete binaries; they do not reflect the cleaned source tree.

### Cleanup verification

- Removed 114 prototype source, test, script and overlay files.
- Regenerated 2,213 typed messages for five locales from the original catalogs.
- `go test -race ./...`, `go build ./...` and `bun run typecheck` passed after cleanup.
- No native windows, Provider sessions or live network probes were started.
- Tracked Electron/shared-package files have no diff; test data was not removed.

### Requirement for subsequent implementation

Each original page and each component under `packages/ui/src/components` needs
an explicit native counterpart, preserving variants, states, interactions,
animations, localization and accessibility. MyGo default controls are building
blocks, not accepted substitutes for the original components. Business acceptance
must trace original entry points, state ownership, persistence and error/lifecycle
paths. Passing tests for a newly invented flow is not proof of equivalence.

Keep the following delivery checklist unchecked until original behavior and UI
have actually been implemented and verified. Historical test results below must
not be used to claim the deleted features still exist.

## Verification ledger

- [ ] Native application shell and production data isolation
- [ ] Shared AppStore, stale-result rejection, subscriptions, and draft ownership
- [ ] Go Contracts, Runtime transport, SQLite import and recovery
- [ ] Go Git, files, watchers, PTY, SSH, and remote Relay
- [ ] Claude, Codex, OpenCode, and Pi full protocol behavior and live sessions
- [ ] Composer parity, system IME, attachments, queue, stop, and recovery
- [ ] Timeline, tools, approvals, settings, and provider configuration
- [ ] Editor, Diff, Terminal, Notebook, PDF, Markdown, math, Mermaid, Simulator
- [ ] CEF integration, annotation parity, sandbox, and real SSH loopback routing
- [ ] SVG paths, animation interruption, reduced motion, and idle rendering
- [ ] Five language catalogs, typed translations, menus, errors, and formatting
- [ ] Old database, preferences, drafts, browser profile import and rollback
- [ ] macOS arm64/x64, Windows x64, Linux x64/arm64 packaging and runtime checks
- [ ] Signing, notarization, Electron-to-native upgrade and subsequent updates
- [ ] Final default-entry switch and obsolete implementation cleanup

## Historical implementation notes (superseded by cleanup)

The Go module pins MyGo to the researched upstream commit. The native command
supervises a sibling Go Runtime. Runtime implements directory resolve/list and
project add/list using the existing request/response envelopes. Project opening
supports detection, explicit folder mode, Git initialization, and linked worktree
discovery. Ordinary folders require explicit confirmation before initialization.
Unsupported methods and remote hosts are rejected explicitly.

Project and Workspace records are saved atomically in `native-projects.sqlite`
under `~/.hearth-native-dev` by default; both commands accept `-data-root`.
This isolated database does not claim compatibility with legacy schema version 25.
The legacy importer and production data-root selection remain outstanding.
Existing IDs survive reopening and restart. Worktree paths are NUL-framed, main
identity comes from Git's first worktree record, and unique path ownership prevents
transferring a workspace into a different Project. Missing retained records become
unavailable rather than being deleted. Work-root exclusion, legacy retained-root
recovery, project icons, host bindings, and full refresh/event behavior are not yet
ported.

One process-wide Store owns projects and active workspace selection. Background
results enter through MyGo's main-thread dispatcher, disposed stores reject late
results, and each window owns an unsubscribe callback. Project mutations are
serialized. Fine-grained selectors, frame-batched notifications,
persisted selection, Runtime events, and detached windows remain outstanding.

Non-window verification covers real-process request correlation and shutdown,
SQLite restart identity, symlink deduplication, linked-worktree ownership,
transaction rollback on conflicting ownership, and disposed-store results.
`go test -race ./...` and both Go binary builds pass. A built Runtime subprocess
also passed project add/list and restart recovery against a temporary data root.
The language resolver ports explicit preference and system matching rules. Native
catalog generation and application locale wiring are now implemented; full Settings
integration, regional formatting, and localized structured Runtime errors remain.

Build both commands into the same output directory, or pass the Runtime binary
path with `go run ./apps/desktop-native/cmd/hearth -runtime /path/to/hearth-runtime`.
Run non-window checks with `go test -race ./...`.

Next integration work includes project refresh/events, draft ownership, and the
native workbench. The current project-opening UI is development feedback, not
the final workbench layout. Full visual comparison remains outstanding.

## Composer draft implementation

The Go document model now carries text, contexts, image/file metadata, semantic
Skill and context ranges, source Plan identity, native command, interaction
answers, and Browser annotation metadata. Browser selection JSON is retained
without interpreting its geometry until the CEF annotation contract is ported.
UTF-16/UTF-8 conversion rejects split surrogate pairs and invalid byte boundaries.

The shared Store owns drafts independently of views. Runtime snapshots cannot
overwrite dirty local input. Each save captures both the edit generation and a
unique attempt ID; A-to-B-to-A edits remain dirty until their own save completes,
and duplicate callbacks cannot acknowledge a later retry. Conflict errors retain
local content. Detached copies prevent view mutations from changing attachment
ownership or a pending save.

SQLite now has an isolated native draft repository with Workspace foreign-key
ownership and atomic revision compare-and-swap across connections. Chat tab creation now establishes the Thread, draft, and tab placement in one
transaction. The repository backs `chat.draft.update` and is the only persisted
draft source; Chat snapshots project its current revision. Remaining lifecycle
operations must use that same source of truth. Submission backups, failed-message restoration markers, attachment
authorization, autosave scheduling, quit-time flushing/confirmation, and the native
Composer editor are still required before claiming end-to-end draft recovery.

`go test -race ./...` passes with scenarios for cross-connection revision conflict,
restart recovery of annotations/attachments, Unicode context selection, in-flight
edits, failed-attempt callbacks, and mutable snapshot ownership. These checks do
not prove real IME behavior or visible Composer parity.

## Chat RPC integration

Implemented `workspaceSession.get`, `chat.tab.create`, `chat.thread.get`, and
`chat.draft.update`. Tab creation is idempotent for a repeated identity in the
same Workspace. A target group must belong to that Workspace. Unknown Provider
configuration and failed-submission recovery are explicitly rejected while their
services remain unported. Creating a new preview currently pins the previous
preview; the complete replacement policy still needs migration.

The Store now restores Workspace sessions and their drafts, creates Chat tabs,
and flushes through the actual Runtime interface. A flush drains edits made while
saving before reporting success; closing the Store fails outstanding flush
waiters. The development UI now connects Chat creation/restoration, plain-text editing,
500 ms trailing autosave, and application/window close interception. These native
window paths have compiled but have not yet been exercised visibly. Chat Thread metadata currently uses a JSON map to preserve the legacy
shape while the remaining lifecycle fields are ported; a complete typed contract
and event sequence must replace this provisional representation.

A built Runtime passed project creation, Workspace session loading, Chat creation,
and draft updates over JSONL. Its actual responses passed the existing TypeScript
`WorkspaceSessionSchema`, `ChatTabCreateResultSchema`, and
`ChatThreadSnapshotSchema`. Tests cover tab retry identity, foreign-group rejection,
restart restoration, and flushing edits entered during an in-flight save.

## Native draft editing and shutdown wiring

The development window now opens/restores Chat sessions, creates Chats, switches
shared Chat focus, and edits plain text through a MyGo TextArea. It retains a
stable editor binding per Thread. Semantic reference/Skill documents are currently
read-only in this integration surface until rich edit transforms are connected;
this is not the final Composer and does not satisfy UI/interaction parity.
Chat focus changes are shared in memory but still need persisted activation.

Autosave is Store-owned with a 500 ms trailing timer; view unsubscription does not
cancel it. A flush barrier drains every dirty Thread and rechecks for edits made
in other Chats during persistence. Both window close and application quit veto
shutdown until the barrier succeeds. Save failure keeps Runtime alive and shows
an error; a later close retries. Validation failures that leave text only in a
native editor also prevent closing. Discard/export recovery and complete rich
Composer validation still need implementation.

Non-window tests prove save-failure shutdown veto, success-only close retry, and
autosave after view unsubscription. Go race tests and the native executable build
pass. Visible-window close behavior, keyboard shortcuts, system IME composition,
and visual fidelity remain unverified.

## Native localization implementation

`go generate ./apps/desktop-native/internal/i18n` reads the five existing product
JSON catalogs and the small native development catalog additions. A Go generator
flattens nested keys/arrays, converts interpolation and plural suffixes to ICU,
escapes literal punctuation, validates messages and translated argument names,
and writes embedded MyGo catalogs plus 2,225 typed Go methods. Build and runtime
consume the generated files without Node.js or Bun. Before deleting the Electron
reference, move the source catalogs into the native app and change the generator's
source path; the current generation input deliberately remains the reference app.

The native window and plain-text Composer use the generated methods. MyGo's app
locale also owns control/menu language, and locale changes update the window
caption. `-language en|zh-CN|zh-TW|zh-HK|ja` sets an explicit preference;
`-language system` follows system preferences; omission preserves the existing
MyGo preference. `PathUserData` is set to the Native data root before startup.
The full language Settings control and legacy preference import are still pending.

A one-off oracle check compared 22,244 formatted outputs across all five locales
against the existing i18next engine, including counts 1/2 and interpolation values
containing apostrophes, braces, hash signs, and markup characters: zero mismatches.
This verifies message conversion, not live menu language switching, layout under
long translations, date/number formatting, or localized Runtime error presentation.
Those remaining checks and integrations are still required for localization parity.

## Runtime concurrency and termination

The JSONL dispatcher now allows up to 32 in-flight requests and serializes reply
frames. A slow request no longer blocks unrelated draft saves. Duplicate active
request IDs terminate the malformed connection. EOF drains accepted operations;
SIGTERM propagates cancellation into Runtime operations, while SIGINT remains
ignored so shutdown stays desktop-owned. Draft update replies acknowledge the
exact revision saved by that request, even if another writer advances storage.

Client writes now respect cancellation while waiting for the writer or when a
child stops reading stdin. Interrupting a partial frame closes the connection
and fails all pending calls; that stream is never reused for a retry.

A real macOS subprocess exposed that closing inherited stdin did not interrupt
the blocking read on SIGTERM. Scanning now runs separately from dispatch, so
termination can finish without waiting for another input byte. The rebuilt
Runtime passed SIGTERM shutdown with stdin deliberately kept open. Non-window
race checks cover stalled client writes, independent request completion, EOF
draining, and cancellation of active work. Provider turn cancellation, event
streams, and saturated-output termination remain to be integrated and verified.

## Provider discovery and output backpressure

Runtime replies now pass through one bounded writer queue. Worker cancellation
no longer waits for a blocked stdout syscall. A real macOS probe deliberately
left 65,536 bytes unread on stdout while pipelining requests; SIGTERM still exited
cleanly. Race tests also cover a writer whose Write cannot be interrupted.

The Go Provider package resolves executables from the supplied PATH/cwd only,
retains the chosen symlink and canonical target, and probes `--version` directly
with a timeout and bounded output. It never substitutes a bundled interpreter or
another installation. Pi bridge module discovery follows the selected installation
and enforces its minimum API version, matching the existing Runtime boundary.
Windows `.cmd`/`.bat` execution is explicitly unsupported until the shim-launch
port is implemented; merely discovering a shim does not imply it can run.

`go run ./apps/runtime/cmd/hearth-provider-probe` is a diagnostic command, not a
Provider session or login flow. On this host it confirmed Claude 2.1.318, Codex
0.166.0, OpenCode 1.19.5, and Pi 1.5.0; selected Pi bridge modules were available.
Tests verify environment-owned executable selection and rejection of incomplete
Pi installations. Provider Settings/RPC integration, GUI environment discovery,
authentication, model inventory, protocol sessions, and Pi extension dispatch
remain outstanding. Version detection must never be exposed as session readiness.

## Codex app-server transport

The Go Codex client now starts the selected app-server directly, correlates
out-of-order replies, handles notifications and server requests, initializes the
experimental protocol, and exposes typed RPC errors. Notification queues are
bounded; overflow fails the transport rather than silently dropping approvals.
Server responses require a still-owned request ID from that process, reject
repeat/foreign replies, and retain ownership if cancellation prevents a write.
Stderr is drained without exposing diagnostics or account details in probe output.
Pending requests fail on process closure.

`go run ./apps/runtime/cmd/hearth-codex-probe` completed initialize/initialized,
account/read, and model/list against the installed Codex app-server. It reported
an account present and 8 models with no further cursor. This probe starts no
Thread, Turn, or tool and logs no account identity or credentials. Real subprocess
fixtures cover out-of-order replies, exact approval ownership, canceled response
retry, duplicate approval rejection, and pending request failure on close.

Production Chat turns are not wired to this transport. Process-tree cleanup
(including tool descendants), persisted events and receipts, full model/account
mapping, turn cancellation/recovery, approval UI, and Windows process ownership
must be completed before treating this as a usable Codex adapter. The current
client only bounds and reaps its app-server leader; that is sufficient for the
read-only probe but not a claim of production tool-process cleanup.

## Codex model catalog and selection rules

Codex discovery now reads every model page into the existing `ProviderModel`
shape, removes hidden records, deduplicates by native ID, and preserves default
model/effort metadata and the native fast-tier identifiers. Cursor cycles and the
32-page limit fail discovery instead of publishing a partial catalog. Account
mapping preserves the existing unknown/unauthenticated/authenticated distinctions
and exposes only contract-approved metadata.

Go core now normalizes model selections with the existing rules: unsupported
efforts use the selected model's valid default, stale fast mode turns off, explicit
legacy `fast` maps to `priority` when supported, and unsupported Auto/variant
options are removed. Caller-owned options remain unchanged.

The SQLite catalog repository keys reads by both Provider instance and configuration
fingerprint. It refuses empty discovery so the prior known-good catalog survives.
Configuration fingerprint production and Provider registry integration are now
connected for Codex discovery; the repository does not yet feed a usable native
model picker because session execution remains unavailable.

The updated real Codex probe returned 8 normalized models, all accepted by the
existing TypeScript `ProviderModelSchema`. Race tests cover pagination failure,
hidden/default model selection, native tier preservation, stale option removal,
absent authentication, and cache ownership/restart recovery. No real Turn has been
started; this remains discovery and configuration groundwork, not Chat completion.

## Provider registry and native discovery surface

Runtime now serves `provider.list` and `provider.refresh` using the existing
`ProviderSettingsEntry` shape. Four default entries are present. Refresh is
serialized, bounded, and cancellation-aware; Codex connects version/account/model
discovery with the SQLite model catalog. Other Providers currently perform only
version detection. Discovery is not execution readiness: snapshots remain
incompatible while native session execution is absent, and terminalLaunchable
remains false. Settings update/delete, custom instances, maintenance, and managed
accounts still need migration.

Codex cache fingerprints include the selected executable identity, effective
last-wins environment, and auth/config file contents. Runtime persists only the
hash; credentials are not returned in settings. A changed fingerprint during a
probe discards the result. Failed model discovery can reuse a matching known-good
catalog and marks it stale; a different credential/configuration cannot reuse it.
Fingerprinting additional config includes and platform credential stores remains
part of the full account/configuration migration.

Shared Store actions and a native development Provider panel now show status and
model count and perform manual refresh. This is not the final Settings layout or
an executable model selector. Server diagnostic messages still need structured
localization. A real Runtime refresh produced four valid settings entries and
8 Codex models; TypeScript `ProviderSettingsEntrySchema` accepted the full result.
Go race checks and builds pass. The visible Provider panel has not yet been
exercised, and GUI PATH resolution and Windows shim launch remain outstanding.

## First visible native-window verification

Added `apps/desktop-native/scripts/build-dev-app.sh`, which builds an unsigned
macOS development `.app` containing the native executable, sibling Go Runtime,
Info.plist, and pinned SQLite dynamic library. The first bundle run exposed a
missing SQLite asset that caused Runtime exit status 1; `cmd/native-assets` now
copies the pinned library into Resources. This helper deliberately ignores a
machine-specific MYGO_SQLITE_LIBRARY override. Formal release signing, notarization,
updater metadata, and the other platform bundles are not implemented by this script.

The first visible launch also reported missing MyGo control translations. The
app now imports MyGo's zh-Hans, zh-Hant, and ja catalogs as well as its own product
catalog. Chinese native menu labels were observed in the development bundle.

A manual CUA run with an isolated `/tmp/hearth-native-window.*` data root verified:
ordinary folder opening and confirmation, Chat creation, multiline Chinese/emoji
text input through accessibility setters, switching Chats without losing text,
normal application-menu quit, relaunch, reopening the stored Project, and restoring
the exact draft text in the original Chat. The original bare executable could not
be addressed by CUA's app selector; the `.app` bundle made it available.

These observations do not prove system IME composition, keyboard shortcuts, a
pending-save quit race, failed-save recovery UI, full accessibility, or visual
parity. The first run exposed missing durable Chat activation; this is fixed
and verified below. Untitled Chat labels still expose their stored English title. The layout remains a development integration surface, not
a reproduction of the existing Electron workbench.


## Durable Chat activation and shutdown barrier

Workspace session activation now persists through Runtime. Activation-only updates
must match the current tab structure; a stale snapshot cannot delete a Chat created
in the meantime or activate a foreign tab. The Store serializes focus writes,
retries structure conflicts from a fresh session, and drains newer selection intent
before reporting a successful flush. Late restore responses preserve newer local
selection. Application exit waits for both draft writes and selection writes.

A second visible native-window run selected the older Chat, quit normally, and
relaunched against the same isolated data root. Opening its Project restored that
Chat and the exact multiline Chinese/emoji draft without manually selecting the
Chat again. Project selection itself is not yet restored automatically.
Race tests cover stale session ownership, selection changes during a pending save,
late restore responses, and restart persistence. This remains the development
integration UI; it does not establish Composer or workbench visual parity.

Provider model-cache fingerprint reads now resolve relative CODEX_HOME against the
Provider process working directory and use USERPROFILE as the Windows home variable.
A regression verifies credential changes in a relative home invalidate the catalog.
Windows runtime behavior has not been exercised on a Windows host.

## Codex process-group lifecycle

On macOS and Linux, each app-server now starts in its own process group. Client
close, transport failure, or leader exit triggers SIGTERM for that group, followed
by SIGKILL after a bounded grace period if members remain. Ordinary child tools
remain addressable after the leader exits. The output descriptor is owned outside
Cmd.Wait so an abandoned transport produces EOF even while the server is alive;
children inheriting stdout cannot strand shutdown after leader exit.

Real subprocess regressions cover a tool ignoring SIGTERM, leader-first exit with
inherited stdout, and a server closing stdout while still alive. These tests run
without windows or Provider API calls. This is process-group supervision, not yet
complete descendant ownership: deliberate setsid/process-group escape still needs
identity tracking, and Windows still needs Job Object support before native turns
can be enabled there. Runtime crash recovery also remains outstanding.

## Codex thread and turn protocol methods

The Go client now implements thread create/resume, turn submission, and exact
thread/turn interruption. Inputs preserve text/image/skill ordering; model,
reasoning effort, service tier, and plan/default collaboration settings are sent
explicitly. Unsupported access modes fail locally. Returning from auto-review to
ordinary permissions explicitly restores the user reviewer, preventing a previous
turn's reviewer setting from leaking into the next turn. Resume responses must
match the requested Provider thread identity.

The installed Codex 0.166.0 experimental JSON schema was generated and inspected.
ThreadStart/Resume have no turn-level `effort` property, so their reasoning choice
uses `config.model_reasoning_effort`; turn requests use `effort`. Reasoning values
remain catalog-driven because the current protocol accepts nonempty strings.

Real subprocess fixtures verify permission changes, plan model/effort selection,
resume identity rejection, and exact stop targets. An opt-in diagnostic,
`go run ./apps/runtime/cmd/hearth-codex-probe -thread-probe`, successfully opened an
ephemeral thread in a temporary directory against the real installed Codex; it
started no model turn. The normal probe remains discovery-only.

These are protocol methods, not yet a complete Runtime Provider adapter. Durable
submission ownership, notification projection, approvals, interruption during an
unacknowledged send, queued turns, history hydration/forking, tool integration, and
the native Composer Send action still require implementation and live verification.

## Unacknowledged Codex submission cancellation

A canceled or transport-failed turn/start has an unknown execution outcome: the
server may already have started work even though no usable Turn ID reached Hearth.
The client now retires its owned app-server before returning such a failure,
including malformed success responses without a Turn ID. An explicit JSON-RPC
rejection leaves the reusable connection intact. This does not automatically retry
an uncertain submission or claim the action was rolled back.

Subprocess regressions hold the acknowledgement until cancellation and verify the
owning process exits while another Chat's client remains usable. Separate cases
verify missing identity retires the process and an explicit rejection does not.
The Runtime session owner still needs to persist this unknown outcome, preserve the
user's draft, and coordinate queue/stop/UI state before Send is enabled.

## Codex session submission ownership

A Go Session now owns one app-server event stream and root thread. It rejects
concurrent submissions, retains pre-acknowledgement completions until their Turn ID
matches, and ignores child/stale completions for root busy-state decisions while
forwarding their original events. Interrupt acknowledgement is not completion:
the active slot remains occupied until the matching terminal event arrives.

Stop serializes against new submissions. It cancels an unacknowledged start and
waits for retirement; if the RPC acknowledgement already won that race, it sends
an exact interrupt instead. Concurrent stop callers share the same operation.
A bounded event queue fails the session rather than silently dropping approvals
or completion events. Runtime remains responsible for durable event projection
and validation of user decisions before responding to approval requests.

Subprocess tests cover completion-before-ack ordering, child/stale ownership,
interrupt acknowledgement without completion, stop before acknowledgement, and
the boundary where RPC success precedes session-state publication. This session
layer has not yet been connected to persisted Chat execution or native Send.

## Durable Send journal

Native storage now keeps submission identities, immutable execution choices, and
the exact saved Composer snapshot in a separate journal. Preparing a Send checks
the draft revision at insertion time and never clears the editor. Reusing the
same request identity with different choices fails; retrying it returns the original
snapshot even after further edits. SQLite's partial unique index allows only one
prepared/dispatching/running/unknown submission to own a Chat at a time.

An atomic claim permits only one Runtime connection to dispatch a prepared intent.
Outcome updates use status and Provider-identity compare-and-swap, preventing a
foreign completion or late acknowledgement from reviving/releasing the wrong
execution. Unknown outcomes remain active until explicit reconciliation. Pending
records can be enumerated after reopening storage, without automatic retry.

The existing Chat storage suite now verifies competing connections, immutable
retry payloads, stale draft rejection, preserved newer editor text, foreign outcome
rejection, unknown-state recovery after reopen, and terminal-state monotonicity.
This journal is not yet wired to a Send RPC, message projection, startup ownership
lock, recovery UI, or Composer clearing/queue rules. It establishes the durable
execution boundary those services must use; it does not prove live Chat execution.

## Journal-backed Codex execution coordinator

`internal/runtime/execution` now connects a prepared Send journal entry to an owned
Codex Session. It atomically claims dispatch, saves ordered raw notifications before
advancing execution state, correlates early completion with the acknowledged Turn
ID, and distinguishes explicit rejection from uncertain cancellation/transport loss.
A repeated execution request reads its prior result without calling Start again.
Buffered notifications after completion, including usage updates, are drained into
the journal when the owned session closes. Persistence errors remain errors rather
than reporting successful delivery of an incomplete journal.

The event repository provides bounded cursor reads and rejects overwritten sequence
numbers or gaps. Coordinator tests use a controllable Session implementation to
verify event/state ordering, child-event isolation, late usage preservation,
no redispatch, cancellation, and rejection. These are integration tests of the
coordinator and real SQLite, not live model-turn evidence.

The caller still must open/resume the correct session, resolve and validate Provider
configuration, and own Runtime shutdown/recovery. Public Send RPC and native Send
remain unconnected. Rich Composer documents currently fail before dispatch instead
of losing attachments or context; their resolver, approval interaction, normalized
message/activity projection, and continuity across successive turns remain required.

## Composer text/context dispatch

The execution coordinator now resolves saved text and context documents instead of
rejecting every non-nil document. It preserves context order and visible inline
reference text, groups consecutive same-page Browser annotations, and retains
screenshot indices when formatting resolved image lists. Browser URL credentials,
query strings, and fragments are removed; legacy URL body lines are also sanitized,
including mixed old/new metadata. The original persisted document is not mutated.

Files, images, skills, Source Plan, native commands, and structured interactions
still require their Runtime resolvers and fail before a dispatch claim is consumed.
Dangling Browser screenshot references also fail instead of becoming text-only
feedback. This is not complete rich Composer support or native editor parity.

Core tests cover context retention/order, credential removal, immutable source,
screenshot association, and unresolved-content rejection. Coordinator tests verify
that the actual Start input contains the resolved context and that an unresolved
image remains prepared and never calls the Provider. Full Go race checks and native
build checks are retained; live model and CEF/Composer UI proof remain outstanding.

## Chat-owned image persistence and dispatch

Native storage now imports immutable image bytes under an existing Chat identity.
It uses the legacy PNG/JPEG/GIF/WebP signatures and 10 MiB limit, detects MIME from
bytes, and commits metadata and BLOB together before returning an image identifier.
Names never become storage paths. Reads require the owning Thread and the exact
frozen metadata, then recheck stored type and length. Cleanup, old attachment import,
file-backed large-file handling, and chunked upload/native selection still need ports.

The Codex coordinator resolves every document image before taking the dispatch
claim, encodes the verified bytes as data URLs, and retains document order. Pure
image turns no longer require synthetic text. Browser feedback screenshot numbers
reference that same ordered image list. Missing, foreign, altered, or dangling
image references fail before execution; files, Skills, Plan, commands, and structured
interaction resolution remain outstanding.

Tests use real SQLite and a controlled Provider session to check image-only input,
Browser screenshot association, byte retention, ownership, forged metadata, missing
owners, and filename/content mismatch. They do not establish native clipboard/file
picker behavior, image rendering, or actual model vision performance.

## Image upload transport

Runtime now handles the existing `chat.attachments.upload` request shape for images.
It accepts canonical base64 chunks up to 256 KiB, enforces owner/name/size/capacity
consistency, validates offsets, and recognizes identical chunk/final retries without
creating another image. Completed responses use the existing images/files result
shape. Import validates actual image signatures before committing metadata/bytes.

Partial upload buffers are scoped to the Runtime transport, bounded globally and
per image, and expire after inactivity. Completed retry records retain metadata and
chunk hashes, not image buffers. A restarted transport rejects nonzero-offset
continuation, while previously committed images remain readable. Chunk staging is
not resumable across Runtime restart, and completed retry identities are not yet
persisted across restart/expiry. Non-image files and zero image capacity are still
explicitly unsupported here; native picker/clipboard and remote upload remain pending.

An actual framed Runtime RPC test verifies duplicate chunks/final responses,
foreign-owner and changed-byte rejection, exact stored bytes, EOF shutdown, and
committed image retention across transport replacement. This does not establish
native UI attachment parity or complete file upload support.

## Shared Store image upload action

The native shared Store now uploads immutable byte snapshots through bounded
`chat.attachments.upload` chunks. Each action retains its originating Thread ID,
merges returned metadata into that Chat's latest document, preserves edits made
during transfer, and rejects duplicate identities or a newly exhausted image limit.
Only one upload per Chat is active at a time; unrelated Chats can still upload.

Pending uploads now participate in the application shutdown barrier. Successful
transfer is followed by the ordinary revision-aware draft flush before quit can
complete. Upload failure fails waiting quit callbacks; Store disposal cancels work,
fails pending callbacks once, and ignores late replies. The action is ready for
native picker/clipboard integration, but neither user-facing entry is connected yet.

Store tests verify multi-chunk ownership, copied source bytes, edits and selection
changes during transfer, durable draft flushing before quit, and late completion
after disposal. These tests do not establish native image selection, clipboard
formats, drag/drop, attachment preview/removal, or complete Composer UI parity.

## Native image picker and draft attachment list

The development Composer now opens MyGo's native image picker, reads a bounded
regular file off the UI thread, invokes the shared Store upload, displays attachment
names, and removes ordinary draft references without deleting historical image bytes.
Browser-linked screenshots cannot be removed independently of their annotations.
The picker uses five-language labels; pending selection/read blocks close with an
appropriate message, and disposed views ignore late callbacks. macOS/Linux reads
use no-follow/nonblocking open plus file identity/size/modification checks; other
platforms still need equivalent native verification on their hosts.

A separate unsigned test bundle and isolated data root were exercised through CUA:
opened a temporary project, created Chat, selected a synthetic PNG in the actual
system picker, observed its filename in the attachment list, and removed the draft
reference. SQLite inspection confirmed the image remained stored and the autosaved
draft had zero image references afterward. This is actual macOS UI behavior, not
clipboard/drag-drop/thumbnail proof. The development layout remains unlike the final
Electron Composer; animation, full styling, previews, multiple selection, file input,
and Send are still outstanding.

## Native image paste hook

The Composer's MyGo TextArea now uses OnPaste to negotiate supported image
representations. Ordinary text returns to the native editor unchanged; an image
paste preserves editor text/selection by consuming only the attachment operation.
Clipboard data is materialized in the paste callback to avoid reading a different
clipboard owner later. Alternative image formats from one item produce one image;
separate items retain order and upload sequentially into the originating Chat.
Capacity/byte limits fail explicitly instead of dropping extra images. Pending
paste sequences use the same close guard and Store upload/draft persistence path.

Pure transfer tests verify alternative-format deduplication, item ordering, detached
bytes, text fallback, and capacity rejection. MyGo source documents Cmd/Ctrl+V and
Paste-menu interception and macOS TIFF-to-PNG normalization; those paths have not
yet been manually exercised in the Hearth window. Clipboard file lists, structured
reference clipboard data, rich-editor paste, and platform-by-platform verification
remain outstanding. This is implementation plus non-window coverage, not a claim
of complete clipboard or Composer parity.

## Real macOS image/text paste verification

Built the current native app as a separate clipboard-test bundle, launched with an
isolated temporary data root, and used CUA to open a synthetic PNG in macOS Preview.
Select All / Copy in Preview followed by Cmd+V in the actual Hearth TextArea created
`pasted-image-1.png` in the attachment list. A subsequent native multiline Chinese
and emoji text paste inserted the exact text while preserving the image attachment.
SQLite inspection confirmed one stored PNG with the expected 1x1 dimensions, one
draft image reference, and the exact pasted text after autosave (revision 2).

This upgrades the earlier non-window evidence for basic macOS image and plain-text
paste. It does not prove multi-item clipboard behavior on a real host, rich-reference
paste, clipboard files, IME composition, Windows/Linux paste, thumbnail rendering,
or model vision input. No real Provider turn was started during this verification.

## Durable Codex history binding and session opening

The Provider registry can now open a local Codex session for an existing Chat using
its persisted Workspace directory. It resolves the configured executable, requires
a model catalog matching the current configuration fingerprint, normalizes model
options, and creates or resumes the Provider thread. The returned selection must be
journaled before dispatch. Opening alone starts no model turn.

A durable binding records Hearth Thread, Provider instance/configuration, native
Thread ID, and working directory. Identical binding retries succeed; overwriting a
binding, transferring it to another Workspace, or binding the same native history
to two Chats under one configuration fails. Configuration is rechecked after open
before committing the binding. Custom launch arguments/environment bindings remain
explicitly unsupported by this factory instead of being silently ignored.

A real subprocess protocol fixture plus SQLite reopen verifies thread/start followed
by thread/resume, normalized effort, preserved native identity, duplicate-owner
rejection, and stopping before native thread open when credentials change. This is
not live account/model execution evidence. The current fingerprint deliberately
includes more than stable account identity; executable/config/token refresh can
require reconciliation. Account-stable identity, migration of those bindings,
custom Provider settings, startup ownership, Send RPC, and UI integration remain
required before this is a complete Provider lifecycle.

## Runtime-owned execution manager

Added an execution manager joining durable submission acceptance, Codex session
opening, and the existing journaled execution coordinator. Accepted work uses the
manager's lifetime rather than the request context; retrying an accepted identity
cannot open another session or dispatch another turn. Stop checks both Chat and
submission identities. Shutdown rejects new work, cancels owned operations, and
waits for session cleanup and journal updates before returning.

Session discovery failure, absent ownership, or a model selection normalized away
from the frozen request cancels the still-unissued intent without deleting the
draft. Cancellation after dispatch remains `unknown` when completion cannot be
proved. The production factory wrapper avoids treating a typed nil session as a
valid interface on an open failure.

Race-enabled tests with real SQLite and controlled sessions cover request
cancellation, retry after uncertain dispatch, foreign-Chat Stop rejection, shutdown
waiting for blocked session cleanup, and preserving drafts on pre-dispatch errors.
A registry failure also exercises the production factory wrapper. This manager is
not yet exposed through Send RPC or the Composer. Startup exclusive ownership,
durable user-facing failure details, recovery reconciliation, and end-to-end live
Provider execution remain prerequisites for that integration. A completed manager
entry currently retains its durable status but not the transient Go error returned
to an already waiting observer.

## Exclusive Runtime data-root ownership

The Runtime executable now acquires a non-blocking operating-system lock before
opening SQLite or creating Provider infrastructure. macOS/Linux use `flock`;
Windows uses an exclusive `LockFileEx` byte-range lock with immediate failure.
The lock file is persistent and never unlinked, preventing inode replacement from
creating two owners. Handles are closed after database teardown. Startup errors
now unwind deferred cleanup before `main` reports the failure.

Race-enabled macOS tests verify competing owners, directory aliases, idempotent
release, and reacquisition after a real subprocess is killed. A separately built
Runtime executable served `project.list`, rejected a second process on its isolated
data root, exited normally on stdin EOF, and allowed a subsequent process to open
that root. Ownership tests also compile for macOS x64, Windows x64/arm64, and Linux
x64/arm64; this is compile evidence only, not Windows/Linux execution validation.
Windows API semantics follow the official documentation:
https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-lockfileex

This lock establishes one cooperating Runtime owner. It does not prove that
Provider descendants from a crashed Runtime have exited, reconcile unknown turns,
or add Windows Job Objects. No pending submission is automatically redispatched.
Full Go race tests and the native desktop/Runtime builds pass after this change.

## Durable Send RPC and failure recovery

Submission DTOs now live in transport-neutral Go contracts. Runtime exposes
`chat.submission.submit`, `.get`, `.latest`, `.events`, and `.stop`, using explicit
Chat and submission identities. These native APIs deliberately do not claim the
legacy `chat.turn.start` Timeline snapshot contract. Submit returns durable
acceptance; callers query the observed outcome separately. Events use the existing
bounded sequence cursor. Reads and Stop validate Chat ownership, and remote host
requests fail before local execution. The Runtime server owns and closes the
execution manager before its caller closes storage.

Submission failures retain bounded, stable recovery guidance in SQLite without
copying raw Provider errors into user-facing messages or enabling blind retries.
Diagnostics are associated with the observed outcome; reconciliation from unknown
to completed no longer presents an obsolete unknown-outcome warning. Historical
records remain intact. Failed session discovery retains the original draft and
releases only the unissued submission. Duplicate Send requests return the original
record, including its failure after the asynchronous worker has exited.

After exclusive startup ownership is acquired, interrupted `dispatching`/`running`
records atomically become `unknown` with recovery guidance before requests are
served. Native Provider IDs and event history are preserved. Prepared submissions
are not dispatched during startup, and unknown submissions cannot be reclaimed.
This records uncertainty; it does not prove that orphaned tools stopped or implement
Provider-history reconciliation itself.

Actual framed Runtime tests plus SQLite reopen cover acceptance/query/retry,
pre-dispatch failure, remote rejection, foreign-Chat read/Stop/event rejection,
event cursor retrieval, retained drafts, persisted diagnostics, and startup recovery
without redispatch. Existing execution and storage tests additionally prove raw
Provider errors are not exposed as diagnostics and reconciled completion hides
obsolete uncertainty. Full `go test -race ./...` passes, and native desktop/Runtime
builds pass. No live model turn or native Send-button interaction was exercised in
this change. Composer integration, Timeline projection, approval responses, queue,
and complete Provider reconciliation remain outstanding.

## Shared Store submission ownership

The process-wide native Store now owns submission delivery, result observation,
and Stop separately from Composer drafts. It captures the originating Chat,
selection/options, saved draft revision, and one immutable Send ID. Duplicate UI
requests cannot create another in-flight submission. A lost or invalid reply keeps
that identity uncertain; an explicit delivery retry reuses it even after new edits
or a window/Workspace switch. Confirmed parameter/revision conflicts release only
the rejected request. Views receive detached submission snapshots.

Send waits for the draft-save acknowledgement. If typing or an attachment changes
the draft during that barrier, the current implementation retains the edits and
requires another explicit Send rather than dispatching content typed after the
click. This is a safe intermediate behavior, not final Composer interaction parity;
a separate frozen-input submission path is still needed to send the clicked
snapshot while allowing uninterrupted subsequent typing. Acknowledgements never
clear drafts yet; atomic accepted-input clearing and Timeline ownership must be
connected together. Uploads already in progress block Send.

Status refresh resolves the owned Send ID or restores the latest submission for a
Chat. Stop captures the same explicit Chat/Send pair rather than consulting the
currently selected tab on completion. Invalid foreign acknowledgements retain
uncertainty. Store shutdown resolves request observers once and ignores late
callbacks; execution remains Runtime-owned.

Race-enabled Store tests cover duplicate Send, response loss and identical retry,
selection mutation, editing/selection changes while requests are pending, saving
newer text without sending it, foreign result rejection, late close callbacks,
Stop ownership, and immutable view snapshots. Full Go race tests and native
application/Runtime builds pass. These are Store tests with controlled transport;
model controls, native Send/Stop buttons, automatic event polling, Timeline display,
submission-aware quit acknowledgement, and a real model round trip remain to wire.

## Native Send controls, response projection, and first live Codex turn

The native Composer development surface now has a shared Codex model choice,
Send, Stop, uncertain-delivery retry, and refresh controls. Catalog availability
is required before Send is enabled, including when a previous submission restores
its frozen model before discovery completes. Pending/unknown execution locks the
choice. Model defaults are normalized from the selected catalog. These controls
use the existing shared submission Store; no Node runtime was introduced.

A new `chat.submission.response` endpoint projects bounded pages of durable events
into Provider-neutral assistant text updates. Projection checks root thread and
turn identity, groups by message ID, and treats final assistant text as replacement
of its streamed prefix. Child-turn output and command output do not become root
assistant messages. The native Store applies cursor pages to their original Send
only; a new Send cannot receive a late page belonging to its predecessor. The
window renders these messages as native text and polls active execution. Polling
is disposed with the window and does not own model execution. Eight additional
status/recovery strings were added to all five native language sources and the
2236-message catalogs regenerated.

A freshly built Go Runtime ran a real Codex turn in an isolated temporary empty
Workspace using the discovered `gpt-6.1-sol` model. The prompt requested only the
fixed reply `HEARTH_NATIVE_OK` and forbade tools or file access. The submission
completed with no failure diagnostic; response projection recovered exactly that
text from 50 durable events. Journal inspection found completed userMessage and
agentMessage items only, and the Workspace remained empty. Test artifacts are at
`/tmp/hearth-native-send.xvFs8r`.

Built `/tmp/Hearth-Send-Test.app` with a distinct development bundle identifier and
opened that isolated data root. CUA selected the Workspace and observed the native
Composer restore the draft, completed status, and `HEARTH_NATIVE_OK` reply. Initial
Chat loading appeared stale until a subsequent UI interaction; later observation
showed the completed reply. Background invalidation/refresh latency therefore needs
focused verification. The native Send/Stop clicks themselves have not yet been
exercised against a live turn; live execution was initiated through Runtime RPC.
The later catalog-availability guard passed tests/build but was not rechecked in
that already-running bundle.

Full Go race tests and native desktop/Runtime builds pass. Focused tests cover
root/child/old-turn filtering, final-message replacement, response cursor replay,
and stale page ownership. This proves a basic real text round trip and native
history display, not full Composer/Timeline parity: rich text/IME, semantic edits,
accepted-draft clearing, queues, approval UI, tools/reasoning, Markdown rendering,
all previous turns, complete model options, account-stable history reconciliation,
submission-aware quit, and the remaining Providers still require implementation.

## Live native Send button and submission-aware quit

The close barrier now includes in-flight Send/Stop delivery acknowledgements.
It waits for those requests before allowing Runtime teardown, then rechecks drafts
and other mutations. It does not wait for model completion or read-only status
polling. A delivery error is returned to the close guard; it does not authorize an
automatic close retry. Store close resolves attached observers once. New Send
requests also clear the previous execution result from the current submission view
so its old completed status cannot be mistaken for acknowledgement of the new Send.
Tests cover successful and lost replies, retained uncertainty, exclusion of status
polls from the close barrier, and stale-completion presentation.

Using the rebuilt `/tmp/Hearth-Send-Test.app` with the unmodified pinned MyGo module,
CUA created a new Chat, pasted a no-tools/no-files fixed-response prompt, refreshed
Codex models, selected `gpt-6.1-sol`, and clicked the native Send button. The window
showed running/Stop controls and later updated to completed with
`HEARTH_NATIVE_UI_OK` without an additional UI interaction after Send. SQLite
confirmed submission `VKGHC3MNEGQE2TKWCRCKLYN5LC` completed in Chat
`a85295b8-66c2-437f-b8c4-611d5c1c6331`; completed event items were one userMessage and
one agentMessage, and the isolated Workspace remained empty. This is live native
button-to-model-to-native-text evidence, not just Runtime RPC coverage.

An earlier attempt to reuse the previous test Chat canceled before turn dispatch.
Its failure retains the draft; the existing conservative binding fingerprint is
still a known obstacle to history continuity across launch environments. The exact
failure cause needs stronger diagnostic evidence before attributing that attempt
solely to fingerprint changes. Account-stable history ownership remains required.

Background AX refresh looked delayed in some observations. An isolated MyGo Signal
wake-event patch was tried in `/tmp/hearth-mygo-wake.Ewop3g`, but did not establish a
reliable fix and was NOT added to the repository or dependency manifest. The final
successful native Send test used the original dependency. Cross-focus/occlusion
refresh behavior still needs targeted validation; no framework defect is claimed.

Codex discovery now reports protocol readiness after successful account/model
probing instead of the obsolete "execution not connected" message. This status
change passed checks/build after the window test; its new label was not rechecked
in that already-running bundle. Other Providers retain their unimplemented-adapter
status. Full `go test -race ./...`, native desktop/Runtime builds, and diff checks
pass. Actual Stop clicks, approval decisions, rich input, accepted-draft clearing,
full Timeline rendering and history reconciliation remain outstanding.

## Acknowledged-input consumption and draft rebasing

When a dispatch obtains concrete Provider thread/turn identities, Runtime now
advances execution state and conditionally consumes its original Composer draft in
one SQLite transaction. Consumption requires the exact frozen revision and full
document; a later persisted draft is untouched. A durable clear receipt records
the empty revision, while the immutable submission retains its original text,
contexts, and attachment references. Unissued/prepared cancellation, rejection,
and uncertainty without a Provider acknowledgement do not clear input. Receipt
replay and subsequent completion cannot clear a later draft. Injected failure at
the clear write rolls back both the receipt and execution transition.

The shared Store applies a receipt only to the matching original draft. Untouched
input becomes empty; later local edits and images keep their content and adopt the
new revision. In-flight save ownership remains intact until its callback arrives.
A matching consumption receipt permits rebasing that old-revision conflict and
continuing an existing flush; unrelated conflicts still require recovery. Tests
exercise receipt-before-conflict, conflict-before-receipt, newer persisted input,
replayed receipts, restart, transaction rollback, and an active flush waiting for
the rebased save. The development native view also displays submitted text and
image names from the immutable snapshot after the editor clears.

Rebuilt the real macOS development bundle. In a new native Chat, selected the live
Codex model and clicked Send with a no-tools/no-files prompt. CUA observed an empty
TextArea after completion while the original prompt and `HEARTH_DRAFT_CLEAR_OK`
remained visible. SQLite confirmed submission `5CL3ETXNWP6Z73ADVBF6HFOZ6Z` completed,
Chat `50d403f5-00f8-4582-9c76-4307b4c599df` held an empty draft at revision 2, and the
receipt plus original snapshot were retained. Native discovery also now visibly
reports Codex as available. This verifies basic accepted-input clearing, not live
IME/attachment concurrency; those races currently have non-window coverage.

A restarted older Chat again canceled before dispatch while a new Chat succeeded.
The exact binding/configuration failure needs investigation and remains required
work; it is not treated as successful history continuation. Full Go race tests and
native builds pass. Final interaction parity still needs the frozen-click input
path and optimistic editor transition, complete user-message/attachment Timeline,
queues, explicit failed-input recovery actions, approval UI, and stable history
identity. Current clearing waits for Provider acknowledgement rather than claiming
that the final legacy Runtime-acceptance/queue lifecycle is already reproduced.

## Account-stable Codex history ownership

Separated model-catalog freshness from durable history identity. Catalogs still
invalidate on executable, launch environment, auth/config changes. New history
bindings instead retain a versioned digest of the canonical Codex home, verified
ChatGPT account ID/email (or API credential), effective selected Provider routing,
and credential sources. Refresh-token rotation and unrelated launch metadata no
longer invalidate that ownership. Account/routing identity is checked before
thread resume and again after opening; only hashes enter binding storage. Raw
Provider errors do not enter durable diagnostics: a whitelist of typed cause codes
now accompanies the existing safe recovery message.

The native history uniqueness constraint now spans instance/native-thread identity,
independent of catalog fingerprints. Legacy bindings gain the new identity only
when their original full fingerprint still matches; mismatched legacy bindings
remain blocked pending explicit reconciliation. Existing duplicate native owners
fail database index creation rather than being silently merged. Repair UX remains
outstanding. Keyring-only ChatGPT credentials without a readable account ID and
keyless custom Providers currently cannot establish the new identity; API-key
rotation conservatively requires reconciliation. These cases are not claimed as
complete Provider configuration support.

Race tests cover token rotation plus unrelated environment changes across storage
restart, account changes, endpoint/credential changes before resume, duplicate
history ownership across catalog versions, concurrent legacy upgrades, rejected
legacy adoption, and persisted diagnostic redaction. Full Go race tests passed;
affected suites were rerun after their additional ownership scenarios.

Live Runtime RPC verification used an isolated empty Workspace and data root at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-history-live.uuta2cx3`.
Chat `d19a7b00-4d49-4701-8bf5-3108738988ce` completed two real gpt-6.1-sol turns with
Runtime shutdown/restart and changed SHLVL/TERM_SESSION_ID between them. Both
retained Codex thread `01a1b1db-1d4f-7053-9f66-9a4c1581e246`. The first asked the
model to remember a token; the second correctly returned `HEARTH_HISTORY_6729`
without including it in the second prompt. Both prompts prohibited tool/file work,
and the Workspace remained empty. This proves real restart continuation through
Runtime RPC, not a new native-window restart interaction test. Earlier already-open
native development bundles still contain the previous build. Full UI parity,
legacy-history reconciliation, approvals, Stop window proof, and other Provider
adapters remain required migration work.

## Click-time submission snapshots

Native Send now freezes text, nested attachment/context references and execution
choices at the click. The existing save barrier still persists editor changes,
but those later edits no longer cancel Send or substitute its input. The request
contains a detached draft snapshot anchored to the acknowledged CAS revision.
Runtime validates its Chat/revision/document, journals it immutably, and rejects
same-ID retries that change the snapshot. Calls omitting a snapshot retain the
previous exact-saved-draft behavior. Attachment authorization remains in Runtime
resolution before dispatch; passing a snapshot does not grant asset ownership.

When the editor generation changes during the save barrier, the immutable intent
also protects the current draft from consumption, including A-B-A edits that happen
to restore identical text. Otherwise the existing exact revision/document clear
transaction applies. A successful reply must echo both the original request and
its frozen content. Lost acknowledgements retry the same identity and snapshot.
This removes the previous requirement to click Send again after editing during
save. It does not yet implement optimistic clearing, queueing, or failed-snapshot
restore actions; continued editing can still extend the current flush barrier.

Non-window tests cover click-time text/image capture with later durable edits,
retry snapshot preservation, changed retry rejection, foreign/revision/malformed
or empty snapshots, accepted snapshot consumption, newer draft retention, and
explicit A-B-A preservation. All Go race suites and desktop/Runtime builds passed.
No new native-window interaction or IME proof was performed in this change.

A real two-turn Codex test through Runtime RPC used isolated data at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-frozen-send-live.i4d4y79e`.
Both turns dispatched frozen prompts while keeping a different newer draft in
storage. The model replied `FIRST_OK`, then recalled `HEARTH_HISTORY_6729` after a
Runtime restart, retaining native thread `01a1b1de-c4a3-7d33-aa9e-d49a1fc67fea`.
The unsent draft remained intact after each completion and the Workspace remained
empty. This is live text-snapshot/retention proof; live image/IME concurrency and
full Composer parity remain outstanding.

## Durable unsuccessful-input recovery

Runtime now implements `chat.submission.recover` with a one-time SQLite recovery
receipt. Settled failed/rejected/canceled input can restore its original text and
attachment/context document into an available Composer. Existing content or an
explicit retain choice preserves the current draft. Unknown outcomes, an active
submission in the same Chat, foreign ownership, and stale revisions cannot authorize
restoration. Receipt creation and draft restoration commit together. Lost replies
replay the historical receipt across restart without rewriting newer input, and
recovery never dispatches a Provider turn.

Shared Store recovery waits for its draft save barrier and owns shutdown delivery.
Later local typing survives the reply; a receipt can rebase an old in-flight save
conflict without discarding that edit. A lost recovery response keeps Send blocked
until the same operation is resolved. Definitive rejection releases that delivery
uncertainty. Views receive detached receipt copies. Native polling attempts recovery
for failed/rejected turns and pre-dispatch cancellations; explicit recovery/retry
controls and five-language restored/retained guidance are connected. Intentional
Stop cancellation is not automatically restored by this polling rule.

Tests cover restored text and image references, retained newer drafts, explicit
retain, unknown/active/foreign rejection, transactional rollback, restart/replay,
lost response followed by new typing, and receipt-before/after-save-conflict races.
All Go race suites and desktop/Runtime builds pass. Catalog generation now emits
2241 typed messages in five languages.

An isolated real Runtime process test at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-recovery-live.pwnrcrfn`
created a snapshot whose model configuration cannot start, restored its original
input, saved a different later draft, restarted, and retried the same recovery.
The old receipt replayed while `NEWER_DRAFT` remained at revision 2. No model turn
was dispatched for this deliberately unavailable configuration.

Built `/tmp/Hearth-Recovery-Test.app` and launched with separate data at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-recovery-live.a05po_gr`.
CUA selected its Workspace and observed `RECOVER_ORIGINAL_INPUT` automatically
restored in the actual native TextArea, together with the Chinese restored and
execution-not-started messages. SQLite independently confirmed a restored receipt
and Composer revision 1. This proves the basic native automatic recovery path;
live IME/save races, retained-failure Timeline actions, queued-input recovery,
optimistic clearing and complete legacy failure-marker behavior remain outstanding.

## Multi-turn native text history

Added `chat.submission.history`, with Chat-owned insertion-order cursors instead
of offset/wall-clock paging. Each page contains at most five submissions, with an
8 MiB aggregate payload guard; oversized individual records fail explicitly rather
than silently disappearing. The continuation cursor follows the oldest returned
record. A new Send between page requests cannot shift the previous page, and a
foreign Chat cannot use another Chat's cursor. Records and boundaries survive
Runtime restart.

The shared Store retains ordered history pages, merges overlaps by immutable Send
identity and caches past responses independently of the live response. Historical
answers drain the existing bounded journal pages and apply final message text as
replacement, preserving root-thread/turn filtering. Cursor regressions and a More
page that makes no progress are rejected. Newest-page refresh normally retains
loaded older pages; if an entire unseen page separates the cached window from the
newest records, the visible window restarts at that page and offers older loading
rather than presenting an undetectable gap. This is not viewport anchoring yet.

The native view now renders chronological past user text/image names and assistant
text in a growing scroll area, with older-page loading and error feedback. The
current submission overlays its matching historical entry so a pending response
cannot be replaced by a stale history snapshot. Previously only the latest turn
was visible. Tools, rich Markdown/math, full attachment previews, selection/copy,
virtualization, scroll anchors and final Timeline styling remain required work.

Tests cover interleaved new Send/older pagination, restart, foreign cursor rejection,
overlapping Store pages, history/live-response separation, detached cache ownership,
foreign-page rejection and multi-page historical response completion without stream
prefix duplication. Full Go race suites passed; the additional response-draining
scenario passed its affected suite. The macOS development bundle and Runtime build.

Built `/tmp/Hearth-History-Test.app` with an isolated SQLite backup of the prior
real Codex two-turn verification database at `/tmp/hearth-history-window-data`.
CUA opened that Workspace and observed both original user prompts and both replies
(`FIRST_OK`, `HEARTH_HISTORY_6729`) in chronological order inside a native scroll
area. No new model call was needed: this proves disk-to-native multi-turn display.
It does not establish complete Timeline fidelity or live pagination scroll anchoring.

## Native Markdown message rendering

Assistant replies now use MyGo's native `ui/markdown` renderer, switching between
streaming and finished documents while retaining per-message options. Chat/Send/
message keys keep parser and selection ownership independent of inserted earlier
history. Headings follow Hearth's existing 30/14, 20/14, 18/14, then 1x ratios;
inline code and tables use the body size. Fenced code has a separate semantic
`CodeFontSize` input with the existing 14 DIP default and 8–24 range. Native
appearance preference persistence and full theme-token mapping are still pending.
Code blocks retain native highlighting, horizontal scrolling and localized Copy.

Website link destinations are validated as credential-free HTTP(S), with control/
whitespace/backslash rejection. Clicking a link previews its destination and exposes
an explicit system-browser action only for valid websites; fragments stay inside
the owning Markdown document. This temporary destination UI does not claim parity
with the planned native Browser tab routing. File references, local handlers and
other schemes cannot be launched through this action. No remote-image loader or
raw-HTML renderer is installed; image descriptions and literal HTML remain visible.

Built `/tmp/Hearth-Markdown-Test.app` against an isolated synthetic rendering
fixture at `/tmp/hearth-markdown-window-data`, derived from a backup of a previous
test database. Fixture text was deliberately substituted in that copy's completed
message events; it is not presented as live model output. CUA observed native
headings, bold/italic/strikethrough/inline code, list rows, a table, highlighted Go
code, image description and literal `<script>` text. Clicking Copy code and pasting
into the native Composer produced `fmt.Println("NATIVE_CODE_COPY")`. Mouse-drag
selection followed by Copy/paste produced the selected rendered paragraph without
Markdown delimiters. AX selected-range automation was unavailable for that read-only
text; the actual mouse selection path succeeded. A website showed the explicit
external action; a `javascript:` destination showed only copy/close. No external
website was opened during this verification.

The link security suite and full Go race suites pass, and the development app and
Runtime build. This verifies native basic rich-text rendering and clipboard behavior,
not full visual equivalence or streaming-animation fidelity. Mathematical notation
still shows TeX (no native KaTeX-equivalent layout yet), Mermaid remains code, remote
image loading and file-link navigation are not ported, and cross-message selection,
complete theme/typography preferences, user-input context chips and richer message
controls remain required work.

## Native tool activity evidence

The response projection now includes Provider-neutral tool changes for command
execution, file changes, MCP calls, generic dynamic calls and web-search metadata.
Root thread/turn identity filtering applies before publication. Command/file output
deltas remain separate from metadata; final aggregated output replaces its prefix.
Nonzero exit codes, explicit errors and failed MCP results stay failed even when
the item notification is named `completed`. Declined and unknown outcomes remain
distinct. File paths/diffs are retained as evidence, and binary MCP payloads stay in
the raw journal instead of entering text rendering. Dedicated dynamic-tool output,
web-search result cards and Sub Agent activity are not complete.

Current and historical Store responses share the same validated batch reducer.
The first journal sequence anchors each assistant/tool item, so cards interleave
with assistant messages instead of collecting in a misleading separate section.
A final output is not duplicated by its streamed prefix or a late output delta.
A tool still reported running when its owning turn has ended displays an unknown
outcome, never an invented success. Tool details are native disclosures with command,
exit code, inputs, plain selectable output, file patches and explicit copy actions.
Their output never invokes the assistant Markdown/link/HTML renderer and supplies
no execution or approval authority. Full card styling, structured MCP/media output,
diff integration, cancellation details and approval controls remain outstanding.

Tests cover foreign/old-turn filtering, nonzero-exit failure, declined commands,
missing-status uncertainty, changed-file ownership, MCP textual/error projection
without binary payload leakage, streamed/final replacement, malformed batch
atomicity and independent chronological ordering. All Go race suites pass. Native
catalog generation contains 2243 typed messages across five locales.

A real Codex turn in isolated Workspace/data
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-tool-live.as6a7axs`
ran the requested read-only printf command once, without reading/writing files.
Runtime projected its started/completed command events, exit code 0 and
`HEARTH_NATIVE_TOOL_OK` output; the Workspace remained empty. This was a real model
and command, not a substituted rendering fixture. Thread
`de070822-6af1-46c9-ae8f-05c679fc49c1` retained the execution journal.

Built `/tmp/Hearth-Tool-Test.app` and opened the same isolated data after Runtime
shutdown. CUA observed the assistant's pre-tool text, a native "command completed"
disclosure, then its final reply. Expanding showed the actual command, exit code 0
and output; clicking Copy and pasting into the Composer reproduced that output.
This verifies live command evidence through disk-to-native presentation. File/MCP
cards currently have protocol-fixture coverage, not corresponding live Provider
turns. No approval prompt was required by this read-only command; approvals remain
separate unfinished migration work.

## Approval session ownership foundation

Codex Session now tracks command/file approval requests independently of tool
activity display. Request identities preserve their JSON spelling, so numeric and
string IDs cannot alias. Review descriptors retain command/cwd/reason and the full
requested scope (including additional permissions and policy proposals). Only the
currently acknowledged root turn exposes actionable approvals; child/stale turns,
requests before turn/start acknowledgement, retired sessions and any turn with a
Stop request cannot authorize a new response. The descriptor is detached for callers.

A typed decision method validates exact request/turn ownership and the Provider's
available choices. The current implementation permits single-request accept,
decline and cancel only. Session-wide/persistent policy grants are not enabled.
An absent choices list uses those ordinary protocol decisions; an explicitly empty
or unsupported list grants none. The first decision claims an in-memory receipt
before writing. Same-decision retries observe sending/sent/unknown status without
resending; conflicting decisions are rejected. Any failed write stays uncertain,
even if the lower-level transport might technically retry it. The generic Session
Respond method was removed so future callers cannot bypass these typed guards.

Real stdio subprocess fixtures verify root/child/stale ownership, numeric versus
string identities, immutable allowed choices and requested scope, unavailable
choices, repeated/conflicting responses, Stop acknowledgement retirement, uncertain
write behavior and pre-acknowledgement races. Full Go race suites and native builds
pass; affected Provider/execution suites were rerun after removing the generic
Session response escape hatch.

This is the Session foundation, not completed end-user approval support. Runtime
must still bind requests to Hearth Chat/Send identities, persist the reviewed
request and claim a durable decision before external delivery, expose typed RPCs,
and connect native approval UI. Its recovery must never replay a previously issued
uncertain grant. Do not expose the new Session method directly as an unjournaled
RPC. Approval choices that change persistent policy, additional permission prompt
types, user-input questions, actual Provider approval prompts and native window
approval decisions remain required work. No live account permission was granted
by these subprocess fixtures.

### Durable approval decisions and Runtime ownership

Approval descriptors now have transport-neutral contracts bound to Hearth Chat,
Send, exact Provider request ID spelling, Provider thread/turn and item. SQLite
retains the entire reviewed request (including additional permission scope), a
content-derived review token, immutable decision and delivery status. Registration
requires the acknowledged running turn. Reusing an identity with changed scope is
rejected. A decision must match the reviewed token and an allowed one-shot choice.

`chat.submission.approvals` obtains descriptors only from the Manager-owned live
Session and persists them before returning them. `chat.submission.approval.decide`
claims the durable decision before calling the typed Session method. Only the
caller winning the database compare-and-swap can deliver it. Repeated identical
decisions return their receipt; opposing decisions fail. Stop retires new decisions
at the Manager boundary, with Session validation protecting completion races.
Manager shutdown waits for in-flight delivery receipt persistence before database
teardown. Transport delivery is recorded as sent, not execution success; failed or
uncertain writes consume the decision as unknown and are never resent. Startup
marks interrupted sending receipts unknown. Previously pending requests cannot be
authorized without their original live Session.

Retained domain tests cover two SQLite connections racing for one grant, foreign
Chat/turn rejection, changed reviewed scope, process restart between claim and
receipt, retired pending requests, and stale completion after recovery. Manager
fixtures inspect the actual database at the delivery boundary to prove the decision
was already durable, then verify sent/unknown retries cannot deliver twice or change
authority. Runtime race suites pass. These tests do not grant real account access.

Native approval presentation, scope-specific explanations, approval receipt polling
in Store, actual Provider approval roundtrips, session/persistent policy grants and
other interactive request types remain unfinished. The RPCs do not imply the
end-user approval workflow or migration is complete.

### Native approval Store and initial Chat presentation

The shared Store now loads pending approvals for the exact current Send and
Provider turn, returns detached scope to windows, and requires the view's original
review token when acting. It freezes the local decision before issuing the RPC.
Lost or malformed acknowledgements retain that original decision; confirmation
retries cannot change choices or scope. A valid receipt must match the full reviewed
request, decision, token and owner. Polling cannot restore a consumed request or
move an old Send's approvals into a new turn. Approval delivery participates in the
existing quit barrier; read-only polling does not.

Chat now polls approvals alongside responses and renders native request cards in
the current turn. Command, working directory, reason and the complete literal JSON
scope are visible before one-shot allow/decline/cancel controls. Only choices
advertised by the request are offered. Sent, sending, transport-unknown and
unconfirmed responses have distinct presentation; a sent decision does not claim
that execution completed. Callbacks from a previously selected Chat do not switch
the view's polling owner back. Nine additional messages were generated for all
five locales (2252 typed keys total).

Store domain tests verify detached review data, stale Send/review rejection,
lost replies, conflicting decisions, invalid foreign-turn acknowledgements,
original-decision recovery, quit ownership and stale polls after decisions/turn
replacement. Native package race tests and native/runtime builds pass. This is an
initial native presentation, not visual parity: specialized permission scope UI,
Timeline placement/animation parity, native window interaction proof and a real
Codex approval roundtrip remain required. Full JSON scope is intentionally exposed
until specialized presentations can guarantee that no requested authority is hidden.

### Real Codex and native-window approval verification

An isolated live run against installed Codex 0.166.0 / gpt-6.1-sol verified the
entire approval request/response path. Artifacts are under
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-approval-live.tw7vqqn5`;
`verified-approval-results.json` records the three observed outcomes. The temporary
`/tmp/hearth-approval-check.py` harness used the newly built Runtime, reviewed the
complete request, issued one-shot accept for a harmless printf, and replayed the
same decision RPC. The replay returned the same sent receipt. Exactly one completed
command item and its expected marker output were journaled, with exit code 0.

The rebuilt `/tmp/Hearth-Approval-Test.app` (bundle identifier
`dev.hearth.native.approval-test`) then used that isolated database through its own
supervised Runtime. Through actual native controls, two further Send operations
were exercised:

- `CNZWS52HV3W2YM3UXKDI75QABR`: the native card showed the command, working
  directory, reason and full request scope. Clicking Cancel produced a durable
  cancel/sent receipt, a declined command item with no process ID or output, and
  canceled submission status.
- `ZLPPIQ7NLEZK2Y3T5QVRYC5FW6`: clicking Allow once produced an accept/sent
  receipt. The command completed with exit code 0 and output
  `HEARTH_NATIVE_UI_ACCEPT_OK`; the native timeline then showed completed status
  and the final assistant response `UI_ACCEPT_DONE`.

All three requests included a proposed persistent exec policy amendment from
Codex. The native one-shot choices excluded that policy grant; only accept/cancel
were offered for these requests. The test workspace remained empty. The native
window used the real Provider, not a synthetic approval fixture. This verifies
one-shot command approvals on local macOS, not file-change/permission/user-input
requests, other Providers/platforms, uncertain live transport recovery or permanent
policy support.

The observed window still uses the development shell's stacked layout and raw
scope JSON; it is not Electron visual/interaction parity. Durable approval receipts
are not yet restored into past-turn history after selecting another Send or
restarting, despite their presence in SQLite. Those are concrete remaining work,
not reasons to reduce the migration scope. No production workspace was modified.

### Durable approval history restored into native Timeline

`chat.submission.approval.history` now exposes read-only, owner-checked audit pages
for one Chat/Send. Each page contains at most eight descriptors (each registration
is already bounded to 1 MiB), an insertion cursor and a More indicator. Cursors
must belong to the same submission; foreign Chat access is rejected. The read
includes undecided, sending, sent and unknown records without claiming authority.

Native Store keeps this audit cache separate from the live actionable approval
map, validates every page/receipt, and reloads after a turn changes state. History
pagination preserves request order; malformed or foreign responses retain the
previous evidence. The Timeline restores these cards on display and offers explicit
pagination and error retry. Historical records have no decision buttons, even when
their durable status is pending. Duplicate live/audit cards are suppressed for the
currently displayed Send. Audit reads never call a Provider.

Extended domain tests verify ten-record pagination across database reopen, foreign
Chat and invalid cursor rejection, uncertain grants remaining unclaimable after
reads, detached Store snapshots, rejected foreign pages, and the impossibility of
using a historical pending item as live approval authority. Runtime/native race
suites pass. The native development bundle was built and launched in a fresh process
with an SQLite backup of the preceding real approval run at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-approval-history.hm8i23zm/data`.
`/tmp/Hearth-Approval-History-Test.app`, bundle ID
`dev.hearth.native.approval-history-test`, visibly restored all three real requests,
including both allow decisions and the canceled request, their scope and sent
receipts. Its audit cards exposed Copy controls but no approval controls.

Window inspection identified misleading historical wording. Settled cards now use
Approval record instead of Approval required; the sent receipt says Decision sent
without claiming the command's current execution outcome. Five locales were
regenerated (2253 typed keys). Those final wording changes were compiled after the
window verification. Full visual parity, compact specialized scope presentation,
policy grants and remaining interaction request types are still outstanding.

### Approval scope presentation refinement

Live and historical native cards now share one review presentation. Command,
working directory and reason are direct content. Requested permissions and execution
context remain expanded. The full immutable protocol request moves into a native
Collapsible with Copy support, so transport identities/timestamps no longer dominate
the initial card. Matching normalized fields are omitted from the repeated scope
block only when they agree with the raw values; disagreement remains visible.
Unknown fields, additional filesystem permissions, network approval context,
grantRoot and execution environment are never hidden by that projection.

Unselected persistent-policy proposals and available-choice protocol descriptors
remain in full details. They are not represented as active permissions, and the
Runtime's allowed one-shot decisions are unchanged. This remains a conservative
JSON presentation for permission fields pending specialized product-native labels.
A retained authorization test verifies that new/unknown authority and inconsistent
command metadata cannot disappear from the initial review scope.

The Chat race suite and Native/Runtime builds pass. The rebuilt
`/tmp/Hearth-Approval-Scope-Test.app` (ID `dev.hearth.native.approval-scope-test`)
was exercised against an isolated backup at
`/var/folders/vw/r_lcy16j3xlbzhvwhtt81_4r0000gn/T/hearth-approval-scope.py9_37eq/data`.
Its actual native accessibility state showed all three real audit cards with their
commands/directories/reasons, compact execution context, corrected receipt wording,
and initially collapsed full details. Expanding the last request restored its full
protocol details and Copy action. No Provider command was dispatched during this
presentation check. The added scope label is generated for all five locales
(2254 typed keys). These changes do not establish application-wide visual or motion
parity; the development shell and remaining feature surfaces still require migration.

### Codex structured user-input Session foundation

The pinned installed app-server schema now drives a typed `item/tool/requestUserInput`
Session handler. It retains question order, IDs, headers, text, option descriptions,
free-text/secret hints, blocking status and the original descriptor. Only questions
belonging to the acknowledged root turn are actionable. Child/stale/unacknowledged
turns and requests retired by Stop/completion cannot accept answers. Duplicate
question IDs and incomplete root ownership are rejected rather than producing an
ambiguous answer mapping.

`AnswerUserInput` sends the exact response map keyed by original question IDs;
custom Unicode text and whitespace are preserved. Unknown question IDs are rejected.
Explicit empty maps/answer arrays remain protocol-supported skipped responses;
there is no timeout-based automatic answer. The first response becomes immutable
before transport delivery. Identical retries observe its receipt; contradictory
answers fail. Failed transport writes become unknown and cannot be resent. Public
request/receipt snapshots deep-copy nested options, answers and raw scope.

The canonical `serverRequest/resolved` notification now retires both question and
approval authority using the root thread and exact JSON request ID. This also fixes
an approval lifecycle gap discovered while implementing nonblocking questions:
Provider-resolved requests cannot remain actionable simply because the turn is
still running. Existing delivered receipts remain available for idempotent queries.

Real stdio subprocess fixtures cover root/child and numeric/string request identity,
pre-acknowledgement questions, custom/secret-hint response transport, immutable
snapshots, conflicting responses, Stop retirement, foreign/root resolution and
uncertain writes. The secret value in tests is a synthetic fixture, not an account
credential. These are Session tests, not native UI or live-model user-input proof.

Runtime Chat/Send binding, durable request/response claims, safe handling/redaction
of secret answers (including incoming answered-event journals), typed RPCs, shared
answer drafts, native question controls/navigation and real Provider question
roundtrips remain required. Do not expose the Session answer method directly as an
unjournaled RPC or persist secret answers in ordinary plaintext history. MCP
elicitation forms/URLs and other Provider question protocols are separate pending
work; this foundation does not claim their support.

### Durable question descriptors and answer-echo privacy boundary

Structured question/option/answer types now live in transport-neutral contracts;
the Codex Session uses aliases instead of a second form schema. SQLite registers
immutable question descriptors and review tokens only against an acknowledged
running Chat/Send with matching Provider thread/turn. It preserves secret-input
hints and original question content, rejects changed descriptors under an existing
request ID, and enforces Chat ownership on reads. This table contains questions,
not answer values, and does not itself enable answering.

Inspection found that the generic protocol journal would otherwise retain answers
from `item/tool/requestUserInput/answered` notifications. The storage append boundary
now stores a public projection for that method: routing IDs, answered question IDs
and an explicit answersRedacted marker. Answer values, unknown duplicate payload
fields and top-level echoed results are excluded. Re-appending the same original
or already-redacted event is idempotent. Unrelated Chat/tool events are unchanged.
This is a specific protocol privacy boundary, not a promise to detect arbitrary
secrets echoed by a model in ordinary assistant text or tool stdout.

Domain coverage checks question registration before/after turn acknowledgement,
foreign ownership, changed questions, secret-hint recovery across database reopen,
and direct inspection of persisted SQLite event documents for synthetic secret and
public answer values. It also verifies redacted replay and unchanged ordinary text.
Runtime race suites pass. No real credential was entered or written by these tests.

MyGo's native Secrets API was inspected in the pinned source: it supports system
Keychain/Secret Service/Credential Manager and can be called before Run, while
headless Linux or an unavailable credential service may return unsupported. It has
not yet been wired or live-tested here. Durable answer claims still need protected
response integrity and a secret-aware receipt representation; do not use a plain
SHA digest of low-entropy secret answers or silently fall back to plaintext when
credential storage fails. Manager/RPC submission, shared form drafts, masked native
controls and real-model question completion remain unfinished. The new descriptor
storage and redaction do not claim a completed end-user question workflow.

### Encrypted durable answer claims

Question responses now have an explicit response identity and a public receipt
containing routing/review IDs, answered question IDs and delivery status only. The
storage claim encrypts all answer values, including ordinary answers, with standard
AES-256-GCM and a fresh nonce before inserting a sending record. Versioned associated
data binds ciphertext to Chat, Send, Provider request, review token and response ID.
The caller winning the SQLite insert is the only caller allowed to deliver. Replays
authenticate and compare the original response; changed secrets, changed response
identities and tampered ciphertext cannot create fresh delivery authority.

A database-specific random key is kept through MyGo Secrets under the native dev
Runtime credential service, with only its opaque key ID/initialization state in
SQLite. Runtime's existing exclusive data-root lock protects cross-process access;
a mutex also serializes key initialization across connections in one process. Once
initialized, a missing key is never silently replaced. Credential-service failure
has no plaintext fallback. Temporary key/plaintext byte buffers are cleared after
use; caller-owned strings still follow ordinary Go object lifetimes.

Startup changes interrupted sending answers to unknown. Neither retries nor stale
finish notifications can change recovered uncertainty into a new delivery. Receipt
reads require ownership but do not need decryption, so locked/missing credentials
do not hide the known delivery state. Key availability does not authorize resending
an unknown answer. Database-only backups do not include the OS credential key.

Retained domain tests use real SQLite and an injected credential fixture, avoiding
OS prompts in the default suite. They cover unavailable credentials before claim,
two connections competing for one claim/key initialization, secret-free public
receipts and ciphertext storage, conflicting secret answers, ciphertext corruption,
restart uncertainty and missing established keys. Full Go race suites and native
builds pass; the storage race suite was rerun after fixing the versioned associated
data representation. OS credential UI/unlock/availability behavior has not been
live-tested. MyGo credential calls can wait for OS interaction and do not expose
context cancellation, which must be considered when wiring Runtime shutdown.

Manager/RPC answer delivery is not connected yet. Its worker must claim before
calling the Session, preserve delivery receipts on request cancellation, and avoid
holding the Manager-wide mutex across potentially blocking credential operations.
Shared native form drafts, masked controls, secret-aware UX, real Provider questions
and release credential-service naming/migration remain required work.

### Runtime structured-question submission and receipt APIs

Runtime now exposes `chat.submission.questions`,
`chat.submission.question.answer` and `chat.submission.question.receipt` through
its existing strict, local-only submission boundary. The Manager registers only
questions obtained from its original live Session. Answer submission binds the
reviewed descriptor, persists the encrypted response claim, then rechecks the
original running owner before calling Session. The typed Session remains the last
guard against turn completion and Provider-side request resolution races.

Credential operations run without the Manager mutex. The answer storage claim no
longer holds the general Projects mutex across keyring access either; immutable
question descriptors and the SQLite unique insert provide claim serialization.
This prevents unrelated approval/storage work from indirectly monopolizing Manager
ownership while a credential prompt waits. Claimed-response workers join shutdown,
and receipt persistence uses an independent bounded context even if the submitting
request is canceled. Provider error text is not returned because it can echo answers.

Receipt lookup is separate from answer resubmission and needs neither a live Session
nor a decryption key. After an ambiguous reply or terminal turn, clients must query
the original receipt instead of inventing another response identity. A fresh answer
submission to a stopped/closed/replaced Session is rejected. Reading a receipt never
resends a response or changes unknown into successful delivery.

Storage accepts an optional native CredentialStore dependency, keeping the default
MyGo system service while allowing isolated non-window verification. Manager domain
tests inspect the durable sending receipt at the actual fixture delivery boundary,
verify exact secret text is sent only to the intended Provider turn, suppress raw
secret-bearing transport errors, and prove uncertain retries deliver once. A blocked
credential fixture then holds key retrieval while Stop completes; releasing the
fixture cannot deliver the retired answer. Runtime race suites pass. The test
credential service is in-memory; these tests do not establish real OS prompt timing
or native form UX. Shared answer drafts, original-receipt recovery in Store, masked
question controls and actual Provider question roundtrips remain required.

### Shared native question drafts and original-receipt recovery

Native Store now owns per-Send question descriptors and transient shared answer
forms. Polling validates Chat/Send/Provider-turn ownership and unique question IDs,
retains drafts only for the same review token, and cannot revive already submitted
forms. Views receive detached snapshots. Editing requires the currently running
Send and original reviewed descriptor; answer drafts never use Composer autosave.

Explicit submission freezes the form and a random response ID, joins the existing
quit barrier, and prevents subsequent edits or another answer identity. A lost or
malformed reply keeps that exact original input. CheckQuestionAnswer queries only
its receipt and remains usable after the turn settles. An explicit original-input
retry supports pre-claim failures such as unavailable credentials, still using the
same response ID and values; it is not an automatic retry or a replacement answer.
Runtime's durable claim remains responsible for at-most-once delivery.

Receipts must match the original identity, answered question-ID set and recognized
delivery status. A confirmed sending/sent/unknown receipt retires the transient
answer values and frozen submission; later checks carry only receipt identity.
Store shutdown drops retained form values. Transport error text is replaced with
safe confirmation guidance so a secret echoed in an error does not reach generic
submission errors. Caller/UI strings and in-flight request copies still follow Go
object lifetimes; masking and view-buffer cleanup must be completed in the UI layer.

Domain tests cover shared detached forms, immutable secret input after a lost reply,
quit ownership, secret-bearing error suppression, foreign receipt rejection,
receipt-only recovery after turn completion, removal of transient values, exact
original retries and stale polls crossing a new Send. Chat's existing polling now
loads questions alongside approvals. No question controls are rendered yet, and
cross-process discovery of old response identities still needs a history/recovery
API; the Store work alone does not claim restart-complete question UX. Native forms,
OS credential prompts and real-model question responses remain outstanding.


### Real application entry and local project flow (2026-11-07)

Use `node apps/desktop-native/scripts/dev.cjs --data-root /absolute/profile` to build
and run the native application plus Go Runtime. This entry now owns real project
mutation, SQLite data and application navigation. The manual component inspector
remains a separate entry. The launcher stores its explicit development profile in
the temporary bundle so reopening that bundle does not accidentally use another
profile. See `native-parity.md` for live evidence and remaining acceptance gaps.
