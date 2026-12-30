---
title: Use worktrees
description: Let several chats change the same project without getting in each other's way.
---
## When you need them {#when}

Say one chat is adding a form while another fixes the navigation. By default they share the project's folder and can get in each other's way. Give one of them a new worktree, and it has its own copy of the files and its own branch until you merge.

If you do one thing at a time, or only read, you don't need one.

> Worktrees are a feature of Git. Plain folders can't have them.

## Create one {#create}

1. Open a new chat and click the worktree's name below the message box.
2. Turn on **New worktree** and choose a base branch if needed.
3. Send your first message. Hearth creates the worktree and branch, and the agent starts working in it.

![Turning on New worktree in a new chat](./worktree.png)

To choose the name and branch yourself, or to use an existing local branch, select **Create with options…**.

After the first message, the chat stays in this worktree.

> A new worktree only has files that are committed to Git. Uncommitted changes and files that Git ignores, such as dependencies and local configuration, aren't copied. Ask the agent to install the dependencies again if needed.

## Projects with several repositories {#repositories}

A new worktree starts with a copy of the main folder only. Hearth adds the other repositories when something in them needs to change. With **Create with options…**, you can also select them under **Repositories** in advance.

## Where the files are {#location}

Hearth keeps the worktrees it creates in `hearth/work` in your home folder, sorted by project. They are ordinary Git worktrees that you can open with other tools.

## Merge the result {#merge}

When you're done, bring the changes back to the main branch in one of these ways:

- Commit and push the branch, then create a PR on GitHub.
- In a chat in the main worktree, tell the agent: “Merge the `feat/contact` branch into this one.”
- In **Source Control** in the main worktree, select **Merge into Current Branch** for that branch.

## Remove one {#remove}

1. Select **Edit project** in the project's menu and find **Worktrees**.
2. Select **Remove Worktree** in the worktree's menu.
3. Choose whether to also **Delete worktree directory** and **Delete local branch**.

If the worktree has several repositories, they are removed together.

If there are uncommitted changes, unsaved files, or agents and terminals still running, take care of them first. The main worktree can't be removed.

The chats stay, and you can still read them.
