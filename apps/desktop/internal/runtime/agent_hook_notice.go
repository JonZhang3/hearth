package runtime

import "strings"

// hookNoticeLimit bounds what a hook may say for one notification.
const hookNoticeLimit = 4096

// hookReply is the agent's latest answer an event carries: the Providers'
// own fields, and the ones Hearth's plugins send.
func hookReply(data, props map[string]any) string {
	for _, source := range []map[string]any{props, data} {
		if text := hookNoticeText(hookText(source, "last_assistant_message", "lastAssistantMessage")); text != "" {
			return text
		}
		if source["role"] == "assistant" {
			if text := hookNoticeText(hookText(source, "text")); text != "" {
				return text
			}
		}
	}
	return ""
}

// hookRequest is what an event that makes the agent wait asks of the user:
// its question, or the tool and input it asks permission for.
func hookRequest(data, props map[string]any) string {
	for _, source := range []map[string]any{props, data} {
		input, _ := source["tool_input"].(map[string]any)
		if text := firstHookNotice(hookText(source, "interactionMessage", "question"), hookQuestions(source), hookQuestions(input)); text != "" {
			return text
		}
		if tool := hookText(source, "tool_name"); tool != "" {
			preview := hookToolPreview(source["tool_input"])
			if preview == "" {
				return hookNoticeText(tool)
			}
			return hookNoticeText(tool + ": " + preview)
		}
		// Claude's notifications and the permission requests of OpenCode 1
		// describe themselves.
		if text := firstHookNotice(hookText(source, "message", "title")); text != "" {
			return text
		}
	}
	return ""
}

// hookQuestions reads AskUserQuestion-compatible input.
func hookQuestions(source map[string]any) string {
	questions, _ := source["questions"].([]any)
	var parts []string
	for _, question := range questions {
		if object, ok := question.(map[string]any); ok {
			if text := hookText(object, "question"); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return hookNoticeText(strings.Join(parts, " "))
}

// hookToolPreview shows the common input fields only: other input may hold
// values a notification must not show.
func hookToolPreview(value any) string {
	if text, ok := value.(string); ok {
		return hookNoticeText(text)
	}
	input, _ := value.(map[string]any)
	return firstHookNotice(hookText(input, "command"), hookText(input, "file_path"), hookText(input, "path"), hookText(input, "query"), hookText(input, "description"), hookText(input, "prompt"))
}

func firstHookNotice(values ...string) string {
	for _, value := range values {
		if text := hookNoticeText(value); text != "" {
			return text
		}
	}
	return ""
}

// hookNoticeText drops control characters and repeated space, and bounds the
// text.
func hookNoticeText(value string) string {
	value = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)), " ")
	if runes := []rune(value); len(runes) > hookNoticeLimit {
		value = string(runes[:hookNoticeLimit])
	}
	return value
}

// notice is what the agent says for its state: its answer once done, and
// what it asks while it waits.
func (a *terminalActivity) notice() string {
	switch a.status() {
	case "done":
		return a.reply
	case "waiting-permission":
		return a.request
	case "waiting-input":
		if a.request != "" {
			return a.request
		}
		return a.reply
	}
	return ""
}

// noteHook keeps what one event says about the turn of the agent.
func (a *terminalActivity) noteHook(event, status string, data, props map[string]any) {
	if event == "userpromptsubmit" || event == "beforeagentstart" || event == "sessionstart" || event == "sessioncreated" {
		a.reply, a.request = "", ""
	}
	if reply := hookReply(data, props); reply != "" {
		a.reply = reply
	}
	switch status {
	case "waiting-input", "waiting-permission":
		a.request = hookRequest(data, props)
	case "":
	default:
		a.request = ""
	}
}
