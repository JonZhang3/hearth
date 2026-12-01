package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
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

type chatCommandAction struct {
	Type, Command, Path, Name, Query string
}

func chatToolPayload(activity c.ChatActivity) map[string]any {
	payload := activity.Payload
	if _, ok := payload["commandActions"]; ok {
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

func chatCommandActions(item map[string]any) []chatCommandAction {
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
	case "read", "listFiles":
		return "read"
	case "search":
		return "search"
	default:
		return "run"
	}
}

func chatToolIcon(action string) string {
	switch action {
	case "read", "listFiles":
		return "File01Icon"
	case "search":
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
		"read":      {tr.ChatResponseActionsReadIdle, tr.ChatResponseActionsReadActive, tr.ChatResponseActionsReadComplete},
		"listFiles": {tr.ChatResponseActionsListFilesIdle, tr.ChatResponseActionsListFilesActive, tr.ChatResponseActionsListFilesComplete},
		"search":    {tr.ChatResponseActionsSearchIdle, tr.ChatResponseActionsSearchActive, tr.ChatResponseActionsSearchComplete},
		"run":       {tr.ChatResponseActionsRunIdle, tr.ChatResponseActionsRunActive, tr.ChatResponseActionsRunComplete},
		"edit":      {tr.ChatResponseActionsEditIdle, tr.ChatResponseActionsEditActive, tr.ChatResponseActionsEditComplete},
		"tool":      {tr.ChatResponseActionsToolIdle, tr.ChatResponseActionsToolActive, tr.ChatResponseActionsToolComplete},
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
	return labels[action][phase]()
}

func (d *desktop) chatToolRows(ctx *n.Context, view *chatView, activity c.ChatActivity, tree, last bool, after float32) {
	t, tr := d.theme, d.tr
	item := chatToolPayload(activity)
	actions := chatCommandActions(item)
	compound := len(actions) > 1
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
	exitCode, hasExitCode := item["exitCode"].(float64)
	if !hasExitCode {
		exitCode, hasExitCode = p["exitCode"].(float64)
	}
	var exitLabel string
	if hasExitCode && exitCode != 0 {
		exitLabel = fmt.Sprintf("%s: %d", tr.ChatResponseExitCode(), int(exitCode))
	}
	status := activity.Status
	if compound && status != "done" {
		label := tr.ChatResponsePending()
		if status == "running" {
			label = tr.ChatResponseRunning()
		}
		if status == "failed" {
			label = tr.ChatResponseFailed()
		}
		n.Row(ctx).Height(28).Gap(6).Padding(0, 2).AlignItems(n.Center).TextColor(t.Tokens.Color("faint-foreground")).Children(func() {
			n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(16, 16)
			n.Text(ctx, tr.ToolDetailsCommand()).FontSize(t.UIFontSize).FontWeight(400)
			n.Text(ctx, label).Grow(1).FontSize(t.UIFontSize)
			if count != "" {
				n.Text(ctx, count).FontSize(t.UIFontSize)
			}
		})
	}
	if compound {
		status, count = "pending", ""
	}
	if len(actions) == 0 {
		kind, _ := item["type"].(string)
		action, _ := activity.Payload["action"].(string)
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
			target = toolText(command, activity.Detail)
		}
		label := toolText(p["title"], item["tool"], p["toolName"], activity.Title)
		changes := chatToolChanges(activity)
		if len(changes) > 0 {
			action = "edit"
			target = tr.ChatResponseChangedFileCount(len(changes))
			if len(changes) == 1 {
				target = changes[0].path
			}
		}

		switch action {
		case "read", "edit", "run", "search":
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
		var extra func(*n.Context)
		if len(changes) > 0 || action != "run" || p["itemType"] != "command" && kind != "commandExecution" {
			extra = func(ctx *n.Context) { d.chatNonCommandDetails(ctx, view, activity, changes, detail) }
		}
		d.chatToolActionRow(ctx, n.Column(ctx.Key(activity.ID)), view, activity.ID, activity.ID, 0, label, target, command, detail, count, exitLabel, action, status, hasExitCode, tree, last, after, filePath, extra)
		return
	}
	cwd, _ := item["cwd"].(string)
	for i, action := range actions {
		id := fmt.Sprintf("%s:command-action:%d", activity.ID, i)
		root := n.Column(ctx.Key(id))
		actionPath := action.Path
		switch action.Type {
		case "search":
			cache := n.Local(root, "search-path", func() chatSearchPathCache { return chatSearchPathCache{} })
			actionPath = cache.resolve(action, cwd)
		case "listFiles":
			actionPath = chatListingPath(actionPath, cwd)
		case "read":
		default:
			actionPath = ""
		}
		target := action.Name
		switch action.Type {
		case "search":
			labelPath := actionPath
			if labelPath == "" {
				labelPath = action.Path
			}
			target = strings.Join(nonemptyToolParts(action.Query, labelPath), " · ")
		case "read", "listFiles":
			if target == "" {
				target = action.Path
			}
			if target == "" && action.Type == "listFiles" {
				target = "."
			}
		}
		if target == "" {
			target = action.Command
		}
		if target == "" {
			target = command
		}
		final := i == len(actions)-1
		var spacing float32
		if final {
			spacing = after
		}
		d.chatToolActionRow(ctx, root, view, id, activity.ID, len(actions), chatToolActionLabel(tr, action.Type, status), target, command, detail, count, exitLabel, action.Type, status, hasExitCode, tree, last && final, spacing, actionPath, nil)
	}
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

func (d *desktop) chatToolActionRow(ctx *n.Context, root n.Element, view *chatView, id, activityID string, actions int, label, target, command, detail, count, exitLabel, action, status string, hasExitCode, tree, last bool, after float32, filePath string, extra func(*n.Context)) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("faint-foreground")
	open := view.expanded[id]
	root.FillWidth().MinWidth(0)
	if tree {
		d.chatToolBranch(root.Padding(0, 0, after, 24), last)
	}
	disclosure := n.Local(root, "tool-details", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		toggle := func() {
			for index := range actions {
				delete(view.expanded, fmt.Sprintf("%s:command-action:%d", activityID, index))
			}
			delete(view.expanded, activityID)
			view.expanded[id] = !open
			ctx.AnimationFrame()
		}
		lead := func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				n.Icon(ctx, icons.Get(chatToolIcon(action), false)).Size(16, 16).TextColor(muted)
			})
			if status == "running" {
				t.ThinkingShimmer(ctx, label).Shrink(0)
			} else {
				n.Text(ctx, label).FontSize(t.UIFontSize).FontWeight(400).Shrink(0)
			}
		}
		tail := func() {
			if count != "" {
				n.Text(ctx, count).Shrink(0).FontSize(t.UIFontSize).FontWeight(400)
			}
			if status == "failed" {
				n.Icon(ctx, icons.Get("CancelCircleIcon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("destructive")).Label(tr.ChatResponseFailed())
			}
			d.chatToolChevron(ctx, open)
		}
		details := tr.ChatResponseToggleToolDetails(label)
		if filePath == "" {
			var targetText n.Element
			trigger := t.Button(ctx, u.ButtonOptions{Label: details, Variant: u.ButtonGhost, Children: func() {
				lead()
				targetText = n.Text(ctx, target).SingleLine().MinWidth(0).Grow(1).FontWeight(400)
				tail()
			}}).FillWidth().MinWidth(0).Height(28).Padding(2, 4, 2, 2).Gap(6).Radius(u.RadiusMD).Justify(n.Start).FontSize(t.UIFontSize).FontWeight(400).TextColor(muted).Expanded(open)
			if action != "run" && action != "unknown" {
				t.TooltipIfTruncated(ctx, trigger, targetText, target)
			}
			if trigger.Clicked() {
				toggle()
			}
		} else {
			n.Row(ctx).FillWidth().MinWidth(0).Height(28).Gap(6).Padding(0, 4, 0, 2).AlignItems(n.Center).TextColor(muted).Children(func() {
				// Keep the row and path actions as sibling focus stops. The row
				// trigger is behind the path actions so clicks never invoke both.
				trigger := d.theme.ButtonBase(ctx, false).Role(n.RoleButton).Label(details).Expanded(open).
					Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(u.RadiusMD)
				if trigger.Hovered() {
					trigger.Background(t.Tokens.Color("state-hover"))
				}
				trigger.FocusRing(trigger.FocusVisible()).FocusRingColor(t.Tokens.Color("ring").Alpha(.7))
				if trigger.Clicked() {
					toggle()
				}
				lead()
				if action == "search" {
					query, _, _ := strings.Cut(target, " · ")
					if query != filePath && query != "" {
						n.Text(ctx, query+" ·").SingleLine().MinWidth(0)
					}
				}
				d.chatPathChip(ctx, view.snapshot.Thread.WorktreeID, filePath, action)
				n.Box(ctx).Grow(1)
				tail()
			})
		}
		t.AgentDisclosureWithOptions(ctx, disclosure, open, u.AgentDisclosureOptions{LazyMount: true}, func() {
			n.Column(ctx).FillWidth().MinWidth(0).Gap(12).Padding(8, 0, 4, 28).Children(func() {
				if extra != nil {
					extra(ctx)
					return
				}
				if command != "" {
					d.chatToolCodeSection(ctx.Key("command"), tr.ToolDetailsCommand(), command, "", "")
				}
				if detail != "" || hasExitCode {
					text, copyText := detail, detail
					if command != "" {
						copyText = strings.Join(nonemptyToolParts("$ "+command, detail), "\n")
					}
					if text == "" {
						text = tr.ChatResponseDone()
					}
					d.chatToolCodeSection(ctx.Key("output"), tr.ToolDetailsOutput(), text, exitLabel, copyText)
				}
			})
		})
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

func (d *desktop) chatToolCodeSection(ctx *n.Context, title, code, exitLabel, copyText string) {
	t := d.theme
	n.Column(ctx).FillWidth().MinWidth(0).Gap(4).Children(func() {
		n.Row(ctx).FillWidth().Height(24).PaddingX(2).Gap(4).AlignItems(n.Center).Children(func() {
			n.Text(ctx, title).Grow(1).FontSize(t.UIFontSize).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground"))
			if exitLabel != "" {
				n.Text(ctx, exitLabel).Padding(2, 6).Radius(u.RadiusSM).Background(t.Tokens.Color("destructive").Alpha(.10)).
					TextColor(t.Tokens.Color("destructive")).Font(t.CodeFont).FontSize(t.CodeFontSize)
			}
			if copyText != "" {
				copy := t.Button(ctx, u.ButtonOptions{Label: d.tr.ChatResponseCopy(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
					n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(14, 14)
				}})
				if copy.Clicked() {
					_ = mygo.Clipboard.Write(transfer.TextData(copyText))
				}
			}
		})
		surface := t.Tokens.Color("sunken")
		n.Scroll(ctx).MaxHeight(384).FillWidth().Padding(10, 12).Background(surface).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).Children(func() {
			filename := ""
			switch {
			case title == d.tr.ToolDetailsCommand():
				filename = "command.sh"
			case title == d.tr.ToolDetailsInput() || title == d.tr.ToolDetailsResult() || json.Valid([]byte(code)):
				filename = "result.json"
			}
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
				st.Buffer.SetLanguage(editorappearance.FileLanguage(filename))
			} else if st.Buffer.String() != code {
				st.Buffer.Set(code)
				st.Buffer.SetLanguage(editorappearance.FileLanguage(filename))
			}
			st.Font, st.Theme, st.Label = n.Font{Family: t.CodeFont, Size: t.CodeFontSize}, d.fileEditorTheme(), title
			st.Theme.Background = surface
			box.Children(func() { editor.View(ctx, st).FillWidth().MinWidth(0) })
		})
	})
}

func (d *desktop) chatToolGroup(ctx *n.Context, view *chatView, row chatTurnRow, preserveScroll func()) {
	t, tr := d.theme, d.tr
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	open := view.expanded[row.id]
	var preview []chatTurnRow
	if row.preview {
		for _, member := range row.members {
			if a := member.entry.activity; a != nil && (a.Status == "pending" || a.Status == "running") {
				preview = append(preview, member)
			}
		}
	}
	label, icon, failed := d.chatToolGroupSummary(row.members, len(preview) > 0)
	accessibleLabel := label
	if failed {
		accessibleLabel += ", " + tr.ChatResponseFailed()
	}
	root := n.Column(ctx.Key(row.id)).FillWidth().MinWidth(0)
	disclosure := n.Local(root, "tool-group", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		visible := open || len(preview) > 0
		trigger := t.Button(ctx, u.ButtonOptions{Label: accessibleLabel, Variant: u.ButtonGhost, Children: func() {
			n.Box(ctx).Size(24, 24).Shrink(0).Center().Children(func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			})
			if len(preview) > 0 {
				t.ThinkingShimmer(ctx, label).Grow(1).MinWidth(0).SingleLine()
			} else {
				n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine().FontWeight(400)
			}
			if failed {
				n.Icon(ctx, icons.Get("CancelCircleIcon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("destructive"))
			}
			d.chatToolChevron(ctx, open)
		}}).Height(28).FillWidth().MinWidth(0).Justify(n.Start).Padding(2, 4, 2, 2).Radius(u.RadiusMD).Gap(6).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground")).Expanded(open)
		if visible {
			trigger.Draw(func(p *n.Painter, r n.Rect) {
				p.Line(r.X+14, r.Y+24, r.X+14, r.Y+r.H, 1, t.Tokens.Color("foreground").Alpha(.16))
			})
		}
		if trigger.Clicked() {
			preserveScroll()
			view.expanded[row.id] = !open
			ctx.AnimationFrame()
		}
		members := preview
		if open {
			members = row.members
		}
		// Retain the full content during the closing animation.
		if !visible {
			members = row.members
		}
		t.AgentDisclosureWithOptions(ctx, disclosure, visible, u.AgentDisclosureOptions{LazyMount: true}, func() {
			_, height := ctx.Size()
			n.Scroll(ctx).MaxHeight(min(384, .4*height)).FillWidth().Children(func() {
				for i, member := range members {
					last := i == len(members)-1
					var after float32
					if !last {
						after = 8
					}
					if member.entry.tool() {
						d.chatToolRows(ctx.Key(member.id), view, *member.entry.activity, true, last, after)
					} else {
						row := n.Column(ctx.Key(member.id)).FillWidth().Padding(0, 0, after, 24)
						if a := member.entry.activity; a != nil && a.Kind == chatBrowserCompletionKind {
							d.chatToolBranch(row, last)
						}
						row.Children(func() {
							d.renderChatTurnRow(ctx, view, member, nil, preserveScroll)
						})
					}
				}
			})
		})
	})
}

// A path chip owns its clicks independently of the surrounding disclosure.
func (d *desktop) chatPathChip(ctx *n.Context, worktree, value, action string) {
	t, tr := d.theme, d.tr
	target, ok := resolveChatPath(value, d.chatWorktreePath(worktree), false)
	if !ok {
		n.Text(ctx, value).SingleLine().MinWidth(0)
		return
	}
	display := filepath.Base(chatPathDisplay(target))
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
			d.chatInlineFileLabel(ctx, link, worktree, display, target, true, directory, "")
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
