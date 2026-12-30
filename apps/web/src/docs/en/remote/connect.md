---
title: Connect a host
description: Work with files on a server or another computer over SSH.
---
## Add a host {#add}

1. Open **Settings → SSH Hosts** and click **Add host**.
2. Enter a name, the host's address, a user name and the port. To sign in with a key, choose the key file under **Advanced**.
3. Click **Connect**, check the host's fingerprint and select **Trust host**.

![The dialog for adding a host](./host.png)

Hosts that are already in `~/.ssh/config` can be added with **Import SSH config**, without entering them again.

> Hosts can run Linux, macOS or Windows, on x64 or ARM64.

## Sign in without a password {#passwordless}

When you edit a host, you can turn on **Automatically configure SSH passwordless login**. Hearth creates a key for this purpose and installs its public part on the host. You may need to enter the password once.

When you no longer need it, select **Revoke passwordless authorization** before you remove the host.

## The service on the host {#service}

The first time you connect, Hearth installs a service on the host that runs terminals and agents. All its files are in `.hearth/remote` in the home folder there, and it needs no administrator rights.

Use **Manage service** on the host to see its status, restart, update or uninstall it.

## Add a project {#project}

- **The files are only on the host**: click **Add project**, choose **Add from a remote host** in the menu beside **Add from this computer**, then choose the host and a folder on it.
- **You have the same project on this computer**: select **Add folder → Add from a remote host** in its menu and choose the repository on the host. When you start a chat, you can then choose whether it works on this computer or the host.

## If you can't connect {#failed}

- Run `ssh user@host` in a terminal to check that your system's SSH can connect.
- If you have to go through a jump host, enter it under **Advanced**.
- If Hearth says the host key has changed, check with the host's administrator before you trust it again.
