# Hearth

Hearth desktop coding workspace built with Go and MyGo.

## Task Execution

- For routine changes, inspect the relevant production code and run targeted checks.
- Fix a bug at the rule or data model that allows it, not at the case that exposed it: when a fix needs another special case, heuristic, or exception, remove the wrong assumption behind it instead.
- Do not start goal mode for desktop migration or parity acceptance.
- Verify the requested migration flow through its production entry points. Mark criteria complete only when the evidence covers them, and record the evidence still needed for blocked or deferred criteria.

## Commands

| Task                  | Command |
| --------------------- | ------- |
| Set up a checkout     | `cp .env.example .env` |
| Develop               | `go run ./apps/desktop/scripts dev` |
| Test while editing    | `go test ./<changed-package> -run <Test>` |
| Test before pushing   | `go test -race ./...` |
| Build                 | `go build ./...` |
| Lint                  | `golangci-lint run ./...` |
| Build the dev bundle  | `go run ./apps/desktop/scripts dev --build-only` |
| Draft a release | Push the tag `v<VERSION>` for a commit on `main` |

## Structure

| Path | Purpose |
| ---- | ------- |
| `apps/desktop` | MyGo desktop, Desktop UI, and packaging |
| `apps/runtime` | [Runtime](apps/runtime/README.md), which also runs on hosts without a desktop, its helper programs, and the client that the desktop uses |
| `apps/server` | Backend service: plugin list and details, PostgreSQL, and its [deployment](apps/server/README.md) |
| `apps/relay` | [Relay](apps/relay/README.md) between a computer and the devices that control it. It cannot read what it carries |
| `apps/web` | Official website: TanStack Start (React) on Cloudflare Workers, with its [commands and rules](apps/web/README.md) |
| `internal/contracts` | Transport-neutral Go messages, DTOs, and validation |
| `internal/core` | Pure domain rules |
| `internal/mcphost` | Shared MCP host contracts and transport |
| `shared/relaylink`, `shared/nearby`, `shared/devicelink` | How to reach a computer through the relay or in the same network, and the encryption and pairing between two devices |
| `internal/deployment` | Values of the deployment, set when a program is built |
| `internal/hearthconfig` | Reading and writing `config.toml` |
| `internal/plugins` | Plugins that ship with the app |
| `internal/processes`, `internal/ownership` | Process handling, and the lock on a data folder |
| `shared/plugincatalog` | What the server and the desktop exchange about plugins, and its signature |

Packages in `shared` are also imported by other repositories, which `internal` does not allow. Keep them few, and existing fields and signatures compatible.

## Architecture

- Let the Hearth desktop own window lifecycle and platform integration. Keep Provider, Git, PTY, SQLite, and worktree operations in the Go Runtime, a process of its own that may outlive the desktop. A data folder has one Runtime and one desktop. They talk over a Unix socket that only the user can open. Whoever reaches it has the user's full authority, so never let a sandboxed agent, a web page or another user connect. [Local socket](internal/runtimesocket/socket.go)
- Serve Hearth's own tools to every agent, in a Chat or a Terminal, from the one port of `agentToolServer`: open a session per agent and close it when the agent ends. Never put a secret in a process's arguments, which other users can read. Pass it in a private file under `agent-launch` in the data directory, or in the environment.
- Never write an address, key or ID of the official deployment into code or `.env.example`, which only describes the variables. The official values are variables of the GitHub environment `release` and in the ignored `.env` of the machines that deploy. The packaging scripts build it into the desktop, the website and the Cloudflare deployment read it when they build. Released apps keep the values they were built with, so the official ones must not change. [Desktop values](internal/deployment/deployment.go)
- Keep the server and the relay free of any hosting platform: they take environment variables, and the server PostgreSQL. Code for one platform, such as `apps/server/cloudflare`, only starts them and passes requests on.
- Let a paired computer use only what `pairedComputerMethod` lists, and a phone only what `pairedPhoneMethod` does; every other request is refused, a new one included. The controlled Runtime checks it, never the one that asks. Never add what could let a device in, reveal a key or change an account, and never pass a request on to a third computer. A device gets in only through a pairing that the user confirms on the controlled computer, and loses its connections and Terminals as soon as it is removed. Whoever has a Terminal has the user's full authority, so this list limits mistakes; who may pair is the real boundary. [Remote computers](apps/runtime/internal/runtime/remote_computers.go) · [Pairing](apps/runtime/internal/remotecontrol/remotecontrol.go)
- Use typed, transport-neutral contracts across the process boundary. Another computer reaches the same Runtime through SSH, on a channel of its own, and may use only the methods listed in [`remote.go`](apps/runtime/cmd/runtime/remote.go). A Runtime that the system or the user started belongs to them: a desktop and another computer use it, but never stop or replace it. Outside `apps/runtime`, reach the Runtime only through `apps/runtime/runtimeclient`.
- Keep Desktop product UI and design tokens in `apps/desktop`. Move code into shared packages when it has a shared owner and real callers.

## MyGo

- Patch MyGo only on the `patches/hearth` branch of the [Hearth fork](https://github.com/JonZhang3/mygo/tree/patches/hearth). Push the commit, then point the `go.mod` replacement at it as the [Desktop README](apps/desktop/README.md) describes.
- Check APIs against the MyGo version pinned in `go.mod`. `Window.Invalidate`, `Context.Invalidate`, and `Window.Update` schedule a rebuild of the target window's root view, including the helpers it calls.
- Do I/O and expensive preparation off the UI thread. Apply UI-owned state on `mygo.RunOnMain`, compare the values the current view presents, including accessibility state, and invalidate once when they change. Keep the latest model even if its rendered values match. Batch bursty UI updates while preserving event order, errors, and completion. [Resource polling](apps/desktop/cmd/workbench/resource_usage_status.go)
- Treat every length in a view as zoomed: `Context.Size`, `Element.Bounds` and `Context.TitleBar` are in the interface's DIPs. Native window geometry, such as window buttons, native menus and the macOS page view, is in the window's. Convert with `Context.Zoom`. [Interface zoom](apps/desktop/cmd/workbench/interface_zoom.go)
- Use `Element.Draw` with `Painter.After` for discrete paint changes or `Painter.AnimationFrameRate` for continuous paint-only motion. Read current paint state in the callback and keep it free of business actions. Use native controls and normal view updates for text, layout, focus, and accessibility changes. Reserve `Context.AnimationFrame` for animation that needs view reconstruction. [Workspace logo](apps/desktop/internal/assets/logo.go)
- Keep builds cheap and safe to repeat. Virtualize long collections with `ui.List` or `ui.Table`, build context-menu actions on demand, and use toolkit hover styling or read hover during drawing when it only changes appearance. [File explorer](apps/desktop/cmd/workbench/file_explorer.go) · [File menu](apps/desktop/cmd/workbench/file_explorer_actions.go)
- Use stable domain IDs with `Context.Key` before constructing stateful controls. Keep durable view state with its owning resource. Use `ui.Local` for element-owned state, and keep frame-scoped element handles out of asynchronous work.
- Reuse one bitmap with `Bitmap.Update` for changing images. Bound raster caches and key cached output by inputs that affect it, such as pixel size and theme. `Element.Cache` retains an offscreen paint layer and uses texture memory. A window rebuild still runs the view.
- Use `MYGO_FRAME_STATS=all` to distinguish rebuilds, repaint-only frames, and Metal submissions in the affected scene. Compare CPU and physical footprint with tracing disabled under matched window size, visibility, and workload.

## Lifecycle Invariants

- Give each Chat its own view of its Worktree: Tabs, layout, right Sidebar width and tools, File explorer expansion, and Source Control state. A Worktree's blank view holds the new-chat page, the one draft Chat, and becomes the view of the Chat started there. Share File Tabs across views by Tab ID, so a file has one editor and one draft per Worktree. Give each Terminal Tab to the one view that opened it: closing it ends its process, opening it from elsewhere presents that view, and closing, archiving or deleting a Chat ends its view with its Terminals, browsers and the services it started. The desktop first asks about unsaved files, then lists what still runs; cancelling ends nothing. Never stop a service whose Chat is unknown.
- Edit a sent message or rewind to it within its own Thread. Take the Provider back first. Then, in one transaction, move the replaced items to `chat_replaced_items` and send the edited message, or make the rewound one the Composer's draft. Hold the Chat in memory only, so a Provider failure or a crash leaves it unchanged and usable. Files the Agent changed stay as they are. [Rewind](apps/runtime/internal/runtime/chat_rewind.go)
- Let a local, idle Chat go on with another Provider. No Provider reads another's session, so the next Turn hands over the messages, newest commands and changed files the Provider has not seen, until it accepts a message. A Provider the Chat used before resumes its session there and gets only what it missed; a new session gets the whole Chat. Codex takes the handoff as history messages, the others as text in the message. Antigravity cuts a long message without an error, so it takes a long handoff in several. Keep the session left behind in `chat_past_sessions`, so the Chat still owns it, and never resume one that holds messages the Chat has taken back. Give a new Provider kind a stand-in in the switch tests, which run it against every other one. [Provider switch](apps/runtime/internal/runtime/chat_provider_switch.go)
- Start every agent process that works for a Worktree, background generation included, on the account chosen in the Chat, else the one set for its Project, else the instance's default. Go through `ResolveIn` or `WorktreeAccount`, never the default alone: a Project's work must not reach another account. For the same reason, a Chat of a Project with an account of its own never moves to another account by itself at a usage limit. SSH hosts keep their own accounts and know no Project's. [Project accounts](apps/runtime/internal/runtime/provider_account_projects.go)
- Let the agent of a main Chat read the main Chats of its Worktree, and any other local main Chat only while one of the user's own messages in the calling Chat references it. That message is the only record of the permission: do not store it elsewhere, and let a rewind or edit that removes the message end it. A child reads the Chat that made it, live, and what the user referenced in the Chat they started, but no other main Chat. Send a referenced Chat as its title and Thread ID, never its content. [Reading Chats](apps/runtime/internal/runtime/chat_read_thread.go)
- Never let a child made with `create_agent` do more without asking than its parent may. Another Provider's modes are matched by level; when even its strictest does more, ask the user once per Chat, unless its agent is on the user's list of models for certain work. The child inherits plan mode. Show and answer its requests in the Chat the user started, which alone counts as waiting for the user. Give a new Provider's modes a level. An entry with a name is a Hearthmate (伙伴) in the interface, a role or `profile` in code. Only the role itself gets its instructions, which never change for it. The asking agent sees its name, model and what it suits. A child keeps the name and instructions it began with, also once it is detached, while Chats show the avatar the role has now, or its last one once it is gone. Each role has a folder of its own, `hearthmates/<ID>` in the data directory, which the user may edit: a folder that can't be read must not affect the others, and what belongs to one role goes nowhere else. [Role folders](apps/runtime/internal/runtime/hearthmate_folders.go). A role's own Skills go to its agent at launch only, never into an agent's folders, beside the user's, and win over the same name. A new Provider needs a way to load them that reaches no other Chat. [Role Skills](apps/runtime/internal/runtime/hearthmate_skills.go) The same holds for a role's own MCP servers, in its `mcp.json`: no secret stays in that file, a command that the user has not seen in Hearth waits for a yes, and a server that can't start never stops a Turn. [Role MCP](apps/runtime/internal/runtime/hearthmate_mcp.go) Refuse a role that is gone or whose model can't be used, never replace it. [Child permissions and the list](apps/runtime/internal/runtime/chat_agent_models.go)
- Give a child the user's own words with each task, since an agent that hands over leaves things out. Hearth adds them itself, from the Chat the user started, newest first within a limit, with the attachments of the request at hand; a later task brings only what is new. Keep them in the message's document (`userMessages`), apart from the task, word for word and marked as background: the message shows only the task. A document with that entry, even an empty one, was written by an agent, so its text never counts as the user's. What a parent sends a child at work goes into the running Turn; settle all tasks of that Turn with its one result, and tell the parent when a message was not taken. [What a child is given](apps/runtime/internal/runtime/chat_agent_brief.go)
- Let the user decide how a plan goes on that they gave to another agent. Hearth writes the task from the plan and opens a Turn of the Chat that waits for the child, without a Provider Turn. Only a child that completed its Turn wakes the Chat's agent, to check the work and not to redo it. In every other end, a stop or a restart included, the same decision comes back with what happened (`ChatPlanRequest.Unfinished`), and whoever goes on is told of it. If the user skips that decision, the Chat's agent is told with the next message. [Handing a plan over](apps/runtime/internal/runtime/chat_plan_handoff.go)
- Tell an agent what is not the user's message, such as the Project's folders, the models for certain work, how a role works and what a side chat is for, through its Provider's own entry for system instructions, as XML, but only if it holds for the whole session. How to use a tool belongs in the tool's description. Never add it to the message, which shows as the user's words in the Provider's own apps. Leave out what changes while the Chat works: new instructions cost the Provider's cache of the conversation. A new Provider needs such an entry, and a check of what a resumed session does with changed instructions. One that keeps the old is told of a change once, beside the message if it can be, and the message is the only record that it knows. [Agent context](apps/runtime/internal/runtime/chat_agent_context.go)
- Keep Chats without a Project in the one hidden Project `contracts.StandaloneProjectID`, and leave it out of every Project list, picker and setting. Its home Worktree (`HomeWorktreeID`) holds only the new-chat page and the Terminals started there: never scan the home directory or claim a process for working under it. The first message creates the Chat's folder in `~/Documents/Hearth` and its Worktree; a failure keeps the draft. Deleting the Chat removes the folder only when it is empty. [Chat folders](apps/runtime/internal/runtime/chat_folders.go)
- Move toward the window split target, not yet built: give the window one right Sidebar whose layout (visibility, width, tool order) stays put when the focused Chat changes. Browser, iOS simulator, and Sidebar Terminals belong to the window and do not change with focus. A Sidebar Terminal keeps running in the Worktree it started in, until it is closed or that Worktree is removed. File explorer and Source Control show the focused Chat's Worktree, keeping expansion and selection per Worktree. [Window split and right Sidebar](docs/chat-ownership-model.md)
- When changing how Runtime finds a Terminal, key it by its Tab and pane IDs alone, not by the Worktree or view that shows it.
- Keep read-only Diff views mounted and full-width across right Sidebar and Source Control tab switches. Preserve file expansion, selection, and scroll state. Recover legacy Diff drafts in ordinary file tabs before removing their write ownership.
- A local checkout that is gone leaves the lists by itself once nothing of the user's is in it: no Chat, no unsaved file. Only what Hearth presents changes, never the record, because the disk may just be unmounted; the Worktree returns as itself. Decide that in `presentedAvailability` alone, and never delete a Worktree because its directory is missing. [Presented availability](apps/runtime/internal/runtime/sqlite_project_hosts.go)
- Run Project commands per Worktree, not per Chat: one live run per command, shared output Terminal by Tab ID, started without a view. Closing the output in a view leaves the command running; stop it from the commands menu. Never retire a command's output Tab, so it can run again. Removing the Project stops its commands, Terminals and services only once the person agrees to the ones listed.
- Run a command from an agent's reply through the same runs, with an ID made from its Chat, message and place. Offer it only for what is surely a complete command in a finished reply. Give its result, success or failure, to that Chat's agent once, after the current Turn. Wait for the person when the output held a suspected secret, and never send such output unmasked. Send nothing of a command the person stopped. Closing the Chat stops its commands with its other services. [Command results](apps/runtime/internal/runtime/script_handover.go)
- Quitting the desktop ends the Runtime too, unless the user chose to let it go on in the background: always, by the setting or while other devices may connect to this computer, or once, until its Chats finish. Then the desktop runs again without a window (`--background`), only to show the tray icon, which the window also shows if the user wants it always. An app update always ends the Runtime. Resolve dirty drafts before either. [Background mode](apps/desktop/cmd/workbench/background.go)
- The Runtime ignores `SIGINT` and handles `SIGTERM` for graceful shutdown.

## Testing

- Keep a test only when it proves a product or domain assumption: breaking that assumption must lose or corrupt user data, execute the wrong action, violate ownership or authorization, misrepresent completion, or break a required lifecycle boundary. State that assumption in the scenario; implementation correctness alone is not sufficient.
- Keep build, packaging, native dependency, signing, update, and release verification even when it checks a technical compatibility contract. Use `go build ./...` as the Desktop compilation gate.
- Extend the existing domain suite before creating a new test file. Keep distinct runtime environments and independently useful scenarios separate.
- Delete tests of copied constants, static configuration, exact copy, source-code spelling, component structure, layout, animation, focus choreography, and helper implementation details. Do not preserve these by renaming them as behavior tests. A mock call count alone does not prove a product assumption.
- Prefer the smallest test layer that proves the behavior; avoid repeating the same scenario across layers unless the integration adds a distinct failure mode. Run relevant existing checks and disclose unverified behavior.
- Prefer deletion when a scenario has no clear product assumption or repeats an assumption already proved at a smaller layer. Do not add tests merely to restore coverage numbers.
- For routine Desktop changes, run the changed packages' non-window Go tests without `-race`, plus build checks. Run the race-detector suite before pushing. Keep packaging and network-boundary verification opt-in and visible windows out of the default test command. Visible validation checks require `HEARTH_RUN_WINDOW_TESTS=1` before side effects. Keep manual demos separate from pass/fail suites. [Desktop verification](apps/desktop/README.md)

## Releases

- Release from GitHub Actions: a version tag builds and signs macOS, Windows and Linux and assembles a draft. Push a version tag or make a draft public only when the user asks. [Release guide](docs/desktop-updates.md)
- Keep signing keys in the GitHub environment `release` and on the release Mac. Do not export, copy or replace them, or loosen the branches and tags that environment allows, without the user's explicit approval. Never expose them to a pull request build.

## UI Design Principles

Avoid unnecessary secondary labels, descriptions, and redundant explanatory text. Let the layout communicate structure and meaning through visual hierarchy, grouping, spacing, alignment, typography, and clear control names.

Before adding any text, ask whether it provides essential information or merely repeats what the interface already communicates.

Prefer improving unclear layouts over adding explanatory paragraphs. Keep interfaces concise, purposeful, and visually balanced.

Preserve essential labels, accessibility, input constraints, error messages, and confirmation text for consequential actions. Never sacrifice usability for minimalism.

## Visual Tokens

- Use Desktop theme tokens and shared controls for surfaces, edges, interaction states, elevation, focus rings, and motion. Mark selection with a raised fill. Keep row rounding consistent in navigation, lists, menus, and pickers. [Desktop theme](apps/desktop/internal/ui/theme.go) · [Design tokens](apps/desktop/internal/design/tokens.go)
- Use the `foreground`, `muted-foreground`, and `faint-foreground` text tiers. Set `FontFeatures("tnum")` for counts, diff stats, token usage, durations, and times.
- Use the Desktop Hugeicons catalog and shared motion tokens. Respect reduced-motion preferences. [Desktop icons](apps/desktop/internal/icons/icons.go)

## Typography

- Use `Theme.UIFontSize` for product text, Markdown body and inline code, and CSV previews. Use `Theme.CodeFontSize` for source editing, fenced code, Notebook code cells, and Terminal output. Preserve semantic heading and formula scaling.
- Keep font-size preferences within the ranges defined by Desktop typography. Apply changes to mounted editors and Terminals while preserving undo, selection, view state, PTY sessions, and recovery state. [Desktop typography](apps/desktop/internal/design/typography.go)

## Entry Points

| Task | Path |
| ---- | ---- |
| Desktop lifecycle and windows | `apps/desktop/cmd/workbench/main.go` |
| Runtime startup and request routing | `apps/runtime/cmd/runtime` |
| Starting, finding and calling the Runtime | `apps/runtime/runtimeclient` |
| Requests from another computer | `apps/runtime/cmd/runtime/remote.go` |
| `hearth` commands and the Linux service | `apps/runtime/cmd/runtime/user_commands.go`, `service_linux.go` |
| Development packaging | `apps/desktop/scripts/dev.go` |
