---
title: Basics
description: Project, worktree, chat and tab are four words you will see throughout Hearth.
---
## Project {#project}

A project is a folder on your computer or a remote host. It can be a code repository or just some documents. Projects are listed on the left, each with its chats below it.

You can also start a chat that doesn't belong to any project.

## Chat {#chat}

A chat is one task. It keeps your conversation with the agent and remembers the tabs you opened for it.

Different chats can use different agents and work at the same time. The list on the left shows which ones are still working and which are waiting for you.

## Worktree {#worktree}

A worktree is where a chat reads and writes files. Usually that is the project's folder, which several chats can share.

When two tasks change the same files, give one of the chats a new worktree. It is another copy of the files of the same Git repository with a branch of its own. The changes don't affect each other, and you merge them when you're done.

To make one, click the worktree's name below the message box in a new chat and turn on **New worktree**.

> Only Git repositories can have new worktrees. All chats in a plain folder share that folder.

## Tab {#tab}

Files, terminals, web pages and changes open as tabs in the current chat. Another chat shows its own tabs, and when you come back everything is where you left it.

## How they fit together {#together}

| Name | What it is | Example |
| --- | --- | --- |
| Project | A folder | `website` |
| Worktree | A copy of the project's files with its own branch | `main`, `feat/contact` |
| Chat | A task in a worktree | “Add a contact form to the home page” |
| Tab | Something open in a chat | `index.html`, a terminal |
