---
title: Work on a host
description: It is much like working on your own computer. This page covers what is different.
---
## Agents {#agents}

Agents run on the host, with the programs installed and the accounts signed in there.

1. Install the agent in a terminal on the host.
2. Sign in as it tells you to. On a host without a browser, it usually shows an address that you can open on your own computer.
3. Go back to **Settings → SSH Hosts** and check under **Host Agents and accounts** that it is ready.

## If the connection ends {#disconnect}

When you close Hearth, shut your laptop or lose the network, terminals and agents on the host keep running. Connect again to see what happened in the meantime.

## Web pages and ports {#ports}

You can open a site running on the host in the built-in browser. Just enter `localhost` and the port.

If other programs need it too, click **Add forward** under **Port forwarding** to connect a port of the host to your computer.

## Transfer files {#files}

Right-click in **Files** in the side panel to upload files or folders, or to download them to your computer.

> Hosts have no trash. Files you delete there can't be restored.

## What is different {#differences}

These features only work on your own computer for now:

- Plugins.
- Switching agents within a chat.
- Compacting the context.
- Referring to other chats with `@`.
- Resuming agent sessions.
- Hearthmates.
- Separate worktrees for subagents.
- Several folders in one chat.
- Choosing a folder again after it was moved.
- A default account for a project.
