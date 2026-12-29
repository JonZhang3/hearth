---
title: Terminal
description: Run commands next to your chat, or use an agent's own command line interface.
---
## Open a terminal {#open}

Press <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>T</kbd> (<kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>T</kbd> on Windows and Linux), or click `+` in the side panel and select **New Terminal**. It uses your default shell and starts in the folder of the current worktree.

Programs in a terminal keep running when you switch chats. Closing the tab stops the running command, and Hearth asks you to confirm first.

## Run commands from a reply {#reply}

When a reply contains a command, click **Run command** on the code block. There is no need to copy it to a terminal.

- The command runs in the current worktree. Click **View output in Terminal** to follow it.
- When it ends, the result goes to the agent, which can continue from there.
- If the output seems to contain a secret, it is masked first and waits until you click **Give to agent**. The same goes for commands you stop yourself.

![A command's output in a terminal in the side panel](./terminal.png)

> Read a command before you run it and make sure it does what you expect.

## Links and file paths {#links}

Hold <kbd>⌘</kbd> (<kbd>Ctrl</kbd> on Windows and Linux) and click an address in the terminal to open it in the built-in browser. Hold <kbd>⇧</kbd> as well to use your system browser. File paths open the same way.

## Use an agent's command line interface {#agents}

If you prefer the command line, you can use agents directly in Hearth's terminal. Click `+` next to a project and select the agent's name in the menu.

It appears in the list on the left, which shows whether it is working or waiting for you. It uses the account, plugins and MCP servers you chose in Hearth.

To change to a chat later, continue with [Resume Agent session](/docs/chat/history#resume).
