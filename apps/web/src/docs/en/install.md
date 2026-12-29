---
title: Install and update
description: Hearth runs on macOS, Windows and Linux, each on x64 and ARM64.
---
## macOS {#macos}

You need macOS 13 or later. Download the DMG from the [home page](https://ifhearth.dev/en#download), open it and drag Hearth to the Applications folder. Choose the Apple version for Apple silicon and the Intel version for Intel chips.

You can also install it from a terminal. The command picks the right version:

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

## Windows {#windows}

Download the EXE installer from the [home page](https://ifhearth.dev/en#download) and run it, or use PowerShell:

```powershell
irm https://github.com/JonZhang3/hearth/releases/latest/download/install.ps1 | iex
```

The installer isn't signed yet, so Windows may show a warning. Select **More info**, then **Run anyway**. If Smart App Control is on, it may block the installer entirely.

## Linux {#linux}

| System | Recommended |
| --- | --- |
| Ubuntu, Debian | DEB package |
| Fedora and similar | RPM package |
| Others | The command below, which installs into your home folder |

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh
```

> On Ubuntu, prefer the DEB package. The built-in browser may need the AppArmor profile that comes with it.

If Hearth reports that WebKitGTK is missing after installation, run the command it shows.

## Update {#update}

Hearth checks for new versions by itself. When there is one, an update button appears next to Settings at the bottom left. Click it to download the update, then click again to restart and install it. You can do the same in **Settings → General**.

On Linux, Hearth tells you about the new version and opens the download page, and you install it yourself.

> An update may change the format of your local data. After that, older versions of Hearth can't open it.

## Uninstall {#uninstall}

- **macOS**: quit Hearth and move it from Applications to the Trash.
- **Windows**: uninstall Hearth from the list of apps in the system settings.
- **Linux**: if you installed a package, remove it with your package manager. If you used the command, run this one:

```sh
curl -fsSL https://github.com/JonZhang3/hearth/releases/latest/download/install.sh | sh -s -- --uninstall
```

Uninstalling keeps your settings and chats. They are in the `.hearth` folder in your home folder, and you can continue with them after installing Hearth again.
