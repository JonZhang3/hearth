---
title: Available plugins
description: The services you can connect today, and what to know about each.
---
## GitHub {#github}

Read and manage repositories, issues, PRs and workflows.

- When you connect, Hearth shows a code. Click **Copy and open GitHub** and enter it on the page.
- After signing in, you choose which repositories agents can access. You can change this later with **Choose repositories** on the plugin's page.
- Read-only access is available.

For example: “List the open PRs in the `shop` repository and say what each one is waiting for.”

## Notion {#notion}

Search your workspace, create and edit pages, and manage databases.

- Each sign-in connects one workspace. If you use several, add an account for each.
- There is no read-only access. To limit changes, set **Write and delete** under **Tools** to **Always ask** or **Off**.

For example: “Use the material in this folder to write a progress update under the project page in Notion.”

## Cloudflare {#cloudflare}

Build and deploy Workers, and manage storage, domains and other resources. It comes with Skills from Cloudflare.

When an agent needs more access, a notice appears in the chat. Click **Allow** to continue.

For example: “Deploy this project to Cloudflare Workers.”

## Supabase {#supabase}

Manage projects and tables, query data and look at your configuration. It comes with Skills from Supabase and has read-only access.

For example: “Check the access rules of the database for possible security problems.”

> When you connect a database or a production environment, start with read-only access. Allow changes once you're happy with how the agent works.

## Other services {#others}

If a service isn't listed here but offers MCP, you can add it yourself. See [MCP](/docs/extend/mcp).
