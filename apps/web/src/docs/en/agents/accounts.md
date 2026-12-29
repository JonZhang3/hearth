---
title: Accounts and usage
description: Add several accounts, choose one for a chat or project, and see how much you have left.
---
## Add an account {#add}

Hearth can keep several accounts for Codex, Claude Code, Pi and Grok Build, such as one for work and one for yourself.

1. Open **Settings → Agents**, choose an agent and find **Accounts**.
2. Click **Add account**.
3. Follow the steps to sign in in the browser.

![The accounts of Codex, one for work and one personal](./accounts.png)

The **System account** is the one you signed in to in a terminal. Hearth doesn't change it.

## Choose which account to use {#choose}

You can choose in three places. The first ones take priority:

1. **This chat**: choose an account in the chat's **Summary**. It is used from your next message on, and the conversation stays.
2. **The project**: select **Set as project default** in the same menu, and new chats in this project use that account.
3. **The default account**: select **Set as default** in the list of accounts in **Settings → Agents**. All other new chats and terminals use it.

> Projects on SSH hosts can't have a default account of their own.

## Accounts for Antigravity {#antigravity}

Antigravity has only one sign-in per computer. When you switch accounts, every Antigravity on the computer changes with it.

1. Click **Save current account** in **Settings → Agents → Antigravity**.
2. Run `agy` in a terminal, enter `/logout`, and sign in to another account.
3. Go back to Hearth and click **Save current account** again.

From then on, click **Switch** to change between the saved accounts.

## See your usage {#quota}

The bottom of the window shows what is left for Codex, Claude Code, Antigravity and Grok Build. Click it to see each period with its remaining share and reset time, or to refresh.

Usage is refreshed regularly. If you turn off **Refresh account usage automatically** in **Settings → Agents**, Hearth only checks when it starts, when you open the usage panel, or when you refresh.

The limits are set by each provider. Hearth only shows them and charges nothing itself.

## Remove an account {#remove}

Select **Remove** in the account's menu. Hearth deletes the sign-in it saved, and chats and terminals using the account stop. Projects that had it as their default use the default account instead.
