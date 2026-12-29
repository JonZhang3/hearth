---
title: MCP
description: Give agents more tools. Set one up once, and several agents can use it.
---
## What MCP is {#about}

Agents use MCP to reach outside tools and data, such as a database or a design file. Many services and open source projects offer MCP servers.

If there is a [plugin](/docs/extend/plugin-list) for the service, use that instead. It needs no configuration.

## Add a server {#add}

1. Open **Settings → MCP** and click **Add MCP**.
2. Fill in the **Form**, or select **Import JSON** and paste the configuration from the service's documentation.
3. Choose which agents should use it, then save.

| Transport | What to enter |
| --- | --- |
| stdio | The command, arguments and environment variables. The server runs on your computer |
| HTTP | The URL and, if needed, request headers |

> A stdio server runs a program on your computer. Only add ones from sources you trust.

## Sign in {#authorize}

HTTP servers that need you to sign in show **Authorization required**. Click **Connect** and finish in the browser. With **Unified authorization**, you sign in once for all the agents you chose.

If the service asks for an OAuth application, enter the client details it gave you in **Configure OAuth application**.

## Manage {#manage}

The list also shows MCP servers you set up earlier in each agent. You can turn them on or off, edit them or uninstall them here.

Changes take effect in new chats or with your next message.

> Uninstalling removes the server from all agents that use it.
