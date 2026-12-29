---
title: 安装与更新
description: Hearth 支持 macOS、Windows 和 Linux，均有 x64 和 ARM64 版本。
---
## macOS {#macos}

需要 macOS 13 或更高版本。在[首页](https://ifhearth.dev/zh-CN#download)下载 DMG，打开后把 Hearth 拖到“应用程序”文件夹。Apple 芯片选择 Apple 版本，Intel 芯片选择 Intel 版本。

也可以在终端中安装，命令会自动选择合适的版本：

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

## Windows {#windows}

在[首页](https://ifhearth.dev/zh-CN#download)下载 EXE 安装程序并运行，或者在 PowerShell 中执行：

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

安装程序暂时没有签名，Windows 可能会发出警告。请依次选择**更多信息**和**仍要运行**。如果开启了“智能应用控制”，它可能会直接阻止安装。

## Linux {#linux}

| 系统 | 建议的方式 |
| --- | --- |
| Ubuntu、Debian | DEB 安装包 |
| Fedora 等 | RPM 安装包 |
| 其他 | 下面的命令，安装在当前用户的目录里 |

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

> 在 Ubuntu 上请优先使用 DEB。内置浏览器可能需要它附带的 AppArmor 配置。

如果安装后提示缺少 WebKitGTK，请运行提示中给出的命令。

## 更新 {#update}

Hearth 会自动检查新版本。有新版本时，左下角的“设置”旁会出现更新按钮，点击后下载，完成后再点击一次重启更新。也可以在**设置 → 通用**中操作。

在 Linux 上，Hearth 会提示有新版本并打开下载页面，由你安装新的版本。

> 更新可能会升级本地数据的格式。升级后，旧版本的 Hearth 无法再打开这些数据。

## 卸载 {#uninstall}

- **macOS**：退出 Hearth，把它从“应用程序”移到废纸篓。
- **Windows**：在系统设置的应用列表中卸载 Hearth。
- **Linux**：使用安装包的，用系统的包管理器卸载；使用命令安装的，运行下面的命令。

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh -s -- --uninstall
```

卸载不会删除设置和聊天记录，它们保存在用户目录的 `.hearth` 文件夹里。重新安装后可以继续使用。
