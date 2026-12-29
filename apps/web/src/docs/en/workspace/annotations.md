---
title: Annotations
description: Point at what should change on a web page and send it to the agent with a screenshot.
---
## Mark a place {#select}

It can be hard to describe a place on a page in words. Pointing at it is more precise.

1. Open the page in a browser tab and click **Add annotation**, or press <kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>.</kbd> (<kbd>Ctrl</kbd> <kbd>⇧</kbd> <kbd>.</kbd> on Windows and Linux).
2. Click the element that should change. Hold <kbd>⇧</kbd> and click to select several.
3. Write what to change, such as “Too big, make it like the one below”, and press <kbd>↵</kbd> to add it to your draft.
4. Mark other places the same way. Then go back to the message box, add anything else you want to say, and send it all together.

![Marking a page's title and sending it. The agent changes it and the page is reloaded](./annotate.mp4)

If there is only one thing to change, select **Send this annotation** in the browser's **More** menu to skip the draft.

## Draw on the page {#draw}

The toolbar has a pen, line, arrow, rectangle, ellipse, step numbers and text. They help to show where something should move, in what order, or how to arrange things.

## Adjust styles directly {#adjust}

Select an element and click **Adjust** to change its text, spacing, size, layout and border. The page shows the effect right away. When you send it, the agent changes the code to match these values.

> Adjustments are only a preview and disappear when the page reloads. They take effect once the agent has changed the code.

## What the agent receives {#content}

Each annotation contains your text, the selected element, the page's address and, if needed, a screenshot. Account details and query parameters are removed from the address first. If the page uses React, the names of the components are included.
