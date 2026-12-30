---
title: Add and manage projects
description: Add a folder when an agent should work with your files.
---
## Add a project {#add}

1. Click **Add project** next to “Projects” on the left, or press <kbd>⌘</kbd> <kbd>O</kbd> (<kbd>Ctrl</kbd> <kbd>O</kbd> on Windows and Linux).
2. Click **Add from this computer** and choose a folder. The name is filled in for you, and you can change it.
3. Click **Add project** at the bottom right.

![Adding a project with two folders, website and api](./projects/add.png)

If the files aren't on this computer, click the arrow beside **Add from this computer** for other ways:

- **Clone from URL**: download a repository from GitHub or a similar site.
- **New folder**: start from scratch, with a new Git repository.
- **Add from a remote host**: use a folder on an SSH host. See [Connect a host](/docs/remote/connect).

You can add more than one. See [Several folders](/docs/projects/folders).

> A folder doesn't have to be a Git repository. Chats, files, terminals and the browser all work, but source control and new worktrees don't. If you need those, click **Initialize Git Repository** when you add it.

## Name, icon and order {#edit}

Select **Edit project** in the project's menu to change its name and icon. The name is only for display and doesn't change the folder.

Use the buttons at the top of the menu to pin a project or move it up and down, or drag projects into the order you want.

## Commands {#commands}

Save commands such as starting a site or running tests to a project, and run them with one click.

1. Select **Add Command** in the project's menu.
2. Choose **Auto-discover** to see the commands in the project's configuration, or **Manual** to enter one yourself.
3. Use the command menu at the top of the window to run, stop or restart it and to see its output.

If a project has several folders, you can choose which one each command runs in.

When a command starts a local site, its port appears in the menu. Click it to open the site in the built-in browser.

## After you move or rename a folder {#moved}

If you move or rename a folder outside Hearth, Hearth can't find it any more. Your chats are still there. Show Hearth the new place to continue them:

1. Click **Choose folder again** in the notice in the chat or in the project's menu.
2. Select the folder where it is now.

![A chat says that the project's folder is missing, with a button to choose it again](./projects/moved.png)

The chats, worktrees, name and settings stay the same. If other projects from the same place moved too, Hearth offers to relink them as well.

> Claude Code and Codex may ask again whether you trust the folder when you use them in a terminal. For projects on SSH hosts, you can't choose the folder again.

## Remove a project {#remove}

Select **Remove project** in the project's menu. The files on disk, the worktrees and the chats all stay. Add the same folder again to bring everything back.

> Removing a project stops its running agents, terminals and commands.
