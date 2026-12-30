---
title: Basics
description: Chat, project, tab and worktree are four words you will see often.
---
## Chat {#chat}

Start a chat for each task. What you and the agent said, and the files and pages you opened for it, all stay in that chat.

Several chats can work at the same time, each with its own agent. The list on the left shows which ones are still working and which are waiting for you.

## Project {#project}

A project is your folder, with code, documents or anything else. In a chat in that project, the agent can see those files. If a task needs several folders, you can [put them in one project](/docs/projects/folders).

Projects are listed on the left with their chats below them. If a task has nothing to do with your files, start a chat without a project.

## Tab {#tab}

Files, terminals, web pages and changes open as tabs. Each chat has its own, and when you come back to it everything is where you left it.

## Worktree {#worktree}

Two chats that change the same files can get in each other's way. Give one of them a new worktree: another copy of the files of the same Git repository, with a branch of its own. Each chat changes its own copy, and you merge them in the end.

In a new chat, click the worktree's name below the message box and turn on **New worktree**. Otherwise you can ignore it, and the chat uses the project's folder.

> Only Git repositories can have new worktrees.

## How they fit together {#together}

| Name | What it is | Example |
| --- | --- | --- |
| Chat | A task | “Add a contact form to the home page” |
| Project | One or more folders | `website` |
| Tab | Something open in a chat | `index.html`, a terminal |
| Worktree | Another copy of the project's files with its own branch | `main`, `feat/contact` |
