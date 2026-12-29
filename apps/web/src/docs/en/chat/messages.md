---
title: Send messages
description: Attach files, refer to files and chats, use commands, and add to a request while the agent is working.
---
## Send and add more {#send}

Press <kbd>↵</kbd> to send your message and <kbd>⇧</kbd> <kbd>↵</kbd> for a new line. Inside a list, quote or code block, <kbd>↵</kbd> continues on the next line.

You can also send messages while the agent is working. It sees them during the current turn, which is useful for adding a requirement or correcting its course. To stop it right away, press <kbd>Esc</kbd>.

When the message box is empty, press <kbd>↑</kbd> to bring back messages you sent before. After a reply, a gray suggestion may appear in the box. Press <kbd>Tab</kbd> to use it.

## Queue messages {#queue}

If the agent should finish what it is doing first, press <kbd>⌘</kbd> <kbd>↵</kbd> (<kbd>Ctrl</kbd> <kbd>↵</kbd> on Windows and Linux). Your messages wait above the message box and are sent in order. Click the line that says how many are queued to open the list.

You can move a queued message back to the message box to edit it, delete it, or pause the whole queue.

![Two messages queued above the message box until the agent finishes its current task](./queue.png)

> The queue pauses by itself when you stop the agent, a turn fails, or a plan is waiting for you. Click **Continue sending** when you're ready.

## Attach files and images {#attachments}

Drag files to the message box, or paste files and images. You can also click `+` and select **Upload attachments**.

A message can have up to 100 files. Up to 8 of them can be images, each no larger than 10 MiB.

## Refer to things with @ {#mention}

Type `@` and part of a name to search. You can refer to:

- **Files**: files and folders in the current project. The agent reads them as needed.
- **Chats**: other chats, including those in other projects. The agent reads them only when it needs to.
- **Plugins**: services you have connected.
- **Agents**: hand part of the work to another agent. See [Subagents](/docs/chat/subagents).

![Typing @ lists agents, files and chats](./mention.png)

> You can only refer to chats on this computer, not those on SSH hosts.

## Use commands with / {#commands}

Type `/` or click `+` to see the commands, Skills and plugins the current agent can use. These are the most common:

| Command | What it does |
| --- | --- |
| Plan mode | Proposes a plan first and starts after you confirm |
| Reasoning effort | Sets how long the model thinks before it answers |
| Fast mode | Responds faster and uses more of your quota. Only some models have it |
| Side chat | Asks a question without interrupting the current chat |
| Init | Has the agent create `AGENTS.md` with notes about this project |
| Compact | Summarizes the conversation so far to free up context |
| Clear chat | Starts over in a new chat and keeps the current one |

## Compact the context {#compact}

A model can only see so much at a time. This is called its context. In a long chat, use **Compact** to turn the earlier part into a summary and continue from there. The full conversation stays in the chat, and you can scroll back to it at any time.

**Compact** works with Codex, Claude Code, OpenCode and Pi while the agent is idle. If you are moving on to something else, a new chat is the better choice.
