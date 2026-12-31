package runtime

import "strings"

func (a *terminalActivity) consume(kind string, data map[string]any, replayed bool) (readTitle bool) {
	props, ok := data["properties"].(map[string]any)
	if !ok {
		props = data
	}
	event := hookWord(hookText(data, "hook_event_name", "eventName", "type"))
	id := hookText(props, "session_id", "sessionID", "sessionId")
	if id == "" {
		id = hookText(data, "session_id", "sessionID", "sessionId")
	}
	child := hookText(props, "agent_id")
	if len(id) > 512 || len(child) > 512 {
		return false
	}
	if event == "sessionupdated" || event == "sessioninfochanged" {
		// Provider title updates do not change foreground activity.
		if a.kind == kind && id != "" && id == a.session && child == "" && !a.ended {
			title := hookTitle(kind, event, data, props)
			if kind == "pi" && event == "sessioninfochanged" && title.text == "" {
				a.title = nativeAgentTitle{}
				return true
			}
			a.applyTitle(title)
		}
		return false
	}
	status := hookActivity(kind, event, props)
	// Claude sends no Stop when the user interrupts a turn; its idle prompt
	// settles that turn but must not erase a finished or failed result.
	if event == "notification" && status == "idle" && a.kind == kind && id == a.session && (a.parent == "done" || a.parent == "failed") {
		return false
	}
	// Historical work is not proof that the restored PTY is busy.
	if replayed && status == "working" {
		status = "unknown"
	}
	if status == "" || child == "" && (event == "subagentstart" || event == "subagentstop") {
		return false
	}
	changed := a.kind != kind || id != "" && a.session != id
	start := event == "sessionstart" || event == "sessioncreated" || kind == "opencode" && event == "tuisessionselect"
	prompt := event == "userpromptsubmit" || event == "beforeagentstart"
	if a.ended && !start && (!changed || !prompt) {
		return false
	}
	if child != "" && a.kind != "" && changed {
		return false
	}
	// Late work from a previous session must not take ownership of this pane.
	if changed && a.kind != "" && !start && !prompt {
		return false
	}
	if changed {
		*a = terminalActivity{kind: kind, session: id, parent: "idle", children: make(map[string]string)}
	}
	if child != "" {
		if a.ended || a.children[child] == "done" && event != "subagentstart" && kind != "claude" {
			return false
		}
		if len(a.children) >= 256 && a.children[child] == "" {
			return false
		}
		a.children[child] = status
		return false
	}
	if start {
		clear(a.children)
	}
	if id != "" && id == a.session {
		a.applyTitle(hookTitle(kind, event, data, props))
		file := hookText(props, "transcript_path", "transcriptPath", "session_file")
		if file == "" {
			file = hookText(data, "transcript_path", "transcriptPath", "session_file")
		}
		if len(file) > 0 && len(file) <= 4096 {
			a.sessionFile = file
		}
	}
	a.liveParent = !replayed
	a.parent, a.accepted = status, event
	a.noteHook(event, status, data, props)
	a.ended = event == "sessionend" || event == "sessionshutdown" || event == "sessiondeleted"
	if a.ended || event == "userpromptsubmit" || event == "beforeagentstart" || event == "interrupt" {
		clear(a.children)
	}
	return id != "" && id == a.session &&
		(status == "done" || start && !a.title.native && (kind != "opencode" || event == "tuisessionselect"))
}

// identify takes the session a hook names, without the activity, for a pane
// whose Provider reports its activity in its output. It reports whether to
// read the session's title.
func (a *terminalActivity) identify(kind string, data map[string]any) (readTitle bool) {
	if kind == "antigravity" {
		// Its hooks run for the session on screen and its subagents, which name it
		// as their root. Its output has everything else.
		if id := hookText(data, "rootConversationId"); id != "" && len(id) <= 512 {
			a.kind, a.session = kind, id
		}
		return false
	}
	props, ok := data["properties"].(map[string]any)
	if !ok {
		props = data
	}
	event := hookWord(hookText(data, "hook_event_name", "eventName", "type"))
	id := hookText(props, "session_id", "sessionID", "sessionId")
	if id == "" {
		id = hookText(data, "session_id", "sessionID", "sessionId")
	}
	if id == "" || len(id) > 512 || hookText(props, "agent_id") != "" {
		return false
	}
	start := event == "sessionstart"
	if a.kind != kind || a.session != id {
		// Late events of a previous session do not take the pane back.
		if !start && a.kind == kind && a.session != "" {
			return false
		}
		*a = terminalActivity{kind: kind, session: id, parent: a.parent, liveParent: a.liveParent, ended: a.ended, children: make(map[string]string)}
	}
	a.applyTitle(hookTitle(kind, event, data, props))
	file := hookText(props, "transcript_path", "transcriptPath", "session_file")
	if file == "" {
		file = hookText(data, "transcript_path", "transcriptPath", "session_file")
	}
	if len(file) > 0 && len(file) <= 4096 {
		a.sessionFile = file
	}
	// The output says when the agent waits; its hooks say what for.
	if status := hookActivity(kind, event, props); status == "waiting-input" || status == "waiting-permission" {
		a.request = hookRequest(data, props)
	} else if reply := hookReply(data, props); reply != "" {
		a.reply = reply
	}
	return start && !a.title.native
}

func (a *terminalActivity) status() string {
	if a.ended || a.parent == "waiting-input" || a.parent == "waiting-permission" || a.parent == "failed" {
		return a.parent
	}
	status := a.parent
	for _, child := range a.children {
		switch child {
		case "waiting-permission":
			return child
		case "waiting-input":
			status = child
		case "working":
			if status != "waiting-input" {
				status = child
			}
		}
	}
	return status
}

func hookText(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := data[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func hookWord(text string) string {
	return strings.NewReplacer(".", "", "_", "", "-", "").Replace(strings.ToLower(text))
}

func hookActivity(kind, event string, props map[string]any) string {
	if kind == "opencode" && event == "sessionstatus" {
		status := hookText(props, "status")
		if object, ok := props["status"].(map[string]any); ok {
			status = hookText(object, "type")
		}
		switch status {
		case "idle":
			return "done"
		case "busy", "retry":
			return "working"
		}
	}
	switch event {
	case "sessionstart", "sessioncreated", "tuisessionselect", "interrupt":
		return "idle"
	case "sessionend", "sessionshutdown", "sessiondeleted":
		return "unknown"
	case "stop", "agentend", "agentsettled", "sessionidle", "subagentstop":
		return "done"
	case "stopfailure", "sessionerror":
		return "failed"
	case "permissionrequest", "permissionrequested", "permissionupdated", "permissionasked":
		return "waiting-permission"
	case "askuserquestion", "question", "questionasked":
		return "waiting-input"
	case "notification":
		if hookText(props, "notification_type") == "idle_prompt" {
			return "idle"
		}
	case "uipromptstart":
		if strings.EqualFold(hookText(props, "promptKind"), "confirm") {
			return "waiting-permission"
		}
		return "waiting-input"
	case "pretooluse", "toolcall":
		tool := hookWord(hookText(props, "tool_name", "toolName"))
		if strings.Contains(tool, "askuserquestion") || strings.Contains(tool, "requestuserinput") {
			return "waiting-input"
		}
		return "working"
	case "userpromptsubmit", "beforeagentstart", "agentstart", "messageend", "toolexecutionstart", "toolexecutionend", "posttooluse", "posttoolusefailure", "subagentstart", "uipromptend", "assistantmessage", "permissionreplied", "questionreplied", "questionrejected":
		return "working"
	}
	return ""
}
