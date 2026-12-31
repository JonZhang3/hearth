package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// Use the same separation for adjacent process items in the live timeline
// and inside the completed turn disclosure.
const chatProcessGap = 4

// chatProcessRowHeight is the height of every one-line process row: thinking,
// reasoning, a tool and a tool group. They replace each other while a Turn
// runs, so a different height would shake the timeline on each change.
const chatProcessRowHeight = 28

// chatFoldedGap separates a Turn's folded rows from the row after them.
const chatFoldedGap = 8

type chatTurnRow struct {
	id, kind, foldTurn                string
	markdown                          *chatTimelineMarkdownBlock
	changesTurn, changesRevision      string
	hookNotes                         []chatHookNote
	entry                             *chatTimelineEntry
	members                           []chatTurnRow
	images                            []chatTurnRow // the Turn's generated images, below its answer
	start                             time.Time
	stage                             string // what a Turn not yet started waits on
	duration                          time.Duration
	timed                             bool
	progress, liveProcess             bool
	toolLive, phaseOpen, hideThinking bool
	thinking                          bool // a settled tool group showing the thinking row in its place
	headed                            bool // folded rows right below their Turn's header
	phase                             *c.ChatToolPhase
	retry                             *c.ChatActivity // the Provider retry the live Turn waits on
	waiting                           string
	integration                       chatToolIntegration
}

func (row chatTurnRow) turnID() string {
	if row.entry != nil {
		return row.entry.turnID()
	}
	if row.foldTurn != "" {
		return row.foldTurn
	}
	if row.kind == "worked" {
		return strings.TrimPrefix(row.id, "turn:")
	}
	return ""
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
	return a.Kind == "tool" && !a.IsTurnDiff() || a.Kind == "diff" && (a.Title == "fileChange" || a.EventType == "codex.fileChange.updated" || a.Payload["type"] == "fileChange")
}

// generatedImage reports an image generation of a known Turn, whose images
// show together at the Turn's end.
func (e chatTimelineEntry) generatedImage() bool {
	return e.tool() && e.activity.Tool != nil && e.activity.Tool.Action == "generate-image" && e.turnID() != ""
}

func (e chatTimelineEntry) reasoning() bool {
	return e.message != nil && e.message.Role == "assistant" && e.message.Stream == "reasoning"
}

// projectChatTurnRows preserves prose and interaction boundaries while grouping
// consecutive process rows and folding completed work behind the elapsed time.
func projectChatTurnRows(snapshot *c.ChatThreadSnapshot, entries []chatTimelineEntry, stopping bool) []chatTurnRow {
	stopped := map[string]bool{}
	for _, entry := range entries {
		if entry.activity != nil && entry.activity.EventType == "chat.turn.stopped" {
			stopped[entry.turnID()] = true
		}
	}
	var grouped []chatTurnRow
	var process []chatTurnRow
	var processPhase *c.ChatToolPhase
	var processIntegration chatToolIntegration
	var hasProcessTool, mixedPhase, mixedIntegration bool
	flush := func() {
		if len(process) == 0 {
			return
		}
		if hasProcessTool {
			// Contiguous work in one Turn forms one group, whatever its tools'
			// Phases or integrations; a shared one still names the group.
			row := chatTurnRow{id: "tools:" + process[0].id, kind: "tools", members: process, entry: process[0].entry}
			if !mixedPhase {
				row.phase = processPhase
			}
			if !mixedIntegration {
				row.integration = processIntegration
			}
			grouped = append(grouped, row)
		} else {
			grouped = append(grouped, process...)
		}
		process = nil
		processPhase, processIntegration = nil, chatToolIntegration{}
		hasProcessTool, mixedPhase, mixedIntegration = false, false, false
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
						if previous.Phase != nil {
							next.Phase = previous.Phase
						}
						next.ID, next.Ordinal, next.CreatedAt = previous.ID, previous.Ordinal, previous.CreatedAt
						if next.Detail == "" {
							next.Detail = previous.Detail
						}
						if next.GroupSummary == nil {
							next.GroupSummary = previous.GroupSummary
						}
						if next.BrowserTool == "" {
							next.BrowserTool = previous.BrowserTool
						}
						unique[index].activity = &next
						unique[index].outputSource = entry.activity.ID
					} else if previous.Phase == nil && next.Phase != nil ||
						previous.GroupSummary == nil && next.GroupSummary != nil ||
						previous.BrowserTool == "" && next.BrowserTool != "" {
						prior := *previous
						if prior.Phase == nil {
							prior.Phase = next.Phase
						}
						if prior.GroupSummary == nil {
							prior.GroupSummary = next.GroupSummary
						}
						if prior.BrowserTool == "" {
							prior.BrowserTool = next.BrowserTool
						}
						unique[index].activity = &prior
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
	agentRuns := map[[2]string]bool{}
	for _, e := range entries {
		if a := e.activity; a != nil && a.EventType == "chat.agent.execution" {
			if run, ok := a.Payload["runId"].(string); ok {
				agentRuns[[2]string{e.turnID(), run}] = true
				if agent, ok := a.Payload["agent"].(map[string]any); ok {
					if id := toolText(agent["id"]); id != "" {
						agentRuns[[2]string{e.turnID(), id}] = true
					}
				}
			}
		}
	}
	thread := snapshot.Thread
	latest := thread.LatestTurn
	active := ""
	if latest != nil {
		active = latest.TurnID
	}
	running := thread.Status == "running" && (!snapshot.Execution.TranscriptOnly() || snapshot.Execution == c.ChatExecutionAgent)
	currentTurn := active
	if thread.ActiveTurnID != nil && *thread.ActiveTurnID != "" {
		currentTurn = *thread.ActiveTurnID
	}
	owned := func(e chatTimelineEntry) bool { return running && currentTurn != "" && e.turnID() == currentTurn }
	toolRunning := slices.ContainsFunc(entries, func(e chatTimelineEntry) bool { return owned(e) && e.tool() && e.activity.Status == "running" })
	requests := map[string]string{}
	declined := map[[2]string]bool{}
	for _, records := range [][]c.ChatActivity{snapshot.Activities, snapshot.PendingInteractions} {
		for _, a := range records {
			if a.Kind == "approval" && a.ItemID != "" && a.Payload["decision"] == "decline" {
				declined[[2]string{(chatTimelineEntry{activity: &a}).turnID(), a.ItemID}] = true
			}
			if owned(chatTimelineEntry{activity: &a}) && chatPendingTimelineRequest(a) && a.ItemID != "" {
				requests[a.ItemID] = a.Kind
			}
		}
	}
	phaseByTurn := map[string]*c.ChatToolPhase{}
	images := map[string][]chatTurnRow{}
	hookRows := projectChatHooks(entries)
	// A live retry takes the thinking row's place instead of a row of its own.
	var retrying *c.ChatActivity
	for i := range entries {
		entry := &entries[i]
		if a := entry.activity; a != nil && a.Kind == "retry" {
			if owned(*entry) && a.Status == "running" {
				retrying = a
			}
			continue
		}
		if a := entry.activity; a != nil && a.Kind == "provider-status" && (!owned(*entry) || a.Status != "running") {
			continue
		}
		if a := entry.activity; a != nil && a.Kind == "tool-phase" {
			if a.Phase != nil {
				phaseByTurn[entry.turnID()] = a.Phase
			}
			continue
		}
		if a := entry.activity; a != nil && a.Kind == "approval" {
			flush()
			if a.Status == "pending" || a.Payload["decision"] == nil && a.Payload["expired"] != true {
				continue
			}
		}
		notes := hookRows[entry.key()]
		if a := entry.activity; a != nil && (a.Kind == "hook-run" && len(notes) == 0 || a.Kind == "hook-feedback" && strings.TrimSpace(a.Detail) == "") {
			continue
		}
		if a := entry.activity; a != nil && a.Tool != nil && a.Tool.Action == "agent" && (agentRuns[[2]string{entry.turnID(), a.ToolCallID}] || agentRuns[[2]string{entry.turnID(), toolText(a.Payload["agentId"])}]) && a.Status != "failed" && a.Status != "declined" {
			continue
		}
		// The Agents' own rows tell the rest of what a summary lists.
		if entry.agentSummary() && !agentPicturesUnseen(snapshot.Messages, *entry.activity) {
			continue
		}
		progress := false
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
		live := owned(*entry)
		row := chatTurnRow{id: entry.key(), entry: entry, progress: progress, hookNotes: notes, toolLive: live, hideThinking: live && toolRunning}
		if entry.tool() {
			call := toolText(entry.activity.ToolCallID, entry.activity.ItemID)
			if row.toolLive {
				row.waiting = requests[call]
			}
			if row.waiting == "approval" && entry.activity.Status == "running" {
				// Providers report the call before they ask, but it has not started.
				a := *entry.activity
				a.Status = "pending"
				entry.activity = &a
			}
			if declined[[2]string{entry.turnID(), call}] && (entry.activity.Status == "failed" || entry.activity.Status == "unknown") {
				a := *entry.activity
				a.Status = "declined"
				entry.activity = &a
			}
		}
		if a := entry.activity; a != nil && (a.Kind == "hook-feedback" || a.Kind == "hook-run") {
			row.kind = a.Kind
		}
		if entry.generatedImage() {
			images[entry.turnID()] = append(images[entry.turnID()], row)
			continue
		}
		if entry.reasoning() || entry.tool() && (entry.activity.Tool == nil || !entry.activity.Tool.Standalone) {
			if len(process) > 0 && process[0].entry.turnID() != entry.turnID() {
				flush()
			}
			if entry.tool() {
				phase := entry.activity.Phase
				if phase == nil {
					phase = phaseByTurn[entry.turnID()]
				}
				integration := chatToolIdentityFor(*entry.activity).integration
				if hasProcessTool {
					mixedPhase = mixedPhase || !sameToolPhase(processPhase, phase)
					mixedIntegration = mixedIntegration || processIntegration != integration
				}
				processPhase, processIntegration, hasProcessTool = phase, integration, true
			}
			process = append(process, row)
			continue
		}
		flush()
		grouped = append(grouped, row)
	}
	// Only the unclosed process at the tail can still receive this phase's work.
	openGroup := ""
	var openPhase *c.ChatToolPhase
	if len(process) > 0 {
		openGroup = "tools:" + process[0].id
		if hasProcessTool && mixedPhase && owned(*process[0].entry) {
			// Live work spanning Phases is named by the Phase it is in now.
			openPhase = processPhase
		}
	}
	flush()
	if openPhase != nil {
		grouped[len(grouped)-1].phase = openPhase
	}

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
			if _, exists := users[row.entry.turnID()]; !exists {
				users[row.entry.turnID()] = message.CreatedAt
			}
		} else if chatTurnResult(message) && row.entry.turnID() != "" {
			terminals[row.entry.turnID()] = i
		}
	}

	folds := map[int]chatTurnRow{}
	hidden := map[int]bool{}
	foldedAgents := map[string]bool{} // the Turns whose header hides an Agent's row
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
	// A message sent while its Turn runs stays in view, with the last reply
	// before it so the reader sees what it answers.
	context := map[int]bool{}
	started := map[string]bool{}
	reply := map[string]int{}
	for i, row := range grouped {
		turn := row.entry.turnID()
		message := row.entry.message
		switch {
		case row.kind != "" || message == nil:
			started[turn] = true
		case message.Role == "user":
			if index, ok := reply[turn]; ok && started[turn] {
				context[index] = true
			}
			delete(reply, turn)
		default:
			started[turn] = true
			if message.Role == "assistant" && !row.entry.reasoning() {
				reply[turn] = i
			}
		}
	}
	for i, row := range grouped {
		entry := row.entry
		if row.kind == "" && entry.message != nil && entry.message.Role == "user" {
			continue
		}
		turn := entry.turnID()
		if turn == "" || running && turn == active {
			continue
		}
		terminalIndex, complete := terminals[turn]
		if !complete || grouped[terminalIndex].entry.message.Status == "streaming" {
			continue
		}
		if _, exists := first[turn]; !exists {
			first[turn] = i
		}
		if i == terminalIndex || context[i] || row.kind == "hook-run" || row.kind == "hook-feedback" {
			continue
		}
		if a := entry.activity; row.kind == "" && a != nil && (a.Tool != nil && a.Tool.Standalone || a.EventType == "chat.agent.summary" || a.Kind == "error" || a.Kind == "warning" || a.Kind == "plan" || a.EventType == "chat.turn.stopped" || a.Status == "pending" || a.Status == "running") {
			continue
		}
		if row.kind == "" && entry.message != nil && entry.message.ProposedPlan {
			continue
		}
		// An Agent that failed stays in view, as its Turn's errors do.
		if a := entry.activity; row.kind == "" && a != nil {
			if record, ok := agentRecordOf(*a); ok && agentGroupKey(record.Agent.Status) == "failed" {
				continue
			}
		}
		// Settled tool results belong in the fold. Live work and user requests stay visible.
		if row.kind == "tools" && (awaiting[""] || awaiting[turn] || slices.ContainsFunc(row.members, func(member chatTurnRow) bool {
			a := member.entry.activity
			return member.entry.message != nil && member.entry.message.Status == "streaming" ||
				member.toolLive && a != nil && (a.Status == "pending" || a.Status == "running" || a.Status == "streaming")
		})) {
			continue
		}
		work[turn] = append(work[turn], i)
	}
	// One fold per Turn: its header leads the Turn, and the rows it hides keep
	// their places between the rows that stay in view.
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
		for _, member := range work[turn] {
			fold.members = append(fold.members, grouped[member])
			hidden[member] = true
			if a := grouped[member].entry.activity; a != nil && a.EventType == "chat.agent.execution" {
				foldedAgents[turn] = true
			}
		}
		if stopped[turn] {
			if len(fold.members) == 0 {
				continue
			}
			// The stop marker owns the elapsed time. Keep folded work accessible.
			fold.timed, fold.foldTurn = false, turn
		}
		folds[index] = fold
	}
	// One settled row owns the summary, even when the final response precedes later tool events.
	revisions := map[string]string{}
	for _, a := range snapshot.Activities {
		if a.IsTurnDiff() || a.Kind == "diff" || a.Kind == "tool" && (a.Payload["action"] == "edit" || a.Payload["itemType"] == "file-change") {
			turn := (chatTimelineEntry{activity: &a}).turnID()
			revisions[turn] = max(revisions[turn], a.UpdatedAt)
		}
	}
	// An explicitly empty net diff withdraws any earlier edit evidence.
	for _, a := range snapshot.Activities {
		if a.IsTurnDiff() && (a.Payload["fileCount"] == 0 || a.Payload["fileCount"] == float64(0)) {
			revisions[(chatTimelineEntry{activity: &a}).turnID()] = chatEmptyTurnDiff
		}
	}
	var result []chatTurnRow
	latestHeader := chatTurnRow{}
	if latest != nil {
		if running {
			// The timer counts from the Provider starting the Turn, not from
			// the launch or session it may wait on first.
			var at time.Time
			if latest.StartedAt != nil {
				at, _ = time.Parse(time.RFC3339Nano, *latest.StartedAt)
			}
			latestHeader = chatTurnRow{id: "turn:" + active, kind: "working", start: at, liveProcess: true}
			if latest.StartedAt == nil {
				// Until the Provider starts the Turn, the timer's place shows
				// what it waits on.
				latestHeader.stage = cmp.Or(latest.Stage, chatTurnPreparing)
			}
		} else if _, exists := first[active]; !exists && !stopped[active] && latest.CompletedAt != nil && (latest.State != "failed" || latest.StartedAt != nil) {
			start := latest.RequestedAt
			if latest.StartedAt != nil {
				start = *latest.StartedAt
			}
			latestHeader = chatCompletedTurnRow(active, start, *latest.CompletedAt)
		}
	}
	for i, row := range grouped {
		if i == headerIndex && latestHeader.kind != "" {
			result = append(result, latestHeader)
		}
		if owned(*row.entry) {
			row.phaseOpen = row.kind == "tools" && row.id == openGroup
			msg := row.entry.message
			row.liveProcess = row.kind == "tools" || row.entry.reasoning() || msg != nil && msg.Role == "assistant" && msg.Phase == "commentary"
		}
		if fold, exists := folds[i]; exists {
			result = append(result, fold)
		}
		// An Agent's row in view shows its pictures itself.
		if row.entry.agentSummary() && !foldedAgents[row.entry.turnID()] {
			continue
		}
		if !hidden[i] {
			result = append(result, row)
			continue
		}
		turn := row.entry.turnID()
		if tail := len(result) - 1; tail >= 0 && result[tail].kind == "folded" && result[tail].foldTurn == turn {
			result[tail].members = append(result[tail].members, row)
		} else {
			headed := tail >= 0 && result[tail].kind == "worked" && result[tail].id == "turn:"+turn
			result = append(result, chatTurnRow{id: "folded:" + row.id, kind: "folded", foldTurn: turn, members: []chatTurnRow{row}, headed: headed})
		}
	}
	if headerIndex == len(grouped) && latestHeader.kind != "" {
		result = append(result, latestHeader)
	}
	if running {
		pendingRequest := func(a c.ChatActivity) bool {
			return owned(chatTimelineEntry{activity: &a}) && chatPendingTimelineRequest(a)
		}
		pending := slices.ContainsFunc(snapshot.PendingInteractions, pendingRequest) || slices.ContainsFunc(snapshot.Activities, pendingRequest)
		streaming := slices.ContainsFunc(snapshot.Messages, func(message c.ChatMessage) bool {
			return message.Role == "assistant" && message.Status == "streaming" &&
				strings.TrimSpace(message.Content) != "" && (message.LogicalTurnID == currentTurn || message.TurnID == currentTurn)
		})
		var agent struct{ Phase string }
		_ = json.Unmarshal(thread.AgentTurn, &agent)
		compacting := slices.ContainsFunc(snapshot.Activities, func(activity c.ChatActivity) bool {
			return owned(chatTimelineEntry{activity: &activity}) && activity.Kind == "compaction" && activity.Status == "running"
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
			answered = grouped[i].kind == "" && message != nil && message.Status != "streaming" && chatTurnResult(message)
		}
		// A retry superseded by output stays only until its Provider resolves it.
		if retrying != nil && (answered || streaming || toolRunning) {
			retrying = nil
		}
		if stopping || !pending && (retrying != nil || !compacting && (waiting || !answered && !streaming && !toolRunning)) {
			kind := "thinking"
			if stopping {
				kind = "stopping"
			} else if retrying != nil {
				kind = "retrying"
			} else if waiting {
				kind = "waiting"
			}
			// A Turn the Provider has yet to start shows what it waits on in
			// the timer's place instead.
			if kind != "thinking" || !current || latest.StartedAt != nil {
				// Thinking right after a settled tool group of the live Turn
				// takes that group's row instead of a row of its own.
				if tail := len(result) - 1; kind == "thinking" && tail >= 0 && chatToolGroupSettled(result[tail]) && owned(*result[tail].entry) {
					result[tail].thinking = true
				} else {
					result = append(result, chatTurnRow{id: "thinking:" + currentTurn, kind: kind, liveProcess: true, retry: retrying})
				}
			}
		}
	}
	result = placeChatTurnProgress(result, activeTaskTurn, revisions)
	for _, entry := range entries {
		turn := entry.turnID()
		members := images[turn]
		if len(members) == 0 || !entry.generatedImage() {
			continue
		}
		delete(images, turn)
		answer := ""
		live := running && (turn == active || turn == currentTurn)
		if index, ok := terminals[turn]; ok && !live {
			answer = grouped[index].id
		}
		result = placeChatTurnImages(result, turn, answer, members)
	}
	placeChatCommandResults(result)
	return result
}

// chatToolGroupSettled reports a tool group with no tool still running,
// pending, or waiting on the person.
func chatToolGroupSettled(row chatTurnRow) bool {
	if row.kind != "tools" || row.entry == nil {
		return false
	}
	return !slices.ContainsFunc(row.members, func(member chatTurnRow) bool {
		if member.waiting != "" {
			return true
		}
		if m := member.entry.message; m != nil {
			return m.Status == "streaming"
		}
		switch member.entry.activity.Status {
		case "pending", "running", "streaming":
			return true
		}
		return false
	})
}

// placeChatTurnImages puts a Turn's generated images below its answer, above
// the answer's footer. A Turn still running, or ended without an answer, keeps
// them in a row of their own after the rest of its rows.
func placeChatTurnImages(rows []chatTurnRow, turn, answer string, images []chatTurnRow) []chatTurnRow {
	if answer != "" {
		if index := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.id == answer }); index >= 0 {
			rows[index].images = images
			return rows
		}
	}
	at := -1
	for i, row := range rows {
		if row.turnID() != turn && row.id != "turn:"+turn {
			continue
		}
		// How the Turn ended stays last.
		if row.entry != nil && row.entry.activity != nil && (row.entry.activity.Kind == "error" || row.entry.activity.EventType == "chat.turn.stopped") {
			if at < 0 {
				at = i
			}
			continue
		}
		at = i + 1
	}
	if at < 0 {
		at = len(rows)
		for at > 0 && rows[at-1].entry == nil && rows[at-1].turnID() == "" {
			at-- // what the live Turn waits on
		}
	}
	return slices.Insert(rows, at, chatTurnRow{id: "images:" + turn, kind: "images", entry: images[0].entry, images: images})
}

// chatTurnPreparing is the stage of a Turn that waits on none of the
// Provider's.
const chatTurnPreparing = "preparing"

// chatTurnStageLabel names what a Turn not yet started waits on.
func chatTurnStageLabel(tr i18n.Translator, stage string) string {
	stage, percent, _ := strings.Cut(stage, ":")
	switch stage {
	case c.ChatTurnStageMigrating:
		if percent != "" {
			return tr.ChatStageMigratingProgress(percent)
		}
		return tr.ChatStageMigrating()
	case c.ChatTurnStageLaunching:
		return tr.ChatStageLaunching()
	case c.ChatTurnStageLoading:
		return tr.ChatStageLoading()
	case c.ChatTurnStageOpening:
		return tr.ChatStageOpening()
	case c.ChatTurnStageResuming:
		return tr.ChatStageResuming()
	}
	return tr.ChatProcessing()
}

// Keep each settled turn's tasks together after its last visible row.
// A stop marker stays below the summary, including turns with no final message.
func placeChatTurnProgress(rows []chatTurnRow, active string, revisions map[string]string) []chatTurnRow {
	progress := map[string][]chatTurnRow{}
	last := map[string]int{}
	owners := map[string]int{}
	for i, row := range rows {
		turn := row.turnID()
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
		turn := row.turnID()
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

// chatFinalAnswer reports whether message is the assistant's own reply that
// ends its Turn, not commentary on its way or a proposed plan.
func chatFinalAnswer(message *c.ChatMessage) bool {
	return chatTurnResult(message) && !message.ProposedPlan
}

// chatTurnResult reports whether message can end its Turn as its result: a
// final answer or a proposed plan, so the work before it folds.
func chatTurnResult(message *c.ChatMessage) bool {
	return message.Role == "assistant" && (message.Stream == "assistant" || message.Stream == "") && message.Phase != "commentary"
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
	case "declined", "interrupted", "failed", "timedOut":
		return 3
	case "done":
		return 2
	case "resolved", "unknown":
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

func (d *desktop) renderChatTurnRow(ctx *n.Context, view *chatView, row chatTurnRow, footers map[string]chatResponseFooter) {
	t, tr := d.theme, d.tr
	if block := row.markdown; block != nil && block.index != 0 && !block.last() {
		d.chatMarkdownPart(ctx, view, *row.entry.message, block)
		return
	}
	changes := func() {
		if len(row.images) > 0 {
			d.chatGeneratedImages(ctx.Key("generated-images"), view, row.images)
		}
		d.chatMessageHooks(ctx, row.hookNotes)
		if row.changesTurn != "" {
			d.chatTurnChanges(ctx, view, row.changesTurn, row.changesRevision)
		}
	}
	switch row.kind {
	case "hook-run":
		// A partial transcript can start after the owning message.
	case "hook-feedback":
		d.chatHookNote(ctx, tr.ToolHookFeedback(), row.entry.activity.Detail)
	case "thinking", "stopping", "waiting":
		label := tr.ChatThinking()
		switch row.kind {
		case "stopping":
			label = tr.ChatStopping()
		case "waiting":
			label = tr.ChatWaitingForAgents(activeAgents(view.snapshot.Agents))
		}
		d.chatLiveStatus(ctx, label)
	case "retrying":
		attempt, total := 1, ""
		if value, ok := row.retry.Payload["attempt"].(float64); ok && value >= 1 {
			attempt = int(value)
		}
		if value, ok := row.retry.Payload["maxAttempts"].(float64); ok && int(value) >= attempt {
			total = strconv.Itoa(int(value))
		}
		label := tr.ChatResponseRetryAttempt(attempt)
		if total != "" {
			label = tr.ChatResponseRetryAttemptOf(attempt, total)
		}
		n.Row(ctx).Height(chatProcessRowHeight).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
			t.ThinkingShimmer(ctx, label).FontFeatures("tnum").Role(n.RoleStatus).Shrink(0)
			if detail := strings.TrimSpace(row.retry.Detail); detail != "" {
				n.Text(ctx, detail).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").Selectable().
					FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground"))
			}
		})
	case "images": // drawn with the changes below
	case "tools":
		if row.thinking && !view.expanded[row.id] {
			d.chatLiveStatus(ctx, tr.ChatThinking())
			break
		}
		d.chatToolGroup(ctx, view, row)
		if row.thinking {
			// Right below the open group, where its next tool's row appears.
			d.chatLiveStatus(ctx, tr.ChatThinking())
		}
	case "working", "worked":
		label := tr.ChatWorked()
		if row.foldTurn != "" {
			label = tr.ChatResponseDetails()
		}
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
			switch {
			case row.stage != "":
				// The timer's place shows what the Turn waits on until the
				// Provider starts it, so the timer replaces it in place.
				label = chatTurnStageLabel(tr, row.stage)
			case row.kind == "working" && !row.start.IsZero():
				// A live Turn shows its timer from the start, alongside the
				// thinking row, rather than appearing a second later.
				label = tr.LiveTurnElapsed(elapsed)
			default:
				label = tr.TurnElapsed(elapsed)
			}
			if label == "" {
				if len(row.members) == 0 {
					changes()
					return
				}
				label = tr.ChatResponseDetails()
			}
		}
		// The rows the header hides render in place, under its expansion.
		d.chatProcessDisclosure(ctx, view, row.id, label, row.kind, len(row.members) > 0, view.foldedAgents(row.members), nil)
	case "folded":
		root := n.Column(ctx).Key(row.id).FillWidth()
		state := n.Local(root, "folded-turn", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
		root.Children(func() {
			t.AgentDisclosureWithOptions(ctx, state, view.expanded["turn:"+row.foldTurn], u.AgentDisclosureOptions{LazyMount: true}, func() {
				defer view.enterDisclosure("turn:" + row.foldTurn)()
				bottom := float32(chatFoldedGap)
				if row.headed {
					bottom = 0
				}
				n.Column(ctx).FillWidth().Padding(0, 0, bottom, 0).Children(func() {
					for _, member := range row.members {
						n.Column(ctx.Key(member.id)).FillWidth().Padding(chatProcessGap/2, 0).Children(func() { d.renderChatTurnRow(ctx, view, member, nil) })
					}
				})
			})
		})
		return

	default:
		entry := row.entry
		if entry.reasoning() {
			message := entry.message
			label := tr.ChatResponseThought()
			if row.toolLive && !row.hideThinking && message.Status == "streaming" {
				label = tr.ChatThinking()
			}
			d.chatProcessDisclosure(ctx, view, row.id, label, "", true, nil, func() { d.chatMarkdown(ctx, view, *message) })
		} else if result, ok := entry.commandResult(); ok {
			d.chatCommandResult(ctx, row.id, view.snapshot.Thread.WorktreeID, entry.message.ID, result)
		} else if entry.message != nil {
			var tail *chatResponseFooter
			if footer, ok := footers[entry.message.ID]; ok {
				tail = &footer
			}
			if row.markdown != nil {
				d.chatMessagePart(ctx, view, *entry.message, tail, changes, row.markdown)
				return
			}
			if !d.chatPlanMessage(ctx, view, *entry.message, tail) {
				d.chatMessage(ctx, view, *entry.message, tail, changes)
				return
			}
		} else {
			root := n.Column(ctx).Key(entry.activity.ID).FillWidth()
			root.Children(func() {
				if entry.tool() {
					d.chatToolRows(ctx, view, *entry.activity, entry.outputSource, row.toolLive, false, false)
				} else {
					if entry.activity.Kind == "plan" && len(chatTaskItems(*entry.activity)) > 0 {
						d.chatTaskList(ctx, view, *entry.activity, false)
					} else if a := entry.activity; a.Kind == "plan" && strings.TrimSpace(a.Detail) != "" {
						d.chatPlanMessage(ctx, view, c.ChatMessage{ID: a.ID, ThreadID: a.ThreadID, Role: "assistant", Status: a.Status, ProposedPlan: true, Content: a.Detail}, nil)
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

// chatLiveStatus draws what the live Turn is doing, such as thinking, as one
// process row.
func (d *desktop) chatLiveStatus(ctx *n.Context, label string) {
	n.Row(ctx).Height(chatProcessRowHeight).AlignItems(n.Center).Children(func() {
		d.theme.ThinkingShimmer(ctx, label).Role(n.RoleStatus)
	})
}

// enterDisclosure marks the disclosure whose content builds until the
// returned func runs.
func (view *chatView) enterDisclosure(id string) func() {
	if id == "" || id == "turn:" {
		return func() {}
	}
	view.disclosureScope = append(view.disclosureScope, id)
	return func() { view.disclosureScope = view.disclosureScope[:len(view.disclosureScope)-1] }
}

// ownDisclosure records the disclosures an open one currently builds
// inside, so collapsing any of them closes it too.
func (view *chatView) ownDisclosure(id string) {
	if slices.Equal(view.expandedOwners[id], view.disclosureScope) {
		return
	}
	if len(view.disclosureScope) == 0 {
		delete(view.expandedOwners, id)
		return
	}
	if view.expandedOwners == nil {
		view.expandedOwners = map[string][]string{}
	}
	view.expandedOwners[id] = slices.Clone(view.disclosureScope)
}

// collapseDisclosure closes a timeline disclosure and every disclosure
// opened inside it, so reopening it shows only its first level.
func (view *chatView) collapseDisclosure(id string) {
	delete(view.expanded, id)
	delete(view.expandedOwners, id)
	for child, owners := range view.expandedOwners {
		if !view.expanded[child] || slices.Contains(owners, id) {
			delete(view.expanded, child)
			delete(view.expandedOwners, child)
		}
	}
}

func (d *desktop) chatProcessDisclosure(ctx *n.Context, view *chatView, id, label, phase string, expandable bool, agents []c.ChatAgent, content func()) {
	t := d.theme
	if view.expanded == nil {
		view.expanded = map[string]bool{}
	}
	open := view.expanded[id]
	root := n.Column(ctx).Key(id).FillWidth()
	state := n.Local(root, "process-disclosure", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	elapsed := phase == "working" || phase == "worked"
	var previous string
	var width float32
	alpha := float32(1)
	if elapsed {
		// Keep the last displayed tick with this turn, even if the disclosure
		// changes from plain text to a button when the turn finishes.
		live := n.Local(root, "timer-label", func() string { return "" })
		target := float32(1)
		if phase == "working" {
			target = 0
			*live = label
		}
		progress := root.AnimateTo("timer-complete", target, n.Animation{Duration: 160 * time.Millisecond, Ease: n.CubicBezier(.42, 0, .58, 1)})
		if phase == "worked" && *live != "" {
			if progress >= 1 || ctx.Preferences().ReduceMotion {
				*live = ""
			} else {
				previous, alpha = *live, progress
				measure := func(text string) float32 {
					w, _ := ctx.MeasureText(0, n.Span{Text: text, Font: t.UIFont, Size: t.UIFontSize, Weight: 400, Features: "tnum"})
					return w
				}
				from, to := measure(previous), measure(label)
				width = from + (to-from)*progress
			}
		}
	}
	drawLabel := func() {
		box := n.Box(ctx)
		if previous != "" {
			box.Width(width).Clip()
		}
		box.Children(func() {
			n.Text(ctx, label).SingleLine().FontSize(t.UIFontSize).FontWeight(400).FontFeatures("tnum").Opacity(alpha)
			if alpha < 1 {
				n.Text(ctx, previous).SingleLine().Absolute().Left(0).Top(0).FontSize(t.UIFontSize).FontWeight(400).FontFeatures("tnum").Opacity(1 - alpha).AccessHidden(true).PassThrough()
			}
		})
	}
	height := float32(chatProcessRowHeight)
	if elapsed {
		height = 32 // the Turn's header stays in place and stands out from its rows
	}
	root.Children(func() {
		n.Row(ctx).Height(height).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {

			tone := t.Tokens.Color("muted-foreground")
			if elapsed {
				tone = t.Tokens.Color("faint-foreground")
			}
			if expandable {
				names := []string{label}
				for _, a := range agents {
					if _, name, _ := d.agentWho(view, a); !slices.Contains(names, name) {
						names = append(names, name)
					}
				}
				trigger := t.Button(ctx, u.ButtonOptions{Label: joinAgentMeta(names...), Variant: u.ButtonGhost, Size: "sm", Children: func() {
					drawLabel()
					// Who worked behind the header; unfolded, their rows tell it.
					if !open && len(agents) > 0 {
						d.agentMarks(ctx.Key("agents"), view, agents, 16)
					}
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
					view.holdChatTitle(trigger)
					if open {
						view.collapseDisclosure(id)
					} else {
						view.expanded[id] = true
					}
					ctx.AnimationFrame()
				}
			} else {
				n.Box(ctx).TextColor(tone).Children(drawLabel)
			}

		})
		if expandable && content != nil {
			t.AgentDisclosureWithOptions(ctx, state, open, u.AgentDisclosureOptions{LazyMount: true}, content)
		}
	})
}

func sameToolPhase(a, b *c.ChatToolPhase) bool { return a == b || a != nil && b != nil && a.ID == b.ID }

func (d *desktop) chatToolGroupSummary(members []chatTurnRow) (label, icon, outcomeLabel string) {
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
	outcomes := map[string]int{}
	for _, member := range members {
		if !member.entry.tool() {
			continue
		}
		activity := *member.entry.activity
		switch activity.Status {
		case "declined", "interrupted", "timedOut":
			outcomes[activity.Status]++
		}
		item := chatToolPayload(activity)
		if paths, ok := viewedImagePaths(activity, item); ok {
			for range max(1, len(paths)) {
				add("view-image")
			}
			continue
		}
		kind, _ := item["type"].(string)
		if actions := chatCommandActions(activity, item); len(actions) > 0 {
			for _, action := range actions {
				add(action.summaryKind())
			}
			continue
		}
		action, _ := activity.Payload["action"].(string)
		if activity.Tool != nil {
			action = string(activity.Tool.Action)
		} else {
			switch kind {
			case "commandExecution":
				action = "run"
			case "fileChange":
				action = "edit"
			case "webSearch":
				action = "web-search"
			}
		}
		if kind == "webSearch" || activity.Payload["itemType"] == "web-search" {
			action = "web-search"
			if web := chatToolWebSearch(activity); toolText(web["operation"], web["type"]) == "openPage" {
				action = "open-page"
			}
		}
		switch action {
		case "edit":
			changes := chatToolChanges(activity)
			if len(changes) == 0 {
				add("edit")
			}
			for _, change := range changes {
				if !edited[change.path] {
					add("edit")
					edited[change.path] = true
				}
			}
		case "read", "run", "search", "find", "listFiles", "web-search", "open-page":
			add(action)
		default:
			add("tool")
		}
	}
	labels := map[string]func(int) string{"open-page": tr.ChatResponseToolSummaryPages, "view-image": tr.ChatResponseToolSummaryImages, "find": tr.ChatResponseToolSummaryFind, "listFiles": tr.ChatResponseToolSummaryList, "web-search": tr.ChatResponseToolSummarySearch, "read": tr.ChatResponseToolSummaryRead, "run": tr.ChatResponseToolSummaryRun, "edit": tr.ChatResponseToolSummaryEdit, "search": tr.ChatResponseToolSummarySearch, "tool": tr.ChatResponseToolSummaryTool}
	parts := make([]string, 0, len(order))
	for _, action := range order {
		parts = append(parts, labels[action](counts[action]))
	}
	icon = chatToolIcon("tool")
	if len(order) == 1 {
		icon = chatToolIcon(order[0])
	}
	label = formatChatToolSummary(tr.Locale, parts)
	if len(order) > 1 && !slices.ContainsFunc(order, func(action string) bool {
		return action != "read" && action != "listFiles" && action != "find" && action != "search"
	}) {
		label, icon = tr.ChatResponseToolSummaryBrowse(), chatToolIcon("listFiles")
	}
	for _, outcome := range []struct{ state, label string }{{"timedOut", tr.ChatResponseTimedOut()}, {"declined", tr.NotificationsStatusDenied()}, {"interrupted", tr.ChatResponseInterrupted()}} {
		if n := outcomes[outcome.state]; n > 0 {
			if outcomeLabel != "" {
				outcomeLabel += " · "
			}
			outcomeLabel += fmt.Sprintf("%s ×%d", outcome.label, n)
		}
	}
	return label, icon, outcomeLabel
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
