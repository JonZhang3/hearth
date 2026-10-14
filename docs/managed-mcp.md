# Hearth-managed HTTP MCP

Hearth-managed MCP configuration and OAuth credentials live in Hearth. Provider configuration files retain their original URLs and authentication settings. Native clients authenticate independently and remain usable after Hearth exits.

## Ownership and transport

- New HTTP entries default to Hearth management. STDIO remains native. Users can choose native HTTP configuration, copy a managed entry to native configuration, or explicitly adopt an existing HTTP entry.
- Adoption preserves the native entry and its enablement. Managed editing updates every associated provider atomically in Hearth; uninstall removes Hearth ownership and credentials while preserving native configuration.
- Runtime lazily imports one loopback proxy. Main releases its startup gate after Renderer reports an initial paint. Stored credentials are decrypted after that gate; bootstrap does not await the proxy, discovery, or upstream connections.
- Each binding has a random route and a temporary bearer credential. The proxy streams the original MCP protocol and preserves notifications, subscriptions, sampling, elicitation, and other negotiated capabilities. Upstream session IDs are accepted only by the binding that received them.
- MCP logical sessions remain valid while their clients are alive. Idle HTTP sockets use bounded connection pools; explicit client/Chat teardown sends best-effort `DELETE`. Expiring a logical session just because it is quiet would break the next tool call.
- No proxy heartbeat, status polling, or scheduled token refresh runs in the background. Authorization state changes arrive through Runtime events.

## Provider isolation

| Provider    | Hearth session configuration                                                                                                                                                                                                                                                                                |
| ----------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Codex       | CLI overrides disable the retained native entry and add a stable `hearth_managed_*` alias. The effective configuration is checked before starting/resuming the thread.                                                                                                                                      |
| Claude Code | SDK `mcpServers` adds `hearth_managed_*` aliases; process-scoped `deniedMcpServers` suppresses native originals while preserving unrelated MCPs and Hearth tools. Disabled managed connections are rejected by their temporary proxy binding, avoiding SDK toggles that persist native disable preferences. |
| Pi          | The synchronous MCP `loadConfig` hook replaces matching entries in memory, preserving unrelated and trusted-project configuration.                                                                                                                                                                          |
| OpenCode    | Inline configuration disables retained native entries and adds stable aliases. Hearth-owned servers are shared by workspace/configuration snapshot; pending starts reserve ownership to avoid duplicate processes. Effective configuration is checked before creating sessions.                             |

Managed names and their generated aliases must be disjoint within each provider. Additions validate this before persistence; injection also rejects conflicts in previously stored configurations before allocating routes.

All providers allocate aliases against native server names for both Chat and Terminal launches. Codex reads its effective config, Claude reserves user/project/managed and explicit CLI entries without health checks, Pi uses its official config loader, and OpenCode resolves config through its CLI. If a preferred alias is occupied, they use a deterministic numeric suffix such as `hearth_managed_docs_2`, skipping native names and other managed aliases. Native entries remain untouched.

External OpenCode servers cannot use session overrides. Native mode remains available. Provider CLI versions that cannot honor isolation fail explicitly instead of silently connecting the retained native MCP.

## Authorization and storage

The official MCP SDK implements discovery, registration, PKCE, resource validation, token exchange, and refresh. Manual client configuration is hidden by default. The editor reveals it when the SDK explicitly reports missing dynamic client registration, or when a pre-registered client is already configured. Generic failures and canceled logins do not reveal it. It supports a pre-registered client ID, optional client secret, and scope. Native configuration export is available in the management actions menu. User-configured Authorization headers take precedence over OAuth credentials.

Public HTTP connections become configured after their first successful initialization. Browser authorization starts asynchronously, survives dialog closure, and can be canceled explicitly. It expires after five minutes. Canceled/failed registration attempts preserve previously usable credentials, including when a new loopback port requires a new client registration. OAuth callbacks validate state and reject replay. Refresh is demand-driven and shared across concurrent requests; failed tool requests are never replayed. Revocation invalidates in-flight credential writes and disconnects the managed bindings.

Main owns `safeStorage` and browser opening through a Runtime-only bridge. SQLite migration 18 stores encrypted configuration/credential envelopes. Tokens never enter provider overrides, inventory, Renderer events, or diagnostics. The editor can read connection configuration and the explicitly configured client secret, but not OAuth tokens. Linux `basic_text` storage is rejected. Encrypted records depend on the local system storage key.

## Resource bounds

- 128 managed records, 256 KiB per record, 8 MiB total cached record content.
- 32 bound Hearth/provider sessions, 128 bindings, and 32 upstream session IDs per binding.
- Four active ordinary non-stream requests, a queue of 32, and up to 32 event streams. Sampling/elicitation responses, notifications and DELETE use four separate control slots so tools waiting for client replies cannot block those replies. Each binding permits four ordinary requests and four controls.
- At most 40 concurrent body readers and 32 MiB of aggregate buffered request bodies, including queued requests.
- 8 MiB request/JSON/event limits; compressed responses are bounded after decompression. Small declared JSON responses avoid an extra stream transform.
- HTTP agents bound active/free sockets and TLS session caching. Authorization/discovery requests have timeouts; teardown and cancellation release listeners, controllers, credentials, queues, and owned servers.

## Verification

Focused tests cover encrypted persistence, migration, retained native configuration, stale edits, revocation races, PKCE/state, concurrent refresh, streaming, compressed responses, session isolation, queue limits, canceled startup, and late credential loads during shutdown. Native integration tests exercise installed Codex, Claude Code, OpenCode, and the bundled Pi SDK without model API requests. The isolated Electron fixture exercises forms, shared groups, authorization events, cancellation, uninstall, keyboard interaction, typography, and fixed footers.

```sh
bun run typecheck
bun test packages/contracts/src/mcp.test.ts packages/runtime/src/mcp-service.test.ts packages/runtime/src/mcp-edit.test.ts packages/runtime/src/managed-mcp.test.ts packages/runtime/src/providers/provider-regressions.test.ts
node --test --test-name-pattern='MCP' packages/runtime/src/storage.node-test.ts
```

Set `HEARTH_TEST_CODEX`, `HEARTH_TEST_CLAUDE`, and `HEARTH_TEST_OPENCODE` to installed executable paths to enable native tests in `managed-mcp-native.test.ts` and `mcp-service.test.ts`. Set `HEARTH_TEST_NODE` for the Pi stdio fixture.

Local Node 26 isolation measurements on 2026-10-14: a 60-second idle sample used about 0.03% of one CPU core versus 0.04% for the baseline, with no measurable positive CPU delta. Proxy initialization added approximately 2.7 MiB heap and 5.3 MiB RSS. A separate driver exercised four provider channels over 1,000 create/request/release cycles. After 12 seconds idle, retained heap added about 2.1 MiB, RSS added about 21.5 MiB, and bindings returned to zero. Burst RSS peaks across local runs were approximately 24–26 MiB before flattening. These isolated measurements do not certify total Electron application memory or the full cold-start budget.

Remaining validation: real third-party browser OAuth, packaged safeStorage/IPC behavior, Windows/Linux runtime behavior, and the full application 30-run cold-start comparison. Protocol OAuth tests use a controlled authorization server; native integration and isolated resource measurements do not replace those checks.

## Terminal Chat

Local Terminal Chat launches and provider-native recovery sessions receive the same managed proxy bindings. Codex uses per-process config overrides after checking native server names; Claude uses inline `--mcp-config` aliases and process-scoped `--settings` to block native originals; OpenCode uses process-scoped inline config; Pi uses a private temporary extension built on its official MCP extension and configuration loader. All providers expose managed connections as `hearth_managed_*`. Global config files remain unchanged.

Bindings are released on confirmed Agent exit, PTY exit, failed launch, and terminal disposal. OpenCode overrides are scoped to the Agent process and the continuation shell retains its original environment. External OpenCode attach sessions reject managed injection. Existing running terminals must be restarted through Hearth to receive the new configuration; manually typing a provider command in an ordinary shell is not a managed launch.

Verification includes native Codex CLI config resolution, Pi CLI extension loading and connection, terminal recovery/failure cleanup, and POSIX continuation-shell environment isolation. Windows runner behavior is typechecked and implemented but not validated on Windows.

## Editor lifetime

Each edit dialog owns a transient snapshot. Canceling, closing, replacing the snapshot during adoption, or receiving a read response after closure releases it explicitly. Successful save/uninstall and completed partial-write retries also release snapshots in Runtime. Closing a dialog preserves durable partial-write recovery records, so reopening can resume failed provider writes without retaining the old payload.

Native and managed editors share a bounded snapshot store (20 entries each). Each store has one timer for the nearest 30-minute expiry, with no timer while empty. Expiry covers crashed windows and lost release notifications; callbacks never capture evicted configuration payloads. Runtime shutdown clears both stores and their timers.
