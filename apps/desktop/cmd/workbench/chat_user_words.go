package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// userWords tells what the user wrote in the main chat that went to a child with a
// message, which itself holds only the task. It is empty for any other message.
func (view *chatView) userWords(message c.ChatMessage) c.AgentUserMessages {
	if message.Role != "user" || !bytes.Contains(message.Document, []byte(`"userMessages"`)) {
		return c.AgentUserMessages{}
	}
	if words, ok := view.sentWords[message.ID]; ok {
		return words
	}
	var document struct{ UserMessages c.AgentUserMessages }
	_ = json.Unmarshal(message.Document, &document)
	if view.sentWords == nil {
		view.sentWords = map[string]c.AgentUserMessages{}
	}
	view.sentWords[message.ID] = document.UserMessages
	return document.UserMessages
}

// forwardedWords asks for the messages of a Chat that went to a child to be shown.
type forwardedWords struct {
	thread, first string
	ids           []string
}

// forwarded finds where the words that went to a child stand in the main chat. It is
// empty when they can't be shown there: an answer to a question has no message, and the
// user may have taken a message back since.
func (d *desktop) forwarded(words c.AgentUserMessages) forwardedWords {
	found := forwardedWords{thread: words.ThreadID}
	var index *c.ChatQuestionIndex
	if view := d.chat.views[words.ThreadID]; view != nil {
		index = view.minimap.questions.index
	}
	for _, item := range words.Items {
		if item.Question != "" || index != nil && index.NextCursor == nil && !slices.ContainsFunc(index.Items, func(known c.ChatQuestionIndexItem) bool { return known.MessageID == item.ID }) {
			continue
		}
		if found.first == "" {
			found.first = item.ID
		}
		found.ids = append(found.ids, item.ID)
	}
	return found
}

// chatUserWords says under a child's task how much of the user's own words went with it,
// tied to the bubble by a curve. A click shows them where the user wrote them.
func (d *desktop) chatUserWords(ctx *n.Context, view *chatView, message c.ChatMessage) {
	words := view.userWords(message)
	if len(words.Items) == 0 {
		return
	}
	t, target := d.theme, d.forwarded(words)
	reachable := target.thread != "" && target.first != ""
	label := d.tr.ChatAgentsUserWords(len(words.Items))
	const height, curve float32 = 20, 13
	n.Row(ctx.Key("words:"+message.ID)).AlignSelf(n.End).Height(height).Gap(7).AlignItems(n.Center).Margin(0, 14, 0, 0).Children(func() {
		text := func() n.Element {
			return n.Text(ctx, label).SingleLine().FontSize(t.UIFontSize - 1).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
		}
		if !reachable {
			text()
		} else {
			button := t.ButtonBase(ctx.Key("show"), false).Label(label).Radius(u.RadiusSM)
			button.Children(func() {
				if line := text(); button.Hovered() {
					line.TextColor(t.Tokens.Color("foreground")).Underline().UnderlineOffset(3)
				}
			})
			if button.Clicked() {
				d.showForwarded(target)
			}
		}
		n.Box(ctx).Size(curve, height).Shrink(0).Draw(func(p *n.Painter, r n.Rect) {
			middle := r.Y + r.H/2
			p.StrokePath(new(n.Path).MoveTo(r.X, middle).QuadTo(r.X+r.W, middle, r.X+r.W, r.Y-2), 1.25, t.Tokens.Color("icon").Alpha(.6))
		})
	})
}

// showForwarded opens the main chat, whose timeline goes to the words once it is there.
func (d *desktop) showForwarded(target forwardedWords) {
	d.chat.forwarded = &target
	if session := d.presentedChatView(); session != nil {
		d.revealChat(session)
	}
	worktree := ""
	if view := d.chat.views[target.thread]; view != nil {
		worktree = view.worktreeID
	}
	d.openExistingChat(target.thread, worktree, "pinned")
	d.window.Invalidate()
}

// takeForwarded goes to the words that a click on a child's row asked for, if they are
// in this Chat, and lights them up.
func (d *desktop) takeForwarded(ctx *n.Context, view *chatView) {
	target := d.chat.forwarded
	if target == nil || view.agentTranscript || view.snapshot == nil || view.snapshot.Thread.ID != target.thread {
		return
	}
	d.chat.forwarded = nil
	view.lit = chatLitMessages{ids: target.ids}
	if !view.navigateChatQuestion(target.first, !ctx.Preferences().ReduceMotion, ctx.Now()) {
		// An earlier page has it.
		d.jumpToChatQuestion(view, target.first)
	}
}

// chatLitMessages are messages that a ring marks for a moment. The time runs from when
// the first of them is on screen, as an earlier page may have to load.
type chatLitMessages struct {
	ids   []string
	since time.Time
}

const (
	chatLitHold = 1600 * time.Millisecond
	chatLitFade = 400 * time.Millisecond
)

// lightMessage draws the ring around the bubble of a message that is lit.
func (d *desktop) lightMessage(ctx *n.Context, view *chatView, id string, bubble n.Element) {
	lit := &view.lit
	if !slices.Contains(lit.ids, id) {
		return
	}
	if lit.since.IsZero() {
		lit.since = ctx.Now()
	}
	left := lit.since.Add(chatLitHold + chatLitFade).Sub(ctx.Now())
	if left <= 0 {
		*lit = chatLitMessages{}
		return
	}
	if left > chatLitFade {
		ctx.After(left - chatLitFade)
	} else {
		ctx.AnimationFrame()
	}
	color := d.theme.Tokens.Color("primary").Alpha(min(1, float32(left)/float32(chatLitFade)))
	bubble.DrawOver(func(p *n.Painter, r n.Rect) {
		const gap = 3
		p.Stroke(n.Rect{X: r.X - gap, Y: r.Y - gap, W: r.W + 2*gap, H: r.H + 2*gap}, color, u.Radius2XL+gap, 1.5)
	})
}
