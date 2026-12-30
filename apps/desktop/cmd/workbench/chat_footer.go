package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type chatTimelineEntry struct {
	ordinal    int
	message    *c.ChatMessage
	activity   *c.ChatActivity
	sendFailed bool
	// outputSource is the stored row holding an omitted tool output, when
	// a later duplicate took over an earlier row's identity.
	outputSource string
}

func (e chatTimelineEntry) key() string {
	if e.message != nil {
		return "message:" + e.message.ID
	}
	return "activity:" + e.activity.ID
}

// chatUsageLimited reports a Turn that ended because its usage is used up.
func chatUsageLimited(a *c.ChatActivity) bool {
	return a.EventType == "turn.failed" && (a.Payload["reason"] == c.ChatFailureUsageLimit || a.Payload["reason"] == c.ChatFailureOpenCodeFreeUsageLimit)
}

// chatLimitStands reports a limit that ended the latest Turn. Its notice stays
// when the message goes back to the Composer, until another message is sent.
func chatLimitStands(thread *c.ChatThread, a *c.ChatActivity) bool {
	return chatUsageLimited(a) && thread.LatestTurn != nil && thread.LatestTurn.TurnID == (chatTimelineEntry{activity: a}).turnID()
}

// chatUnsentTurns finds the Turns whose message the Provider never took: those
// it went back to the Composer from, and those that keep it in the timeline.
func chatUnsentTurns(snapshot *c.ChatThreadSnapshot) (recovered, rejected map[string]bool) {
	recovered, rejected = map[string]bool{}, map[string]bool{}
	for i := range snapshot.Messages {
		m := &snapshot.Messages[i]
		if m.Role == "user" && m.Status == "failed" && m.TurnID == "" && m.LogicalTurnID != "" {
			rejected[m.LogicalTurnID] = true
		}
		if turn := (chatTimelineEntry{message: m}).turnID(); turn != "" && (slices.Contains(snapshot.Thread.FailedComposerMessageIDs, m.ID) || chatRecoveryPending(&snapshot.Thread, m.ID)) {
			recovered[turn] = true
		}
	}
	return recovered, rejected
}

func chatRecoveryPending(thread *c.ChatThread, messageID string) bool {
	return slices.ContainsFunc(thread.ComposerSubmissions, func(s c.ChatComposerSubmission) bool {
		return s.MessageID == messageID && s.Status == "failed" && s.Recovery == "pending" && !s.Dispatched
	})
}

// chatFailureTexts holds what Claude said about the error that ended a Turn. It
// sends the same words as a reply, which the Turn's failure already shows.
type chatFailureTexts map[string]string

func chatFailureReplies(snapshot *c.ChatThreadSnapshot, recovered, rejected map[string]bool) chatFailureTexts {
	var texts chatFailureTexts
	for i := range snapshot.Activities {
		a := &snapshot.Activities[i]
		if a.EventType != "turn.failed" {
			continue
		}
		turn := (chatTimelineEntry{activity: a}).turnID()
		// An unsent message's failure does not repeat a cause Hearth cannot name,
		// so the reply is the only place that tells it.
		if a.Payload["reason"] == nil && (recovered[turn] || rejected[turn] && snapshot.Thread.SideMode != c.ChatSideModeReadOnly) {
			continue
		}
		if text, ok := strings.CutPrefix(a.Title, "Claude Code: "); ok {
			if texts == nil {
				texts = make(chatFailureTexts)
			}
			texts[turn] = strings.TrimSpace(text)
		}
	}
	return texts
}

func (f chatFailureTexts) repeatedBy(m *c.ChatMessage) bool {
	text := f[(chatTimelineEntry{message: m}).turnID()]
	return text != "" && m.Role == "assistant" && strings.TrimSpace(m.Content) == text
}

func chatTimelineEntries(snapshot *c.ChatThreadSnapshot) []chatTimelineEntry {
	entries := make([]chatTimelineEntry, 0, len(snapshot.Messages)+len(snapshot.Activities))
	recoveredTurns, rejectedTurns := chatUnsentTurns(snapshot)
	failures := chatFailureReplies(snapshot, recoveredTurns, rejectedTurns)
	summedUp := chatSummedUpAgents(snapshot)
	for i := range snapshot.Messages {
		m := &snapshot.Messages[i]
		// A rejected submission restored to the composer has no timeline turn.
		if failures.repeatedBy(m) || slices.Contains(snapshot.Thread.FailedComposerMessageIDs, m.ID) {
			continue
		}
		if title, pending := chatBrowserCompletion(m); title != "" || pending {
			continue
		}
		// The Runtime hands an Agent's result back as input; the Agent's row shows
		// it. A command's result has a row, as it can be far from the command.
		if m.Role == "user" && (m.Source == "agent-notification" || c.IsChatSystemMessage(m.Content)) {
			if _, ok := c.ReadCommandResult(m.Content); !ok {
				continue
			}
		}
		entries = append(entries, chatTimelineEntry{ordinal: m.Ordinal, message: m})
	}
	for i := range snapshot.Activities {
		a := &snapshot.Activities[i]
		// Composer approvals and turn-card refreshes have no timeline row to host a footer.
		recovered := a.EventType == "turn.failed" && recoveredTurns[(chatTimelineEntry{activity: a}).turnID()]
		if recovered && !chatLimitStands(&snapshot.Thread, a) {
			continue
		}
		if a.IsTurnDiff() || chatAgentToolCall(a) {
			continue
		}
		entry := chatTimelineEntry{ordinal: a.Ordinal, activity: a}
		if record, ok := agentRecordOf(*a); ok && summedUp[agentTask{entry.turnID(), record.Agent.ID, record.Round}] {
			continue
		}
		entry.sendFailed = a.EventType == "turn.failed" && !recovered && rejectedTurns[entry.turnID()]
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].ordinal != entries[j].ordinal {
			return entries[i].ordinal < entries[j].ordinal
		}
		iNotice := entries[i].activity != nil && entries[i].activity.ConfigurationNotice()
		jNotice := entries[j].activity != nil && entries[j].activity.ConfigurationNotice()
		if iNotice != jNotice {
			return iNotice
		}
		created := func(e chatTimelineEntry) string {
			if e.message != nil {
				return e.message.CreatedAt
			}
			return e.activity.CreatedAt
		}
		return created(entries[i]) < created(entries[j])
	})
	settleChatTurnResults(snapshot.Thread, entries)
	return entries
}

// chatUnrenderedEntry reports a record that marks Provider progress without a
// timeline row of its own.
func chatUnrenderedEntry(e chatTimelineEntry) bool {
	a := e.activity
	return a != nil && (a.Kind == "tool-phase" || a.Kind == "retry" || a.Kind == "provider-status")
}

func (e chatTimelineEntry) agentSummary() bool {
	return e.activity != nil && e.activity.EventType == "chat.agent.summary"
}

// settleChatTurnResults keeps each settled Turn's result after its work. A
// Provider can report work after the result it ends the Turn with, such as a
// long-running command that stops with the Turn; that work still belongs
// before the result and in the same group as the work before it. So does what
// the Turn's Agents did, which the Runtime sums up after the result.
func settleChatTurnResults(thread c.ChatThread, entries []chatTimelineEntry) {
	live := map[string]bool{}
	if thread.Status == "running" && thread.ActiveTurnID != nil {
		live[*thread.ActiveTurnID] = true
	}
	// While a new Turn starts, the latest Turn can still be the settled one before it.
	if latest := thread.LatestTurn; latest != nil && (latest.State == "running" ||
		thread.Status == "running" && (thread.ActiveTurnID == nil || *thread.ActiveTurnID == latest.TurnID)) {
		live[latest.TurnID] = true
	}
	if len(thread.AgentTurn) > 0 && string(thread.AgentTurn) != "null" {
		var agent struct {
			LogicalTurnID string `json:"logicalTurnId"`
		}
		if json.Unmarshal(thread.AgentTurn, &agent) == nil {
			live[agent.LogicalTurnID] = true
		}
	}
	// Only the last result of a Turn ends it; earlier replies keep their place.
	last := map[string]int{}
	for i, e := range entries {
		if m := e.message; m != nil && chatTurnResult(m) {
			last[e.turnID()] = i
		}
	}
	for turn, i := range last {
		if turn == "" || live[turn] || entries[i].message.Status != "done" {
			continue
		}
		end := i + 1
		for end < len(entries) && entries[end].turnID() == turn && (entries[end].tool() || entries[end].reasoning() || chatUnrenderedEntry(entries[end]) || entries[end].agentSummary()) {
			end++
		}
		if end > i+1 {
			result := entries[i]
			copy(entries[i:end-1], entries[i+1:end])
			entries[end-1] = result
		}
	}
}

func chatBrowserCompletion(m *c.ChatMessage) (title string, pending bool) {
	if m.Role != "assistant" || m.Stream != "" && m.Stream != "assistant" ||
		m.Phase != "" && m.Phase != "commentary" || m.ProposedPlan {
		return "", false
	}
	const prefix = "::browser-complete{"
	text := strings.TrimRight(m.Content, " \t\r\n")
	if strings.ContainsAny(text, "\r\n") {
		return "", false
	}
	if m.Status == "streaming" && strings.HasPrefix(text, "::") &&
		(strings.HasPrefix(prefix, text) || strings.HasPrefix(text, prefix)) {
		return "", true
	}
	raw, ok := strings.CutPrefix(text, prefix+"title=")
	if !ok || !strings.HasPrefix(raw, "\"") {
		return "", false
	}
	raw, ok = strings.CutSuffix(raw, "}")
	if !ok || json.Unmarshal([]byte(raw), &title) != nil {
		return "", false
	}
	title = strings.TrimSpace(title)
	if strings.ContainsAny(title, "\r\n") {
		return "", false
	}
	return title, false
}

type chatResponseFooter struct {
	message     *c.ChatMessage
	completedAt string
}

// chatResponseFooters applies terminal-response and response-tail
// ownership rules. Trailing tool rows own the footer without changing what is copied.
func chatResponseFooters(snapshot *c.ChatThreadSnapshot, entries []chatTimelineEntry) map[string]chatResponseFooter {
	terminal := map[string]string{}
	segment := 0
	turnKey := func(logical, turn string, segment int) string {
		if logical != "" {
			return "turn:" + logical
		}
		if turn != "" {
			return "turn:" + turn
		}
		return fmt.Sprintf("segment:%d", segment)
	}
	for _, e := range entries {
		m := e.message
		if m == nil {
			continue
		}
		if m.Role == "user" {
			segment++
			continue
		}
		if (m.Stream != "" && m.Stream != "assistant") || m.Phase == "commentary" {
			continue
		}
		terminal[turnKey(m.LogicalTurnID, m.TurnID, segment)] = m.ID
	}
	type response struct {
		host    string
		segment int
		message *c.ChatMessage
	}
	responses := map[string]response{}
	segment = 0
	for _, e := range entries {
		var key, host string
		if m := e.message; m != nil {
			if m.Role == "user" {
				segment++
				continue
			}
			key = turnKey(m.LogicalTurnID, m.TurnID, segment)
			host = m.ID
		} else {
			a := e.activity
			if e.generatedImage() || a.Kind == "approval" || a.Kind == "tool-phase" || a.Kind == "hook-run" || a.Kind == "hook-feedback" || a.EventType == "chat.turn.stopped" || a.EventType == c.ChatModelChanged || a.EventType == c.ChatProviderChanged || a.EventType == c.ChatAccountChanged || a.EventType == c.ChatAccountsExhausted {
				continue
			}
			key = turnKey(a.LogicalTurnID, a.TurnID, segment)
			host = a.ID
		}
		r := responses[key]
		r.host = host
		r.segment = segment
		if m := e.message; m != nil && terminal[key] == m.ID && m.Status == "done" && strings.TrimSpace(m.Content) != "" {
			r.message = m
		}
		responses[key] = r
	}
	thread := snapshot.Thread
	running := thread.Status == "running" || thread.LatestTurn != nil && thread.LatestTurn.State == "running"
	active := ""
	if thread.ActiveTurnID != nil {
		active = *thread.ActiveTurnID
	}
	if thread.LatestTurn != nil && thread.LatestTurn.State == "running" {
		active = thread.LatestTurn.TurnID
	}
	var agentTurn struct {
		LogicalTurnID string `json:"logicalTurnId"`
	}
	if len(thread.AgentTurn) > 0 && string(thread.AgentTurn) != "null" {
		running = true
		_ = json.Unmarshal(thread.AgentTurn, &agentTurn)
		active = agentTurn.LogicalTurnID
	}
	result := map[string]chatResponseFooter{}
	for key, r := range responses {
		if r.message == nil {
			continue
		}
		if running && (key == "turn:"+active || (active == "" || strings.HasPrefix(key, "segment:")) && r.segment == segment) {
			continue
		}
		completed := r.message.UpdatedAt
		var timing struct {
			CompletedAt string `json:"completedAt"`
		}
		_ = json.Unmarshal(r.message.TurnTiming, &timing)
		if timing.CompletedAt != "" {
			completed = timing.CompletedAt
		}
		result[r.host] = chatResponseFooter{r.message, completed}
	}
	return result
}

func (d *desktop) chatMessageFooter(ctx *n.Context, view *chatView, root n.Element, message c.ChatMessage, completedAt string) {
	t, tr := d.theme, d.tr
	footer := t.MessageFooter(ctx, u.MessageContext{From: u.MessageFrom(message.Role)})
	if message.Role == "user" {
		footer.AlignSelf(n.End)
	}
	// A click leaves the focus on the message's text or on an action, so only
	// focus from the keyboard keeps the actions shown without hover.
	visible := !ctx.Preferences().Hover() || root.Hovered()
	renderTime := func() {
		if value, err := time.Parse(time.RFC3339Nano, completedAt); err == nil {
			value = value.In(time.Local)
			stamp := n.Text(ctx, intl.FormatDate(tr.Locale, value, intl.DateOptions{Skeleton: "jm"})).FontSize((t.UIFontSize - 3)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			t.Tooltip(ctx, stamp, intl.FormatDate(tr.Locale, value, intl.DateOptions{Date: intl.MediumStyle, Time: intl.MediumStyle}))
		}
	}
	renderActions := func() {
		defer func() {
			if message.Role == "assistant" && message.Status == "done" && !message.Interrupted && !view.snapshot.Execution.TranscriptOnly() && d.data.Session != nil {
				label := tr.ChatBranchingFork()
				fork := t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: d.chatMessageEditBusy(view) || view.messageEdit.draft.MessageID != "", Children: func() { n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(14, 14) }}), label)
				visible = visible || fork.FocusVisible()
				if fork.Clicked() {
					if view.messageEdit.signature != message.ID || view.messageEdit.operation == "" {
						view.messageEdit.signature, view.messageEdit.operation = message.ID, uuid.NewString()
					}
					d.forkChatReply(view, map[string]string{"threadId": message.ThreadID, "messageId": message.ID, "operationId": view.messageEdit.operation, "tabId": uuid.NewString(), "targetGroupId": d.data.Session.FocusedGroupID})
				}
			}
			// A response's time follows its actions; a sent message's leads them.
			if message.Role != "user" {
				renderTime()
			}
		}()
		if message.Role == "user" {
			renderTime()
			if !view.snapshot.Execution.TranscriptOnly() {
				visible = d.chatUserMessageActions(ctx, view, message) || visible
			}
		}
		icon := "Copy01Icon"
		if ctx.Now().Before(view.messageCopied[message.ID]) {
			icon = "Tick02Icon"
		}
		if strings.TrimSpace(message.Content) == "" {
			return
		}
		copy := t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: tr.ChatCopyMessage(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }}), tr.ChatCopyMessage())
		visible = visible || copy.FocusVisible()
		if copy.Clicked() {
			if err := mygo.Clipboard.Write(transfer.TextData(message.Content)); err != nil {
				d.toastError(d.tr.ErrorTitlesCopy(), err, "userErrors.copy")
				return
			}
			if view.messageCopied == nil {
				view.messageCopied = map[string]time.Time{}
			}
			view.messageCopied[message.ID] = ctx.Now().Add(1600 * time.Millisecond)
			time.AfterFunc(1600*time.Millisecond, func() {
				mygo.RunOnMain(func() {
					if d.window != nil {
						d.window.Invalidate()
					}
				})
			})
		}
	}
	footer.Children(func() {
		actions := n.Row(ctx.Key("actions")).AlignItems(n.Center).Gap(4).Children(renderActions)
		fade := float32(1)
		if visible {
			fade = 0
		}
		actions.AnimatePose(n.Pose{Fade: fade}, n.Animation{Duration: 150 * time.Millisecond, NonMotion: true})
		if message.Role == "user" && message.Direct {
			status := ""
			switch {
			case message.Status == "pending" && message.SentDuringTurn:
				status = tr.ChatSendPending()
			case message.ReceiptUnknown:
				status = tr.ChatSendReceiptUnknown()
			case message.Status == "failed":
				label := tr.ChatFailureUnsent()
				mark := n.Icon(ctx.Key("send-failed"), icons.Get("AlertCircleIcon", false)).Size(14, 14).
					TextColor(t.Tokens.Color("destructive")).Role(n.RoleImage).Label(label).Focusable()
				t.Tooltip(ctx, mark, label)
			}
			if status != "" {
				n.Text(ctx.Key("receipt"), status).Role(n.RoleStatus)
			}
		}
	})
}
