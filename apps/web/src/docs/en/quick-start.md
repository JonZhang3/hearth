---
title: First steps
description: Get one agent ready, and you can start chatting.
---
## Get an agent ready {#agents}

When you open Hearth for the first time, you choose a language and an appearance, and then see the list of agents. Those marked **Signed in** are ready. One is enough.

![The list of agents on first launch: Claude Code is signed in, others can be installed](./agents.png)

- If an agent isn't installed, click **Install**.
- If Codex or Claude Code shows **Not signed in**, click **Sign in** and finish in the browser.
- For other agents that need you to sign in, click **Copy command** and run it in a terminal.

Next, Hearth offers to add a project. If you just want to try things out, click **Add Later**.

> You can install, sign in to or turn off agents later in **Settings → Agents**.

## Send your first message {#message}

Click **New Chat** at the top left, write what you want done and press <kbd>↵</kbd> to send. For example:

- “Make a timer page with 25 minutes of work and 5 minutes of rest.”
- “Find out what is worth seeing in Lisbon and plan two days there.”
- “Explain compound interest on one page and save it as a Word file.”

The model and permissions are below the message box. The defaults are fine to start with. The agent may ask you before it runs a command. Read it, then decide.

## Work with your own files {#project}

To let an agent see your documents or code, add the folder they are in. Hearth calls this a project.

Click **Add project** next to “Projects” on the left and choose one:

- **Local Folder**: the files are already on your computer.
- **Git URL**: the code is on GitHub or a similar site, and you want to clone it.
- **Create New Project**: start with an empty folder.

![Add your first project: Local Folder, Git URL, Create New Project](./project.png)

If Hearth says the folder isn't a Git repository, **Open as Folder** is all you need. To keep a record of every change, select **Initialize Git Repository** instead.

Then start a chat in the project and ask, for example:

- “Look through this folder and tell me what's in it.”
- “Turn the meeting notes into a one-page summary and save it as summary.md.”
- “Add a contact form to the home page.”

To point the agent to a certain file, type `@` and find it.

![After the message is sent, the agent reads three interview notes and writes a summary. “View changes” shows the new file line by line](./first-task.mp4)

> Files made in a chat without a project are in `Documents/Hearth` in your home folder.

## Look at the result {#result}

Click a file name in a reply to open it. When the agent has changed files, they are listed below the reply, and **View changes** shows them line by line.

If something isn't right, say so in the same chat and the agent will keep working on it.

If the project is a Git repository, you can [commit](/docs/review/commit) the result in **Source Control** on the right.
