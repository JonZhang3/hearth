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

![Hearth with a Chat and its Project list](docs/images/workspace.png)

Hearth brings Chats, terminals, files, Git changes and web previews into one window, and works with the coding agents you already use. Running processes continue while you switch between tasks.

## Features

- **Several agents at once:** one Chat per task, each in its own Git worktree if you like.
- **Switch agents midway:** continue the same Chat with another agent, which receives the conversation so far.
- **Review and commit:** read diffs, stage, generate a commit message, commit and push.
- **Terminals and files:** run commands, edit code, and preview Markdown, PDF, images and more.
- **Built-in browser:** preview your local site, annotate the page, and send it to an agent.
- **Remote Projects over SSH:** work with the files, terminals, Git and Chats of another host.
- **MCP and Skills:** manage the extensions of your agents in one place.
- **iOS Simulator:** preview and control it in a Tab, on macOS 15 or later with Xcode.

## Supported agents

| Agent | Minimum version |
| --- | --- |
| [Codex](https://github.com/openai/codex) | 0.145.0 |
| [Claude Code](https://code.claude.com/docs) | 2.1.197 |
| [OpenCode](https://opencode.ai) | 1.x; 2.4.0 for 2.x |
| [Pi](https://pi.dev) | Any |
| [Antigravity CLI](https://antigravity.google) | 1.5.28 |
| [Grok Build](https://x.ai/cli) | 1.0.116 |

Hearth uses the agents installed on your computer, with your own account or API key. Prices and limits depend on their services.

## Install

Hearth runs on macOS 13 or later, Windows and Linux, on x64 and ARM64.

macOS and Linux:

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

Or download a DMG, EXE, DEB or RPM from the [latest release](https://github.com/JonZhang3/hearth/releases/latest). On Ubuntu, prefer the DEB: the built-in browser may need the AppArmor profile it includes.

The Windows installer is not signed yet. If Windows warns about it, choose **More info**, then **Run anyway**.

## Quick start

1. Add a local folder, or clone a Git repository.
2. Choose an agent and model below the message box.
3. Send a message. Type `/` for commands and `@` to refer to files.
4. Review and commit the changes in **Source Control** in the right sidebar.

## Build from source

You need the Go version declared in [go.mod](go.mod), CMake and the C++ toolchain of your system, plus `bzip2` and `binutils` on Linux.

```sh
git clone https://github.com/JonZhang3/hearth.git
cd hearth
cp .env.example .env
go run ./apps/desktop/scripts dev
```

`.env` holds the addresses, the plugin key and the app ID that a build uses. The values in [.env.example](.env.example) are those of the official release; change them in `.env` to run your own website and [server](apps/server/README.md).

See the [development guide](apps/desktop/README.md) for tests, lint and platform setup, and the [release guide](docs/desktop-updates.md) for packaging and releases.

## Feedback

Report bugs and request features in [GitHub Issues](https://github.com/JonZhang3/hearth/issues).

## License

Licensed under the [Apache License 2.0](LICENSE). Third-party dependencies and assets remain under their respective licenses, see [NOTICE](NOTICE).
