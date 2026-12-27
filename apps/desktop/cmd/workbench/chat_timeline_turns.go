package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type chatTimelineTurn struct {
	input    c.ChatThreadSnapshot
	stopping bool
	rows     []chatTurnRow
	footers  map[string]chatResponseFooter
	anchors  []chatMinimapAnchor
}

type chatTimelineTurnRange struct {
	id                         string
	messageStart, messageEnd   int
	activityStart, activityEnd int
}

func (p *chatTimelineProjection) projectTurns(transcript *c.ChatThreadSnapshot, stopping bool, previous map[string]*chatTimelineTurn) bool {
	messages := orderedChatTimelineRecords(transcript.Messages, func(row c.ChatMessage) int { return row.Ordinal })
	activities := orderedChatTimelineRecords(transcript.Activities, func(row c.ChatActivity) int { return row.Ordinal })
	ranges, owners := chatTimelineTurnRanges(messages, activities)
	if len(ranges) == 0 {
		return false
	}
	thread := transcript.Thread
	last := ranges[len(ranges)-1]
	if !independentChatTimelineTurns(transcript, owners, len(ranges)-1, messages[last.messageStart:last.messageEnd]) {
		return false
	}
	if unowned, ok := owners[""]; ok && len(ranges) > 1 {
		for _, activity := range activities[ranges[unowned].activityStart:ranges[unowned].activityEnd] {
			if activity.TurnID == "" && activity.LogicalTurnID == "" && chatPendingTimelineRequest(activity) {
				return false
			}
		}
	}
	pending := make(map[int][]c.ChatActivity)
	for _, activity := range transcript.PendingInteractions {
		id := (chatTimelineEntry{activity: &activity}).turnID()
		if id == "" {
			// An unowned request can prevent completed tools in any Turn from folding.
			return false
		}
		if index, ok := owners[id]; ok {
			pending[index] = append(pending[index], activity)
		}
	}
	failed := make(map[string]bool, len(thread.FailedComposerMessageIDs))
	for _, id := range thread.FailedComposerMessageIDs {
		failed[id] = true
	}
	recovering := make(map[string]c.ChatComposerSubmission)
	for _, submission := range thread.ComposerSubmissions {
		if submission.Status == "failed" && submission.Recovery == "pending" && !submission.Dispatched {
			recovering[submission.MessageID] = c.ChatComposerSubmission{MessageID: submission.MessageID, Status: submission.Status, Recovery: submission.Recovery}
		}
	}

	p.turns = make(map[string]*chatTimelineTurn, len(ranges))
	p.footers = make(map[string]chatResponseFooter)
	p.anchors = []chatMinimapAnchor{}
	for i, span := range ranges {
		input := c.ChatThreadSnapshot{
			Thread:              c.ChatThread{ID: thread.ID},
			Execution:           transcript.Execution,
			PendingInteractions: pending[i],
		}
		if span.messageStart != span.messageEnd {
			input.Messages = messages[span.messageStart:span.messageEnd]
		}
		if span.activityStart != span.activityEnd {
			input.Activities = activities[span.activityStart:span.activityEnd]
		}
		isLast := i == len(ranges)-1
		if isLast {
			input.Thread.LatestTurn, input.Thread.ActiveTurnID = thread.LatestTurn, thread.ActiveTurnID
			input.Thread.Status, input.Thread.AgentTurn = thread.Status, thread.AgentTurn
		}
		if len(failed)+len(recovering) != 0 {
			for _, message := range input.Messages {
				if failed[message.ID] {
					input.Thread.FailedComposerMessageIDs = append(input.Thread.FailedComposerMessageIDs, message.ID)
				}
				if submission, exists := recovering[message.ID]; exists {
					input.Thread.ComposerSubmissions = append(input.Thread.ComposerSubmissions, submission)
				}
			}
		}
		stop := isLast && stopping
		cached := previous[span.id]
		if cached == nil || cached.stopping != stop || !sameChatTimelineInputs(&cached.input, &input) {
			// Projected rows point into these slices. Own only this Turn's
			// data so a retained row cannot pin an older full transcript.
			input.Messages = slices.Clone(input.Messages)
			input.Activities = slices.Clone(input.Activities)
			entries := chatTimelineEntries(&input)
			rows := projectChatTurnRows(&input, entries, stop)
			cached = &chatTimelineTurn{input: input, stopping: stop, rows: rows,
				footers: chatResponseFooters(&input, entries), anchors: chatMinimapAnchors(rows, 0)}
		}
		p.turns[span.id] = cached
		offset := p.historyRows + len(p.rows)
		p.rows = append(p.rows, cached.rows...)
		for id, footer := range cached.footers {
			p.footers[id] = footer
		}
		for _, anchor := range cached.anchors {
			anchor.row += offset
			p.anchors = append(p.anchors, anchor)
		}
	}
	return true
}

func orderedChatTimelineRecords[T any](rows []T, ordinal func(T) int) []T {
	order := func(a, b T) int { return cmp.Compare(ordinal(a), ordinal(b)) }
	if slices.IsSortedFunc(rows, order) {
		return rows
	}
	// A detached window's newer pages come before the page it opened with.
	// The rows are large, so sort their positions and move each row once.
	type position struct{ ordinal, index int }
	positions := make([]position, len(rows))
	for i := range rows {
		positions[i] = position{ordinal(rows[i]), i}
	}
	slices.SortFunc(positions, func(a, b position) int {
		return cmp.Or(cmp.Compare(a.ordinal, b.ordinal), cmp.Compare(a.index, b.index))
	})
	sorted := make([]T, len(rows))
	for i, p := range positions {
		sorted[i] = rows[p.index]
	}
	return sorted
}

// Interleaved Turns, such as a direct prompt followed by more output from
// the previous Turn, share one projection. Completed ranges outside the
// overlap remain reusable during later streaming.
func chatTimelineTurnRanges(messages []c.ChatMessage, activities []c.ChatActivity) ([]chatTimelineTurnRange, map[string]int) {
	messageTurn := func(row *c.ChatMessage) string { return (chatTimelineEntry{message: row}).turnID() }
	activityTurn := func(row *c.ChatActivity) string {
		id := (chatTimelineEntry{activity: row}).turnID()
		if id == "" && row.ConfigurationNotice() {
			// The notice precedes its accepted prompt at the same ordinal.
			if i, found := slices.BinarySearchFunc(messages, row.Ordinal, func(m c.ChatMessage, ordinal int) int {
				return cmp.Compare(m.Ordinal, ordinal)
			}); found {
				return messageTurn(&messages[i])
			}
		}
		return id
	}
	lastOrdinal := make(map[string]int)
	for i := range messages {
		row := &messages[i]
		lastOrdinal[messageTurn(row)] = row.Ordinal
	}
	for i := range activities {
		row := &activities[i]
		id := activityTurn(row)
		if ordinal, ok := lastOrdinal[id]; !ok || row.Ordinal > ordinal {
			lastOrdinal[id] = row.Ordinal
		}
	}
	var ranges []chatTimelineTurnRange
	owners := make(map[string]int, len(lastOrdinal))
	end := 0
	for m, a := 0, 0; m < len(messages) || a < len(activities); {
		message := a == len(activities) || m < len(messages) && messages[m].Ordinal <= activities[a].Ordinal
		var id string
		var ordinal int
		if message {
			id, ordinal = messageTurn(&messages[m]), messages[m].Ordinal
		} else {
			id, ordinal = activityTurn(&activities[a]), activities[a].Ordinal
		}
		if len(ranges) == 0 || ordinal > end {
			ranges = append(ranges, chatTimelineTurnRange{id: id, messageStart: m, activityStart: a})
			end = ordinal
		}
		end = max(end, lastOrdinal[id])
		index := len(ranges) - 1
		owners[id] = index
		if message {
			m++
		} else {
			a++
		}
		ranges[index].messageEnd, ranges[index].activityEnd = m, a
	}
	return ranges, owners
}

func independentChatTimelineTurns(snapshot *c.ChatThreadSnapshot, owners map[string]int, last int, lastMessages []c.ChatMessage) bool {
	thread := snapshot.Thread
	atTail := func(id string) bool {
		index, ok := owners[id]
		return ok && index == last
	}
	if thread.LatestTurn != nil && !atTail(thread.LatestTurn.TurnID) ||
		thread.ActiveTurnID != nil && *thread.ActiveTurnID != "" && !atTail(*thread.ActiveTurnID) {
		return false
	}
	agentRunning := len(thread.AgentTurn) > 0 && !bytes.Equal(thread.AgentTurn, []byte("null"))
	if agentRunning {
		var agent struct{ LogicalTurnID string }
		if json.Unmarshal(thread.AgentTurn, &agent) != nil || agent.LogicalTurnID == "" || !atTail(agent.LogicalTurnID) {
			return false
		}
	}
	if thread.Status == "running" {
		active := activeChatTaskTurn(thread)
		if active == "" || !atTail(active) {
			return false
		}
		for _, message := range snapshot.Messages {
			if message.Role == "assistant" && message.Status == "streaming" && message.TurnID == active &&
				message.LogicalTurnID != "" && !atTail(message.LogicalTurnID) {
				return false
			}
		}
	}
	if thread.Status == "running" || thread.LatestTurn != nil && thread.LatestTurn.State == "running" || agentRunning {
		// A legacy footer without an ID uses the last prompt's segment.
		if index, ok := owners[""]; ok && index != last && !slices.ContainsFunc(lastMessages, func(message c.ChatMessage) bool {
			return message.Role == "user" && !slices.Contains(thread.FailedComposerMessageIDs, message.ID)
		}) {
			return false
		}
	}
	return true
}
