# Plugins

A service plugin connects an online service to every local agent: the official Skills for it, and its MCP server under one sign-in. [services.go](../apps/desktop/internal/plugins/services.go) lists them; Settings > Plugins shows them.

- What a plugin says about itself is the service's own text, word for word and not translated: its line in the list, the introduction, the examples and the descriptions of its Skills. It comes from the plugin manifests and `SKILL.md` files in the service's repository; GitHub's from `server.json`, `README.md` and `docs/installation-guides/install-codex.md` of `github/github-mcp-server`. Hearth's own words are only about its own behavior.
- GitHub publishes no Skills for its service, so its plugin has only the tools: `Repository` is empty, and everything below about Skills does not apply to it.
- Hearth ships no Skills of a service. Connecting downloads the `skills` folder of the service's repository, and nothing else in it: no hooks, commands or MCP settings. The plugin is added only once the user signed in.
- A plugin stays at the commit it was connected with until the user updates it. Its files are in `plugins/<plugin>/<first 12 characters of the commit>` in the data directory; the copy without the Skills that were turned off has a suffix after the commit. Runtime records the commit and a SHA-256 for each file, and keeps the version before it for going back. An update that adds scripts or `allowed-tools` is confirmed first.
- The files are checked before each launch. Changed or additional files leave the plugin's Skills out of that launch, so the plugin page shows each `SKILL.md` but does not offer to edit it, and a plugin that cannot be used never keeps an agent from starting.
- Skills reach an agent through its launch, never by changing the user's settings. Codex has no such option, so Runtime also links `hearth-<plugin>` into the `skills` folder of the shared Codex home. A Skill of the user's wins over a plugin's of the same name.
- Each account is a row in `connections`, with its token sealed in `mcp_oauth_credentials`. Agents only see the local proxy, which adds the token and the service's read-only parameter or header, so changing the access takes effect in running sessions.
- A plugin can have several accounts, and agents can use every connected one at the same time. Each is an MCP server of its own: with more than one, the server's name and the descriptions of its tools tell the account, and so do the questions to the user. Read-only access is set for each account and is the default for a new one; the permissions of tools hold for all accounts.
- A sign-in counts as expired when the service refuses it or refuses to renew it, not when the service cannot be reached. Runtime checks every account at start and when the plugin page opens. Signing in again only accepts the same account, and adding an account that is there already only renews its sign-in.
- A call can need a permission that the user did not grant when signing in, which Cloudflare decides call by call. The service answers with `insufficient_scope`, as a refused request or inside the tool's result. The sign-in stays in use, the agent reads that the user was asked, and the Chat and the plugin page offer to sign in for what is missing. Only this is kept in memory, so the next such call asks again after a restart.
- GitHub does not register clients by itself. Hearth signs in with the public client ID of its own GitHub App and a code the user types on GitHub (`CodeSignIn`), so there is no secret to keep. Which repositories agents can reach is a separate choice on GitHub: an account that has made none is shown as such, and is checked again when the user returns to the window. The permissions of the App are the most an agent can get.
- Signing out also withdraws the sign-in at a service with a `RevokeURL`, and the page says so if that failed. For the others the user is pointed to the service's settings.
- Runtime asks the service for its tools after a sign-in, when the access changes and with each look for updates, and keeps the list. A tool counts as read only if the service says so (`readOnlyHint`) or `ReadOnlyTools` in `services.go` corrects it; every other one is under "Write and delete".
- The user chooses what agents may do with a group of tools or one tool: always allow, follow the Chat's permission mode (the default), always ask, or off. The local proxy enforces the last two for every agent and permission mode: it hides and refuses a tool that is off, and holds a call until the user answered. Agents are told at launch not to ask for themselves about tools that are always allowed or that Hearth asks about. A tool that turns from read only into one that can change something loses an "always allow" of its own.
- A held call asks in its Chat. A Terminal session, or a call Runtime cannot match to a Chat, asks in a dialog of the main window. While it waits, the proxy sends a progress message every ten seconds, as some agents otherwise give up after a minute; the launch settings raise the limits of Codex and Pi.
- None of this applies to an agent that uses its own connection, as those calls do not pass through Hearth.
- A Chat's details list the accounts its agent called a tool with, the last one first, with the state each is in now. The local proxy notes a call once it was allowed and goes to the service, in `chat_plugin_uses`. Listing tools does not count, and calls from a Terminal or from an agent's own server are not noted. A removed account is left out.
- An agent that already reaches the service with a server of the user's own uses the plugin's instead, unless the user picks the own one for that agent on the plugin's page after connecting; connecting never asks. That covers MCP servers, plugins, connectors of a Claude account and apps of a ChatGPT account. Hearth hides the other server through the launch and never edits the agent's settings, so nothing changes outside Hearth. An agent that keeps its own still gets the Skills. Antigravity cannot hide a server and always keeps its own.

To add a service, add it to `services.go`, its mark to [service_icons.go](../apps/desktop/internal/assets/service_icons.go) and its texts to `pluginCopy` and the five catalogs. The service has to register clients dynamically or offer a sign-in with a code, and tells whose sign-in it is through `AccountURL` or `AccountTool`. Check how it marks its tools, and list those it wrongly marks as changing something in `ReadOnlyTools`.

## Bundled plugins

Native loads its embedded plugin catalog from [internal/plugins](../apps/desktop/internal/plugins/bundled.go). The distributed catalog is currently empty. To ship a plugin, place its manifest and Skill resources in that package and include them in its embedded filesystem. Rebuild the desktop and Relay to deliver the resources to their respective hosts.

Settings does not list bundled plugins; the Composer offers their Skills.

An optional `icon: "./icon.png"` supplies a plugin-owned illustration. Native Runtime encodes the embedded PNG as base64 and reads Skill files as UTF-8. Runtime exposes a PNG data URL to the Renderer and decodes the original bytes when materializing native resources, including on SSH hosts.

Only bundled Skill components are executable in v1. External installation, marketplaces, plugin MCP, hooks, and executable UI components are not supported. Add component kinds explicitly to the contracts and Runtime before introducing those features; do not run arbitrary manifest fields.

Plugin and component IDs remain stable across upgrades. The manifest's optional `displayName` supplies a human-readable label for plugin settings and Skill source attribution; it falls back to `name`. The `name` remains the directory and native plugin identifier. Skill names are application-independent. Runtime recognizes only registered plugin invocations; Provider adapters own any required namespace (for example, Claude Code uses `hearth-code-simplifier`). Preferences use `disabledPluginIds` in the application settings document, separately from `disabledSkillIds`.

## Remote policy

Routed requests carry a desktop-owned policy snapshot with an owner ID and monotonic revision. A relay retains independent policy per owner in memory; it never persists a client's preferences to the remote user's global settings. Async request context and accepted invocation ownership preserve policy during queued dispatch. When draining a queued message assigns a new command ID, the original submitting desktop owns the new invocation as well. Unknown or restored invocations never inherit the desktop that happens to trigger the drain. Toggle operations synchronize connected compatible relays. Each later routed request supplies the current policy again, including reconnect and recovery requests. Old revisions cannot overwrite newer policy. After a relay restart, invocations without a desktop policy fail closed.

## Verification

```sh
go test -race ./apps/desktop/internal/runtime -run Plugin
```
