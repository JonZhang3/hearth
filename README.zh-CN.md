<p align="center">
  <img src="apps/desktop/internal/assets/app-icon/Hearth.png" width="112" alt="Hearth 图标">
</p>

<h1 align="center">Hearth</h1>

<p align="center">
  面向编程智能体的原生桌面工作台。<br>
  让多个智能体同时推进任务，在同一个窗口里检查并提交改动。
</p>

<p align="center">
  <a href="https://github.com/JonZhang3/hearth/releases/latest">下载</a> ·
  <a href="#安装">安装</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#从源码构建">从源码构建</a> ·
  <a href="README.md">English</a>
</p>

![Hearth 主界面：项目列表、聊天和源代码管理](docs/images/workspace.zh-CN.png)

Hearth 把项目、聊天、终端、文件、Git 改动和网页预览放在一起，直接使用你已有的编程智能体。切换任务时，每个任务的标签页和运行中的进程都会保留。应用用 Go 编写，界面由 [MyGo](https://github.com/egoist/mygo) 原生绘制。

## 主要功能

- **多个智能体并行。** 每个任务使用独立的聊天。多个任务要改同一个仓库时，可以各用一个 Git 工作树（Worktree）。
- **聊天中途切换智能体。** 把本地聊天交给另一个智能体继续，它会收到之前的对话内容。
- **侧聊和分叉。** 提问时不打断主聊天，也可以从现有聊天分叉出一个新聊天。
- **检查与提交。** 查看差异、暂存文件、生成提交消息、提交、推送，浏览历史和分支。
- **终端。** 在聊天旁边运行 Shell、项目命令和智能体 CLI。
- **文件。** 编辑代码，预览 Markdown、PDF、Notebook、CSV 表格、图片和视频。
- **内置浏览器。** 打开本地网站，选中元素或直接在页面上画标注，再发送给智能体。
- **SSH 主机。** 处理远程项目的文件、终端、Git 和聊天。支持端口转发，断线后自动重连。
- **MCP 和 Skills。** 在设置中统一管理各个智能体的 MCP 服务器和 Skills。
- **账号与额度。** 保存多个账号，查看额度用量，仅限支持这些功能的智能体。
- **iOS 模拟器。** 在标签页里预览和操作模拟器，需要 macOS 15 或更高版本以及 Xcode。

界面支持英文、简体中文、繁体中文和日文，提供浅色和深色主题，快捷键可以自定义。

## 支持的智能体

| 智能体 | 命令 | 聊天所需的最低版本 |
| --- | --- | --- |
| [Codex](https://github.com/openai/codex) | `codex` | 0.145.0 |
| [Claude Code](https://code.claude.com/docs) | `claude` | 2.1.197 |
| [OpenCode](https://opencode.ai) | `opencode` | 任意 1.x，或 2.4.0 |
| [Pi](https://pi.dev) | `pi` | 不限，建议 0.80.4 或更高 |
| [Antigravity CLI](https://antigravity.google) | `agy` | 1.5.28 |

Hearth 使用电脑上已安装的智能体，缺少的可以在 **设置 → 智能体** 中通过 npm 或 Bun 安装；Antigravity CLI 需要自行安装。登录方式为智能体支持的账号或 API Key。可用模型、额度和费用由智能体及其服务商决定。

## 安装

支持 macOS 13 或更高版本、Windows 和 Linux，均提供 x64 和 ARM64 版本。

**macOS 和 Linux**

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

**Windows（PowerShell）**

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

也可以从[最新版本](https://github.com/JonZhang3/hearth/releases/latest)下载安装包：

| 系统 | x64 | ARM64 |
| --- | --- | --- |
| macOS | `hearth-<version>-amd64.dmg`（Intel） | `hearth-<version>-arm64.dmg`（Apple 芯片） |
| Windows | `hearth-setup-<version>-amd64.exe` | `hearth-setup-<version>-arm64.exe` |
| Debian、Ubuntu | `hearth_<version>_amd64.deb` | `hearth_<version>_arm64.deb` |
| Fedora 等 RPM 系统 | `hearth-<version>-1.x86_64.rpm` | `hearth-<version>-1.aarch64.rpm` |

- **Windows：** 安装包暂未签名，SmartScreen 会发出警告。请依次选择 **更多信息** 和 **仍要运行**。智能应用控制可能会阻止安装。
- **Ubuntu：** 建议使用 `.deb` 安装包。部分系统限制用户命名空间，内置浏览器需要安装包附带的 AppArmor 配置才能运行。
- **更新：** Hearth 会检查新版本，并显示在 **设置 → 通用** 中。macOS 和 Windows 可以在应用内下载并安装，Linux 会打开下载页面。

## 快速开始

1. **添加项目。** 选择本地文件夹、克隆 Git 地址，或新建项目。不添加项目也可以直接聊天。
2. **选择智能体和模型。** 选项在输入框下方。想让任务和当前文件互不影响，可以打开 **新建工作树**。
3. **发送第一条消息。** 输入 `/` 使用命令，输入 `@` 引用文件。
4. **检查结果。** 在右侧边栏打开 **源代码管理**，查看差异后提交。

## 从源码构建

需要 [go.mod](go.mod) 中声明的 Go 版本。内置浏览器还需要 CMake 和系统的 C++ 工具链，Linux 上另需 `bzip2` 和 `binutils`。

```sh
git clone https://github.com/JonZhang3/hearth.git
cd hearth
go run ./apps/desktop/scripts dev
```

首次构建会下载浏览器引擎，耗时比之后更长。开发版的数据保存在 `~/.hearth-dev`，与已安装的 Hearth 分开。

| 任务 | 命令 |
| --- | --- |
| 生成桌面端资源 | `go generate ./...` |
| 构建 | `go build ./...` |
| 编辑时测试改动的包 | `go test ./<package> -run <Test>` |
| 推送前运行竞态检测 | `go test -race ./...` |
| 代码检查 | `golangci-lint run ./...` |
| 构建开发版应用 | `go run ./apps/desktop/scripts dev --build-only` |
| 构建签名的发布文件 | `go run ./apps/desktop/scripts release` |
| 构建所有平台的 SSH Relay | `go run ./apps/desktop/scripts relay --all` |

| 路径 | 内容 |
| --- | --- |
| `apps/desktop` | 桌面应用、Runtime、SSH Relay、界面和打包 |
| `internal/contracts` | 进程间共用的消息和校验 |
| `internal/core` | 领域规则 |
| `internal/mcphost` | MCP 宿主的协议和传输 |
| `docs` | 设计说明、指南和官网 |

平台环境和验证方法见[桌面端开发指南](apps/desktop/README.md)，签名安装包和更新见[桌面端发布指南](docs/desktop-updates.md)。两份文档均为英文。

## 反馈

问题和功能建议请提交到 [GitHub Issues](https://github.com/JonZhang3/hearth/issues)。反馈问题时，请附上系统、Hearth 版本和复现步骤。

## 许可证

Copyright 2026 Jon.

Hearth 使用 [Apache License 2.0](LICENSE) 许可证。
第三方依赖和资源遵循各自的许可证，见 [NOTICE](NOTICE)。
