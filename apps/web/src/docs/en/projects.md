---
title: Add and manage projects
description: Add folders to Hearth, set their names, icons and commands, and remove projects you no longer need.
---
## Add a project {#add}

Click **Add project** next to “Projects” on the left, or press <kbd>⌘</kbd> <kbd>O</kbd> (<kbd>Ctrl</kbd> <kbd>O</kbd> on Windows and Linux). Then choose where it comes from:

- **Local Folder**: use a folder that is already on your computer.
- **Git URL**: clone a remote repository.
- **Create New Project**: make a new folder with a Git repository in it.

If a folder isn't a Git repository, you can choose **Open as Folder**. Chats, files, terminals and the browser all work, but source control and new worktrees don't. If you need those, choose **Initialize Git Repository**.

> Folders on SSH hosts can be projects too. See [Connect a host](/docs/remote/connect).

## Name, icon and order {#edit}

Select **Edit project** in the project's menu to change its name and icon. The name is only for display and doesn't change the folder.

Use the buttons at the top of the menu to pin a project or move it up and down, or drag projects into the order you want.

## Commands {#commands}

Save commands such as starting a site or running tests to a project, and run them with one click.

1. Select **Add Command** in the project's menu.
2. Choose **Auto-discover** to see the commands in the project's configuration, or **Manual** to enter one yourself.
3. Use the command menu at the top of the window to run, stop or restart it and to see its output.

When a command starts a local site, its port appears in the menu. Click it to open the site in the built-in browser.

## Remove a project {#remove}

Select **Remove project** in the project's menu. The files on disk, the worktrees and the chats all stay. Add the same folder again to bring everything back.

> Removing a project stops its running agents, terminals and commands.
