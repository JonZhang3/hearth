---
title: First steps
description: Connect an agent, add a folder and hand over your first task.
---
## Connect an agent {#agents}

When you open Hearth for the first time, you choose a language and an appearance, and then see the agents you can use. Those marked **Signed in** are ready. One is enough.

![The list of agents on first launch: Claude Code is signed in, others can be installed](./agents.png)

- If an agent isn't installed, click **Install**.
- If Codex or Claude Code shows **Not signed in**, click **Sign in** and finish in the browser.
- For other agents that need you to sign in, click **Copy command** and run it in a terminal.

> You can install, sign in to or turn off agents later in **Settings → Agents**.

## Add a folder {#project}

Agents work in a folder you choose. Hearth calls such a folder a project.

![Add your first project: Local Folder, Git URL, Create New Project](./project.png)

1. Select **Local Folder**.
2. Choose the folder with your material or code.
3. If Hearth says it isn't a Git repository, select **Open as Folder**. To keep a record of every change, select **Initialize Git Repository**.

If you don't have a folder yet, select **Create New Project**. If your code is on GitHub or a similar site, select **Git URL** to clone it.

> You can also click **Add Later**. A chat without a project gets a folder of its own in `Documents/Hearth` in your home folder.

## Hand over a task {#message}

Click **New Chat** at the top left. Check the project, model and permissions below the message box, say in plain words what you want done, and press <kbd>↵</kbd> to send. For example:

- “Look through this folder and tell me what's in it.”
- “Turn the meeting notes into a one-page summary and save it as summary.md.”
- “Add a contact form to the home page.”

Type `@` to refer to a file, or `/` to use a command.

When the agent needs your approval, for example before it runs a command, it asks in the chat. The permissions below the message box decide how often it asks.

![After the message is sent, the agent reads three interview notes and writes a summary. “View changes” shows the new file line by line](./first-task.mp4)

## Check the result {#result}

File names in a reply can be clicked. When the agent has changed files, they are listed below the reply. Click **View changes** to go through them line by line.

If the project is a Git repository, open **Source Control** on the right to check all changes and commit them.

If something isn't right, say so in the same chat and the agent will keep working on it.
