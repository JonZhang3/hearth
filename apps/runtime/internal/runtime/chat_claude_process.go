package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// claudeProcess is a Claude Code CLI in stream-json mode. One process serves
// consecutive turns of a Chat: each turn writes a user message and ends at its
// result, while model and permission changes go through control requests.
type claudeProcess struct {
	*lineProcess

	// Owned by whichever turn or idle reader currently holds the process.
	service  *ChatService
	threadID string
	// The commands Claude offers: reported at launch, and again whenever skills
	// or plugins change while it runs.
	commands  []any
	sessionID string
	model     string
	mode      string
	options   claudeModelOptions
	finished  string // What Claude reported about the background work that ended last.
	ownWakes  bool   // Replies Claude begins on its own get a turn.
	// Claude reports which message each run answers, or that it answers none.
	reportsRuns bool
	// Claude reports what the user may send next, shortly after a reply. It is
	// nil in a process that does not.
	suggestion *claudeSuggestion
	// Tasks set for a time run inside this process and are lost with it.
	scheduleCalls map[string]string    // Calls that change them, by tool call ID.
	schedules     map[string]time.Time // When Claude will have run or dropped each.

	tasks           []string // The background work Claude last reported, by ID.
	backgroundTasks atomic.Int32
	scheduledUntil  atomic.Int64 // The latest of schedules, in Unix milliseconds.
}

// claudeEffortLevels are the efforts Claude Code accepts.
var claudeEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// claudeModelOptions are the model options a Chat selects for Claude. An empty
// effort leaves the choice to the user's own Claude settings.
type claudeModelOptions struct {
	effort            string
	thinkingOff, fast bool
}

func claudeSelectedOptions(selection *c.ModelSelection) claudeModelOptions {
	effort := core.GetReasoningEffort(selection)
	options := claudeModelOptions{fast: core.GetFastMode(selection) != ""}
	if slices.Contains(claudeEffortLevels, effort) {
		options.effort = effort
	}
	options.thinkingOff = effort == core.ReasoningEffortOff && !core.GetReasoningAuto(selection)
	return options
}

// claudePermissionMode maps a Chat's runtime and interaction modes to Claude's.
func claudePermissionMode(thread c.ChatThread) (string, error) {
	if thread.SideMode == c.ChatSideModeReadOnly {
		return "default", nil
	}
	mode := map[string]string{"provider-default": "default", "claude-default": "default", "claude-accept-edits": "acceptEdits", "claude-auto": "auto", "claude-bypass": "bypassPermissions"}[thread.RuntimeMode]
	if mode == "" {
		return "", errors.New("Claude permission mode is unavailable")
	}
	if thread.InteractionMode == "plan" {
		mode = "plan"
	}
	return mode, nil
}

// claudeLaunchEnvironment adds what every Hearth Claude process relies on,
// including compaction and control-only probes, so all of them report the
// same entrypoint.
func claudeLaunchEnvironment(env map[string]string) {
	env["CLAUDE_CODE_ENTRYPOINT"] = "hearth"
	env["CLAUDE_CODE_ENABLE_TODO_TOOLS"] = "1"
	env["CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS"] = "1"
	env["CLAUDE_CODE_EMIT_USER_PROMPT_SUBMIT_HOOK_EVENTS"] = "1"
	env["CLAUDE_CODE_EMIT_STOP_HOOK_EVENTS"] = "1"
}

// claudeConfigDir is where a Claude process launched with env keeps its
// settings, credentials and transcripts. An instance can have its own home.
func claudeConfigDir(env map[string]string, home, cwd string) string {
	return hookTarget("claude", env, providerHome("claude", env, home), cwd).Directory
}

// claudeSessionFile finds the transcript Claude keeps for a session.
func claudeSessionFile(env map[string]string, home, cwd, sessionID string) string {
	matches := claudeSessionFiles(env, home, cwd, sessionID)
	if len(matches) != 1 {
		return ""
	}
	return matches[0]
}

// claudeSessionFiles lists a session's transcripts. One continued from
// another directory can have more than one.
func claudeSessionFiles(env map[string]string, home, cwd, sessionID string) []string {
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(claudeConfigDir(env, home, cwd), "projects", "*", sessionID+".jsonl"))
	return matches
}

// claudeResumeArgs selects the session a new Claude process continues: a
// fork's branch point, the Chat's session, cut after the message to rewind to,
// or none for a new session.
func claudeResumeArgs(fork *chatEditBoundary, resume, rewind string) []string {
	switch {
	case fork != nil && fork.NativeID == "":
		// A fork without a message cursor inherits the source's latest position.
		return []string{"--resume", fork.SessionID, "--fork-session", "--session-id", resume}
	case fork != nil:
		return []string{"--resume", fork.SessionID, "--resume-session-at", fork.NativeID, "--fork-session", "--session-id", resume}
	case resume != "" && rewind != "":
		return []string{"--resume", resume, "--resume-session-at", rewind}
	case resume != "":
		return []string{"--resume", resume}
	}
	return nil
}

// claudeLaunchFingerprint covers what a Claude process reads at launch.
func (service *ChatService) claudeLaunchFingerprint(config c.ProviderInstanceConfig, worktree, cwd string, env map[string]string, home string) string {
	dir := claudeConfigDir(env, home, cwd)
	return service.providerLaunchFingerprint(config, cwd, env,
		filepath.Join(dir, "settings.json"), filepath.Join(dir, ".credentials.json"),
		filepath.Join(cwd, ".mcp.json"),
		filepath.Join(cwd, ".claude", "settings.json"),
		filepath.Join(cwd, ".claude", "settings.local.json")) + ":" + hearthmateRevision(service.skills, service.mcp, config.Hearthmate) + ":" + service.foldersRevision(worktree, cwd)
}

func (service *ChatService) prewarmClaude(thread c.ChatThread, target *chatLaunchTarget) {
	mode, err := claudePermissionMode(thread)
	if err != nil || thread.IsSideChat() {
		// Start read-only sessions on demand after their first submission.
		return
	}
	cwd := target.worktree.Path
	claudeLaunchEnvironment(target.env)
	var resume, sessionFile string
	if native := target.native; native != nil && native.ResumeCursor != nil {
		if native.ClaudeFork != nil || native.ClaudeRewind != "" {
			return // A pending fork or rewind launches with its own arguments.
		}
		resume = native.ResumeCursor.ThreadID
		if sessionFile = claudeSessionFile(target.env, target.home, cwd, resume); sessionFile == "" {
			return
		}
	}
	fingerprint := service.claudeLaunchFingerprint(target.config, thread.WorktreeID, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startClaudeProcess(ctx, thread, target.config, cwd, target.env, target.selection, mode, claudeResumeArgs(nil, resume, ""), service.claudeSuggests(thread, target.config.InstanceID))
		if err != nil {
			return nil, "", err
		}
		process.sessionID = resume
		return process, sessionFile, nil
	})
}

// claudeEditHook names the callback by which Claude tells of an edit before it checks
// whether that is allowed, whatever the permission mode; see claudeEditStarts.
const (
	claudeEditHook  = "hearth-edit"
	claudeEditTools = "Edit|MultiEdit|Write|NotebookEdit"
	// claudePromptHook names the callback before each prompt, also one Claude gives
	// itself. Its answer can tell the model something beside the prompt, which a
	// session's own instructions can't once it began.
	claudePromptHook = "hearth-prompt"
)

// claudePromptAnswer is the answer to claudePromptHook that tells the model news, if
// there are any. ok is false if event is something else.
func claudePromptAnswer(event map[string]any, news string) (answer map[string]any, ok bool) {
	request := chatProviderObject(event, "request")
	if event["type"] != "control_request" || request["subtype"] != "hook_callback" || request["callback_id"] != claudePromptHook {
		return nil, false
	}
	response := map[string]any{}
	if news != "" {
		response["hookSpecificOutput"] = map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": news}
	}
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": event["request_id"], "response": response}}, true
}

// claudeFolderRule names the files of a folder in a permission rule of Claude's, which
// writes a path of the whole file system with two slashes, on Windows too.
func claudeFolderRule(folder string) string {
	volume := filepath.VolumeName(folder)
	path := filepath.ToSlash(strings.TrimPrefix(folder, volume))
	if drive, ok := strings.CutSuffix(volume, ":"); ok {
		path = "/" + strings.ToLower(drive) + path
	}
	return "/" + strings.TrimRight(path, "/") + "/**"
}

// startClaudeProcess launches Claude for a Chat and completes initialization.
// resumeArgs selects the session; selection and mode are the starting settings.
// With suggests it reports what the user may send next.
func (service *ChatService) startClaudeProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, selection *c.ModelSelection, mode string, resumeArgs []string, suggests bool) (*claudeProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	args := append([]string{}, launch.arguments...)
	var readable []string
	if !thread.IsSideChat() {
		folders, err := service.writableFolders(thread.WorktreeID, cwd)
		if err != nil {
			launch.cleanup()
			return nil, err
		}
		for _, folder := range folders {
			args = append(args, "--add-dir", folder)
		}
		if readable, err = service.readableFolders(thread.WorktreeID, cwd); err != nil {
			launch.cleanup()
			return nil, err
		}
		if len(readable) > 0 {
			// Claude checks a path behind a link both as written and as it resolves.
			for _, folder := range append(folders[:1:1], readable...) {
				args = append(args, "--allowedTools=Read("+claudeFolderRule(folder)+")")
			}
		}
		if len(folders) > 0 && env["CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD"] == "" {
			// Claude reads the instructions of added folders only if asked to.
			env["CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD"] = "1"
		}
	}
	args = append(args, "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--permission-prompt-tool", "stdio", "--permission-mode", mode, "--model", selection.Model)
	options := claudeSelectedOptions(selection)
	if options.effort != "" {
		args = append(args, "--effort", options.effort)
	}
	// Claude exits on a flag it does not know. Pass newer ones only to CLI
	// versions verified to support them.
	if service.providerVersionAtLeast(config.InstanceID, "2.1.334") {
		// Claude streams empty thinking text unless summaries are requested.
		if !slices.ContainsFunc(launch.arguments, func(arg string) bool { return strings.HasPrefix(arg, "--thinking-display") }) {
			args = append(args, "--thinking-display", "summarized")
		}
		// Older installations accept the scoped hook environment switches.
		if !thread.IsSideChat() {
			args = append(args, "--include-hook-events")
		}
	}
	if thread.IsSideChat() {
		args = append(args, "--restricted", "--strict-mcp-config", "--disable-slash-commands", "--settings", `{"disableAllHooks":true}`, "--tools", "Read,Glob,Grep", "--disallowedTools", "Write,Edit,NotebookEdit,Bash,PowerShell,Agent,Task,Workflow,Skill,EnterPlanMode,ExitPlanMode,EnterWorktree,ExitWorktree,ScheduleWakeup")
	}
	if instructions := launch.instructions(); instructions != "" {
		args = append(args, "--append-system-prompt", instructions)
	}
	args = append(args, resumeArgs...)
	base, err := service.startLineProcess(thread, config, cwd, env, args, launch)
	if err != nil {
		return nil, err
	}
	p := &claudeProcess{service: service, threadID: thread.ID, lineProcess: base, model: selection.Model, mode: mode, options: claudeModelOptions{effort: options.effort}, ownWakes: !thread.IsSideChat()}
	initialize := map[string]any{"subtype": "initialize"}
	if suggests {
		initialize["promptSuggestions"] = true
		p.suggestion = newClaudeSuggestion()
	}
	if !thread.IsSideChat() {
		hooks := map[string]any{"UserPromptSubmit": []any{map[string]any{"hookCallbackIds": []string{claudePromptHook}, "timeout": 30}}}
		if len(readable) > 0 {
			hooks["PreToolUse"] = []any{map[string]any{"matcher": claudeEditTools, "hookCallbackIds": []string{claudeEditHook}, "timeout": 180}}
		}
		initialize["hooks"] = hooks
	}
	response, err := p.control(ctx, initialize)
	if err != nil {
		p.close()
		if errors.Is(err, errClaudeSessionMissing) || ctx.Err() != nil {
			return nil, fmt.Errorf("Claude CLI initialization failed: %w", err)
		}
		return nil, providerStartFailure(fmt.Errorf("Claude CLI initialization failed (%s): %w", p.cmd.ProcessState, err), p.errors)
	}
	p.commands, _ = response["commands"].([]any)
	// The instance's launch arguments can turn fast mode on by themselves.
	state := chatProviderString(response, "fast_mode_state")
	p.options.fast = state != "" && state != "off"
	if err = p.applyOptions(ctx, options); err != nil {
		p.close()
		return nil, fmt.Errorf("Claude CLI did not accept the model options: %w", err)
	}
	return p, nil
}

// control sends a control request and waits for its response. It runs only
// while no turn is reading, so other output in between is not a turn's.
func (p *claudeProcess) control(ctx context.Context, request map[string]any) (map[string]any, error) {
	id := uuid.NewString()
	failure := errors.New("Claude Code disconnected")
	if err := p.send(map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		// Claude may have ended already. What it wrote before tells why.
		failure = err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-p.lines:
			if !ok {
				return nil, failure
			}
			var event map[string]any
			if json.Unmarshal(line, &event) != nil {
				continue
			}
			if answer, ok := claudePromptAnswer(event, ""); ok {
				if err := p.send(answer); err != nil {
					return nil, err
				}
				continue
			}
			// Claude says why it cannot start in a result and then exits.
			if event["type"] == "result" && event["is_error"] == true {
				for _, reason := range historyRows(event["errors"]) {
					failure = fmt.Errorf("Claude Code: %v", reason)
					if text := fmt.Sprint(reason); strings.HasPrefix(text, "No conversation found with session ID") || strings.HasPrefix(text, "No message found with message.uuid") {
						failure = errClaudeSessionMissing
					}
				}
			}
			if err := p.background(event); err != nil {
				return nil, err
			}
			if chatProviderString(event, "type") != "control_response" {
				if p.ownWakes {
					p.hold(event, line)
				}
				continue
			}
			response := chatProviderObject(event, "response")
			if chatProviderString(response, "request_id") != id {
				continue
			}
			if chatProviderString(response, "subtype") != "success" {
				return nil, errors.New(chatProviderString(response, "error"))
			}
			return chatProviderObject(response, "response"), nil
		}
	}
}

// errClaudeSessionMissing means Claude no longer has the session to resume, or
// the message there to go back to. It deletes old transcripts on its own, and
// the user can.
var errClaudeSessionMissing = errors.New("Claude Code no longer has this conversation")

// claudeStopGrace is how long Claude may take to stop a turn before its
// process ends.
const claudeStopGrace = 2 * time.Second

// claudeTranscriptDelay covers the 100 ms Claude takes to write what happened
// to the transcript.
const claudeTranscriptDelay = 250 * time.Millisecond

// stopTurn interrupts the turn Claude is running and reports whether it came
// to rest, with the session ready for the next turn.
func (p *claudeProcess) stopTurn() bool {
	id := uuid.NewString()
	if p.send(map[string]any{"type": "control_request", "request_id": id, "request": map[string]any{"subtype": "interrupt", "cancel_loop_wakeups": true}}) != nil {
		return false
	}
	deadline := time.After(claudeStopGrace)
	confirmed, ended := false, false
	stopID := ""
	for !confirmed || !ended || p.backgroundTasks.Load() > 0 {
		if confirmed && ended && stopID == "" {
			// Background work runs on past an interrupt, and a stopped Chat must
			// not go on working.
			stopID = uuid.NewString()
			for _, task := range p.tasks {
				if p.send(map[string]any{"type": "control_request", "request_id": stopID, "request": map[string]any{"subtype": "stop_task", "task_id": task}}) != nil {
					return false
				}
			}
		}
		select {
		case line, ok := <-p.lines:
			if !ok {
				return false
			}
			var event map[string]any
			if json.Unmarshal(line, &event) != nil {
				continue
			}
			if err := p.background(event); err != nil {
				return false
			}
			response := chatProviderObject(event, "response")
			switch {
			case stopID != "" && response["request_id"] == stopID && response["subtype"] != "success":
				return false
			case event["type"] == "result" && event["parent_tool_use_id"] == nil:
				ended = true
			case event["type"] == "control_response" && response["request_id"] == id:
				// A message still queued would start another reply.
				receipt := chatProviderObject(response, "response")
				queued, _ := receipt["still_queued"].([]any)
				if response["subtype"] != "success" || len(queued) > 0 {
					return false
				}
				if receipt["cancelled_loop_wakeups"] != nil {
					p.schedule(claudeLoopWakeup, time.Time{})
				}
				confirmed = true
			}
		case <-deadline:
			return false
		}
	}
	if stopID != "" {
		// Claude notes the stopped work without reporting it. A change after the
		// process rests would read as another client's and retire the process.
		time.Sleep(claudeTranscriptDelay)
	}
	// Older versions keep a loop going, which ends only with the process. A task
	// the user set for a time is not part of the turn.
	return !time.Now().Before(p.schedules[claudeLoopWakeup])
}

// hasCommand tells whether Claude offers the command name now.
func (p *claudeProcess) hasCommand(name string) bool {
	for _, row := range p.commands {
		if item, _ := row.(map[string]any); item["name"] == name {
			return true
		}
	}
	return false
}

// configure switches the model, its options, and the permission mode for the
// next turn. An error means the turn needs a new process.
func (p *claudeProcess) configure(ctx context.Context, selection *c.ModelSelection, mode string) error {
	model, options := selection.Model, claudeSelectedOptions(selection)
	if p.options.effort != "" && options.effort == "" {
		return errors.New("Claude restores its default effort only at launch")
	}
	if p.model != model {
		if _, err := p.control(ctx, map[string]any{"subtype": "set_model", "model": model}); err != nil {
			return err
		}
		p.model = model
	}
	if p.mode != mode {
		if _, err := p.control(ctx, map[string]any{"subtype": "set_permission_mode", "mode": mode}); err != nil {
			return err
		}
		p.mode = mode
	}
	return p.applyOptions(ctx, options)
}

func (p *claudeProcess) applyOptions(ctx context.Context, next claudeModelOptions) error {
	settings := map[string]any{}
	if next.effort != p.options.effort {
		settings["effortLevel"] = next.effort
	}
	if next.fast != p.options.fast {
		settings["fastMode"] = next.fast
	}
	if len(settings) > 0 {
		if _, err := p.control(ctx, map[string]any{"subtype": "apply_flag_settings", "settings": settings}); err != nil {
			return err
		}
	}
	if next.thinkingOff != p.options.thinkingOff {
		// Zero turns thinking off. Null restores the model's own thinking.
		var limit any
		if next.thinkingOff {
			limit = 0
		}
		if _, err := p.control(ctx, map[string]any{"subtype": "set_max_thinking_tokens", "max_thinking_tokens": limit}); err != nil {
			return err
		}
	}
	p.options = next
	return nil
}

// The pool hands the stream to exactly one reader. Completions can arrive while
// idle, during a control exchange, or while the next user turn is running.
func (p *claudeProcess) background(event map[string]any) error {
	p.track(event)
	status := claudeBackgroundStatus(event)
	task := chatProviderString(event, "task_id")
	if status == "" || task == "" || p.sessionID == "" || event["session_id"] != p.sessionID {
		return nil
	}
	summary := chatProviderString(event, "summary")
	if settled, err := p.service.storage.settleAgentRun(p.threadID, task, agentStatus(chatProviderString(event, "status")), summary); err != nil {
		return err
	} else if settled {
		_, err = p.service.publish(p.threadID)
		return err
	}
	return p.service.settleBackground(p.threadID, p.sessionID, chatProviderString(event, "tool_use_id"), chatBackgroundEnd{TaskID: task, Status: status, Detail: summary})
}

// track follows the background work Claude reports. Each report lists all of
// it, so a missed one cannot leave the count wrong.
func (p *claudeProcess) track(event map[string]any) {
	p.trackSchedules(event)
	p.reportsRuns = p.reportsRuns || event["type"] == "command_lifecycle"
	p.trackSuggestion(event)
	if event["type"] != "system" || event["parent_tool_use_id"] != nil {
		return
	}
	switch event["subtype"] {
	case "commands_changed":
		if commands, ok := event["commands"].([]any); ok {
			p.commands = commands
		}
	case "background_tasks_changed":
		if tasks, ok := event["tasks"].([]any); ok {
			p.tasks = p.tasks[:0]
			for _, task := range tasks {
				p.tasks = append(p.tasks, chatProviderString(accountObject(task), "task_id"))
			}
			p.backgroundTasks.Store(int32(len(tasks)))
		}
	case "task_notification":
		p.finished = chatProviderString(event, "summary")
	}
}

// trackSuggestion follows the suggestion of the last reply. Claude reports it
// after the reply's result, or never when it has none.
func (p *claudeProcess) trackSuggestion(event map[string]any) {
	if p.suggestion == nil || event["parent_tool_use_id"] != nil {
		return
	}
	switch event["type"] {
	case "result":
		p.suggestion = newClaudeSuggestion()
	case "prompt_suggestion":
		p.suggestion.report(chatProviderString(event, "suggestion"))
	}
}

// claudeLoopWakeup stands for the next round of a /loop that paces itself.
const claudeLoopWakeup = "loop"

// claudeScheduleLife is how long Claude keeps a recurring task.
const claudeScheduleLife = 30 * 24 * time.Hour

// trackSchedules follows the tasks Claude sets for a time, which it reports
// only in the results of the tools that change them.
func (p *claudeProcess) trackSchedules(event map[string]any) {
	for _, item := range historyBlocks(chatProviderObject(event, "message")["content"]) {
		name := chatProviderString(item, "name")
		switch {
		case event["type"] == "assistant" && item["type"] == "tool_use":
			switch name {
			case "CronCreate", "CronDelete", "CronList", "ScheduleWakeup":
				if p.scheduleCalls == nil {
					p.scheduleCalls = map[string]string{}
				}
				p.scheduleCalls[chatProviderString(item, "id")] = name
			}
		case event["type"] == "user" && item["type"] == "tool_result":
			id := chatProviderString(item, "tool_use_id")
			name = p.scheduleCalls[id]
			delete(p.scheduleCalls, id)
			if result := chatProviderObject(event, "tool_use_result"); name != "" && result != nil && item["is_error"] != true {
				p.applySchedule(name, result)
			}
		}
	}
}

func (p *claudeProcess) applySchedule(name string, result map[string]any) {
	// A task set for one time is gone soon after it.
	at := func(value any) time.Time {
		stamp, _ := value.(float64)
		return time.UnixMilli(int64(stamp)).Add(providerKeepTTL)
	}
	job := func(job map[string]any) {
		id := chatProviderString(job, "id")
		switch {
		case job["recurring"] != true:
			p.schedule(id, at(job["nextFireAt"]))
		case p.schedules[id].IsZero():
			p.schedule(id, time.Now().Add(claudeScheduleLife))
		}
	}
	switch name {
	case "CronCreate":
		job(result)
	case "CronDelete":
		p.schedule(chatProviderString(result, "id"), time.Time{})
	case "CronList":
		jobs, ok := result["jobs"].([]any)
		if !ok {
			return
		}
		// The list is complete, except that it does not tell which is a loop's.
		known := p.schedules
		p.schedules = map[string]time.Time{}
		p.schedule(claudeLoopWakeup, known[claudeLoopWakeup])
		for _, raw := range jobs {
			item := accountObject(raw)
			id := chatProviderString(item, "id")
			p.schedule(id, known[id])
			job(item)
		}
	case "ScheduleWakeup":
		if stamp, _ := result["scheduledFor"].(float64); stamp > 0 {
			p.schedule(claudeLoopWakeup, at(stamp))
		} else if result["stopped"] == true {
			p.schedule(claudeLoopWakeup, time.Time{})
		}
	}
}

// schedule records when a task will be over. A zero time forgets it.
func (p *claudeProcess) schedule(id string, over time.Time) {
	if p.schedules == nil {
		p.schedules = map[string]time.Time{}
	}
	if over.IsZero() {
		delete(p.schedules, id)
	} else {
		p.schedules[id] = over
	}
	latest := int64(0)
	for _, over := range p.schedules {
		latest = max(latest, over.UnixMilli())
	}
	p.scheduledUntil.Store(latest)
}

func (p *claudeProcess) working() bool {
	return p.backgroundTasks.Load() > 0 || time.Now().UnixMilli() < p.scheduledUntil.Load()
}

// outdated tells whether to replace a process because suggestions were turned on
// or off since it started, which Claude reads only then. That never ends work
// of the Chat's or a reply no turn has read: the setting waits for a later start.
func (p *claudeProcess) outdated(suggests bool) bool {
	return (p.suggestion != nil) != suggests && !p.working() && len(p.held) == 0
}

func (p *claudeProcess) idle(stop <-chan struct{}, activity func()) bool {
	p.finished = ""
	for {
		select {
		case <-stop:
			return false
		case line, ok := <-p.lines:
			if !ok {
				return false
			}
			var event map[string]any
			if json.Unmarshal(line, &event) == nil {
				if answer, ok := claudePromptAnswer(event, ""); ok {
					// A prompt of Claude's own waits for this before its run begins.
					if err := p.send(answer); err != nil {
						log.Printf("Claude's prompt could not be answered: %v", err)
					}
					continue
				}
				if err := p.background(event); err != nil {
					log.Printf("Claude background completion could not be recorded: %v", err)
				}
				if p.ownWakes && p.hold(event, line) {
					return true
				}
			}
			activity()
		}
	}
}

// hold keeps what Claude reports from the start of a run it began on its own,
// such as after background work finishes or at a set time, and tells when that
// run has something to show. A run that ends before then leaves nothing to read.
func (p *claudeProcess) hold(event map[string]any, line []byte) bool {
	if event["parent_tool_use_id"] != nil || event["session_id"] != nil && event["session_id"] != p.sessionID {
		return false
	}
	kind, subtype := event["type"], event["subtype"]
	switch {
	case kind == "system" && subtype == "init":
		p.held = [][]byte{line}
		return false
	case kind == "result" && !p.replying:
		p.held = nil
	}
	if len(p.held) == 0 {
		return false
	}
	p.held = append(p.held, line)
	p.replying = p.replying || kind == "assistant" || kind == "control_request" || kind == "system" && subtype == "api_retry" ||
		kind == "stream_event" && chatProviderObject(event, "event")["type"] == "message_start"
	return p.replying
}
