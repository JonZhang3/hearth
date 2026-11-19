package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	intl "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

type chatTimelineEntry struct {
	ordinal  int
	message  *c.ChatMessage
	activity *c.ChatActivity
}

func (e chatTimelineEntry) key() string {
	if e.message != nil {
		return "message:" + e.message.ID
	}
	return "activity:" + e.activity.ID
}

func chatTimelineEntries(snapshot *c.ChatThreadSnapshot) []chatTimelineEntry {
	entries := make([]chatTimelineEntry, 0, len(snapshot.Messages)+len(snapshot.Activities))
	for i := range snapshot.Messages {
		m := &snapshot.Messages[i]
		entries = append(entries, chatTimelineEntry{ordinal: m.Ordinal, message: m})
	}
	for i := range snapshot.Activities {
		a := &snapshot.Activities[i]
		entries = append(entries, chatTimelineEntry{ordinal: a.Ordinal, activity: a})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].ordinal != entries[j].ordinal {
			return entries[i].ordinal < entries[j].ordinal
		}
		created := func(e chatTimelineEntry) string {
			if e.message != nil {
				return e.message.CreatedAt
			}
			return e.activity.CreatedAt
		}
		return created(entries[i]) < created(entries[j])
	})
	return entries
}

type chatResponseFooter struct {
	message     c.ChatMessage
	completedAt string
}

// chatResponseFooters follows the original terminal-response and response-tail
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
			if a.EventType == "chat.turn.stopped" {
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
		result[r.host] = chatResponseFooter{*r.message, completed}
	}
	return result
}

func (d *desktop) chatMessageFooter(ctx *n.Context, view *chatView, root n.Element, message c.ChatMessage, completedAt string) {
	t, tr := d.theme, d.tr
	footer := t.MessageFooter(ctx, u.MessageContext{From: u.MessageFrom(message.Role)})
	if message.Role == "user" {
		footer.AlignSelf(n.End)
	}
	alpha := float32(1)
	if ctx.Preferences().Hover() && !root.Hovered() && !root.FocusWithin() {
		alpha = 0
	}
	footer.Opacity(footer.AnimateTo("opacity", alpha, n.Animation{Duration: 150 * time.Millisecond, NonMotion: true}))
	footer.Children(func() {
		defer func() {
			if message.Role == "user" && !view.snapshot.Capabilities["remoteHistory"] {
				d.chatUserMessageActions(ctx, view, message)
			}
		}()
		if value, err := time.Parse(time.RFC3339Nano, completedAt); err == nil {
			value = value.In(time.Local)
			stamp := n.Text(ctx, intl.FormatDate(tr.Locale, value, intl.DateOptions{Skeleton: "jm"})).FontSize((t.UIFontSize - 3)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			t.Tooltip(ctx, stamp, intl.FormatDate(tr.Locale, value, intl.DateOptions{Date: intl.MediumStyle, Time: intl.MediumStyle}))
		}
		icon := "Copy01Icon"
		if ctx.Now().Before(view.messageCopied[message.ID]) {
			icon = "Tick02Icon"
		}
		if strings.TrimSpace(message.Content) == "" {
			return
		}
		if t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: tr.ChatCopyMessage(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }}), tr.ChatCopyMessage()).Clicked() {
			if err := mygo.Clipboard.Write(transfer.TextData(message.Content)); err != nil {
				d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.copy"), u.ToastOptions{})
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
	})
}
