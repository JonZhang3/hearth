---
title: Turn material into a report
description: Turn interviews, a spreadsheet and PDFs into a report you can hand in.
---
You have some interview notes, a spreadsheet and a few PDFs, and need a report. You won't have to write any code.

## Gather the material {#prepare}

1. Put all the material in one folder.
2. Click **Add project** in Hearth and then **Add from this computer**, and choose that folder.

> Work on a copy, so that the originals stay as they are.

## Let the agent read it first {#read}

Start a chat, say what you want and what matters, and ask for an outline first:

```text
Read everything in this folder. We are writing a report for management.
Topic: why customers stop using the product in their first month.
Don't write the text yet. Give me the outline you would use, and list
where the material contradicts itself.
```

Look at the outline and say what to drop and what to expand.

## Write a draft {#draft}

```text
Follow this outline and save the report as report.md.
After each conclusion, say which file it comes from.
Leave out anything the material doesn't support.
```

When it's done, click `report.md` in the reply to read the preview next to your chat.

## Check and revise {#review}

- Switch to **Source**, select a passage you're not sure about, right-click and choose **Add to Chat**. Then ask: “How did you get this number?”
- Have another agent check it: “@Codex compare report.md with the original material and list what isn't accurate.” If you do this often, set up a [Hearthmate](/docs/chat/hearthmates) for checking.
- Edit the text yourself in **Source**, as in any editor.

## Export {#export}

```text
Convert report.md to a Word file. Use the "Heading 1" and "Heading 2" styles.
```

If you need the same format every time, have the agent write your rules in `AGENTS.md`. They then apply to all work in this folder.
