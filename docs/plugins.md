# Bundled plugins

Native loads its embedded plugin catalog from [internal/plugins](../apps/desktop/internal/plugins/bundled.go). The distributed catalog is currently empty. To ship a plugin, place its manifest and Skill resources in that package and include them in its embedded filesystem. Rebuild the desktop and Relay to deliver the resources to their respective hosts.

The plugin catalog groups entries by the optional manifest `category`: `development`, `productivity`, `design`, or `other` (the default). Empty groups are hidden. Search matches display names, identifiers, descriptions, and localized categories; the enabled filter follows the plugin switch.

An optional `icon: "./icon.png"` supplies a plugin-owned illustration. Native Runtime encodes the embedded PNG as base64 and reads Skill files as UTF-8. Runtime exposes a PNG data URL to the Renderer and decodes the original bytes when materializing native resources, including on SSH hosts.

Only bundled Skill components are executable in v1. External installation, marketplaces, plugin MCP, hooks, and executable UI components are not supported. Add component kinds explicitly to the contracts and Runtime before introducing those features; do not run arbitrary manifest fields.

Plugin and component IDs remain stable across upgrades. The manifest's optional `displayName` supplies a human-readable label for plugin settings and Skill source attribution; it falls back to `name`. The `name` remains the directory and native plugin identifier. Skill names are application-independent. Runtime recognizes only registered plugin invocations; Provider adapters own any required namespace (for example, Claude Code uses `hearth-code-simplifier`). Preferences use `disabledPluginIds` in the application settings document, separately from `disabledSkillIds`.

## Remote policy

Routed requests carry a desktop-owned policy snapshot with an owner ID and monotonic revision. A relay retains independent policy per owner in memory; it never persists a client's preferences to the remote user's global settings. Async request context and accepted invocation ownership preserve policy during queued dispatch. When draining a queued message assigns a new command ID, the original submitting desktop owns the new invocation as well. Unknown or restored invocations never inherit the desktop that happens to trigger the drain. Toggle operations synchronize connected compatible relays. Each later routed request supplies the current policy again, including reconnect and recovery requests. Old revisions cannot overwrite newer policy. After a relay restart, invocations without a desktop policy fail closed.

## Verification

```sh
go test -race ./apps/desktop/internal/runtime -run Plugin
```
