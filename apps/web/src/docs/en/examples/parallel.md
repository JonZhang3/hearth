---
title: Work on two features at once
description: One chat adds a feature, another fixes a problem, and you merge both.
---
You want to add a contact form to a site, and its navigation has a problem too. You can do both at once. The site's code needs to be a Git repository.

## Start the first task {#first}

1. Start a chat in the project.
2. Click the worktree's name below the message box and turn on **New worktree**.
3. Send: “Add a contact form with name, email and message, and check the format of the email address.”

## Start the second task {#second}

You don't have to wait. Start another chat, turn on **New worktree** again and send: “On phones, the menu can't be closed once it's open. Find out why and fix it.”

Each chat works in its own folder and branch. The list on the left shows which one is still working and which is waiting for you.

## Check each one {#review}

In each chat:

1. Click **View changes** to see what changed.
2. Have the agent start the site and try it in the built-in browser. If both worktrees run it at the same time, ask for different ports.
3. When you're happy, commit in **Source Control**.

## Merge {#merge}

Start a chat in the main worktree and send:

```text
Merge the contact form branch and the navigation fix branch into this one.
If there are conflicts, keep the changes from both. Then run the tests.
```

You can also push the two branches and create a PR for each on GitHub.

## Clean up {#clean}

Archive both chats, then remove the two worktrees in **Edit project** and select **Delete local branch**.

> If both tasks change the same lines, or one depends on the other, it is usually faster to do them one after the other.
