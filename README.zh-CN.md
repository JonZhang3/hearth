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

![Hearth 主界面：项目列表和聊天](docs/images/workspace.zh-CN.png)

Hearth 把聊天、终端、文件、Git 改动和网页预览放在一个窗口里，直接使用你已有的编程智能体。切换任务时，运行中的进程不会中断。

## 主要功能

- **多个智能体并行：** 每个任务一个聊天，可以各用独立的 Git 工作树。
- **中途切换智能体：** 换一个智能体继续同一个聊天，之前的对话会一起交接。
- **检查与提交：** 查看差异、暂存、生成提交消息、提交和推送。
- **终端与文件：** 运行命令，编辑代码，预览 Markdown、PDF 和图片等文件。
- **内置浏览器：** 预览本地网站，在页面上标注后发送给智能体。
- **SSH 远程项目：** 在本机处理远程主机上的文件、终端、Git 和聊天。
- **MCP 和 Skills：** 在一个地方管理各个智能体的扩展。
- **iOS 模拟器：** 在标签页里预览和操作，需要 macOS 15 或更高版本以及 Xcode。

## 支持的智能体

| 智能体 | 所需最低版本 |
| --- | --- |
| [Codex](https://github.com/openai/codex) | 0.145.0 |
| [Claude Code](https://code.claude.com/docs) | 2.1.197 |
| [OpenCode](https://opencode.ai) | 1.x；2.x 为 2.4.0 |
| [Pi](https://pi.dev) | 不限 |
| [Antigravity CLI](https://antigravity.google) | 1.5.28 |
| [Grok Build](https://x.ai/cli) | 1.0.116 |

Hearth 使用电脑上已安装的智能体，以及你自己的账号或 API Key。费用和额度由对应的服务商决定。

## 安装

支持 macOS 13 或更高版本、Windows 和 Linux，均提供 x64 和 ARM64 版本。

macOS 和 Linux：

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

Windows（PowerShell）：

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

也可以从[最新版本](https://github.com/JonZhang3/hearth/releases/latest)下载 DMG、EXE、DEB 或 RPM 安装包。Ubuntu 建议使用 DEB，内置浏览器可能需要它附带的 AppArmor 配置。

Windows 安装包暂未签名。如果系统发出警告，请依次选择 **更多信息** 和 **仍要运行**。

## 快速开始

1. 添加本地文件夹，或克隆一个 Git 仓库。
2. 在输入框下方选择智能体和模型。
3. 发送消息。输入 `/` 使用命令，输入 `@` 引用文件。
4. 在右侧边栏的 **源代码管理** 中检查改动并提交。

## 从源码构建

需要 [go.mod](go.mod) 中声明的 Go 版本、CMake 和系统的 C++ 工具链，Linux 上另需 `bzip2` 和 `binutils`。

```sh
git clone https://github.com/JonZhang3/hearth.git
cd hearth
cp .env.example .env
go run ./apps/desktop/scripts dev
```

`.env` 保存构建使用的域名、插件公钥和应用 ID。[.env.example](.env.example) 中是官方版本的值；如需使用自己部署的官网和[后台服务](apps/server/README.md)，请在 `.env` 中修改。

测试、代码检查和平台环境见[开发指南](apps/desktop/README.md)，打包和发布见[发布指南](docs/desktop-updates.md)。

## 反馈

问题和功能建议请提交到 [GitHub Issues](https://github.com/JonZhang3/hearth/issues)。

## 许可证

使用 [Apache License 2.0](LICENSE) 许可证。第三方依赖和资源遵循各自的许可证，见 [NOTICE](NOTICE)。
