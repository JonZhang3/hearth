---
title: Switch agents
description: Change agents in the middle of a chat without explaining everything again.
---
## When to switch {#when}

- One agent has reached its limit and another should take over.
- You want another agent to check or improve the result.
- You started with the wrong agent.

If you only want to hand over part of the work, [subagents](/docs/chat/subagents) or [Hearthmates](/docs/chat/hearthmates) are a better fit, because the current agent stays in charge.

## Switch {#switch}

1. Wait until the agent has finished, or stop it.
2. Open the agent and model menu below the message box and choose a model of another agent.
3. Click **Switch** when asked, then send your next message.

![Switching from Claude Code to Codex, which then works on the same summary](./switch.mp4)

Another model of the same agent needs no confirmation. Your next message will use it.

## What the new agent knows {#handover}

It knows what was said, which commands ran last and which files were changed. You don't have to explain it again.

- In a long chat, the most recent part comes first. The rest stays in the chat, and the new agent can read it when needed.
- If you switch back later, the first agent resumes its own session and gets what was added in the meantime.

## Limits {#limits}

- Once you have switched and sent a message, you can't edit or rewind to earlier ones. To keep that option, [branch](/docs/chat/branches#fork) into a new chat first and switch there.
- Permissions differ between agents, so check them below the message box after switching.
- Chats on SSH hosts and side chats can't switch agents.
