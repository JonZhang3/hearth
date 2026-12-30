---
title: Review changes
description: See what the agent changed line by line, and undo what you don't like.
---
## The latest changes {#last-turn}

When the agent has changed files, they are listed below its reply with the number of added and removed lines. Click **View changes** to open the full diff in a tab.

![A diff tab with the files changed in the last turn](./changes.png)

If the project has several repositories, the changes are grouped by repository.

> With some agents, changes made by commands can't always be counted. The list then shows **Partial changes**. **Source Control** always has the complete result.

## Choose what to see {#scope}

At the top of the diff tab, choose which changes to look at:

- **Last turn**: what changed in the agent's latest reply.
- **Uncommitted**: everything not committed yet, or only **Unstaged** or **Staged** changes.
- **Committed**: the commits of this branch, all together or one at a time.

## Read a diff {#read}

Use the toolbar to switch between side by side and inline. In **More diff options**, you can ignore whitespace, wrap lines, highlight changed words, or show the whole file.

For images and PDFs, the old and new versions are shown side by side.

Choose the layout to start with in **Settings → Git & Source Control**.

## If you don't like it {#discard}

- Tell the agent what to change and let it continue.
- Open the file and edit it yourself.
- Select **Discard changes** in **Source Control** for one file or all of them.

> **Discard changes** goes back to the last commit and can't be undone. New files are deleted.
