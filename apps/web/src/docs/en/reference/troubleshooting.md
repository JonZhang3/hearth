---
title: Troubleshooting
description: Look here first when something doesn't work.
---
## An agent is unavailable {#agent-unavailable}

1. Open **Settings → Agents** and click the agent to see the reason.
2. Run its command in a terminal, such as `codex --version`, to check that it is installed and has the [version needed](/docs/agents#list).
3. If it works in a terminal but Hearth can't find it, enter the full path in **Binary path**. `which codex` in a terminal gives you the path. On Windows, use `where codex`.

## You are asked to sign in {#sign-in}

Your sign-in may have expired. Sign in again in **Settings → Agents**, or run the command shown there in a terminal. If you have several accounts, check which one the chat uses.

## You reached a usage limit {#limit}

Limits are set by the agent's provider. Wait until yours resets, use [another account](/docs/agents/accounts#choose), or [switch to another agent](/docs/chat/switch-agent) to continue.

## The agent doesn't see the latest changes {#stale}

- Check which worktree the chat is in. Files in different worktrees are separate.
- Check that you have saved the file in the editor.

## The built-in browser doesn't open {#browser}

On Ubuntu, use the DEB package. It comes with the AppArmor profile the browser needs. If that doesn't help, restart Hearth.

## Hearth is slow or uses a lot of memory {#slow}

Click the CPU and memory numbers at the bottom of the window to open the **Resource Manager** and see which worktree the processes belong to. There you can end all terminals or restart the local service. Your chats stay.

## You moved a project's folder {#moved}

Hearth looks for a project where it was. Move the folder back and its chats will work again.

## Report a problem {#report}

Tell us about your system, the version of Hearth, what you did and what you saw in [GitHub Issues](https://github.com/JonZhang3/hearth/issues).

> Before you post screenshots or logs, check them for keys, email addresses and anything else you don't want to be public.
