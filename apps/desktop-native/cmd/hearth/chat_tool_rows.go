package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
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
		n.Row(ctx).Height(28).Gap(6).Padding(0, 2).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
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
		d.chatToolActionRow(ctx, view, activity.ID, activity.ID, 0, label, target, command, detail, count, exitLabel, action, status, hasExitCode, tree, last, after, filePath, extra)
		return
	}
	for i, action := range actions {
		target := action.Name
		switch action.Type {
		case "search":
			target = strings.Join(nonemptyToolParts(action.Query, action.Path), " · ")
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
		id := fmt.Sprintf("%s:command-action:%d", activity.ID, i)
		final := i == len(actions)-1
		var spacing float32
		if final {
			spacing = after
		}
		d.chatToolActionRow(ctx, view, id, activity.ID, len(actions), chatToolActionLabel(tr, action.Type, status), target, command, detail, count, exitLabel, action.Type, status, hasExitCode, tree, last && final, spacing, chatActionPath(action), nil)
	}
}

func chatActionPath(action chatCommandAction) string {
	switch action.Type {
	case "read", "search":
		return action.Path
	case "listFiles":
		if action.Path == "" {
			return "."
		}
		return action.Path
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

func (d *desktop) chatToolActionRow(ctx *n.Context, view *chatView, id, activityID string, actions int, label, target, command, detail, count, exitLabel, action, status string, hasExitCode, tree, last bool, after float32, filePath string, extra func(*n.Context)) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	open := view.expanded[id]
	root := n.Column(ctx.Key(id)).FillWidth().MinWidth(0)
	if tree {
		root.Padding(0, 0, after, 24).Draw(func(p *n.Painter, r n.Rect) {
			rail := t.Tokens.Color("foreground").Alpha(.16)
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
				t.ThinkingShimmer(ctx, label).FontWeight(400).Shrink(0)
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
			t.TooltipIfTruncated(ctx, trigger, targetText, target)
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
				d.chatPathChip(ctx, view.snapshot.Thread.WorkspaceID, filePath, chatToolPathKind(action, filePath))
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
				t.ThinkingShimmer(ctx, label).Grow(1).MinWidth(0).SingleLine().FontWeight(400)
			} else {
				n.Text(ctx, label).Grow(1).MinWidth(0).SingleLine().FontWeight(400)
			}
			if failed {
				n.Icon(ctx, icons.Get("CancelCircleIcon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("destructive"))
			}
			d.chatToolChevron(ctx, open)
		}}).Height(28).FillWidth().MinWidth(0).Justify(n.Start).Padding(2, 4, 2, 2).Radius(u.RadiusMD).Gap(6).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Expanded(open)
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
						n.Column(ctx.Key(member.id)).FillWidth().Padding(0, 0, after, 24).Children(func() {
							d.renderChatTurnRow(ctx, view, member, nil, preserveScroll)
						})
					}
				}
			})
		})
	})
}

// A path chip owns its clicks independently of the surrounding disclosure.
func (d *desktop) chatPathChip(ctx *n.Context, workspace, value string, directory bool) {
	t, tr := d.theme, d.tr
	target, ok := resolveChatPath(value, d.chatWorkspacePath(workspace), false)
	if !ok {
		n.Text(ctx, value).SingleLine().MinWidth(0)
		return
	}
	display := chatPathDisplay(target)
	group := n.Row(ctx).MinWidth(0).Gap(2).AlignItems(n.Center)
	group.Children(func() {
		var displayText n.Element
		chip := t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseOpenFilePath(display), Disabled: directory, Variant: u.ButtonGhost, Children: func() {
			n.Box(ctx).Size(16, 16).Shrink(0).Children(func() {
				if directory {
					n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(16, 16)
				} else {
					fileicons.Draw(ctx, value, t.Tokens.Dark)
				}
			})
			displayText = n.Text(ctx, display).SingleLine().MinWidth(0).Font(t.CodeFont).FontSize(t.UIFontSize)
		}}).Height(24).MinWidth(0).Gap(4).Padding(2, 6).Radius(u.RadiusSM).Justify(n.Start).Background(t.Tokens.Color("sunken"))
		// The full path adds information only when the chip shows less of it.
		t.TooltipWithOptions(ctx, chip, target.full, u.TooltipOptions{Hidden: target.full == display && !displayText.Truncated()})
		if !directory && chip.Clicked() {
			d.openChatPath(workspace, target)
		}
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
