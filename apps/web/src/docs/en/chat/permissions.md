---
title: Plans and permissions
description: What an agent may do by itself, and when it asks you first.
---
## Choose permissions {#modes}

Should the agent ask you before it changes files, runs commands or uses the internet? Choose below the message box. Each chat can have its own setting.

The options differ between agents:

| Agent | Permission | Meaning |
| --- | --- | --- |
| Codex | Ask for approval | Asks before it edits files outside the worktree or uses the internet |
| | Approve for me | Asks only when an action may be unsafe |
| | Full access | Can use the internet and any file on your computer |
| Claude Code | Manual | Always asks before making changes |
| | Accept edits | Accepts all file edits automatically |
| | Auto | Claude handles permission decisions |
| | Bypass permissions | Can change or delete files without asking |
| Antigravity | Manual | Always asks before making changes |
| | Accept edits | Accepts all file edits automatically |
| | Auto | Antigravity handles permission decisions |
| Grok Build | Manual | Always asks before making changes |
| | Auto | Grok handles permission decisions |
| | Always approve | Can change files and run commands without asking |
| OpenCode | Request approval | Asks before tools perform operations |
| | Approve edits | Doesn't ask about files, but still asks about commands, network and outside access |
| | Full access | Can use all tools without asking |
| Pi | Read-only tools | Can only read and search files |
| | Full tool access | Can use all tools without approval |

> If you're not sure, start with an option that asks you. **Full access**, **Bypass permissions** and **Always approve** don't ask again, so use them where a mistake can be undone, such as a Git project with everything committed.

> Grok Build also follows the permission settings of Claude Code. If the default mode there accepts edits or skips permissions, Grok Build may change files without asking even in **Manual**.

## Answer a request {#approvals}

When an agent needs your approval, a request appears in the chat with the command it wants to run or the file it wants to change.

![An agent asks to run a command and waits for approval](./approval.png)

- **Allow once**: approves only this one.
- **Allow for this session**: doesn't ask again about the same kind of action in this chat.
- **Allow always**: doesn't ask again about matching actions from now on.
- **Decline**: doesn't run it. The agent tries another way or stops.

The agent decides which options a request has, so you won't always see all of them.

## Answer a question {#questions}

When an agent isn't sure, it asks you. Choose an answer or write your own, then click **Submit answers**. If you don't want to answer, click **Skip** and it will use its own judgment.

## See a plan first {#plan}

Use plan mode for larger tasks, or when you want to agree on the approach first. The agent only looks at your material, changes nothing, and gives you a plan at the end.

1. Press <kbd>⇧</kbd> <kbd>Tab</kbd>, or select **Plan mode** in the `/` menu.
2. Say what you want done and send it.
3. Read the plan, then select **Yes, implement this plan** or **Yes, implement in a new Chat**.

![A plan with four steps and the question whether to implement it](./plan.png)

If the plan needs changes, write what you think and the agent will revise it. Implementing it in a new chat takes only the plan along, which helps after a long discussion.

> Codex, Claude Code, OpenCode, Antigravity and Grok Build support plan mode. Pi doesn't.
