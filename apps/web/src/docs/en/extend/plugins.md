---
title: Use plugins
description: Connect the online services you use, so that every agent can read and work with what is in them.
---
## Connect a service {#connect}

Plugins let agents use what you have in other services, such as issues on GitHub or pages in Notion. Connect once, and all agents on this computer can use it.

1. Open **Settings → Plugins** and choose a plugin.
2. Click **Connect**, sign in in the browser and give your consent.
3. If the service supports **Read-only access**, agents can only read at first. Turn it off on the plugin's page when an agent should make changes.

![The list of plugins in Settings](./plugins.png)

See [Available plugins](/docs/extend/plugin-list) for the services you can connect.

## Use it in a chat {#use}

Say what you need, and the agent picks the right tools. To name a plugin, choose it with `@` in your message, for example: “@Notion find last week's meeting notes and make a to-do list from them.”

The plugins a chat has used are shown in its **Summary**.

> Agents load plugins when they start. A plugin you have just connected works from your next message on. Agents in a terminal need to be restarted.

## Decide what it may do {#permissions}

- **Read-only access**: the service itself refuses all changes. It is a good choice if you only want to look things up. Not every service has it.
- **Tool permissions**: under **Tools** on the plugin's page, choose for a group of tools or a single one:

| Option | Meaning |
| --- | --- |
| Always allow | Used without asking |
| As in the chat | Follows the chat's permissions. This is the default |
| Always ask | Asks you first, even if the chat has full access |
| Off | No agent can use it |

## Use several accounts {#accounts}

Select **Add another account** on the plugin's page to connect, say, a personal and a work account. Agents see the name of each account, and you can choose one with `@`.

## If you already have a connection {#own}

If an agent is already connected to the same service in another way, it uses the plugin's connection once you connect the plugin. Under **Connection each agent uses** on the plugin's page, you can change this back for each agent. Antigravity and Grok Build always load their own connections as well.

## Update and remove {#manage}

The Skills that come with a plugin only change when you select **Update**. You can **View changes** first, and go back to the previous version afterwards.

**Disconnect** signs you out. **Remove** also deletes the plugin's Skills.

> Plugins only work with agents on this computer. Chats on SSH hosts can't use them.
