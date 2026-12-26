<p align="center">
  <img src="apps/desktop/internal/assets/app-icon/Hearth.png" width="112" alt="Hearth logo">
</p>

<h1 align="center">Hearth</h1>

<p align="center">
  A native desktop workspace for coding agents.<br>
  Run several agents side by side, and review and commit their work in one window.
</p>

<p align="center">
  <a href="https://github.com/JonZhang3/hearth/releases/latest">Download</a> ·
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#build-from-source">Build from source</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

![Hearth with a Chat, its Project list and Source Control](docs/images/workspace.png)

Hearth keeps your Projects, Chats, terminals, files, Git changes and web previews together. It works with the coding agents you already use, and each task keeps its own Tabs and running processes while you switch between them. The app is written in Go and draws its own native interface with [MyGo](https://github.com/egoist/mygo).

## Features

- **Several agents at once.** Give each task its own Chat, and its own Git Worktree when tasks change the same repository.
- **Switch agents within a Chat.** Hand a local Chat to another agent. It receives the conversation so far.
- **Side chats and branches.** Ask a question without interrupting the main Chat, or branch a Chat into a new one.
- **Review and commit.** Read diffs, stage files, generate a commit message, commit, push, and browse history and branches.
- **Terminals.** Run shells, Project commands and agent CLIs next to the Chat.
- **Files.** Edit code, and preview Markdown, PDF, notebooks, CSV tables, images and video.
- **Built-in browser.** Open your local site, select an element or draw on the page, and send the annotation to an agent.
- **SSH hosts.** Work on remote Projects with their files, terminals, Git and Chats. Hearth forwards ports and reconnects after a dropped connection.
- **MCP and Skills.** Manage MCP servers and Skills for your agents in Settings.
- **Accounts and quota.** Save several accounts and see how much of their limits is used, for agents that support it.
- **iOS Simulator.** Preview and control a simulator in a Tab, on macOS 15 or later with Xcode.

The interface is available in English, Simplified Chinese, Traditional Chinese and Japanese, with light and dark themes and shortcuts you can change.

## Supported agents

| Agent | Command | Oldest version for Chats |
| --- | --- | --- |
| [Codex](https://github.com/openai/codex) | `codex` | 0.145.0 |
| [Claude Code](https://code.claude.com/docs) | `claude` | 2.1.197 |
| [OpenCode](https://opencode.ai) | `opencode` | Any 1.x, or 2.4.0 |
| [Pi](https://pi.dev) | `pi` | Any; 0.80.4 or later recommended |
| [Antigravity CLI](https://antigravity.google) | `agy` | 1.5.28 |

Hearth uses the agents installed on your computer. **Settings → Agents** can install a missing one through npm or Bun, except Antigravity CLI, which you install yourself. Sign in with an account or API key that the agent accepts. Models, limits and prices depend on the agent and its service.

## Install

Hearth runs on macOS 13 or later, Windows and Linux, each on x64 and ARM64.

**macOS and Linux**

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

**Windows (PowerShell)**

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

Or download an installer from the [latest release](https://github.com/JonZhang3/hearth/releases/latest):

| System | x64 | ARM64 |
| --- | --- | --- |
| macOS | `hearth-<version>-amd64.dmg` (Intel) | `hearth-<version>-arm64.dmg` (Apple silicon) |
| Windows | `hearth-setup-<version>-amd64.exe` | `hearth-setup-<version>-arm64.exe` |
| Debian, Ubuntu | `hearth_<version>_amd64.deb` | `hearth_<version>_arm64.deb` |
| Fedora and other RPM systems | `hearth-<version>-1.x86_64.rpm` | `hearth-<version>-1.aarch64.rpm` |

- **Windows:** the installer is not signed yet, so SmartScreen warns about it. Choose **More info**, then **Run anyway**. Smart App Control can block it.
- **Ubuntu:** prefer the `.deb` package. It includes the AppArmor profile that the built-in browser needs on systems that restrict user namespaces.
- **Updates:** Hearth checks for new versions and shows them in **Settings → General**. On macOS and Windows it downloads and installs them. On Linux it opens the download page.

## Quick start

1. **Add a Project.** Choose a local folder, clone a Git URL, or create a new Project. You can also start a Chat without one.
2. **Choose an agent and model** below the message box. To keep a task apart from your current files, turn on **New worktree**.
3. **Send your first message.** Type `/` for commands and `@` to refer to files.
4. **Review the result.** Open **Source Control** in the right sidebar, check the diff, then commit.

## Build from source

You need the Go version declared in [go.mod](go.mod). The built-in browser also needs CMake and the C++ toolchain of your system, plus `bzip2` and `binutils` on Linux.

```sh
git clone https://github.com/JonZhang3/hearth.git
cd hearth
go run ./apps/desktop/scripts dev
```

The first build downloads the browser engine, so it takes longer than later ones. Development builds keep their data in `~/.hearth-dev`, apart from an installed Hearth.

| Task | Command |
| --- | --- |
| Generate Desktop resources | `go generate ./...` |
| Build | `go build ./...` |
| Test the changed package while editing | `go test ./<package> -run <Test>` |
| Test with the race detector before pushing | `go test -race ./...` |
| Lint | `golangci-lint run ./...` |
| Build the development bundle | `go run ./apps/desktop/scripts dev --build-only` |
| Build signed release artifacts | `go run ./apps/desktop/scripts release` |
| Build SSH Relay for all supported targets | `go run ./apps/desktop/scripts relay --all` |

| Path | Contents |
| --- | --- |
| `apps/desktop` | Desktop app, Runtime, SSH Relay, interface and packaging |
| `internal/contracts` | Messages and validation shared across processes |
| `internal/core` | Domain rules |
| `internal/mcphost` | MCP host contracts and transport |
| `docs` | Design notes, guides and the website |

Read the [Desktop development guide](apps/desktop/README.md) for platform setup and verification, and the [Desktop release guide](docs/desktop-updates.md) for signed installers and updates.

## Feedback

Report bugs and request features in [GitHub Issues](https://github.com/JonZhang3/hearth/issues). For a bug, include your system, the Hearth version, and the steps to reproduce it.

## License

Copyright 2026 Jon.

Hearth is licensed under the [Apache License 2.0](LICENSE).
Third-party dependencies and assets remain under their respective licenses. See [NOTICE](NOTICE).
