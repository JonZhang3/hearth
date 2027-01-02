package main

import (
	"context"
	"reflect"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// Batch UI delivery without dropping intermediate transitions or letting a
// backlog monopolize one main-thread callback.
func (d *desktop) subscribeWorkbenchEventBatches(accept func(c.RuntimeEventEnvelope) bool, apply func([]c.RuntimeEventEnvelope)) func() {
	const batchSize = 32
	const batchDelay = 8 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	pending := make(chan c.RuntimeEventEnvelope, batchSize)
	unsubscribe := d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
		if accept != nil && !accept(event) {
			return
		}
		select {
		case pending <- event:
		case <-ctx.Done():
		}
	})
	go func() {
		batch := make([]c.RuntimeEventEnvelope, 0, batchSize)
		for {
			select {
			case event := <-pending:
				batch = append(batch, event)
			case <-ctx.Done():
				return
			}
			timer := time.NewTimer(batchDelay)
		collect:
			for len(batch) < batchSize {
				select {
				case event := <-pending:
					batch = append(batch, event)
				case <-timer.C:
					break collect
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			timer.Stop()
			mygo.RunOnMain(func() {
				if ctx.Err() == nil {
					apply(batch)
				}
			})
			clear(batch)
			batch = batch[:0]
		}
	}()
	return func() {
		cancel()
		unsubscribe()
	}
}

func isChatWindowEvent(envelope c.RuntimeEventEnvelope) bool {
	event := envelope.Event
	switch event.Type {
	case "projects.changed", "provider.skills.changed", "plugins.changed", "plugins.approvals.changed", "provider.changed", c.HearthmatesChanged, c.RemoteControlChanged:
		return true
	}
	return event.ChatUpdated != nil || event.ChatAgentUpdated != nil || event.McpChanged != nil || event.ChatResyncHost != ""
}

func (d *desktop) applyChatEventBatch(batch []c.RuntimeEventEnvelope) {
	changed := false
	for _, envelope := range batch {
		changed = d.applyChatWindowEvent(envelope.Event) || changed
	}
	if changed && d.window != nil {
		d.window.Invalidate()
	}
}

func (d *desktop) applyChatWindowEvent(event c.RuntimeEvent) bool {
	if event.ChatResyncHost != "" {
		for id, view := range d.chat.views {
			host, ok := d.chatWorktreeHost(view.worktreeID)
			if ok && host.Kind == "ssh" && host.ConnectionProfileID != nil && *host.ConnectionProfileID == event.ChatResyncHost {
				d.resyncChat(id, view)
			}
		}
		// Another service may have taken over on the host, which does what the
		// last one refused while it waited to be replaced.
		d.hostRestored(event.ChatResyncHost)
		return true
	}
	if state := event.McpChanged; state != nil {
		return d.applyChatMcpAuthorization(*state)
	}
	switch event.Type {
	case "projects.changed":
		d.rereadProjects()
		return false
	case c.RemoteControlChanged:
		d.loadRemoteControl()
		return false
	case c.HearthmatesChanged:
		d.loadAgentAvatarOwners()
		if d.settings.providers.settings != nil {
			d.loadProviderSettings()
		}
		return false
	case "plugins.approvals.changed":
		d.loadPluginApprovals()
		return false
	case "provider.skills.changed", "plugins.changed", "provider.changed":
		if event.Type == "plugins.changed" {
			d.loadPluginMarks()
		}
		changed := false
		for _, view := range d.chat.views {
			if provider := event.ProviderChanged; provider != nil && provider.ProviderInstanceID != view.composerMenu.resourceKey.provider {
				continue
			}
			view.composerMenu.invalidateResources()
			if view.composerMenu.opened && view.composerMenu.trigger != '@' {
				d.loadComposerSkills(view)
				changed = true
			}
		}
		return changed
	}
	if agent := event.ChatAgentUpdated; agent != nil {
		for _, pane := range d.chat.agentPanes {
			if pane.subscription == agent.SubscriptionID && pane.tab.AgentID == agent.AgentID && pane.tab.ParentThreadID == agent.ThreadID {
				d.refreshAgentPane(pane)
			}
		}
		return false
	}
	update := event.ChatUpdated
	if update == nil {
		return false
	}
	// A parent's republish keeps its own sequence. Read it again when a
	// child can change which agents or side Chats the parent lists.
	if parent := update.Thread.ParentThreadID; update.BaseSequence == nil && (update.Thread.CreatedBy == "agent" || update.Thread.IsSideChat()) && parent != nil {
		if view := d.chat.views[*parent]; view != nil {
			d.reloadChat(*parent, view)
		}
	}
	d.refreshSourceTurnDiffs(update)
	view := d.chat.views[update.ThreadID]
	if view == nil {
		return false
	}
	previous := view.snapshot
	beforeSend, input := view.beforeSend, view.input
	view.wantedSequence = max(view.wantedSequence, update.Sequence)
	if previous == nil {
		// An update lacks the page, versions and execution state, so only a
		// read can bring the first snapshot. It catches up to this sequence.
		if !view.opening {
			d.loadChat(update.ThreadID, view)
		}
		return false
	}
	if !d.acceptChatUpdate(view, update) {
		if update.BaseSequence != nil && update.Sequence > previous.SnapshotSequence {
			d.loadChat(update.ThreadID, view)
		}
		return false
	}
	if update.Invalidate {
		d.reloadChat(update.ThreadID, view)
	}
	return d.chatUpdateNeedsFrame(update.ThreadID, previous, view.snapshot, beforeSend != view.beforeSend || input != view.input)
}

// Inactive tabs can still display a title, Provider logo or side Chat badge.
func (d *desktop) chatUpdateNeedsFrame(id string, before, after *c.ChatThreadSnapshot, loadChanged bool) bool {
	if d.settings.open || d.data == nil || before == after && !loadChanged {
		return false
	}
	session := d.presentedChatView()
	if session == nil {
		return false
	}
	main := mainViewActiveTab(session)
	if landing := d.chat.landing[session.WorktreeID]; landing != nil && landing.tab.ThreadID == id && d.chatLandingVisible(session) {
		return loadChanged || !sameChatPresentation(before, after)
	}
	for _, resource := range session.Tabs {
		switch tab := resource.(type) {
		case *c.ChatTab:
			if tab.ThreadID != id {
				continue
			}
			if main != nil && *main == tab.ID && !d.chatLandingVisible(session) {
				return loadChanged || !sameChatPresentation(before, after)
			}
			if before == nil || after == nil || before.Thread.Title != after.Thread.Title ||
				d.notificationProviderKind(before.Thread) != d.notificationProviderKind(after.Thread) {
				return true
			}
		case *c.SideChatTab:
			shown := session.Sidebar.Visible && session.Sidebar.ActiveTabID != nil && *session.Sidebar.ActiveTabID == tab.ID
			switch {
			case tab.ThreadID == id && shown:
				return loadChanged || !sameChatPresentation(before, after)
			case tab.ParentThreadID == id:
				if before == nil || after == nil || !reflect.DeepEqual(before.SideChats, after.SideChats) ||
					shown && tab.ThreadID == "" && (loadChanged || (before.Thread.ArchivedAt == nil) != (after.Thread.ArchivedAt == nil) ||
						(before.Thread.MessageCount == 0) != (after.Thread.MessageCount == 0) ||
						before.Execution != after.Execution || !reflect.DeepEqual(before.Thread.ProviderInstanceID, after.Thread.ProviderInstanceID)) {
					return true
				}
			}
		}
	}
	return false
}

func sameChatPresentation(before, after *c.ChatThreadSnapshot) bool {
	if before == after {
		return true
	}
	if before == nil || after == nil || !sameChatTranscript(before, after) {
		return false
	}
	left, right := *before, *after
	left.SnapshotSequence, right.SnapshotSequence = 0, 0
	left.Thread.UpdatedAt, right.Thread.UpdatedAt = "", ""
	left.Messages, right.Messages = nil, nil
	left.Activities, right.Activities = nil, nil
	left.PendingInteractions, right.PendingInteractions = nil, nil
	pageEqual := sameChatPage(left.Page, right.Page)
	left.Page, right.Page = nil, nil
	return pageEqual && reflect.DeepEqual(left, right)
}

func sameChatPage(before, after *c.ChatPage) bool {
	if before == after {
		return true
	}
	if before == nil || after == nil {
		return false
	}
	left, right := *before, *after
	left.ThreadSequence, right.ThreadSequence = 0, 0
	return reflect.DeepEqual(left, right)
}

func sameChatTranscript(before, after *c.ChatThreadSnapshot) bool {
	return equalChatRows(before.Messages, after.Messages) &&
		equalChatRows(before.Activities, after.Activities) &&
		equalChatRows(before.PendingInteractions, after.PendingInteractions)
}

// Stream changes usually touch the tail; compare it first. Equal slice
// storage is immutable after publication and needs no per-row comparison.
func equalChatRows[T any](before, after []T) bool {
	if len(before) != len(after) || (before == nil) != (after == nil) {
		return false
	}
	if len(before) == 0 || &before[0] == &after[0] {
		return true
	}
	for i := len(before) - 1; i >= 0; i-- {
		if !reflect.DeepEqual(&before[i], &after[i]) {
			return false
		}
	}
	return true
}
