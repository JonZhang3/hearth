---
title: Subagents
description: Let the current agent hand parts of the work to others and bring the results together in one chat.
---
## Hand work to another agent {#delegate}

Choose an agent with `@` in your message and say what it should do. For example:

- “@Codex check the dates and amounts in this contract and list the problems for me.”
- “Let @Claude Code write the introduction while you do the layout.”

The current agent hands out the work and continues when the results are in. The agent you named runs as a subagent, and you can follow its progress in the current chat.

![Handing a contract to Codex with @, after which the current agent sums up the result](./delegate.mp4)

In the `@` menu, press <kbd>↵</kbd> to use the agent with the model and reasoning effort from last time. Press <kbd>→</kbd> to choose another model, once more to choose the reasoning effort, and <kbd>←</kbd> to go back.

## Say what each model is good at {#models}

If you often give the same kind of work to the same model, write it down once and you won't have to ask every time.

1. Open **Settings → Subagents** and click **Add model**.
2. Choose a model on the left.
3. On the right, say what it is good for, such as “Translate documents” or “Generate images”.

![The Subagents page in Settings, with models on the left and what they are good for on the right](./agent-models.png)

When such work comes up, the current agent hands it to that model without asking. What you say in a chat takes priority over this setting.

## Follow the progress {#progress}

Each subagent has a line with its name, model, task and what it is doing. Click it to see everything it did.

When a subagent needs approval or has a question, the request appears on its own line, and you answer it there.

![Three subagents at work, one of them waiting for approval](./subagents.png)

A subagent's menu has these options:

- **Stop**: ends what it is doing.
- **Detach**: makes it a chat of its own that no longer belongs to this one.
- **Archive**: puts it away. The record in the chat stays.

## Use separate worktrees {#worktree}

Subagents that change the same files at the same time can get in each other's way. In a Git project, you can ask for “a separate worktree for each subagent”. Each then works in its own branch and folder, and the current agent merges the results.

When you archive such a subagent, its branch and worktree are deleted only if the current chat already has all of its changes. Otherwise they are kept.

## Limits {#limits}

- A subagent never has more permissions than the current chat. If the chat is in plan mode, its subagents only plan too.
- Up to 8 subagents can work at the same time in a chat.
- Chats on SSH hosts can't use separate worktrees.
- Each subagent uses the quota of its own account.
