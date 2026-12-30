---
title: Commit and push
description: When the work is done, commit it, push it and create a PR.
---
## Commit {#commit}

1. Press <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>G</kbd> (<kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>G</kbd> on Windows and Linux) to open **Source Control**.
2. Click `+` next to the files you want to commit to stage them, or select **Stage all changes**.
3. Write a commit message and click **Commit**.

![Staged files and a commit message in Source Control](./commit.png)

If the project has several repositories, switch between them at the top and commit each one separately.

The menu next to the button also has **Commit All**, **Commit & Push**, **Commit & Sync** and **Amend**.

## Generate a commit message {#message}

Click **Generate commit message** and a model describes the changes for you. You can edit the text before you commit.

Before you use it for the first time, choose a **Commit-message model** in **Settings → Git & Source Control**. On the same page, use **Commit-message prompt** for your own rules, such as “One sentence that says why”.

## Branches {#branch}

Click the branch name to switch, create or publish a branch. Commit your changes and wait for the agent to finish before you switch.

In the commit history, you can search by message, author and date, see what each commit changed, and create a branch or tag from it.

## Push and create a PR {#push}

- The first time you push a new branch, select **Publish Branch**. After that, use **Push**, **Pull** or **Sync**.
- If the project is on GitHub, you can select **Create / view PR** in the branch menu of the chat's **Summary** after pushing. Hearth opens the page on GitHub in your browser.

Hearth uses the Git on your computer and the way it signs in. If you're told you don't have permission to push, first check that `git push` works in a terminal.

## Resolve conflicts {#conflicts}

When a merge or rebase runs into conflicts, the files are listed separately. Edit them yourself, or tell the agent: “Resolve the merge conflicts and keep the changes from both sides.” Once everything looks right, stage the files and select **Continue**. To give up, select **Abort**.
