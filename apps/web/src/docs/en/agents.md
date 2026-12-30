---
title: Supported agents
description: How to install and sign in to the six agents, and how they differ.
---
## The agents {#list}

One is enough to start, or use a different agent in each chat. You sign in with your own accounts.

| Agent | Version needed | Sign in |
| --- | --- | --- |
| Codex | 0.145.0 or later | In Hearth |
| Claude Code | 2.1.197 or later | In Hearth |
| OpenCode | 1.x, or 2.x from 2.4.0 | In a terminal, or add a custom provider |
| Pi | Any | Add an account, or add a custom provider |
| Antigravity | 1.5.28 or later | In a terminal |
| Grok Build | 1.0.116 or later | In a terminal |

You can install all six with **Install** in **Settings → Agents**. Codex, Claude Code, OpenCode and Pi need npm or Bun on your computer. Antigravity and Grok Build use their official install scripts. If you install an agent yourself in a terminal, click **Refresh** afterwards.

> The Grok Build installer takes over the `agent` command. If you use Cursor's command line, `agent` opens Grok Build afterwards.

## Install, update and turn off {#manage}

Open **Settings → Agents** and click an agent to see its status.

- **Install and update**: **Update** appears when there is a new version. Some installations can only be updated in a terminal. In that case, you can copy the update command.
- **Turn off**: when you turn off **Enabled**, the agent disappears from the model list. Its chats stay.
- **Agent not found**: if it is installed in an unusual place, enter the full path in **Binary path**.

## Differences {#differences}

Messages, attachments, approvals, side chats and switching agents work with all six. These features differ:

| Feature | Codex | Claude Code | OpenCode | Pi | Antigravity | Grok Build |
| --- | --- | --- | --- | --- | --- | --- |
| Plan mode | Yes | Yes | Yes | No | Yes | Yes |
| Compact the context | Yes | Yes | Yes | Yes | No | No |
| Several accounts | Yes | Yes | No | Yes | Yes | Yes |
| Account usage | Yes | Yes | No | No | Yes | Yes |
| Custom providers | No | No | Yes | Yes | No | No |
