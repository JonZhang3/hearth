---
title: Connect a host
description: Connect to a remote host over SSH and open projects on it.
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

- **Open a project on the host**: when you add a project, choose the host and a folder on it.
- **Connect the host to a project you have**: select **SSH host** in the menu of a local project, then choose a repository on the host or clone one there. When you start a chat, you can then choose whether it works on this computer or the host.

## If you can't connect {#failed}

- Run `ssh user@host` in a terminal to check that your system's SSH can connect.
- If you have to go through a jump host, enter it under **Advanced**.
- If Hearth says the host key has changed, check with the host's administrator before you trust it again.
