package main

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// Historical navigation owns a transcript window. The live snapshot and
// Composer history continue to receive updates while this window is visible.
type chatHistoryWindow struct {
	snapshot     *c.ChatThreadSnapshot
	history      chatHistoryState
	nextMessage  string
	loadingNewer bool
	newerFailed  bool
}

// Historical rows only borrow live data for turns already represented in the
// window. Thread-level state can describe a newer turn outside that window.
func scopeChatHistoryTranscript(history, live *c.ChatThreadSnapshot) *c.ChatThreadSnapshot {
	result := *history
	turns := make(map[string]bool)
	addTurn := func(id, logicalID string) {
		if id != "" {
			turns[id] = true
		}
		if logicalID != "" {
			turns[logicalID] = true
		}
	}
	hasTurn := func(id, logicalID string) bool { return turns[id] || turns[logicalID] }
	for _, m := range history.Messages {
		addTurn(m.TurnID, m.LogicalTurnID)
	}
	for _, a := range history.Activities {
		addTurn(a.TurnID, a.LogicalTurnID)
	}
	if live != nil {
		result.Thread = live.Thread
		result.PendingInteractions = live.PendingInteractions
		// A prompt can have a message ID before Runtime assigns its turn ID.
		messageIDs := make(map[string]bool, len(history.Messages))
		for _, m := range history.Messages {
			messageIDs[m.ID] = true
		}
		for _, m := range live.Messages {
			if messageIDs[m.ID] {
				addTurn(m.TurnID, m.LogicalTurnID)
			}
		}
		var messages []c.ChatMessage
		for _, m := range live.Messages {
			if messageIDs[m.ID] || hasTurn(m.TurnID, m.LogicalTurnID) {
				messages = append(messages, m)
			}
		}
		var activities []c.ChatActivity
		for _, a := range live.Activities {
			if hasTurn(a.TurnID, a.LogicalTurnID) {
				activities = append(activities, a)
			}
		}
		if len(messages) != 0 {
			result.Messages = mergeChatHistory(history.Messages, messages, func(m c.ChatMessage) string { return m.ID })
		}
		if len(activities) != 0 {
			result.Activities = mergeChatHistory(history.Activities, activities, func(a c.ChatActivity) string { return a.ID })
		}
	}
	thread := &result.Thread
	active := activeChatTaskTurn(*thread)
	if active == "" && thread.LatestTurn != nil {
		active = thread.LatestTurn.TurnID
	}
	if !turns[active] {
		if thread.Status == "running" {
			thread.Status = "idle"
		}
		thread.ActiveTurnID, thread.AgentTurn = nil, nil
	}
	if thread.LatestTurn != nil && !turns[thread.LatestTurn.TurnID] {
		thread.LatestTurn = nil
	}
	result.PendingInteractions = slices.DeleteFunc(slices.Clone(result.PendingInteractions), func(a c.ChatActivity) bool {
		return !hasTurn(a.TurnID, a.LogicalTurnID)
	})
	return &result
}

type chatQuestionRead struct {
	snapshot   *c.ChatThreadSnapshot
	latest     string
	generation uint64
	sequence   uint64
	retryAt    time.Time
	index      *c.ChatQuestionIndex
}

func (d *desktop) refreshChatQuestions(ctx *n.Context, view *chatView) {
	snapshot := view.timelineSnapshot()
	if d.client == nil || snapshot == nil || snapshot.Thread.ID == "" || view.beforeSend != nil || view.agentTranscript {
		return
	}
	m := &view.minimap
	state := &m.questions
	retryIn := time.Until(state.retryAt)
	retrying := !state.retryAt.IsZero() && retryIn <= 0
	if !state.retryAt.IsZero() && !retrying {
		ctx.After(retryIn)
	}
	if state.snapshot == snapshot && !retrying {
		return
	}
	latest := ""
	for i := len(snapshot.Messages) - 1; i >= 0; i-- {
		message := snapshot.Messages[i]
		if chatQuestionMessage(message) && !slices.Contains(snapshot.Thread.FailedComposerMessageIDs, message.ID) {
			latest = message.ID
			break
		}
	}
	generation := view.history.generation
	previous := state.snapshot
	state.snapshot = snapshot
	if !retrying && previous != nil && state.latest == latest && state.generation == generation &&
		slices.Equal(previous.Thread.FailedComposerMessageIDs, snapshot.Thread.FailedComposerMessageIDs) {
		return
	}
	if state.generation != generation || previous != nil &&
		!slices.Equal(previous.Thread.FailedComposerMessageIDs, snapshot.Thread.FailedComposerMessageIDs) {
		state.index = nil
	}
	if previous == nil && state.sequence != 0 && state.generation == generation && !retrying {
		// The initial index request already runs alongside the first snapshot.
		state.latest = latest
		return
	}
	state.latest, state.generation, state.retryAt = latest, generation, time.Time{}
	d.readChatQuestions(view, snapshot.Thread.ID, view.worktreeID)
}

func (d *desktop) readChatQuestions(view *chatView, thread, worktree string) {
	state := &view.minimap.questions
	generation := view.history.generation
	state.sequence++
	sequence := state.sequence
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := d.client.ReadChatQuestions(ctx, worktree, thread)
		mygo.RunOnMain(func() {
			if d.chat.views[thread] != view || view.history.generation != generation || state.sequence != sequence {
				return
			}
			if err != nil {
				state.retryAt = time.Now().Add(5 * time.Second)
				if d.window != nil {
					d.window.Invalidate()
				}
				return
			}
			if result != nil && result.Thread.ID == thread && (worktree == "" || result.Thread.WorktreeID == worktree) {
				state.index = result.Questions
				if d.window != nil {
					d.window.Invalidate()
				}
			}
		})
	}()
}

func chatQuestionMessage(message c.ChatMessage) bool {
	return message.Role == "user" && message.Source != "agent-notification"
}

func (m *chatMinimapState) cancelQuestionJump() {
	if m.cancelJump != nil {
		m.cancelJump()
		m.cancelJump = nil
	}
	m.jumpRequest++
	m.loadingID = ""
}

func (view *chatView) leaveChatHistory() {
	view.reading.Release()
	view.minimap.cancelQuestionJump()
	view.minimap.window = nil
}

func (d *desktop) jumpToChatQuestion(view *chatView, id string) {
	m := &view.minimap
	view.cancelTimelinePosition()
	if view.snapshot == nil || d.client == nil {
		return
	}
	// A detached window may be missing a prompt that is already in the live
	// transcript. Rejoin the live transcript only if that row actually exists.
	if m.window != nil {
		live := view.history.transcript(view.timelineSnapshot())
		if slices.ContainsFunc(live.Messages, func(message c.ChatMessage) bool {
			return message.ID == id && chatQuestionMessage(message) && !slices.Contains(live.Thread.FailedComposerMessageIDs, id)
		}) {
			previous := m.window
			m.window = nil
			if view.positionChatQuestion(id) {
				return
			}
			m.window = previous
		}
	}
	thread, worktree := view.snapshot.Thread.ID, view.worktreeID
	generation, request := view.history.generation, m.jumpRequest
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.cancelJump, m.loadingID = cancel, id
	go func() {
		defer cancel()
		result, err := d.client.ReadChatAt(ctx, worktree, thread, id, false)
		mygo.RunOnMain(func() {
			if d.chat.views[thread] != view || view.history.generation != generation || m.jumpRequest != request {
				return
			}
			m.cancelJump, m.loadingID = nil, ""
			if err == nil && (result == nil || result.Thread.ID != thread || result.Thread.WorktreeID != view.snapshot.Thread.WorktreeID ||
				result.Page == nil || result.Page.TargetMessageID != id || !bytes.Equal(result.Thread.Branch, view.snapshot.Thread.Branch) ||
				!slices.Equal(result.Thread.HistoryExcludedMessageKeys, view.snapshot.Thread.HistoryExcludedMessageKeys)) {
				err = errors.New("Chat history changed")
			}
			if err == nil {
				previous := m.window
				m.window = &chatHistoryWindow{snapshot: result, nextMessage: result.Page.NextMessageID}
				if !view.positionChatQuestion(id) {
					m.window = previous
					err = errors.New("Chat question is unavailable")
				}
			}
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.ChatTimelineJumpFailed(), u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) loadNewerChatPage(view *chatView, window *chatHistoryWindow) {
	if d.client == nil || window == nil || view.minimap.window != window || window.loadingNewer || window.nextMessage == "" || view.minimap.loadingID != "" {
		return
	}
	id := window.nextMessage
	thread, worktree := view.snapshot.Thread.ID, view.worktreeID
	generation := view.history.generation
	window.loadingNewer, window.newerFailed = true, false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		result, err := d.client.ReadChatAt(ctx, worktree, thread, id, true)
		mygo.RunOnMain(func() {
			if d.chat.views[thread] != view || view.history.generation != generation || view.minimap.window != window {
				return
			}
			window.loadingNewer = false
			window.newerFailed = err != nil || result == nil || result.Thread.ID != thread ||
				result.Thread.WorktreeID != view.snapshot.Thread.WorktreeID || result.Page == nil ||
				result.Page.TargetMessageID != id || result.Page.NextMessageID == id ||
				!bytes.Equal(result.Thread.Branch, view.snapshot.Thread.Branch) ||
				!slices.Equal(result.Thread.HistoryExcludedMessageKeys, view.snapshot.Thread.HistoryExcludedMessageKeys)
			if !window.newerFailed {
				// Add to the same keyed list so the visible row and any pending
				// scroll input survive the page arrival.
				history := &window.history
				history.messages = mergeChatHistory(result.Messages, history.messages, func(item c.ChatMessage) string { return item.ID })
				history.activities = mergeChatHistory(result.Activities, history.activities, func(item c.ChatActivity) string { return item.ID })
				if result.SnapshotSequence >= window.snapshot.SnapshotSequence {
					snapshot := *window.snapshot
					snapshot.Thread, snapshot.PendingInteractions = result.Thread, result.PendingInteractions
					snapshot.SnapshotSequence = result.SnapshotSequence
					window.snapshot = &snapshot
				}
				window.nextMessage = result.Page.NextMessageID
				view.projection = chatTimelineProjection{}
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) maybeLoadNewerChat(view *chatView, window *chatHistoryWindow, direction int) {
	if direction <= 0 || window == nil || window.nextMessage == "" || window.newerFailed {
		return
	}
	projection := view.timelineLayoutProjection()
	_, last := view.timeline.Visible()
	if last >= projection.historyRows+len(projection.rows)-1 {
		d.loadNewerChatPage(view, window)
	}
}

func (view *chatView) positionChatQuestion(id string) bool {
	return view.navigateChatQuestion(id, false, time.Time{})
}

func (view *chatView) navigateChatQuestion(id string, animate bool, now time.Time) bool {
	projection := view.timelineLayoutProjection()
	row := chatTimelineMessageRow(projection, id)
	if row < 0 {
		return false
	}
	view.cancelTimelinePosition()
	view.reading.Navigate()
	view.scroll.held, view.scroll.departed = true, true
	view.minimap.openID = ""
	if projection.window != nil {
		projection.window.history.restoring = true
	}
	if animate && view.scroll.geometry.ready {
		view.scroll.jumpID, view.scroll.jumpFrom, view.scroll.jumpStart = id, view.scroll.geometry.offset, now
	} else {
		view.timeline.PreserveRowTop(row, 0)
		if g := view.scroll.geometry; projection.window == nil && g.ready && !now.IsZero() && g.rowTop(row) >= g.rowTop(g.count)-g.height-1 {
			view.scroll.awaitTimelineMovement(1, now)
		}
	}
	return true
}
