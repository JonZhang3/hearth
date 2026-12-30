---
title: Hearthmates
description: Give the work you do often to the same helper, without explaining it every time.
---
## Set one up {#add}

Say you often have code reviewed, and each time you add “only report problems, don't change anything”. Set up a Hearthmate called Reviewer, give it that rule once, and just call it from then on.

1. Open **Settings → Hearthmates**.
2. The first time, you can start with an example: Reviewer, Translator, Researcher or Designer. Or click **Add Hearthmate** and fill it in yourself.
3. Change whatever you like. It is saved as you go.

![Four Hearthmates in Settings: Reviewer, Translator, Researcher and Designer](./hearthmates.png)

| Field | What to enter |
| --- | --- |
| Name | What you call it in a chat. Each name can be used once |
| Suited for | One sentence, such as “Translates documents and interface text” |
| Model | The agent and model it works with |
| How to work | Optional. Rules it follows every time, such as “Give a source link for every conclusion” |

Click the avatar to choose another one or upload your own picture.

![Reviewer's name, what it is suited for, its model and how it should work](./hearthmate-edit.png)

## Ask it for help {#use}

- Type `@` and choose its name: “@Translator put these instructions into Spanish.”
- Or just say the name: “Have Reviewer look at these changes.”
- Or say nothing. When work suits a Hearthmate, the current agent hands it over by itself.

![Giving Reviewer and Translator a task each with @, after which the current agent sums up the results](./hearthmates.mp4)

When it is done, the current agent tells you the result. You follow its progress and answer its requests in the current chat, as with [subagents](/docs/chat/subagents#progress).

## Write good rules {#instructions}

The more specific the rules, the more consistent the results. For a Hearthmate that checks contracts, you could write:

```text
Only report problems, don't change the text.
Check amounts and dates first, then the penalty clauses.
Give the page for each problem, and sort them by severity.
If there are none, say so.
```

> These rules aren't permissions. A Hearthmate told not to change the text will normally leave it alone. To be sure, choose [permissions](/docs/chat/permissions) that ask you first.

## Change or delete one {#edit}

Click a Hearthmate in **Settings → Hearthmates** to change it. One that is already working keeps the rules it started with, and the new ones apply the next time you call it.

After you delete a Hearthmate, past chats still show its name and avatar.

## Limits {#limits}

- You can have up to 20 Hearthmates. They work in all projects.
- They don't remember earlier work. Put what they always need into **How to work**.
- Chats on SSH hosts can't use Hearthmates.
