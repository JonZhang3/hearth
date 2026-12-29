---
title: Models and custom providers
description: Set default models, tidy up the model list, and connect your own service to Pi and OpenCode.
---
## Set default models {#default}

Open **Settings → Agents** and use **Default Chat model** to choose the agent, model and reasoning effort for new chats. You can change them below the message box in any chat.

With a higher reasoning effort, the model thinks longer before it answers and uses more of your quota. A lower one is enough for simple tasks.

The same page has two more settings:

- **Automatic title generation model**: writes the titles of chats. By default, it is the model of the chat.
- **Suggested messages**: suggests your next message in the empty message box after a reply.

## Tidy up the model list {#list}

If there are many models, keep only the ones you use. Open **Settings → Agents**, choose an agent and find **Models**.

- Hide models you don't use. They move to **Hidden models**, where you can show them again.
- Drag models to change their order. The model menu uses the same order.

## Connect a custom provider {#custom}

Pi and OpenCode can use models from other companies, or a model service you run yourself. You need its address, an API key and the model ID.

1. Open **Settings → Agents**, choose Pi or OpenCode and find **Custom providers**.
2. Click **Add provider** and choose a preset.
3. Enter the base URL and API key, and add at least one model.
4. Click **Test connection**, and save once it works.

| Preset | For |
| --- | --- |
| OpenAI compatible | Services with an API in OpenAI's format, which most have |
| Anthropic compatible | Services with an API in Anthropic's format |
| Built-in provider key | Services the agent already knows. Only the API key is needed |

> If you use an Anthropic compatible service in Pi, leave `/v1` off the end of the base URL. Pi adds it.

These settings are saved in the agent's own configuration files, so they also apply when you use Pi or OpenCode in a terminal.

## If the connection fails {#failed}

- Check that the base URL starts with `http://` or `https://`, and whether it needs `/v1`.
- Check that the model ID is exactly the one the service uses, including upper and lower case.
- If the service runs on your computer, make sure it has started.
