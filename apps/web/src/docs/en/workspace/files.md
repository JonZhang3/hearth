---
title: Files
description: Read and edit files next to your chat, or send a part of one to the agent.
---
## Browse {#browse}

Open **Files** in the side panel to see all files of the current worktree. Right-click a file or folder to create, rename, copy its path, move it to the trash, or open it in another app.

In **More Actions**, choose whether to show dotfiles and files that Git ignores.

If the project has several folders, choose which one to show at the top.

## Edit and save {#edit}

Edit right in the tab and press <kbd>⌘</kbd> <kbd>S</kbd> (<kbd>Ctrl</kbd> <kbd>S</kbd> on Windows and Linux) to save. If you don't want to save by hand, turn on **Auto Save** in **Settings → General**.

When the agent changes a file you are editing, Hearth doesn't overwrite your version. It shows **File changed on disk** instead. You can **Compare** the two versions first, then decide whether to reload or overwrite.

## Preview {#preview}

| Type | Shown as |
| --- | --- |
| Markdown | Preview, source, or both side by side |
| CSV, TSV | Table or source |
| Jupyter notebook | Preview or source |
| PDF | Page by page |
| Image | Directly |
| Video | Plays in the tab |

You can open other formats in an app on your computer from the right-click menu.

## Send to the agent {#send}

- To have the agent work on a whole file, refer to it with `@` in your message.
- To have it look at only one part, select the text in the source, right-click and choose **Add to Chat**.
