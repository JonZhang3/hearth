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

安装程序还没有签名，Windows 可能会弹出警告，依次选择**更多信息**和**仍要运行**即可。如果开着“智能应用控制”，安装可能会被直接拦下。

## Linux {#linux}

| 系统 | 建议的方式 |
| --- | --- |
| Ubuntu、Debian | DEB 安装包 |
| Fedora 等 | RPM 安装包 |
| 其他 | 下面的命令，安装在当前用户的目录里 |

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

> 在 Ubuntu 上最好用 DEB，内置浏览器可能需要它附带的 AppArmor 配置。

安装后如果提示缺少 WebKitGTK，运行提示里的命令。

## 更新 {#update}

有新版本时，左下角的“设置”旁会出现更新按钮。点一次下载，下载完再点一次，重启后就是新版本。在**设置 → 通用**中也可以更新。

在 Linux 上，Hearth 会打开下载页面，需要自己安装新版本。

> 更新后，本地数据的格式可能会变，旧版本的 Hearth 就打不开了。

## 卸载 {#uninstall}

- **macOS**：退出 Hearth，把它从“应用程序”移到废纸篓。
- **Windows**：在系统设置的应用列表中卸载 Hearth。
- **Linux**：使用安装包的，用系统的包管理器卸载；使用命令安装的，运行下面的命令。

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh -s -- --uninstall
```

设置和聊天记录不会被删除，它们在用户目录的 `.hearth` 文件夹里，重新安装后还能接着用。
