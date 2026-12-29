---
title: Data and privacy
description: Where your data is, and what is sent elsewhere.
---
## Where it is {#location}

| What | Where |
| --- | --- |
| Chats, settings and other app data | `.hearth` in your home folder |
| New worktrees | `hearth/work` in your home folder |
| Files from chats without a project | `Documents/Hearth` in your home folder |
| Data on SSH hosts | `.hearth/remote` in the home folder of the host |

The files of a project always stay in their folder. Hearth doesn't make another copy.

## Configuration files {#files}

In `.hearth`, `config.toml` has most of your settings and `keybindings.json` the shortcuts you changed. You can edit them directly or sync them to other computers.

If something in them is wrong, Hearth tells you which entry it can't use. Your other settings still apply.

## What leaves your computer {#network}

You don't need an account to use Hearth, and your chats and files aren't sent to Hearth's servers. These things do go out:

- **What you send to an agent** goes from the agent to its provider, such as OpenAI or Anthropic. The provider's terms and privacy policy apply.
- **Plugins and MCP servers** receive what an agent passes to them when it uses them.
- **Hearth itself** goes online to check for updates, get the list of plugins, look up account usage, and show avatars and link previews.
- **The built-in browser** connects to the sites you open. If you search in its address bar, the text goes to Google.

See the [privacy notice](https://ifhearth.dev/en/privacy) for details.

## Passwords and keys {#secrets}

Sign-ins of plugins and MCP servers are encrypted, and the key is in your system's keychain. If Linux has no keyring available, a local key file is used instead, and **Settings → MCP** tells you so.

## Back up {#backup}

Quit Hearth and copy the whole `.hearth` folder to keep your chats and settings. To restore them, put it back in your home folder and open it with the same or a newer version.

> The files of your projects aren't in this folder. Back them up separately.
