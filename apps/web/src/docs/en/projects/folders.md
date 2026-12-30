---
title: Several folders
description: Keep the site and its API in separate folders, and change both in one chat.
---
## When to put folders together {#when}

If a task often involves several folders, put them in one project. Say the site is in `website` and its API in `api`. A contact form needs changes in both, and you only have to ask once: “Add a contact form to the site, and the API for it.”

Folders that have nothing to do with each other are easier to find as separate projects.

## Add folders {#add}

- **In a new project**: click **Add project**, then **Add from this computer**. You can select several folders at once.
- **In a project you have**: select **Add folder** in the project's menu.

If the folder you choose has several repositories in it, Hearth lists those instead, and you can leave out the ones you don't need. To use it as one plain folder, click the button at the bottom left that adds only that folder.

A folder can be in several projects. Each project keeps its own chats.

> A folder and another one inside it can't be in the same project.

## The main folder {#main}

New chats start in the main folder, which is the first one you added. To change it, select **Edit project** in the project's menu, find the folder under **Source folders** and choose **Set as main folder**.

## See and commit changes {#changes}

The files an agent changed are listed below its reply, grouped by repository.

![Changed files below a reply, listed separately for website and api](./folders.png)

**Files** and **Source Control** show one folder at a time. Switch between them at the top. Commit each repository separately.

## Use worktrees {#worktree}

When you turn on **New worktree** in a new chat, only the main folder gets its own copy at first. Hearth adds another repository when the agent needs to change it, so the ones you don't touch take up no extra space.

To add one earlier, switch to that repository in **Source Control** or **Files** and click **Add now**.

Plain folders have no worktrees, so the agent changes the original files there.

## Folders on hosts {#remote}

A project can have folders on this computer and on SSH hosts, one for each host.

A chat works either on this computer, with all the folders here, or on one host, with only the folder there.

## Remove a folder {#remove}

Select **Edit project**, find the folder under **Source folders** and choose **Remove from project**. The files on disk stay. A project needs at least one folder.
