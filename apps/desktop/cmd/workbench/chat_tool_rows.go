package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type chatCommandAction c.ChatCommandAction

func chatToolPayload(activity c.ChatActivity) map[string]any {
	payload := activity.Payload
	// A stored command keeps its steps only in its presentation.
	if _, ok := payload["commandActions"]; ok || payload["type"] == "commandExecution" {
		return payload
	}
	data, _ := payload["data"].(map[string]any)
	if item, ok := data["item"].(map[string]any); ok {
		return item
	}
	params, _ := data["params"].(map[string]any)
	if item, ok := params["item"].(map[string]any); ok {
		return item
	}
	if params != nil {
		return params
	}
	if params, ok := payload["params"].(map[string]any); ok {
		return params
	}
	return payload
}

func chatCommandActions(activity c.ChatActivity, item map[string]any) []chatCommandAction {
	if activity.Tool != nil {
		actions := make([]chatCommandAction, len(activity.Tool.Actions))
		for i, a := range activity.Tool.Actions {
			actions[i] = chatCommandAction(a)
		}
		return actions
	}
	values, _ := item["commandActions"].([]any)
	var actions []chatCommandAction
	for _, value := range values {
		record, _ := value.(map[string]any)
		kind, _ := record["type"].(string)
		switch kind {
		case "read", "listFiles", "search", "unknown":
			command, _ := record["command"].(string)
			file, _ := record["path"].(string)
			name, _ := record["name"].(string)
			query, _ := record["query"].(string)
			actions = append(actions, chatCommandAction{kind, command, file, name, query})
		}
	}
	return actions
}

func (a chatCommandAction) summaryKind() string {
	switch a.Type {
	case "read", "listFiles", "find", "search":
		return a.Type
	case "unknown", "run":
		return "run"
	default:
		return "tool"
	}
}

// Early Codex records carry only the native item; newer records can contain
// several adjacent image views in their ordered results.
func viewedImagePaths(a c.ChatActivity, item map[string]any) ([]string, bool) {
	if (a.Tool == nil || a.Tool.Action != "view-image") && item["type"] != "imageView" && a.Payload["itemType"] != "image-view" {
		return nil, false
	}
	var paths []string
	if a.Tool != nil {
		for _, result := range a.Tool.Results {
			if (result.Kind == "image-file" || result.Kind == "file") && result.URI != "" {
				paths = append(paths, result.URI)
			}
		}
	}
	if path := toolText(item["path"], a.Payload["target"]); len(paths) == 0 && path != "" {
		paths = append(paths, path)
	}
	return paths, true
}

func chatToolIcon(action string) string {
	switch action {
	case "use-skill":
		return "PuzzleIcon"
	case "lookup-tool":
		return "Search01Icon"
	case "browser":
		return "AiBrowserIcon"
	case "open-page":
		return "Globe02Icon"
	case "reasoning":
		return "Brain01Icon"
	case "view-image":
		return "Image01Icon"
	case "read":
		return "BookOpen02Icon"
	case "listFiles":
		return "Folder01Icon"
	case "search", "find", "web-search":
		return "Search01Icon"
	case "run", "unknown":
		return "ComputerTerminal01Icon"
	case "edit":
		return "PencilLineIcon"
	default:
		return "Wrench01Icon"
	}
}

func chatToolActionLabel(tr i18n.Translator, action, status string) string {
	labels := map[string][3]func() string{
		"use-skill":   {tr.ToolSkillIdle, tr.ToolSkillActive, tr.ToolSkillDone},
		"lookup-tool": {tr.ToolLookupIdle, tr.ToolLookupActive, tr.ToolLookupDone},
		"open-page":   {tr.ChatResponseWebActionsOpenPageIdle, tr.ChatResponseWebActionsOpenPageActive, tr.ChatResponseWebActionsOpenPageComplete},
		"view-image":  {tr.ToolViewedImages, tr.ToolViewingImage, tr.ToolViewedImage},
		"read":        {tr.ChatResponseActionsReadIdle, tr.ChatResponseActionsReadActive, tr.ChatResponseActionsReadComplete},
		"find":        {tr.ChatResponseActionsFindIdle, tr.ChatResponseActionsFindActive, tr.ChatResponseActionsFindComplete},
		"listFiles":   {tr.ChatResponseActionsListFilesIdle, tr.ChatResponseActionsListFilesActive, tr.ChatResponseActionsListFilesComplete},
		"search":      {tr.ChatResponseActionsSearchIdle, tr.ChatResponseActionsSearchActive, tr.ChatResponseActionsSearchComplete},
		"run":         {tr.ChatResponseActionsRunIdle, tr.ChatResponseActionsRunActive, tr.ChatResponseActionsRunComplete},
		"edit":        {tr.ChatResponseActionsEditIdle, tr.ChatResponseActionsEditActive, tr.ChatResponseActionsEditComplete},
		"tool":        {tr.ChatResponseActionsToolIdle, tr.ChatResponseActionsToolActive, tr.ChatResponseActionsToolComplete},
	}
	phase := 0
	switch status {
	case "running":
		phase = 1
	case "done":
		phase = 2
	}
	if action == "unknown" {
		action = "run"
	}
	if forms, ok := labels[action]; ok {
		return forms[phase]()
	}
	return labels["tool"][phase]()
}

func (d *desktop) chatToolRows(ctx *n.Context, view *chatView, activity c.ChatActivity, source string, live, tree, last bool) {
	t, tr := d.theme, d.tr
	if source == "" {
		source = activity.ID
	}
	activity, omitted := wholeChatTool(view, activity, source)
	item := chatToolPayload(activity)
	actions := chatCommandActions(activity, item)
	p := activity.Payload
	output := toolText(p["detail"], activity.Detail, item["aggregatedOutput"], p["outputDelta"])
	var count string
	if output != "" {
		lines := strings.Count(strings.TrimSuffix(output, "\n"), "\n") + 1
		if activity.Payload["detailTruncated"] == true {
			count = tr.ChatResponseShownOutputLines(lines)
		} else {
			count = tr.ChatResponseOutputLines(lines)
		}
	}
	command, _ := item["command"].(string)
	if command == "" && p["itemType"] == "command" {
		command = toolText(p["target"])
	}
	detail := output
	stdin := toolText(p["terminalInput"])
	exitCode, hasExitCode := item["exitCode"].(float64)
	if !hasExitCode {
		exitCode, hasExitCode = p["exitCode"].(float64)
	}
	var exitLabel string
	if hasExitCode {
		exitLabel = fmt.Sprintf("%s: %d", tr.ChatResponseExitCode(), int(exitCode))
	}
	status := activity.Status
	if !live && status == "running" {
		status = "unknown"
	}
	if paths, ok := viewedImagePaths(activity, item); ok {
		if len(paths) == 0 {
			paths = []string{""}
		}
		for i, path := range paths {
			line := toolActionLine{lead: chatToolActionLabel(tr, "view-image", status), path: path, imageActivity: activity.ID}
			if path != "" {
				line.name = c.HostPathName(path)
			}
			id := fmt.Sprintf("%s:image:%d", activity.ID, i)
			d.chatToolActionRow(ctx, n.Column(ctx.Key(id)), view, id, line, "view-image", status, tree, last && i+1 == len(paths), nil)
		}
		return
	}
	if activity.Tool != nil && activity.Tool.Action == "generate-image" {
		d.chatGeneratedImage(ctx, view, activity, status, nil)
		return
	}
	var commandDetails func(*n.Context)
	mixedResult := activity.Tool != nil && slices.ContainsFunc(activity.Tool.Results, func(b c.ChatToolResult) bool { return b.Kind != "text" && b.Kind != "terminal" })
	if command != "" || stdin != "" || detail != "" || hasExitCode || mixedResult || p["nestedTools"] != nil {
		commandDetails = func(ctx *n.Context) {
			if command != "" {
				d.chatToolCodeSection(ctx.Key("command"), tr.ToolDetailsCommand(), command, "", "", "command.sh")
			}
			if stdin != "" {
				d.chatToolCodeSection(ctx.Key("stdin"), tr.ToolDetailsInput(), stdin, "", stdin, "result.json")
			}
			if p["nestedTools"] != nil {
				d.chatNestedToolResults(ctx, activity)
			}
			if mixedResult {
				if hasExitCode {
					n.Text(ctx, exitLabel).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
				d.chatToolResultBlocks(ctx, view, activity)
				return
			}
			if detail != "" {
				copyPrefix := ""
				if command != "" {
					copyPrefix = "$ " + command + "\n"
				}
				d.chatToolVerbatimOutput(ctx.Key("output"), activity, tr.ToolDetailsOutput(), detail, strings.Join(nonemptyToolParts(count, exitLabel), " · "), copyPrefix)
			} else {
				if hasExitCode {
					n.Text(ctx, exitLabel).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
				}
				if p["result"] != nil {
					d.chatNonCommandDetails(ctx, view, activity, nil, "")
				}
			}
		}
	}
	if omitted {
		commandDetails = d.chatToolOutputPending(view, activity, source)
	}
	if len(actions) == 0 {
		kind, _ := item["type"].(string)
		action, _ := activity.Payload["action"].(string)
		if activity.Tool != nil {
			switch activity.Tool.Action {
			case "run", "read", "edit", "search":
				action = string(activity.Tool.Action)
			}
		}
		if action == "" {
			switch kind {
			case "commandExecution":
				action = "run"
			case "fileChange":
				action = "edit"
			case "webSearch":
				action = "search"
			default:
				action = "tool"
			}
		}
		target, _ := activity.Payload["target"].(string)
		if target == "" {
			target = command
		}
		label := toolText(p["title"], item["tool"], p["toolName"], activity.Title)
		identity := chatToolIdentityFor(activity)
		if identity.name != "" || identity.computerUse {
			label = identity.label(tr)
		}
		if tool := activity.Tool; tool != nil {
			switch tool.Action {
			case "wait":
				label = tr.ToolWait()
			case "exit-review":
				label = tr.ToolReviewEnded()
			case "enter-review":
				label = tr.ToolReviewMode()
			case "approval-review":
				label = tr.ToolApprovalReview()
			case "strict-review":
				label = tr.ToolStrictReview()
			}
			if tool.Standalone {
				card := n.Column(ctx.Key(activity.ID)).FillWidth().MinWidth(0).Gap(8).Padding(10, 12).Radius(u.RadiusLG).Background(t.Tokens.Color("sunken"))
				card.Children(func() {
					if status == "running" {
						t.ThinkingShimmer(ctx, label).Role(n.RoleStatus)
					} else {
						n.Text(ctx, label).FontSize(t.UIFontSize).Role(n.RoleStatus)
					}
					if status == "failed" {
						n.Text(ctx, tr.ChatResponseFailed()).TextColor(t.Tokens.Color("destructive"))
					}
					if tool.Action != "strict-review" {
						d.chatNonCommandDetails(ctx, view, activity, nil, detail)
					}
				})
				return
			}
		}
		changes := chatToolChanges(activity)
		if len(changes) > 0 {
			action = "edit"
			target = tr.ChatResponseChangedFileCount(len(changes))
			if len(changes) == 1 {
				target = changes[0].path
			}
		}

		switch action {
		case "web-search":
			action = "search"
			label = chatToolActionLabel(tr, action, status)
		case "read", "edit", "run", "search", "use-skill", "lookup-tool", "open-page":
			label = chatToolActionLabel(tr, action, status)
		default:
			action = "tool"
		}
		if web := chatToolWebSearch(activity); web != nil {
			op := toolText(web["operation"], web["type"])
			labels := map[string][3]func() string{
				"search":     {tr.ChatResponseWebActionsSearchIdle, tr.ChatResponseWebActionsSearchActive, tr.ChatResponseWebActionsSearchComplete},
				"openPage":   {tr.ChatResponseWebActionsOpenPageIdle, tr.ChatResponseWebActionsOpenPageActive, tr.ChatResponseWebActionsOpenPageComplete},
				"findInPage": {tr.ChatResponseWebActionsFindInPageIdle, tr.ChatResponseWebActionsFindInPageActive, tr.ChatResponseWebActionsFindInPageComplete},
			}
			phases, ok := labels[op]
			if !ok {
				phases = [3]func() string{tr.ChatResponseWebActionsUnknownIdle, tr.ChatResponseWebActionsUnknownActive, tr.ChatResponseWebActionsUnknownComplete}
			}
			phase := 0
			switch status {
			case "running":
				phase = 1
			case "done":
				phase = 2
			}
			label = phases[phase]()
			var queries []string
			values, _ := web["queries"].([]any)
			for _, v := range values {
				if q := toolText(v); q != "" {
					queries = append(queries, q)
				}
			}
			target = toolText(web["url"], web["pattern"], strings.Join(queries, " · "), web["query"], target)
		}
		filePath, _ := item["path"].(string)
		if len(changes) == 1 {
			filePath = changes[0].path
		}
		if filePath == "" && action == "read" {
			filePath = target
		}
		details := commandDetails
		if action != "run" && (chatToolWebSearch(activity) != nil || len(changes) > 0 || p["input"] != nil || item["arguments"] != nil || item["result"] != nil || item["output"] != nil || item["error"] != nil || detail != "" || activity.Tool != nil && len(activity.Tool.Results) > 0) {
			details = func(ctx *n.Context) { d.chatNonCommandDetails(ctx, view, activity, changes, detail) }
		}
		if omitted {
			details = commandDetails
		}
		if identity.integration.browser {
			action = "browser"
		}
		line := toolActionLine{lead: label, tail: target}
		if filePath != "" {
			line.path = filePath
			line.name = c.HostPathName(filePath)
			line.tail = ""
		}
		d.chatToolActionRow(ctx, n.Column(ctx.Key(activity.ID)), view, activity.ID, line, action, status, tree, last, details)
		return
	}
	// A shell reports output and failure for the whole invocation. Show its own
	// command row when an operand is opaque or the invocation needs diagnosis.
	shell := item["type"] == "commandExecution" || command != ""
	if shell && command != "" {
		showCommand := status == "failed" || status == "declined" || status == "interrupted" || status == "timedOut"
		for _, action := range actions {
			if action.summaryKind() == "run" {
				showCommand = true
				break
			}
		}
		if showCommand {
			line := toolActionLine{lead: chatToolActionLabel(tr, "run", status), tail: command}
			d.chatToolActionRow(ctx, n.Column(ctx.Key(activity.ID)), view, activity.ID, line, "run", status, tree, last, commandDetails)
			return
		}
	}
	cwd, _ := item["cwd"].(string)
	for i, action := range actions {
		id := fmt.Sprintf("%s:command-action:%d", activity.ID, i)
		root := n.Column(ctx.Key(id))
		path := action.Path
		if action.Type == "search" && (action.Command != "" || item["type"] == "commandExecution") {
			cache := n.Local(root, "search-path", func() chatSearchPathCache { return chatSearchPathCache{} })
			path = cache.resolve(action, cwd)
		} else if action.Type == "read" && cwd != "" {
			path = chatCommandOperandPath(action.Path, cwd)
		} else if action.Type == "listFiles" {
			path = chatListingPath(action.Path, cwd)
		}
		memberStatus := status
		if len(actions) > 1 && status == "running" {
			// Only the invocation is known to be running.
			memberStatus = "pending"
		}
		line := toolActionSentence(tr, action, memberStatus, path)
		var details func(*n.Context)
		if len(actions) == 1 {
			if action.summaryKind() == "run" {
				details = commandDetails
			} else if !shell && (p["input"] != nil || p["result"] != nil || item["error"] != nil || detail != "" || activity.Tool != nil && len(activity.Tool.Results) > 0) {
				details = func(ctx *n.Context) { d.chatNonCommandDetails(ctx, view, activity, nil, detail) }
			}
			if omitted {
				details = commandDetails
			}
		}
		d.chatToolActionRow(ctx, root, view, id, line, action.Type, memberStatus, tree, last && i+1 == len(actions), details)
	}
}

// chatToolOutput is the whole form of a tool row whose page omitted its output.
type chatToolOutput struct {
	updatedAt string
	activity  *c.ChatActivity
	err       error
	loading   bool
}

// chatToolOutputCache bounds the whole tool rows a Chat view keeps.
const chatToolOutputCache = 64

// wholeChatTool returns the activity with the output its page omitted, once
// read, and whether it is still waiting for it.
func wholeChatTool(view *chatView, activity c.ChatActivity, source string) (c.ChatActivity, bool) {
	if !activity.OutputOmitted {
		return activity, false
	}
	entry := view.toolOutputs[source]
	if entry == nil || entry.updatedAt != activity.UpdatedAt || entry.activity == nil {
		return activity, true
	}
	// Keep what the timeline merged into this row; only the output is read back.
	whole := *entry.activity
	activity.Title, activity.Tool, activity.Payload, activity.OutputOmitted = whole.Title, whole.Tool, whole.Payload, false
	if whole.Detail != "" {
		activity.Detail = whole.Detail
	}
	return activity, false
}

// chatToolOutputPending stands in for the details of a row whose output is
// still to be read. It starts the read when the row is first expanded.
func (d *desktop) chatToolOutputPending(view *chatView, activity c.ChatActivity, source string) func(*n.Context) {
	return func(ctx *n.Context) {
		entry := d.readChatToolOutput(view, activity, source)
		text := d.tr.ChatLoading()
		if entry.err != nil {
			text = d.tr.UserError(entry.err, "userErrors.chat")
		}
		n.Text(ctx, text).FillWidth().Wrap().FontSize(d.theme.UIFontSize).TextColor(d.theme.Tokens.Color("muted-foreground"))
	}
}

func (d *desktop) readChatToolOutput(view *chatView, activity c.ChatActivity, source string) *chatToolOutput {
	if entry := view.toolOutputs[source]; entry != nil && entry.updatedAt == activity.UpdatedAt {
		return entry
	}
	if view.toolOutputs == nil {
		view.toolOutputs = map[string]*chatToolOutput{}
	}
	// Evict one read output, so the other expanded rows keep theirs.
	if len(view.toolOutputs) >= chatToolOutputCache {
		for id, entry := range view.toolOutputs {
			if !entry.loading {
				delete(view.toolOutputs, id)
				break
			}
		}
	}
	entry := &chatToolOutput{updatedAt: activity.UpdatedAt, loading: true}
	view.toolOutputs[source] = entry
	worktree, thread := view.worktreeID, activity.ThreadID
	go func() {
		whole, err := d.client.ReadChatActivity(context.Background(), worktree, thread, source)
		mygo.RunOnMain(func() {
			entry.loading, entry.activity, entry.err = false, whole, err
			if view.toolOutputs[source] == entry && d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
	return entry
}

type toolActionLine struct {
	lead, name, path, tail, imageActivity string
}

// Localized sentences keep the path as a separate, independently actionable span.
func toolActionSentence(tr i18n.Translator, a chatCommandAction, status, path string) toolActionLine {
	line := toolActionLine{lead: chatToolActionLabel(tr, a.Type, status), path: path}
	name := toolText(a.Name, a.Path)
	if name != "" {
		line.name = c.HostPathName(name)
	}
	if a.Type == "listFiles" && (a.Path == "" || a.Path == ".") {
		line.name = tr.ChatResponseCurrentDirectory()
	}
	if a.Type == "unknown" || a.Type == "run" {
		line.tail = a.Command
		return line
	}
	if line.name == "" {
		line.tail = a.Query
		return line
	}
	phase := 0
	switch status {
	case "running":
		phase = 1
	case "done":
		phase = 2
	}
	const marker = "\x00"
	var text string
	switch a.Type {
	case "listFiles":
		text = []func(string) string{tr.ChatResponseScopeListIdle, tr.ChatResponseScopeListActive, tr.ChatResponseScopeListComplete}[phase](marker)
	case "search", "find":
		if a.Query == "" {
			return line
		}
		formats := [3]func(string, string) string{tr.ChatResponseScopeSearchIdle, tr.ChatResponseScopeSearchActive, tr.ChatResponseScopeSearchComplete}
		if a.Type == "find" {
			formats = [3]func(string, string) string{tr.ChatResponseScopeFindIdle, tr.ChatResponseScopeFindActive, tr.ChatResponseScopeFindComplete}
		}
		text = formats[phase](marker, a.Query)
	default:
		return line
	}
	line.lead, line.tail, _ = strings.Cut(text, marker)
	return line
}

type chatSearchPathCache struct {
	action    chatCommandAction
	cwd, path string
}

func (cache *chatSearchPathCache) resolve(action chatCommandAction, cwd string) string {
	if cache.action != action || cache.cwd != cwd {
		cache.action, cache.cwd, cache.path = action, cwd, chatSearchPath(action, cwd)
	}
	return cache.path
}

// Providers may abbreviate the path to a basename. Only link a basename
// recovered from a literal search operand; ambiguous records stay plain text.
func chatSearchPath(action chatCommandAction, cwd string) string {
	operand := action.Path
	if operand == "" {
		return ""
	}
	if filepath.Base(operand) == operand {
		operand = chatSearchOperand(action)
	}
	return chatCommandOperandPath(operand, cwd)
}

func chatListingPath(operand, cwd string) string {
	if operand == "" {
		operand = "."
	}
	return chatCommandOperandPath(operand, cwd)
}

func chatCommandOperandPath(operand, cwd string) string {
	if operand == "" {
		return ""
	}
	// Joining or cleaning ".." can cross a symlink differently from the
	// command's host. Keep such operands as text without offering path actions.
	hasParent := func(value string) bool {
		for component := range strings.SplitSeq(filepath.ToSlash(value), "/") {
			if component == ".." {
				return true
			}
		}
		return false
	}
	if hasParent(operand) {
		return ""
	}
	if filepath.IsAbs(operand) || cwd == "" {
		return operand
	}
	if !filepath.IsAbs(cwd) || hasParent(cwd) {
		return ""
	}
	return filepath.Join(cwd, operand)
}

func chatSearchOperand(action chatCommandAction) string {
	script, err := syntax.NewParser().Parse(strings.NewReader(action.Command), "")
	if err != nil || len(script.Stmts) != 1 {
		return ""
	}
	call, ok := script.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) < 2 {
		return ""
	}
	args := call.Args[1:]
	command := strings.TrimSuffix(filepath.Base(call.Args[0].Lit()), ".exe")
	var paths []string
	switch command {
	case "find":
		for _, arg := range args {
			word := literalSearchWord(arg)
			if word == "" {
				return ""
			}
			if strings.HasPrefix(word, "-") || word == "(" || word == "!" {
				break
			}
			paths = append(paths, word)
		}
	case "rg", "grep":
		paths = grepSearchPaths(command, args, action.Query)
	default:
		return ""
	}
	match := ""
	for _, p := range paths {
		if filepath.Base(p) == action.Path {
			if match != "" && match != p {
				return ""
			}
			match = p
		}
	}
	return match
}

// Only consume options with known arity. In particular, glob arguments and
// patterns must never be mistaken for files with the same name.
func grepSearchPaths(command string, args []*syntax.Word, query string) []string {
	shortFlags, shortValues := "inHIRrslwEFvxuohT", "mABCe"
	if command == "rg" {
		shortFlags, shortValues = "inHIslwFvSxuo", "rgmtTABCeE"
	}
	var paths []string
	pattern, options := false, true
	for i := 0; i < len(args); i++ {
		word := literalSearchWord(args[i])
		if word == "" {
			return nil
		}
		if options && strings.HasPrefix(word, "-") {
			flag, _, inline := strings.Cut(word, "=")
			if !strings.HasPrefix(word, "--") {
				// A short option taking a value consumes the rest of the cluster
				// (for example -nm20), or the next word when nothing follows.
				short := strings.TrimLeft(word[1:], shortFlags)
				if short == "" && len(word) > 1 {
					continue
				}
				if short == "" || !strings.ContainsRune(shortValues, rune(short[0])) {
					return nil
				}
				flag, inline = "-"+short[:1], len(short) > 1
			}
			switch flag {
			case "--":
				options = false
			case "--files":
				pattern = true
			case "-r", "--replace", "-E", "--encoding", "-g", "--glob", "--iglob", "-m", "--max-count", "-t", "--type", "-T", "--type-not", "-A", "-B", "-C", "--context", "--before-context", "--after-context", "-e", "--regexp":
				if !inline {
					i++
					if i >= len(args) {
						return nil
					}
				}
				if flag == "-e" || flag == "--regexp" {
					pattern = true
				}
			case "--hidden", "--line-number", "--ignore-case", "--fixed-strings", "--no-ignore", "--smart-case", "--no-heading", "--with-filename", "--files-with-matches", "--word-regexp":
			default:
				return nil
			}
			continue
		}
		if !pattern {
			if word != query {
				return nil
			}
			pattern = true
		} else {
			paths = append(paths, word)
		}
	}
	return paths
}

func literalSearchWord(word *syntax.Word) string {
	if len(word.Parts) == 1 {
		return literalSearchPart(word.Parts[0])
	}
	// Adjacent quoted literals, such as -g'*.go', form one argument.
	var value strings.Builder
	for _, part := range word.Parts {
		literal := literalSearchPart(part)
		if literal == "" {
			return ""
		}
		value.WriteString(literal)
	}
	return value.String()
}

func literalSearchPart(part syntax.WordPart) string {
	switch part := part.(type) {
	case *syntax.Lit:
		if strings.ContainsAny(part.Value, "*?[]{}~") {
			return ""
		}
		if filepath.Separator == '\\' || !strings.Contains(part.Value, `\`) {
			return part.Value
		}
	case *syntax.SglQuoted:
		if !part.Dollar {
			return part.Value
		}
	case *syntax.DblQuoted:
		if !part.Dollar && len(part.Parts) == 1 {
			if lit, ok := part.Parts[0].(*syntax.Lit); ok && !strings.ContainsAny(lit.Value, "\n\r") && !strings.Contains(lit.Value, `\$`) {
				return lit.Value
			}
		}
	}
	return ""
}

func nonemptyToolParts(a, b string) []string {
	var parts []string
	if a != "" {
		parts = append(parts, a)
	}
	if b != "" {
		parts = append(parts, b)
	}
	return parts
}

func (d *desktop) chatToolBranch(row n.Element, last bool) {
	rail := d.theme.Tokens.Color("foreground").Alpha(.16)
	row.Draw(func(p *n.Painter, r n.Rect) {
		end := r.H
		if last {
			end = 7
		}
		p.Line(r.X+14, r.Y, r.X+14, r.Y+end, 1, rail)
		var branch n.Path
		branch.MoveTo(r.X+14, r.Y+7).QuadTo(r.X+14, r.Y+16, r.X+23, r.Y+16)
		p.StrokePath(&branch, 1, rail)
	})
}

func (d *desktop) chatToolActionRow(ctx *n.Context, root n.Element, view *chatView, id string, line toolActionLine, action, status string, tree, last bool, details func(*n.Context)) {
	t, tr := d.theme, d.tr
	tone := t.Tokens.Color("faint-foreground")
	root.FillWidth().MinWidth(0).Shrink(0)
	if tree {
		d.chatToolBranch(root.Padding(0, 0, 0, 24), last)
	}
	hasDetails := details != nil || status == "failed"
	open := view.expanded[id] && hasDetails
	disclosure := n.Local(root, "tool-details", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		n.Row(ctx).FillWidth().MinWidth(0).Height(chatProcessRowHeight).AlignItems(n.Center).Gap(3).TextColor(tone).Children(func() {
			if hasDetails {
				label := tr.ChatResponseToggleToolDetails(strings.TrimSpace(line.lead + " " + line.name + " " + line.tail))
				if action == "reasoning" {
					label = tr.ChatResponseReasoningSummary() + " · " + line.lead
				}
				trigger := t.ButtonBase(ctx, false).Role(n.RoleButton).Label(label).Expanded(open).Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(u.RadiusMD)
				if trigger.Hovered() {
					trigger.Background(t.Tokens.Color("state-hover"))
				}
				trigger.FocusRing(trigger.FocusVisible()).FocusRingColor(t.Tokens.Color("ring"))
				if trigger.Clicked() {
					view.holdChatTitle(trigger)
					if open {
						view.collapseDisclosure(id)
					} else {
						view.expanded[id] = true
					}
					ctx.AnimationFrame()
				}
			}
			if tree && view.expanded[id] {
				// A grouped row closes with its tool group and folded Turn.
				view.ownDisclosure(id)
			}
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() { n.Icon(ctx, icons.Get(chatToolIcon(action), false)).Size(16, 16) })
			if lead := strings.TrimSpace(line.lead); lead != "" {
				var text n.Element
				if status == "running" {
					text = t.ThinkingShimmer(ctx, lead)
				} else {
					text = n.Text(ctx, lead)
				}
				text.SingleLine().MinWidth(0)
				if action == "reasoning" {
					t.TooltipIfTruncated(ctx, text, text, lead)
				}
				if line.name != "" || line.tail != "" {
					text.Shrink(0).MaxWidthPercent(40)
				}
			}
			imageClicked := false
			if line.name != "" {
				link := n.Text(ctx, line.name).SingleLine().MinWidth(0).Shrink(0).MaxWidthPercent(55)
				worktree := view.snapshot.Thread.WorktreeID
				if action == "view-image" {
					link.Role(n.RoleButton).Focusable().Cursor(t.ActionCursor(false))
					imageClicked = link.Clicked()
				} else if target, ok := resolveChatPath(line.path, d.chatWorktreePath(worktree), false); line.path != "" && ok && (target.inside || d.chatWorktreeIsLocal(worktree)) {
					dir := chatToolPathKind(action, line.path)
					if !dir || target.inside {
						d.styleChatInlineLink(ctx, link, chatLinkLocation(target))
						link.ZIndex(1).TextColor(t.Tokens.Color("muted-foreground")).DottedUnderline().Label(tr.ChatResponseOpenFilePath(target.full))
						d.chatPathInteraction(ctx, link, worktree, target, dir, false)
					}
				}
			}
			if tail := strings.TrimSpace(line.tail); tail != "" {
				text := n.Text(ctx, tail).SingleLine().MinWidth(0).FontFeatures("tnum")
				t.TooltipIfTruncated(ctx, text, text, tail)
			}
			var badge string
			switch status {
			case "unknown":
				badge = tr.NotificationsStatusUnknown()
			case "timedOut":
				badge = tr.ChatResponseTimedOut()
			case "declined":
				badge = tr.NotificationsStatusDenied()
			case "interrupted":
				badge = tr.ChatResponseInterrupted()
			}
			if badge != "" {
				n.Text(ctx, badge).SingleLine().Shrink(0)
			}
			if action == "view-image" && line.path != "" {
				n.Box(ctx).Grow(1)
				d.chatViewedImageThumbnail(ctx.Key(line.path).Key(status), view, line.imageActivity, line.path, imageClicked)
			}
			if hasDetails {
				d.chatToolChevron(ctx, open)
			}
		})
		if hasDetails {
			t.AgentDisclosureWithOptions(ctx, disclosure, open, u.AgentDisclosureOptions{LazyMount: true}, func() {
				n.Column(ctx).FillWidth().MinWidth(0).Gap(12).Padding(8, 0, 4, 28).Children(func() {
					if status == "failed" {
						n.Text(ctx, tr.ChatResponseFailed()).Role(n.RoleStatus).TextColor(t.Tokens.Color("destructive"))
					}
					if details != nil {
						details(ctx)
					}
				})
			})
		}
	})
}

func (d *desktop) chatToolChevron(ctx *n.Context, open bool) {
	icon := n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0)
	rotation := float32(0)
	if open {
		rotation = 90
	}
	if !ctx.Preferences().ReduceMotion {
		rotation = icon.AnimateTo("tool-chevron", rotation, d.theme.Tokens.Animation("motion-base", "easing-standard"))
	}
	icon.Rotate(rotation)
}

func (d *desktop) chatToolCodeSection(ctx *n.Context, title, code, metadata, copyText, filename string) {
	t := d.theme
	n.Column(ctx).FillWidth().MinWidth(0).Gap(4).Children(func() {
		n.Row(ctx).FillWidth().Height(24).PaddingX(2).Gap(4).AlignItems(n.Center).Children(func() {
			n.Text(ctx, title).Grow(1).FontSize(t.UIFontSize).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground"))
			if metadata != "" {
				n.Text(ctx, metadata).TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.UIFontSize).FontFeatures("tnum")
			}
			if copyText != "" {
				copy := t.Button(ctx, u.ButtonOptions{Label: d.tr.ChatResponseCopy(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
					n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(14, 14)
				}})
				if copy.Clicked() {
					ctx.Services().WriteClipboardData(transfer.TextData(copyText))
				}
			}
		})
		surface := t.Tokens.Color("sunken")
		u.CodeBlockBody(n.Scroll(ctx).MaxHeight(384)).Background(surface).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).Children(func() {
			if filename == "" {
				n.Text(ctx, code).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize).Selectable()
				return
			}
			box := n.Box(ctx).FillWidth().MinWidth(0)
			st := n.Local(box, "source", func() editor.State {
				return editor.State{ReadOnly: true, FitContent: true, LineNumbers: editor.LineNumbersOff, NoFolding: true, NoActiveLine: true}
			})
			if st.Buffer == nil {
				st.Buffer = editor.NewBuffer(code)
			} else if st.Buffer.String() != code {
				st.Buffer.Set(code)
			}
			st.Buffer.SetLanguage(editorappearance.FileLanguage(filename))
			st.Font, st.Theme, st.Label = n.Font{Family: t.CodeFont, Size: t.CodeFontSize}, d.readOnlyEditorTheme(), title
			st.Theme.Background = surface
			box.Children(func() { editor.View(ctx, st).FillWidth().MinWidth(0) })
		})
	})
}

// chatToolAction names what kind of work a tool call does, also for records that
// carry only the Provider's own item.
func chatToolAction(a c.ChatActivity, item map[string]any) string {
	if a.Tool != nil && a.Tool.Action != "" {
		return string(a.Tool.Action)
	}
	if action := toolText(a.Payload["action"]); action != "" {
		return action
	}
	switch item["type"] {
	case "commandExecution":
		return "run"
	case "fileChange":
		return "edit"
	case "webSearch":
		return "search"
	}
	return ""
}

// The collapsed group describes the invocation, never its streaming output.
func (d *desktop) runningToolHeader(a c.ChatActivity) (string, string) {
	if tool := chatToolIdentityFor(a); tool.computerUse {
		return tool.label(d.tr), chatToolIcon("tool")
	}
	item := chatToolPayload(a)
	if paths, ok := viewedImagePaths(a, item); ok {
		label := d.tr.ToolViewingImage()
		if len(paths) > 0 {
			label += " " + c.HostPathName(paths[len(paths)-1])
		}
		return label, chatToolIcon("view-image")
	}
	action := chatToolAction(a, item)
	target := toolText(a.Payload["target"], item["command"], item["query"], item["path"], item["tool"], a.Title)
	if actions := chatCommandActions(a, item); len(actions) == 1 {
		op := actions[0]
		if op.Command == "" && op.Type == "unknown" {
			op.Command = target
		}
		line := toolActionSentence(d.tr, op, "running", op.Path)
		return strings.TrimSpace(line.lead + " " + line.name + " " + line.tail), chatToolIcon(op.Type)
	}
	if action == "edit" {
		if changes := chatToolChanges(a); len(changes) == 1 {
			target = changes[0].path
		}
	}
	switch action {
	case "read", "listFiles", "search", "find", "edit", "unknown", "run", "use-skill", "lookup-tool", "open-page":
	default:
		action = "tool"
	}
	return strings.TrimSpace(chatToolActionLabel(d.tr, action, "running") + " " + target), chatToolIcon(action)
}

func (d *desktop) chatToolGroupHeader(row chatTurnRow) (label, icon, outcome string, live bool) {
	label, icon, outcome = d.chatToolGroupSummary(row.members)
	var latest *c.ChatActivity
	waiting := ""
	settled, pending := true, false
	for _, member := range row.members {
		if member.waiting != "" {
			waiting = member.waiting
		}
		if member.entry.tool() {
			switch member.entry.activity.Status {
			case "running":
				if member.toolLive {
					latest = member.entry.activity
				}
				settled = false
			case "pending", "unknown", "":
				pending = pending || member.toolLive && member.entry.activity.Status == "pending"
				settled = false
			}
		}
	}
	live = latest != nil
	if live {
		label, icon = d.runningToolHeader(*latest)
	}
	if phase := row.phase; phase != nil {
		if (live || row.phaseOpen) && phase.Summary != "" {
			label, live, icon = phase.Summary, true, chatToolIcon("tool")
		} else if settled && !row.phaseOpen && phase.Past != "" {
			label, icon = phase.Past, chatToolIcon("tool")
		}
	}
	switch {
	case row.integration.browser:
		live = latest != nil || pending
		if live {
			label = d.tr.ChatBrowserToolUsing()
		} else {
			label = d.tr.ChatBrowserToolUsed()
		}
		icon = chatToolIcon("browser")
	case row.integration.name != "":
		label, icon = chatIntegrationLabel(row.integration.name), chatToolIcon("tool")
	}
	if settled && !live {
		if title := completedToolGroupTitle(row.members); title != "" {
			label = title
		}
	}
	if waiting != "" {
		live = false
		label = d.tr.NavigationAgentActivityWaitingInput()
		if waiting == "approval" {
			label = d.tr.NavigationAgentActivityWaitingPermission()
		}
	}
	return
}

// Match the rendered group after prose, interaction, and pagination boundaries.
func completedToolGroupTitle(members []chatTurnRow) string {
	var summaries []*c.ChatToolGroupSummary
	for _, row := range members {
		if row.entry.tool() && row.entry.activity.GroupSummary != nil {
			summaries = append(summaries, row.entry.activity.GroupSummary)
		}
	}
	if len(summaries) == 0 {
		return ""
	}
	callIDs := make(map[string]bool, len(members))
	for _, row := range members {
		if !row.entry.tool() {
			continue
		}
		activity := row.entry.activity
		id := toolText(activity.ToolCallID, activity.ItemID)
		if id == "" || callIDs[id] {
			return ""
		}
		callIDs[id] = true
	}
	for i := len(summaries) - 1; i >= 0; i-- {
		summary := summaries[i]
		if len(summary.CallIDs) != len(callIDs) || strings.TrimSpace(summary.Title) == "" {
			continue
		}
		seen := make(map[string]bool, len(callIDs))
		for _, id := range summary.CallIDs {
			if callIDs[id] {
				seen[id] = true
			}
		}
		if len(seen) == len(callIDs) {
			return summary.Title
		}
	}
	return ""
}

func (d *desktop) chatToolGroup(ctx *n.Context, view *chatView, row chatTurnRow) {
	t := d.theme
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	open := view.expanded[row.id]
	label, icon, outcome, live := d.chatToolGroupHeader(row)
	accessibleLabel := label
	if outcome != "" {
		accessibleLabel += " · " + outcome
	}

	root := n.Column(ctx.Key(row.id)).FillWidth().MinWidth(0)
	disclosure := n.Local(root, "tool-group", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		visible := open
		motion := t.Tokens.Animation("motion-fast", "easing-standard")
		trigger := t.Button(ctx, u.ButtonOptions{Label: accessibleLabel, Variant: u.ButtonGhost, Children: func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				n.Icon(ctx.Key("summary-icon"), icons.Get(icon, false)).Size(16, 16).
					ContentTransition(n.ContentTransition{Animation: &motion})
			})
			var title n.Element
			if live {
				title = t.ThinkingShimmer(ctx.Key("summary-label"), label)
			} else {
				title = n.Text(ctx.Key("summary-label"), label)
			}
			title.MinWidth(0).SingleLine().FontWeight(400).FontFeatures("tnum")
			if outcome != "" {
				n.Text(ctx, outcome).SingleLine().MinWidth(0).MaxWidthPercent(46).Shrink(0).FontFeatures("tnum").TextColor(t.Tokens.Color("destructive"))
			}

			d.chatToolChevron(ctx, open)
		}}).Height(chatProcessRowHeight).FillWidth().MinWidth(0).Justify(n.Start).Padding(2, 4, 2, 2).Radius(u.RadiusMD).Gap(6).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground")).Expanded(open)
		if visible {
			trigger.Draw(func(p *n.Painter, r n.Rect) {
				p.Line(r.X+14, r.Y+24, r.X+14, r.Y+r.H, 1, t.Tokens.Color("foreground").Alpha(.16))
			})
		}
		if trigger.Clicked() {
			view.holdChatTitle(trigger)
			if open {
				view.collapseDisclosure(row.id)
			} else {
				view.expanded[row.id] = true
			}
			ctx.AnimationFrame()
		}
		if view.expanded[row.id] {
			view.ownDisclosure(row.id)
		}
		members := row.members
		t.AgentDisclosureWithOptions(ctx, disclosure, visible, u.AgentDisclosureOptions{LazyMount: true}, func() {
			_, height := ctx.Size()
			defer view.enterDisclosure(row.id)()
			n.Scroll(ctx).MaxHeight(min(384, .4*height)).FillWidth().Children(func() {
				for i, member := range members {
					last := i == len(members)-1
					key := ctx.Key(member.id)
					switch {
					case member.entry.tool():
						d.chatToolRows(key, view, *member.entry.activity, member.entry.outputSource, member.toolLive, true, last)
					case member.entry.reasoning():
						d.chatGroupedReasoning(key, view, member, last)
					}
				}
			})
		})
	})
}

// Only promote a complete, standalone Markdown heading. Leave mixed inline
// formatting and ordinary prose to the message renderer.
func chatReasoningHeading(line string) string {
	line = strings.TrimSpace(line)
	if inner, ok := strings.CutPrefix(line, "**"); ok {
		if title, closed := strings.CutSuffix(inner, "**"); closed && !strings.ContainsAny(title, "*`[]") {
			return strings.TrimSpace(title)
		}
	}
	prefix, title, ok := strings.Cut(line, " ")
	if ok && len(prefix) >= 1 && len(prefix) <= 6 && strings.Trim(prefix, "#") == "" && !strings.ContainsAny(title, "*`[]") {
		return strings.TrimSpace(title)
	}
	return ""
}

func (d *desktop) chatGroupedReasoning(ctx *n.Context, view *chatView, row chatTurnRow, last bool) {
	message := *row.entry.message
	first, rest, _ := strings.Cut(strings.TrimSpace(message.Content), "\n")
	title := chatReasoningHeading(first)
	if title != "" {
		message.Content = strings.TrimSpace(rest)
	} else {
		title = d.tr.ChatResponseReasoningSummary()
	}
	var details func(*n.Context)
	if message.Content != "" {
		details = func(ctx *n.Context) {
			if heading := chatReasoningHeading(message.Content); !strings.Contains(message.Content, "\n") && heading != "" {
				n.Text(ctx, heading).FillWidth().Wrap().Selectable().FontSize(d.theme.UIFontSize).TextColor(d.theme.Tokens.Color("muted-foreground"))
				return
			}
			d.chatMarkdown(ctx, view, message)
		}
	}
	d.chatToolActionRow(ctx, n.Column(ctx.Key(row.id)), view, row.id, toolActionLine{lead: title}, "reasoning", "", true, last, details)
}

// A path chip owns its clicks independently of the surrounding disclosure.
func (d *desktop) chatPathChip(ctx *n.Context, worktree, value, action string) {
	t, tr := d.theme, d.tr
	target, ok := resolveChatPath(value, d.chatWorktreePath(worktree), false)
	if !ok {
		n.Text(ctx, value).SingleLine().MinWidth(0)
		return
	}
	display := c.HostPathName(chatPathDisplay(target))
	group := n.Row(ctx).ZIndex(1).MinWidth(0).Gap(2).AlignItems(n.Center)
	directory := chatToolPathKind(action, value)
	if action == "search" {
		// Listings only inform the icon. The search may reference a file
		// created since the listing; validate it when the user opens it.
		switch d.chatPathKind(ctx, group, worktree, target) {
		case "directory":
			directory = true
		case "file", "symlink":
			directory = false
		}
	}
	group.Children(func() {
		// Keep the link inline, as in Markdown. MyGo preserves dotted decoration
		// on inline spans but resolves a paragraph-level underline as solid.
		n.Text(ctx, "").SingleLine().MinWidth(0).Children(func() {
			link := n.Text(ctx, "")
			d.chatInlineFileLabel(ctx, link, worktree, display, target, true, directory, "", false)
			link.Label(tr.ChatResponseOpenFilePath(target.full))
		})
		copy := t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseCopyFilePath(target.full), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
			n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(14, 14)
		}}).Shrink(0)
		if !group.Hovered() && !copy.FocusVisible() {
			copy.Opacity(0)
		}
		if copy.Clicked() {
			_ = mygo.Clipboard.Write(transfer.TextData(target.full))
		}
	})
}
