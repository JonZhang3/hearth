package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// Use the same separation for adjacent process items in the live timeline
// and inside the completed turn disclosure.
const chatProcessGap = 4

type chatTurnRow struct {
	id, kind                       string
	changesTurn, changesRevision   string
	entry                          *chatTimelineEntry
	members                        []chatTurnRow
	start                          time.Time
	duration                       time.Duration
	timed                          bool
	preview, progress, liveProcess bool
}

func (e chatTimelineEntry) turnID() string {
	if e.message != nil {
		if e.message.LogicalTurnID != "" {
			return e.message.LogicalTurnID
		}
		return e.message.TurnID
	}
	if e.activity.LogicalTurnID != "" {
		return e.activity.LogicalTurnID
	}
	return e.activity.TurnID
}

func (e chatTimelineEntry) tool() bool {
	a := e.activity
	if a == nil {
		return false
	}
	return a.Kind == "tool" && a.EventType != "codex.diff.updated" || a.Kind == "diff" && (a.Title == "fileChange" || a.EventType == "codex.fileChange.updated" || a.Payload["type"] == "fileChange")
}

func (e chatTimelineEntry) reasoning() bool {
	return e.message != nil && e.message.Role == "assistant" && e.message.Stream == "reasoning"
}

// projectChatTurnRows preserves prose and interaction boundaries while grouping
// consecutive process rows and folding completed work behind the elapsed time.
func projectChatTurnRows(snapshot *c.ChatThreadSnapshot, entries []chatTimelineEntry, stopping bool) []chatTurnRow {
	stops := map[string]time.Duration{}
	for _, entry := range entries {
		if entry.activity != nil && entry.activity.EventType == "chat.turn.stopped" {
			stops[entry.turnID()] = chatStoppedDuration(*entry.activity)
		}
	}
	var grouped []chatTurnRow
	var process []chatTurnRow
	flush := func() {
		if len(process) == 0 {
			return
		}
		if slices.ContainsFunc(process, func(row chatTurnRow) bool { return row.entry.tool() }) {
			grouped = append(grouped, chatTurnRow{id: "tools:" + process[0].id, kind: "tools", members: process, entry: process[0].entry})
		} else {
			grouped = append(grouped, process...)
		}
		process = nil
	}
	// Imports can contain separate start and completion rows for the same
	// Provider call. Keep its original position and use the terminal payload.
	callPositions := map[[2]string]int{}
	unique := make([]chatTimelineEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.tool() && entry.turnID() != "" {
			callID := entry.activity.ToolCallID
			if callID == "" {
				callID = entry.activity.ItemID
			}
			if callID != "" {
				key := [2]string{entry.turnID(), callID}
				if index, exists := callPositions[key]; exists {
					previous := unique[index].activity
					next := *entry.activity
					if chatToolStatusRank(next.Status) >= chatToolStatusRank(previous.Status) {
						next.ID, next.Ordinal, next.CreatedAt = previous.ID, previous.Ordinal, previous.CreatedAt
						if next.Detail == "" {
							next.Detail = previous.Detail
						}
						unique[index].activity = &next
					}
					continue
				}
				callPositions[key] = len(unique)
			}
		}
		unique = append(unique, entry)
	}
	entries = unique
	activeTaskTurn := activeChatTaskTurn(snapshot.Thread)
	for i := range entries {
		entry := &entries[i]
		progress := entry.activity != nil && entry.activity.EventType == "chat.agent.summary"
		if a := entry.activity; a != nil && a.Kind == "plan" {
			steps := chatTaskItems(*a)
			progress = len(steps) > 0
			if len(steps) == 0 && (steps != nil || strings.TrimSpace(a.Detail) == "" || a.EventType == "claude.todo.updated") || len(steps) > 0 && activeTaskTurn != "" && entry.turnID() == activeTaskTurn {
				continue
			}
		}
		if entry.reasoning() && strings.TrimSpace(entry.message.Content) == "" {
			continue
		}
		row := chatTurnRow{id: entry.key(), entry: entry, progress: progress}
		// Browser completions belong with their surrounding tool activity,
		// but only actual calls contribute to the tool count.
		if entry.reasoning() || entry.tool() || entry.activity != nil && entry.activity.Kind == chatBrowserCompletionKind {
			if len(process) > 0 && process[0].entry.turnID() != entry.turnID() {
				flush()
			}
			process = append(process, row)
			continue
		}
		flush()
		grouped = append(grouped, row)
	}
	flush()
	thread := snapshot.Thread
	latest := thread.LatestTurn
	running := thread.Status == "running"
	headerIndex := len(grouped)
	terminals := map[string]int{}
	users := map[string]string{}
	for i, row := range grouped {
		if latest != nil && row.entry.turnID() == latest.TurnID && headerIndex == len(grouped) {
			headerIndex = i
			if msg := row.entry.message; msg != nil && msg.Role == "user" {
				headerIndex++
			}
		}
		message := row.entry.message
		if message == nil {
			continue
		}
		if row.kind != "" {
			continue
		}
		if message.Role == "user" {
			users[row.entry.turnID()] = message.CreatedAt
		} else if chatFinalAnswer(message) && row.entry.turnID() != "" {
			terminals[row.entry.turnID()] = i
		}
	}
	active := ""
	if latest != nil {
		active = latest.TurnID
	}
	folds := map[int]chatTurnRow{}
	hidden := map[int]bool{}
	first := map[string]int{}
	work := map[string][]int{}
	awaiting := map[string]bool{}
	for _, activities := range [][]c.ChatActivity{snapshot.PendingInteractions, snapshot.Activities} {
		for _, a := range activities {
			if chatPendingTimelineRequest(a) {
				awaiting[(chatTimelineEntry{activity: &a}).turnID()] = true
			}
		}
	}
	for i, row := range grouped {
		entry := row.entry
		turn := entry.turnID()
		if turn == "" || running && turn == active {
			continue
		}
		terminalIndex, complete := terminals[turn]
		if !complete || grouped[terminalIndex].entry.message.Status == "streaming" {
			continue
		}
		if row.kind == "" && entry.message != nil && entry.message.Role == "user" {
			continue
		}
		if _, exists := first[turn]; !exists {
			first[turn] = i
		}
		if i == terminalIndex {
			continue
		}
		if a := entry.activity; row.kind == "" && a != nil && (a.EventType == "chat.agent.summary" || a.Kind == "error" || a.Kind == "warning" || a.Kind == "plan" || a.EventType == "chat.turn.stopped" || a.Status == "pending" || a.Status == "running") {
			continue
		}
		if row.kind == "" && entry.message != nil && entry.message.ProposedPlan {
			continue
		}
		if row.kind == "tools" && (awaiting[""] || awaiting[turn] || slices.ContainsFunc(row.members, func(member chatTurnRow) bool {
			a := member.entry.activity
			return member.entry.message != nil && member.entry.message.Status == "streaming" || a != nil && (a.Status == "pending" || a.Status == "running" || a.Status == "streaming")
		})) {
			continue
		}
		work[turn] = append(work[turn], i)
	}
	for turn, index := range first {
		message := grouped[terminals[turn]].entry.message
		start, end := users[turn], message.UpdatedAt
		var timing struct {
			StartedAt, CompletedAt string
			DurationMs             *int64
		}
		_ = json.Unmarshal(message.TurnTiming, &timing)
		if timing.StartedAt != "" {
			start = timing.StartedAt
		}
		if timing.CompletedAt != "" {
			end = timing.CompletedAt
		}
		if latest != nil && latest.TurnID == turn {
			start = latest.RequestedAt
			if latest.StartedAt != nil {
				start = *latest.StartedAt
			}
			if latest.CompletedAt != nil {
				end = *latest.CompletedAt
			}
		}
		fold := chatCompletedTurnRow(turn, start, end)
		if timing.DurationMs != nil && *timing.DurationMs >= 0 && *timing.DurationMs <= int64((1<<63-1)/time.Millisecond) {
			fold.duration, fold.timed = time.Duration(*timing.DurationMs)*time.Millisecond, true
		}
		if duration, stopped := stops[turn]; stopped {
			fold.duration, fold.timed = duration, true
		}
		for _, member := range work[turn] {
			fold.members = append(fold.members, grouped[member])
			hidden[member] = true
		}
		folds[index] = fold
	}
	// A stopped Turn with no assistant response still has a worked header.
	for i, row := range grouped {
		turn := row.entry.turnID()
		if row.entry.activity == nil || row.entry.activity.EventType != "chat.turn.stopped" {
			continue
		}
		if _, exists := first[turn]; exists {
			continue
		}
		index := i
		for j := i - 1; j >= 0 && grouped[j].entry.turnID() == turn; j-- {
			if message := grouped[j].entry.message; message != nil && message.Role == "user" {
				break
			}
			index = j
		}
		folds[index] = chatTurnRow{id: "turn:" + turn, kind: "worked", timed: true, duration: stops[turn]}
	}
	// One settled row owns the summary, even when the final response precedes later tool events.
	revisions := map[string]string{}
	for _, a := range snapshot.Activities {
		if a.EventType == "codex.diff.updated" || a.Kind == "diff" || a.Kind == "tool" && (a.Payload["action"] == "edit" || a.Payload["itemType"] == "file-change") {
			turn := (chatTimelineEntry{activity: &a}).turnID()
			revisions[turn] = max(revisions[turn], a.UpdatedAt)
		}
	}
	var result []chatTurnRow
	latestHeader := chatTurnRow{}
	if latest != nil {
		start := latest.RequestedAt
		if latest.StartedAt != nil {
			start = *latest.StartedAt
		}
		if running {
			at, _ := time.Parse(time.RFC3339Nano, start)
			latestHeader = chatTurnRow{id: "turn:" + active, kind: "working", start: at, liveProcess: true}
		} else if _, exists := first[active]; !exists && latest.CompletedAt != nil && (latest.State != "failed" || latest.StartedAt != nil) {
			if _, stopped := stops[active]; !stopped {
				latestHeader = chatCompletedTurnRow(active, start, *latest.CompletedAt)
			}
		}
	}
	for i, row := range grouped {
		if i == headerIndex && latestHeader.kind != "" {
			result = append(result, latestHeader)
		}
		if running && row.entry.turnID() == active {
			row.preview = row.kind == "tools"
			msg := row.entry.message
			row.liveProcess = row.preview || row.entry.reasoning() || msg != nil && msg.Role == "assistant" && msg.Phase == "commentary"
		}
		if fold, exists := folds[i]; exists {
			result = append(result, fold)
		}
		if !hidden[i] {
			result = append(result, row)
		}
	}
	if headerIndex == len(grouped) && latestHeader.kind != "" {
		result = append(result, latestHeader)
	}
	if running {
		pending := slices.ContainsFunc(snapshot.PendingInteractions, chatPendingTimelineRequest) ||
			slices.ContainsFunc(snapshot.Activities, chatPendingTimelineRequest)
		streaming := slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool {
			return message.Role == "assistant" && message.Status == "streaming" &&
				strings.TrimSpace(message.Content) != "" && (message.LogicalTurnID == active || message.TurnID == active)
		})
		var agent struct{ Phase string }
		_ = json.Unmarshal(thread.AgentTurn, &agent)
		compacting := slices.ContainsFunc(snapshot.Activities, func(activity c.ChatActivity) bool {
			return activity.Kind == "compaction" && activity.Status == "running"
		})
		stopping = stopping || agent.Phase == "stopping"
		waiting := agent.Phase == "waiting-agents"
		// The final response ends the Turn: between it settling and the
		// thread leaving "running", the agent is not thinking any more. A
		// LatestTurn other than the running one is the Turn before it, still
		// shown as the latest while the new one starts: its answer ends
		// nothing. Waiting for agents goes on after the answer.
		current := latest != nil && (thread.ActiveTurnID == nil || *thread.ActiveTurnID == latest.TurnID)
		answered := current && latest.CompletedAt != nil
		for i := len(grouped) - 1; i >= 0 && current && !answered; i-- {
			if grouped[i].entry.turnID() != active {
				continue
			}
			message := grouped[i].entry.message
			answered = grouped[i].kind == "" && message != nil && message.Status != "streaming" && chatFinalAnswer(message)
			break
		}
		if stopping || !pending && !compacting && (waiting || !answered && !streaming) {
			kind := "thinking"
			if stopping {
				kind = "stopping"
			} else if waiting {
				kind = "waiting"
			}
			result = append(result, chatTurnRow{id: "thinking:" + active, kind: kind, liveProcess: true})
		}
	}
	return placeChatTurnProgress(result, activeTaskTurn, revisions)
}

// Keep each settled turn's tasks and agents together after its last visible row.
// A stop marker stays below the summary, including turns with no final message.
func placeChatTurnProgress(rows []chatTurnRow, active string, revisions map[string]string) []chatTurnRow {
	progress := map[string][]chatTurnRow{}
	last := map[string]int{}
	owners := map[string]int{}
	turnFor := func(row chatTurnRow) string {
		if row.entry != nil {
			return row.entry.turnID()
		}
		if row.kind == "worked" {
			return strings.TrimPrefix(row.id, "turn:")
		}
		return ""
	}
	for i, row := range rows {
		turn := turnFor(row)
		if turn == "" || turn == active {
			continue
		}
		if row.entry != nil && row.entry.activity != nil && row.entry.activity.EventType == "chat.turn.stopped" {
			continue
		}
		last[turn] = i
		if row.progress {
			progress[turn] = append(progress[turn], row)
		}
		if row.kind == "worked" {
			owners[turn] = i
		}
		if row.entry != nil && row.entry.message != nil {
			m := row.entry.message
			if m.Role == "assistant" && (m.Stream == "" || m.Stream == "assistant") && m.Phase != "commentary" && m.Status == "done" {
				owners[turn] = i
			}
		}
	}
	for turn := range revisions {
		if i, exists := last[turn]; exists {
			if _, assigned := owners[turn]; !assigned {
				owners[turn] = i
			}
		}
	}
	result := make([]chatTurnRow, 0, len(rows))
	for i, row := range rows {
		turn := turnFor(row)
		group := progress[turn]
		if len(group) == 0 || !row.progress {
			if owner, ok := owners[turn]; ok && owner == i && len(group) == 0 {
				row.changesTurn, row.changesRevision = turn, revisions[turn]
			}
			result = append(result, row)
		}
		if len(group) > 0 && last[turn] == i {
			group[len(group)-1].changesTurn, group[len(group)-1].changesRevision = turn, revisions[turn]
			result = append(result, group...)
		}
	}
	return result
}

// chatFinalAnswer reports whether message is a reply that can end its Turn:
// the assistant's own text, not commentary on its way or a proposed plan.
func chatFinalAnswer(message *c.ChatMessage) bool {
	return message.Role == "assistant" && (message.Stream == "assistant" || message.Stream == "") &&
		message.Phase != "commentary" && !message.ProposedPlan
}

func chatStoppedDuration(activity c.ChatActivity) time.Duration {
	switch value := activity.Payload["durationMs"].(type) {
	case float64:
		return time.Duration(max(0, value)) * time.Millisecond
	case int64:
		return time.Duration(max(0, value)) * time.Millisecond
	default:
		return 0
	}
}

func chatToolStatusRank(status string) int {
	switch status {
	case "failed":
		return 3
	case "done":
		return 2
	case "resolved":
		return 1
	default:
		return 0
	}
}

func chatPendingTimelineRequest(activity c.ChatActivity) bool {
	return (activity.Kind == "approval" || activity.Kind == "user-input") &&
		(activity.Status == "pending" || activity.Status == "running")
}

func chatCompletedTurnRow(id, start, end string) chatTurnRow {
	from, startErr := time.Parse(time.RFC3339Nano, start)
	to, endErr := time.Parse(time.RFC3339Nano, end)
	return chatTurnRow{id: "turn:" + id, kind: "worked", duration: to.Sub(from), timed: startErr == nil && endErr == nil && to.After(from)}
}

func chatTurnDuration(elapsed time.Duration, live bool) string {
	elapsed = max(0, elapsed)
	if !live {
		if elapsed < time.Second {
			return fmt.Sprintf("%dms", max(1, elapsed.Round(time.Millisecond).Milliseconds()))
		}
		if elapsed < 10*time.Second {
			return fmt.Sprintf("%.1fs", elapsed.Round(100*time.Millisecond).Seconds())
		}
		elapsed = elapsed.Round(time.Second)
	}
	seconds := int(elapsed / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	if hours := seconds / 3600; hours > 0 {
		if minutes := seconds / 60 % 60; minutes > 0 {
			return fmt.Sprintf("%dh %dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	if remainder := seconds % 60; remainder > 0 {
		return fmt.Sprintf("%dm %ds", seconds/60, remainder)
	}
	return fmt.Sprintf("%dm", seconds/60)
}

func (d *desktop) renderChatTurnRow(ctx *n.Context, view *chatView, row chatTurnRow, footers map[string]chatResponseFooter, preserveScroll func()) {
	t, tr := d.theme, d.tr
	changes := func() {
		if row.changesTurn != "" {
			d.chatTurnChanges(ctx, view, row.changesTurn, row.changesRevision)
		}
	}
	switch row.kind {
	case "thinking", "stopping", "waiting":
		label := tr.ChatThinking()
		switch row.kind {
		case "stopping":
			label = tr.ChatStopping()
		case "waiting":
			label = tr.ChatWaitingForAgents()
		}
		n.Row(ctx).Children(func() {
			t.ThinkingShimmer(ctx, label).Role(n.RoleStatus)
		})
	case "tools":
		d.chatToolGroup(ctx, view, row, preserveScroll)
	case "working", "worked":
		label := tr.ChatWorked()
		elapsed := row.duration
		if row.kind == "working" {
			if !row.start.IsZero() {
				elapsed = max(0, time.Since(row.start))
			}
			tick := time.Second
			if elapsed >= time.Hour {
				tick = time.Minute
			}
			if !row.start.IsZero() {
				ctx.After(tick - elapsed%tick)
			}
		}
		if row.kind == "working" || row.timed {
			label = tr.TurnElapsed(elapsed)
			if row.kind == "working" && !row.start.IsZero() {
				// A live Turn shows its timer from the start, alongside the
				// thinking row, rather than appearing a second later.
				label = tr.LiveTurnElapsed(elapsed)
			}
			if label == "" {
				if len(row.members) == 0 {
					changes()
					return
				}
				label = tr.ChatResponseDetails()
			}
		}
		d.chatProcessDisclosure(ctx, view, row.id, label, true, len(row.members) > 0, preserveScroll, func() {
			for _, member := range row.members {
				n.Column(ctx.Key(member.id)).FillWidth().Padding(chatProcessGap/2, 0).Children(func() { d.renderChatTurnRow(ctx, view, member, nil, preserveScroll) })
			}
		})

	default:
		entry := row.entry
		if entry.reasoning() {
			message := entry.message
			label := tr.ChatResponseThought()
			thread := view.snapshot.Thread
			if message.Status == "streaming" && thread.Status == "running" && thread.LatestTurn != nil && entry.turnID() == thread.LatestTurn.TurnID {
				label = tr.ChatThinking()
			}
			d.chatProcessDisclosure(ctx, view, row.id, label, false, true, preserveScroll, func() { d.chatMarkdown(ctx, view, *message) })
		} else if entry.message != nil {
			var tail *chatResponseFooter
			if footer, ok := footers[entry.message.ID]; ok {
				tail = &footer
			}
			if !d.chatPlanMessage(ctx, view, *entry.message, preserveScroll) {
				d.chatMessage(ctx, view, *entry.message, tail, changes)
				return
			}
		} else {
			root := n.Column(ctx).Key(entry.activity.ID).FillWidth()
			root.Children(func() {
				if entry.tool() {
					d.chatToolRows(ctx, view, *entry.activity, false, false, 0)
				} else {
					if entry.activity.Kind == "plan" && len(chatTaskItems(*entry.activity)) > 0 {
						d.chatTaskList(ctx, view, *entry.activity, false, preserveScroll)
					} else if a := entry.activity; a.Kind == "plan" && strings.TrimSpace(a.Detail) != "" {
						d.chatPlanMessage(ctx, view, c.ChatMessage{ID: a.ID, ThreadID: a.ThreadID, Role: "assistant", Status: a.Status, ProposedPlan: true, Content: a.Detail}, preserveScroll)
					} else {
						d.chatActivity(ctx, view, *entry.activity, entry.sendFailed)
					}
				}
				changes()
				if footer, ok := footers[entry.activity.ID]; ok {
					d.chatMessageFooter(ctx, view, root, *footer.message, footer.completedAt)
				}
			})
			return
		}
	}
	changes()
}

func (d *desktop) chatProcessDisclosure(ctx *n.Context, view *chatView, id, label string, elapsed, expandable bool, preserveScroll, content func()) {
	t := d.theme
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	open := view.expanded[id]
	root := n.Column(ctx).Key(id).FillWidth()
	state := n.Local(root, "process-disclosure", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		n.Row(ctx).Height(32).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {

			tone := t.Tokens.Color("muted-foreground")
			if elapsed {
				tone = t.Tokens.Color("faint-foreground")
			}
			if expandable {
				trigger := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
					n.Text(ctx, label).FontSize(t.UIFontSize).FontWeight(400).FontFeatures("tnum")
					icon := "ArrowRight01Icon"
					if open {
						icon = "ArrowDown01Icon"
					}
					n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
				}}).Expanded(open).TextColor(tone)
				if elapsed {
					trigger.PaddingX(8).MarginStart(-8).Border(0, n.Transparent).Gap(4)
					if trigger.Hovered() || trigger.FocusVisible() {
						trigger.TextColor(t.Tokens.Color("foreground"))
					}
				}
				if trigger.Clicked() {
					preserveScroll()
					view.expanded[id] = !open
					ctx.AnimationFrame()
				}
			} else {
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(tone).FontFeatures("tnum")
			}

		})
		if expandable {
			t.AgentDisclosureWithOptions(ctx, state, open, u.AgentDisclosureOptions{LazyMount: true}, content)
		}
	})
}

func (d *desktop) chatToolGroupSummary(members []chatTurnRow, live bool) (label, icon string, failed bool) {
	tr := d.tr
	counts := map[string]int{}
	var order []string
	add := func(action string) {
		if counts[action] == 0 {
			order = append(order, action)
		}
		counts[action]++
	}
	edited := map[string]bool{}
	for _, member := range members {
		if !member.entry.tool() {
			continue
		}
		activity := *member.entry.activity
		failed = failed || activity.Status == "failed"
		item := chatToolPayload(activity)
		kind, _ := item["type"].(string)
		if actions := chatCommandActions(item); len(actions) > 0 {
			for _, action := range actions {
				add(action.summaryKind())
			}
			continue
		}
		switch kind {
		case "commandExecution":
			add("run")
		case "fileChange":
			changes, _ := item["changes"].([]any)
			if len(changes) == 0 {
				add("edit")
				continue
			}
			for _, value := range changes {
				change, _ := value.(map[string]any)
				path, _ := change["path"].(string)
				if path == "" || !edited[path] {
					add("edit")
				}
				edited[path] = true
			}
		case "webSearch":
			add("search")
		default:
			action, _ := activity.Payload["action"].(string)
			switch action {
			case "read", "run", "edit", "search":
				add(action)
			default:
				add("tool")
			}
		}
	}
	labels := map[string]func(int) string{"read": tr.ChatResponseToolSummaryRead, "run": tr.ChatResponseToolSummaryRun, "edit": tr.ChatResponseToolSummaryEdit, "search": tr.ChatResponseToolSummarySearch, "tool": tr.ChatResponseToolSummaryTool}
	if live {
		labels = map[string]func(int) string{"read": tr.ChatResponseToolSummaryActiveRead, "run": tr.ChatResponseToolSummaryActiveRun, "edit": tr.ChatResponseToolSummaryActiveEdit, "search": tr.ChatResponseToolSummaryActiveSearch, "tool": tr.ChatResponseToolSummaryActiveTool}
	}
	parts := make([]string, 0, len(order))
	for _, action := range order {
		parts = append(parts, labels[action](counts[action]))
	}
	icon = chatToolIcon("tool")
	if len(order) == 1 {
		icon = chatToolIcon(order[0])
	}
	return formatChatToolSummary(tr.Locale, parts), icon, failed
}

// Match the short conjunction list used by the source for Hearth's supported locales.
func formatChatToolSummary(locale string, parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	head, last := parts[:len(parts)-1], parts[len(parts)-1]
	switch locale {
	case "ja":
		return strings.Join(parts, "、")
	case "zh-HK":
		return strings.Join(head, "、") + "及" + last
	case "zh-CN", "zh-TW":
		return strings.Join(head, "、") + "和" + last
	default:
		if len(parts) == 2 {
			return head[0] + " & " + last
		}
		return strings.Join(head, ", ") + ", & " + last
	}
}
